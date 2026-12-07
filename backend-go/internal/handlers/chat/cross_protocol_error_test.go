package chat

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

// 跨协议：Chat 客户端经其他协议上游失败时，错误体按 OpenAI 风格包装并保留状态码与上游原始 message；
// 不可 failover 的终态错误与全部 Key 失败后的最后一次上游错误使用同一规则；OpenAI 原生上游的错误体字节不变。
func TestChatHandler_UpstreamErrorFollowsClientProtocol(t *testing.T) {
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
			upstream:    `{"type":"error","error":{"type":"invalid_request_error","message":"input.length: Field required"},"request_id":"req_1"}`,
			want:        `{"error":{"code":null,"message":"input.length: Field required","param":null,"type":"invalid_request_error"}}`,
		},
		{
			name:        "Claude 上游 529 全部 Key 失败后包装为 OpenAI 风格",
			serviceType: "claude",
			status:      529,
			upstream:    `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			want:        `{"error":{"code":null,"message":"Overloaded","param":null,"type":"overloaded_error"}}`,
		},
		{
			name:        "Gemini 上游终态 400 包装为 OpenAI 风格",
			serviceType: "gemini",
			status:      400,
			upstream:    `{"error":{"code":400,"message":"* GenerateContentRequest.contents: contents is not specified","status":"INVALID_ARGUMENT"}}`,
			want:        `{"error":{"code":"INVALID_ARGUMENT","message":"* GenerateContentRequest.contents: contents is not specified","param":null,"type":"invalid_request_error"}}`,
		},
		{
			name:        "OpenAI 原生上游 400 保持原样",
			serviceType: "openai",
			status:      400,
			upstream:    `{"error":{"message":"Missing required parameter: 'messages'.","type":"invalid_request_error","param":"messages","code":"missing_required_parameter"}}`,
			want:        `{"error":{"message":"Missing required parameter: 'messages'.","type":"invalid_request_error","param":"messages","code":"missing_required_parameter"}}`,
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

			router := newChatTestRouter(t, config.UpstreamConfig{
				Name: "cross-protocol-error", ServiceType: tc.serviceType, BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"sk-test"}, CircuitBreakerDisabled: true,
			})
			result := performChatHandlerRequest(t, router, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", result.Code, tc.status, result.Body.String())
			}
			if result.Body.String() != tc.want {
				t.Fatalf("错误体不符合入口协议结构\n got: %s\nwant: %s", result.Body.String(), tc.want)
			}
		})
	}
}
