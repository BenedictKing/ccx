package common

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

// 跨协议时上游错误体按入口协议的错误结构包装：保留状态码与原始 message。
func TestUpstreamErrorBodyForClient_CrossProtocolWrapping(t *testing.T) {
	openAIError := `{"error":{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error","param":null,"code":"context_length_exceeded"}}`
	geminiError := func(code int, status, message string) string {
		return `{"error":{"code":` + strconv.Itoa(code) + `,"message":"` + message + `","status":"` + status + `"}}`
	}
	claudeError := `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization's rate limit"}}`

	tests := []struct {
		name       string
		kind       scheduler.ChannelKind
		service    string
		status     int
		body       string
		wantFields map[string]any // 顶层字段
		wantInner  map[string]any // error 对象字段
	}{
		// Messages 入口：Claude 风格，type 按状态码映射
		{name: "Messages 经 OpenAI 上游 400", kind: scheduler.ChannelKindMessages, service: "openai", status: 400, body: openAIError,
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "invalid_request_error", "message": "This model's maximum context length is 8192 tokens"}},
		{name: "Messages 经 Gemini 上游 401", kind: scheduler.ChannelKindMessages, service: "gemini", status: 401, body: geminiError(401, "UNAUTHENTICATED", "API key not valid."),
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "authentication_error", "message": "API key not valid."}},
		{name: "Messages 经 Gemini 上游 429", kind: scheduler.ChannelKindMessages, service: "gemini", status: 429, body: geminiError(429, "RESOURCE_EXHAUSTED", "Quota exceeded."),
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "rate_limit_error", "message": "Quota exceeded."}},
		{name: "Messages 经 Responses 上游 404", kind: scheduler.ChannelKindMessages, service: "responses", status: 404, body: openAIError,
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "not_found_error", "message": "This model's maximum context length is 8192 tokens"}},
		{name: "Messages 经 OpenAI 上游 503", kind: scheduler.ChannelKindMessages, service: "openai", status: 503, body: openAIError,
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "api_error", "message": "This model's maximum context length is 8192 tokens"}},
		{name: "Messages 经 Claude 兼容中转的 Copilot 上游 529", kind: scheduler.ChannelKindMessages, service: "copilot", status: 529, body: openAIError,
			wantFields: map[string]any{"type": "error"},
			wantInner:  map[string]any{"type": "overloaded_error", "message": "This model's maximum context length is 8192 tokens"}},

		// Chat / Responses 入口：OpenAI 风格
		{name: "Chat 经 Claude 上游 429 保留上游 type", kind: scheduler.ChannelKindChat, service: "claude", status: 429, body: claudeError,
			wantInner: map[string]any{"message": "This request would exceed your organization's rate limit", "type": "rate_limit_error", "param": nil, "code": nil}},
		{name: "Chat 经 Gemini 上游 429 按状态码补 type 并以 status 作 code", kind: scheduler.ChannelKindChat, service: "gemini", status: 429, body: geminiError(429, "RESOURCE_EXHAUSTED", "Quota exceeded."),
			wantInner: map[string]any{"message": "Quota exceeded.", "type": "rate_limit_error", "param": nil, "code": "RESOURCE_EXHAUSTED"}},
		{name: "Chat 经 Responses 上游 400 保留 code", kind: scheduler.ChannelKindChat, service: "responses", status: 400, body: openAIError,
			wantInner: map[string]any{"message": "This model's maximum context length is 8192 tokens", "type": "invalid_request_error", "param": nil, "code": "context_length_exceeded"}},
		{name: "Responses 经 Claude 上游 401", kind: scheduler.ChannelKindResponses, service: "claude", status: 401, body: `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`,
			wantInner: map[string]any{"message": "invalid x-api-key", "type": "authentication_error", "param": nil, "code": nil}},
		{name: "Responses 经 Gemini 上游 503 按状态码补 type", kind: scheduler.ChannelKindResponses, service: "gemini", status: 503, body: geminiError(503, "UNAVAILABLE", "The service is currently unavailable."),
			wantInner: map[string]any{"message": "The service is currently unavailable.", "type": "server_error", "param": nil, "code": "UNAVAILABLE"}},

		// Gemini 入口：Google 规范状态名
		{name: "Gemini 经 OpenAI 上游 400", kind: scheduler.ChannelKindGemini, service: "openai", status: 400, body: openAIError,
			wantInner: map[string]any{"code": float64(400), "message": "This model's maximum context length is 8192 tokens", "status": "INVALID_ARGUMENT"}},
		{name: "Gemini 经 Claude 上游 401", kind: scheduler.ChannelKindGemini, service: "claude", status: 401, body: `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`,
			wantInner: map[string]any{"code": float64(401), "message": "invalid x-api-key", "status": "UNAUTHENTICATED"}},
		{name: "Gemini 经 Claude 上游 404", kind: scheduler.ChannelKindGemini, service: "claude", status: 404, body: `{"type":"error","error":{"type":"not_found_error","message":"model not found"}}`,
			wantInner: map[string]any{"code": float64(404), "message": "model not found", "status": "NOT_FOUND"}},
		{name: "Gemini 经 OpenAI 上游 429", kind: scheduler.ChannelKindGemini, service: "openai", status: 429, body: openAIError,
			wantInner: map[string]any{"code": float64(429), "message": "This model's maximum context length is 8192 tokens", "status": "RESOURCE_EXHAUSTED"}},
		{name: "Gemini 经 Claude 上游 503", kind: scheduler.ChannelKindGemini, service: "claude", status: 503, body: `{"type":"error","error":{"type":"api_error","message":"Overloaded"}}`,
			wantInner: map[string]any{"code": float64(503), "message": "Overloaded", "status": "UNAVAILABLE"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := UpstreamErrorBodyForClient(tt.kind, tt.service, tt.status, []byte(tt.body))
			if string(got) == tt.body {
				t.Fatalf("跨协议错误体应被重新包装，实际原样返回: %s", got)
			}
			var decoded map[string]any
			if err := json.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("包装结果不是合法 JSON: %v, body=%s", err, got)
			}
			for key, want := range tt.wantFields {
				if decoded[key] != want {
					t.Fatalf("字段 %s = %v，期望 %v, body=%s", key, decoded[key], want, got)
				}
			}
			inner, ok := decoded["error"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 error 对象, body=%s", got)
			}
			if len(inner) != len(tt.wantInner) {
				t.Fatalf("error 对象字段集合不符: got %v, want %v", inner, tt.wantInner)
			}
			for key, want := range tt.wantInner {
				if inner[key] != want {
					t.Fatalf("error.%s = %#v，期望 %#v, body=%s", key, inner[key], want, got)
				}
			}
		})
	}
}

// 原生同协议路径不包装：上游错误体字节不变。
func TestUpstreamErrorBodyForClient_NativePassthrough(t *testing.T) {
	bodies := []string{
		`{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required","request_id":"req_1"}}`,
		`{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`,
		`{"error":{"code":429,"message":"Quota exceeded.","status":"RESOURCE_EXHAUSTED","details":[{"reason":"RATE_LIMIT_EXCEEDED"}]}}`,
		`<html><body>502 Bad Gateway</body></html>`,
		``,
	}
	native := []struct {
		kind    scheduler.ChannelKind
		service string
	}{
		{scheduler.ChannelKindMessages, "claude"},
		{scheduler.ChannelKindChat, "openai"},
		{scheduler.ChannelKindResponses, "responses"},
		{scheduler.ChannelKindResponses, "copilot"},
		{scheduler.ChannelKindGemini, "gemini"},
		{scheduler.ChannelKindGemini, ""},      // 未填 serviceType 的渠道按原生处理
		{scheduler.ChannelKindChat, "unknown"}, // 未知类型不在跨协议包装范围内
		{scheduler.ChannelKindImages, "openai"},
		{scheduler.ChannelKindVectors, "openai"},
		{scheduler.ChannelKind(""), "openai"},
	}
	for _, n := range native {
		for _, status := range []int{400, 401, 429, 503} {
			for _, body := range bodies {
				got := UpstreamErrorBodyForClient(n.kind, n.service, status, []byte(body))
				if string(got) != body {
					t.Fatalf("原生路径 (%s/%s status=%d) 错误体被改写: %q → %q", n.kind, n.service, status, body, got)
				}
			}
		}
	}
}

// 上游错误体没有可识别的 message（HTML 错误页、纯文本）时，以原始正文作为 message。
func TestUpstreamErrorBodyForClient_FallsBackToRawBody(t *testing.T) {
	raw := "<html><head><title>502 Bad Gateway</title></head><body>502 Bad Gateway</body></html>"
	got := UpstreamErrorBodyForClient(scheduler.ChannelKindMessages, "openai", 502, []byte(raw))
	var decoded struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("包装结果不是合法 JSON: %v, body=%s", err, got)
	}
	if decoded.Type != "error" || decoded.Error.Type != "api_error" || decoded.Error.Message != raw {
		t.Fatalf("unexpected body: %s", got)
	}

	long := strings.Repeat("x", 5000)
	got = UpstreamErrorBodyForClient(scheduler.ChannelKindChat, "claude", 500, []byte(long))
	var chatErr struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(got, &chatErr); err != nil {
		t.Fatalf("包装结果不是合法 JSON: %v, body=%s", err, got)
	}
	if len(chatErr.Error.Message) > 4096+len("...(truncated)") || !strings.HasPrefix(chatErr.Error.Message, "xxxx") {
		t.Fatalf("超长正文应截断, message 长度 = %d", len(chatErr.Error.Message))
	}
}

// FailoverError 在全部候选失败时的写回：跨协议包装，原生保持既有的 JSON 重编码行为。
func TestHandleAllChannelsFailed_WrapsCrossProtocolError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	crossBody := `{"error":{"message":"The server had an error","type":"server_error","param":null,"code":null}}`
	nativeBody := `{"type":"error","error":{"type":"api_error","message":"The server had an error"}}`

	cases := []struct {
		name     string
		failover *FailoverError
		lastErr  error
		wantCode int
		wantBody string
	}{
		{
			name:     "跨协议：Messages 入口经 OpenAI 上游",
			failover: &FailoverError{Status: 500, Body: []byte(crossBody), Kind: scheduler.ChannelKindMessages, ServiceType: "openai"},
			wantCode: 500,
			wantBody: `{"type":"error","error":{"type":"api_error","message":"The server had an error"}}`,
		},
		{
			name:     "跨协议：Gemini 入口经 OpenAI 上游",
			failover: &FailoverError{Status: 500, Body: []byte(crossBody), Kind: scheduler.ChannelKindGemini, ServiceType: "openai"},
			wantCode: 500,
			wantBody: `{"error":{"code":500,"message":"The server had an error","status":"INTERNAL"}}`,
		},
		{
			name:     "原生：Responses 入口经 responses 上游保持原样重编码",
			failover: &FailoverError{Status: 500, Body: []byte(nativeBody), Kind: scheduler.ChannelKindResponses, ServiceType: "responses"},
			wantCode: 500,
			wantBody: nativeBody,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			HandleAllChannelsFailed(c, false, tc.failover, tc.lastErr, string(tc.failover.Kind))
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d, body = %s", w.Code, tc.wantCode, w.Body.String())
			}
			var got, want any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("响应不是合法 JSON: %v, body=%s", err, w.Body.String())
			}
			_ = json.Unmarshal([]byte(tc.wantBody), &want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("body = %s, want %s", w.Body.String(), tc.wantBody)
			}

			w2 := httptest.NewRecorder()
			c2, _ := gin.CreateTestContext(w2)
			c2.Request = httptest.NewRequest("POST", "/", nil)
			HandleAllKeysFailed(c2, false, tc.failover, tc.lastErr, string(tc.failover.Kind))
			if w2.Body.String() != w.Body.String() {
				t.Fatalf("单渠道全部失败与多渠道全部失败的错误体不一致: %s vs %s", w2.Body.String(), w.Body.String())
			}
		})
	}
}
