package main

import (
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BenedictKing/ccx/internal/scheduler"
)

func TestLoadScheduledRecoveryLastCheck_MissingFile(t *testing.T) {
	got, err := loadScheduledRecoveryLastCheck(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("loadScheduledRecoveryLastCheck() error = %v", err)
	}
	if !got.IsZero() {
		t.Fatalf("loadScheduledRecoveryLastCheck() = %s, want zero time", got.Format(time.RFC3339Nano))
	}
}

func TestScheduledRecoveryLoop(t *testing.T) {
	for _, missed := range []bool{false, true} {
		name := "first start and scheduled slot"
		if missed {
			name = "missed slot retries until successful"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			synctest.Test(t, func(t *testing.T) {
				// 虚拟时钟从 UTC 零点开始，先选择槽位之前或之后启动。
				start := time.Now().UTC()
				slot := scheduler.NextScheduledRecoveryTimeUTC(start)
				if missed {
					if err := saveScheduledRecoveryLastCheck(path, start); err != nil {
						t.Fatal(err)
					}
					time.Sleep(slot.Sub(start) + time.Second)
				}
				stop := make(chan struct{})
				defer close(stop)
				var mu sync.Mutex
				var calls []time.Time
				go runScheduledRecoveryLoop(stop, path, func(at time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
					mu.Lock()
					defer mu.Unlock()
					calls = append(calls, at)
					if missed && len(calls) == 1 {
						return nil, errors.New("temporary recovery failure")
					}
					return nil, nil
				})
				assertState := func(wantTime time.Time, wantSlots ...time.Time) {
					t.Helper()
					synctest.Wait()
					got, err := loadScheduledRecoveryLastCheck(path)
					mu.Lock()
					defer mu.Unlock()
					if err != nil || !got.Equal(wantTime) || !slices.Equal(calls, wantSlots) {
						t.Fatalf("checkpoint=%v err=%v calls=%v, want checkpoint=%v calls=%v", got, err, calls, wantTime, wantSlots)
					}
				}
				if missed {
					assertState(start, slot)
					time.Sleep(time.Minute)
					assertState(time.Now().UTC(), slot, slot)
					time.Sleep(time.Minute)
					assertState(time.Now().UTC(), slot, slot)
				} else {
					assertState(start)
					time.Sleep(time.Until(slot))
					assertState(slot, slot)
					time.Sleep(start.Add(time.Minute).Sub(time.Now()))
					assertState(time.Now().UTC(), slot)
				}
			})
		})
	}
}

func TestSaveScheduledRecoveryLastCheck_RoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scheduled_recovery_state.json")
	want := time.Date(2026, 4, 22, 8, 19, 0, 123456789, time.FixedZone("CST", 8*3600))

	if err := saveScheduledRecoveryLastCheck(path, want); err != nil {
		t.Fatalf("saveScheduledRecoveryLastCheck() error = %v", err)
	}

	got, err := loadScheduledRecoveryLastCheck(path)
	if err != nil {
		t.Fatalf("loadScheduledRecoveryLastCheck() error = %v", err)
	}
	if !got.Equal(want.UTC()) {
		t.Fatalf("round trip time = %s, want %s", got.Format(time.RFC3339Nano), want.UTC().Format(time.RFC3339Nano))
	}
}
