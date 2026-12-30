package scheduler

import (
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/ratelimit"
)

// KeyRuntimeState 单把现用 Key 的运行态限制，供管理界面判断 Key 当前能否被调度。
// 字段为空表示无该限制；持久化的拉黑、暂停、远端状态和模型限制由渠道配置自身表达。
type KeyRuntimeState struct {
	CooldownUntil string `json:"cooldownUntil,omitempty"` // Key 或 quota group 的限流冷却截止（RFC3339）
	CircuitState  string `json:"circuitState,omitempty"`  // 非 closed 时为 open / half_open
	NextRetryAt   string `json:"nextRetryAt,omitempty"`   // open 状态下次探测时间（RFC3339）
}

// ChannelCooldownUntil 返回渠道级运行冷却截止时间（5xx 退避、本地审核、上游过载等）。
func (s *ChannelScheduler) ChannelCooldownUntil(kind ChannelKind, channelUID string, now time.Time) (time.Time, bool) {
	if s == nil || s.rateLimitManager == nil {
		return time.Time{}, false
	}
	cooling, until := s.rateLimitManager.Get(kindAPIType(kind), channelUID).InCooldown(now)
	return until, cooling
}

// ResetChannelRateLimitState 清除手动 Resume 范围内的运行限流冷却。
// Key 限速器跨协议、跨渠道共享，因此相关凭证的全局冷却也必须同步清除，
// 否则渠道虽然已 Resume，dashboard 仍会把这些 Key 显示为不可调度。
func (s *ChannelScheduler) ResetChannelRateLimitState(channelIndex int, kind ChannelKind) {
	if s == nil || s.rateLimitManager == nil {
		return
	}
	upstream := s.getUpstreamByIndex(channelIndex, kind)
	if upstream == nil {
		return
	}
	apiType := kindAPIType(kind)
	s.rateLimitManager.ClearChannelCooldowns(apiType, upstream.ChannelUID)
	for _, key := range upstream.APIKeys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		s.rateLimitManager.ClearCredentialCooldown(keypool.CredentialScope(key))
	}
}

// KeyRuntimeStates 按 upstream.APIKeys 顺序返回每把现用 Key 的运行态限制。
// 熔断状态在多 BaseURL 下取最宽松者：任一地址 closed 即视为 closed，与渠道聚合口径一致。
func (s *ChannelScheduler) KeyRuntimeStates(kind ChannelKind, upstream config.UpstreamConfig, now time.Time) []KeyRuntimeState {
	states := make([]KeyRuntimeState, len(upstream.APIKeys))
	if s == nil {
		return states
	}
	groups := make(map[string]string, len(upstream.APIKeyConfigs))
	for _, cfg := range config.NormalizeAPIKeyConfigsForView(upstream) {
		groups[cfg.Key] = strings.TrimSpace(cfg.QuotaGroup)
	}
	apiType := kindAPIType(kind)
	serviceType := NormalizedMetricsServiceType(kind, upstream.ServiceType)
	metricsManager := s.getMetricsManager(kind)
	for i, key := range upstream.APIKeys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if until, ok := s.credentialCooldownUntil(apiType, upstream.ChannelUID, key, groups[key], now); ok {
			states[i].CooldownUntil = until.Format(time.RFC3339)
		}
		if upstream.CircuitBreakerDisabled || metricsManager == nil {
			continue
		}
		state, nextRetry := keyCircuitAcrossURLs(metricsManager, upstream.GetAllBaseURLs(), key, serviceType)
		if state != metrics.CircuitStateClosed {
			states[i].CircuitState = state.String()
			if nextRetry != nil {
				states[i].NextRetryAt = nextRetry.Format(time.RFC3339)
			}
		}
	}
	return states
}

// credentialCooldownUntil 合并 Key 全局冷却（跨协议、跨渠道）与所属 quota group 的冷却，取较晚者。
func (s *ChannelScheduler) credentialCooldownUntil(apiType, channelUID, key, quotaGroup string, now time.Time) (time.Time, bool) {
	if s.rateLimitManager == nil {
		return time.Time{}, false
	}
	limiters := []*ratelimit.ChannelLimiter{s.rateLimitManager.GetCredential(keypool.CredentialScope(key))}
	if quotaGroup != "" {
		limiters = append(limiters, s.rateLimitManager.GetScoped(apiType, channelUID, keypool.LimiterScope(key, quotaGroup)))
	}
	var latest time.Time
	for _, limiter := range limiters {
		if cooling, until := limiter.InCooldown(now); cooling && until.After(latest) {
			latest = until
		}
	}
	return latest, !latest.IsZero()
}

func keyCircuitAcrossURLs(manager *metrics.MetricsManager, baseURLs []string, key, serviceType string) (metrics.CircuitState, *time.Time) {
	result := metrics.CircuitStateOpen
	var nextRetry *time.Time
	seen := false
	for _, baseURL := range baseURLs {
		km := manager.GetKeyMetrics(baseURL, key, serviceType)
		if km == nil || km.CircuitState == metrics.CircuitStateClosed {
			return metrics.CircuitStateClosed, nil
		}
		seen = true
		if km.CircuitState == metrics.CircuitStateHalfOpen {
			result = metrics.CircuitStateHalfOpen
		}
		if km.NextRetryAt != nil && (nextRetry == nil || km.NextRetryAt.Before(*nextRetry)) {
			nextRetry = km.NextRetryAt
		}
	}
	if !seen {
		return metrics.CircuitStateClosed, nil
	}
	return result, nextRetry
}
