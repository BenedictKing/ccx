package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/types"
)

func TestExtractUsageTokensCacheCreationTTL(t *testing.T) {
	tests := []struct {
		name string
		body string
		want UsageTokens
	}{
		{
			name: "anthropic nested breakdown",
			body: `{"input_tokens":2,"output_tokens":165,"cache_creation_input_tokens":256664,"cache_read_input_tokens":26034,
				"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":256664}}`,
			want: UsageTokens{Input: 2, Output: 165, CacheCreation: 256664, CacheCreation1h: 256664, CacheRead: 26034},
		},
		{
			name: "nested breakdown without total uses sum",
			body: `{"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":70}}`,
			want: UsageTokens{CacheCreation: 100, CacheCreation1h: 70},
		},
		{
			name: "flat fields take precedence over nested",
			body: `{"cache_creation_input_tokens":100,"cache_creation_1h_input_tokens":40,
				"cache_creation":{"ephemeral_1h_input_tokens":100}}`,
			want: UsageTokens{CacheCreation: 100, CacheCreation1h: 40},
		},
		{
			name: "1h larger than total is clamped",
			body: `{"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_1h_input_tokens":80}}`,
			want: UsageTokens{CacheCreation: 50, CacheCreation1h: 50},
		},
		{
			name: "no breakdown keeps all writes at 5m",
			body: `{"cache_creation_input_tokens":100}`,
			want: UsageTokens{CacheCreation: 100},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var usage types.Usage
			if err := json.Unmarshal([]byte(tt.body), &usage); err != nil {
				t.Fatal(err)
			}
			if got := ExtractUsageTokens(&usage); got != tt.want {
				t.Fatalf("tokens = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRecordSuccessWithUsagePersistsOneHourCacheWrite(t *testing.T) {
	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	manager := NewMetricsManagerWithPersistence(3, 0.5, store, "messages")
	defer manager.Stop()

	usage := &types.Usage{
		InputTokens: 10, CacheCreationInputTokens: 300,
		CacheCreation: &types.CacheCreationBreakdown{Ephemeral5mInputTokens: 100, Ephemeral1hInputTokens: 200},
	}
	manager.RecordSuccessWithUsage("https://api.example", "sk-test", "claude", usage, "claude-opus-5-5")

	manager.mu.RLock()
	var history []RequestRecord
	for _, keyMetrics := range manager.keyMetrics {
		history = append(history, keyMetrics.requestHistory...)
	}
	manager.mu.RUnlock()
	if len(history) != 1 || history[0].UsageTokens().CacheCreation1h != 200 {
		t.Fatalf("in-memory history should keep 1h write tokens: %+v", history)
	}

	buckets, err := store.QueryModelAggregatedHistory("messages", time.Now().Add(-time.Hour), 24*60*60, "", "", time.UTC)
	if err != nil || len(buckets) != 1 {
		t.Fatalf("model buckets = %+v, err = %v", buckets, err)
	}
	if got := buckets[0].UsageTokens(); got.CacheCreation != 300 || got.CacheCreation1h != 200 {
		t.Fatalf("daily model bucket tokens = %+v", got)
	}

	month := time.Now().UTC()
	start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	usageBuckets, err := store.QueryUsageBuckets(context.Background(), start, start.AddDate(0, 1, 0), time.UTC, false)
	if err != nil || len(usageBuckets) != 1 || usageBuckets[0].CacheCreation1hTokens != 200 {
		t.Fatalf("usage buckets = %+v, err = %v", usageBuckets, err)
	}

	records, err := store.LoadRecords(time.Now().Add(-time.Hour), "messages")
	if err != nil || len(records) != 1 || records[0].CacheCreation1hTokens != 200 {
		t.Fatalf("persisted records = %+v, err = %v", records, err)
	}
}

func TestCacheCreationOneHourColumnUpgradeKeepsLegacyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE request_records (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		metrics_key TEXT NOT NULL,
		base_url TEXT NOT NULL,
		key_mask TEXT NOT NULL,
		timestamp INTEGER NOT NULL,
		success INTEGER NOT NULL,
		failure_class TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER DEFAULT 0,
		output_tokens INTEGER DEFAULT 0,
		cache_creation_tokens INTEGER DEFAULT 0,
		cache_read_tokens INTEGER DEFAULT 0,
		api_type TEXT NOT NULL DEFAULT 'messages',
		model TEXT DEFAULT ''
	);
	PRAGMA user_version = 3;
	INSERT INTO request_records (metrics_key, base_url, key_mask, timestamp, success, cache_creation_tokens, model)
		VALUES ('legacy', 'https://old.example', 'masked', strftime('%s','now'), 1, 500, 'claude-opus-5-5');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: path, RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	buckets, err := store.QueryModelAggregatedHistory("messages", time.Now().Add(-time.Hour), 300, "", "", time.UTC)
	if err != nil || len(buckets) != 1 {
		t.Fatalf("model buckets = %+v, err = %v", buckets, err)
	}
	if got := buckets[0].UsageTokens(); got.CacheCreation != 500 || got.CacheCreation1h != 0 {
		t.Fatalf("legacy rows should be treated as 5m writes: %+v", got)
	}
}
