package messages

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

// 跨协议：Messages 客户端经其他协议上游收到不可 failover 的 4xx 时，
// 错误体按 Claude 风格包装并保留状态码与上游原始 message；Claude 原生上游的错误体字节不变。
func TestMessagesHandler_UpstreamErrorFollowsClientProtocol(t *testing.T) {
	cases := []struct {
		name        string
		serviceType string
		status      int
		upstream    string
		want        string
	}{
		{
			name:        "OpenAI 上游 400 包装为 Claude 风格",
			serviceType: "openai",
			status:      400,
			upstream:    `{"error":{"message":"messages: at least one message is required","type":"invalid_request_error","param":null,"code":null}}`,
			want:        `{"error":{"message":"messages: at least one message is required","type":"invalid_request_error"},"type":"error"}`,
		},
		{
			name:        "Gemini 上游 400 包装为 Claude 风格",
			serviceType: "gemini",
			status:      400,
			upstream:    `{"error":{"code":400,"message":"Invalid value at 'contents[0].parts[0].text': cannot be empty","status":"INVALID_ARGUMENT"}}`,
			want:        `{"error":{"message":"Invalid value at 'contents[0].parts[0].text': cannot be empty","type":"invalid_request_error"},"type":"error"}`,
		},
		{
			name:        "Responses 上游 404 包装为 not_found_error",
			serviceType: "responses",
			status:      404,
			upstream:    `{"error":{"message":"The model ` + "`gpt-x`" + ` does not exist","type":"invalid_request_error","param":null,"code":"model_not_found"}}`,
			want:        `{"error":{"message":"The model ` + "`gpt-x`" + ` does not exist","type":"not_found_error"},"type":"error"}`,
		},
		{
			name:        "Claude 原生上游 400 保持原样",
			serviceType: "claude",
			status:      400,
			upstream:    `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"},"request_id":"req_1"}`,
			want:        `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"},"request_id":"req_1"}`,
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

			router := newMessagesTestRouter(t, config.UpstreamConfig{
				Name: "cross-protocol-error", ServiceType: tc.serviceType, BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"sk-test"}, CircuitBreakerDisabled: true,
			})
			result := performMessagesHandlerRequest(t, router, `{"model":"claude-sonnet-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", result.Code, tc.status, result.Body.String())
			}
			if result.Body.String() != tc.want {
				t.Fatalf("错误体不符合入口协议结构\n got: %s\nwant: %s", result.Body.String(), tc.want)
			}
		})
	}
}
