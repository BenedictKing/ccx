package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/ratelimit"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/BenedictKing/ccx/internal/warmup"
	"github.com/gin-gonic/gin"
)

type fakePersistenceStore struct {
	bucketsByMetricsKey      map[string][]metrics.AggregatedBucket
	modelBucketsByMetricsKey map[string][]metrics.ModelAggregatedBucket
	// historyLocations/modelHistoryLocations 记录每次聚合查询收到的时区，用于校验入口是否透传 timezone。
	historyLocations      []*time.Location
	modelHistoryLocations []*time.Location
	historyIntervals      []int64
}

func (f *fakePersistenceStore) AddRecord(record metrics.PersistentRecord) {}
func (f *fakePersistenceStore) LoadRecords(since time.Time, apiType string) ([]metrics.PersistentRecord, error) {
	return nil, nil
}
func (f *fakePersistenceStore) LoadLatestTimestamps(apiType string) (map[string]*metrics.KeyLatestTimestamps, error) {
	return nil, nil
}
func (f *fakePersistenceStore) LoadCircuitStates(apiType string) (map[string]*metrics.PersistentCircuitState, error) {
	return nil, nil
}
func (f *fakePersistenceStore) UpsertCircuitState(state metrics.PersistentCircuitState) error {
	return nil
}
func (f *fakePersistenceStore) QueryModelAggregatedHistory(apiType string, since time.Time, intervalSeconds int64, metricsKey string, baseURL string, location *time.Location) ([]metrics.ModelAggregatedBucket, error) {
	f.modelHistoryLocations = append(f.modelHistoryLocations, location)
	return append([]metrics.ModelAggregatedBucket(nil), f.modelBucketsByMetricsKey[metricsKey]...), nil
}
func (f *fakePersistenceStore) QueryAggregatedHistory(apiType string, since time.Time, intervalSeconds int64, metricsKey string, baseURL string, location *time.Location) ([]metrics.AggregatedBucket, error) {
	f.historyLocations = append(f.historyLocations, location)
	f.historyIntervals = append(f.historyIntervals, intervalSeconds)
	return append([]metrics.AggregatedBucket(nil), f.bucketsByMetricsKey[metricsKey]...), nil
}
func (f *fakePersistenceStore) CleanupOldRecords(before time.Time) (int64, error) { return 0, nil }
func (f *fakePersistenceStore) DeleteRecordsByMetricsKeys(metricsKeys []string, apiType string) (int64, error) {
	return 0, nil
}
func (f *fakePersistenceStore) DeleteCircuitStatesByMetricsKeys(metricsKeys []string, apiType string) (int64, error) {
	return 0, nil
}
func (f *fakePersistenceStore) Close() error { return nil }

func TestChannelKeyHistoryUsesConfiguredPriceForSQLiteSummary(t *testing.T) {
	price := 2.0
	upstream := config.UpstreamConfig{
		Name: "private", BaseURL: "https://relay.example", APIKeys: []string{"sk-private"}, ServiceType: "openai",
		ModelCapabilities: map[string]config.UpstreamModelCapability{
			"private-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: &price}},
		},
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(config.Config{ChatUpstream: []config.UpstreamConfig{upstream}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgManager, err := config.NewConfigManager(configPath, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cfgManager.Close()
	identity := metrics.GenerateMetricsIdentityKey(upstream.BaseURL, upstream.APIKeys[0], "openai")
	store := &fakePersistenceStore{modelBucketsByMetricsKey: map[string][]metrics.ModelAggregatedBucket{
		identity: {{MetricsKey: identity, Model: "private-model", Timestamp: time.Now().Add(-time.Hour), TotalRequests: 1, SuccessCount: 1, InputTokens: 1_000_000}},
	}}
	mm := metrics.NewMetricsManagerWithPersistence(50, 0.5, store, "chat")
	defer mm.Stop()
	router := gin.New()
	router.GET("/channels/:id/history", channelKeyMetricsHistory(mm, cfgManager, scheduler.ChannelKindChat))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/channels/0/history?duration=7d", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", w.Code, w.Body.String())
	}
	var result ChannelKeyMetricsHistoryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Summary.TotalCostUSD != 2 {
		t.Fatalf("configured price not used: cost=%v", result.Summary.TotalCostUSD)
	}
}

// findBucketWithRequests 从补零后的桶序列中挑出带请求数据的桶。
// filterBucketsByURLs 会在 [since, now] 区间补齐空桶以保持图表比例，
// 测试只关心非零桶上的聚合结果。
func findBucketWithRequests(buckets []metrics.AggregatedBucket) *metrics.AggregatedBucket {
	for i := range buckets {
		if buckets[i].TotalRequests > 0 {
			return &buckets[i]
		}
	}
	return nil
}

func TestFilterBucketsByURLsIncludesEquivalentLegacyMetricsKeys(t *testing.T) {
	baseURL := "https://shared.example.com"
	apiKey := "sk-a"
	serviceType := "claude"
	legacyKey := metrics.GenerateMetricsKey(baseURL, apiKey)
	identityKey := metrics.GenerateMetricsIdentityKey(baseURL, apiKey, serviceType)

	const intervalSec = int64(3600)
	since := time.Now().Add(-2 * time.Hour)
	dataTs := time.Unix((since.Unix()/intervalSec)*intervalSec+intervalSec, 0)

	store := &fakePersistenceStore{
		bucketsByMetricsKey: map[string][]metrics.AggregatedBucket{
			legacyKey: {
				{Timestamp: dataTs, TotalRequests: 2, SuccessCount: 1},
			},
			identityKey: {
				{Timestamp: dataTs, TotalRequests: 3, SuccessCount: 3},
			},
		},
	}

	buckets := filterBucketsByURLs(store, "messages", since, intervalSec, []string{baseURL}, []string{apiKey}, serviceType, time.UTC)
	hit := findBucketWithRequests(buckets)
	if hit == nil {
		t.Fatalf("no bucket with requests found in %+v", buckets)
	}
	if hit.TotalRequests != 5 {
		t.Fatalf("total requests = %d, want 5", hit.TotalRequests)
	}
	if hit.SuccessCount != 4 {
		t.Fatalf("success count = %d, want 4", hit.SuccessCount)
	}
}

func TestFilterBucketsByURLsIsolatesChannelsByMetricsKey(t *testing.T) {
	baseURL := "https://shared.example.com"
	keyA := "sk-a"
	keyB := "sk-b"

	const intervalSec = int64(3600)
	since := time.Now().Add(-2 * time.Hour)
	dataTs := time.Unix((since.Unix()/intervalSec)*intervalSec+intervalSec, 0)

	store := &fakePersistenceStore{
		bucketsByMetricsKey: map[string][]metrics.AggregatedBucket{
			metrics.GenerateMetricsIdentityKey(baseURL, keyA, "claude"): {
				{Timestamp: dataTs, TotalRequests: 1, SuccessCount: 1},
			},
			metrics.GenerateMetricsIdentityKey(baseURL, keyB, "claude"): {
				{Timestamp: dataTs, TotalRequests: 2, SuccessCount: 1},
			},
		},
	}

	channelABuckets := filterBucketsByURLs(store, "messages", since, intervalSec, []string{baseURL}, []string{keyA}, "claude", time.UTC)
	channelBBuckets := filterBucketsByURLs(store, "messages", since, intervalSec, []string{baseURL}, []string{keyB}, "claude", time.UTC)

	hitA := findBucketWithRequests(channelABuckets)
	if hitA == nil || hitA.TotalRequests != 1 {
		t.Fatalf("channel A buckets = %+v, want keyA bucket with 1 request", channelABuckets)
	}
	hitB := findBucketWithRequests(channelBBuckets)
	if hitB == nil || hitB.TotalRequests != 2 {
		t.Fatalf("channel B buckets = %+v, want keyB bucket with 2 requests", channelBBuckets)
	}
}

func TestFilterBucketsByURLsFillsEmptyBuckets(t *testing.T) {
	baseURL := "https://shared.example.com"
	apiKey := "sk-a"
	serviceType := "claude"

	const intervalSec = int64(3600)
	since := time.Now().Add(-7 * 24 * time.Hour)
	// 仅在最近 1 小时桶放数据，模拟"渠道之前未被使用"的场景。
	now := time.Now()
	recentTs := time.Unix((now.Unix()/intervalSec)*intervalSec, 0)

	store := &fakePersistenceStore{
		bucketsByMetricsKey: map[string][]metrics.AggregatedBucket{
			metrics.GenerateMetricsIdentityKey(baseURL, apiKey, serviceType): {
				{Timestamp: recentTs, TotalRequests: 1, SuccessCount: 1},
			},
		},
	}

	buckets := filterBucketsByURLs(store, "messages", since, intervalSec, []string{baseURL}, []string{apiKey}, serviceType, time.UTC)

	// 7 天 / 1 小时 ≈ 168 个桶，留少量边界容差
	if len(buckets) < 160 {
		t.Fatalf("buckets len = %d, want around 168 (7d/1h with zero-fill)", len(buckets))
	}
	if hit := findBucketWithRequests(buckets); hit == nil || hit.TotalRequests != 1 {
		t.Fatalf("real data bucket missing or wrong: %+v", hit)
	}
	// 必须按时间升序
	for i := 1; i < len(buckets); i++ {
		if buckets[i].Timestamp.Before(buckets[i-1].Timestamp) {
			t.Fatalf("buckets not sorted ascending at index %d", i)
		}
	}
}

func TestChannelMetricsHandlers_FallbackServiceTypeForLegacyConfig(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		serviceType string
		baseURL     string
		record      func(mm *metrics.MetricsManager, baseURL, apiKey, serviceType string)
		kind        scheduler.ChannelKind
		requestPath string
		buildConfig func(baseURL string) config.Config
		assertBody  func(t *testing.T, body []byte)
	}{
		{
			name:        "gemini metrics fallback",
			serviceType: "gemini",
			baseURL:     "https://example.com",
			record: func(mm *metrics.MetricsManager, baseURL, apiKey, serviceType string) {
				for i := 0; i < 5; i++ {
					mm.RecordFailure(baseURL, apiKey, serviceType)
				}
			},
			kind:        scheduler.ChannelKindGemini,
			requestPath: "/gemini/channels/metrics",
			buildConfig: func(baseURL string) config.Config {
				return config.Config{GeminiUpstream: []config.UpstreamConfig{{Name: "gemini-legacy", BaseURL: baseURL, APIKeys: []string{"sk-test"}}}}
			},
			assertBody: func(t *testing.T, body []byte) {
				var resp []map[string]any
				if err := json.Unmarshal(body, &resp); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if len(resp) != 1 || resp[0]["circuitState"] != "open" {
					t.Fatalf("unexpected metrics response: %s", string(body))
				}
			},
		},
		{
			name:        "chat metrics fallback",
			serviceType: "openai",
			baseURL:     "https://example.com",
			record: func(mm *metrics.MetricsManager, baseURL, apiKey, serviceType string) {
				for i := 0; i < 5; i++ {
					mm.RecordFailure(baseURL, apiKey, serviceType)
				}
			},
			kind:        scheduler.ChannelKindChat,
			requestPath: "/chat/channels/metrics",
			buildConfig: func(baseURL string) config.Config {
				return config.Config{ChatUpstream: []config.UpstreamConfig{{Name: "chat-legacy", BaseURL: baseURL, APIKeys: []string{"sk-test"}}}}
			},
			assertBody: func(t *testing.T, body []byte) {
				var resp []map[string]any
				if err := json.Unmarshal(body, &resp); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if len(resp) != 1 || resp[0]["circuitState"] != "open" {
					t.Fatalf("unexpected metrics response: %s", string(body))
				}
			},
		},
		{
			name:        "gemini history fallback",
			serviceType: "gemini",
			baseURL:     "https://example.com",
			record: func(mm *metrics.MetricsManager, baseURL, apiKey, serviceType string) {
				mm.RecordSuccess(baseURL, apiKey, serviceType)
			},
			kind:        scheduler.ChannelKindGemini,
			requestPath: "/gemini/channels/metrics/history?duration=1h",
			buildConfig: func(baseURL string) config.Config {
				return config.Config{GeminiUpstream: []config.UpstreamConfig{{Name: "gemini-legacy", BaseURL: baseURL, APIKeys: []string{"sk-test"}}}}
			},
			assertBody: func(t *testing.T, body []byte) {
				var resp []struct {
					DataPoints []any `json:"dataPoints"`
				}
				if err := json.Unmarshal(body, &resp); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if len(resp) != 1 || len(resp[0].DataPoints) == 0 {
					t.Fatalf("unexpected history response: %s", string(body))
				}
			},
		},
		{
			name:        "chat key history fallback",
			serviceType: "openai",
			baseURL:     "https://example.com",
			record: func(mm *metrics.MetricsManager, baseURL, apiKey, serviceType string) {
				mm.RecordSuccess(baseURL, apiKey, serviceType)
			},
			kind:        scheduler.ChannelKindChat,
			requestPath: "/chat/channels/0/keys/metrics/history?duration=1h",
			buildConfig: func(baseURL string) config.Config {
				return config.Config{ChatUpstream: []config.UpstreamConfig{{Name: "chat-legacy", BaseURL: baseURL, APIKeys: []string{"sk-test"}}}}
			},
			assertBody: func(t *testing.T, body []byte) {
				var resp struct {
					Keys []any `json:"keys"`
				}
				if err := json.Unmarshal(body, &resp); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if len(resp.Keys) == 0 {
					t.Fatalf("unexpected key history response: %s", string(body))
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.buildConfig(tt.baseURL)
			configFile := filepath.Join(t.TempDir(), "config.json")
			data, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				t.Fatalf("marshal config: %v", err)
			}
			if err := os.WriteFile(configFile, data, 0644); err != nil {
				t.Fatalf("write config: %v", err)
			}

			cfgManager, err := config.NewConfigManager(configFile, "")
			if err != nil {
				t.Fatalf("new config manager: %v", err)
			}
			defer cfgManager.Close()

			metricsManager := metrics.NewMetricsManager()
			defer metricsManager.Stop()
			tt.record(metricsManager, tt.baseURL, "sk-test", tt.serviceType)

			r := gin.New()
			registerChannelMetricsRoutes(r.Group("/"+string(tt.kind)+"/channels"), metricsManager, cfgManager, tt.kind)

			req := httptest.NewRequest(http.MethodGet, tt.requestPath, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status=%d, want=200, body=%s", w.Code, w.Body.String())
			}
			tt.assertBody(t, w.Body.Bytes())
		})
	}
}

func TestResumeChannel_RestoresBlacklistedKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name         string
		path         string
		wantRestored int
		register     func(r *gin.Engine, sch *scheduler.ChannelScheduler, cfgManager *config.ConfigManager)
		buildConfig  func() config.Config
		checkResult  func(t *testing.T, sch *scheduler.ChannelScheduler, got config.Config)
	}{
		{
			name: "messages",
			path: "/messages/channels/0/resume",
			register: func(r *gin.Engine, sch *scheduler.ChannelScheduler, cfgManager *config.ConfigManager) {
				r.POST("/messages/channels/:id/resume", ResumeChannel(sch, cfgManager, scheduler.ChannelKindMessages))
			},
			buildConfig: func() config.Config {
				return config.Config{Upstream: []config.UpstreamConfig{{
					Name:        "msg-test",
					ServiceType: "claude",
					BaseURL:     "https://example.com",
					Status:      "suspended",
					APIKeys:     []string{"sk-active"},
					DisabledAPIKeys: []config.DisabledKeyInfo{{
						Key:        "sk-disabled",
						Reason:     "insufficient_balance",
						Message:    "no balance",
						DisabledAt: "2026-04-11T00:00:00Z",
					}},
				}}}
			},
			checkResult: func(t *testing.T, sch *scheduler.ChannelScheduler, got config.Config) {
				t.Helper()
				if len(got.Upstream[0].DisabledAPIKeys) != 0 {
					t.Fatalf("disabledApiKeys=%v, want empty", got.Upstream[0].DisabledAPIKeys)
				}
				foundActive := false
				for _, key := range got.Upstream[0].APIKeys {
					if key == "sk-disabled" {
						foundActive = true
						break
					}
				}
				if !foundActive {
					t.Fatalf("restored key not found in apiKeys: %v", got.Upstream[0].APIKeys)
				}
				baseURL := got.Upstream[0].BaseURL
				serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindMessages, got.Upstream[0].ServiceType)
				for _, key := range got.Upstream[0].APIKeys {
					if state := sch.GetMessagesMetricsManager().GetKeyCircuitState(baseURL, key, serviceType); state != metrics.CircuitStateClosed {
						t.Fatalf("messages circuit state for %s = %v, want closed", key, state)
					}
				}
			},
		},
		{
			name:         "responses",
			path:         "/responses/channels/0/resume",
			wantRestored: 2,
			register: func(r *gin.Engine, sch *scheduler.ChannelScheduler, cfgManager *config.ConfigManager) {
				r.POST("/responses/channels/:id/resume", ResumeChannel(sch, cfgManager, scheduler.ChannelKindResponses))
			},
			buildConfig: func() config.Config {
				return config.Config{ResponsesUpstream: []config.UpstreamConfig{{
					Name:        "resp-test",
					ServiceType: "responses",
					BaseURL:     "https://example.com",
					Status:      "suspended",
					APIKeys:     []string{"sk-active"},
					DisabledAPIKeys: []config.DisabledKeyInfo{
						{Key: "sk-disabled", Reason: "insufficient_balance", Message: "no balance", DisabledAt: "2026-04-11T00:00:00Z"},
						{Key: "sk-auth", Reason: "authentication_error", Message: "unauthorized client", DisabledAt: "2026-04-11T00:00:00Z"},
					},
				}}}
			},
			checkResult: func(t *testing.T, sch *scheduler.ChannelScheduler, got config.Config) {
				t.Helper()
				if len(got.ResponsesUpstream[0].DisabledAPIKeys) != 0 {
					t.Fatalf("disabledApiKeys=%v, want empty", got.ResponsesUpstream[0].DisabledAPIKeys)
				}
				for _, wantKey := range []string{"sk-disabled", "sk-auth"} {
					if !slices.Contains(got.ResponsesUpstream[0].APIKeys, wantKey) {
						t.Errorf("restored key %s not found in apiKeys: %v", wantKey, got.ResponsesUpstream[0].APIKeys)
					}
				}
				baseURL := got.ResponsesUpstream[0].BaseURL
				serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindResponses, got.ResponsesUpstream[0].ServiceType)
				for _, key := range got.ResponsesUpstream[0].APIKeys {
					if state := sch.GetResponsesMetricsManager().GetKeyCircuitState(baseURL, key, serviceType); state != metrics.CircuitStateClosed {
						t.Fatalf("responses circuit state for %s = %v, want closed", key, state)
					}
				}
			},
		},
		{
			name: "chat",
			path: "/chat/channels/0/resume",
			register: func(r *gin.Engine, sch *scheduler.ChannelScheduler, cfgManager *config.ConfigManager) {
				r.POST("/chat/channels/:id/resume", ResumeChannel(sch, cfgManager, scheduler.ChannelKindChat))
			},
			buildConfig: func() config.Config {
				return config.Config{ChatUpstream: []config.UpstreamConfig{{
					Name:        "chat-test",
					ServiceType: "openai",
					BaseURL:     "https://example.com",
					Status:      "suspended",
					APIKeys:     []string{"sk-active"},
					DisabledAPIKeys: []config.DisabledKeyInfo{{
						Key:        "sk-disabled",
						Reason:     "insufficient_balance",
						Message:    "no balance",
						DisabledAt: "2026-04-11T00:00:00Z",
					}},
				}}}
			},
			checkResult: func(t *testing.T, sch *scheduler.ChannelScheduler, got config.Config) {
				t.Helper()
				if len(got.ChatUpstream[0].DisabledAPIKeys) != 0 {
					t.Fatalf("disabledApiKeys=%v, want empty", got.ChatUpstream[0].DisabledAPIKeys)
				}
				foundActive := false
				for _, key := range got.ChatUpstream[0].APIKeys {
					if key == "sk-disabled" {
						foundActive = true
						break
					}
				}
				if !foundActive {
					t.Fatalf("restored key not found in apiKeys: %v", got.ChatUpstream[0].APIKeys)
				}
				baseURL := got.ChatUpstream[0].BaseURL
				serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindChat, got.ChatUpstream[0].ServiceType)
				for _, key := range got.ChatUpstream[0].APIKeys {
					if state := sch.GetChatMetricsManager().GetKeyCircuitState(baseURL, key, serviceType); state != metrics.CircuitStateClosed {
						t.Fatalf("chat circuit state for %s = %v, want closed", key, state)
					}
				}
			},
		},
		{
			name: "gemini",
			path: "/gemini/channels/0/resume",
			register: func(r *gin.Engine, sch *scheduler.ChannelScheduler, cfgManager *config.ConfigManager) {
				r.POST("/gemini/channels/:id/resume", ResumeChannel(sch, cfgManager, scheduler.ChannelKindGemini))
			},
			buildConfig: func() config.Config {
				return config.Config{GeminiUpstream: []config.UpstreamConfig{{
					Name:        "gemini-test",
					ServiceType: "gemini",
					BaseURL:     "https://example.com",
					Status:      "suspended",
					APIKeys:     []string{"sk-active"},
					DisabledAPIKeys: []config.DisabledKeyInfo{{
						Key:        "sk-disabled",
						Reason:     "insufficient_balance",
						Message:    "no balance",
						DisabledAt: "2026-04-11T00:00:00Z",
					}},
				}}}
			},
			checkResult: func(t *testing.T, sch *scheduler.ChannelScheduler, got config.Config) {
				t.Helper()
				if len(got.GeminiUpstream[0].DisabledAPIKeys) != 0 {
					t.Fatalf("disabledApiKeys=%v, want empty", got.GeminiUpstream[0].DisabledAPIKeys)
				}
				foundActive := false
				for _, key := range got.GeminiUpstream[0].APIKeys {
					if key == "sk-disabled" {
						foundActive = true
						break
					}
				}
				if !foundActive {
					t.Fatalf("restored key not found in apiKeys: %v", got.GeminiUpstream[0].APIKeys)
				}
				baseURL := got.GeminiUpstream[0].BaseURL
				serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindGemini, got.GeminiUpstream[0].ServiceType)
				for _, key := range got.GeminiUpstream[0].APIKeys {
					if state := sch.GetGeminiMetricsManager().GetKeyCircuitState(baseURL, key, serviceType); state != metrics.CircuitStateClosed {
						t.Fatalf("gemini circuit state for %s = %v, want closed", key, state)
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.buildConfig()

			configFile := filepath.Join(t.TempDir(), "config.json")
			data, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				t.Fatalf("marshal config: %v", err)
			}
			if err := os.WriteFile(configFile, data, 0644); err != nil {
				t.Fatalf("write config: %v", err)
			}

			cfgManager, err := config.NewConfigManager(configFile, "")
			if err != nil {
				t.Fatalf("new config manager: %v", err)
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

			traceAffinity := session.NewTraceAffinityManager()
			defer traceAffinity.Stop()
			urlManager := warmup.NewURLManager(30*time.Second, 3)
			sch := scheduler.NewChannelScheduler(cfgManager, messagesMetrics, responsesMetrics, geminiMetrics, chatMetrics, imagesMetrics, traceAffinity, urlManager)

			var baseURL string
			var kind scheduler.ChannelKind
			var serviceType string
			switch tt.name {
			case "messages":
				baseURL = cfg.Upstream[0].BaseURL
				kind = scheduler.ChannelKindMessages
				serviceType = scheduler.NormalizedMetricsServiceType(kind, cfg.Upstream[0].ServiceType)
				messagesMetrics.MoveKeyToHalfOpen(baseURL, "sk-active", serviceType)
			case "responses":
				baseURL = cfg.ResponsesUpstream[0].BaseURL
				kind = scheduler.ChannelKindResponses
				serviceType = scheduler.NormalizedMetricsServiceType(kind, cfg.ResponsesUpstream[0].ServiceType)
				responsesMetrics.MoveKeyToHalfOpen(baseURL, "sk-active", serviceType)
			case "chat":
				baseURL = cfg.ChatUpstream[0].BaseURL
				kind = scheduler.ChannelKindChat
				serviceType = scheduler.NormalizedMetricsServiceType(kind, cfg.ChatUpstream[0].ServiceType)
				chatMetrics.MoveKeyToHalfOpen(baseURL, "sk-active", serviceType)
			case "gemini":
				baseURL = cfg.GeminiUpstream[0].BaseURL
				kind = scheduler.ChannelKindGemini
				serviceType = scheduler.NormalizedMetricsServiceType(kind, cfg.GeminiUpstream[0].ServiceType)
				geminiMetrics.MoveKeyToHalfOpen(baseURL, "sk-active", serviceType)
			}

			r := gin.New()
			tt.register(r, sch, cfgManager)

			req := httptest.NewRequest(http.MethodPost, tt.path, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status=%d, want=200, body=%s", w.Code, w.Body.String())
			}

			var resp struct {
				Success      bool   `json:"success"`
				Message      string `json:"message"`
				RestoredKeys int    `json:"restoredKeys"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			if !resp.Success {
				t.Fatalf("success=%v, want=true", resp.Success)
			}
			wantRestored := tt.wantRestored
			if wantRestored == 0 {
				wantRestored = 1
			}
			if resp.RestoredKeys != wantRestored {
				t.Fatalf("restoredKeys=%d, want=%d", resp.RestoredKeys, wantRestored)
			}

			tt.checkResult(t, sch, cfgManager.GetConfig())
		})
	}
}

func TestResumeChannel_ClearsRateLimitCooldown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := config.Config{Upstream: []config.UpstreamConfig{{
		ChannelUID:  "uid-resume-cooldown",
		Name:        "resume-cooldown",
		ServiceType: "claude",
		BaseURL:     "https://example.com",
		Status:      "suspended",
		APIKeys:     []string{"sk-active"},
	}}}
	configFile := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(configFile, data, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfgManager, err := config.NewConfigManager(configFile, "")
	if err != nil {
		t.Fatalf("new config manager: %v", err)
	}
	defer cfgManager.Close()

	metricsManagers := make([]*metrics.MetricsManager, 6)
	for i := range metricsManagers {
		metricsManagers[i] = metrics.NewMetricsManager()
		defer metricsManagers[i].Stop()
	}
	traceAffinity := session.NewTraceAffinityManager()
	defer traceAffinity.Stop()
	urlManager := warmup.NewURLManager(30*time.Second, 3)
	sch := scheduler.NewChannelScheduler(cfgManager, metricsManagers[0], metricsManagers[1], metricsManagers[2], metricsManagers[3], metricsManagers[4], traceAffinity, urlManager, metricsManagers[5])
	rateLimitManager := ratelimit.NewManager()
	defer rateLimitManager.Stop()
	sch.SetRateLimitManager(rateLimitManager)
	now := time.Now()
	rateLimitManager.SetCooldownScoped("Messages", cfg.Upstream[0].ChannelUID, "", time.Minute, now)
	rateLimitManager.SetCooldownScoped("", "", keypool.CredentialScope("sk-active"), time.Minute, now)

	r := gin.New()
	r.POST("/messages/channels/:id/resume", ResumeChannel(sch, cfgManager, scheduler.ChannelKindMessages))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/messages/channels/0/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", w.Code, w.Body.String())
	}

	upstream := cfgManager.GetConfig().Upstream[0]
	if _, cooling := sch.ChannelCooldownUntil(scheduler.ChannelKindMessages, upstream.ChannelUID, now); cooling {
		t.Fatal("channel cooldown remained after manual resume")
	}
	if state := sch.KeyRuntimeStates(scheduler.ChannelKindMessages, upstream, now)[0]; state.CooldownUntil != "" {
		t.Fatalf("key cooldown remained after manual resume: %+v", state)
	}
}

func TestChannelStatsAPIKeysIncludesDisabledKeys(t *testing.T) {
	upstream := config.UpstreamConfig{
		APIKeys:           []string{"sk-active"},
		HistoricalAPIKeys: []string{"sk-historical"},
		DisabledAPIKeys:   []config.DisabledKeyInfo{{Key: "sk-disabled"}},
	}

	keys := channelStatsAPIKeys(upstream)
	if len(keys) != 3 {
		t.Fatalf("expected 3 keys, got %d: %v", len(keys), keys)
	}
}

func TestFilterBucketsByURLsIncludesDisabledKeyStats(t *testing.T) {
	baseURL := "https://shared.example.com"
	activeKey := "sk-active"
	disabledKey := "sk-disabled"
	serviceType := "claude"

	const intervalSec = int64(3600)
	since := time.Now().Add(-2 * time.Hour)
	dataTs := time.Unix((since.Unix()/intervalSec)*intervalSec+intervalSec, 0)

	store := &fakePersistenceStore{
		bucketsByMetricsKey: map[string][]metrics.AggregatedBucket{
			metrics.GenerateMetricsIdentityKey(baseURL, activeKey, serviceType): {
				{Timestamp: dataTs, TotalRequests: 1, SuccessCount: 1},
			},
			metrics.GenerateMetricsIdentityKey(baseURL, disabledKey, serviceType): {
				{Timestamp: dataTs, TotalRequests: 4, SuccessCount: 2},
			},
		},
	}

	upstream := config.UpstreamConfig{
		BaseURL:         baseURL,
		APIKeys:         []string{activeKey},
		DisabledAPIKeys: []config.DisabledKeyInfo{{Key: disabledKey}},
	}
	buckets := filterBucketsByURLs(store, "messages", since, intervalSec, upstream.GetAllBaseURLs(), channelStatsAPIKeys(upstream), serviceType, time.UTC)
	hit := findBucketWithRequests(buckets)
	if hit == nil {
		t.Fatalf("no bucket with requests found in %+v", buckets)
	}
	if hit.TotalRequests != 5 {
		t.Fatalf("total requests = %d, want 5 (active+disabled)", hit.TotalRequests)
	}
	if hit.SuccessCount != 3 {
		t.Fatalf("success count = %d, want 3", hit.SuccessCount)
	}
}

func TestChannelMetricsRouteContracts(t *testing.T) {
	const (
		baseURL  = "https://example.test"
		apiKey   = "sk-contract-active"
		disabled = "sk-contract-disabled"
		model    = "shared-model"
	)
	cases := []struct {
		protocol              string
		requests              int64
		hasRuntimeState       bool
		invalidDurationStatus int
	}{
		{"messages", 1, false, 400},
		{"responses", 2, false, 400},
		{"gemini", 3, false, 400},
		{"chat", 4, true, 200},
		{"images", 5, true, 200},
		{"vectors", 6, true, 200},
	}
	channels := func(name string) []config.UpstreamConfig {
		return []config.UpstreamConfig{{
			Name: name, BaseURL: baseURL, ServiceType: "openai", APIKeys: []string{apiKey},
			DisabledAPIKeys: []config.DisabledKeyInfo{{Key: disabled, Reason: "insufficient_balance"}},
		}}
	}
	cfg := config.Config{
		Upstream: channels("messages"), ResponsesUpstream: channels("responses"), GeminiUpstream: channels("gemini"),
		ChatUpstream: channels("chat"), ImagesUpstream: channels("images"), VectorsUpstream: channels("vectors"),
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := config.NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.Close() })

	openStore := func() *metrics.SQLiteStore {
		t.Helper()
		store, err := metrics.NewSQLiteStore(&metrics.SQLiteStoreConfig{DBPath: filepath.Join(dir, "metrics.db"), RetentionDays: 30})
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	// 六个协议共用同一指标身份。重开数据库后，内存只加载最近 24 小时，7 天查询还应读到旧记录。
	seed := openStore()
	now := time.Now()
	for _, tc := range cases {
		record := metrics.PersistentRecord{
			APIType: tc.protocol, MetricsKey: metrics.GenerateMetricsIdentityKey(baseURL, apiKey, "openai"),
			BaseURL: baseURL, KeyMask: utils.MaskAPIKey(apiKey), Model: model, Success: true,
			Timestamp: now.Add(-10 * time.Minute),
		}
		for range tc.requests {
			seed.AddRecord(record)
		}
		record.Timestamp = now.Add(-48 * time.Hour)
		seed.AddRecord(record)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	store := openStore()
	t.Cleanup(func() { _ = store.Close() })
	managers := make(map[string]*metrics.MetricsManager)
	for _, tc := range cases {
		mm := metrics.NewMetricsManagerWithPersistence(50, 0.5, store, tc.protocol)
		t.Cleanup(mm.Stop)
		managers[tc.protocol] = mm
	}
	sch := scheduler.NewChannelScheduler(cm, managers["messages"], managers["responses"], managers["gemini"],
		managers["chat"], managers["images"], nil, nil, managers["vectors"])
	t.Cleanup(sch.Stop)
	router := gin.New()
	RegisterMetricsRoutes(router.Group("/api"), cm, sch)

	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			base := "/api/" + tc.protocol
			t.Run("live", func(t *testing.T) {
				var items []map[string]any
				getMetricsRouteJSON(t, router, base+"/channels/metrics", &items)
				if len(items) != 1 || items[0]["channelName"] != tc.protocol {
					t.Fatalf("unexpected channels: %#v", items)
				}
				if got := items[0]["requestCount"]; got != float64(tc.requests) {
					t.Errorf("requestCount = %v, want %d", got, tc.requests)
				}
				state, ok := items[0]["runtimeState"]
				if ok != tc.hasRuntimeState || (ok && state != items[0]["circuitState"]) {
					t.Errorf("unexpected runtimeState: %#v", items[0])
				}
			})
			for _, window := range []struct {
				duration string
				want     int64
			}{{"1h", tc.requests}, {"7d", tc.requests + 1}} {
				t.Run(window.duration, func(t *testing.T) {
					query := "?duration=" + window.duration
					var channels []MetricsHistoryResponse
					getMetricsRouteJSON(t, router, base+"/channels/metrics/history"+query, &channels)
					if len(channels) != 1 {
						t.Fatalf("channels = %d, want 1", len(channels))
					}
					if ch := channels[0]; ch.ChannelName != tc.protocol || ch.Summary.TotalRequests != window.want {
						t.Errorf("channel %q totalRequests = %d, want %s/%d", ch.ChannelName, ch.Summary.TotalRequests, tc.protocol, window.want)
					}

					var keys ChannelKeyMetricsHistoryResponse
					getMetricsRouteJSON(t, router, base+"/channels/0/keys/metrics/history"+query, &keys)
					if keys.ChannelName != tc.protocol || keys.Summary.TotalRequests != window.want {
						t.Errorf("key history for %q totalRequests = %d, want %s/%d", keys.ChannelName, keys.Summary.TotalRequests, tc.protocol, window.want)
					}

					var global metrics.GlobalStatsHistoryResponse
					getMetricsRouteJSON(t, router, base+"/global/stats/history"+query, &global)
					if got := global.Summary.TotalRequests; got != window.want {
						t.Errorf("global totalRequests = %d, want %d", got, window.want)
					}
				})
			}
			t.Run("models", func(t *testing.T) {
				var history struct {
					Models map[string][]metrics.ModelHistoryDataPoint `json:"models"`
				}
				getMetricsRouteJSON(t, router, base+"/models/stats/history?duration=1h", &history)
				var count int64
				for _, point := range history.Models[model] {
					count += point.RequestCount
				}
				if count != tc.requests {
					t.Errorf("model %q requestCount = %d, want %d", model, count, tc.requests)
				}
				requestMetricsRoute(t, router, http.MethodGet, base+"/models/stats/history?duration=7d", http.StatusBadRequest)
			})
			t.Run("invalid_duration", func(t *testing.T) {
				history := requestMetricsRoute(t, router, http.MethodGet, base+"/channels/metrics/history?duration=invalid", tc.invalidDurationStatus)
				keyHistory := requestMetricsRoute(t, router, http.MethodGet, base+"/channels/0/keys/metrics/history?duration=invalid", tc.invalidDurationStatus)
				if tc.invalidDurationStatus == 400 {
					if string(history) != `{"error":"Invalid duration parameter"}` ||
						string(keyHistory) != `{"error":"Invalid duration parameter. Use: 1h, 6h, 24h, today, 7d, or 30d"}` {
						t.Fatalf("unexpected duration errors: %s, %s", history, keyHistory)
					}
					return
				}
				var aggregate []MetricsHistoryResponse
				var keys ChannelKeyMetricsHistoryResponse
				if err := json.Unmarshal(history, &aggregate); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(keyHistory, &keys); err != nil {
					t.Fatal(err)
				}
				if len(aggregate) != 1 || aggregate[0].Summary.IntervalSeconds != 900 || keys.Summary.IntervalSeconds != 300 {
					t.Fatalf("unexpected fallback intervals: %s, %s", history, keyHistory)
				}
			})
			if tc.protocol == "images" || tc.protocol == "vectors" {
				t.Run("resume", func(t *testing.T) {
					mm := managers[tc.protocol]
					for _, key := range []string{apiKey, disabled} {
						mm.MoveKeyToHalfOpen(baseURL, key, "openai")
					}
					body := requestMetricsRoute(t, router, http.MethodPost, base+"/channels/0/resume", http.StatusOK)
					var result struct {
						Success      bool `json:"success"`
						RestoredKeys int  `json:"restoredKeys"`
					}
					if err := json.Unmarshal(body, &result); err != nil {
						t.Fatal(err)
					}
					up := config.UpstreamsForProtocol(cm.GetConfig(), tc.protocol)[0]
					if !result.Success || result.RestoredKeys != 1 || len(up.DisabledAPIKeys) != 0 || !slices.Contains(up.APIKeys, disabled) {
						t.Fatalf("resume = %s, active = %v, disabled = %v", body, up.APIKeys, up.DisabledAPIKeys)
					}
					for _, key := range []string{apiKey, disabled} {
						if state := mm.GetKeyCircuitState(baseURL, key, "openai"); state != metrics.CircuitStateClosed {
							t.Errorf("%s circuit state = %v, want closed", key, state)
						}
					}
					var items []metrics.MetricsResponse
					getMetricsRouteJSON(t, router, base+"/channels/metrics", &items)
					if len(items) != 1 || items[0].RequestCount != tc.requests {
						t.Errorf("resume lost request history: got %+v, want %d requests", items, tc.requests)
					}
				})
			}
		})
	}
}

func requestMetricsRoute(t *testing.T, router http.Handler, method, path string, wantStatus int) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	if w.Code != wantStatus {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, w.Code, wantStatus, w.Body)
	}
	return w.Body.Bytes()
}

func getMetricsRouteJSON(t *testing.T, router http.Handler, path string, dest any) {
	t.Helper()
	body := requestMetricsRoute(t, router, http.MethodGet, path, http.StatusOK)
	if err := json.Unmarshal(body, dest); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}
