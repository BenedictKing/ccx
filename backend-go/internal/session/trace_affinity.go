package session

import (
	"log"
	"os"
	"sync"
	"time"
)

// affinityDebug 控制亲和性日志是否输出
// 通过环境变量 AFFINITY_DEBUG=true 启用
var affinityDebug = os.Getenv("AFFINITY_DEBUG") == "true"

// TraceAffinity 记录 trace 与渠道的亲和关系
type TraceAffinity struct {
	ChannelIndex int
	LastUsedAt   time.Time
}

// CredentialAffinityScope 按协议、稳定渠道身份、角色和会话隔离 Key 亲和。
type CredentialAffinityScope struct {
	Protocol, ChannelUID, Role, SessionID string
}

type credentialAffinity struct {
	id         string
	lastUsedAt time.Time
}

// TraceAffinityManager 管理 trace 与渠道的亲和性
type TraceAffinityManager struct {
	mu                   sync.RWMutex
	affinity             map[string]*TraceAffinity // key: user_id
	credentialAffinities map[CredentialAffinityScope]credentialAffinity
	ttl                  time.Duration
	stopCh               chan struct{} // 用于停止清理 goroutine
	cleanupDone          chan struct{}
	stopOnce             sync.Once
}

// NewTraceAffinityManager 创建 Trace 亲和性管理器
func NewTraceAffinityManager() *TraceAffinityManager {
	mgr := &TraceAffinityManager{
		affinity:    make(map[string]*TraceAffinity),
		ttl:         30 * time.Minute, // 默认 30 分钟无活动后过期
		stopCh:      make(chan struct{}),
		cleanupDone: make(chan struct{}),
	}

	// 启动定期清理
	go func() {
		defer close(mgr.cleanupDone)
		mgr.cleanupLoop()
	}()

	return mgr
}

// NewTraceAffinityManagerWithTTL 创建带自定义 TTL 的管理器
func NewTraceAffinityManagerWithTTL(ttl time.Duration) *TraceAffinityManager {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}

	mgr := &TraceAffinityManager{
		affinity:    make(map[string]*TraceAffinity),
		ttl:         ttl,
		stopCh:      make(chan struct{}),
		cleanupDone: make(chan struct{}),
	}

	go func() {
		defer close(mgr.cleanupDone)
		mgr.cleanupLoop()
	}()

	return mgr
}

// GetPreferredChannel 获取 user_id 偏好的渠道
// 返回渠道索引和是否存在
func (m *TraceAffinityManager) GetPreferredChannel(userID string) (int, bool) {
	if userID == "" {
		return -1, false
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	affinity, exists := m.affinity[userID]
	if !exists {
		return -1, false
	}

	// 检查是否过期
	if time.Since(affinity.LastUsedAt) > m.ttl {
		return -1, false
	}

	return affinity.ChannelIndex, true
}

// SetPreferredChannel 设置 user_id 偏好的渠道
func (m *TraceAffinityManager) SetPreferredChannel(userID string, channelIndex int) {
	if userID == "" {
		return
	}

	var logType int // 0=无, 1=新建, 2=变更
	var oldChannel int

	m.mu.Lock()
	oldAffinity, existed := m.affinity[userID]
	if existed && oldAffinity.ChannelIndex != channelIndex {
		logType, oldChannel = 2, oldAffinity.ChannelIndex
	} else if !existed {
		logType = 1
	}
	m.affinity[userID] = &TraceAffinity{
		ChannelIndex: channelIndex,
		LastUsedAt:   time.Now(),
	}
	m.mu.Unlock()

	if affinityDebug {
		if logType == 2 {
			log.Printf("[Affinity-Set] 用户亲和变更: %s -> 渠道[%d] (原渠道[%d])", maskUserID(userID), channelIndex, oldChannel)
		} else if logType == 1 {
			log.Printf("[Affinity-Set] 新建用户亲和: %s -> 渠道[%d]", maskUserID(userID), channelIndex)
		}
	}
}

// UpdateLastUsed 更新最后使用时间（续期）
func (m *TraceAffinityManager) UpdateLastUsed(userID string) {
	if userID == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if affinity, exists := m.affinity[userID]; exists {
		affinity.LastUsedAt = time.Now()
	}
}

// Remove 移除 user_id 的亲和记录
func (m *TraceAffinityManager) Remove(userID string) {
	var oldChannel int
	var existed bool

	m.mu.Lock()
	if affinity, exists := m.affinity[userID]; exists {
		oldChannel, existed = affinity.ChannelIndex, true
		delete(m.affinity, userID)
	}
	m.mu.Unlock()

	if affinityDebug && existed {
		log.Printf("[Affinity-Remove] 移除用户亲和: %s (原渠道[%d])", maskUserID(userID), oldChannel)
	}
}

// RemoveByChannel 移除指定渠道的所有亲和记录
// 用于渠道被禁用或删除时
func (m *TraceAffinityManager) RemoveByChannel(channelIndex int) {
	m.mu.Lock()
	removed := 0
	for userID, affinity := range m.affinity {
		if affinity.ChannelIndex == channelIndex {
			delete(m.affinity, userID)
			removed++
		}
	}
	m.mu.Unlock()

	if affinityDebug && removed > 0 {
		log.Printf("[Affinity-RemoveByChannel] 渠道[%d]被移除，清理了 %d 条亲和记录", channelIndex, removed)
	}
}

// PreferredCredential 返回未过期的凭证身份；身份是摘要，不保存 Key 明文。
func (m *TraceAffinityManager) PreferredCredential(scope CredentialAffinityScope) string {
	if m == nil || scope.ChannelUID == "" || scope.SessionID == "" {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry := m.credentialAffinities[scope]
	if time.Since(entry.lastUsedAt) > m.ttl {
		return ""
	}
	return entry.id
}

// RecordSuccessfulCredential 只在成功后更新；并发请求不得覆盖已切换的亲和。
func (m *TraceAffinityManager) RecordSuccessfulCredential(scope CredentialAffinityScope, expected, credentialID string) {
	if m == nil || scope.ChannelUID == "" || scope.SessionID == "" || credentialID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	entry := m.credentialAffinities[scope]
	if entry.id != expected && entry.id != credentialID && now.Sub(entry.lastUsedAt) <= m.ttl {
		return
	}
	if m.credentialAffinities == nil {
		m.credentialAffinities = make(map[CredentialAffinityScope]credentialAffinity)
	}
	m.credentialAffinities[scope] = credentialAffinity{id: credentialID, lastUsedAt: now}
}

// Cleanup 清理过期的亲和记录
func (m *TraceAffinityManager) Cleanup() int {
	m.mu.Lock()
	now := time.Now()
	cleaned := 0
	for userID, affinity := range m.affinity {
		if now.Sub(affinity.LastUsedAt) > m.ttl {
			delete(m.affinity, userID)
			cleaned++
		}
	}
	for scope, entry := range m.credentialAffinities {
		if now.Sub(entry.lastUsedAt) > m.ttl {
			delete(m.credentialAffinities, scope)
		}
	}
	ttl := m.ttl
	m.mu.Unlock()

	if affinityDebug && cleaned > 0 {
		log.Printf("[Affinity-Cleanup] 清理了 %d 条过期亲和记录 (TTL: %v)", cleaned, ttl)
	}

	return cleaned
}

// cleanupLoop 定期清理过期记录
func (m *TraceAffinityManager) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute) // 每 5 分钟清理一次
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.Cleanup()
		case <-m.stopCh:
			return
		}
	}
}

// Stop 幂等地停止并等待清理 goroutine 退出。
func (m *TraceAffinityManager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	<-m.cleanupDone
}

// Size 返回当前亲和记录数量
func (m *TraceAffinityManager) Size() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.affinity)
}

// GetTTL 获取 TTL 设置
func (m *TraceAffinityManager) GetTTL() time.Duration {
	return m.ttl
}

// GetAll 获取所有亲和记录（用于调试）
func (m *TraceAffinityManager) GetAll() map[string]TraceAffinity {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]TraceAffinity, len(m.affinity))
	for userID, affinity := range m.affinity {
		result[userID] = *affinity
	}
	return result
}

// maskUserID 掩码 user_id（保护隐私）
// 使用 rune 切片确保 UTF-8 安全
func maskUserID(userID string) string {
	if userID == "" {
		return "***"
	}
	runes := []rune(userID)
	n := len(runes)
	switch {
	case n <= 4:
		return string(runes[:1]) + "***"
	case n <= 8:
		return string(runes[:2]) + "***" + string(runes[n-1:])
	case n <= 16:
		return string(runes[:3]) + "***" + string(runes[n-2:])
	default:
		return string(runes[:8]) + "***" + string(runes[n-4:])
	}
}
