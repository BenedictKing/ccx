package ratelimit

import (
	"log"
	"net/url"
	"sync"
	"time"
)

type limiterKey struct {
	apiType, channelUID, scope string
}

// Manager 按协议和稳定渠道 UID 隔离渠道、Key 和配额组限速器。
// Key 全局限速器的协议与 UID 均为空，同一把 Key 在所有协议、所有渠道共用。
type Manager struct {
	mu       sync.RWMutex
	limiters map[limiterKey]*ChannelLimiter
	stopCh   chan struct{}
	lookup   func(apiType, channelUID, scope string) (Config, bool)
}

// NewManager 创建一个空的限速器管理器。
func NewManager() *Manager {
	return NewManagerWithConfigLookup(nil)
}

// NewManagerWithConfigLookup 在请求快照与当前上限不一致时按 UID 查询现行配置。
func NewManagerWithConfigLookup(lookup func(apiType, channelUID, scope string) (Config, bool)) *Manager {
	m := &Manager{
		limiters: make(map[limiterKey]*ChannelLimiter),
		stopCh:   make(chan struct{}),
		lookup:   lookup,
	}
	go m.cleanupStaleLimiters()
	return m
}

// Stop 停止后台清理协程。
func (m *Manager) Stop() {
	close(m.stopCh)
}

// GetOrCreate 获取渠道限速器并应用最新配置。
func (m *Manager) GetOrCreate(apiType, channelUID string, cfg Config) *ChannelLimiter {
	return m.GetOrCreateScoped(apiType, channelUID, "", cfg)
}

// Get 获取渠道限速器。
func (m *Manager) Get(apiType, channelUID string) *ChannelLimiter {
	return m.GetScoped(apiType, channelUID, "")
}

// GetOrCreateScoped 应用最新配置。scope 仅使用凭证或配额组标识。
func (m *Manager) GetOrCreateScoped(apiType, channelUID, scope string, cfg Config) *ChannelLimiter {
	l := m.getOrInit(limiterKey{apiType, channelUID, scope}, cfg, nil)
	l.UpdateConfig(cfg)
	return l
}

// ForRequest 仅在首次使用或请求配置与现行上限不同的时候核对配置。
// 正常请求复用许可池，同 UID 旧快照不会把热重载后的上限改回去。
func (m *Manager) ForRequest(apiType, channelUID, scope string, observed Config) *ChannelLimiter {
	l := m.getOrInit(limiterKey{apiType, channelUID, scope}, observed, m.lookup)
	if m.lookup != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.configMatchesLocked(observed) {
			if current, ok := m.lookup(apiType, channelUID, scope); ok && !l.configMatchesLocked(current) {
				l.applyConfig(current)
			}
		}
	}
	return l
}

func (m *Manager) getOrInit(key limiterKey, cfg Config, lookup func(string, string, string) (Config, bool)) *ChannelLimiter {
	m.mu.RLock()
	l := m.limiters[key].touch()
	m.mu.RUnlock()
	if l != nil {
		return l
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if l = m.limiters[key].touch(); l == nil {
		if lookup != nil {
			if current, ok := lookup(key.apiType, key.channelUID, key.scope); ok {
				cfg = current
			}
		}
		l = NewChannelLimiter(cfg, time.Now())
		m.limiters[key] = l
		if cfg.RPM > 0 || cfg.MaxConcurrent > 0 {
			log.Printf("[RateLimit-Manager] 创建限速器: %s uid=%s scope=%s (RPM=%d, concurrent=%d)", key.apiType, key.channelUID, key.scope, cfg.RPM, cfg.MaxConcurrent)
		}
	}
	return l
}

// GetScoped 获取对应 UID 下的 Key 或配额组限速器。
func (m *Manager) GetScoped(apiType, channelUID, scope string) *ChannelLimiter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.limiters[limiterKey{apiType, channelUID, scope}].touch()
}

// ForCredential 返回 Key 全局限速器：不分协议与渠道，同一把 Key 共用计数与冷却。
func (m *Manager) ForCredential(scope string, observed Config) *ChannelLimiter {
	return m.ForRequest("", "", scope, observed)
}

// GetCredential 获取已存在的 Key 全局限速器。
func (m *Manager) GetCredential(scope string) *ChannelLimiter {
	return m.GetScoped("", "", scope)
}

// SyncCredential 按现行配置创建或更新 Key 全局限速器，保留在途计数、窗口与冷却。
func (m *Manager) SyncCredential(scope string, cfg Config) *ChannelLimiter {
	return m.GetOrCreateScoped("", "", scope, cfg)
}

// SetCooldownScoped 保留已有配置，只更新运行态冷却。
func (m *Manager) SetCooldownScoped(apiType, channelUID, scope string, duration time.Duration, now time.Time) {
	if m != nil && duration > 0 {
		m.getOrInit(limiterKey{apiType, channelUID, scope}, Config{}, nil).SetCooldown(now.Add(duration))
	}
}

func (m *Manager) SetCooldown(apiType, channelUID string, duration time.Duration, now time.Time) {
	m.SetCooldownScoped(apiType, channelUID, "", duration, now)
}

// ClearChannelCooldowns 清除指定渠道及其所有 Key/quota group 限速器的动态冷却。
// RPM 窗口、并发上限和在途请求保持不变。
func (m *Manager) ClearChannelCooldowns(apiType, channelUID string) {
	if m == nil {
		return
	}
	m.mu.RLock()
	snapshot := make(map[limiterKey]*ChannelLimiter)
	for key, limiter := range m.limiters {
		if key.apiType == apiType && key.channelUID == channelUID {
			snapshot[key] = limiter
		}
	}
	m.mu.RUnlock()
	for _, limiter := range snapshot {
		limiter.ClearCooldown()
	}
}

// ClearCredentialCooldown 清除跨协议、跨渠道共享的单 Key 动态冷却。
func (m *Manager) ClearCredentialCooldown(scope string) {
	if m == nil {
		return
	}
	m.mu.RLock()
	limiter := m.limiters[limiterKey{scope: scope}]
	m.mu.RUnlock()
	limiter.ClearCooldown()
}

// Remove 移除该渠道及其 Key 和配额组限速器。
func (m *Manager) Remove(apiType, channelUID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.limiters {
		if key.apiType == apiType && key.channelUID == channelUID {
			delete(m.limiters, key)
		}
	}
}

// UpdateAll 将 fetcher 返回的配置应用到匹配渠道和其下所有 scope。
func (m *Manager) UpdateAll(fetcher func(apiType, channelUID string) (Config, bool)) {
	m.mu.RLock()
	snapshot := make(map[limiterKey]*ChannelLimiter, len(m.limiters))
	for k, l := range m.limiters {
		snapshot[k] = l
	}
	m.mu.RUnlock()
	for k, l := range snapshot {
		if cfg, ok := fetcher(k.apiType, k.channelUID); ok {
			l.UpdateConfig(cfg)
		}
	}
}

// GetStatus 返回所有活跃 limiter 的状态快照。
func (m *Manager) GetStatus(now time.Time) map[string]LimiterStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]LimiterStatus, len(m.limiters))
	for key, l := range m.limiters {
		name := key.scope
		if key.apiType != "" || key.channelUID != "" {
			name = key.apiType + ":" + url.QueryEscape(key.channelUID)
			if key.scope != "" {
				name += ":" + key.scope
			}
		}
		result[name] = l.Status(now)
	}
	return result
}

// cleanupStaleLimiters 后台任务：每小时清理长期无活动的渠道或 scope。
func (m *Manager) cleanupStaleLimiters() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.removeStaleLimiters()
		case <-m.stopCh:
			return
		}
	}
}

func (m *Manager) removeStaleLimiters() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	staleThreshold := 48 * time.Hour
	removed := 0
	for key, l := range m.limiters {
		if l.idleSince(now.Add(-staleThreshold), now) {
			delete(m.limiters, key)
			removed++
		}
	}
	if removed > 0 {
		log.Printf("[RateLimit-Manager] 清理 %d 个过期限速器", removed)
	}
}
