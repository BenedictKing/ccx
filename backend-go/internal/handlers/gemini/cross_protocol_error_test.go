package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

// 跨协议：Gemini 客户端经其他协议上游失败时，错误体按 Google 的 error.code/message/status 结构包装，
// 保留状态码与上游原始 message；不可 failover 的终态错误与全部 Key 失败后的最后一次上游错误使用同一规则；
// Gemini 原生上游的错误体字节不变。
func TestGeminiHandler_UpstreamErrorFollowsClientProtocol(t *testing.T) {
	cases := []struct {
		name        string
		serviceType string
		status      int
		upstream    string
		want        string
	}{
		{
			name:        "OpenAI 上游终态 400 包装为 Gemini 风格",
			serviceType: "openai",
			status:      400,
			upstream:    `{"error":{"message":"Invalid 'messages[0].role': string enum expected","type":"invalid_request_error","param":null,"code":null}}`,
			want:        `{"error":{"code":400,"message":"Invalid 'messages[0].role': string enum expected","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:        "Claude 上游 429 全部 Key 失败后包装为 Gemini 风格",
			serviceType: "claude",
			status:      429,
			upstream:    `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization's rate limit"}}`,
			want:        `{"error":{"code":429,"message":"This request would exceed your organization's rate limit","status":"RESOURCE_EXHAUSTED"}}`,
		},
		{
			name:        "Gemini 原生上游 400 保持原样",
			serviceType: "gemini",
			status:      400,
			upstream:    `{"error":{"code":400,"message":"* GenerateContentRequest.contents: contents is not specified","status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest"}]}}`,
			want:        `{"error":{"code":400,"message":"* GenerateContentRequest.contents: contents is not specified","status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest"}]}}`,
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

			router := newGeminiTestRouter(t, config.UpstreamConfig{
				Name: "cross-protocol-error", ServiceType: tc.serviceType, BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"sk-test"}, CircuitBreakerDisabled: true,
			})
			result := performGeminiHandlerRequest(t, router, "gemini-2.5-pro", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
			if result.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", result.Code, tc.status, result.Body.String())
			}
			if result.Body.String() != tc.want {
				t.Fatalf("错误体不符合入口协议结构\n got: %s\nwant: %s", result.Body.String(), tc.want)
			}
		})
	}
}
