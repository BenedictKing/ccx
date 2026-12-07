package responses

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/session"
)

// 跨协议：Responses 客户端经其他协议上游失败时，错误体按 OpenAI 风格包装并保留状态码与上游原始 message；
// 不可 failover 的终态错误与全部渠道失败后的最后一次上游错误使用同一规则；Responses 原生上游的错误体字节不变。
func TestResponsesHandler_UpstreamErrorFollowsClientProtocol(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)
	cases := []struct {
		name        string
		serviceType string
		status      int
		upstream    string
		want        string
	}{
		{
			name:        "Claude 上游终态 400 包装为 OpenAI 风格",
			serviceType: "claude",
			status:      400,
			upstream:    `{"type":"error","error":{"type":"invalid_request_error","message":"tools.0.name: Field required"},"request_id":"req_1"}`,
			want:        `{"error":{"code":null,"message":"tools.0.name: Field required","param":null,"type":"invalid_request_error"}}`,
		},
		{
			name:        "Claude 上游 500 全部渠道失败后包装为 OpenAI 风格",
			serviceType: "claude",
			status:      500,
			upstream:    `{"type":"error","error":{"type":"api_error","message":"Internal server error"}}`,
			want:        `{"error":{"code":null,"message":"Internal server error","param":null,"type":"api_error"}}`,
		},
		{
			name:        "Gemini 上游 429 全部渠道失败后包装为 OpenAI 风格",
			serviceType: "gemini",
			status:      429,
			upstream:    `{"error":{"code":429,"message":"Resource has been exhausted","status":"RESOURCE_EXHAUSTED"}}`,
			want:        `{"error":{"code":"RESOURCE_EXHAUSTED","message":"Resource has been exhausted","param":null,"type":"rate_limit_error"}}`,
		},
		{
			name:        "Responses 原生上游 400 保持原样",
			serviceType: "responses",
			status:      400,
			upstream:    `{"error":{"message":"Missing required parameter: 'input'.","type":"invalid_request_error","param":"input","code":"missing_required_parameter"}}`,
			want:        `{"error":{"message":"Missing required parameter: 'input'.","type":"invalid_request_error","param":"input","code":"missing_required_parameter"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.upstream)
			}))
			defer upstream.Close()

			router := newResponsesTestRouter(t, config.UpstreamConfig{
				Name: "cross-protocol-error", ServiceType: tc.serviceType, BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"sk-test"}, CircuitBreakerDisabled: true,
			}, sessionManager)
			result := performResponsesHandlerRequest(t, router, `{"model":"gpt-5","input":"hello"}`)
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", result.Code, tc.status, result.Body.String())
			}
			if result.Body.String() != tc.want {
				t.Fatalf("错误体不符合入口协议结构\n got: %s\nwant: %s", result.Body.String(), tc.want)
			}
		})
	}
}
