package metrics

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

func TestRoutingStoreCoalescesThousandUpdatesBeforeWrite(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seed, err := NewRoutingStoreWithRetention(db, 14)
	if err != nil {
		t.Fatal(err)
	}
	seed.Close()
	// 不启动写盘协程，模拟写盘持续暂停；无缓冲信号不能承载任何请求快照。
	store := &RoutingStore{
		db: db.db, retentionDays: 14, startedAt: time.Now(), requests: make(map[string]RoutingRequest), dirty: make(map[string]struct{}),
		writes: make(chan struct{}), stop: make(chan struct{}), done: make(chan struct{}),
	}
	store.StartRequest(RoutingRequest{GatewayRequestID: "coalesced", APIType: "chat", ReceivedAt: time.Now()})
	store.StartAttempt("coalesced", RoutingAttempt{AttemptID: "only-attempt"})
	for i := range 1000 {
		store.SetRequestModel("coalesced", fmt.Sprintf("model-%d", i))
	}
	store.FinishAttempt("coalesced", "only-attempt", RoutingStatusSuccess, 200)
	store.FinishRequest("coalesced", RoutingStatusSuccess, "")
	go store.writeLoop()
	store.Close()

	var payload string
	if err := db.db.QueryRow("SELECT payload FROM routing_records_v1 WHERE request_id=?", "coalesced").Scan(&payload); err != nil {
		t.Fatalf("读取最终路由快照: %v", err)
	}
	var persisted RoutingRequest
	if err := json.Unmarshal([]byte(payload), &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.Status != RoutingStatusSuccess || persisted.RequestedModel != "model-999" || persisted.Attempts[0].Status != RoutingStatusSuccess {
		t.Fatalf("写盘不是最终状态: %+v", persisted)
	}
	if store.dropped.Load() != 0 {
		t.Fatalf("背压不应再计队列丢弃: %d", store.dropped.Load())
	}
}

func TestRoutingStorePreservesPendingFinalStateAtEviction(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("capacity=%t", full), func(t *testing.T) {
			db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 14})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			seed, err := NewRoutingStoreWithRetention(db, 14)
			if err != nil {
				t.Fatal(err)
			}
			seed.Close()
			store := &RoutingStore{
				db: db.db, requests: make(map[string]RoutingRequest), dirty: make(map[string]struct{}),
				writes: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
			}
			now := time.Now()
			store.StartRequest(RoutingRequest{GatewayRequestID: "old", APIType: "chat", ReceivedAt: now.Add(-routingHistoryWindow - time.Minute)})
			store.flushDirty() // 先落盘进行中，再模拟终态待写时触发内存裁剪。
			store.FinishRequest("old", RoutingStatusSuccess, "")
			store.lastCleanup = time.Time{}
			if full {
				for i := range maxRoutingRequests - 1 {
					id := fmt.Sprintf("in-flight-%d", i)
					store.requests[id] = RoutingRequest{Status: RoutingStatusInProgress}
					store.order = append(store.order, id)
				}
			}
			store.StartRequest(RoutingRequest{GatewayRequestID: "new", APIType: "chat", ReceivedAt: now})
			go store.writeLoop()
			store.Close()

			var status string
			if err := db.db.QueryRow("SELECT json_extract(payload, '$.status') FROM routing_records_v1 WHERE request_id='old'").Scan(&status); err != nil || status != RoutingStatusSuccess {
				t.Fatalf("终态被内存裁剪丢弃: status=%q err=%v", status, err)
			}
			if full {
				if len(store.requests) != maxRoutingRequests || !store.limited {
					t.Fatalf("内存上限或覆盖标记不正确: len=%d limited=%t", len(store.requests), store.limited)
				}
				var dropped uint64
				if err := db.db.QueryRow("SELECT value FROM routing_coverage_v1 WHERE name='dropped'").Scan(&dropped); err != nil || dropped != 1 {
					t.Fatalf("未纳入观测的新请求没有计入持久化丢弃: dropped=%d err=%v", dropped, err)
				}
			}
		})
	}
}

func TestRoutingRestartMarksExpiredInProgressUnknown(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seed, err := NewRoutingStoreWithRetention(db, 14)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-15 * 24 * time.Hour)
	seed.StartRequest(RoutingRequest{GatewayRequestID: "expired-open", APIType: "chat", ReceivedAt: expired})
	seed.StartAttempt("expired-open", RoutingAttempt{AttemptID: "finished"})
	seed.FinishAttempt("expired-open", "finished", RoutingStatusFailed, 500)
	seed.StartAttempt("expired-open", RoutingAttempt{AttemptID: "interrupted"})
	seed.Close()

	restarted, err := NewRoutingStoreWithRetention(db, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	var payload string
	if err := db.db.QueryRow("SELECT payload FROM routing_records_v1 WHERE request_id=?", "expired-open").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var request RoutingRequest
	if err := json.Unmarshal([]byte(payload), &request); err != nil {
		t.Fatal(err)
	}
	if request.Status != RoutingStatusUnknown || request.Attempts[0].Status != RoutingStatusFailed || request.Attempts[1].Status != RoutingStatusUnknown {
		t.Fatalf("过期在途记录未标未知或改写了已完成尝试: %+v", request)
	}
}

func TestKeyOperationEvictionDropsArePersisted(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seed, err := NewKeyOperationStore(db, 14)
	if err != nil {
		t.Fatal(err)
	}
	seed.Close()
	// 不启动写盘协程，让待写事件积压在内存中并被容量上限淘汰。
	store := &KeyOperationStore{
		db: db.db, retention: 14, startedAt: time.Now(), pending: make(map[int64]config.KeyOperationEvent),
		writes: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	for i := range maxKeyOperationMemory + 5 {
		store.Record(config.KeyOperationEvent{APIType: "chat", ChannelUID: "channel", KeyID: RoutingKeyID("key"), OccurredAt: time.Now(), Action: fmt.Sprintf("action-%d", i)})
	}
	if dropped := store.dropped.Load(); dropped != 5 {
		t.Fatalf("内存淘汰丢弃计数 = %d, want 5", dropped)
	}
	go store.writeLoop()
	store.Close()

	var dropped uint64
	if err := db.db.QueryRow("SELECT dropped FROM key_operation_metadata_v1 WHERE id=1").Scan(&dropped); err != nil {
		t.Fatal(err)
	}
	if dropped != 5 {
		t.Fatalf("容量淘汰的丢弃计数未落盘 = %d, want 5", dropped)
	}
}

func TestKeyOperationStoreFlushesThousandEventsAfterWritePause(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewKeyOperationStore(db, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer db.Close()
	ctx := t.Context()
	conn, err := db.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()
	for i := range 1000 {
		store.Record(config.KeyOperationEvent{APIType: "chat", ChannelUID: "channel", KeyID: RoutingKeyID("key"), OccurredAt: time.Now(), Action: fmt.Sprintf("action-%d", i)})
	}
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	locked = false
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	store.Close()
	var count int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM key_operations_v1").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1000 {
		t.Fatalf("追加事件持久化数量 = %d, want 1000", count)
	}
}
