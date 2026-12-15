package metrics

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"
)

// UpstreamRequestIDHeader 是 new-api 对每个请求返回的请求标识，与其使用日志的 request_id 一致。
const UpstreamRequestIDHeader = "X-Oneapi-Request-Id"

// 上游尝试的最终结果，用于和站点扣费日志对照。
const (
	AttemptOutcomeSuccess        = "success"
	AttemptOutcomeFailure        = "failure"
	AttemptOutcomeClientCancel   = "client_cancel"
	AttemptOutcomeRetryDiscarded = "retry_discarded"
)

// UpstreamAttempt 记录一次带上游请求标识的尝试，仅供用量校准，不参与指标、熔断或费用统计。
type UpstreamAttempt struct {
	UpstreamRequestID string
	MetricsKey        string
	BaseURL           string
	KeyMask           string
	APIType           string
	Model             string
	Timestamp         time.Time
	Outcome           string
	Tokens            UsageTokens // 仅成功尝试有值，口径同 request_records
}

// upstreamAttemptSink 是可选的持久化能力；未实现的存储（如测试替身）直接跳过采集。
type upstreamAttemptSink interface {
	AddUpstreamAttempt(UpstreamAttempt)
}

func (m *MetricsManager) addUpstreamAttemptLocked(metrics *KeyMetrics, record *RequestRecord, outcome string) {
	if record.upstreamRequestID == "" || m.store == nil {
		return
	}
	sink, ok := m.store.(upstreamAttemptSink)
	if !ok {
		return
	}
	attempt := UpstreamAttempt{
		UpstreamRequestID: record.upstreamRequestID,
		MetricsKey:        metrics.MetricsKey,
		BaseURL:           metrics.BaseURL,
		KeyMask:           metrics.KeyMask,
		APIType:           m.apiType,
		Model:             record.Model,
		Timestamp:         record.Timestamp,
		Outcome:           outcome,
	}
	if outcome == AttemptOutcomeSuccess {
		attempt.Tokens = record.UsageTokens()
	}
	sink.AddUpstreamAttempt(attempt)
}

// RecordRequestUpstreamID 为在途请求记下上游请求标识，请求结束时随最终结果写入 upstream_attempts。
func (m *MetricsManager) RecordRequestUpstreamID(baseURL, apiKey, serviceType string, requestID uint64, upstreamRequestID string) {
	upstreamRequestID = strings.TrimSpace(upstreamRequestID)
	if upstreamRequestID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	metrics := m.findPendingRequestMetricsLocked(baseURL, apiKey, serviceType, requestID)
	if metrics == nil {
		return
	}
	if idx, ok := metrics.pendingHistoryIdx[requestID]; ok && idx >= 0 && idx < len(metrics.requestHistory) {
		metrics.requestHistory[idx].upstreamRequestID = upstreamRequestID
	}
}

const upstreamAttemptsSchema = `
	CREATE TABLE IF NOT EXISTS upstream_attempts (
		upstream_request_id TEXT NOT NULL,
		metrics_key TEXT NOT NULL,
		base_url TEXT NOT NULL,
		key_mask TEXT NOT NULL,
		api_type TEXT NOT NULL,
		model TEXT NOT NULL DEFAULT '',
		timestamp INTEGER NOT NULL,
		outcome TEXT NOT NULL,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
		cache_creation_1h_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_upstream_attempts_key_time ON upstream_attempts(metrics_key, timestamp);
`

// AddUpstreamAttempt 写入缓冲区（非阻塞），与请求记录共用刷新节奏。
func (s *SQLiteStore) AddUpstreamAttempt(attempt UpstreamAttempt) {
	s.bufferMu.Lock()
	if s.closed {
		s.bufferMu.Unlock()
		return
	}
	s.attemptBuffer = append(s.attemptBuffer, attempt)
	startFlush := len(s.attemptBuffer) >= s.batchSize && s.flushing.CompareAndSwap(false, true)
	if startFlush {
		s.asyncFlushWg.Add(1)
	}
	s.bufferMu.Unlock()
	if startFlush {
		go func() {
			defer s.asyncFlushWg.Done()
			defer s.flushing.Store(false)
			s.flushMu.Lock()
			s.flush()
			s.flushMu.Unlock()
		}()
	}
}

// flushUpstreamAttempts 写入缓冲的尝试记录。校准数据只用于诊断，写入失败记录日志后丢弃，不重试。
func (s *SQLiteStore) flushUpstreamAttempts() {
	s.bufferMu.Lock()
	attempts := s.attemptBuffer
	s.attemptBuffer = nil
	s.bufferMu.Unlock()
	if len(attempts) == 0 {
		return
	}
	if err := s.insertUpstreamAttempts(attempts); err != nil {
		log.Printf("[SQLite-Flush] 警告: 写入上游尝试记录失败，丢弃 %d 条: %v", len(attempts), err)
	}
}

func (s *SQLiteStore) insertUpstreamAttempts(attempts []UpstreamAttempt) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
		INSERT INTO upstream_attempts
		(upstream_request_id, metrics_key, base_url, key_mask, api_type, model, timestamp, outcome,
		 input_tokens, output_tokens, cache_creation_tokens, cache_creation_1h_tokens, cache_read_tokens)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, a := range attempts {
		if _, err := stmt.Exec(a.UpstreamRequestID, a.MetricsKey, a.BaseURL, a.KeyMask, a.APIType, a.Model, a.Timestamp.Unix(), a.Outcome,
			a.Tokens.Input, a.Tokens.Output, a.Tokens.CacheCreation, a.Tokens.CacheCreation1h, a.Tokens.CacheRead); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// QueryUpstreamAttempts 返回指定指标键在 [since, until) 内的尝试，并给出这些键最早的采集时间（无记录为零值）。
// 查询前先刷新缓冲区，使刚结束的请求可见。
func (s *SQLiteStore) QueryUpstreamAttempts(metricsKeys []string, since, until time.Time) ([]UpstreamAttempt, time.Time, error) {
	if len(metricsKeys) == 0 {
		return nil, time.Time{}, nil
	}
	s.flushMu.Lock()
	s.flushUpstreamAttempts()
	s.flushMu.Unlock()

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(metricsKeys)), ",")
	keyArgs := make([]any, 0, len(metricsKeys)+2)
	for _, key := range metricsKeys {
		keyArgs = append(keyArgs, key)
	}
	var first sql.NullInt64
	if err := s.db.QueryRow(fmt.Sprintf("SELECT MIN(timestamp) FROM upstream_attempts WHERE metrics_key IN (%s)", placeholders), keyArgs...).Scan(&first); err != nil {
		return nil, time.Time{}, err
	}
	var firstAt time.Time
	if first.Valid {
		firstAt = time.Unix(first.Int64, 0)
	}
	rows, err := s.db.Query(fmt.Sprintf(`
		SELECT upstream_request_id, metrics_key, base_url, key_mask, api_type, model, timestamp, outcome,
		       input_tokens, output_tokens, cache_creation_tokens, cache_creation_1h_tokens, cache_read_tokens
		FROM upstream_attempts WHERE metrics_key IN (%s) AND timestamp >= ? AND timestamp < ?
		ORDER BY timestamp`, placeholders), append(keyArgs, since.Unix(), until.Unix())...)
	if err != nil {
		return nil, firstAt, err
	}
	defer rows.Close()
	var attempts []UpstreamAttempt
	for rows.Next() {
		var a UpstreamAttempt
		var ts int64
		if err := rows.Scan(&a.UpstreamRequestID, &a.MetricsKey, &a.BaseURL, &a.KeyMask, &a.APIType, &a.Model, &ts, &a.Outcome,
			&a.Tokens.Input, &a.Tokens.Output, &a.Tokens.CacheCreation, &a.Tokens.CacheCreation1h, &a.Tokens.CacheRead); err != nil {
			return nil, firstAt, err
		}
		a.Timestamp = time.Unix(ts, 0)
		attempts = append(attempts, a)
	}
	return attempts, firstAt, rows.Err()
}
