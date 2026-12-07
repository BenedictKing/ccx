package common

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/ratelimit"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/warmup"
	"github.com/gin-gonic/gin"
)

func TestShouldNormalizeMetadataUserIDOnlyMessages(t *testing.T) {
	enabled := true
	disabled := false

	tests := []struct {
		name     string
		kind     scheduler.ChannelKind
		upstream *config.UpstreamConfig
		want     bool
	}{
		{
			name:     "messages preserves metadata by default",
			kind:     scheduler.ChannelKindMessages,
			upstream: &config.UpstreamConfig{},
			want:     false,
		},
		{
			name:     "messages honors disabled switch",
			kind:     scheduler.ChannelKindMessages,
			upstream: &config.UpstreamConfig{NormalizeMetadataUserID: &disabled},
			want:     false,
		},
		{
			name:     "responses ignores enabled switch",
			kind:     scheduler.ChannelKindResponses,
			upstream: &config.UpstreamConfig{NormalizeMetadataUserID: &enabled},
			want:     false,
		},
		{
			name:     "nil upstream",
			kind:     scheduler.ChannelKindMessages,
			upstream: nil,
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldNormalizeMetadataUserID(tt.kind, tt.upstream); got != tt.want {
				t.Fatalf("shouldNormalizeMetadataUserID() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTryUpstreamWithAllKeysRejectsOversizedVisionFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				Name:                "desktop-vision-fallback-messages",
				BaseURL:             "https://upstream.example.com",
				APIKeys:             []string{"sk-test"},
				Status:              "active",
				ServiceType:         "openai",
				ModelMapping:        map[string]string{"haiku": "deepseek-v4-flash"},
				NoVisionModels:      []string{"deepseek-v4-flash"},
				VisionFallbackModel: "MiniMax-M2.7",
				ModelCapabilities: map[string]config.UpstreamModelCapability{
					"deepseek-v4-flash": {ContextWindowTokens: 1000000},
					"MiniMax-M2.7":      {ContextWindowTokens: 200000},
				},
			},
		},
	}

	tmpDir, err := os.MkdirTemp("", "vision-fallback-context-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	configPath := filepath.Join(tmpDir, "config.json")
	cfgData, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("序列化配置失败: %v", err)
	}
	if err := os.WriteFile(configPath, cfgData, 0644); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}

	cfgManager, err := config.NewConfigManager(configPath, "")
	if err != nil {
		t.Fatalf("创建配置管理器失败: %v", err)
	}
	defer cfgManager.Close()

	messagesMetrics := metrics.NewMetricsManager()
	responsesMetrics := metrics.NewMetricsManager()
	geminiMetrics := metrics.NewMetricsManager()
	chatMetrics := metrics.NewMetricsManager()
	imagesMetrics := metrics.NewMetricsManager()
	defer messagesMetrics.Stop()
	defer responsesMetrics.Stop()
	defer geminiMetrics.Stop()
	defer chatMetrics.Stop()
	defer imagesMetrics.Stop()

	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		messagesMetrics,
		responsesMetrics,
		geminiMetrics,
		chatMetrics,
		imagesMetrics,
		session.NewTraceAffinityManager(),
		warmup.NewURLManager(30*time.Second, 3),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", http.NoBody)

	requestBody := []byte(`{"model":"haiku","messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"abc"}}]}]}`)
	requirement := &scheduler.ContextRequirement{InputTokens: 250000, OutputTokens: 4096, RequiredTokens: 254096}
	upstream := &cfg.Upstream[0]
	buildCalled := false

	handled, successKey, _, failoverErr, _, lastErr := TryUpstreamWithAllKeys(
		c,
		config.NewEnvConfig(),
		cfgManager,
		channelScheduler,
		scheduler.ChannelKindMessages,
		"Messages",
		messagesMetrics,
		upstream,
		[]warmup.URLLatencyResult{{URL: upstream.BaseURL}},
		requestBody,
		requirement,
		false,
		func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error) {
			return upstream.APIKeys[0], nil
		},
		func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
			buildCalled = true
			return httptest.NewRequest(http.MethodPost, upstreamCopy.BaseURL, http.NoBody), nil
		},
		func(apiKey string) {},
		nil,
		nil,
		func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
			return nil, nil
		},
		"haiku",
		"",
		0,
		channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages),
	)

	if handled {
		t.Fatal("fallback 上下文不足时不应处理请求")
	}
	if successKey != "" {
		t.Fatalf("successKey = %q, want empty", successKey)
	}
	if failoverErr != nil {
		t.Fatalf("failoverErr = %#v, want nil", failoverErr)
	}
	if lastErr == nil {
		t.Fatal("期望返回上下文校验错误")
	}
	if !strings.Contains(lastErr.Error(), "MiniMax-M2.7") || !strings.Contains(lastErr.Error(), "上下文窗口") {
		t.Fatalf("错误信息未包含 fallback 模型上下文根因: %v", lastErr)
	}
	if buildCalled {
		t.Fatal("fallback 模型上下文不足时不应构建上游请求")
	}
}

func TestTryUpstreamWithAllKeysOverloadedOpensCircuitAndCooldown(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name, upstreamBody string
		status, attempts   int
		cooldown           time.Duration
		handled            bool
		// serviceType 为空时按 openai 处理；wantClientBody 非空时断言终态错误写回被跨协议包装
		serviceType    string
		wantClientBody string
	}{
		{"system_cpu_overloaded", `{"error":{"message":"system cpu overloaded (current: 92.4%, threshold: 90%)","type":"new_api_error","param":"","code":"system_cpu_overloaded"}}`, 503, 1, 15 * time.Second, false, "", ""},
		{"no_available_account", `{"error":{"message":"The service is temporarily unavailable. Please try again later.","type":"server_error","param":"","code":"no_available_account"}}`, 503, 1, time.Minute, false, "", ""},
		{"pool cooldown wins on overlap", " \n" + `{"detail":"系统过载", "error":{"upstream_error":{"msg":"无可用账号"}}}` + "\n", 503, 1, time.Minute, false, "", ""},
		{"plain text retries next key", "overloaded: 账号池不可用\n", 503, 2, 0, false, "", ""},
		// Messages 入口经 OpenAI 上游：终态 400 按入口协议包装为 Claude 风格错误体，保留原始 message
		{"nonretryable cross-protocol response is wrapped for the client", " " + `{"code":"invalid_request", "error":{"code":"overloaded_error","msg":"no available accounts"}}` + "\n", 400, 1, 0, true, "", `{"error":{"message":"no available accounts","type":"invalid_request_error"},"type":"error"}`},
		// Messages 入口经 Claude 上游：原生路径错误体字节不变
		{"nonretryable native response passes through", " " + `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: Field required"}}` + "\n", 400, 1, 0, true, "claude", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.upstreamBody))
			}))
			defer server.Close()

			serviceType := tt.serviceType
			if serviceType == "" {
				serviceType = "openai"
			}
			upstream := &config.UpstreamConfig{
				Name: "overloaded-messages", BaseURL: server.URL, APIKeys: []string{"sk-overloaded", "sk-spare"},
				Status: "active", ServiceType: serviceType,
			}
			cfgManager, channelScheduler, messagesMetrics, cleanup := newTestFailoverDependencies(t, *upstream)
			defer cleanup()
			rateLimitManager := ratelimit.NewManager()
			defer rateLimitManager.Stop()
			channelScheduler.SetRateLimitManager(rateLimitManager)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-5.5"}`))

			var attemptedKeys []string
			started := time.Now()
			handled, successKey, _, failoverErr, _, lastErr := TryUpstreamWithAllKeys(
				c,
				config.NewEnvConfig(),
				cfgManager,
				channelScheduler,
				scheduler.ChannelKindMessages,
				"Messages",
				messagesMetrics,
				upstream,
				[]warmup.URLLatencyResult{{URL: upstream.BaseURL}},
				[]byte(`{"model":"gpt-5.5","messages":[]}`),
				nil,
				false,
				func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error) {
					if failedKeys[upstream.APIKeys[0]] {
						return "", nil
					}
					return upstream.APIKeys[0], nil
				},
				func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
					attemptedKeys = append(attemptedKeys, apiKey)
					return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstreamCopy.BaseURL, strings.NewReader(`{}`))
				},
				func(apiKey string) {},
				nil,
				nil,
				func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
					t.Fatal("overloaded response should not call handleSuccess")
					return nil, nil
				},
				"gpt-5.5",
				"",
				0,
				channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages),
			)

			if handled != tt.handled || successKey != "" || !slices.Equal(attemptedKeys, upstream.APIKeys[:tt.attempts]) {
				t.Fatalf("handled=%v successKey=%q attemptedKeys=%v, want handled=%v keys=%v", handled, successKey, attemptedKeys, tt.handled, upstream.APIKeys[:tt.attempts])
			}
			if tt.handled {
				wantBody := tt.upstreamBody
				if tt.wantClientBody != "" {
					wantBody = tt.wantClientBody
				}
				if failoverErr != nil || lastErr != nil || w.Code != tt.status || w.Body.String() != wantBody {
					t.Fatalf("unexpected client response: %d %q, failover=%v err=%v", w.Code, w.Body, failoverErr, lastErr)
				}
			} else if lastErr == nil || failoverErr == nil || failoverErr.Status != tt.status || string(failoverErr.Body) != tt.upstreamBody {
				t.Fatalf("failover=%#v err=%v, want original status and body", failoverErr, lastErr)
			}

			now := time.Now()
			deferred, _, cooldown := channelScheduler.ShouldDeferForRateLimit(scheduler.ChannelKindMessages, upstream.ChannelUID, "", ratelimit.Config{}, now)
			if deferred != (tt.cooldown > 0) || cooldown != (tt.cooldown > 0) {
				t.Fatalf("deferred=%v cooldown=%v, want duration %s", deferred, cooldown, tt.cooldown)
			}
			if tt.cooldown > 0 {
				until := rateLimitManager.Get("Messages", upstream.ChannelUID).Status(now).CooldownUntil
				if until.Before(started.Add(tt.cooldown)) || until.After(now.Add(tt.cooldown)) {
					t.Errorf("cooldown until %s, want %s after upstream response", until, tt.cooldown)
				}
				serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, upstream.ServiceType)
				if got := messagesMetrics.GetKeyCircuitState(upstream.BaseURL, upstream.APIKeys[0], serviceType); got != metrics.CircuitStateOpen {
					t.Errorf("circuit state = %v, want open", got)
				}
			}
		})
	}
}

func TestTryUpstreamWithAllKeysRecordsSelectionTrace(t *testing.T) {
	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	cfgManager, channelScheduler, messagesMetrics, cleanup := newTestFailoverDependencies(t, config.UpstreamConfig{
		Name:        "trace-messages",
		BaseURL:     server.URL,
		APIKeys:     []string{"sk-trace"},
		Status:      "active",
		ServiceType: "openai",
	})
	defer cleanup()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-trace"}`))
	routingStore, err := metrics.NewRoutingStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer routingStore.Close()
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), routingStoreContextKey{}, routingStore))
	finishRouting := ObserveRoutingRequest(c, "messages")

	cfg := cfgManager.GetConfig()
	upstream := &cfg.Upstream[0]
	handled, successKey, _, failoverErr, _, lastErr := TryUpstreamWithAllKeys(
		c,
		config.NewEnvConfig(),
		cfgManager,
		channelScheduler,
		scheduler.ChannelKindMessages,
		"Messages",
		messagesMetrics,
		upstream,
		[]warmup.URLLatencyResult{{URL: server.URL, OriginalIdx: 0}},
		[]byte(`{"model":"gpt-trace","messages":[]}`),
		nil,
		false,
		func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error) {
			return cfgManager.GetNextAPIKey(upstream, failedKeys, "Messages")
		},
		func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
			return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstreamCopy.BaseURL, strings.NewReader(`{}`))
		},
		func(apiKey string) {},
		nil,
		nil,
		func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
			_ = resp.Body.Close()
			return &types.Usage{InputTokens: 10, OutputTokens: 20}, nil
		},
		"gpt-trace",
		"",
		0,
		channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages),
		WithSelectionTrace(&scheduler.SelectionResult{
			Reason: "priority_order",
			Trace: &scheduler.SelectionTrace{
				Stages: []scheduler.SelectionTraceStage{
					{Name: "active_model_filter", Count: 1},
				},
				Selected: &scheduler.SelectionTraceSelection{
					ChannelIndex: 0,
					ChannelName:  "trace-messages",
					Reason:       "priority_order",
				},
			},
		}),
	)

	if !handled {
		t.Fatal("successful upstream response should be handled")
	}
	if successKey != "sk-trace" {
		t.Fatalf("successKey = %q, want sk-trace", successKey)
	}
	if failoverErr != nil {
		t.Fatalf("failoverErr = %#v, want nil", failoverErr)
	}
	if lastErr != nil {
		t.Fatalf("lastErr = %v, want nil", lastErr)
	}

	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, upstream.ServiceType)
	stats := messagesMetrics.GetTimeWindowStatsForKey(server.URL, "sk-trace", serviceType, time.Hour)
	if stats.FirstByteLatencySamples != 1 || stats.FirstByteLatencyP95Ms <= 0 {
		t.Fatalf("real HTTP request did not record first-byte latency: %+v", stats)
	}
	logs := channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages).Get(metrics.GenerateMetricsIdentityKey(server.URL, "sk-trace", serviceType))
	if len(logs) != 1 {
		t.Fatalf("logs count = %d, want 1", len(logs))
	}
	if logs[0].SelectionReason != "priority_order" {
		t.Fatalf("selectionReason = %q, want priority_order", logs[0].SelectionReason)
	}
	if !strings.Contains(logs[0].SelectionTraceSummary, "selected=0:trace-messages/priority_order") {
		t.Fatalf("selectionTraceSummary = %q, want selected channel summary", logs[0].SelectionTraceSummary)
	}
	if logs[0].ContextTokens != 10 || logs[0].OutputTokens != 20 {
		t.Fatalf("log usage context/output = %d/%d, want 10/20", logs[0].ContextTokens, logs[0].OutputTokens)
	}
	if logs[0].TokensPerSecond <= 0 {
		t.Fatalf("tokensPerSecond = %v, want positive value from real request lifecycle", logs[0].TokensPerSecond)
	}
	finishRouting()
	request, ok := routingStore.Get("messages", logs[0].GatewayRequestID)
	if !ok || len(request.Attempts) != 1 {
		t.Fatalf("live log not associated with request: %+v", request)
	}
	attempt := request.Attempts[0]
	if attempt.AttemptID != logs[0].RequestID || attempt.KeyID != metrics.RoutingKeyID("sk-trace") || attempt.Details == nil || attempt.Details.InputTokens != 10 || attempt.Details.OutputTokens != 20 || attempt.Details.FirstByteLatencyMs == nil {
		t.Fatalf("upstream proxy did not populate request details: %+v", attempt)
	}
}

func TestTryUpstreamWithAllKeysRetriesShortEmptyResponseOnSameKey(t *testing.T) {
	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	cfgManager, channelScheduler, messagesMetrics, cleanup := newTestFailoverDependencies(t, config.UpstreamConfig{
		Name:        "short-empty-messages",
		BaseURL:     server.URL,
		APIKeys:     []string{"sk-empty-1", "sk-empty-2"},
		Status:      "active",
		ServiceType: "openai",
	})
	defer cleanup()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.1"}`))

	cfg := cfgManager.GetConfig()
	upstream := &cfg.Upstream[0]
	var handleCalls int
	usedKeys := make([]string, 0, 2)
	urlFailures := 0
	urlSuccesses := 0

	handled, successKey, _, failoverErr, _, lastErr := TryUpstreamWithAllKeys(
		c,
		config.NewEnvConfig(),
		cfgManager,
		channelScheduler,
		scheduler.ChannelKindMessages,
		"Messages",
		messagesMetrics,
		upstream,
		[]warmup.URLLatencyResult{{URL: server.URL, OriginalIdx: 0}},
		[]byte(`{"model":"glm-5.1","messages":[]}`),
		nil,
		false,
		func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error) {
			return cfgManager.GetNextAPIKey(upstream, failedKeys, "Messages")
		},
		func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
			return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstreamCopy.BaseURL, strings.NewReader(`{}`))
		},
		func(apiKey string) {},
		func(url string) { urlFailures++ },
		func(url string) { urlSuccesses++ },
		func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
			handleCalls++
			usedKeys = append(usedKeys, apiKey)
			if handleCalls == 1 {
				return nil, ErrEmptyNonStreamResponse
			}
			return nil, nil
		},
		"glm-5.1",
		"",
		0,
		channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages),
	)

	if !handled {
		t.Fatal("短空响应同 Key 重试成功后应处理完成")
	}
	if successKey != "sk-empty-1" {
		t.Fatalf("successKey = %q, want sk-empty-1", successKey)
	}
	if failoverErr != nil {
		t.Fatalf("failoverErr = %#v, want nil", failoverErr)
	}
	if lastErr != nil {
		t.Fatalf("lastErr = %v, want nil", lastErr)
	}
	if handleCalls != 2 {
		t.Fatalf("handleCalls = %d, want 2", handleCalls)
	}
	if len(usedKeys) != 2 || usedKeys[0] != "sk-empty-1" || usedKeys[1] != "sk-empty-1" {
		t.Fatalf("usedKeys = %v, want same key retry", usedKeys)
	}
	if urlFailures != 0 {
		t.Fatalf("urlFailures = %d, want 0", urlFailures)
	}
	if urlSuccesses != 1 {
		t.Fatalf("urlSuccesses = %d, want 1", urlSuccesses)
	}
	if cfgManager.IsKeyFailed("sk-empty-1", "Messages") {
		t.Fatal("第一次短空响应内部重试不应标记 Key 失败")
	}

	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, upstream.ServiceType)
	keyMetrics := messagesMetrics.GetKeyMetrics(server.URL, "sk-empty-1", serviceType)
	if keyMetrics == nil {
		t.Fatal("expected key metrics")
	}
	if keyMetrics.RequestCount != 1 || keyMetrics.SuccessCount != 1 || keyMetrics.FailureCount != 0 {
		t.Fatalf("metrics = requests:%d success:%d failure:%d, want 1/1/0",
			keyMetrics.RequestCount, keyMetrics.SuccessCount, keyMetrics.FailureCount)
	}
}

func TestTryUpstreamWithAllKeysMarksKeyFailedAfterRepeatedShortEmptyResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	cfgManager, channelScheduler, messagesMetrics, cleanup := newTestFailoverDependencies(t, config.UpstreamConfig{
		Name:        "repeated-empty-messages",
		BaseURL:     server.URL,
		APIKeys:     []string{"sk-empty-1"},
		Status:      "active",
		ServiceType: "openai",
	})
	defer cleanup()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.1"}`))

	cfg := cfgManager.GetConfig()
	upstream := &cfg.Upstream[0]
	handleCalls := 0
	urlFailures := 0

	handled, successKey, _, _, _, lastErr := TryUpstreamWithAllKeys(
		c,
		config.NewEnvConfig(),
		cfgManager,
		channelScheduler,
		scheduler.ChannelKindMessages,
		"Messages",
		messagesMetrics,
		upstream,
		[]warmup.URLLatencyResult{{URL: server.URL, OriginalIdx: 0}},
		[]byte(`{"model":"glm-5.1","messages":[]}`),
		nil,
		false,
		func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error) {
			return cfgManager.GetNextAPIKey(upstream, failedKeys, "Messages")
		},
		func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
			return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstreamCopy.BaseURL, strings.NewReader(`{}`))
		},
		func(apiKey string) {},
		func(url string) { urlFailures++ },
		nil,
		func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
			handleCalls++
			return nil, ErrEmptyNonStreamResponse
		},
		"glm-5.1",
		"",
		0,
		channelScheduler.GetChannelLogStore(scheduler.ChannelKindMessages),
	)

	if handled {
		t.Fatal("连续短空响应不应处理完成，应交给外层渠道 failover")
	}
	if successKey != "" {
		t.Fatalf("successKey = %q, want empty", successKey)
	}
	if !errors.Is(lastErr, ErrEmptyNonStreamResponse) {
		t.Fatalf("lastErr = %v, want ErrEmptyNonStreamResponse", lastErr)
	}
	if handleCalls != 2 {
		t.Fatalf("handleCalls = %d, want 2", handleCalls)
	}
	if urlFailures != 1 {
		t.Fatalf("urlFailures = %d, want 1", urlFailures)
	}
	if !cfgManager.IsKeyFailed("sk-empty-1", "Messages") {
		t.Fatal("连续短空响应后应标记 Key 失败")
	}

	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, upstream.ServiceType)
	keyMetrics := messagesMetrics.GetKeyMetrics(server.URL, "sk-empty-1", serviceType)
	if keyMetrics == nil {
		t.Fatal("expected key metrics")
	}
	if keyMetrics.RequestCount != 1 || keyMetrics.SuccessCount != 0 || keyMetrics.FailureCount != 1 {
		t.Fatalf("metrics = requests:%d success:%d failure:%d, want 1/0/1",
			keyMetrics.RequestCount, keyMetrics.SuccessCount, keyMetrics.FailureCount)
	}
}

func TestClientWriteDisconnectDoesNotFailKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {}\n\n"))
	}))
	defer server.Close()

	for _, tc := range []struct {
		name        string
		err         error
		wantFailure bool
	}{
		{"client write", &net.OpError{Op: "write", Err: syscall.EPIPE}, false},
		{"upstream read", &net.OpError{Op: "read", Err: syscall.ECONNRESET}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgManager, sch, mm, cleanup := newTestFailoverDependencies(t, config.UpstreamConfig{
				Name: "disconnect-test", BaseURL: server.URL, APIKeys: []string{"sk-test"}, Status: "active", ServiceType: "openai",
			})
			defer cleanup()
			cfg := cfgManager.GetConfig()
			upstream := &cfg.Upstream[0]
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-5.5","stream":true}`))
			calls := 0
			TryUpstreamWithAllKeys(c, config.NewEnvConfig(), cfgManager, sch, scheduler.ChannelKindMessages,
				"Messages", mm, upstream, []warmup.URLLatencyResult{{URL: server.URL}},
				[]byte(`{"model":"gpt-5.5","messages":[],"stream":true}`), nil, true,
				func(up *config.UpstreamConfig, failed map[string]bool) (string, error) {
					return cfgManager.GetNextAPIKey(up, failed, "Messages")
				},
				func(c *gin.Context, up *config.UpstreamConfig, _ string) (*http.Request, error) {
					return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, up.BaseURL, strings.NewReader(`{}`))
				}, nil, nil, nil,
				func(c *gin.Context, _ *http.Response, _ *config.UpstreamConfig, _ string, _ []byte) (*types.Usage, error) {
					calls++
					c.Status(http.StatusOK)
					return nil, tc.err
				}, "gpt-5.5", "", 0, sch.GetChannelLogStore(scheduler.ChannelKindMessages))
			if calls != 1 {
				t.Fatalf("response handler called %d times, want 1", calls)
			}
			if got := cfgManager.IsKeyFailed("sk-test", "Messages"); got != tc.wantFailure {
				t.Fatalf("key failed = %v, want %v", got, tc.wantFailure)
			}
		})
	}
}

func TestDisabledCircuitBreakerStillAttemptsOpenKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {}\n\n"))
	}))
	defer server.Close()
	cfgManager, sch, mm, cleanup := newTestFailoverDependencies(t, config.UpstreamConfig{
		Name: "unstable", BaseURL: server.URL, APIKeys: []string{"sk-test"}, Status: "active",
		ServiceType: "openai", CircuitBreakerDisabled: true,
	})
	defer cleanup()
	cfg := cfgManager.GetConfig()
	upstream := &cfg.Upstream[0]
	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, upstream.ServiceType)
	for i := 0; i < 6; i++ {
		mm.RecordFailure(server.URL, "sk-test", serviceType)
	}
	if mm.GetKeyCircuitState(server.URL, "sk-test", serviceType) != metrics.CircuitStateOpen {
		t.Fatal("test setup should have an open key circuit")
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-5.5"}`))
	handled, _, _, _, _, err := TryUpstreamWithAllKeys(c, config.NewEnvConfig(), cfgManager, sch,
		scheduler.ChannelKindMessages, "Messages", mm, upstream,
		[]warmup.URLLatencyResult{{URL: server.URL}}, []byte(`{"model":"gpt-5.5","messages":[]}`), nil, false,
		func(up *config.UpstreamConfig, failed map[string]bool) (string, error) {
			return cfgManager.GetNextAPIKey(up, failed, "Messages")
		},
		func(c *gin.Context, up *config.UpstreamConfig, _ string) (*http.Request, error) {
			return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, up.BaseURL, strings.NewReader(`{}`))
		}, nil, nil, nil,
		func(_ *gin.Context, resp *http.Response, _ *config.UpstreamConfig, _ string, _ []byte) (*types.Usage, error) {
			defer resp.Body.Close()
			return nil, nil
		}, "gpt-5.5", "", 0, sch.GetChannelLogStore(scheduler.ChannelKindMessages))
	if err != nil || !handled {
		t.Fatalf("disabled breaker should attempt open key: handled=%v err=%v", handled, err)
	}
}

func TestTryUpstreamWithAllKeysLogsContextEstimateWithoutUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Your input exceeds the context window of this model.","type":"invalid_request_error"}}`))
	}))
	defer server.Close()
	upstream := config.UpstreamConfig{Name: "context-test", BaseURL: server.URL, APIKeys: []string{"sk-test"}, Status: "active", ServiceType: "responses"}
	cfgManager, channelScheduler, _, cleanup := newTestFailoverDependencies(t, upstream)
	defer cleanup()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	body := []byte(`{"model":"gpt-test","input":"test context","max_output_tokens":8192}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
	requirement := BuildResponsesContextRequirement(body, config.ContextRoutingConfig{})
	store := channelScheduler.GetChannelLogStore(scheduler.ChannelKindResponses)
	_, _, _, _, _, lastErr := TryUpstreamWithAllKeys(
		c, config.NewEnvConfig(), cfgManager, channelScheduler, scheduler.ChannelKindResponses, "Responses",
		channelScheduler.GetResponsesMetricsManager(), &upstream,
		[]warmup.URLLatencyResult{{URL: server.URL, OriginalIdx: 0}}, body, requirement, false,
		func(*config.UpstreamConfig, map[string]bool) (string, error) { return "sk-test", nil },
		func(c *gin.Context, upstream *config.UpstreamConfig, key string) (*http.Request, error) {
			return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstream.BaseURL, strings.NewReader(string(body)))
		},
		nil, nil, nil,
		func(*gin.Context, *http.Response, *config.UpstreamConfig, string, []byte) (*types.Usage, error) {
			t.Fatal("HTTP 400 must not enter the success handler")
			return nil, nil
		},
		"gpt-test", "", 0, store,
	)
	if lastErr != nil {
		t.Fatal(lastErr)
	}
	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindResponses, upstream.ServiceType)
	logs := store.Get(metrics.GenerateMetricsIdentityKey(server.URL, "sk-test", serviceType))
	if len(logs) != 1 {
		t.Fatalf("logs count = %d, want 1", len(logs))
	}
	log := logs[0]
	if log.StatusCode != 400 || log.Status != metrics.StatusFailed || log.EstimatedContextTokens != requirement.InputTokens || log.EstimatedContextTokens <= 0 {
		t.Fatalf("HTTP 400 log must preserve request input estimate: %+v", log)
	}
	if log.ContextTokens != 0 || log.InputTokens != 0 || log.OutputTokens != 0 {
		t.Fatalf("estimate must remain separate from reported usage: %+v", log)
	}
	data, err := json.Marshal(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"estimatedContextTokens":`) || strings.Contains(string(data), `"inputTokens":`) {
		t.Fatalf("frontend JSON must expose the estimate without inventing usage: %s", data)
	}
}

func newTestFailoverDependencies(t *testing.T, upstream config.UpstreamConfig) (*config.ConfigManager, *scheduler.ChannelScheduler, *metrics.MetricsManager, func()) {
	t.Helper()

	cfg := config.Config{Upstream: []config.UpstreamConfig{upstream}}
	tmpDir, err := os.MkdirTemp("", "upstream-failover-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}

	configPath := filepath.Join(tmpDir, "config.json")
	cfgData, err := json.Marshal(cfg)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("序列化配置失败: %v", err)
	}
	if err := os.WriteFile(configPath, cfgData, 0644); err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("写入配置失败: %v", err)
	}

	cfgManager, err := config.NewConfigManager(configPath, "")
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("创建配置管理器失败: %v", err)
	}

	messagesMetrics := metrics.NewMetricsManager()
	responsesMetrics := metrics.NewMetricsManager()
	geminiMetrics := metrics.NewMetricsManager()
	chatMetrics := metrics.NewMetricsManager()
	imagesMetrics := metrics.NewMetricsManager()

	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		messagesMetrics,
		responsesMetrics,
		geminiMetrics,
		chatMetrics,
		imagesMetrics,
		session.NewTraceAffinityManager(),
		warmup.NewURLManager(30*time.Second, 3),
	)

	cleanup := func() {
		cfgManager.Close()
		messagesMetrics.Stop()
		responsesMetrics.Stop()
		geminiMetrics.Stop()
		chatMetrics.Stop()
		imagesMetrics.Stop()
		os.RemoveAll(tmpDir)
	}

	return cfgManager, channelScheduler, messagesMetrics, cleanup
}

func TestUpstreamRetryAfterUsesCredentialQuotaFor429(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		configs []config.APIKeyConfig
		wantKey string
	}{
		{"bare keys", http.StatusTooManyRequests, nil, "sk-same-quota"},
		{"shared quota", http.StatusTooManyRequests, []config.APIKeyConfig{
			{Key: "sk-first", QuotaGroup: "account-a"},
			{Key: "sk-same-quota", QuotaGroup: "account-a"},
		}, "sk-independent"},
		{"server backoff", http.StatusServiceUnavailable, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := r.Header.Get("X-Api-Key")
				sent <- key
				if key == "sk-first" {
					w.Header().Set("Retry-After", "10997")
					w.WriteHeader(tc.status)
					if tc.status == http.StatusTooManyRequests {
						_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","code":"1308","message":"已达到 5 小时的使用上限"}}`))
					} else {
						_, _ = w.Write([]byte(`{"error":{"message":"upstream error"}}`))
					}
					return
				}
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			defer server.Close()
			upstream := config.UpstreamConfig{
				Name: "glm", BaseURL: server.URL, ServiceType: "claude", Status: "active", RateLimitRPM: 5,
				APIKeys: []string{"sk-first", "sk-same-quota", "sk-independent"}, APIKeyConfigs: tc.configs,
			}
			cm, sch, mm, cleanup := newTestFailoverDependencies(t, upstream)
			defer cleanup()
			manager := ratelimit.NewManager()
			defer manager.Stop()
			sch.SetRateLimitManager(manager)
			limiter := manager.GetOrCreate("Messages", upstream.ChannelUID, ratelimit.Config{RPM: 5, AutoFromHeaders: true})
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			handled, key, _, _, _, err := TryUpstreamWithAllKeys(
				c, config.NewEnvConfig(), cm, sch, scheduler.ChannelKindMessages, "Messages", mm, &upstream,
				[]warmup.URLLatencyResult{{URL: server.URL}}, []byte(`{"model":"glm-5.4","messages":[]}`), nil, false,
				func(u *config.UpstreamConfig, failed map[string]bool) (string, error) {
					return cm.GetNextAPIKey(u, failed, "Messages")
				},
				func(c *gin.Context, u *config.UpstreamConfig, key string) (*http.Request, error) {
					req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, u.BaseURL, strings.NewReader("{}"))
					if err == nil {
						req.Header.Set("X-Api-Key", key)
					}
					return req, err
				},
				nil, nil, nil,
				func(*gin.Context, *http.Response, *config.UpstreamConfig, string, []byte) (*types.Usage, error) {
					return &types.Usage{InputTokens: 1}, nil
				},
				"glm-5.4", "", 0, sch.GetChannelLogStore(scheduler.ChannelKindMessages),
			)
			if key != tc.wantKey || handled != (tc.wantKey != "") {
				t.Fatalf("handled=%v key=%q, want key=%q, last error=%v", handled, key, tc.wantKey, err)
			}
			close(sent)
			var got []string
			for key := range sent {
				got = append(got, key)
			}
			want := "sk-first"
			if tc.wantKey != "" {
				want += "," + tc.wantKey
			}
			if strings.Join(got, ",") != want {
				t.Fatalf("requests sent upstream = %v, want %s", got, want)
			}
			if cooling, _ := limiter.InCooldown(time.Now()); cooling != (tc.status >= 500) {
				t.Fatalf("channel cooldown = %v for HTTP %d", cooling, tc.status)
			}
			if tc.status == http.StatusTooManyRequests {
				group := ""
				if len(tc.configs) > 0 {
					group = tc.configs[0].QuotaGroup
				}
				scope := keypool.LimiterScope("sk-first", group)
				if scoped := manager.GetScoped("Messages", upstream.ChannelUID, scope); scoped == nil {
					t.Fatalf("missing cooldown scope %s", scope)
				} else if cooling, _ := scoped.InCooldown(time.Now()); !cooling {
					t.Fatalf("scope %s should still be in cooldown", scope)
				}
				// 周期用量上限同时按 usage_limit 拉黑该 Key，渠道列表据此可见。
				disabled := cm.GetConfig().Upstream[0].DisabledAPIKeys
				if len(disabled) != 1 || disabled[0].Key != "sk-first" || disabled[0].Reason != BlacklistReasonUsageLimit {
					t.Fatalf("disabled keys = %+v, want sk-first usage_limit", disabled)
				}
			}
		})
	}
}

func TestChannelRPMIsPerKeyAndOnlyNewSessionsAvoidHighWater(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "independent"
		if grouped {
			name = "shared upstream quota"
		}
		t.Run(name, func(t *testing.T) {
			sent := make(chan string, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent <- r.Header.Get("X-Api-Key")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			defer server.Close()
			upstream := config.UpstreamConfig{
				ChannelUID: "stable-channel", Name: "glm", BaseURL: server.URL, ServiceType: "claude",
				APIKeys: []string{"sk-first", "sk-second"}, Status: "active", RateLimitRPM: 5,
			}
			if grouped {
				upstream.APIKeyConfigs = []config.APIKeyConfig{
					{Key: "sk-first", QuotaGroup: "shared"},
					{Key: "sk-second", QuotaGroup: "shared"},
				}
			}
			cm, sch, mm, cleanup := newTestFailoverDependencies(t, upstream)
			defer cleanup()
			defer sch.GetTraceAffinityManager().Stop()
			manager := ratelimit.NewManager()
			defer manager.Stop()
			sch.SetRateLimitManager(manager)
			channelLimiter := manager.GetOrCreate("Messages", upstream.ChannelUID, ratelimit.Config{MaxConcurrent: 1})

			for i, tc := range []struct{ session, want string }{
				{"existing", "sk-first"}, {"existing", "sk-first"}, {"existing", "sk-first"},
				{"new", "sk-second"},                               // first Key is at 60%
				{"existing", "sk-first"}, {"existing", "sk-first"}, // retain affinity until the hard limit
				{"existing", "sk-second"}, // first Key is now at 100%
				{"existing", "sk-second"}, // successful failover established affinity
			} {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
				SetRequestLogContext(c, tc.session, i+1)
				handled, key, _, _, _, err := TryUpstreamWithAllKeys(
					c, config.NewEnvConfig(), cm, sch, scheduler.ChannelKindMessages, "Messages", mm, &upstream,
					[]warmup.URLLatencyResult{{URL: server.URL}}, []byte(`{"model":"glm-5.4","messages":[]}`), nil, false,
					func(u *config.UpstreamConfig, failed map[string]bool) (string, error) {
						return cm.GetNextAPIKey(u, failed, "Messages")
					},
					func(c *gin.Context, u *config.UpstreamConfig, key string) (*http.Request, error) {
						req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, u.BaseURL, strings.NewReader("{}"))
						if err == nil {
							req.Header.Set("X-Api-Key", key)
						}
						return req, err
					},
					nil, nil, nil,
					func(*gin.Context, *http.Response, *config.UpstreamConfig, string, []byte) (*types.Usage, error) {
						return &types.Usage{InputTokens: 1}, nil
					},
					"glm-5.4", "", 0, sch.GetChannelLogStore(scheduler.ChannelKindMessages),
				)
				if !handled || key != tc.want {
					t.Fatalf("request %d: handled=%v key=%q, want %q, last error=%v", i+1, handled, key, tc.want, err)
				}
				if got := <-sent; got != tc.want {
					t.Fatalf("request %d sent with %q, want %q", i+1, got, tc.want)
				}
			}
			for key, want := range map[string]int{"sk-first": 5, "sk-second": 3} {
				limiter := manager.GetScoped("Messages", upstream.ChannelUID, keypool.LimiterScope(key, ""))
				if got := limiter.Status(time.Now()); got.WindowSize != want || got.MaxRequests != 5 {
					t.Fatalf("%s: limiter = %+v, want %d independent requests of 5", key, got, want)
				}
			}
			if got := channelLimiter.Status(time.Now()); got.MaxRequests != 0 || got.MaxConcurrent != 1 || got.ActiveRequests != 0 {
				t.Fatalf("channel should retain only its concurrency limit: %+v", got)
			}
		})
	}
}
