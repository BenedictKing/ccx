package messages

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

func geminiStreamErrorChunk(errorJSON string) string {
	return "data: " + errorJSON + "\n\n"
}

// 回归：Gemini 上游转 Messages 时，HTTP 200 流内的 {"error":{...}} 曾被当作没有 candidates 的
// 普通 chunk 跳过，最终按空响应 failover：不拉黑 Key，客户端只拿到丢失原文的 503。
func TestMessagesStreamInBandErrorFromGeminiUpstream(t *testing.T) {
	tests := []struct {
		name            string
		upstreamError   string
		wantStatus      int // 0 表示接受任意 5xx（单渠道 500 / 多渠道 503）
		wantBodyParts   []string
		wantBlacklist   string // 期望拉黑原因，空表示不拉黑
		wantKeyFailed   bool
		wantCallsPerKey map[string]int32
	}{
		{
			name:            "UNAUTHENTICATED 拉黑 Key 并保留原文",
			upstreamError:   `{"error":{"code":401,"message":"Request had invalid authentication credentials. Expected OAuth 2 access token.","status":"UNAUTHENTICATED"}}`,
			wantCallsPerKey: map[string]int32{"gem-stream-a": 1, "gem-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"authentication_error"`, "Request had invalid authentication credentials"},
			wantBlacklist:   "authentication_error",
			wantKeyFailed:   true,
		},
		{
			// Gemini 对无效 API Key 的实际返回形态：status 是 INVALID_ARGUMENT，只能靠文案识别为认证错误。
			name:            "无效 API Key 文案按认证类拉黑",
			upstreamError:   `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`,
			wantCallsPerKey: map[string]int32{"gem-stream-a": 1, "gem-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"authentication_error"`, "API key not valid. Please pass a valid API key."},
			wantBlacklist:   "authentication_error",
			wantKeyFailed:   true,
		},
		{
			name:            "RESOURCE_EXHAUSTED 配额文案按余额类拉黑",
			upstreamError:   `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`,
			wantCallsPerKey: map[string]int32{"gem-stream-a": 1, "gem-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"insufficient_balance"`, "You exceeded your current quota"},
			wantBlacklist:   "insufficient_balance",
			wantKeyFailed:   true,
		},
		{
			name:            "UNAVAILABLE 不拉黑，可 failover，全部失败后返回原文",
			upstreamError:   `{"error":{"code":503,"message":"The service is currently unavailable.","status":"UNAVAILABLE"}}`,
			wantCallsPerKey: map[string]int32{"gem-stream-a": 1, "gem-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"UNAVAILABLE"`, "The service is currently unavailable."},
			wantKeyFailed:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := map[string]int32{}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls[r.Header.Get("x-goog-api-key")]++
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, geminiStreamErrorChunk(tt.upstreamError))
			}))
			defer upstream.Close()

			router, cfgManager, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{
				Name: "gemini-stream-error", ServiceType: "gemini", BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"gem-stream-a", "gem-stream-b"},
			})
			result := performMessagesStreamRequest(t, router)

			if tt.wantStatus != 0 && result.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", result.Code, tt.wantStatus, result.Body.String())
			}
			if tt.wantStatus == 0 && result.Code < 500 {
				t.Fatalf("status = %d, want 5xx, body = %s", result.Code, result.Body.String())
			}
			for _, part := range tt.wantBodyParts {
				if !strings.Contains(result.Body.String(), part) {
					t.Fatalf("响应应包含 %q（上游原始错误必须透传）, body = %s", part, result.Body.String())
				}
			}
			if strings.Contains(result.Body.String(), "API密钥都不可用") || strings.Contains(result.Body.String(), "渠道都不可用") {
				t.Fatalf("不应退化为丢失原文的通用错误, body = %s", result.Body.String())
			}
			var parsed struct {
				Type  string `json:"type"`
				Error struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(result.Body.Bytes(), &parsed); err != nil || parsed.Error.Message == "" {
				t.Fatalf("错误体应为 JSON 且带 error.message: err=%v body=%s", err, result.Body.String())
			}

			mu.Lock()
			gotCalls := make(map[string]int32, len(calls))
			for k, v := range calls {
				gotCalls[k] = v
			}
			mu.Unlock()
			for key, want := range tt.wantCallsPerKey {
				if gotCalls[key] != want {
					t.Fatalf("key %s 调用次数 = %d, want %d, calls = %v", key, gotCalls[key], want, gotCalls)
				}
			}

			cfg := cfgManager.GetConfig()
			blacklistReason := ""
			for _, disabled := range cfg.Upstream[0].DisabledAPIKeys {
				if disabled.Key == "gem-stream-a" {
					blacklistReason = disabled.Reason
				}
			}
			if blacklistReason != tt.wantBlacklist {
				t.Fatalf("gem-stream-a 拉黑原因 = %q, want %q", blacklistReason, tt.wantBlacklist)
			}
			for _, key := range []string{"gem-stream-a", "gem-stream-b"} {
				if got := cfgManager.IsKeyFailed(key, "Messages"); got != tt.wantKeyFailed {
					t.Fatalf("IsKeyFailed(%s) = %v, want %v", key, got, tt.wantKeyFailed)
				}
			}
		})
	}
}

// 首块内容之后才出现的流内错误：预检在提交前取回该错误并换 Key，
// 客户端只收到第二个 Key 的完整内容，不混入第一个 Key 的半截输出。
func TestMessagesStreamInBandErrorFromGeminiUpstreamAfterFirstContent(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int32{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("x-goog-api-key")
		mu.Lock()
		calls[key]++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if key == "gem-first" {
			_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"partial from the first key\"}]}}]}\n\n")
			_, _ = io.WriteString(w, geminiStreamErrorChunk(`{"error":{"code":500,"message":"Internal error encountered.","status":"INTERNAL"}}`))
			return
		}
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hello from the second key\"}]},\"finishReason\":\"STOP\"}]}\n\n")
	}))
	defer upstream.Close()

	router, _, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{
		Name: "gemini-stream-failover", ServiceType: "gemini", BaseURL: upstream.URL, Status: "active",
		APIKeys: []string{"gem-first", "gem-second"},
	})
	result := performMessagesStreamRequest(t, router)

	if result.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200（第二个 Key 正常）, body = %s", result.Code, result.Body.String())
	}
	if !strings.Contains(result.Body.String(), "hello from the second key") || !strings.Contains(result.Body.String(), "message_stop") {
		t.Fatalf("应返回第二个 Key 的正常内容, body = %s", result.Body.String())
	}
	if strings.Contains(result.Body.String(), "partial from the first key") {
		t.Fatalf("不应混入第一个 Key 的半截输出, body = %s", result.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if calls["gem-first"] != 1 || calls["gem-second"] != 1 {
		t.Fatalf("calls = %v, want 每个 Key 各 1 次（流内错误不做同 Key 重试）", calls)
	}
}
