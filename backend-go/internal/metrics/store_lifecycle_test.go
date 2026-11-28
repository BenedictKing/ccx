package metrics

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

func TestBackgroundStoresCloseAfterDrainingAcceptedWrites(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	routing, err := NewRoutingStore(db)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	keys, err := NewKeyOperationStore(db, 14)
	if err != nil {
		routing.Close()
		db.Close()
		t.Fatal(err)
	}

	connection, err := db.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	routing.StartRequest(RoutingRequest{GatewayRequestID: "shutdown-drain", APIType: "messages", ReceivedAt: now})
	routing.FinishRequest("shutdown-drain", RoutingStatusSuccess, "")
	keys.Record(config.KeyOperationEvent{
		APIType: "messages", ChannelUID: "channel", KeyID: "key-id",
		OccurredAt: now, Action: "rotate", Outcome: "success",
	})

	routingClosed, keysClosed := make(chan struct{}), make(chan struct{})
	go func() { routing.Close(); close(routingClosed) }()
	go func() { keys.Close(); close(keysClosed) }()
	for name, done := range map[string]<-chan struct{}{"routing": routingClosed, "key operations": keysClosed} {
		select {
		case <-done:
			t.Fatalf("%s store closed while its SQLite writer was blocked", name)
		case <-time.After(20 * time.Millisecond):
		}
	}

	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	for name, done := range map[string]<-chan struct{}{"routing": routingClosed, "key operations": keysClosed} {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s store did not drain after SQLite became available", name)
		}
	}

	var routingPayload string
	if err := db.db.QueryRow("SELECT payload FROM routing_records_v1 WHERE request_id=?", "shutdown-drain").Scan(&routingPayload); err != nil {
		t.Fatalf("routing snapshot was not persisted: %v", err)
	}
	var stored RoutingRequest
	if err := json.Unmarshal([]byte(routingPayload), &stored); err != nil || stored.Status != RoutingStatusSuccess {
		t.Fatalf("stored routing terminal state = %q, unmarshal err = %v", stored.Status, err)
	}
	var keyCount int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM key_operations_v1 WHERE channel_uid=?", "channel").Scan(&keyCount); err != nil || keyCount != 1 {
		t.Fatalf("stored key operations = %d, want 1, err = %v", keyCount, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteStoreCloseWaitsForAcceptedAsyncFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.db")
	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: path, RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	store.batchSize = 1
	connection, err := store.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	store.AddRecord(PersistentRecord{
		MetricsKey: "shutdown-metric", BaseURL: "http://local.invalid", Timestamp: time.Now(),
		Success: true, APIType: "messages", Model: "shutdown-test",
	})
	deadline := time.Now().Add(time.Second)
	for !store.flushing.Load() {
		if time.Now().After(deadline) {
			t.Fatal("AddRecord did not schedule its asynchronous flush")
		}
		time.Sleep(time.Millisecond)
	}

	closed := make(chan error, 1)
	go func() { closed <- store.Close() }()
	deadline = time.Now().Add(time.Second)
	for {
		store.bufferMu.Lock()
		isClosed := store.closed
		store.bufferMu.Unlock()
		if isClosed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Close did not close the record-admission gate")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-closed:
		t.Fatalf("Close returned before the accepted write could complete: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not finish after the asynchronous flush completed")
	}

	reopened, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: path, RetentionDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	count, err := reopened.GetRecordCount()
	if err != nil || count != 1 {
		t.Fatalf("persisted metric records = %d, want 1, err = %v", count, err)
	}
}
