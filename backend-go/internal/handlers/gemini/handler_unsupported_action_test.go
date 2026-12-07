package gemini

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/types"
)

const geminiActionRequestBody = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`

// newGeminiActionUpstream 启动记录上游路径与查询串的假上游。
func newGeminiActionUpstream(t *testing.T, calls *atomic.Int32, lastPath *atomic.Value, lastQuery *atomic.Value) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		lastPath.Store(r.URL.Path)
		lastQuery.Store(r.URL.RawQuery)
		const payload = `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1,"totalTokenCount":4}}`
		if strings.HasSuffix(r.URL.Path, ":streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+payload+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	t.Cleanup(server.Close)
	return server
}

func performGeminiActionRequest(router http.Handler, modelAction string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/"+modelAction, strings.NewReader(geminiActionRequestBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "secret-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// 非生成类 action（countTokens / embedContent / 未知 action）不得被静默改写成生成请求：
// 在选渠前返回 Gemini 风格 404，且上游零调用。
func TestGeminiHandler_UnsupportedActionReturns404WithoutUpstream(t *testing.T) {
	tests := []struct {
		name   string
		action string
	}{
		{name: "countTokens", action: "countTokens"},
		{name: "embedContent", action: "embedContent"},
		{name: "未知 action", action: "predictLongRunning"},
		{name: "大小写不匹配", action: "GenerateContent"},
		{name: "带额外段", action: "streamGenerateContent:extra"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			var lastPath, lastQuery atomic.Value
			upstream := newGeminiActionUpstream(t, &calls, &lastPath, &lastQuery)
			router := newGeminiTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "gemini"})

			w := performGeminiActionRequest(router, "gemini-2.0-flash:"+tt.action)

			if w.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404, body=%s", w.Code, w.Body.String())
			}
			if got := calls.Load(); got != 0 {
				t.Fatalf("不支持的 action 不应产生上游调用, got %d (path=%v)", got, lastPath.Load())
			}
			var geminiErr types.GeminiError
			if err := json.Unmarshal(w.Body.Bytes(), &geminiErr); err != nil {
				t.Fatalf("错误体不是 Gemini 风格 JSON: %v, body=%s", err, w.Body.String())
			}
			if geminiErr.Error.Code != http.StatusNotFound || geminiErr.Error.Status != "NOT_FOUND" {
				t.Fatalf("错误体 code/status = %d/%q, want 404/NOT_FOUND, body=%s", geminiErr.Error.Code, geminiErr.Error.Status, w.Body.String())
			}
			if !strings.Contains(geminiErr.Error.Message, tt.action) {
				t.Fatalf("错误体应点名不支持的 action %q, got %s", tt.action, geminiErr.Error.Message)
			}
		})
	}
}

// generateContent / streamGenerateContent 继续正常代理，且是否流式由 action 决定。
func TestGeminiHandler_GenerateActionsStillProxied(t *testing.T) {
	tests := []struct {
		name         string
		modelAction  string
		wantUpstream string
		wantQuery    string
	}{
		{name: "generateContent", modelAction: "gemini-2.0-flash:generateContent", wantUpstream: "/v1beta/models/gemini-2.0-flash:generateContent", wantQuery: ""},
		{name: "streamGenerateContent", modelAction: "gemini-2.0-flash:streamGenerateContent?alt=sse", wantUpstream: "/v1beta/models/gemini-2.0-flash:streamGenerateContent", wantQuery: "alt=sse"},
		{name: "无 action 沿用非流式生成", modelAction: "gemini-2.0-flash", wantUpstream: "/v1beta/models/gemini-2.0-flash:generateContent", wantQuery: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			var lastPath, lastQuery atomic.Value
			upstream := newGeminiActionUpstream(t, &calls, &lastPath, &lastQuery)
			router := newGeminiTestRouter(t, config.UpstreamConfig{BaseURL: upstream.URL, APIKeys: []string{"key"}, ServiceType: "gemini"})

			w := performGeminiActionRequest(router, tt.modelAction)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("上游调用次数 = %d, want 1", got)
			}
			if got, _ := lastPath.Load().(string); got != tt.wantUpstream {
				t.Fatalf("上游路径 = %q, want %q", got, tt.wantUpstream)
			}
			if got, _ := lastQuery.Load().(string); got != tt.wantQuery {
				t.Fatalf("上游查询串 = %q, want %q", got, tt.wantQuery)
			}
			if !strings.Contains(w.Body.String(), `"finishReason":"STOP"`) {
				t.Fatalf("生成结果应透传给客户端, body=%s", w.Body.String())
			}
		})
	}
}

func TestExtractModelAction(t *testing.T) {
	tests := []struct {
		param string
		want  string
	}{
		{param: "gemini-2.0-flash:generateContent", want: "generateContent"},
		{param: "gemini-2.0-flash:streamGenerateContent", want: "streamGenerateContent"},
		{param: "gemini-2.0-flash:countTokens", want: "countTokens"},
		{param: "gemini-2.0-flash", want: ""},
		{param: "", want: ""},
	}
	for _, tt := range tests {
		if got := extractModelAction(tt.param); got != tt.want {
			t.Errorf("extractModelAction(%q) = %q, want %q", tt.param, got, tt.want)
		}
	}
}
