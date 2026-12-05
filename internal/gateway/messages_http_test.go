package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llmgate/internal/models"
	"llmgate/internal/store"
)

// routeUpstream 在测试渠道上追加一条 display→upstream 的映射路由。
func (e *testEnv) routeUpstream(display, upstream string) int64 {
	e.t.Helper()
	chID, err := store.CreateChannel(e.db, &models.Channel{
		Name: "up2", BaseURL: e.upstreamURL, Adapter: "openai", Priority: 0, Weight: 1,
		TimeoutMS: 5000, Enabled: 1, HealthState: "healthy",
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := store.CreateModelRoute(e.db, &models.ModelRoute{
		DisplayName: display, ChannelID: chID, UpstreamModel: upstream, Priority: 0, Weight: 1, Enabled: 1,
	}); err != nil {
		e.t.Fatal(err)
	}
	enc, _ := e.a.Secret.Encrypt("sk-upstream")
	if err := store.AddChannelKeys(e.db, chID, []store.KeyInput{{UserID: e.userID, Encrypted: enc}}); err != nil {
		e.t.Fatal(err)
	}
	return chID
}

// messagesStub 模拟 Anthropic Messages 上游：校验路径/模型/版本头，返回 Anthropic 形态响应。
func messagesStub(t *testing.T, status int, respBody string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			t.Errorf("upstream path = %q, want suffix /messages", r.URL.Path)
		}
		if v := r.Header.Get("anthropic-version"); v == "" {
			t.Error("anthropic-version header was not passed through")
		}
		if !strings.Contains(readAll(r.Body), `"model":"upstream-claude"`) {
			t.Errorf("model was not rewritten to upstream model")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, respBody)
	}))
}

func readAll(r interface{ Read([]byte) (int, error) }) string {
	buf := make([]byte, 0, 512)
	tmp := make([]byte, 512)
	for {
		n, err := r.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			return string(buf)
		}
	}
}

// TestMessagesPlainForward 验证 /v1/messages 透传到上游 /messages。
func TestMessagesPlainForward(t *testing.T) {
	srv := messagesStub(t, http.StatusOK, `{"id":"msg_1","type":"message","role":"assistant","model":"upstream-claude",
		"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn",
		"usage":{"input_tokens":7,"output_tokens":3}}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	e.upstreamURL = srv.URL
	e.routeUpstream("claude-x", "upstream-claude")

	rec := e.doWithHeaders(http.MethodPost, "/v1/messages",
		`{"model":"claude-x","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"input_tokens":7`) {
		t.Fatalf("expected anthropic body passthrough, got %s", rec.Body.String())
	}
}

// TestMessagesAPIKeyAuth Anthropic 原生客户端用 x-api-key 鉴权。
func TestMessagesAPIKeyAuth(t *testing.T) {
	srv := messagesStub(t, http.StatusOK, `{"id":"msg_1","type":"message","usage":{"input_tokens":1,"output_tokens":1}}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	e.upstreamURL = srv.URL
	e.routeUpstream("claude-x", "upstream-claude")

	req := httptest.NewRequest(http.MethodPost, "/v1/messages",
		strings.NewReader(`{"model":"claude-x","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", testToken)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.uh.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("x-api-key auth should work, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestMessagesStreamForward 验证流式透传：上游 SSE 原样返回客户端。
func TestMessagesStreamForward(t *testing.T) {
	srv := sseStub(
		`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":4,"output_tokens":1}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}`,
	)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	e.upstreamURL = srv.URL
	e.routeUpstream("claude-x", "upstream-claude")

	rec := e.doWithHeaders(http.MethodPost, "/v1/messages",
		`{"model":"claude-x","max_tokens":16,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "content_block_delta") {
		t.Fatalf("expected SSE passthrough, got %s", rec.Body.String())
	}
}

// TestMessagesDeterministicErrorPassthrough 上游"不在套餐"错误应原样透传（含 Anthropic 错误体）。
func TestMessagesDeterministicErrorPassthrough(t *testing.T) {
	srv := messagesStub(t, http.StatusForbidden,
		`{"type":"error","error":{"type":"permission_error","message":"MODEL_NOT_IN_PLAN: Claude Sonnet 5 available in Pro and above plans"}}`)
	defer srv.Close()
	e := newTestEnv(t, srv.URL)
	e.upstreamURL = srv.URL
	e.routeUpstream("claude-x", "upstream-claude")

	rec := e.doWithHeaders(http.MethodPost, "/v1/messages",
		`{"model":"claude-x","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403 passthrough, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MODEL_NOT_IN_PLAN") {
		t.Fatalf("upstream reason lost: %s", rec.Body.String())
	}
}

// TestParseUsageAnthropic 验证 Anthropic 的 input/output usage 能换算成计费字段。
func TestParseUsageAnthropic(t *testing.T) {
	l := &models.RequestLog{}
	parseUsage([]byte(`{"usage":{"input_tokens":11,"output_tokens":5}}`), l)
	if l.PromptTokens != 11 || l.CompletionTokens != 5 || l.TotalTokens != 16 {
		t.Fatalf("anthropic usage parsed wrong: %+v", l)
	}

	l2 := &models.RequestLog{}
	parseUsageFromSSE([]byte("data: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}\n\n"), l2)
	if l2.PromptTokens != 3 || l2.CompletionTokens != 2 || l2.TotalTokens != 5 {
		t.Fatalf("anthropic sse usage parsed wrong: %+v", l2)
	}
}
