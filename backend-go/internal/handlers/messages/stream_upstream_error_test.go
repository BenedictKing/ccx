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
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/gin-gonic/gin"
)

func openAIContentChunk(text string) string {
	return "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":0,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"" + text + "\"}}]}\n\n"
}

func openAIStreamErrorChunk(errorJSON string) string {
	return "data: {\"error\":" + errorJSON + "}\n\n"
}

// newMessagesStreamErrorRouter 构造带 OpenAI 兼容上游的 Messages 入口，并返回用于断言的依赖。
func newMessagesStreamErrorRouter(t *testing.T, upstream config.UpstreamConfig) (*gin.Engine, *config.ConfigManager, *scheduler.ChannelScheduler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfgManager := setupMessagesTestConfigManager(t, []config.UpstreamConfig{upstream})
	messagesMetrics := metrics.NewMetricsManager()
	t.Cleanup(messagesMetrics.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		messagesMetrics,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		session.NewTraceAffinityManager(),
		nil,
	)
	envCfg := &config.EnvConfig{ProxyAccessKey: "secret-key", MaxRequestBodySize: 1024 * 1024}
	r := gin.New()
	r.POST("/v1/messages", Handler(envCfg, cfgManager, channelScheduler))
	return r, cfgManager, channelScheduler
}

func performMessagesStreamRequest(t *testing.T, router *gin.Engine) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"hi"}],"max_tokens":64,"stream":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "secret-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func sseErrorPayloads(body string) []map[string]interface{} {
	var payloads []map[string]interface{}
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var payload map[string]interface{}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload) == nil && payload["type"] == "error" {
			payloads = append(payloads, payload)
		}
	}
	return payloads
}

// 回归：OpenAI 兼容上游在 HTTP 200 的 SSE 流里返回错误对象时，
// 改前被预检判成空响应：不拉黑 Key、不识别请求侧错误、客户端只拿到丢失原文的 503。
func TestMessagesStreamInBandErrorClassification(t *testing.T) {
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
			name:            "认证类错误拉黑 Key 并保留原文",
			upstreamError:   `{"message":"Incorrect API key provided: sk-wrong","type":"invalid_request_error","code":"invalid_api_key"}`,
			wantCallsPerKey: map[string]int32{"sk-stream-a": 1, "sk-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"authentication_error"`, "Incorrect API key provided: sk-wrong"},
			wantBlacklist:   "authentication_error",
			wantKeyFailed:   true,
		},
		{
			name:            "余额类错误拉黑 Key 并保留原文",
			upstreamError:   `{"message":"You exceeded your current quota, please check your plan and billing details","type":"insufficient_quota","code":"insufficient_quota"}`,
			wantCallsPerKey: map[string]int32{"sk-stream-a": 1, "sk-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"insufficient_balance"`, "You exceeded your current quota"},
			wantBlacklist:   "insufficient_balance",
			wantKeyFailed:   true,
		},
		{
			name:          "请求侧确定性错误终态返回 400",
			upstreamError: `{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error","code":"context_length_exceeded"}`,
			wantStatus:    http.StatusBadRequest,
			// Messages 入口为 Claude 风格错误体：{"type":"error","error":{"type":...,"message":...}}
			wantBodyParts: []string{`"type":"error"`, `"type":"invalid_request_error"`, "maximum context length is 8192 tokens"},
			wantKeyFailed: false,
			// 请求侧确定性错误不逐 Key 重放：第二个 Key 不应被调用
			wantCallsPerKey: map[string]int32{"sk-stream-a": 1, "sk-stream-b": 0},
		},
		{
			name:            "其余上游错误可 failover，全部失败后返回原文",
			upstreamError:   `{"message":"The upstream service exploded mid-flight","type":"server_error","code":null}`,
			wantCallsPerKey: map[string]int32{"sk-stream-a": 1, "sk-stream-b": 1},
			wantBodyParts:   []string{`"type":"error"`, `"type":"server_error"`, "The upstream service exploded mid-flight"},
			wantKeyFailed:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := map[string]int32{}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls[r.Header.Get("Authorization")]++
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, openAIStreamErrorChunk(tt.upstreamError))
			}))
			defer upstream.Close()

			router, cfgManager, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{
				Name: "openai-stream-error", ServiceType: "openai", BaseURL: upstream.URL, Status: "active",
				APIKeys: []string{"sk-stream-a", "sk-stream-b"},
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
			if tt.wantStatus == http.StatusBadRequest && parsed.Type != "error" {
				t.Fatalf("请求侧错误应为 Claude 风格错误体, body = %s", result.Body.String())
			}

			mu.Lock()
			gotCalls := make(map[string]int32, len(calls))
			for k, v := range calls {
				gotCalls[k] = v
			}
			mu.Unlock()
			for key, want := range tt.wantCallsPerKey {
				if gotCalls["Bearer "+key] != want {
					t.Fatalf("key %s 调用次数 = %d, want %d", key, gotCalls["Bearer "+key], want)
				}
			}

			cfg := cfgManager.GetConfig()
			blacklistReason := ""
			for _, disabled := range cfg.Upstream[0].DisabledAPIKeys {
				if disabled.Key == "sk-stream-a" {
					blacklistReason = disabled.Reason
				}
			}
			if blacklistReason != tt.wantBlacklist {
				t.Fatalf("sk-stream-a 拉黑原因 = %q, want %q", blacklistReason, tt.wantBlacklist)
			}
			for _, key := range []string{"sk-stream-a", "sk-stream-b"} {
				if got := cfgManager.IsKeyFailed(key, "Messages"); got != tt.wantKeyFailed {
					t.Fatalf("IsKeyFailed(%s) = %v, want %v", key, got, tt.wantKeyFailed)
				}
			}
		})
	}
}

// 同 Key 不因流内错误对象做“短空响应”重试：直接换下一个 Key，第二个 Key 正常时客户端拿到正常内容。
func TestMessagesStreamInBandErrorFailsOverWithoutSameKeyRetry(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int32{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		mu.Lock()
		calls[key]++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if key == "Bearer sk-first" {
			_, _ = io.WriteString(w, openAIStreamErrorChunk(`{"message":"rate limited by upstream","type":"rate_limit_error","code":"rate_limit"}`))
			return
		}
		_, _ = io.WriteString(w, openAIContentChunk("hello from the second key"))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	router, _, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{
		Name: "openai-stream-failover", ServiceType: "openai", BaseURL: upstream.URL, Status: "active",
		APIKeys: []string{"sk-first", "sk-second"},
	})
	result := performMessagesStreamRequest(t, router)

	if result.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200（第二个 Key 正常）, body = %s", result.Code, result.Body.String())
	}
	if !strings.Contains(result.Body.String(), "hello from the second key") || !strings.Contains(result.Body.String(), "message_stop") {
		t.Fatalf("应返回第二个 Key 的正常内容, body = %s", result.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if calls["Bearer sk-first"] != 1 || calls["Bearer sk-second"] != 1 {
		t.Fatalf("calls = %v, want 每个 Key 各 1 次（流内错误不做同 Key 重试）", calls)
	}
}
