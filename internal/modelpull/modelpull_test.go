package modelpull

import (
	"bytes"
	"context"
	"io"
	"testing"

	"llmgate/internal/adapter"
	_ "llmgate/internal/adapter/deepgram" // 静态模型目录（无 /v1/models 的上游）
	"llmgate/internal/app"
	"llmgate/internal/config"
	"llmgate/internal/models"
	"llmgate/internal/store"
)

type fakeAdapter struct {
	name string
	mk   func() *adapter.Response // 每次 Do 返回全新响应，避免 reader 被读尽后二次拉取得到空 body
	err  error
}

func (f *fakeAdapter) Name() string { return f.name }
func (f *fakeAdapter) Do(ctx context.Context, ch adapter.BaseChannel, key string, req *adapter.Request) (*adapter.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.mk(), nil
}
func (f *fakeAdapter) DoStream(ctx context.Context, ch adapter.BaseChannel, key string, req *adapter.Request) (io.ReadCloser, error) {
	return nil, nil
}

func newApp(t *testing.T) *app.App {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	a, err := app.New(&config.Config{}, db)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	return a
}

// newFake 用唯一名无条件注册 adapter，避免全局 Registry 被首个同名注册抢先、测试间串状态。
func newFake(name string, mk func() *adapter.Response, err error) {
	adapter.Register(&fakeAdapter{name: name, mk: mk, err: err})
}

func modelsResp(models ...string) *adapter.Response {
	body := `{"data":[`
	for i, m := range models {
		if i > 0 {
			body += `,`
		}
		body += `{"id":"` + m + `"}`
	}
	body += `]}`
	return &adapter.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(body))), Headers: map[string]string{}}
}

// modelsRespNamed 构造带官方展示名（name）的 /v1/models 响应。
func modelsRespNamed(pairs ...[2]string) *adapter.Response {
	body := `{"data":[`
	for i, p := range pairs {
		if i > 0 {
			body += `,`
		}
		body += `{"id":"` + p[0] + `","name":"` + p[1] + `"}`
	}
	body += `]}`
	return &adapter.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(body))), Headers: map[string]string{}}
}

func statusResp(code int, body, ct string) *adapter.Response {
	if ct == "" {
		ct = "application/json"
	}
	return &adapter.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader([]byte(body))), Headers: map[string]string{"Content-Type": ct}}
}

// addChannel 创建一个带启用 Key 的渠道（adapter 名由调用方给定并与注册的 fake 一致）。
func addChannel(t *testing.T, a *app.App, adapterName string) (*models.Channel, int64) {
	t.Helper()
	chID, err := store.CreateChannel(a.DB, &models.Channel{Name: "c", BaseURL: "http://x", Adapter: adapterName, Weight: 1, TimeoutMS: 1000, Enabled: 1})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	enc, _ := a.Secret.Encrypt("key")
	if err := store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: enc}}); err != nil {
		t.Fatalf("add key: %v", err)
	}
	ch, err := store.GetChannel(a.DB, chID)
	if err != nil {
		t.Fatal(err)
	}
	return ch, chID
}

func TestPullChannelCreatesNamespaced(t *testing.T) {
	a := newApp(t)
	ch, chID := addChannel(t, a, "fa1")
	newFake("fa1", func() *adapter.Response { return modelsResp("deepseek-v4-flash", "gpt-5.6-luna", "space-bunny-free") }, nil)

	res, err := PullChannel(context.Background(), a, ch, Options{Priority: 1, Weight: 2})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if res.Total != 3 || res.Created != 3 {
		t.Fatalf("expected 3 created, got %+v", res)
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek/deepseek-v4-flash", "deepseek-v4-flash"); !ok {
		t.Fatal("namespaced route not created")
	}
	if ok, _ := store.RouteExists(a.DB, chID, "space-bunny-free", "space-bunny-free"); !ok {
		t.Fatal("bare route not created")
	}
}

func TestPullChannelSkipsExisting(t *testing.T) {
	a := newApp(t)
	ch, chID := addChannel(t, a, "fa2")
	newFake("fa2", func() *adapter.Response { return modelsResp("deepseek-v4-flash") }, nil)
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek/deepseek-v4-flash", "deepseek-v4-flash"); !ok {
		t.Fatal("route should exist after first pull")
	}
	res, err := PullChannel(context.Background(), a, ch, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 1 || res.Created != 0 {
		t.Fatalf("expected skipped=1 created=0, got %+v", res)
	}
}

func TestPullChannelRemovesStaleAndBare(t *testing.T) {
	a := newApp(t)
	ch, chID := addChannel(t, a, "fa3")
	store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "deepseek/deepseek-old", ChannelID: chID, UpstreamModel: "deepseek-old", Priority: 0, Weight: 1, Enabled: 1})
	store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "deepseek-v4-flash", ChannelID: chID, UpstreamModel: "deepseek-v4-flash", Priority: 0, Weight: 1, Enabled: 1})

	newFake("fa3", func() *adapter.Response { return modelsResp("deepseek-v4-flash") }, nil)
	res, err := PullChannel(context.Background(), a, ch, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 1 { // deepseek-old 陈旧被清
		t.Fatalf("stale removal = %d want 1", res.Removed)
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek-v4-flash", "deepseek-v4-flash"); ok {
		t.Fatal("bare route should have been deleted (namespaced naming)")
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek/deepseek-v4-flash", "deepseek-v4-flash"); !ok {
		t.Fatal("namespaced route should exist")
	}
}

func TestPullChannelReusesCanonicalDisplayName(t *testing.T) {
	a := newApp(t)
	// 旧渠道（已停用）历史路由：上游 id 就是 vendor/model，对外名即 canonical。
	_, oldChID := addChannel(t, a, "fb1")
	if _, err := store.CreateModelRoute(a.DB, &models.ModelRoute{
		DisplayName: "deepseek/deepseek-v4.1-flash", ChannelID: oldChID,
		UpstreamModel: "deepseek/deepseek-v4.1-flash", Priority: 0, Weight: 1, Enabled: 1,
	}); err != nil {
		t.Fatal(err)
	}

	ch, chID := addChannel(t, a, "fb2")
	// 新渠道上游 id 不同（deepseek-flash），但官方展示名相同（DeepSeek-V4.1-Flash）。
	newFake("fb2", func() *adapter.Response {
		return modelsRespNamed([2]string{"deepseek-flash", "DeepSeek-V4.1-Flash"})
	}, nil)

	if _, err := PullChannel(context.Background(), a, ch, Options{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek/deepseek-v4.1-flash", "deepseek-flash"); !ok {
		t.Fatal("should mount new upstream id under the established display name")
	}
	if ok, _ := store.RouteExists(a.DB, chID, "deepseek/deepseek-flash", "deepseek-flash"); ok {
		t.Fatal("should not mint a second downstream name when a canonical one exists")
	}
}

func TestPullChannelBackfillsUpstreamName(t *testing.T) {
	a := newApp(t)
	ch, chID := addChannel(t, a, "fb3")
	if _, err := store.CreateModelRoute(a.DB, &models.ModelRoute{
		DisplayName: "deepseek/deepseek-flash", ChannelID: chID,
		UpstreamModel: "deepseek-flash", Priority: 0, Weight: 1, Enabled: 1,
	}); err != nil {
		t.Fatal(err)
	}
	newFake("fb3", func() *adapter.Response {
		return modelsRespNamed([2]string{"deepseek-flash", "DeepSeek-V4.1-Flash"})
	}, nil)
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err != nil {
		t.Fatalf("pull: %v", err)
	}
	routes, err := store.ListModelRoutes(a.DB)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range routes {
		if r.ChannelID == chID && r.UpstreamModel == "deepseek-flash" && r.UpstreamName == "DeepSeek-V4.1-Flash" {
			found = true
		}
	}
	if !found {
		t.Fatal("existing route should have upstream_name backfilled")
	}
}

func TestNormalizeModelName(t *testing.T) {
	cases := []struct{ a, b string }{
		{"DeepSeek-V4.1-Flash", "deepseek-v4.1-flash"},
		{"deepseek/deepseek-v4.1-flash", "deepseek-v4-1-flash"},
		{"DeepSeek_V4_1_Flash", "deepseek-v4-1-flash"},
	}
	for _, c := range cases {
		if got, want := normalizeTight(c.a), normalizeTight(c.b); got != want {
			t.Fatalf("normalizeTight(%q)=%q want %q", c.a, got, want)
		}
	}
	if normalizeLoose("deepseek-v4.1-flash") != normalizeLoose("deepseekv41flash") {
		t.Fatal("loose normalization should drop separators")
	}
}

func TestPullChannelStaticCatalog(t *testing.T) {
	a := newApp(t)
	ch, chID := addChannel(t, a, "deepgram")
	res, err := PullChannel(context.Background(), a, ch, Options{})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if res.Created == 0 || res.Total == 0 {
		t.Fatalf("expected static catalog routes, got %+v", res)
	}
	if ok, _ := store.RouteExists(a.DB, chID, "nova-3", "nova-3"); !ok {
		t.Fatal("nova-3 route not created")
	}
}

func TestPullChannelUnknownAdapter(t *testing.T) {
	a := newApp(t)
	ch, _ := addChannel(t, a, "nope")
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err == nil {
		t.Fatal("unknown adapter should error")
	}
}

func TestPullChannel4xxJSON(t *testing.T) {
	a := newApp(t)
	ch, _ := addChannel(t, a, "fa4")
	newFake("fa4", func() *adapter.Response { return statusResp(400, "bad request", "application/json") }, nil)
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err == nil {
		t.Fatal("4xx should error")
	}
}

func TestPullChannelHTML5xx(t *testing.T) {
	a := newApp(t)
	ch, _ := addChannel(t, a, "fa5")
	newFake("fa5", func() *adapter.Response { return statusResp(500, "<html>nginx</html>", "text/html") }, nil)
	_, err := PullChannel(context.Background(), a, ch, Options{})
	if err == nil || err.Error() == "" {
		t.Fatalf("html error expected, got %v", err)
	}
}

func TestPullChannelEmptyModels(t *testing.T) {
	a := newApp(t)
	ch, _ := addChannel(t, a, "fa6")
	newFake("fa6", func() *adapter.Response { return statusResp(200, `{"data":[]}`, "application/json") }, nil)
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err == nil {
		t.Fatal("empty models should error")
	}
}

func TestPullChannelUpstreamIOError(t *testing.T) {
	a := newApp(t)
	ch, _ := addChannel(t, a, "fa7")
	newFake("fa7", nil, context.DeadlineExceeded)
	if _, err := PullChannel(context.Background(), a, ch, Options{}); err == nil {
		t.Fatal("do error should propagate")
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Fatalf("short: %q", got)
	}
	if got := truncate("1234567890ABCDEF", 10); got != "1234567890..." {
		t.Fatalf("truncate: %q", got)
	}
}
