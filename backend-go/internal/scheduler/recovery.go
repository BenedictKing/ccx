package scheduler

import (
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/transitions"
)

type ScheduledRecoveryResult struct {
	Kind              ChannelKind
	ChannelIndex      int
	ChannelName       string
	RestoredKeys      []string
	RestoredKeyModels []string // 恢复的 (Key,模型) 组合描述（"maskedKey|model"）
	ActivatedChannel  bool
}

// SelectionResult 渠道选择结果
type SelectionResult struct {
	Upstream                     *config.UpstreamConfig
	ChannelIndex                 int
	Reason                       string // 选择原因（用于日志）
	Trace                        *SelectionTrace
	ContinuesRegularPoolFallback bool // 固定到上一轮从子代理池退回普通池的成功来源
}

// ContextRequirement 描述当前请求的输入上下文与输出预算。
type ContextRequirement struct {
	InputTokens                int
	OutputTokens               int
	RequiredTokens             int
	MinimumContextWindowTokens int
	ExplicitOutputMax          bool
	SkipWindowValidation       bool
}

func (r *ContextRequirement) effectiveWindowTokens() int {
	if r == nil {
		return 0
	}
	// ContextWindowTokens 在能力数据层统一为可承载输入窗口；调度层不再叠加输出预留，避免对 GPT 等纯输入窗口模型重复扣减。
	return r.InputTokens
}

func (r *ContextRequirement) needsOutputValidation() bool {
	return r != nil && r.ExplicitOutputMax && r.OutputTokens > 0
}

type CandidateFilterFunc func(
	channels []ChannelInfo,
	upstreamFor func(ChannelInfo) *config.UpstreamConfig,
	candidateAvailable func(ChannelInfo, *config.UpstreamConfig) bool,
) ([]ChannelInfo, error)

// SelectionOptions 描述一次渠道选择所需的上下文。
type SelectionOptions struct {
	UserID                string
	FailedChannels        map[int]bool
	Kind                  ChannelKind
	Model                 string
	RoutePrefix           string
	ChannelName           string
	ContextRequirement    *ContextRequirement
	HasImageContent       bool
	PreserveTraceAffinity bool   // 加密续轮不因自动优先级切换渠道；显式覆盖与可用性检查仍生效
	AgentRole             string // "main" | "subagent" | "security_monitor" | "session_naming" — 角色感知 override 查找与亲和隔离
	AgentConfidence       string
	SubagentRouting       *config.SubagentRoutingPolicy
	ApplySubagentRouting  bool
	ConfigSnapshot        *config.Config // 同一请求的候选和重试共用，不按旧索引读取新配置
	CandidateFilter       CandidateFilterFunc
	DryRun                bool // 只诊断选择结果，不更新 lastSelectedChannel 或 override TTL
}

func (s *ChannelScheduler) selectionResult(kind ChannelKind, upstream *config.UpstreamConfig, channelIndex int, reason string) *SelectionResult {
	return s.selectionResultWithRecord(kind, upstream, channelIndex, reason, true)
}

func (s *ChannelScheduler) selectionResultWithRecord(kind ChannelKind, upstream *config.UpstreamConfig, channelIndex int, reason string, record bool) *SelectionResult {
	if record {
		s.recordLastSelectedChannel(kind, channelIndex)
	}
	return &SelectionResult{
		Upstream:     upstream,
		ChannelIndex: channelIndex,
		Reason:       reason,
	}
}

// NextScheduledRecoveryTimeUTC 返回下一个 UTC 0/8/16 点后 1 秒的恢复时刻。
func NextScheduledRecoveryTimeUTC(now time.Time) time.Time {
	now = now.UTC()
	base := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 1, 0, time.UTC)
	for _, hour := range []int{0, 8, 16} {
		candidate := time.Date(base.Year(), base.Month(), base.Day(), hour, 0, 1, 0, time.UTC)
		if now.Before(candidate) {
			return candidate
		}
	}
	return base.Add(24 * time.Hour)
}

// LastScheduledRecoveryTimeUTC 返回当前时刻之前最近一个 UTC 0/8/16 点后 1 秒的恢复时刻。
func LastScheduledRecoveryTimeUTC(now time.Time) time.Time {
	now = now.UTC()
	base := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 1, 0, time.UTC)
	for i := len([]int{0, 8, 16}) - 1; i >= 0; i-- {
		hour := []int{0, 8, 16}[i]
		candidate := time.Date(base.Year(), base.Month(), base.Day(), hour, 0, 1, 0, time.UTC)
		if !now.Before(candidate) {
			return candidate
		}
	}
	return base.Add(-8 * time.Hour)
}

// MissedScheduledRecoveryTimeUTC 返回 (lastChecked, now] 区间内最近错过的恢复槽位。
func MissedScheduledRecoveryTimeUTC(lastChecked, now time.Time) (time.Time, bool) {
	lastChecked = lastChecked.UTC()
	now = now.UTC()
	if !now.After(lastChecked) {
		return time.Time{}, false
	}
	candidate := LastScheduledRecoveryTimeUTC(now)
	if candidate.After(lastChecked) {
		return candidate, true
	}
	return time.Time{}, false
}

func kindAPIType(kind ChannelKind) string {
	switch kind {
	case ChannelKindResponses:
		return "Responses"
	case ChannelKindGemini:
		return "Gemini"
	case ChannelKindChat:
		return "Chat"
	case ChannelKindImages:
		return "Images"
	case ChannelKindVectors:
		return "Vectors"
	default:
		return "Messages"
	}
}

func (s *ChannelScheduler) scheduledRecoveryKinds() []ChannelKind {
	return []ChannelKind{ChannelKindMessages, ChannelKindResponses, ChannelKindGemini, ChannelKindChat, ChannelKindImages, ChannelKindVectors}
}

type channelKeyRestorer func(cm *config.ConfigManager, apiType string, index int, observed config.UpstreamConfig, now time.Time) (config.ScheduledKeyRecovery, error)

func (s *ChannelScheduler) restoreScheduledKeysForKind(kind ChannelKind, now time.Time) ([]ScheduledRecoveryResult, error) {
	return s.restoreKeysForKind(kind, now, (*config.ConfigManager).RestoreScheduledChannelKeys, func(upstream config.UpstreamConfig) bool {
		return len(upstream.DisabledAPIKeys) > 0 || len(upstream.DisabledKeyModels) > 0
	})
}

func (s *ChannelScheduler) restoreKeysForKind(kind ChannelKind, now time.Time, restore channelKeyRestorer, candidate func(config.UpstreamConfig) bool) ([]ScheduledRecoveryResult, error) {
	cfg := s.configManager.GetConfig()
	upstreams := config.UpstreamsForProtocol(cfg, string(kind))
	metricsManager := s.getMetricsManager(kind)
	apiType := kindAPIType(kind)
	var results []ScheduledRecoveryResult
	for idx, upstream := range upstreams {
		if upstream.Status == "disabled" || !candidate(upstream) {
			continue
		}
		recovery, err := restore(s.configManager, apiType, idx, upstream, now)
		if err != nil {
			return nil, err
		}
		if len(recovery.RestoredKeys) == 0 && len(recovery.RestoredKeyModels) == 0 {
			continue
		}
		transitions.HalfOpenRestoredKeys(metricsManager, recovery, NormalizedMetricsServiceType(kind, recovery.ServiceType))
		results = append(results, ScheduledRecoveryResult{
			Kind:              kind,
			ChannelIndex:      idx,
			ChannelName:       recovery.ChannelName,
			RestoredKeys:      recovery.RestoredKeys,
			RestoredKeyModels: recovery.RestoredKeyModels,
			ActivatedChannel:  recovery.ActivatedChannel,
		})
	}

	return results, nil
}

// RunScheduledRecoveries 执行一次自动恢复扫描。
func (s *ChannelScheduler) RunScheduledRecoveries(now time.Time) ([]ScheduledRecoveryResult, error) {
	results := make([]ScheduledRecoveryResult, 0)
	for _, kind := range s.scheduledRecoveryKinds() {
		kindResults, err := s.restoreScheduledKeysForKind(kind, now.UTC())
		if err != nil {
			return nil, err
		}
		results = append(results, kindResults...)
	}
	return results, nil
}

// RunDueUsageLimitRecoveries 恢复已到上游重置时间的周期用量上限 Key。
// 由恢复循环每分钟调用，与 UTC 槽位扫描互不影响检查点。
func (s *ChannelScheduler) RunDueUsageLimitRecoveries(now time.Time) ([]ScheduledRecoveryResult, error) {
	results := make([]ScheduledRecoveryResult, 0)
	hasDue := func(upstream config.UpstreamConfig) bool {
		for _, dk := range upstream.DisabledAPIKeys {
			if dk.DueForUsageLimitRecovery(now) {
				return true
			}
		}
		return false
	}
	for _, kind := range s.scheduledRecoveryKinds() {
		kindResults, err := s.restoreKeysForKind(kind, now.UTC(), (*config.ConfigManager).RestoreDueUsageLimitKeys, hasDue)
		if err != nil {
			return nil, err
		}
		results = append(results, kindResults...)
	}
	return results, nil
}
