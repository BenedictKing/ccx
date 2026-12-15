package metrics

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/types"
)

// 带上游请求标识的尝试按最终结果写入 upstream_attempts；无标识的尝试不写。
func TestUpstreamAttemptsRecordEveryOutcome(t *testing.T) {
	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager := NewMetricsManagerWithPersistence(3, 0.5, store, "responses")
	t.Cleanup(manager.Stop)
	const baseURL, apiKey, service = "https://relay.example.com", "sk-test", "responses"

	success := manager.RecordRequestConnected(baseURL, apiKey, service, "gpt-5")
	manager.RecordRequestUpstreamID(baseURL, apiKey, service, success, "req-success")
	manager.RecordRequestFinalizeSuccess(baseURL, apiKey, service, success, &types.Usage{InputTokens: 120, OutputTokens: 30, CacheReadInputTokens: 80})

	failure := manager.RecordRequestConnected(baseURL, apiKey, service, "gpt-5")
	manager.RecordRequestUpstreamID(baseURL, apiKey, service, failure, "req-failure")
	manager.RecordRequestFinalizeFailure(baseURL, apiKey, service, failure)

	cancelled := manager.RecordRequestConnected(baseURL, apiKey, service, "gpt-5")
	manager.RecordRequestUpstreamID(baseURL, apiKey, service, cancelled, "req-cancel")
	manager.RecordRequestFinalizeClientCancel(baseURL, apiKey, service, cancelled)

	retried := manager.RecordRequestConnected(baseURL, apiKey, service, "gpt-5")
	manager.RecordRequestUpstreamID(baseURL, apiKey, service, retried, "req-retry")
	manager.RecordRequestFinalizeIgnored(baseURL, apiKey, service, retried)

	untagged := manager.RecordRequestConnected(baseURL, apiKey, service, "gpt-5")
	manager.RecordRequestFinalizeSuccess(baseURL, apiKey, service, untagged, &types.Usage{InputTokens: 1})

	keys := GenerateMetricsLookupKeys(baseURL, apiKey, service)
	attempts, firstAt, err := store.QueryUpstreamAttempts(keys, time.Now().Add(-time.Hour), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if firstAt.IsZero() {
		t.Fatal("应返回最早采集时间")
	}
	outcomes := map[string]UpstreamAttempt{}
	for _, attempt := range attempts {
		outcomes[attempt.UpstreamRequestID] = attempt
	}
	want := map[string]string{
		"req-success": AttemptOutcomeSuccess,
		"req-failure": AttemptOutcomeFailure,
		"req-cancel":  AttemptOutcomeClientCancel,
		"req-retry":   AttemptOutcomeRetryDiscarded,
	}
	if len(outcomes) != len(want) {
		t.Fatalf("尝试记录数不符: %+v", attempts)
	}
	for id, outcome := range want {
		if outcomes[id].Outcome != outcome || outcomes[id].Model != "gpt-5" {
			t.Fatalf("%s 结果不符: %+v", id, outcomes[id])
		}
	}
	if got := outcomes["req-success"].Tokens; got.Input != 120 || got.Output != 30 || got.CacheRead != 80 {
		t.Fatalf("成功尝试 token 口径不符: %+v", got)
	}
	if got := outcomes["req-cancel"].Tokens; !got.IsZero() {
		t.Fatalf("取消尝试不应带 token: %+v", got)
	}
}
