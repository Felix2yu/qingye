package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"qingye/server/internal/config"

	"github.com/gin-gonic/gin"
)

func TestSetup_RegistersRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cfg := &config.Config{CORSOrigins: []string{"*"}}
	Setup(r, cfg)

	routes := r.Routes()
	if len(routes) == 0 {
		t.Fatal("no routes registered")
	}
	registered := map[string]bool{}
	for _, rt := range routes {
		registered[rt.Method+" "+rt.Path] = true
	}
	for _, want := range []string{
		"GET /healthz",
		"GET /api/rooms",
		"POST /api/import/confirm",
		"GET /api/weather/current",
		"POST /api/care-logs",
		"POST /mcp",
	} {
		if !registered[want] {
			t.Errorf("route %q not registered", want)
		}
	}
}

func TestCorsMiddleware_Allowed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(corsMiddleware([]string{"https://example.com"}))
	r.GET("/x", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("Origin", "https://example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Header().Get("Access-Control-Allow-Origin") != "https://example.com" {
		t.Errorf("allow-origin header missing for allowed origin")
	}
}

func TestCorsMiddleware_Disallowed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(corsMiddleware([]string{"https://example.com"}))
	r.GET("/x", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("Origin", "https://evil.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("disallowed origin should not receive allow-origin header")
	}
}

func TestCorsMiddleware_AllowAll(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(corsMiddleware([]string{"*"}))
	r.GET("/x", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("Origin", "https://anything.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("allow-all should return *")
	}
}

func TestCorsMiddleware_Options(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(corsMiddleware([]string{"*"}))
	r.GET("/x", func(c *gin.Context) {})
	req := httptest.NewRequest("OPTIONS", "/x", nil)
	req.Header.Set("Origin", "https://anything.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Errorf("OPTIONS should return 204, got %d", w.Code)
	}
}

func TestServeWeb_EmptyDir(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	serveWeb(r, "") // 应为 no-op，不 panic
}

func TestServeWeb_WithDir(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0644); err != nil {
		t.Fatal(err)
	}
	serveWeb(r, dir)

	// 根路径回退到 index.html
	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("GET / code = %d, want 200", w.Code)
	}

	// /api 前缀的未知路径返回 404 JSON
	req2 := httptest.NewRequest("GET", "/api/unknown", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusNotFound {
		t.Errorf("GET /api/unknown code = %d, want 404", w2.Code)
	}

	// /index.html 也要直接返回壳页，不能被 301 到 "./" 造成重定向循环
	req3 := httptest.NewRequest("GET", "/index.html", nil)
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusOK {
		t.Errorf("GET /index.html code = %d, want 200", w3.Code)
	}
	if w3.Header().Get("Location") != "" {
		t.Errorf("GET /index.html should not redirect, got Location %q", w3.Header().Get("Location"))
	}
}

func TestServeWebFS_NoRedirectLoop(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	serveWebFSys(r, fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html></html>")},
		"_app/app.js":          {Data: []byte("console.log(1)")},
		"favicon.ico":          {Data: []byte("icon")},
		"sw.js":                {Data: []byte("self.addEventListener('install',()=>{})")},
		"manifest.webmanifest": {Data: []byte("{}")},
	})

	cases := []struct {
		path     string
		wantCode int
		wantBody string
	}{
		{"/", http.StatusOK, "<!doctype html><html></html>"},
		{"/index.html", http.StatusOK, "<!doctype html><html></html>"},
		{"/plants/1", http.StatusOK, "<!doctype html><html></html>"},
		{"/_app/app.js", http.StatusOK, "console.log(1)"},
		{"/favicon.ico", http.StatusOK, "icon"},
		{"/manifest.webmanifest", http.StatusOK, "{}"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", tc.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.wantCode {
			t.Errorf("GET %s code = %d, want %d", tc.path, w.Code, tc.wantCode)
		}
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("GET %s should not redirect, got Location %q", tc.path, loc)
		}
		if w.Body.String() != tc.wantBody {
			t.Errorf("GET %s body = %q, want %q", tc.path, w.Body.String(), tc.wantBody)
		}
	}
}

func TestAuthMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(authMiddleware("s3cret"))
	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) }
	r.GET("/api/x", ok)
	r.POST("/mcp", ok)
	r.GET("/healthz", ok)

	do := func(method, target string, headers map[string]string, cookies ...*http.Cookie) int {
		req := httptest.NewRequest(method, target, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	// 健康检查放行
	if code := do("GET", "/healthz", nil); code != http.StatusOK {
		t.Errorf("/healthz 应放行，got %d", code)
	}
	// /api 与 /mcp 无令牌 → 401
	if code := do("GET", "/api/x", nil); code != http.StatusUnauthorized {
		t.Errorf("/api/x 无令牌应为 401，got %d", code)
	}
	if code := do("POST", "/mcp", nil); code != http.StatusUnauthorized {
		t.Errorf("/mcp 无令牌应为 401，got %d", code)
	}
	// 错误令牌 → 401
	if code := do("POST", "/mcp", map[string]string{"Authorization": "Bearer wrong"}); code != http.StatusUnauthorized {
		t.Errorf("/mcp 错误令牌应为 401，got %d", code)
	}
	// Bearer 令牌 → 200
	if code := do("GET", "/api/x", map[string]string{"Authorization": "Bearer s3cret"}); code != http.StatusOK {
		t.Errorf("/api/x 正确 Bearer 应为 200，got %d", code)
	}
	// 查询参数令牌 → 200
	if code := do("POST", "/mcp?token=s3cret", nil); code != http.StatusOK {
		t.Errorf("/mcp 查询参数令牌应为 200，got %d", code)
	}
	// Cookie 令牌 → 200
	if code := do("GET", "/api/x", nil, &http.Cookie{Name: "qingye_token", Value: "s3cret"}); code != http.StatusOK {
		t.Errorf("/api/x cookie 令牌应为 200，got %d", code)
	}
}
