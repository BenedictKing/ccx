package middleware

import (
	"log"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// WebAuthMiddleware Web 访问控制中间件
func WebAuthMiddleware(envCfg *config.EnvConfig, cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		// OPTIONS 预检请求直接放行（浏览器 CORS 预检不携带自定义 header，不应要求认证）
		if c.Request.Method == "OPTIONS" {
			c.Next()
			return
		}

		// 代理端点与公开健康检查直接放行：/v1/...、/v1beta/...、/health，
		// 以及带单段路由前缀的同形路径（main.go 另注册了 /:routePrefix/...）。
		if isPublicProxyPath(path) {
			c.Next()
			return
		}

		// 管理 API + 管理端点一律先鉴权：必须先于静态资源和“Web界面已禁用”的放行/拦截规则，
		// 否则 /api/.../x.js 这类路径会因后缀被判成静态资源而跳过认证。
		isManagement := isManagementPath(path)
		if isManagement {
			providedKey := getAPIKey(c)

			// 记录认证尝试
			clientIP := c.ClientIP()
			timestamp := time.Now().Format(time.RFC3339)

			if !envCfg.IsValidAdminAccessKey(providedKey) {
				// 认证失败 - 记录详细日志
				reason := "密钥无效"
				if providedKey == "" {
					reason = "密钥缺失"
				}
				log.Printf("[Auth-Failed] IP: %s | Path: %s | Time: %s | Reason: %s",
					clientIP, path, timestamp, reason)

				c.JSON(401, gin.H{
					"error":   "Unauthorized",
					"message": "Invalid or missing access key",
				})
				c.Abort()
				return
			}

			// 认证成功 - 记录日志(可选，根据日志级别)
			// 如果启用了 QuietPollingLogs，则静默轮询端点日志
			if envCfg.ShouldLog("info") && !(envCfg.QuietPollingLogs && isPollingEndpoint(path)) {
				log.Printf("[Auth-Success] IP: %s | Path: %s | Time: %s", clientIP, path, timestamp)
			}
		}

		// 静态资源文件直接放行（管理路径已在 isStaticResource 内排除，不会走到这里）
		if isStaticResource(path) {
			c.Next()
			return
		}

		// 如果禁用了 Web UI，返回 404（管理路径鉴权通过后同样落到这里）
		if !envCfg.EnableWebUI {
			c.JSON(404, gin.H{
				"error":   "Web界面已禁用",
				"message": "此服务器运行在纯API模式下，请通过API端点访问服务",
			})
			c.Abort()
			return
		}

		// SPA 页面路由直接交给前端处理，但需要排除 /api* 路径
		if path == "/" || path == "/index.html" || (!strings.Contains(path, ".") && !isManagement) {
			c.Next()
			return
		}

		c.Next()
	}
}

// isManagementPath 判断是否为管理 API 或管理端点路径。
// 沿用 /api、/admin 的前缀匹配（包含其子路径）：宁可多鉴权，也不给管理接口留缺口。
func isManagementPath(path string) bool {
	return strings.HasPrefix(path, "/api") || strings.HasPrefix(path, "/admin")
}

// isPublicProxyPath 判断是否为免 Web 访问控制的代理端点或健康检查路径：
//   - /health、/v1/...、/v1beta/...
//   - 带单段路由前缀的同形路径 /<prefix>/health、/<prefix>/v1/...、/<prefix>/v1beta/...
//
// 前缀段为 api 或 admin 的路径不属于代理端点，必须回到管理鉴权。
func isPublicProxyPath(path string) bool {
	if path == "/health" {
		return true
	}
	if strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1beta/") {
		return true
	}
	return isPrefixedProxyPath(path)
}

// isPrefixedProxyPath 识别 /<prefix>/v1/...、/<prefix>/v1beta/... 和 /<prefix>/health。
func isPrefixedProxyPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/")
	if !ok {
		return false
	}
	prefix, remainder, found := strings.Cut(rest, "/")
	// 只排除恰好为 api / admin 的前缀段：apis、admin2 这类渠道前缀仍是代理端点。
	if !found || prefix == "" || prefix == "api" || prefix == "admin" {
		return false
	}
	if remainder == "health" {
		return true
	}
	return strings.HasPrefix(remainder, "v1/") || strings.HasPrefix(remainder, "v1beta/")
}

// isPollingEndpoint 判断是否为轮询端点（前缀匹配，兼容 query string 和尾部斜杠）
// 复用 defaultSkipPrefixes 保持与 FilteredLogger 一致
func isPollingEndpoint(path string) bool {
	// 移除 query string
	if idx := strings.Index(path, "?"); idx != -1 {
		path = path[:idx]
	}
	// 移除尾部斜杠
	path = strings.TrimSuffix(path, "/")

	// 复用 logger.go 中的 defaultSkipPrefixes
	for _, prefix := range defaultSkipPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// isStaticResource 判断是否为静态资源。
// 管理路径（/api、/admin 及其子路径）永远不算静态资源，避免按后缀匹配绕过管理鉴权。
func isStaticResource(path string) bool {
	if isManagementPath(path) {
		return false
	}

	staticExtensions := []string{
		"/assets/", ".css", ".js", ".ico", ".png", ".jpg",
		".gif", ".svg", ".woff", ".woff2", ".ttf", ".eot",
	}

	for _, ext := range staticExtensions {
		if strings.HasPrefix(path, ext) || strings.HasSuffix(path, ext) {
			return true
		}
	}

	return false
}

// getAPIKey 获取 API 密钥
func getAPIKey(c *gin.Context) string {
	// 从 header 获取
	if key := c.GetHeader("x-api-key"); key != "" {
		return key
	}

	if auth := c.GetHeader("Authorization"); auth != "" {
		// 移除 Bearer 前缀
		return strings.TrimPrefix(auth, "Bearer ")
	}

	// 支持 Gemini SDK 的 x-goog-api-key 头部
	if key := c.GetHeader("x-goog-api-key"); key != "" {
		return key
	}

	return ""
}

// ProxyAuthMiddleware 代理访问控制中间件
func ProxyAuthMiddleware(envCfg *config.EnvConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		providedKey := getAPIKey(c)

		if !envCfg.IsValidProxyAccessKey(providedKey) {
			if envCfg.ShouldLog("warn") {
				log.Printf("[Auth-Failed] 代理访问密钥验证失败 - IP: %s", c.ClientIP())
			}

			c.JSON(401, gin.H{
				"error": "Invalid proxy access key",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}
