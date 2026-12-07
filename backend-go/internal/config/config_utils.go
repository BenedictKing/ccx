package config

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

// ============== 工具函数 ==============

const defaultCopilotBaseURL = "https://api.githubcopilot.com"

// deduplicateStrings 去重字符串切片，保持原始顺序
func deduplicateStrings(items []string) []string {
	if len(items) <= 1 {
		return items
	}
	seen := make(map[string]struct{}, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		if _, exists := seen[item]; !exists {
			seen[item] = struct{}{}
			result = append(result, item)
		}
	}
	return result
}

func normalizeUpstreamServiceType(serviceType, fallback string) string {
	trimmed := strings.TrimSpace(serviceType)
	if trimmed != "" {
		return trimmed
	}
	return fallback
}

func normalizeAuthHeader(authHeader string) string {
	return strings.ToLower(strings.TrimSpace(authHeader))
}

func validateAuthHeader(authHeader string) error {
	switch normalizeAuthHeader(authHeader) {
	case "", "auto", "bearer", "x-api-key":
		return nil
	default:
		return fmt.Errorf("authHeader 仅支持 auto、bearer 或 x-api-key，当前为 %s", authHeader)
	}
}

func applyAuthHeader(authHeader string) (string, error) {
	normalized := normalizeAuthHeader(authHeader)
	if err := validateAuthHeader(normalized); err != nil {
		return "", err
	}
	if normalized == "auto" {
		return "", nil
	}
	return normalized, nil
}

// deduplicateBaseURLs 去重 BaseURLs，忽略尾部 / 和默认版本前缀差异，保留 # 语义。
func deduplicateBaseURLs(urls []string, serviceType string) []string {
	if len(urls) == 0 {
		return urls
	}
	seen := make(map[string]struct{}, len(urls))
	result := make([]string, 0, len(urls))
	for _, rawURL := range urls {
		canonical := utils.CanonicalBaseURL(rawURL, serviceType)
		if canonical == "" {
			continue
		}
		if _, exists := seen[canonical]; !exists {
			seen[canonical] = struct{}{}
			result = append(result, canonical)
		}
	}
	return result
}

func applyDefaultBaseURL(upstream *UpstreamConfig) {
	if upstream == nil || upstream.ServiceType != "copilot" || strings.TrimSpace(upstream.BaseURL) != "" || len(upstream.BaseURLs) > 0 {
		return
	}
	upstream.BaseURL = defaultCopilotBaseURL
}

// ConfigError 配置错误
type ConfigError struct {
	Message string
	Cause   error
}

func (e *ConfigError) Error() string {
	return e.Message
}

func (e *ConfigError) Unwrap() error {
	return e.Cause
}

var (
	ErrUnsupportedServiceType     = errors.New("unsupported service type")
	ErrDuplicateChannelName       = errors.New("duplicate channel name")
	ErrInvalidEmbeddingCapability = errors.New("invalid embedding capability")
)

// ============== 模型重定向 ==============

// RedirectModel 模型重定向
func RedirectModel(model string, upstream *UpstreamConfig) string {
	redirected, _ := RedirectModelWithMatch(model, upstream)
	return redirected
}

// RedirectModelWithMatch 返回模型重定向结果，并标记是否命中 ModelMapping。
func RedirectModelWithMatch(model string, upstream *UpstreamConfig) (string, bool) {
	mapped, _, match := RedirectModelWithRule(model, upstream)
	return mapped, match != ""
}

// RedirectModelWithRule 返回实际执行的规则，供观测复用，避免重新推断匹配。
func RedirectModelWithRule(model string, upstream *UpstreamConfig) (string, string, string) {
	if upstream == nil || upstream.ModelMapping == nil || len(upstream.ModelMapping) == 0 {
		return model, "", ""
	}

	// 直接匹配（精确匹配优先）
	if mapped, ok := upstream.ModelMapping[model]; ok {
		return mapped, model, "exact"
	}

	// 模糊匹配：最长匹配优先，同长度按字典序固定选择，避免 map 遍历顺序影响结果。
	type mapping struct {
		source string
		target string
	}
	mappings := make([]mapping, 0, len(upstream.ModelMapping))
	for source, target := range upstream.ModelMapping {
		mappings = append(mappings, mapping{source, target})
	}
	sort.Slice(mappings, func(i, j int) bool {
		if len(mappings[i].source) == len(mappings[j].source) {
			return mappings[i].source < mappings[j].source
		}
		return len(mappings[i].source) > len(mappings[j].source)
	})

	for _, m := range mappings {
		if strings.Contains(model, m.source) {
			return m.target, m.source, "contains"
		}
	}

	return model, "", ""
}

// ResolveReasoningEffort 根据原始模型名解析 reasoning effort
func ResolveReasoningEffort(model string, upstream *UpstreamConfig) string {
	if upstream == nil || upstream.ReasoningMapping == nil || len(upstream.ReasoningMapping) == 0 {
		return ""
	}
	if effort, ok := upstream.ReasoningMapping[model]; ok {
		return normalizeModelReasoningEffort(RedirectModel(model, upstream), NormalizeReasoningEffortForUpstream(upstream, effort))
	}
	type mapping struct {
		source string
		effort string
	}
	mappings := make([]mapping, 0, len(upstream.ReasoningMapping))
	for source, effort := range upstream.ReasoningMapping {
		mappings = append(mappings, mapping{source, effort})
	}
	sort.Slice(mappings, func(i, j int) bool {
		return len(mappings[i].source) > len(mappings[j].source)
	})
	for _, m := range mappings {
		if strings.Contains(model, m.source) {
			return normalizeModelReasoningEffort(RedirectModel(model, upstream), NormalizeReasoningEffortForUpstream(upstream, m.effort))
		}
	}
	return ""
}

// NormalizeReasoningEffortForUpstream 将通用 effort 收敛到特定上游实际支持的枚举。
func NormalizeReasoningEffortForUpstream(upstream *UpstreamConfig, effort string) string {
	effort = strings.TrimSpace(effort)
	if !isMiMoResponsesUpstream(upstream) {
		return effort
	}
	switch effort {
	case "max", "xhigh":
		return "high"
	case "off":
		return "none"
	default:
		return effort
	}
}

// NormalizeReasoningObjectForUpstream 修正透传请求中上游不支持的 reasoning.effort。
func NormalizeReasoningObjectForUpstream(req map[string]interface{}, upstream *UpstreamConfig) {
	if req == nil || !isMiMoResponsesUpstream(upstream) {
		return
	}
	reasoning, ok := req["reasoning"].(map[string]interface{})
	if !ok || reasoning == nil {
		return
	}
	effort, _ := reasoning["effort"].(string)
	if normalized := NormalizeReasoningEffortForUpstream(upstream, effort); normalized != effort {
		reasoning["effort"] = normalized
	}
}

// NormalizeReasoningRequestForModel 仅在渠道显式选择 reasoning_effort 兼容样式时转换客户端参数。
func NormalizeReasoningRequestForModel(req map[string]interface{}, upstream *UpstreamConfig) {
	if req == nil || upstream == nil || upstream.ReasoningParamStyle != "reasoning_effort" {
		return
	}
	effort, _ := req["reasoning_effort"].(string)
	if effort == "" {
		if reasoning, ok := req["reasoning"].(map[string]interface{}); ok {
			effort, _ = reasoning["effort"].(string)
		}
	}
	model, _ := req["model"].(string)
	capability := ResolveUpstreamCapability(model, nil, nil).Capability
	if capability.Provider == "zai" && capability.ThinkingMode == "thinking" &&
		slices.Equal(capability.ReasoningEfforts, []string{"low", "high", "max"}) {
		if thinking, ok := req["thinking"].(map[string]interface{}); ok && thinking["type"] == "disabled" {
			thinking["type"] = "enabled"
			if effort == "" {
				effort = "low"
			}
		}
	}
	normalized := normalizeModelReasoningEffort(model, effort)
	ApplyReasoningParamStyle(req, "reasoning_effort", normalized)
	if effort != "" && normalized == "" {
		delete(req, "reasoning_effort")
	}
}

func normalizeModelReasoningEffort(model, effort string) string {
	if effort == "" {
		return ""
	}
	capability := ResolveUpstreamCapability(model, nil, nil).Capability
	if (capability.Provider != "moonshot" && capability.Provider != "zai") ||
		!slices.Equal(capability.ReasoningEfforts, []string{"low", "high", "max"}) {
		return effort
	}
	switch effort {
	case "none", "off", "minimal":
		return "low"
	case "medium":
		return "high"
	case "xhigh":
		return "max"
	case "auto":
		return ""
	default:
		return effort
	}
}

func isMiMoResponsesUpstream(upstream *UpstreamConfig) bool {
	if upstream == nil || !strings.EqualFold(strings.TrimSpace(upstream.ServiceType), "responses") {
		return false
	}
	if strings.Contains(strings.ToLower(upstream.BaseURL), "xiaomimimo.com") {
		return true
	}
	for _, baseURL := range upstream.BaseURLs {
		if strings.Contains(strings.ToLower(baseURL), "xiaomimimo.com") {
			return true
		}
	}
	return false
}

// ApplyReasoningParamStyle 将统一的 reasoning effort 写成上游要求的参数形态。
func ApplyReasoningParamStyle(req map[string]interface{}, style string, effort string) {
	if req == nil {
		return
	}

	switch style {
	case "thinking":
		delete(req, "reasoning")
		delete(req, "reasoning_effort")
		if effort == "" {
			return
		}
		if effort == "off" || effort == "none" {
			req["thinking"] = map[string]interface{}{"type": "disabled"}
			return
		}
		req["thinking"] = map[string]interface{}{"type": "enabled"}
	case "reasoning_effort":
		delete(req, "reasoning")
		if effort != "" {
			req["reasoning_effort"] = effort
		}
	default:
		if effort != "" {
			req["reasoning"] = map[string]interface{}{"effort": effort}
		}
	}
}

func isValidReasoningEffort(reasoning string) bool {
	switch reasoning {
	case "", "off", "none", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

// ============== 渠道状态与优先级辅助函数 ==============

// GetChannelStatus 获取渠道状态（带默认值处理）
func GetChannelStatus(upstream *UpstreamConfig) string {
	if upstream.Status == "" {
		return "active"
	}
	return upstream.Status
}

// GetChannelAdminState 获取渠道管理员配置状态。
func GetChannelAdminState(upstream *UpstreamConfig) string {
	return GetChannelStatus(upstream)
}

// GetChannelRuntimeState 获取渠道运行时状态视图（不依赖 metrics，仅反映配置侧可观察状态）。
func GetChannelRuntimeState(upstream *UpstreamConfig) string {
	if upstream == nil {
		return "unknown"
	}
	if len(upstream.DisabledAPIKeys) > 0 {
		return "disabled_keys_present"
	}
	if len(upstream.APIKeys) == 0 {
		return "no_active_keys"
	}
	return "ready"
}

// GetChannelEffectiveState 获取渠道当前有效状态视图。
func GetChannelEffectiveState(upstream *UpstreamConfig) string {
	if upstream == nil {
		return "unknown"
	}
	adminState := GetChannelAdminState(upstream)
	if adminState != "active" {
		return adminState
	}
	if len(upstream.APIKeys) == 0 {
		return "degraded"
	}
	return "active"
}

// mergeSubmittedAPIKeys 按“打开时基线 vs 提交值 vs 当前值”三方合并渠道更新提交的 Key 列表。
//
// base 是调用方打开编辑表单时的可用 Key 快照；为 nil 时以当前可用 Key 为基线，保持整表提交的旧调用行为
// （提交的禁用 Key 视为显式恢复，与 Add*APIKey 一致，同时从禁用列表移出，不再同时出现在两个列表）。
//   - 提交值相对基线新增的 Key 视为用户显式添加：进入可用列表，若仍在禁用列表中一并移出；
//   - 基线中有而提交值没有的 Key 视为用户删除：从可用列表移除；
//   - 其余 Key 沿用当前状态：编辑期间被自动拉黑的 Key 即使仍在提交值中也留在禁用列表，
//     编辑期间由定时恢复或其他会话加入可用列表的 Key 保留在末尾。
//
// 返回合并后的可用 Key（未去重）和因提交而保持禁用的 Key。调用方持有配置写锁，upstream 已是候选副本。
func mergeSubmittedAPIKeys(upstream *UpstreamConfig, base, submitted []string) (merged, keptDisabled []string) {
	current := upstream.APIKeys
	disabled := make(map[string]bool, len(upstream.DisabledAPIKeys))
	for _, dk := range upstream.DisabledAPIKeys {
		disabled[dk.Key] = true
	}
	if base == nil {
		base = current
	}

	merged = make([]string, 0, len(submitted))
	for _, key := range submitted {
		switch {
		case !slices.Contains(base, key):
			merged = append(merged, key)
			if disabled[key] {
				upstream.DisabledAPIKeys = slices.DeleteFunc(upstream.DisabledAPIKeys, func(dk DisabledKeyInfo) bool { return dk.Key == key })
				removeDisabledKeyModelsForKey(upstream, key)
				delete(disabled, key)
			}
		case slices.Contains(current, key):
			merged = append(merged, key)
		case disabled[key] && !slices.Contains(keptDisabled, key):
			keptDisabled = append(keptDisabled, key)
		}
	}
	for _, key := range current {
		if !slices.Contains(submitted, key) && !slices.Contains(base, key) {
			merged = append(merged, key)
		}
	}
	return merged, keptDisabled
}

// applyAPIKeysUpdate 保留现用和历史 Key 的顺序；单 Key 更换按去重前的数量判断。
// baseKeys 是可选的编辑基线（UpstreamUpdate.BaseAPIKeys），合并规则见 mergeSubmittedAPIKeys。
func applyAPIKeysUpdate(upstream *UpstreamConfig, newKeys []string, index int, channelLabel string, baseKeys ...[]string) bool {
	if newKeys == nil {
		return false
	}
	var base []string
	if len(baseKeys) > 0 {
		base = baseKeys[0]
	}
	submitted := newKeys
	newKeys, keptDisabled := mergeSubmittedAPIKeys(upstream, base, submitted)
	for _, key := range keptDisabled {
		log.Printf("[Config-Upstream] %s [%d] %s: Key %s 仍在禁用列表，保存编辑时未放回可用列表", channelLabel, index, upstream.Name, utils.MaskAPIKey(key))
	}
	// 合并结果与提交值一致时沿用提交值判断单 Key 更换，保持按去重前数量判断的既有语义。
	if slices.Equal(deduplicateStrings(newKeys), deduplicateStrings(submitted)) {
		newKeys = submitted
	}
	active := make(map[string]bool, len(newKeys))
	for _, key := range newKeys {
		active[key] = true
	}
	for _, key := range upstream.APIKeys {
		if active[key] || slices.Contains(upstream.HistoricalAPIKeys, key) {
			continue
		}
		upstream.HistoricalAPIKeys = append(upstream.HistoricalAPIKeys, key)
		log.Printf("[Config-Upstream] %s [%d] %s: Key %s 已移入历史列表", channelLabel, index, upstream.Name, utils.MaskAPIKey(key))
	}
	var history []string
	for _, key := range upstream.HistoricalAPIKeys {
		if active[key] {
			log.Printf("[Config-Upstream] %s [%d] %s: Key %s 已从历史列表恢复", channelLabel, index, upstream.Name, utils.MaskAPIKey(key))
			continue
		}
		history = append(history, key)
	}
	upstream.HistoricalAPIKeys = history
	wasSuspended := upstream.Status == "suspended"
	reset := applySingleKeyReplacementTransition(upstream, newKeys)
	if wasSuspended && reset {
		log.Printf("[Config-Upstream] %s [%d] %s 已从暂停状态自动激活（单 key 更换）", channelLabel, index, upstream.Name)
	}
	upstream.APIKeys = deduplicateStrings(newKeys)
	return reset
}

func applyTimeoutUpdates(upstream *UpstreamConfig, updates UpstreamUpdate) error {
	if updates.RequestTimeoutMs != nil {
		if err := validateRequestTimeoutMs(*updates.RequestTimeoutMs); err != nil {
			return err
		}
		upstream.RequestTimeoutMs = *updates.RequestTimeoutMs
	}
	if updates.ResponseHeaderTimeoutMs != nil {
		if err := validateResponseHeaderTimeoutMs(*updates.ResponseHeaderTimeoutMs); err != nil {
			return err
		}
		upstream.ResponseHeaderTimeoutMs = *updates.ResponseHeaderTimeoutMs
	}
	if updates.StreamFirstContentTimeoutMs != nil {
		if err := validateStreamFirstContentTimeoutMs(*updates.StreamFirstContentTimeoutMs); err != nil {
			return err
		}
		upstream.StreamFirstContentTimeoutMs = *updates.StreamFirstContentTimeoutMs
	}
	if updates.StreamInactivityTimeoutMs != nil {
		if err := validateStreamInactivityTimeoutMs(*updates.StreamInactivityTimeoutMs); err != nil {
			return err
		}
		upstream.StreamInactivityTimeoutMs = *updates.StreamInactivityTimeoutMs
	}
	if updates.StreamToolCallIdleTimeoutMs != nil {
		if err := validateStreamToolCallIdleTimeoutMs(*updates.StreamToolCallIdleTimeoutMs); err != nil {
			return err
		}
		upstream.StreamToolCallIdleTimeoutMs = *updates.StreamToolCallIdleTimeoutMs
	}
	return nil
}

func applyRateLimitUpdates(upstream *UpstreamConfig, updates UpstreamUpdate) error {
	if updates.RateLimitRPM != nil {
		if *updates.RateLimitRPM < 0 {
			return fmt.Errorf("rateLimitRpm 不能为负数")
		}
		upstream.RateLimitRPM = *updates.RateLimitRPM
	}
	if updates.RateLimitWindowMinutes != nil {
		if *updates.RateLimitWindowMinutes < 0 {
			return fmt.Errorf("rateLimitWindowMinutes 不能为负数")
		}
		upstream.RateLimitWindowMinutes = *updates.RateLimitWindowMinutes
	}
	if updates.RateLimitBurst != nil {
		if *updates.RateLimitBurst < 0 {
			return fmt.Errorf("rateLimitBurst 不能为负数")
		}
		upstream.RateLimitBurst = *updates.RateLimitBurst
	}
	if updates.RateLimitMaxConcurrent != nil {
		if *updates.RateLimitMaxConcurrent < 0 {
			return fmt.Errorf("rateLimitMaxConcurrent 不能为负数")
		}
		upstream.RateLimitMaxConcurrent = *updates.RateLimitMaxConcurrent
	}
	if updates.RateLimitAutoFromHeaders != nil {
		value := *updates.RateLimitAutoFromHeaders
		upstream.RateLimitAutoFromHeaders = &value
	}
	return nil
}

// applySingleKeyReplacementTransition 统一处理“单 key 更换”带来的自动激活与熔断重置判定。
func applySingleKeyReplacementTransition(upstream *UpstreamConfig, newKeys []string) (shouldResetMetrics bool) {
	if upstream == nil {
		return false
	}
	if len(upstream.APIKeys) == 1 && len(newKeys) == 1 && upstream.APIKeys[0] != newKeys[0] {
		if upstream.Status == "suspended" && !upstream.ManuallySuspended {
			upstream.Status = "active"
		}
		return true
	}
	return false
}

// GetChannelPriority 获取渠道优先级（带默认值处理）
func GetChannelPriority(upstream *UpstreamConfig, index int) int {
	if upstream.Priority == 0 {
		return index
	}
	return upstream.Priority
}

// IsChannelInPromotion 检查渠道是否处于促销期
func IsChannelInPromotion(upstream *UpstreamConfig) bool {
	if upstream.PromotionUntil == nil {
		return false
	}
	return time.Now().Before(*upstream.PromotionUntil)
}

// withClonedChannelLists 隔离渠道列表，saveConfigLocked 可能补齐任意协议的旧渠道 UID。
func (cfg Config) withClonedChannelLists() Config {
	cfg.cloneOtherChannelLists(nil)
	return cfg
}

// 新增渠道已为目标列表分配新数组；其余列表也需隔离，以免保存时补 UID 影响原配置。
func (cfg *Config) cloneOtherChannelLists(replaced *[]UpstreamConfig) {
	for _, channels := range [...]*[]UpstreamConfig{
		&cfg.Upstream, &cfg.ChatUpstream, &cfg.ResponsesUpstream, &cfg.GeminiUpstream, &cfg.ImagesUpstream, &cfg.VectorsUpstream,
	} {
		if channels != replaced {
			*channels = slices.Clone(*channels)
		}
	}
}

func (cfg Config) forChannelUpdate(protocol string, index int) (Config, *UpstreamConfig) {
	cfg = cfg.withClonedChannelLists()
	channel := &UpstreamsForProtocol(cfg, protocol)[index]
	*channel = *channel.Clone()
	return cfg, channel
}

// ============== UpstreamConfig 方法 ==============

// Clone 深拷贝 UpstreamConfig（用于避免并发修改问题）
// 在多 BaseURL failover 场景下，需要临时修改 BaseURL 字段，
// 使用深拷贝可避免并发请求之间的竞态条件
func (u *UpstreamConfig) Clone() *UpstreamConfig {
	cloned := *u // 浅拷贝
	cloned.GroupMultiplier = cloneGroupMultiplier(u.GroupMultiplier)
	cloned.RechargeRate = cloneGroupMultiplier(u.RechargeRate)
	cloned.SitePricing = maps.Clone(u.SitePricing)
	cloned.ReasoningMapping = maps.Clone(u.ReasoningMapping)

	// 深拷贝切片字段
	if u.BaseURLs != nil {
		cloned.BaseURLs = make([]string, len(u.BaseURLs))
		copy(cloned.BaseURLs, u.BaseURLs)
	}
	if u.APIKeys != nil {
		cloned.APIKeys = make([]string, len(u.APIKeys))
		copy(cloned.APIKeys, u.APIKeys)
	}
	if u.APIKeyConfigs != nil {
		cloned.APIKeyConfigs = make([]APIKeyConfig, len(u.APIKeyConfigs))
		for i, cfg := range u.APIKeyConfigs {
			cloned.APIKeyConfigs[i] = cloneAPIKeyConfig(cfg)
		}
	}
	if u.HistoricalAPIKeys != nil {
		cloned.HistoricalAPIKeys = make([]string, len(u.HistoricalAPIKeys))
		copy(cloned.HistoricalAPIKeys, u.HistoricalAPIKeys)
	}
	if u.ModelMapping != nil {
		cloned.ModelMapping = make(map[string]string, len(u.ModelMapping))
		for k, v := range u.ModelMapping {
			cloned.ModelMapping[k] = v
		}
	}
	if u.ModelCapabilities != nil {
		cloned.ModelCapabilities = make(map[string]UpstreamModelCapability, len(u.ModelCapabilities))
		for k, v := range u.ModelCapabilities {
			cloned.ModelCapabilities[k] = cloneUpstreamModelCapability(v)
		}
	}
	if u.EmbeddingCapabilities != nil {
		cloned.EmbeddingCapabilities = make(map[string]EmbeddingCapability, len(u.EmbeddingCapabilities))
		for k, v := range u.EmbeddingCapabilities {
			cloned.EmbeddingCapabilities[k] = cloneEmbeddingCapability(v)
		}
	}
	cloned.DefaultCapability = cloneUpstreamModelCapability(u.DefaultCapability)
	if u.CustomHeaders != nil {
		cloned.CustomHeaders = make(map[string]string, len(u.CustomHeaders))
		for k, v := range u.CustomHeaders {
			cloned.CustomHeaders[k] = v
		}
	}
	if u.PromotionUntil != nil {
		t := *u.PromotionUntil
		cloned.PromotionUntil = &t
	}
	if u.SupportedModels != nil {
		cloned.SupportedModels = make([]string, len(u.SupportedModels))
		copy(cloned.SupportedModels, u.SupportedModels)
	}
	if u.DisabledAPIKeys != nil {
		cloned.DisabledAPIKeys = make([]DisabledKeyInfo, len(u.DisabledAPIKeys))
		for i, dk := range u.DisabledAPIKeys {
			cloned.DisabledAPIKeys[i] = dk
			if dk.Config != nil {
				c := cloneAPIKeyConfig(*dk.Config)
				cloned.DisabledAPIKeys[i].Config = &c
			}
		}
	}
	if u.DisabledKeyModels != nil {
		cloned.DisabledKeyModels = make([]DisabledKeyModelInfo, len(u.DisabledKeyModels))
		copy(cloned.DisabledKeyModels, u.DisabledKeyModels)
	}
	if u.DisabledGroupModels != nil {
		cloned.DisabledGroupModels = make([]DisabledGroupModelInfo, len(u.DisabledGroupModels))
		copy(cloned.DisabledGroupModels, u.DisabledGroupModels)
	}
	if u.AutoBlacklistBalance != nil {
		v := *u.AutoBlacklistBalance
		cloned.AutoBlacklistBalance = &v
	}
	if u.NormalizeMetadataUserID != nil {
		v := *u.NormalizeMetadataUserID
		cloned.NormalizeMetadataUserID = &v
	}
	if u.StripBillingHeader != nil {
		v := *u.StripBillingHeader
		cloned.StripBillingHeader = &v
	}
	if u.CodexToolCompat != nil {
		v := *u.CodexToolCompat
		cloned.CodexToolCompat = &v
	}
	if u.RateLimitAutoFromHeaders != nil {
		v := *u.RateLimitAutoFromHeaders
		cloned.RateLimitAutoFromHeaders = &v
	}
	if u.NoVisionModels != nil {
		cloned.NoVisionModels = make([]string, len(u.NoVisionModels))
		copy(cloned.NoVisionModels, u.NoVisionModels)
	}

	return &cloned
}

func applyModelCapabilityUpdates(upstream *UpstreamConfig, updates UpstreamUpdate) {
	if upstream == nil {
		return
	}
	if updates.ModelCapabilities != nil {
		upstream.ModelCapabilities = updates.ModelCapabilities
	}
	if updates.EmbeddingCapabilities != nil {
		upstream.EmbeddingCapabilities = updates.EmbeddingCapabilities
	}
	if updates.DefaultCapability != nil {
		upstream.DefaultCapability = *updates.DefaultCapability
	}
	if updates.AllowUnknownContext != nil {
		upstream.AllowUnknownContext = *updates.AllowUnknownContext
	}
}

// applyAPIKeyConfigUpdate 根据 UpstreamUpdate 同步 upstream.APIKeyConfigs：
//   - updates.APIKeyConfigs != nil：以新值为准，按当前 APIKeys 归一化（保留 orphan）
//   - updates.APIKeyConfigs == nil 但 updates.APIKeys != nil：仅按新 APIKeys 重新归一化原有 configs
//   - 两者都为 nil：不动 APIKeyConfigs
//
// 六类渠道 Update 函数共用，避免新增字段时遗漏其中某一处。
func applyAPIKeyConfigUpdate(upstream *UpstreamConfig, updates UpstreamUpdate) {
	previousAccount, previousGroup := upstream.SiteAccountUID, upstream.SiteGroup
	if updates.SiteAccountUID != nil {
		upstream.SiteAccountUID = *updates.SiteAccountUID
	}
	if updates.SiteGroup != nil {
		upstream.SiteGroup = *updates.SiteGroup
	}
	if upstream.SiteAccountUID != previousAccount || upstream.SiteGroup != previousGroup {
		upstream.SitePricing = nil
	}
	if updates.GroupMultiplier.Present {
		upstream.GroupMultiplier = cloneGroupMultiplier(updates.GroupMultiplier.Value)
	}
	if updates.RechargeRate.Present {
		upstream.RechargeRate = cloneGroupMultiplier(updates.RechargeRate.Value)
	}
	if updates.SitePricing != nil {
		upstream.SitePricing = maps.Clone(*updates.SitePricing)
	}
	if updates.APIKeyConfigs != nil {
		configs := updates.APIKeyConfigs
		if updates.BaseAPIKeyConfigs != nil {
			configs = mergeEditedKeyConfigs(upstream.APIKeyConfigs, updates.BaseAPIKeyConfigs, configs)
		} else if updates.PreserveKeySiteState {
			configs = preserveKeySiteState(upstream.APIKeyConfigs, configs)
		}
		upstream.APIKeyConfigs = normalizeAPIKeyConfigs(upstream.APIKeys, configs)
		if updates.ExpectedSiteSnapshot != nil {
			for i := range upstream.DisabledAPIKeys {
				disabled := &upstream.DisabledAPIKeys[i]
				for _, cfg := range upstream.APIKeyConfigs {
					if cfg.Key == disabled.Key && cfg.SiteDetached && disabled.Config != nil {
						detached := cloneAPIKeyConfig(*disabled.Config)
						detached.DetachSite(detached.SourceAccountUID)
						disabled.Config = &detached
						break
					}
				}
			}
		}
	} else if updates.APIKeys != nil {
		upstream.APIKeyConfigs = normalizeAPIKeyConfigs(upstream.APIKeys, upstream.APIKeyConfigs)
	}
}

func cloneEmbeddingCapability(capability EmbeddingCapability) EmbeddingCapability {
	capability.SupportedDimensions = slices.Clone(capability.SupportedDimensions)
	if capability.Normalized != nil {
		normalized := *capability.Normalized
		capability.Normalized = &normalized
	}
	return capability
}

func cloneAPIKeyConfig(cfg APIKeyConfig) APIKeyConfig {
	if cfg.Enabled != nil {
		v := *cfg.Enabled
		cfg.Enabled = &v
	}
	if cfg.RateLimitAutoFromHeaders != nil {
		v := *cfg.RateLimitAutoFromHeaders
		cfg.RateLimitAutoFromHeaders = &v
	}
	cfg.Models = slices.Clone(cfg.Models)
	return cfg
}

func cloneAgentModelProfile(profile AgentModelProfile) AgentModelProfile {
	if profile.ReasoningEfforts != nil {
		profile.ReasoningEfforts = append([]string(nil), profile.ReasoningEfforts...)
	}
	return profile
}

func cloneUpstreamModelCapability(capability UpstreamModelCapability) UpstreamModelCapability {
	capability.ReasoningEfforts = slices.Clone(capability.ReasoningEfforts)
	if capability.Capabilities != nil {
		capabilities := make(map[string]bool, len(capability.Capabilities))
		for key, value := range capability.Capabilities {
			capabilities[key] = value
		}
		capability.Capabilities = capabilities
	}
	if capability.Pricing != nil {
		pricing := *capability.Pricing
		if capability.Pricing.InputCacheHitPrice != nil {
			value := *capability.Pricing.InputCacheHitPrice
			pricing.InputCacheHitPrice = &value
		}
		if capability.Pricing.InputCacheMissPrice != nil {
			value := *capability.Pricing.InputCacheMissPrice
			pricing.InputCacheMissPrice = &value
		}
		if capability.Pricing.OutputPrice != nil {
			value := *capability.Pricing.OutputPrice
			pricing.OutputPrice = &value
		}
		if capability.Pricing.Tiers != nil {
			pricing.Tiers = slices.Clone(capability.Pricing.Tiers)
			for i := range pricing.Tiers {
				if pricing.Tiers[i].InputCacheHitPrice != nil {
					value := *pricing.Tiers[i].InputCacheHitPrice
					pricing.Tiers[i].InputCacheHitPrice = &value
				}
				if pricing.Tiers[i].InputCacheMissPrice != nil {
					value := *pricing.Tiers[i].InputCacheMissPrice
					pricing.Tiers[i].InputCacheMissPrice = &value
				}
				if pricing.Tiers[i].OutputPrice != nil {
					value := *pricing.Tiers[i].OutputPrice
					pricing.Tiers[i].OutputPrice = &value
				}
			}
		}
		capability.Pricing = &pricing
	}
	capability.Sources = slices.Clone(capability.Sources)
	return capability
}

// SupportsModel 检查渠道是否支持指定模型
// 空列表表示支持所有模型；支持精确匹配，以及 prefix* / *suffix / *contains* 形式的包含与排除规则。
func (u *UpstreamConfig) SupportsModel(model string) bool {
	supported, _ := u.ExplainModelSupport(model)
	return supported
}

// ExplainModelSupport 返回渠道是否支持指定模型，以及不支持时的原因。
func (u *UpstreamConfig) ExplainModelSupport(model string) (bool, string) {
	if len(u.SupportedModels) == 0 {
		return true, ""
	}

	includes, excludes := SplitSupportedModelRules(u.SupportedModels)
	if pattern := firstMatchingModelPattern(excludes, model); pattern != "" {
		return false, "命中排除规则 !" + pattern
	}
	if len(includes) == 0 || firstMatchingModelPattern(includes, model) != "" {
		return true, ""
	}
	return false, "未命中包含规则"
}

func firstMatchingModelPattern(patterns []string, model string) string {
	for _, pattern := range patterns {
		if matchSupportedModelPattern(pattern, model) {
			return pattern
		}
	}
	return ""
}

// ExplicitSupportedModelIDs 返回白名单中可枚举且未被排除的具体模型。
func (u *UpstreamConfig) ExplicitSupportedModelIDs() []string {
	includes, excludes := SplitSupportedModelRules(u.SupportedModels)
	var ids []string
	for _, id := range includes {
		if !strings.Contains(id, "*") && firstMatchingModelPattern(excludes, id) == "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// SplitSupportedModelRules 按路由语法拆分有效的包含规则和排除规则，排除规则不含前导 !。
func SplitSupportedModelRules(rules []string) (includes []string, excludes []string) {
	includes = make([]string, 0, len(rules))
	excludes = make([]string, 0, len(rules))
	for _, rawRule := range rules {
		// 兼容用户把多条规则用顿号/逗号粘进同一项的情况，先按分隔符拆分
		for _, rule := range parseSupportedModelInput(rawRule) {
			if strings.HasPrefix(rule, "!") {
				pattern := strings.TrimSpace(strings.TrimPrefix(rule, "!"))
				if strings.HasPrefix(pattern, "!") {
					continue
				}
				if isValidSupportedModelPattern(pattern) {
					excludes = append(excludes, pattern)
				}
				continue
			}
			if isValidSupportedModelPattern(rule) {
				includes = append(includes, rule)
			}
		}
	}
	return includes, excludes
}

// supportedModelSeparatorPattern 模型规则分隔符：空白、中文顿号、逗号（中英文）、分号（中英文）、竖线
var supportedModelSeparatorPattern = regexp.MustCompile(`[\s、,，;；|]+`)

// supportedModelTokenPattern 模型名合法字符集：字母、数字、点、下划线、连字符、冒号、斜杠，外加通配符 * 与排除前缀 !
var supportedModelTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._:/*!-]+$`)

// parseSupportedModelInput 将原始规则文本按合法分隔符拆分为独立规则，过滤空白项。
// 例如 "GPT-5*、ada*" -> ["GPT-5*", "ada*"]。
func parseSupportedModelInput(raw string) []string {
	parts := supportedModelSeparatorPattern.Split(raw, -1)
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func isValidSupportedModelPattern(pattern string) bool {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return false
	}
	// 仅允许模型名合法字符集；含顿号等非法字符直接拒绝
	if !supportedModelTokenPattern.MatchString(trimmed) {
		return false
	}
	if strings.Count(trimmed, "!") > 1 {
		return false
	}
	normalized := trimmed
	if strings.HasPrefix(normalized, "!") {
		normalized = strings.TrimSpace(strings.TrimPrefix(normalized, "!"))
	}
	if normalized == "" || strings.HasPrefix(normalized, "!") {
		return false
	}
	starCount := strings.Count(normalized, "*")
	if starCount == 0 {
		return true
	}
	if normalized == "*" {
		return true
	}
	if starCount == 1 {
		return strings.HasPrefix(normalized, "*") || strings.HasSuffix(normalized, "*")
	}
	if starCount == 2 {
		return strings.HasPrefix(normalized, "*") && strings.HasSuffix(normalized, "*") && strings.Trim(normalized, "*") != ""
	}
	return false
}

func matchSupportedModelPattern(pattern, model string) bool {
	if !isValidSupportedModelPattern(pattern) {
		return false
	}
	if strings.HasPrefix(pattern, "!") {
		pattern = strings.TrimSpace(strings.TrimPrefix(pattern, "!"))
	}
	if pattern == "*" {
		return true
	}
	starCount := strings.Count(pattern, "*")
	if starCount == 0 {
		return pattern == model
	}
	if strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") {
		return strings.Contains(model, strings.Trim(pattern, "*"))
	}
	if strings.HasPrefix(pattern, "*") {
		return strings.HasSuffix(model, strings.TrimPrefix(pattern, "*"))
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(model, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// GetEffectiveBaseURL 获取当前应使用的 BaseURL（纯 failover 模式）
// 优先使用 BaseURL 字段（支持调用方临时覆盖），否则从 BaseURLs 数组获取
func (u *UpstreamConfig) GetEffectiveBaseURL() string {
	// 优先使用 BaseURL（可能被调用方临时设置用于指定本次请求的 URL）
	if u.BaseURL != "" {
		return utils.CanonicalBaseURL(u.BaseURL, u.ServiceType)
	}

	// 回退到 BaseURLs 数组
	if len(u.BaseURLs) > 0 {
		return utils.CanonicalBaseURL(u.BaseURLs[0], u.ServiceType)
	}

	return ""
}

// GetAllBaseURLs 获取所有 BaseURL（用于延迟测试）
func (u *UpstreamConfig) GetAllBaseURLs() []string {
	if len(u.BaseURLs) > 0 {
		return deduplicateBaseURLs(u.BaseURLs, u.ServiceType)
	}
	if u.BaseURL != "" {
		canonical := utils.CanonicalBaseURL(u.BaseURL, u.ServiceType)
		if canonical == "" {
			return nil
		}
		return []string{canonical}
	}
	return nil
}
