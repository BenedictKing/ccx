package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// setupRouterWithAuth builds a minimal router with the auth middleware wired.
func setupRouterWithAuth(envCfg *config.EnvConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebAuthMiddleware(envCfg, nil))

	// Protected management API
	r.GET("/api/channels", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	// Protected admin endpoint
	r.POST("/admin/config/save", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/admin/dev/info", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	// SPA routes should pass through without access key
	r.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, "home")
	})
	r.GET("/dashboard", func(c *gin.Context) {
		c.String(http.StatusOK, "dashboard")
	})

	return r
}

func setupRouterWithProxyAuth(envCfg *config.EnvConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(ProxyAuthMiddleware(envCfg))
	r.POST("/v1/messages", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func TestWebAuthMiddleware_APIRequiresKey(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "secret-key",
		EnableWebUI:    true,
	}
	router := setupRouterWithAuth(envCfg)

	t.Run("missing key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("wrong key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", "wrong")
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("correct key allows access", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestWebAuthMiddleware_SPAPassesThrough(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "secret-key",
		EnableWebUI:    true,
	}
	router := setupRouterWithAuth(envCfg)

	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestWebAuthMiddleware_AdminRequiresKey(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "secret-key",
		EnableWebUI:    true,
	}
	router := setupRouterWithAuth(envCfg)

	t.Run("missing key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/admin/config/save", nil)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("correct key allows access", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/admin/config/save", nil)
		req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestWebAuthMiddleware_DevInfoRequiresKeyInDevelopment(t *testing.T) {
	envCfg := &config.EnvConfig{
		Env:            "development",
		ProxyAccessKey: "secret-key",
		EnableWebUI:    true,
	}
	router := setupRouterWithAuth(envCfg)

	t.Run("missing key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/admin/dev/info", nil)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("correct key allows access", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/admin/dev/info", nil)
		req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestWebAuthMiddleware_AllowsV1BetaRoutesWhenWebUIDisabled(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "secret-key",
		EnableWebUI:    false,
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebAuthMiddleware(envCfg, nil))

	r.POST("/v1beta/models/*modelAction", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.0-flash:generateContent", nil)
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestWebAuthMiddleware_ExtraProxyKeysDoNotGrantAdminAccess(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey:       "primary-key",
		ExtraProxyAccessKeys: []string{"extra-key"},
		AdminAccessKey:       "admin-key",
		EnableWebUI:          true,
	}
	router := setupRouterWithAuth(envCfg)

	t.Run("extra proxy key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", "extra-key")
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("primary proxy key returns 401 when extra keys exist", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", "primary-key")
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("admin key allows access", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", "admin-key")
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestProxyAuthMiddleware_AllowsExtraProxyKeys(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey:       "primary-key",
		ExtraProxyAccessKeys: []string{"extra-a", "extra-b"},
	}
	router := setupRouterWithProxyAuth(envCfg)

	tests := []struct {
		name       string
		headerName string
		key        string
		wantStatus int
	}{
		{name: "primary x-api-key", headerName: "x-api-key", key: "primary-key", wantStatus: http.StatusOK},
		{name: "extra authorization bearer", headerName: "Authorization", key: "Bearer extra-a", wantStatus: http.StatusOK},
		{name: "extra gemini header", headerName: "x-goog-api-key", key: "extra-b", wantStatus: http.StatusOK},
		{name: "wrong key", headerName: "x-api-key", key: "wrong", wantStatus: http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			req.Header.Set(tt.headerName, tt.key)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantStatus)
			}
		})
	}
}

// setupRouterForPathPolicy 按 main.go 的注册方式搭一个最小路由：
// 同时存在不带前缀和带单段路由前缀（/:routePrefix）的代理、健康检查与管理端点，
// 用于验证 WebAuthMiddleware 对各类路径的放行/鉴权策略。
func setupRouterForPathPolicy(envCfg *config.EnvConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebAuthMiddleware(envCfg, nil))

	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.GET("/health", ok)
	r.POST("/v1/messages", ok)
	r.GET("/assets/:file", func(c *gin.Context) {
		c.String(http.StatusOK, "asset:"+c.Param("file"))
	})
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		r.Handle(method, "/:routePrefix/health", ok)
		r.Handle(method, "/:routePrefix/v1/messages", ok)
		r.Handle(method, "/:routePrefix/v1beta/models/*modelAction", ok)
		r.Handle(method, "/api/messages/channels/:id/keys/:key", ok)
		r.Handle(method, "/admin/config/:name", ok)
	}

	return r
}

func TestWebAuthMiddleware_PrefixedProxyRoutesWhenWebUIDisabled(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "secret-key",
		AdminAccessKey: "admin-key",
		EnableWebUI:    false,
	}
	router := setupRouterForPathPolicy(envCfg)

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
	}{
		{name: "带前缀的 v1 代理端点放行", method: http.MethodPost, path: "/foo/v1/messages", wantStatus: http.StatusOK},
		{name: "带前缀的 v1beta 代理端点放行", method: http.MethodPost, path: "/foo/v1beta/models/gemini-2.0-flash:generateContent", wantStatus: http.StatusOK},
		{name: "带前缀的健康检查放行", method: http.MethodGet, path: "/foo/health", wantStatus: http.StatusOK},
		{name: "不带前缀的代理端点放行", method: http.MethodPost, path: "/v1/messages", wantStatus: http.StatusOK},
		{name: "不带前缀的健康检查放行", method: http.MethodGet, path: "/health", wantStatus: http.StatusOK},
		{name: "api 作为前缀不按代理放行", method: http.MethodPost, path: "/api/v1/messages", wantStatus: http.StatusUnauthorized},
		{name: "admin 作为前缀不按代理放行", method: http.MethodPost, path: "/admin/v1/messages", wantStatus: http.StatusUnauthorized},
		{name: "带 api 前缀的健康检查不按代理放行", method: http.MethodGet, path: "/api/health", wantStatus: http.StatusUnauthorized},
		{name: "带 admin 前缀的健康检查不按代理放行", method: http.MethodGet, path: "/admin/health", wantStatus: http.StatusUnauthorized},
		{name: "第二段不是 v1/v1beta 不放行", method: http.MethodPost, path: "/foo/v10/messages", wantStatus: http.StatusNotFound},
		{name: "裸 /foo/v1 不是已注册的代理端点", method: http.MethodPost, path: "/foo/v1", wantStatus: http.StatusNotFound},
		{name: "带前缀的 health 子路径不按健康检查放行", method: http.MethodGet, path: "/foo/healthz", wantStatus: http.StatusNotFound},
		{name: "空前缀不按代理放行", method: http.MethodPost, path: "//v1/messages", wantStatus: http.StatusNotFound},
		{name: "其余页面路径仍返回 404", method: http.MethodGet, path: "/dashboard", wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("%s %s status = %d, want %d", tt.method, tt.path, w.Code, tt.wantStatus)
			}
		})
	}
}

func TestWebAuthMiddleware_ManagementPathAlwaysRequiresKey(t *testing.T) {
	const adminKey = "admin-key"

	tests := []struct {
		name       string
		enableWeb  bool
		method     string
		path       string
		apiKey     string
		wantStatus int
	}{
		// 静态后缀不能让管理路径跳过鉴权
		{name: "以 .js 结尾的管理路径无密钥返回 401", enableWeb: true, method: http.MethodDelete, path: "/api/messages/channels/0/keys/sk-test.js", wantStatus: http.StatusUnauthorized},
		{name: "以 .js 结尾的管理路径错误密钥返回 401", enableWeb: true, method: http.MethodDelete, path: "/api/messages/channels/0/keys/sk-test.js", apiKey: "wrong", wantStatus: http.StatusUnauthorized},
		{name: "api 下的伪静态资源返回 401", enableWeb: true, method: http.MethodGet, path: "/api/assets/app.js", wantStatus: http.StatusUnauthorized},
		{name: "admin 下的伪静态资源返回 401", enableWeb: true, method: http.MethodGet, path: "/admin/config/save.css", wantStatus: http.StatusUnauthorized},
		{name: "含 /assets/ 的管理路径返回 401", enableWeb: true, method: http.MethodGet, path: "/api/assets/app.png", wantStatus: http.StatusUnauthorized},
		{name: "纯 API 模式下以 .js 结尾的管理路径同样返回 401", enableWeb: false, method: http.MethodDelete, path: "/api/messages/channels/0/keys/sk-test.js", wantStatus: http.StatusUnauthorized},
		{name: "管理路径带正确密钥可访问", enableWeb: true, method: http.MethodDelete, path: "/api/messages/channels/0/keys/sk-test.js", apiKey: adminKey, wantStatus: http.StatusOK},
		{name: "纯 API 模式下管理路径带正确密钥仍返回 404", enableWeb: false, method: http.MethodDelete, path: "/api/messages/channels/0/keys/sk-test.js", apiKey: adminKey, wantStatus: http.StatusNotFound},
		// 非管理路径的静态资源保持免认证
		{name: "普通静态资源无需密钥", enableWeb: true, method: http.MethodGet, path: "/assets/app.js", wantStatus: http.StatusOK},
		{name: "普通静态资源路径带 api 字样但不在前缀位置仍免认证", enableWeb: true, method: http.MethodGet, path: "/assets/api-client.js", wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envCfg := &config.EnvConfig{
				ProxyAccessKey: "secret-key",
				AdminAccessKey: adminKey,
				EnableWebUI:    tt.enableWeb,
			}
			router := setupRouterForPathPolicy(envCfg)

			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.apiKey != "" {
				req.Header.Set("x-api-key", tt.apiKey)
			}
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("%s %s (key=%q) status = %d, want %d", tt.method, tt.path, tt.apiKey, w.Code, tt.wantStatus)
			}
		})
	}
}

func TestIsStaticResource(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "assets 目录", path: "/assets/index-abc.js", want: true},
		{name: "根目录图标", path: "/favicon.ico", want: true},
		{name: "字体", path: "/fonts/inter.woff2", want: true},
		{name: "SPA 页面", path: "/dashboard", want: false},
		{name: "管理 API", path: "/api/channels", want: false},
		{name: "以 js 结尾的管理 API", path: "/api/channels/0/keys/sk.js", want: false},
		{name: "以 js 结尾的 admin 路径", path: "/admin/config/save.js", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isStaticResource(tt.path); got != tt.want {
				t.Fatalf("isStaticResource(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsPublicProxyPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "健康检查", path: "/health", want: true},
		{name: "v1 代理端点", path: "/v1/messages", want: true},
		{name: "v1beta 代理端点", path: "/v1beta/models/gemini-2.0-flash:generateContent", want: true},
		{name: "带前缀的 v1 代理端点", path: "/ccx/v1/responses/compact", want: true},
		{name: "带前缀的 v1beta 代理端点", path: "/ccx/v1beta/models/gemini-2.0-flash:generateContent", want: true},
		{name: "带前缀的健康检查", path: "/ccx/health", want: true},
		{name: "api 前缀不是代理端点", path: "/api/v1/messages", want: false},
		{name: "admin 前缀不是代理端点", path: "/admin/v1beta/models/x:generateContent", want: false},
		{name: "api 前缀的健康检查不是公开端点", path: "/api/health", want: false},
		{name: "admin 前缀的健康检查不是公开端点", path: "/admin/health", want: false},
		{name: "以 api 开头的渠道前缀仍是代理端点", path: "/apis/v1/messages", want: true},
		{name: "以 admin 开头的渠道前缀仍是代理端点", path: "/admin2/v1beta/models/x:generateContent", want: true},
		{name: "v10 不是 v1", path: "/ccx/v10/messages", want: false},
		{name: "v1betaX 不是 v1beta", path: "/ccx/v1betaX/models/x:generateContent", want: false},
		{name: "只有两段且第二段为 v1", path: "/ccx/v1", want: false},
		{name: "三段以上才匹配前缀形式", path: "/ccx/other/v1/messages", want: false},
		{name: "空前缀", path: "//v1/messages", want: false},
		{name: "两段页面路径", path: "/ccx/dashboard", want: false},
		{name: "根路径", path: "/", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPublicProxyPath(tt.path); got != tt.want {
				t.Fatalf("isPublicProxyPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestProxyAuthMiddleware_QueryKeyIsNotAccepted(t *testing.T) {
	envCfg := &config.EnvConfig{ProxyAccessKey: "secret-key"}
	router := setupRouterWithProxyAuth(envCfg)

	tests := []struct {
		name      string
		path      string
		headerKey string
		want      int
	}{
		{name: "query key 不作为凭证", path: "/v1/messages?key=secret-key", want: http.StatusUnauthorized},
		{name: "query api_key 不作为凭证", path: "/v1/messages?api_key=secret-key", want: http.StatusUnauthorized},
		{name: "header key 正常通过", path: "/v1/messages?key=secret-key", headerKey: "secret-key", want: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, nil)
			if tt.headerKey != "" {
				req.Header.Set("x-api-key", tt.headerKey)
			}
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			if w.Code != tt.want {
				t.Fatalf("%s status = %d, want %d", tt.path, w.Code, tt.want)
			}
		})
	}
}
