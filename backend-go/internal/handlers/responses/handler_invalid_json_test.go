package responses

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/gin-gonic/gin"
)

// 非法 JSON 请求体必须在选渠前按 OpenAI 风格错误体返回 400，且不产生任何上游调用。
func TestResponsesHandler_InvalidJSONReturns400BeforeUpstream(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "截断的 JSON", body: `{"model":"gpt-5","input":"hello"`},
		{name: "非 JSON 文本", body: `not json at all`},
		{name: "顶层是数组", body: `[{"role":"user","content":"hi"}]`},
		{name: "stream 类型非法", body: `{"model":"gpt-5","input":"hello","stream":"true"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","output":[]}`)
			}))
			defer upstream.Close()

			router := newResponsesTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "responses"}, nil)
			w := performResponsesHandlerRequest(t, router, tt.body)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body=%s", w.Code, w.Body.String())
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("非法 JSON 不应产生上游调用, got %d", got)
			}
			body := w.Body.String()
			for _, want := range []string{`"type":"invalid_request_error"`, `"code":"invalid_json"`, "Invalid request body"} {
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

// 空请求体不属于 JSON 解析失败：保持既有处理，不走上文新增的 400 分支。
func TestResponsesHandler_EmptyBodyKeepsExistingBehavior(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","output":[]}`)
	}))
	defer upstream.Close()

	router := newResponsesTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "responses"}, nil)
	w := performResponsesHandlerRequest(t, router, "")

	if strings.Contains(w.Body.String(), "Invalid request body") {
		t.Fatalf("空请求体不应按 JSON 非法返回, got %d %s", w.Code, w.Body.String())
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("缺少 model 的空请求不应到达上游, got %d", got)
	}
}

// compact 有独立处理器，非法 JSON 的既有行为不受主入口改动影响。
func TestResponsesCompact_InvalidJSONKeepsExistingResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := setupResponsesTestConfigManager(t, []config.UpstreamConfig{})
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		session.NewTraceAffinityManager(),
		nil,
	)
	router := gin.New()
	router.POST("/v1/responses/compact", CompactHandler(&config.EnvConfig{ProxyAccessKey: "secret-key"}, cfgManager, nil, channelScheduler))

	req := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(`{"model":`))
	req.Header.Set("x-api-key", "secret-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if strings.Contains(w.Body.String(), "Invalid request body") || strings.Contains(w.Body.String(), `"code":"invalid_json"`) {
		t.Fatalf("compact 不应套用主入口的 JSON 400 格式, got %d %s", w.Code, w.Body.String())
	}
}
