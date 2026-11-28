package metrics

import (
	"context"
	"encoding/json"
	"time"
)

// RecentChannelSuccesses 按入口协议和渠道 UID 统计成功的正式代理请求。
// 持久化暂不可用时，仍返回内存窗口中的统计。
func (s *RoutingStore) RecentChannelSuccesses(ctx context.Context, from, to time.Time) (map[string]map[string]int, error) {
	if s == nil {
		return nil, nil
	}
	if cutoff := to.Add(-s.MaxHistoryAge()); from.Before(cutoff) {
		from = cutoff
	}

	counts := make(map[string]map[string]int)
	memoryIDs := []string{}
	s.mu.RLock()
	db := s.db
	for id, request := range s.requests {
		if request.ReceivedAt.Before(from) || !request.ReceivedAt.Before(to) {
			continue
		}
		if db != nil {
			memoryIDs = append(memoryIDs, id)
		}
		if i := successfulRoutingAttemptIndex(request); i >= 0 && request.RequestSource == RequestSourceProxy {
			addChannelSuccesses(counts, request.APIType, request.Attempts[i].ChannelUID, 1)
		}
	}
	s.mu.RUnlock()
	if db == nil {
		return counts, nil
	}

	// 已有内存快照的请求只统计一次，避免异步落盘的旧状态重复计数。
	excluded, err := json.Marshal(memoryIDs)
	if err != nil {
		return counts, err
	}
	rows, err := db.QueryContext(ctx, `WITH winners AS MATERIALIZED (
		SELECT r.api_type, (
			SELECT json_extract(a.value, '$.channelUid')
			FROM json_each(r.payload, '$.attempts') AS a
			WHERE json_extract(a.value, '$.status') = ?
			  AND COALESCE(json_extract(a.value, '$.auxiliary'), 0) = 0
			ORDER BY a.key DESC LIMIT 1
		) AS uid
		FROM routing_records_v1 AS r
		WHERE r.api_type IN ('messages', 'responses', 'chat', 'gemini', 'images', 'vectors')
		  AND r.received_at >= ? AND r.received_at < ?
		  AND json_extract(r.payload, '$.requestSource') = ?
		  AND json_extract(r.payload, '$.status') = ?
		  AND r.request_id NOT IN (SELECT value FROM json_each(?))
	)
	SELECT api_type, uid, COUNT(*) FROM winners
	WHERE uid IS NOT NULL AND uid <> ''
	GROUP BY api_type, uid`,
		RoutingStatusSuccess, from.UnixNano(), to.UnixNano(), RequestSourceProxy, RoutingStatusSuccess, string(excluded))
	if err != nil {
		return counts, err
	}
	defer func() { _ = rows.Close() }()
	persisted := make(map[string]map[string]int)
	for rows.Next() {
		var apiType, uid string
		var count int
		if err := rows.Scan(&apiType, &uid, &count); err != nil {
			return counts, err
		}
		addChannelSuccesses(persisted, apiType, uid, count)
	}
	if err := rows.Err(); err != nil {
		return counts, err
	}
	for apiType, channels := range persisted {
		for uid, count := range channels {
			addChannelSuccesses(counts, apiType, uid, count)
		}
	}
	return counts, nil
}

func addChannelSuccesses(counts map[string]map[string]int, apiType, uid string, count int) {
	if uid == "" {
		return
	}
	if counts[apiType] == nil {
		counts[apiType] = make(map[string]int)
	}
	counts[apiType][uid] += count
}
