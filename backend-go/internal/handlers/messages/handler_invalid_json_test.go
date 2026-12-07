package messages

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// 非法 JSON 请求体必须在选渠前按 Claude 风格错误体返回 400，且不产生任何上游调用。
func TestMessagesHandler_InvalidJSONReturns400BeforeUpstream(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "截断的 JSON", body: `{"model":"claude-x","messages":[`},
		{name: "非 JSON 文本", body: `not json at all`},
		{name: "顶层是数组", body: `[{"role":"user","content":"hi"}]`},
		{name: "model 类型非法", body: `{"model":123,"messages":[{"role":"user","content":"hi"}]}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"hi"}]}`)
			}))
			defer upstream.Close()

			router := newMessagesTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "claude"})
			w := performMessagesHandlerRequest(t, router, tt.body)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body=%s", w.Code, w.Body.String())
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("非法 JSON 不应产生上游调用, got %d", got)
			}
			body := w.Body.String()
			for _, want := range []string{`"type":"error"`, `"type":"invalid_request_error"`, "Invalid request body"} {
				if !strings.Contains(body, want) {
					t.Fatalf("错误体应包含 %s, got %s", want, body)
				}
			}
			if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("Content-Type = %q, want application/json", w.Header().Get("Content-Type"))
			}
		})
	}
}

// 空请求体不属于 JSON 解析失败：保持既有透传处理，不走上文新增的 400 分支。
func TestMessagesHandler_EmptyBodyKeepsExistingBehavior(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"hi"}]}`)
	}))
	defer upstream.Close()

	router := newMessagesTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "claude"})
	w := performMessagesHandlerRequest(t, router, "")

	if strings.Contains(w.Body.String(), "Invalid request body") {
		t.Fatalf("空请求体不应按 JSON 非法返回, got %d %s", w.Code, w.Body.String())
	}
}

// count_tokens 有独立处理器，非法 JSON 的既有 400 行为不受主入口改动影响。
func TestMessagesCountTokens_InvalidJSONKeepsExisting400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/v1/messages/count_tokens", CountTokensHandler(&config.EnvConfig{ProxyAccessKey: "secret-key", MaxRequestBodySize: 1 << 20}, nil, nil))

	req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(`{"model":`))
	req.Header.Set("x-api-key", "secret-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Invalid JSON") {
		t.Fatalf("count_tokens 非法 JSON 响应 = %d %s, want 400 Invalid JSON", w.Code, w.Body.String())
	}
}
