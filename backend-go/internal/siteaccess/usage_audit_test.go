package siteaccess

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/gin-gonic/gin"
)

func otherJSON(fields map[string]any) string {
	data, _ := json.Marshal(fields)
	return string(data)
}

func TestExpectedNewApiQuota(t *testing.T) {
	tests := []struct {
		name   string
		entry  NewApiLogEntry
		other  map[string]any
		want   int
		wantOK bool
	}{
		{"OpenAI 语义 prompt 含缓存", NewApiLogEntry{PromptTokens: 1000, CompletionTokens: 100},
			map[string]any{"model_ratio": 1.25, "group_ratio": 0.5, "completion_ratio": 8, "cache_tokens": 600, "cache_ratio": 0.1}, 788, true},
		{"Claude 语义 prompt 不含缓存", NewApiLogEntry{PromptTokens: 400, CompletionTokens: 100},
			map[string]any{"claude": true, "model_ratio": 1.5, "group_ratio": 1, "completion_ratio": 5, "cache_tokens": 600, "cache_ratio": 0.1, "cache_creation_tokens": 200, "cache_creation_ratio": 1.25}, 1815, true},
		{"字符串数值兼容", NewApiLogEntry{PromptTokens: 100}, map[string]any{"model_ratio": "2", "group_ratio": "1"}, 200, true},
		{"按次计费", NewApiLogEntry{PromptTokens: 100}, map[string]any{"model_price": 0.02, "model_ratio": 0, "group_ratio": 2}, 20000, true},
		{"分段计费不复核", NewApiLogEntry{PromptTokens: 100}, map[string]any{"billing_mode": "tiered_expr", "model_ratio": 1, "group_ratio": 1}, 0, false},
		{"工具附加费不复核", NewApiLogEntry{PromptTokens: 100}, map[string]any{"tool_surcharges": []any{map[string]any{"name": "web_search"}}, "model_ratio": 1, "group_ratio": 1}, 0, false},
		{"缺少倍率不复核", NewApiLogEntry{PromptTokens: 100}, map[string]any{}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := expectedNewApiQuota(tt.entry, parseLogOther(otherJSON(tt.other)), 500000)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("got=%d ok=%v, want=%d ok=%v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestBuildUsageAuditClassifiesDifferences(t *testing.T) {
	groupMultiplier := 0.5
	channel := config.UpstreamConfig{Name: "zero-responses", GroupMultiplier: &groupMultiplier,
		SitePricing: map[string]config.SiteModelPrice{"gpt-5": {Input: 2.5, Output: 20, CacheRead: 0.25}}}
	keys := []auditKey{{accountKey: accountKey{protocol: "responses", channel: channel, link: linkedSiteKey{MaskedKey: "sk-a***", RemoteTokenID: 7}}, metricsKeys: []string{"mk-a"}}}
	end := time.Unix(1_800_000_000, 0)
	start := end.Add(-24 * time.Hour)
	capture := end.Add(-12 * time.Hour)
	at := func(ago time.Duration) time.Time { return end.Add(-ago) }
	consistentOther := otherJSON(map[string]any{"model_ratio": 1.25, "group_ratio": 0.5, "completion_ratio": 8, "cache_tokens": 600, "cache_ratio": 0.1})
	log := func(id string, ago time.Duration, quota int, other string) NewApiLogEntry {
		return NewApiLogEntry{Type: 2, CreatedAt: at(ago).Unix(), ModelName: "gpt-5", Quota: quota, PromptTokens: 1000, CompletionTokens: 100, TokenID: 7, RequestID: id, Other: other}
	}
	success := func(id string, ago time.Duration, tokens metrics.UsageTokens) metrics.UpstreamAttempt {
		return metrics.UpstreamAttempt{UpstreamRequestID: id, MetricsKey: "mk-a", Model: "gpt-5", Timestamp: at(ago), Outcome: metrics.AttemptOutcomeSuccess, Tokens: tokens}
	}
	matchingTokens := metrics.UsageTokens{Input: 400, CacheRead: 600, Output: 100}

	tests := []struct {
		name         string
		logs         []NewApiLogEntry
		attempts     []metrics.UpstreamAttempt
		complete     bool
		wantCounts   map[string]int
		wantMatched  int
		wantBefore   int
		wantSiteCost float64
	}{
		{"一致的请求无差异", []NewApiLogEntry{log("r1", time.Hour, 788, consistentOther)},
			[]metrics.UpstreamAttempt{success("r1", time.Hour, matchingTokens)}, true, map[string]int{}, 1, 0, 788.0 / 500000},
		{"站点独有与采集前", []NewApiLogEntry{log("r2", time.Hour, 788, consistentOther), log("r3", 20*time.Hour, 788, consistentOther)},
			nil, true, map[string]int{AuditSiteOnly: 1}, 0, 1, 0},
		{"取消与失败仍扣费", []NewApiLogEntry{log("r4", time.Hour, 788, consistentOther), log("r5", time.Hour, 788, consistentOther)},
			[]metrics.UpstreamAttempt{
				{UpstreamRequestID: "r4", MetricsKey: "mk-a", Timestamp: at(time.Hour), Outcome: metrics.AttemptOutcomeClientCancel},
				{UpstreamRequestID: "r5", MetricsKey: "mk-a", Timestamp: at(time.Hour), Outcome: metrics.AttemptOutcomeFailure},
			}, true, map[string]int{AuditChargedCancel: 1, AuditChargedFailure: 1}, 2, 0, 0},
		{"Token 不一致", []NewApiLogEntry{log("r6", time.Hour, 788, consistentOther)},
			[]metrics.UpstreamAttempt{success("r6", time.Hour, metrics.UsageTokens{Input: 400, CacheRead: 600, Output: 90})}, true, map[string]int{AuditTokenMismatch: 1}, 1, 0, 788.0 / 500000},
		{"实际扣费偏离公示算式", []NewApiLogEntry{log("r7", time.Hour, 700, consistentOther)},
			[]metrics.UpstreamAttempt{success("r7", time.Hour, matchingTokens)}, true, map[string]int{AuditFormulaMismatch: 1}, 1, 0, 700.0 / 500000},
		{"分组倍率与模型倍率不一致", []NewApiLogEntry{log("r8", time.Hour, 2363, otherJSON(map[string]any{"model_ratio": 1.875, "group_ratio": 1, "completion_ratio": 8, "cache_tokens": 600, "cache_ratio": 0.1}))},
			[]metrics.UpstreamAttempt{success("r8", time.Hour, matchingTokens)}, true, map[string]int{AuditGroupRatio: 1, AuditModelRatio: 1}, 1, 0, 2363.0 / 500000},
		{"缓存未打折与模型映射", []NewApiLogEntry{log("r9", time.Hour, 4400, otherJSON(map[string]any{"model_ratio": 1.25, "group_ratio": 0.5, "completion_ratio": 8, "cache_tokens": 600, "cache_ratio": 1, "is_model_mapped": true, "upstream_model_name": "gpt-4o"}))},
			[]metrics.UpstreamAttempt{success("r9", time.Hour, matchingTokens)}, true, map[string]int{AuditCacheNotDiscount: 1, AuditModelMapped: 1, AuditFormulaMismatch: 1}, 1, 0, 4400.0 / 500000},
		{"CCX 独有只在日志完整且超过延迟时判定", nil,
			[]metrics.UpstreamAttempt{success("r10", time.Hour, matchingTokens), success("r11", 2*time.Minute, matchingTokens)}, true, map[string]int{AuditCCXOnly: 1}, 0, 0, 0},
		{"日志不完整不判 CCX 独有", nil,
			[]metrics.UpstreamAttempt{success("r12", time.Hour, matchingTokens)}, false, map[string]int{}, 0, 0, 0},
		{"CCX 之外自用的 Token 不纳入", []NewApiLogEntry{{Type: 2, CreatedAt: at(time.Hour).Unix(), TokenID: 99, RequestID: "x", Quota: 10}},
			nil, true, map[string]int{}, 0, 0, 0},
		{"特殊计费只计未复核", []NewApiLogEntry{log("r13", time.Hour, 900, otherJSON(map[string]any{"billing_mode": "tiered_expr", "group_ratio": 0.5, "cache_tokens": 600, "cache_ratio": 0.1}))},
			[]metrics.UpstreamAttempt{success("r13", time.Hour, matchingTokens)}, true, map[string]int{AuditUnverifiedBilling: 1}, 1, 0, 900.0 / 500000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := buildUsageAudit(config.Config{}, keys, tt.logs, tt.complete, tt.attempts, capture, 500000, start, end)
			if fmt.Sprint(report.Counts) != fmt.Sprint(tt.wantCounts) {
				t.Fatalf("差异计数不符: got=%v want=%v issues=%+v", report.Counts, tt.wantCounts, report.Issues)
			}
			if report.Matched != tt.wantMatched || report.BeforeCapture != tt.wantBefore {
				t.Fatalf("匹配统计不符: matched=%d before=%d", report.Matched, report.BeforeCapture)
			}
			if diff := report.SiteCostUSD - tt.wantSiteCost; diff > 1e-12 || diff < -1e-12 {
				t.Fatalf("站点费用不符: got=%v want=%v", report.SiteCostUSD, tt.wantSiteCost)
			}
			for _, issue := range report.Issues {
				if issue.Detail == "" || issue.Channel != "zero-responses" || issue.KeyMask != "sk-a***" {
					t.Fatalf("差异明细缺少定位信息: %+v", issue)
				}
			}
		})
	}
}

func TestFetchConsumeLogsPagesAndReportsCompleteness(t *testing.T) {
	tests := []struct {
		name         string
		total        int
		served       int
		wantComplete bool
	}{
		{"两页读完", 150, 150, true},
		{"总数对不上视为不完整", 150, 120, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var queries []string
			srv := newMockNewApiServer(t, func(w http.ResponseWriter, r *http.Request) {
				queries = append(queries, r.URL.RawQuery)
				page, _ := strconv.Atoi(r.URL.Query().Get("p"))
				from := (page - 1) * usageAuditPageSize
				to := min(from+usageAuditPageSize, tt.served)
				items := []NewApiLogEntry{}
				for i := from; i < to; i++ {
					items = append(items, NewApiLogEntry{Type: 2, RequestID: fmt.Sprintf("r%d", i)})
				}
				writeEnvelope(w, true, map[string]any{"total": tt.total, "items": items}, "")
			})
			adapter := &NewApiAdapter{HTTPClient: srv.Client()}
			end := time.Unix(1_800_000_000, 0)
			logs, complete, err := adapter.FetchConsumeLogs(context.Background(), srv.URL, "token", "1", "", end.Add(-time.Hour), end)
			if err != nil || len(logs) != tt.served || complete != tt.wantComplete {
				t.Fatalf("logs=%d complete=%v err=%v", len(logs), complete, err)
			}
			if !strings.Contains(queries[0], "type=2") || !strings.Contains(queries[0], "end_timestamp=1799999999") {
				t.Fatalf("查询参数不符: %s", queries[0])
			}
		})
	}
}

type fakeAttemptSource struct {
	attempts []metrics.UpstreamAttempt
	first    time.Time
	keys     []string
}

func (f *fakeAttemptSource) QueryUpstreamAttempts(keys []string, since, until time.Time) ([]metrics.UpstreamAttempt, time.Time, error) {
	f.keys = keys
	return f.attempts, f.first, nil
}

// 端到端：账号绑定的 Key 按指标键找到 CCX 尝试，站点日志按 request_id 对照，报告写入账号快照。
func TestUsageAuditEndpointPersistsReport(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			writeEnvelope(w, true, map[string]any{"quota_per_unit": 500000}, "")
		case "/api/log/self":
			writeEnvelope(w, true, map[string]any{"total": 2, "items": []NewApiLogEntry{
				{Type: 2, CreatedAt: now.Add(-time.Hour).Unix(), ModelName: "gpt-5", Quota: 788, PromptTokens: 1000, CompletionTokens: 100, TokenID: 7, RequestID: "req-ok",
					Other: otherJSON(map[string]any{"model_ratio": 1.25, "group_ratio": 0.5, "completion_ratio": 8, "cache_tokens": 600, "cache_ratio": 0.1})},
				{Type: 2, CreatedAt: now.Add(-30 * time.Minute).Unix(), ModelName: "gpt-5", Quota: 300, TokenID: 7, RequestID: "req-foreign"},
			}}, "")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)

	store := NewAccountStore(filepath.Join(t.TempDir(), "accounts.json"))
	uid, err := store.Upsert(SiteAccount{SiteType: "newapi", BaseURL: site.URL, UserID: "1", AccessToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	cfgManager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })
	const apiKey = "sk-zero-pro-0001"
	upstreamURL := "https://zero.example.com"
	if err := cfgManager.AddResponsesUpstream(config.UpstreamConfig{Name: "zero-pro", BaseURL: upstreamURL, ServiceType: "responses", APIKeys: []string{apiKey},
		APIKeyConfigs: []config.APIKeyConfig{{Key: apiKey, SourceAccountUID: uid, SourceRemoteTokenID: 7}}}); err != nil {
		t.Fatal(err)
	}
	metricsKey := metrics.GenerateMetricsIdentityKey(upstreamURL, apiKey, "responses")
	source := &fakeAttemptSource{first: now.Add(-2 * time.Hour), attempts: []metrics.UpstreamAttempt{{UpstreamRequestID: "req-ok", MetricsKey: metricsKey, Model: "gpt-5",
		Timestamp: now.Add(-time.Hour), Outcome: metrics.AttemptOutcomeSuccess, Tokens: metrics.UsageTokens{Input: 400, CacheRead: 600, Output: 100}}}}
	SetUsageAttemptSource(source)
	t.Cleanup(func() { SetUsageAttemptSource(nil) })

	router := gin.New()
	RegisterRoutes(router.Group("/api"), &Deps{Store: store, CfgManager: cfgManager, Adapter: &NewApiAdapter{HTTPClient: site.Client()}})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/siteaccess/accounts/"+uid+"/usage-audit?hours=24", nil))
	var payload struct {
		Report *UsageAuditReport `json:"report"`
		Error  string            `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || payload.Report == nil {
		t.Fatalf("校准端点: %d %s", w.Code, w.Body.String())
	}
	report := payload.Report
	if report.SiteLogs != 2 || report.Matched != 1 || report.Counts[AuditSiteOnly] != 1 || len(report.Counts) != 1 {
		t.Fatalf("报告不符: %+v", report)
	}
	found := false
	for _, key := range source.keys {
		found = found || key == metricsKey
	}
	if !found {
		t.Fatalf("应按渠道 Key 的指标键查询 CCX 尝试: %v", source.keys)
	}
	account, _, _ := store.Get(uid)
	if account.LastUsageAudit == nil || account.LastUsageAudit.Matched != 1 || account.LastUsageAuditError != "" {
		t.Fatalf("报告应写入账号快照: %+v", account.LastUsageAudit)
	}
	if strings.Contains(w.Body.String(), apiKey) {
		t.Fatal("响应不得包含推理 Key 明文")
	}

	SetUsageAttemptSource(nil)
	if _, err := RunUsageAudit(context.Background(), store, cfgManager, &NewApiAdapter{HTTPClient: site.Client()}, account, 0); err == nil {
		t.Fatal("未启用持久化时应返回诊断")
	}
	account, _, _ = store.Get(uid)
	if account.LastUsageAudit == nil || account.LastUsageAuditError == "" {
		t.Fatalf("失败应保留旧报告并记录诊断: err=%q", account.LastUsageAuditError)
	}
}
