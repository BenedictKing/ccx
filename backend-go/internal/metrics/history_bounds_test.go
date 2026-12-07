package metrics

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestKeyRequestHistoryCapEvictsOldestFinishedRecords(t *testing.T) {
	manager := NewMetricsManager()
	defer manager.Stop()
	baseURL, apiKey, serviceType := "https://history.example", "sk-history-cap", "openai"
	now := time.Now()
	pendingID := manager.RecordRequestConnectedAt(baseURL, apiKey, serviceType, "pending-model", now.Add(-time.Hour))
	for i := range 10025 {
		manager.mu.Lock()
		metrics := manager.getWritableMetricsLocked(baseURL, apiKey, serviceType)
		manager.appendToHistoryKeyWithUsage(metrics, now.Add(time.Duration(i)*time.Millisecond), true, FailureClassNone, UsageTokens{}, fmt.Sprintf("model-%d", i))
		manager.mu.Unlock()
	}
	manager.mu.RLock()
	metrics := manager.getIdentityMetricsLocked(baseURL, apiKey, serviceType)
	historyLength := len(metrics.requestHistory)
	pendingIndex, pendingTracked := metrics.pendingHistoryIdx[pendingID]
	pendingRecord := metrics.requestHistory[pendingIndex]
	firstFinishedModel := metrics.requestHistory[1].Model
	manager.mu.RUnlock()
	if historyLength != 10000 {
		t.Fatalf("history length = %d, want %d", historyLength, 10000)
	}
	if !pendingTracked || !pendingRecord.pending || pendingRecord.Model != "pending-model" {
		t.Fatalf("进行中记录不应被淘汰: tracked=%v record=%+v", pendingTracked, pendingRecord)
	}
	if firstFinishedModel != "model-26" {
		t.Fatalf("未淘汰最旧的已结束记录: %s", firstFinishedModel)
	}
	manager.RecordRequestFinalizeSuccess(baseURL, apiKey, serviceType, pendingID, nil)
}

// 重启加载 24 小时历史后可能一次性超限很多，批量淘汰必须保持与逐条淘汰相同的选择与索引语义。
func TestKeyRequestHistoryCapBulkEvictionKeepsPendingAndNewest(t *testing.T) {
	manager := NewMetricsManager()
	defer manager.Stop()
	now := time.Now()
	total := maxKeyRequestHistory + 40
	metrics := &KeyMetrics{requestHistory: make([]RequestRecord, 0, total), pendingHistoryIdx: make(map[uint64]int)}
	pendingPositions := map[int]bool{5: true, 50: true, total - 1: true}
	for i := range total {
		record := RequestRecord{Model: fmt.Sprintf("m-%d", i), Timestamp: now.Add(time.Duration(i) * time.Millisecond), Success: true}
		if pendingPositions[i] {
			record.pending = true
			metrics.pendingHistoryIdx[uint64(i)] = i
		}
		if i == 9000 {
			// 位置靠后但时间最早，必须优先于排在前面的已结束记录被淘汰。
			record.Model = "oldest-by-time"
			record.Timestamp = now.Add(-24 * time.Hour)
		}
		metrics.requestHistory = append(metrics.requestHistory, record)
	}

	manager.enforceRequestHistoryLimitLocked(metrics)

	if len(metrics.requestHistory) != maxKeyRequestHistory {
		t.Fatalf("history length = %d, want %d", len(metrics.requestHistory), maxKeyRequestHistory)
	}
	for _, record := range metrics.requestHistory {
		if record.Model == "oldest-by-time" {
			t.Fatal("时间最早的已结束记录未被淘汰")
		}
	}
	if !metrics.requestHistory[0].pending || metrics.requestHistory[1].Model != "m-40" {
		t.Fatalf("淘汰集合不符合预期: first=%+v second=%+v", metrics.requestHistory[0], metrics.requestHistory[1])
	}
	// 被淘汰的是时间最早的 40 条已结束记录：m-9000、m-0..m-4 与 m-6..m-39，在途记录整体前移。
	for requestID, wantIndex := range map[uint64]int{5: 0, 50: 11, uint64(total - 1): maxKeyRequestHistory - 1} {
		index, ok := metrics.pendingHistoryIdx[requestID]
		if !ok || index != wantIndex {
			t.Fatalf("在途索引 %d = %d (tracked=%v), want %d", requestID, index, ok, wantIndex)
		}
		if record := metrics.requestHistory[index]; !record.pending || record.Model != fmt.Sprintf("m-%d", requestID) {
			t.Fatalf("在途索引 %d 指向错误记录: %+v", requestID, record)
		}
	}
}

// TestLongTrendDailyBucketsMatchUsageCSVInTimezone 校验长期趋势与月度 CSV 在同一请求时区下的日合计一致。
// 两者都显式传入 location，不再依赖服务进程 time.Local。
func TestLongTrendDailyBucketsMatchUsageCSVInTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 366})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	dayStart := time.Date(time.Now().In(location).Year(), time.Now().In(location).Month(), time.Now().In(location).Day(), 0, 0, 0, 0, location).AddDate(0, 0, -2)
	for _, item := range []struct {
		at     time.Time
		tokens int64
	}{
		{dayStart.Add(30 * time.Minute), 10}, // UTC 仍是前一日
		{dayStart.Add(9 * time.Hour), 20},    // UTC 已进入当日
		{dayStart.Add(24*time.Hour + 30*time.Minute), 30},
	} {
		store.AddRecord(PersistentRecord{MetricsKey: "key", BaseURL: "https://example.com", APIType: "chat",
			Timestamp: item.at.UTC(), Success: true, InputTokens: item.tokens, Model: "model"})
	}
	trend, err := store.QueryAggregatedHistory("chat", dayStart.Add(-time.Hour), 24*60*60, "", "", location)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := store.QueryUsageBuckets(context.Background(), dayStart, dayStart.AddDate(0, 0, 2), location, false)
	if err != nil {
		t.Fatal(err)
	}
	trendTotals := map[string]int64{}
	for _, bucket := range trend {
		if bucket.Timestamp.In(location).Hour() != 0 {
			t.Fatalf("趋势日桶未按 %s 零点对齐: %+v", location, trend)
		}
		trendTotals[bucket.Timestamp.In(location).Format(time.DateOnly)] += bucket.InputTokens
	}
	usageTotals := map[string]int64{}
	for _, bucket := range usage {
		usageTotals[bucket.Timestamp.In(location).Format(time.DateOnly)] += bucket.InputTokens
	}
	if len(trendTotals) != 2 || len(usageTotals) != 2 {
		t.Fatalf("trend=%v usage=%v, want two local days", trendTotals, usageTotals)
	}
	for day, total := range usageTotals {
		if trendTotals[day] != total {
			t.Fatalf("local day %s trend=%d csv=%d; trend=%v usage=%v", day, trendTotals[day], total, trendTotals, usageTotals)
		}
	}
	models, err := store.QueryModelAggregatedHistory("chat", dayStart.Add(-time.Hour), 24*60*60, "", "", location)
	if err != nil {
		t.Fatal(err)
	}
	for _, bucket := range models {
		if bucket.Timestamp.In(location).Hour() != 0 {
			t.Fatalf("模型趋势未按请求时区日对齐: %+v", models)
		}
	}
}
