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
	// ChannelUID 是亲和渠道的稳定身份。新增渠道会插到列表最前面使下标整体位移，
	// 读取时按下标取到的可能是另一个渠道，因此必须同时核对 UID。
	ChannelUID string
	LastUsedAt time.Time
}

// AffinityChannel 是解析亲和渠道时的候选身份，Index 为当前配置下标。
type AffinityChannel struct {
	Index int
	UID   string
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
// channelUID 为可选的渠道稳定身份；提供时读取方会按下标和 UID 双重核对。
func (m *TraceAffinityManager) SetPreferredChannel(userID string, channelIndex int, channelUID ...string) {
	if userID == "" {
		return
	}

	var logType int // 0=无, 1=新建, 2=变更
	var oldChannel int
	uid := ""
	if len(channelUID) > 0 {
		uid = channelUID[0]
	}

	m.mu.Lock()
	oldAffinity, existed := m.affinity[userID]
	if existed && (oldAffinity.ChannelIndex != channelIndex || oldAffinity.ChannelUID != uid) {
		logType, oldChannel = 2, oldAffinity.ChannelIndex
	} else if !existed {
		logType = 1
	}
	m.affinity[userID] = &TraceAffinity{
		ChannelIndex: channelIndex,
		ChannelUID:   uid,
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

// RemoveByChannelUID 移除指向指定渠道的所有亲和记录，用于渠道被删除时。
// 按渠道 UID 而不是下标匹配，避免下标被其他渠道接替后误删别人的亲和。
func (m *TraceAffinityManager) RemoveByChannelUID(channelUID string) int {
	if channelUID == "" {
		return 0
	}
	m.mu.Lock()
	removed := 0
	for userID, affinity := range m.affinity {
		if affinity.ChannelUID == channelUID {
			delete(m.affinity, userID)
			removed++
		}
	}
	m.mu.Unlock()

	if affinityDebug && removed > 0 {
		log.Printf("[Affinity-RemoveByChannel] 渠道已被移除，清理了 %d 条亲和记录", removed)
	}
	return removed
}

// ResolvePreferredChannel 在当前候选渠道中解析 user_id 的亲和渠道下标。
//
// 亲和记录带有渠道 UID 时：候选列表中该下标的渠道 UID 与记录一致才算命中；
// 不一致说明渠道列表已变化（新增渠道插到最前面、删除或重排），此时按 UID 在候选中找回新下标，
// 找不到则视为没有亲和。记录没有 UID 时沿用按下标匹配的旧行为。
func (m *TraceAffinityManager) ResolvePreferredChannel(userID string, candidates []AffinityChannel) (int, bool) {
	if userID == "" {
		return -1, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	affinity, exists := m.affinity[userID]
	if !exists || time.Since(affinity.LastUsedAt) > m.ttl {
		return -1, false
	}
	if affinity.ChannelUID == "" {
		return affinity.ChannelIndex, true
	}
	resolved := -1
	for _, candidate := range candidates {
		if candidate.UID != affinity.ChannelUID {
			continue
		}
		resolved = candidate.Index
		break
	}
	if resolved < 0 {
		// 亲和渠道已不在候选中（被删除、移入备用池或未通过过滤）：本次不使用亲和。
		return -1, false
	}
	if resolved != affinity.ChannelIndex {
		// 渠道下标已漂移，记下新下标，后续请求无需再按 UID 查找。
		affinity.ChannelIndex = resolved
	}
	return resolved, true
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
