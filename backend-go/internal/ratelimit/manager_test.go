package ratelimit

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestManager_GetOrCreate_New(t *testing.T) {
	m := NewManager()
	l := m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	if l == nil {
		t.Fatal("expected non-nil limiter")
	}
	s := l.Status(time.Now())
	if s.MaxRequests != 60 {
		t.Fatalf("maxRequests = %v, want 60", s.MaxRequests)
	}
}

func TestManager_GetOrCreate_Existing(t *testing.T) {
	m := NewManager()
	l1 := m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	l2 := m.GetOrCreate("messages", "uid-0", Config{RPM: 120})
	if l1 != l2 {
		t.Fatal("expected same limiter instance for same key")
	}
	// Verify updated config
	s := l2.Status(time.Now())
	if s.MaxRequests != 120 {
		t.Fatalf("maxRequests = %v, want 120", s.MaxRequests)
	}
}

func TestManager_Get(t *testing.T) {
	m := NewManager()
	if m.Get("messages", "uid-0") != nil {
		t.Fatal("expected nil for non-existent key")
	}
	m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	if m.Get("messages", "uid-0") == nil {
		t.Fatal("expected non-nil after create")
	}
}

func TestManager_SetCooldownCreatesLimiter(t *testing.T) {
	m := NewManager()
	now := time.Now()

	m.SetCooldown("Responses", "uid-2", 30*time.Second, now)

	l := m.Get("Responses", "uid-2")
	if l == nil {
		t.Fatal("expected limiter created for cooldown")
	}
	in, until := l.InCooldown(now)
	if !in {
		t.Fatal("expected cooldown")
	}
	if d := until.Sub(now); d != 30*time.Second {
		t.Fatalf("cooldown = %v, want 30s", d)
	}
}

func TestManager_SetCooldownKeepsExistingConfig(t *testing.T) {
	m := NewManager()
	now := time.Now()
	l := m.GetOrCreate("Responses", "uid-2", Config{RPM: 120, MaxConcurrent: 4})

	m.SetCooldown("Responses", "uid-2", 30*time.Second, now)

	if got := m.Get("Responses", "uid-2"); got != l {
		t.Fatal("expected existing limiter instance")
	}
	status := l.Status(now)
	if status.MaxRequests != 120 {
		t.Fatalf("maxRequests = %v, want 120", status.MaxRequests)
	}
	if status.MaxConcurrent != 4 {
		t.Fatalf("maxConcurrent = %v, want 4", status.MaxConcurrent)
	}
	if !status.InCooldown {
		t.Fatal("expected cooldown")
	}
}

func TestManager_ClearChannelCooldownsAndCredentialCooldown(t *testing.T) {
	m := NewManager()
	now := time.Now()
	channel := m.GetOrCreateScoped("Messages", "uid-2", "quota:shared", Config{RPM: 60})
	credential := m.GetOrCreateScoped("", "", "credential:sk-key", Config{MaxConcurrent: 2})
	m.SetCooldownScoped("Messages", "uid-2", "quota:shared", time.Minute, now)
	m.SetCooldownScoped("Messages", "uid-2", "", time.Minute, now)
	m.SetCooldownScoped("", "", "credential:sk-key", time.Minute, now)

	m.ClearChannelCooldowns("Messages", "uid-2")
	m.ClearCredentialCooldown("credential:sk-key")

	if in, _ := channel.InCooldown(now); in {
		t.Fatal("channel cooldown was not cleared")
	}
	if in, _ := m.Get("Messages", "uid-2").InCooldown(now); in {
		t.Fatal("channel-level cooldown was not cleared")
	}
	if in, _ := credential.InCooldown(now); in {
		t.Fatal("credential cooldown was not cleared")
	}
}

func TestManager_Remove(t *testing.T) {
	m := NewManager()
	m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	m.Remove("messages", "uid-0")
	if m.Get("messages", "uid-0") != nil {
		t.Fatal("expected nil after remove")
	}
}

func TestManager_UpdateAll(t *testing.T) {
	m := NewManager()
	m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	m.GetOrCreate("chat", "uid-1", Config{RPM: 30})

	m.UpdateAll(func(apiType, channelUID string) (Config, bool) {
		if apiType == "messages" {
			return Config{RPM: 120}, true
		}
		return Config{}, false
	})

	l0 := m.Get("messages", "uid-0")
	if l0 == nil {
		t.Fatal("messages limiter disappeared")
	}
	if s := l0.Status(time.Now()); s.MaxRequests != 120 {
		t.Fatalf("messages maxRequests = %v, want 120", s.MaxRequests)
	}

	// chat unchanged
	l1 := m.Get("chat", "uid-1")
	if l1 == nil {
		t.Fatal("chat limiter disappeared")
	}
	if s := l1.Status(time.Now()); s.MaxRequests != 30 {
		t.Fatalf("chat maxRequests = %v, want 30", s.MaxRequests)
	}
}

func TestManager_GetStatus(t *testing.T) {
	m := NewManager()
	m.GetOrCreate("messages", "uid-0", Config{RPM: 60, MaxConcurrent: 5})
	m.GetOrCreate("chat", "uid-1", Config{RPM: 30})

	statuses := m.GetStatus(time.Now())
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}
}

func TestManager_DifferentChannelTypes(t *testing.T) {
	m := NewManager()

	kinds := []struct {
		apiType    string
		channelUID string
	}{
		{"messages", "uid-0"},
		{"chat", "uid-0"},
		{"responses", "uid-0"},
		{"gemini", "uid-0"},
		{"images", "uid-0"},
	}

	for _, k := range kinds {
		m.GetOrCreate(k.apiType, k.channelUID, Config{RPM: 60})
	}

	for _, k := range kinds {
		if m.Get(k.apiType, k.channelUID) == nil {
			t.Fatalf("missing limiter for %s[%s]", k.apiType, k.channelUID)
		}
	}
}

func TestManager_MultipleChannelsSameType(t *testing.T) {
	m := NewManager()
	m.GetOrCreate("messages", "uid-0", Config{RPM: 60})
	m.GetOrCreate("messages", "uid-1", Config{RPM: 120})
	m.GetOrCreate("messages", "uid-2", Config{RPM: 30})

	if m.Get("messages", "uid-0") == m.Get("messages", "uid-1") {
		t.Fatal("different channel UIDs should have different limiters")
	}
}

// TestManager_UpdateAllAppliesToScopedLimiters 验证 UpdateAll 也会更新 scoped limiter（key/quota 级），
// 而不是只更新 channel 级 limiter。
func TestManager_UpdateAllAppliesToScopedLimiters(t *testing.T) {
	m := NewManager()
	// 创建 channel 级
	m.GetOrCreate("messages", "uid-0", Config{RPM: 10})
	// 创建 scoped 级
	m.GetOrCreateScoped("messages", "uid-0", "key:abc", Config{RPM: 20})
	m.GetOrCreateScoped("messages", "uid-0", "quota:groupA", Config{RPM: 30})

	// fetch 返回新的 RPM
	m.UpdateAll(func(apiType, channelUID string) (Config, bool) {
		if apiType == "messages" && channelUID == "uid-0" {
			return Config{RPM: 99}, true
		}
		return Config{}, false
	})

	now := time.Now()
	// 检查 channel 级
	if got := m.Get("messages", "uid-0").Status(now).MaxRequests; got != 99 {
		t.Errorf("channel-level MaxRequests = %d, want 99", got)
	}
	// 检查 scoped 级
	if got := m.GetScoped("messages", "uid-0", "key:abc").Status(now).MaxRequests; got != 99 {
		t.Errorf("scoped key MaxRequests = %d, want 99", got)
	}
	if got := m.GetScoped("messages", "uid-0", "quota:groupA").Status(now).MaxRequests; got != 99 {
		t.Errorf("scoped quota MaxRequests = %d, want 99", got)
	}
}

// TestManager_RemoveCleansUpScopedLimiters 验证 Remove 同时清理同 channel 下所有 scoped limiter。
func TestManager_RemoveCleansUpScopedLimiters(t *testing.T) {
	m := NewManager()
	m.GetOrCreate("messages", "uid-0", Config{RPM: 10})
	m.GetOrCreateScoped("messages", "uid-0", "key:abc", Config{RPM: 20})
	m.GetOrCreateScoped("messages", "uid-0", "quota:groupA", Config{RPM: 30})
	// 同 type 但不同 UID 应保留
	m.GetOrCreate("messages", "uid-1", Config{RPM: 40})
	m.GetOrCreateScoped("messages", "uid-1", "key:def", Config{RPM: 50})

	m.Remove("messages", "uid-0")

	// channel 0 的 channel 级和 scoped 级应全部删除
	if m.Get("messages", "uid-0") != nil {
		t.Error("channel-level limiter not removed")
	}
	if m.GetScoped("messages", "uid-0", "key:abc") != nil {
		t.Error("scoped key limiter not removed")
	}
	if m.GetScoped("messages", "uid-0", "quota:groupA") != nil {
		t.Error("scoped quota limiter not removed")
	}
	// channel 1 不应受影响
	if m.Get("messages", "uid-1") == nil {
		t.Error("messages:1 channel-level limiter unexpectedly removed")
	}
	if m.GetScoped("messages", "uid-1", "key:def") == nil {
		t.Error("messages:1 scoped limiter unexpectedly removed")
	}
}

func takePermit(t *testing.T, l *ChannelLimiter) func() {
	t.Helper()
	release, err := l.Acquire(context.Background(), 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func checkPermits(t *testing.T, l *ChannelLimiter, active, limit int) {
	t.Helper()
	s := l.Status(time.Now())
	if s.ActiveRequests != active || s.MaxConcurrent != limit {
		t.Fatalf("active/limit = %d/%d, want %d/%d", s.ActiveRequests, s.MaxConcurrent, active, limit)
	}
}

func TestManager_ConcurrencyReloadWakesWaiters(t *testing.T) {
	for _, tc := range []struct {
		name          string
		limit, queued int
	}{{"1_to_0", 0, 3}, {"1_to_2", 2, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager()
				defer m.Stop()
				l := m.GetOrCreate("Messages", "uid-0", Config{MaxConcurrent: 1})
				old := takePermit(t, l)
				acquired := make(chan func(), tc.queued)
				for range tc.queued {
					go func() {
						release, err := l.Acquire(context.Background(), time.Minute, time.Now())
						if err != nil {
							t.Errorf("waiting acquire: %v", err)
							return
						}
						acquired <- release
					}()
				}
				synctest.Wait()
				m.GetOrCreate("Messages", "uid-0", Config{MaxConcurrent: 1})
				synctest.Wait()
				if len(acquired) != 0 {
					t.Fatal("unchanged limit admitted a waiter")
				}
				m.GetOrCreate("Messages", "uid-0", Config{MaxConcurrent: tc.limit})
				synctest.Wait()
				if len(acquired) != tc.queued {
					t.Fatalf("reload admitted %d waiters, want %d", len(acquired), tc.queued)
				}
				checkPermits(t, l, 1+tc.queued, tc.limit)
				old()
				old()
				checkPermits(t, l, tc.queued, tc.limit)
				for range tc.queued {
					release := <-acquired
					release()
				}
				checkPermits(t, l, 0, tc.limit)
			})
		})
	}
}

func TestManager_ConcurrencyReloadShrinks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start int
	}{{"2_to_1", 2}, {"0_to_1", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := NewManager()
				defer m.Stop()
				l := m.GetOrCreateScoped("Messages", "uid-0", "key:test", Config{MaxConcurrent: tc.start})
				first, second := takePermit(t, l), takePermit(t, l)
				m.GetOrCreateScoped("Messages", "uid-0", "key:test", Config{MaxConcurrent: 1})
				checkPermits(t, l, 2, 1)

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				canceled := make(chan error, 1)
				go func() {
					release, err := l.Acquire(ctx, time.Minute, time.Now())
					release() // 失败路径同样允许调用 release
					canceled <- err
				}()
				synctest.Wait()
				cancel()
				if err := <-canceled; err != context.Canceled {
					t.Fatalf("waiting acquire: got %v, want context.Canceled", err)
				}
				checkPermits(t, l, 2, 1)
				granted := make(chan func(), 1)
				go func() {
					release, err := l.Acquire(context.Background(), time.Minute, time.Now())
					if err != nil {
						t.Errorf("waiting across shrink: %v", err)
					}
					granted <- release
				}()
				synctest.Wait()
				first()
				if _, err := l.Acquire(context.Background(), time.Second, time.Now()); err != ErrAcquireBusy {
					t.Fatalf("at reduced limit: got %v, want ErrAcquireBusy", err)
				}
				if len(granted) != 0 {
					t.Fatal("waiter admitted while the last old request still held the only slot")
				}
				second()
				release := <-granted
				checkPermits(t, l, 1, 1)
				release()
				checkPermits(t, l, 0, 1)
			})
		})
	}
}

func TestManager_ConcurrencyReloadPreservesRPMAndCooldown(t *testing.T) {
	m := NewManager()
	defer m.Stop()
	now := time.Now()
	cfg := Config{RPM: 2, WindowSeconds: 60, MaxConcurrent: 1, AutoFromHeaders: true}
	l := m.GetOrCreateScoped("Messages", "uid-0", "key:test", cfg)
	old, err := l.Acquire(context.Background(), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	l.ApplyUpstreamHints(http.Header{"Retry-After": {"15"}}, http.StatusTooManyRequests, now)
	cfg.MaxConcurrent = 2
	m.GetOrCreateScoped("Messages", "uid-0", "key:test", cfg)
	old()
	if _, err := l.Acquire(context.Background(), 0, now); err != ErrInCooldown {
		t.Fatalf("during cooldown: got %v, want ErrInCooldown", err)
	}
	s := l.Status(now)
	if s.WindowSize != 1 || !s.CooldownUntil.Equal(now.Add(15*time.Second)) {
		t.Fatalf("unexpected state after reload: %+v", s)
	}
	later := now.Add(16 * time.Second)
	release, err := l.Acquire(context.Background(), 0, later)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := l.Acquire(context.Background(), 0, later); err != ErrWindowFull {
		t.Fatalf("exhausted RPM: got %v, want ErrWindowFull", err)
	}
}

func TestManager_ConcurrencyReloadDuringRequests(t *testing.T) {
	m := NewManager()
	defer m.Stop()
	l := m.GetOrCreate("Messages", "uid-0", Config{MaxConcurrent: 2})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				release, err := l.Acquire(context.Background(), 0, time.Now())
				if err != nil && err != ErrAcquireBusy {
					t.Errorf("acquire: %v", err)
					return
				}
				release()
				release()
			}
		})
	}
	for i := range 100 {
		m.GetOrCreate("Messages", "uid-0", Config{MaxConcurrent: i % 3})
	}
	wg.Wait()
	checkPermits(t, l, 0, 0)
}

func TestManagerCleanupPreservesLongRunningPermits(t *testing.T) {
	m := NewManager()
	defer m.Stop()
	const uid = "long-running"
	l := m.GetOrCreateScoped("Chat", uid, "key:test", Config{MaxConcurrent: 1})
	release := takePermit(t, l)
	l.mu.Lock()
	l.lastActivity = time.Now().Add(-72 * time.Hour)
	l.mu.Unlock()
	m.removeStaleLimiters()
	if got := m.GetScoped("Chat", uid, "key:test"); got != l {
		t.Fatal("cleanup detached the occupied limiter")
	}
	release()
	l.mu.Lock()
	l.lastActivity = time.Now().Add(-72 * time.Hour)
	l.mu.Unlock()
	m.removeStaleLimiters()
	if m.GetScoped("Chat", uid, "key:test") != nil {
		t.Fatal("unused limiter was retained")
	}
}
