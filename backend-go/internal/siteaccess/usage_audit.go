package siteaccess

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
)

// 用量校准常量，口径见 docs/specs/accounts-and-keys.md「用量校准」。
const (
	DefaultUsageAuditWindow  = 24 * time.Hour
	MaxUsageAuditWindow      = 7 * 24 * time.Hour
	usageAuditLogDelay       = 10 * time.Minute // 站点日志写入延迟，最近这段 CCX 成功请求不判缺失
	usageAuditPageSize       = 100
	usageAuditMaxPages       = 50
	usageAuditMaxIssues      = 50
	usageAuditRelTolerance   = 0.02
	usageAuditTokenTolerance = 10
	newApiLogTypeConsume     = 2
	defaultQuotaPerUnit      = 500000
)

// 差异类别。
const (
	AuditSiteOnly          = "site_only"
	AuditChargedFailure    = "charged_failure"
	AuditChargedCancel     = "charged_cancel"
	AuditChargedRetry      = "charged_retry"
	AuditCCXOnly           = "ccx_only"
	AuditTokenMismatch     = "token_mismatch"
	AuditFormulaMismatch   = "formula_mismatch"
	AuditGroupRatio        = "group_ratio_mismatch"
	AuditModelRatio        = "model_ratio_mismatch"
	AuditCacheNotDiscount  = "cache_not_discounted"
	AuditModelMapped       = "model_mapped"
	AuditUnverifiedBilling = "unverified_billing"
)

// UsageAttemptSource 提供 CCX 记录的上游尝试（由指标持久化实现）。
type UsageAttemptSource interface {
	QueryUpstreamAttempts(metricsKeys []string, since, until time.Time) ([]metrics.UpstreamAttempt, time.Time, error)
}

var (
	usageAttemptSourceMu sync.RWMutex
	usageAttemptSource   UsageAttemptSource
)

// SetUsageAttemptSource 注入上游尝试来源；未启用指标持久化时不注入，校准返回诊断。
func SetUsageAttemptSource(source UsageAttemptSource) {
	usageAttemptSourceMu.Lock()
	defer usageAttemptSourceMu.Unlock()
	usageAttemptSource = source
}

func currentUsageAttemptSource() UsageAttemptSource {
	usageAttemptSourceMu.RLock()
	defer usageAttemptSourceMu.RUnlock()
	return usageAttemptSource
}

// UsageAuditReport 是一次用量校准的结果快照，只读展示，不回写请求记录。
type UsageAuditReport struct {
	WindowStart   time.Time         `json:"windowStart"`
	WindowEnd     time.Time         `json:"windowEnd"`
	GeneratedAt   time.Time         `json:"generatedAt"`
	Complete      bool              `json:"complete"`
	SiteLogs      int               `json:"siteLogs"`
	Matched       int               `json:"matched"`
	BeforeCapture int               `json:"beforeCapture"`
	CCXAttempts   int               `json:"ccxAttempts"`
	Counts        map[string]int    `json:"counts"`
	SiteCostUSD   float64           `json:"siteCostUSD"` // 精确匹配的成功请求，站点实际扣费
	CCXCostUSD    float64           `json:"ccxCostUSD"`  // 同一批请求的 CCX 估算
	Issues        []UsageAuditIssue `json:"issues"`
}

// UsageAuditIssue 是一条差异明细。
type UsageAuditIssue struct {
	Category      string    `json:"category"`
	Time          time.Time `json:"time"`
	Model         string    `json:"model,omitempty"`
	RequestID     string    `json:"requestId,omitempty"`
	Channel       string    `json:"channel,omitempty"`
	KeyMask       string    `json:"keyMask,omitempty"`
	Detail        string    `json:"detail"`
	SiteQuota     int       `json:"siteQuota,omitempty"`
	ExpectedQuota int       `json:"expectedQuota,omitempty"`
}

// NewApiLogEntry 对应 GET /api/log/self 的单条日志，只解析校准用到的字段。
type NewApiLogEntry struct {
	CreatedAt        int64  `json:"created_at"`
	Type             int    `json:"type"`
	ModelName        string `json:"model_name"`
	Quota            int    `json:"quota"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TokenID          int    `json:"token_id"`
	TokenName        string `json:"token_name"`
	Group            string `json:"group"`
	RequestID        string `json:"request_id"`
	Other            string `json:"other"`
}

// FetchConsumeLogs 分页读取 [start, end) 的消费日志。end 固定后新日志不会挤动分页；
// 超过页数上限或总数对不上时 complete=false，调用方不得据此判定缺失。
func (a *NewApiAdapter) FetchConsumeLogs(ctx context.Context, baseURL, accessToken, userID, authTokenMode string, start, end time.Time) ([]NewApiLogEntry, bool, error) {
	var all []NewApiLogEntry
	for page := 1; page <= usageAuditMaxPages; page++ {
		var data struct {
			Total int              `json:"total"`
			Items []NewApiLogEntry `json:"items"`
		}
		path := fmt.Sprintf("/api/log/self?type=%d&start_timestamp=%d&end_timestamp=%d&p=%d&page_size=%d",
			newApiLogTypeConsume, start.Unix(), end.Unix()-1, page, usageAuditPageSize)
		if err := a.doRequest(ctx, http.MethodGet, baseURL, path, accessToken, userID, authTokenMode, nil, &data); err != nil {
			return all, false, fmt.Errorf("[NewApiAdapter-FetchConsumeLogs] %w", err)
		}
		all = append(all, data.Items...)
		if len(data.Items) < usageAuditPageSize || len(all) >= data.Total {
			return all, len(all) >= data.Total, nil
		}
	}
	return all, false, nil
}

// fetchQuotaPerUnit 读取站点额度换算基数，失败按 new-api 默认值。
func (a *NewApiAdapter) fetchQuotaPerUnit(ctx context.Context, baseURL, accessToken, userID, authTokenMode string) float64 {
	var display newApiQuotaDisplay
	if err := a.doRequest(ctx, http.MethodGet, baseURL, "/api/status", accessToken, userID, authTokenMode, nil, &display); err != nil || display.QuotaPerUnit <= 0 {
		return defaultQuotaPerUnit
	}
	return display.QuotaPerUnit
}

// logOther 宽松解析日志 other 字段：fork 可能把数值写成字符串。
type logOther map[string]any

func parseLogOther(raw string) logOther {
	var other logOther
	_ = json.Unmarshal([]byte(raw), &other)
	return other
}

func (o logOther) num(key string) (float64, bool) {
	switch v := o[key].(type) {
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	}
	return 0, false
}

func (o logOther) numOr(key string, fallback float64) float64 {
	if v, ok := o.num(key); ok {
		return v
	}
	return fallback
}

func (o logOther) flag(key string) bool {
	v, _ := o[key].(bool)
	return v
}

func (o logOther) has(key string) bool {
	v, ok := o[key]
	return ok && v != nil && v != false
}

// expectedNewApiQuota 按 new-api 标准算式用日志自带倍率重算额度；分段计费、工具附加费、音频等特殊计费返回 ok=false。
func expectedNewApiQuota(entry NewApiLogEntry, other logOther, quotaPerUnit float64) (int, bool) {
	if mode, _ := other["billing_mode"].(string); mode != "" || other.has("tool_surcharges") || other.has("audio") || other.has("image") {
		return 0, false
	}
	groupRatio, ok := other.num("group_ratio")
	if !ok {
		return 0, false
	}
	if price := other.numOr("model_price", -1); price > 0 {
		return int(math.Round(price * quotaPerUnit * groupRatio)), true
	}
	modelRatio, ok := other.num("model_ratio")
	if !ok {
		return 0, false
	}
	completionRatio := other.numOr("completion_ratio", 1)
	cacheTokens := other.numOr("cache_tokens", 0)
	cacheRatio := other.numOr("cache_ratio", 1)
	creation := other.numOr("cache_creation_tokens", 0)
	creationRatio := other.numOr("cache_creation_ratio", 1)
	creation5m, creation1h := other.numOr("cache_creation_tokens_5m", 0), other.numOr("cache_creation_tokens_1h", 0)

	base := float64(entry.PromptTokens)
	var creationQuota float64
	if other.flag("claude") {
		remaining := math.Max(creation-creation5m-creation1h, 0)
		creationQuota = remaining*creationRatio +
			creation5m*other.numOr("cache_creation_ratio_5m", creationRatio) +
			creation1h*other.numOr("cache_creation_ratio_1h", creationRatio)
	} else {
		base = math.Max(base-cacheTokens-creation, 0)
		creationQuota = creation * creationRatio
	}
	ratio := modelRatio * groupRatio
	quota := math.Round((base + cacheTokens*cacheRatio + creationQuota + float64(entry.CompletionTokens)*completionRatio) * ratio)
	if ratio != 0 && quota <= 0 {
		quota = 1
	}
	return int(quota), true
}

// siteInputTokens 换算站点日志的总输入：Claude 语义 prompt 不含缓存，其余语义已包含。
func siteInputTokens(entry NewApiLogEntry, other logOther) int64 {
	total := int64(entry.PromptTokens)
	if other.flag("claude") {
		total += int64(other.numOr("cache_tokens", 0) + other.numOr("cache_creation_tokens", 0))
	}
	return total
}

// beyondTolerance 判断差值同时超过绝对阈值与 2% 相对阈值。
func beyondTolerance(a, b int64, abs float64) bool {
	diff := math.Abs(float64(a - b))
	return diff > abs && diff > usageAuditRelTolerance*math.Max(math.Abs(float64(a)), math.Abs(float64(b)))
}

type auditKey struct {
	accountKey
	metricsKeys []string
}

type usageAuditor struct {
	report       *UsageAuditReport
	cfg          config.Config
	quotaPerUnit float64
}

func (u *usageAuditor) add(issue UsageAuditIssue) {
	u.report.Counts[issue.Category]++
	if len(u.report.Issues) < usageAuditMaxIssues {
		u.report.Issues = append(u.report.Issues, issue)
	}
}

// buildUsageAudit 对照站点消费日志与 CCX 上游尝试（纯函数）。
func buildUsageAudit(cfg config.Config, keys []auditKey, logs []NewApiLogEntry, logsComplete bool, attempts []metrics.UpstreamAttempt, firstCapture time.Time, quotaPerUnit float64, start, end time.Time) *UsageAuditReport {
	report := &UsageAuditReport{WindowStart: start, WindowEnd: end, GeneratedAt: time.Now(), Complete: logsComplete,
		CCXAttempts: len(attempts), Counts: map[string]int{}, Issues: []UsageAuditIssue{}}
	auditor := &usageAuditor{report: report, cfg: cfg, quotaPerUnit: quotaPerUnit}

	keyByMetrics := map[string]*auditKey{}
	keyByToken := map[int]*auditKey{}
	for i := range keys {
		for _, mk := range keys[i].metricsKeys {
			keyByMetrics[mk] = &keys[i]
		}
		if id := keys[i].link.RemoteTokenID; id > 0 {
			keyByToken[id] = &keys[i]
		}
	}
	attemptByID := make(map[string]metrics.UpstreamAttempt, len(attempts))
	for _, attempt := range attempts {
		attemptByID[attempt.UpstreamRequestID] = attempt
	}

	seen := map[string]bool{}
	for _, entry := range logs {
		if entry.Type != newApiLogTypeConsume {
			continue
		}
		attempt, matched := attemptByID[entry.RequestID]
		matched = matched && entry.RequestID != ""
		owner := keyByToken[entry.TokenID]
		if matched {
			owner = keyByMetrics[attempt.MetricsKey]
		}
		if owner == nil || (entry.RequestID != "" && seen[entry.RequestID]) {
			continue // 用户在 CCX 之外自用的 Token 不纳入
		}
		seen[entry.RequestID] = true
		report.SiteLogs++
		at := time.Unix(entry.CreatedAt, 0)
		issue := UsageAuditIssue{Time: at, Model: entry.ModelName, RequestID: entry.RequestID, Channel: owner.channel.Name, KeyMask: owner.link.MaskedKey, SiteQuota: entry.Quota}
		other := parseLogOther(entry.Other)

		if !matched {
			if firstCapture.IsZero() || at.Before(firstCapture) {
				report.BeforeCapture++
				continue
			}
			issue.Category = AuditSiteOnly
			issue.Detail = fmt.Sprintf("站点扣费 %d 额度，CCX 没有该请求标识的记录，可能是 Key 在 CCX 之外被使用", entry.Quota)
			auditor.add(issue)
			continue
		}
		report.Matched++
		if attempt.Outcome == metrics.AttemptOutcomeSuccess {
			auditor.compareSuccess(entry, other, attempt, owner, issue)
		} else if entry.Quota > 0 {
			issue.Category, issue.Detail = chargedCategory(attempt.Outcome)
			issue.Detail = fmt.Sprintf(issue.Detail, entry.Quota)
			auditor.add(issue)
		}
		auditor.checkBilling(entry, other, owner, issue)
	}

	cutoff := end.Add(-usageAuditLogDelay)
	for _, attempt := range attempts {
		if !logsComplete || attempt.Outcome != metrics.AttemptOutcomeSuccess || seen[attempt.UpstreamRequestID] || !attempt.Timestamp.Before(cutoff) {
			continue
		}
		owner := keyByMetrics[attempt.MetricsKey]
		if owner == nil {
			continue
		}
		auditor.add(UsageAuditIssue{Category: AuditCCXOnly, Time: attempt.Timestamp, Model: attempt.Model, RequestID: attempt.UpstreamRequestID,
			Channel: owner.channel.Name, KeyMask: owner.link.MaskedKey, Detail: "CCX 记录成功，站点窗口内没有对应扣费日志"})
	}
	sort.SliceStable(report.Issues, func(i, j int) bool { return report.Issues[i].Time.After(report.Issues[j].Time) })
	return report
}

func chargedCategory(outcome string) (string, string) {
	switch outcome {
	case metrics.AttemptOutcomeFailure:
		return AuditChargedFailure, "CCX 记为失败，站点仍扣费 %d 额度，CCX 估算费用未计入"
	case metrics.AttemptOutcomeClientCancel:
		return AuditChargedCancel, "客户端已取消，站点仍扣费 %d 额度，CCX 估算费用未计入"
	default:
		return AuditChargedRetry, "CCX 内部重试已丢弃该尝试，站点仍扣费 %d 额度，CCX 估算费用未计入"
	}
}

func (u *usageAuditor) compareSuccess(entry NewApiLogEntry, other logOther, attempt metrics.UpstreamAttempt, owner *auditKey, issue UsageAuditIssue) {
	tokens := attempt.Tokens
	channel := owner.channel
	u.report.SiteCostUSD += float64(entry.Quota) / u.quotaPerUnit
	u.report.CCXCostUSD += metrics.CalculateTokenCostUSDForChannel(attempt.Model, &channel, u.cfg.UpstreamModelCapabilities, tokens)

	ccxInput := tokens.Input + tokens.CacheRead + tokens.CacheCreation
	siteInput := siteInputTokens(entry, other)
	siteCacheRead := int64(other.numOr("cache_tokens", 0))
	var diffs []string
	if int64(entry.CompletionTokens) != tokens.Output {
		diffs = append(diffs, fmt.Sprintf("输出 站点 %d / CCX %d", entry.CompletionTokens, tokens.Output))
	}
	if beyondTolerance(siteInput, ccxInput, usageAuditTokenTolerance) {
		diffs = append(diffs, fmt.Sprintf("总输入 站点 %d / CCX %d", siteInput, ccxInput))
	}
	if siteCacheRead != tokens.CacheRead {
		diffs = append(diffs, fmt.Sprintf("缓存读取 站点 %d / CCX %d", siteCacheRead, tokens.CacheRead))
	}
	if len(diffs) != 0 {
		issue.Category, issue.Detail = AuditTokenMismatch, "Token 不一致："+strings.Join(diffs, "；")
		u.add(issue)
	}
}

func (u *usageAuditor) checkBilling(entry NewApiLogEntry, other logOther, owner *auditKey, issue UsageAuditIssue) {
	if expected, ok := expectedNewApiQuota(entry, other, u.quotaPerUnit); !ok {
		if entry.Quota > 0 {
			u.report.Counts[AuditUnverifiedBilling]++
		}
	} else if beyondTolerance(int64(entry.Quota), int64(expected), 1) {
		item := issue
		item.Category, item.ExpectedQuota = AuditFormulaMismatch, expected
		item.Detail = fmt.Sprintf("实际扣费 %d 额度，按日志公示倍率应为 %d 额度", entry.Quota, expected)
		u.add(item)
	}
	if groupRatio, ok := other.num("group_ratio"); ok && owner.channel.GroupMultiplier != nil && math.Abs(groupRatio-*owner.channel.GroupMultiplier) > 1e-9 {
		item := issue
		item.Category = AuditGroupRatio
		item.Detail = fmt.Sprintf("日志分组倍率 %g，CCX 同步值 %g", groupRatio, *owner.channel.GroupMultiplier)
		u.add(item)
	}
	if modelRatio, ok := other.num("model_ratio"); ok && other.numOr("model_price", -1) <= 0 {
		if price, found := owner.channel.SitePricing[entry.ModelName]; found && price.Input > 0 && math.Abs(modelRatio*newApiUSDPerMillionPerRatio-price.Input) > price.Input*0.01 {
			item := issue
			item.Category = AuditModelRatio
			item.Detail = fmt.Sprintf("日志模型倍率 %g（输入 $%g/1M），站点价格快照输入 $%g/1M", modelRatio, modelRatio*newApiUSDPerMillionPerRatio, price.Input)
			u.add(item)
		}
	}
	if cached := other.numOr("cache_tokens", 0); cached > 0 && other.numOr("cache_ratio", 1) >= 1 {
		item := issue
		item.Category = AuditCacheNotDiscount
		item.Detail = fmt.Sprintf("缓存读取 %g token 按 cache_ratio=%g 计费，未打折", cached, other.numOr("cache_ratio", 1))
		u.add(item)
	}
	if other.flag("is_model_mapped") {
		item := issue
		upstreamModel, _ := other["upstream_model_name"].(string)
		item.Category = AuditModelMapped
		item.Detail = fmt.Sprintf("站点把 %s 映射到 %s 处理", entry.ModelName, upstreamModel)
		u.add(item)
	}
}

var protocolChannelKinds = map[string]scheduler.ChannelKind{
	"messages": scheduler.ChannelKindMessages, "chat": scheduler.ChannelKindChat,
	"responses": scheduler.ChannelKindResponses, "gemini": scheduler.ChannelKindGemini,
}

// auditKeysForAccount 计算账号所属 Key 在各 BaseURL 下的指标键。
func auditKeysForAccount(cfg config.Config, account SiteAccount) ([]auditKey, []string) {
	var keys []auditKey
	var all []string
	for _, key := range accountKeys(cfg, account) {
		serviceType := scheduler.NormalizedMetricsServiceType(protocolChannelKinds[key.protocol], key.channel.ServiceType)
		item := auditKey{accountKey: key}
		for _, baseURL := range key.channel.GetAllBaseURLs() {
			item.metricsKeys = append(item.metricsKeys, metrics.GenerateMetricsLookupKeys(baseURL, key.key, serviceType)...)
		}
		all = append(all, item.metricsKeys...)
		keys = append(keys, item)
	}
	return keys, all
}

// RunUsageAudit 生成账号的用量校准报告并写入快照；失败保留旧报告，只记录诊断。
func RunUsageAudit(ctx context.Context, store *AccountStore, cfgManager *config.ConfigManager, adapter *NewApiAdapter, account SiteAccount, window time.Duration) (*UsageAuditReport, error) {
	report, err := generateUsageAudit(ctx, cfgManager, adapter, account, window)
	patchErr := store.Patch(account.UID, func(current *SiteAccount) error {
		if err != nil {
			current.LastUsageAuditError = err.Error()
			return nil
		}
		current.LastUsageAudit, current.LastUsageAuditError = report, ""
		return nil
	})
	if err != nil {
		return nil, err
	}
	if patchErr != nil {
		return report, fmt.Errorf("保存校准报告失败: %w", patchErr)
	}
	return report, nil
}

func generateUsageAudit(ctx context.Context, cfgManager *config.ConfigManager, adapter *NewApiAdapter, account SiteAccount, window time.Duration) (*UsageAuditReport, error) {
	if account.SiteType == "sub2api" || account.CredentialMode == "key" {
		return nil, fmt.Errorf("仅管理令牌接入的 new-api 账号支持用量校准")
	}
	source := currentUsageAttemptSource()
	if source == nil {
		return nil, fmt.Errorf("未启用指标持久化，CCX 没有可对照的上游请求记录")
	}
	if window <= 0 {
		window = DefaultUsageAuditWindow
	}
	window = min(window, MaxUsageAuditWindow)
	token, err := account.plaintextAccessToken()
	if err != nil {
		return nil, err
	}
	end := time.Now().Truncate(time.Second)
	start := end.Add(-window)
	cfg := cfgManager.GetConfig()
	keys, metricsKeys := auditKeysForAccount(cfg, account)
	attempts, firstCapture, err := source.QueryUpstreamAttempts(metricsKeys, start, end)
	if err != nil {
		return nil, fmt.Errorf("读取 CCX 上游请求记录失败: %w", err)
	}
	logs, complete, err := adapter.FetchConsumeLogs(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, start, end)
	if err != nil {
		return nil, fmt.Errorf("读取站点使用日志失败: %w", err)
	}
	quotaPerUnit := adapter.fetchQuotaPerUnit(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode)
	return buildUsageAudit(cfg, keys, logs, complete, attempts, firstCapture, quotaPerUnit, start, end), nil
}
