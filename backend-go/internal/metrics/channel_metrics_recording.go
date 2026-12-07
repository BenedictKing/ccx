package metrics

import (
	"sort"
	"time"

	"github.com/BenedictKing/ccx/internal/types"
)

// RecordSuccess 记录成功请求（新方法，使用 baseURL + apiKey）
func (m *MetricsManager) RecordSuccess(baseURL, apiKey, serviceType string) {
	m.RecordSuccessWithUsage(baseURL, apiKey, serviceType, nil)
}

// RecordSuccessWithUsage 记录成功请求（带 Usage 数据）
func (m *MetricsManager) RecordSuccessWithUsage(baseURL, apiKey, serviceType string, usage *types.Usage, models ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.recordSuccessWithUsageLocked(baseURL, apiKey, serviceType, usage, time.Now(), models...)
}

func (m *MetricsManager) recordSuccessWithUsageLocked(baseURL, apiKey, serviceType string, usage *types.Usage, now time.Time, models ...string) {
	metrics := m.getWritableMetricsLocked(baseURL, apiKey, serviceType)
	metrics.RequestCount++
	metrics.SuccessCount++
	metrics.LastSuccessAt = &now

	inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens := ExtractUsageTokens(usage)

	m.appendToHistoryKeyWithUsage(metrics, now, true, FailureClassNone, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens, models...)
	m.handleBreakerSuccessLocked(metrics, now)

	if m.store != nil {
		m.store.AddRecord(PersistentRecord{
			Model:               firstRecordedModel(models),
			MetricsKey:          metrics.MetricsKey,
			BaseURL:             metrics.BaseURL,
			KeyMask:             metrics.KeyMask,
			Timestamp:           now,
			Success:             true,
			FailureClass:        FailureClassNone,
			InputTokens:         inputTokens,
			OutputTokens:        outputTokens,
			CacheCreationTokens: cacheCreationTokens,
			CacheReadTokens:     cacheReadTokens,
			APIType:             m.apiType,
		})
	}
}

// RecordFailure 记录失败请求（新方法，使用 baseURL + apiKey）
func (m *MetricsManager) RecordFailure(baseURL, apiKey, serviceType string, models ...string) {
	m.RecordFailureWithClass(baseURL, apiKey, serviceType, FailureClassRetryable, models...)
}

// RecordFailureWithClass 记录失败请求并指定失败分类。
func (m *MetricsManager) RecordFailureWithClass(baseURL, apiKey, serviceType string, failureClass FailureClass, models ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.recordFailureLocked(baseURL, apiKey, serviceType, normalizeFailureClass(false, failureClass), time.Now(), models...)
}

func (m *MetricsManager) recordFailureLocked(baseURL, apiKey, serviceType string, failureClass FailureClass, now time.Time, models ...string) {
	metrics := m.getWritableMetricsLocked(baseURL, apiKey, serviceType)
	metrics.RequestCount++
	metrics.FailureCount++
	metrics.LastFailureAt = &now

	m.appendToHistoryKeyWithUsage(metrics, now, false, normalizeFailureClass(false, failureClass), 0, 0, 0, 0, models...)
	m.handleBreakerFailureLocked(metrics, failureClass, now)

	if m.store != nil {
		m.store.AddRecord(PersistentRecord{
			Model:               firstRecordedModel(models),
			MetricsKey:          metrics.MetricsKey,
			BaseURL:             metrics.BaseURL,
			KeyMask:             metrics.KeyMask,
			Timestamp:           now,
			Success:             false,
			FailureClass:        normalizeFailureClass(false, failureClass),
			InputTokens:         0,
			OutputTokens:        0,
			CacheCreationTokens: 0,
			CacheReadTokens:     0,
			APIType:             m.apiType,
		})
	}
}

// RecordRequestConnected 记录“开始发起上游请求（TCP 建连阶段）”的请求（用于更实时的活跃度统计）。
// 返回 requestID，用于后续在请求结束时回写成功/失败与 token。
func (m *MetricsManager) RecordRequestConnected(baseURL, apiKey, serviceType string, model string) uint64 {
	return m.RecordRequestConnectedAt(baseURL, apiKey, serviceType, model, time.Now())
}

// RecordRequestConnectedAt 与 RecordRequestConnected 相同，但允许注入时间戳（用于测试）。
func (m *MetricsManager) RecordRequestConnectedAt(baseURL, apiKey, serviceType string, model string, timestamp time.Time) uint64 {
	return m.RecordRequestConnectedWithRoleAt(baseURL, apiKey, serviceType, model, false, timestamp)
}

// RecordRequestConnectedWithRole 与 RecordRequestConnected 相同，并标记本次尝试是否经子代理渠道池路由。
func (m *MetricsManager) RecordRequestConnectedWithRole(baseURL, apiKey, serviceType string, model string, subagent bool) uint64 {
	return m.RecordRequestConnectedWithRoleAt(baseURL, apiKey, serviceType, model, subagent, time.Now())
}

// RecordRequestConnectedWithRoleAt 与 RecordRequestConnectedWithRole 相同，但允许注入时间戳（用于测试）。
func (m *MetricsManager) RecordRequestConnectedWithRoleAt(baseURL, apiKey, serviceType string, model string, subagent bool, timestamp time.Time) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getWritableMetricsLocked(baseURL, apiKey, serviceType)
	m.advanceCircuitStateIfDueLocked(metrics, timestamp)

	m.nextRequestID++
	requestID := m.nextRequestID

	if metrics.pendingHistoryIdx == nil {
		metrics.pendingHistoryIdx = make(map[uint64]int)
	}

	metrics.requestHistory = append(metrics.requestHistory, RequestRecord{
		Timestamp:    timestamp,
		Success:      true, // 先按成功计数；结束时会回写真实结果
		FailureClass: FailureClassNone,
		Model:        model,
		pending:      true,
		Subagent:     subagent,
	})
	metrics.pendingHistoryIdx[requestID] = len(metrics.requestHistory) - 1

	m.cleanupHistoryLocked(metrics)

	return requestID
}

// RecordRequestFirstByte 将真实上游首字节延迟记录到进行中的请求。
func (m *MetricsManager) RecordRequestFirstByte(baseURL, apiKey, serviceType string, requestID uint64, latency time.Duration) {
	if latency <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		return
	}
	idx, ok := metrics.pendingHistoryIdx[requestID]
	if !ok || idx < 0 || idx >= len(metrics.requestHistory) {
		return
	}
	record := &metrics.requestHistory[idx]
	if record.FirstByteLatencyMs == 0 {
		record.FirstByteLatencyMs = float64(latency) / float64(time.Millisecond)
	}
}

// RecordRequestFirstContent 记录 HTTP 200 后到首个有效流内容的耗时，只保留第一次观察。
func (m *MetricsManager) RecordRequestFirstContent(baseURL, apiKey, serviceType string, requestID uint64, latency time.Duration) {
	if latency < 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		return
	}
	idx, ok := metrics.pendingHistoryIdx[requestID]
	if !ok || idx < 0 || idx >= len(metrics.requestHistory) {
		return
	}
	record := &metrics.requestHistory[idx]
	if record.FirstContentLatencyMs == nil {
		value := float64(latency) / float64(time.Millisecond)
		record.FirstContentLatencyMs = &value
	}
}

// RecordRequestFinalizeSuccess 回写成功结果与 token（requestID 来自 RecordRequestConnected）。
func (m *MetricsManager) RecordRequestFinalizeSuccess(baseURL, apiKey, serviceType string, requestID uint64, usage *types.Usage) {
	m.RecordRequestFinalizeOutcome(baseURL, apiKey, serviceType, requestID, true, FailureClassNone, usage)
}

// RecordRequestFinalizeFailure 回写失败结果（requestID 来自 RecordRequestConnected）。
func (m *MetricsManager) RecordRequestFinalizeFailure(baseURL, apiKey, serviceType string, requestID uint64) {
	m.RecordRequestFinalizeFailureWithClass(baseURL, apiKey, serviceType, requestID, FailureClassRetryable)
}

// RecordRequestFinalizeFailureWithClass 回写失败结果并显式指定失败分类。
func (m *MetricsManager) RecordRequestFinalizeFailureWithClass(baseURL, apiKey, serviceType string, requestID uint64, failureClass FailureClass) {
	m.RecordRequestFinalizeOutcome(baseURL, apiKey, serviceType, requestID, false, failureClass, nil)
}

// RecordRequestFinalizeOutcome 根据最终结果统一回写请求指标与 breaker 状态。
func (m *MetricsManager) RecordRequestFinalizeOutcome(baseURL, apiKey, serviceType string, requestID uint64, success bool, failureClass FailureClass, usage *types.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		metrics = m.getFirstMatchingMetricsLocked(baseURL, apiKey, serviceType)
	}
	if metrics != nil && metrics.MetricsKey != m.metricsIdentityKey(baseURL, apiKey, serviceType) {
		metrics = m.getOrCreateKey(baseURL, apiKey, serviceType)
	}
	if metrics == nil {
		if success {
			m.recordSuccessWithUsageLocked(baseURL, apiKey, serviceType, usage, time.Now())
		} else {
			m.recordFailureLocked(baseURL, apiKey, serviceType, normalizeFailureClass(false, failureClass), time.Now())
		}
		return
	}

	idx, ok := metrics.pendingHistoryIdx[requestID]
	if !ok || idx < 0 || idx >= len(metrics.requestHistory) {
		if success {
			m.recordSuccessWithUsageLocked(baseURL, apiKey, serviceType, usage, time.Now())
		} else {
			m.recordFailureLocked(baseURL, apiKey, serviceType, normalizeFailureClass(false, failureClass), time.Now())
		}
		return
	}
	delete(metrics.pendingHistoryIdx, requestID)

	now := time.Now()
	metrics.RequestCount++
	record := &metrics.requestHistory[idx]
	record.Success = success
	record.pending = false
	record.FailureClass = normalizeFailureClass(success, failureClass)

	if success {
		metrics.SuccessCount++
		metrics.LastSuccessAt = &now
		m.handleBreakerSuccessLocked(metrics, now)

		inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens := ExtractUsageTokens(usage)
		record.InputTokens = inputTokens
		record.OutputTokens = outputTokens
		record.CacheCreationInputTokens = cacheCreationTokens
		record.CacheReadInputTokens = cacheReadTokens

		if m.store != nil {
			m.store.AddRecord(PersistentRecord{
				MetricsKey:            metrics.MetricsKey,
				BaseURL:               metrics.BaseURL,
				KeyMask:               metrics.KeyMask,
				Timestamp:             record.Timestamp,
				Success:               true,
				FailureClass:          FailureClassNone,
				FirstByteLatencyMs:    record.FirstByteLatencyMs,
				FirstContentLatencyMs: record.FirstContentLatencyMs,
				InputTokens:           inputTokens,
				OutputTokens:          outputTokens,
				CacheCreationTokens:   cacheCreationTokens,
				CacheReadTokens:       cacheReadTokens,
				APIType:               m.apiType,
				Model:                 record.Model,
			})
		}
		m.enforceRequestHistoryLimitLocked(metrics)
		return
	}

	failureClass = normalizeFailureClass(false, failureClass)
	metrics.FailureCount++
	metrics.LastFailureAt = &now
	m.handleBreakerFailureLocked(metrics, failureClass, now)
	record.InputTokens = 0
	record.OutputTokens = 0
	record.CacheCreationInputTokens = 0
	record.CacheReadInputTokens = 0

	if m.store != nil {
		m.store.AddRecord(PersistentRecord{
			MetricsKey:            metrics.MetricsKey,
			BaseURL:               metrics.BaseURL,
			KeyMask:               metrics.KeyMask,
			Timestamp:             record.Timestamp,
			Success:               false,
			FailureClass:          failureClass,
			FirstByteLatencyMs:    record.FirstByteLatencyMs,
			FirstContentLatencyMs: record.FirstContentLatencyMs,
			InputTokens:           0,
			OutputTokens:          0,
			CacheCreationTokens:   0,
			CacheReadTokens:       0,
			APIType:               m.apiType,
			Model:                 record.Model,
		})
	}
	m.enforceRequestHistoryLimitLocked(metrics)
}

// RecordRequestFinalizeClientCancel 记录客户端取消的请求（计入总请求数但不计入失败）
func (m *MetricsManager) RecordRequestFinalizeClientCancel(baseURL, apiKey, serviceType string, requestID uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		metrics = m.getFirstMatchingMetricsLocked(baseURL, apiKey, serviceType)
	}
	if metrics != nil && metrics.MetricsKey != m.metricsIdentityKey(baseURL, apiKey, serviceType) {
		metrics = m.getOrCreateKey(baseURL, apiKey, serviceType)
	}
	if metrics == nil {
		return
	}

	if !m.removePendingRequestRecordLocked(metrics, requestID) {
		return
	}

	// 仅计入总请求数，不计入失败数
	metrics.RequestCount++
	// 注意：不重置 ConsecutiveFailures，客户端取消不应影响连续失败计数
}

// RecordRequestFinalizeIgnored 丢弃内部重试产生的 pending 记录。
// 用于 Header 未写回客户端前的内部重试，不计入请求数、失败率或熔断状态。
func (m *MetricsManager) RecordRequestFinalizeIgnored(baseURL, apiKey, serviceType string, requestID uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		metrics = m.getFirstMatchingMetricsLocked(baseURL, apiKey, serviceType)
	}
	if metrics != nil && metrics.MetricsKey != m.metricsIdentityKey(baseURL, apiKey, serviceType) {
		metrics = m.getOrCreateKey(baseURL, apiKey, serviceType)
	}
	if metrics == nil {
		return
	}

	m.removePendingRequestRecordLocked(metrics, requestID)
}

func (m *MetricsManager) removePendingRequestRecordLocked(metrics *KeyMetrics, requestID uint64) bool {
	idx, ok := metrics.pendingHistoryIdx[requestID]
	if !ok || idx < 0 || idx >= len(metrics.requestHistory) {
		return false
	}
	delete(metrics.pendingHistoryIdx, requestID)

	// 不更新滑动窗口（不影响失败率计算）
	// 不检查熔断状态（客户端取消不应触发熔断）

	// 从历史记录中移除（客户端取消 / 内部重试不记录）
	metrics.requestHistory = append(metrics.requestHistory[:idx], metrics.requestHistory[idx+1:]...)
	// 更新后续索引
	for rid, ridx := range metrics.pendingHistoryIdx {
		if ridx > idx {
			metrics.pendingHistoryIdx[rid] = ridx - 1
		}
	}
	m.enforceRequestHistoryLimitLocked(metrics)
	return true
}

// RecordRequestStart 记录请求开始（增加进行中计数）
func (m *MetricsManager) RecordRequestStart(baseURL, apiKey, serviceType string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getWritableMetricsLocked(baseURL, apiKey, serviceType)
	metrics.ActiveRequests++
}

// RecordRequestEnd 记录请求结束（减少进行中计数）
func (m *MetricsManager) RecordRequestEnd(baseURL, apiKey, serviceType string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getFirstMatchingMetricsLocked(baseURL, apiKey, serviceType)
	if metrics != nil {
		if metrics.ActiveRequests > 0 {
			metrics.ActiveRequests--
		}
	}
}

// appendToHistoryKey 向 Key 历史记录添加请求（保留24小时）
func (m *MetricsManager) appendToHistoryKey(metrics *KeyMetrics, timestamp time.Time, success bool, failureClass FailureClass) {
	m.appendToHistoryKeyWithUsage(metrics, timestamp, success, failureClass, 0, 0, 0, 0)
}

const maxKeyRequestHistory = 10000

// cleanupHistoryLocked 清理超过 24 小时的历史记录，并同步修正 pendingHistoryIdx 索引。
// 注意：调用方需要持有写锁。
func (m *MetricsManager) cleanupHistoryLocked(metrics *KeyMetrics) {
	if metrics == nil || len(metrics.requestHistory) == 0 {
		return
	}
	defer m.enforceRequestHistoryLimitLocked(metrics)

	cutoff := time.Now().Add(-24 * time.Hour)

	newStart := -1
	for i, record := range metrics.requestHistory {
		if record.Timestamp.After(cutoff) {
			newStart = i
			break
		}
	}

	if newStart > 0 {
		metrics.requestHistory = metrics.requestHistory[newStart:]
		// 索引平移：老数据被切走后，pending 索引需要整体减去 newStart
		if metrics.pendingHistoryIdx != nil && len(metrics.pendingHistoryIdx) > 0 {
			for id, idx := range metrics.pendingHistoryIdx {
				if idx < newStart {
					delete(metrics.pendingHistoryIdx, id)
					continue
				}
				metrics.pendingHistoryIdx[id] = idx - newStart
			}
		}
		return
	}

	if newStart == -1 {
		// 所有记录都过期，清空切片
		metrics.requestHistory = metrics.requestHistory[:0]
		if metrics.pendingHistoryIdx != nil {
			for id := range metrics.pendingHistoryIdx {
				delete(metrics.pendingHistoryIdx, id)
			}
		}
	}
}

// enforceRequestHistoryLimitLocked 淘汰最旧的已结束记录，把历史压回 maxKeyRequestHistory。
// 在途记录不淘汰：全部在途时允许暂时超限，任一请求结束后的下一次调用会立即收敛。
func (m *MetricsManager) enforceRequestHistoryLimitLocked(metrics *KeyMetrics) {
	overflow := len(metrics.requestHistory) - maxKeyRequestHistory
	if overflow <= 0 {
		return
	}
	if overflow == 1 {
		// 常见路径：每次只淘汰一条，单次扫描即可，避免排序开销进入请求路径。
		m.evictOldestFinishedRecordLocked(metrics)
		return
	}
	// 大幅超限（例如重启后加载的 24 小时历史超过上限）：逐条扫描删除是平方级开销，
	// 这里一次性选出最旧的已结束记录并重建切片与在途索引。
	history := metrics.requestHistory
	finished := make([]int, 0, len(history))
	for i := range history {
		if !history[i].pending {
			finished = append(finished, i)
		}
	}
	remove := overflow
	if len(finished) < remove {
		remove = len(finished)
	}
	if remove == 0 {
		return
	}
	sort.SliceStable(finished, func(a, b int) bool {
		return history[finished[a]].Timestamp.Before(history[finished[b]].Timestamp)
	})
	drop := make([]bool, len(history))
	for _, index := range finished[:remove] {
		drop[index] = true
	}
	kept := make([]RequestRecord, 0, len(history)-remove)
	removedBefore := make([]int, len(history))
	removed := 0
	for i, record := range history {
		removedBefore[i] = removed
		if drop[i] {
			removed++
			continue
		}
		kept = append(kept, record)
	}
	metrics.requestHistory = kept
	for requestID, index := range metrics.pendingHistoryIdx {
		switch {
		case index < 0 || index >= len(drop), drop[index]:
			delete(metrics.pendingHistoryIdx, requestID)
		default:
			metrics.pendingHistoryIdx[requestID] = index - removedBefore[index]
		}
	}
}

// evictOldestFinishedRecordLocked 删除最旧的一条已结束记录；全部在途时不做任何事。
func (m *MetricsManager) evictOldestFinishedRecordLocked(metrics *KeyMetrics) {
	oldestFinished := -1
	for i := range metrics.requestHistory {
		if metrics.requestHistory[i].pending {
			continue
		}
		if oldestFinished < 0 || metrics.requestHistory[i].Timestamp.Before(metrics.requestHistory[oldestFinished].Timestamp) {
			oldestFinished = i
		}
	}
	if oldestFinished < 0 {
		return
	}
	metrics.requestHistory = append(metrics.requestHistory[:oldestFinished], metrics.requestHistory[oldestFinished+1:]...)
	for requestID, index := range metrics.pendingHistoryIdx {
		if index == oldestFinished {
			delete(metrics.pendingHistoryIdx, requestID)
		} else if index > oldestFinished {
			metrics.pendingHistoryIdx[requestID] = index - 1
		}
	}
}

// appendToHistoryKeyWithUsage 向 Key 历史记录添加请求（带 Usage 数据）
func (m *MetricsManager) appendToHistoryKeyWithUsage(metrics *KeyMetrics, timestamp time.Time, success bool, failureClass FailureClass, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64, models ...string) {
	metrics.requestHistory = append(metrics.requestHistory, RequestRecord{
		Timestamp:                timestamp,
		Model:                    firstRecordedModel(models),
		Success:                  success,
		FailureClass:             normalizeFailureClass(success, failureClass),
		InputTokens:              inputTokens,
		OutputTokens:             outputTokens,
		CacheCreationInputTokens: cacheCreationTokens,
		CacheReadInputTokens:     cacheReadTokens,
	})

	// 清理超过 24 小时的记录
	m.cleanupHistoryLocked(metrics)
}

// firstRecordedModel 保留未传模型的旧调用行为。
func firstRecordedModel(models []string) string {
	if len(models) > 0 {
		return models[0]
	}
	return ""
}
