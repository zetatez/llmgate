package apiv1

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"llmgate/internal/app"
)

func adminLoginCookie(t *testing.T, r http.Handler) *http.Cookie {
	t.Helper()
	w := do(r, http.MethodPost, basePath+"/login", "", testAdminToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin login = %d, body=%s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == adminSessionCookie {
			return c
		}
	}
	t.Fatal("expected admin session cookie")
	return nil
}

// doCookie 携带 Cookie 发起请求。
func doCookie(r http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// newSessionRouter 注册管理端与 /api/session 探测。
func newSessionRouter(a *app.App) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Register(r.Group(basePath), a, nil)
	r.GET("/api/session", SessionProbe(a))
	return r
}

func TestSessionProbe(t *testing.T) {
	a := newApp(t)
	r := newSessionRouter(a)

	role := func(cookie *http.Cookie) string {
		w := doCookie(r, http.MethodGet, "/api/session", "", cookie)
		if w.Code != http.StatusOK {
			t.Fatalf("session probe = %d", w.Code)
		}
		var sp struct {
			Role string `json:"role"`
		}
		decodeBody(t, w, &sp)
		return sp.Role
	}

	if got := role(nil); got != "anonymous" {
		t.Fatalf("anonymous role = %q", got)
	}
	if got := role(adminLoginCookie(t, r)); got != "admin" {
		t.Fatalf("admin role = %q", got)
	}
}

func TestAdminLogoutRevokesSession(t *testing.T) {
	a := newApp(t)
	r := newSessionRouter(a)
	cookie := adminLoginCookie(t, r)

	if w := doCookie(r, http.MethodGet, basePath+"/ping", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("ping with session = %d", w.Code)
	}
	if w := doCookie(r, http.MethodPost, basePath+"/logout", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("logout = %d", w.Code)
	}
	// 旧 Cookie 已被服务端吊销
	if w := doCookie(r, http.MethodGet, basePath+"/ping", "", cookie); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session ping = %d, want 401", w.Code)
	}
}
