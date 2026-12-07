package main

import (
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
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
				var mu sync.Mutex
				var calls []time.Time
				stop := startScheduledRecoveryLoop(path, func(at time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
					mu.Lock()
					defer mu.Unlock()
					calls = append(calls, at)
					if missed && len(calls) == 1 {
						return nil, errors.New("temporary recovery failure")
					}
					return nil, nil
				}, nil)
				defer stop()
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

func TestScheduledRecoveryDelayedFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(7*time.Hour + 59*time.Minute) // 07:59 UTC
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		slot := scheduler.NextScheduledRecoveryTimeUTC(time.Now())
		stop := make(chan struct{})
		defer close(stop)
		fallback := make(chan time.Time)
		var calls atomic.Int32
		go runScheduledRecoveryLoop(stop, fallback, path, func(at time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
			if !at.Equal(slot) {
				t.Errorf("恢复槽位=%v, want %v", at, slot)
			}
			calls.Add(1)
			return nil, nil
		}, nil)
		synctest.Wait()

		// 暂缓投递 08:00:00 的分钟 tick，直到 08:00:01 的槽位已执行并落盘。
		tick := <-ticker.C
		time.Sleep(time.Until(slot.Add(time.Second)))
		synctest.Wait()
		if got, err := loadScheduledRecoveryLastCheck(path); err != nil || !got.Equal(slot) || calls.Load() != 1 {
			t.Fatalf("投递前 checkpoint=%v err=%v calls=%d, want %v / 1", got, err, calls.Load(), slot)
		}
		fallback <- tick
		synctest.Wait()
		if got, err := loadScheduledRecoveryLastCheck(path); err != nil || !got.Equal(time.Now()) {
			t.Errorf("过期 tick=%v 处理后 checkpoint=%v err=%v, want %v", tick.UTC(), got, err, time.Now().UTC())
		}
		fallback <- <-ticker.C
		synctest.Wait()
		if n := calls.Load(); n != 1 {
			t.Errorf("下一分钟后恢复调用次数=%d, want 1 (%v)", n, slot)
		}
	})
}

func TestScheduledRecoveryClockRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		slot := scheduler.NextScheduledRecoveryTimeUTC(time.Now())
		checkpoint := slot.Add(time.Second)
		if err := saveScheduledRecoveryLastCheck(path, checkpoint); err != nil {
			t.Fatal(err)
		}
		stop := startScheduledRecoveryLoop(path, func(at time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
			t.Errorf("重复恢复已检查的槽位 %v", at)
			return nil, nil
		}, nil)
		defer stop()
		for _, at := range []time.Time{time.Now(), slot} {
			time.Sleep(time.Until(at))
			synctest.Wait()
			if got, err := loadScheduledRecoveryLastCheck(path); err != nil || !got.Equal(checkpoint) {
				t.Errorf("now=%v checkpoint=%v err=%v, want %v", at, got, err, checkpoint)
			}
		}
		time.Sleep(time.Until(slot.Truncate(time.Minute).Add(time.Minute)))
		synctest.Wait()
		if got, err := loadScheduledRecoveryLastCheck(path); err != nil || !got.Equal(time.Now()) {
			t.Errorf("时钟追上后 checkpoint=%v err=%v, want %v", got, err, time.Now().UTC())
		}
	})
}

func TestScheduledRecoveryStopWaitsForScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		slot := scheduler.NextScheduledRecoveryTimeUTC(time.Now())
		entered, release := make(chan struct{}), make(chan struct{})
		stop := startScheduledRecoveryLoop(path, func(time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
			close(entered)
			<-release
			return nil, nil
		}, nil)
		<-entered
		stopped := make(chan struct{})
		go func() {
			stop()
			close(stopped)
		}()
		synctest.Wait()
		select {
		case <-stopped:
			t.Error("恢复扫描仍在运行，停止操作已返回")
		default:
		}
		time.Sleep(2 * time.Minute) // 停止期间另一个分钟 tick 已到期。
		close(release)
		<-stopped
		if got, err := loadScheduledRecoveryLastCheck(path); err != nil || !got.Equal(slot) {
			t.Fatalf("退出时 checkpoint=%v err=%v, want %v", got, err, slot)
		}
	})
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

func TestUsageLimitRecoveryRunsEveryWakeWithoutCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Hour) // 01:00 UTC，远离槽位
		stop := make(chan struct{})
		defer close(stop)
		fallback := make(chan time.Time)
		var dueCalls, slotCalls atomic.Int32
		go runScheduledRecoveryLoop(stop, fallback, path, func(time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
			slotCalls.Add(1)
			return nil, nil
		}, func(time.Time) ([]scheduler.ScheduledRecoveryResult, error) {
			// 失败不影响槽位检查点，下一次唤醒重试。
			if dueCalls.Add(1) == 1 {
				return nil, errors.New("temporary failure")
			}
			return []scheduler.ScheduledRecoveryResult{{RestoredKeys: []string{"sk"}}}, nil
		})
		synctest.Wait()
		if dueCalls.Load() != 1 {
			t.Fatalf("startup due calls = %d, want 1", dueCalls.Load())
		}
		first, err := loadScheduledRecoveryLastCheck(path)
		if err != nil || first.IsZero() {
			t.Fatalf("checkpoint after startup = %v, %v", first, err)
		}
		for i := 0; i < 2; i++ {
			time.Sleep(time.Minute)
			fallback <- time.Now()
			synctest.Wait()
		}
		if dueCalls.Load() != 3 || slotCalls.Load() != 0 {
			t.Fatalf("due calls = %d slot calls = %d, want 3 / 0", dueCalls.Load(), slotCalls.Load())
		}
	})
}
