package ratelimit

import (
	"container/list"
	"context"
	"fmt"
	"sync"
	"time"
)

// ChannelLimiter 是单个渠道的限速器，使用滑动窗口算法。
// 零值表示不限速（所有字段为 0 时 Acquire 立即成功）。
type ChannelLimiter struct {
	mu sync.Mutex

	// --- 滑动窗口 ---
	// window 是时间窗口大小（默认60秒=1分钟）
	// maxRequests 是窗口内允许的最大请求数（RPM）
	// timestamps 记录最近的请求时间戳
	window      time.Duration
	maxRequests int
	timestamps  []time.Time

	// 并发上限可热更新，已发出的许可始终计入本 limiter。
	maxConcurrent  int // 0 表示不限并发
	activeRequests int
	waiters        list.List // FIFO 等待队列，元素为获得许可时关闭的 chan struct{}

	// --- 动态 cooldown ---
	// cooldownUntil 非零且在当前时间之后时，acquire 直接快速失败。
	cooldownUntil time.Time

	lastActivity time.Time
}

// Config 是 ChannelLimiter 的创建/更新配置。
type Config struct {
	// RPM 是每分钟请求数上限。0=不限。
	RPM int
	// WindowSeconds 是滑动窗口时长（秒）。0=默认60秒。
	WindowSeconds int
	// Burst 已废弃，保留字段仅为兼容性，不再使用。
	Burst int
	// MaxConcurrent 是最大并发上游请求数。0=不限。
	MaxConcurrent int
	// AutoFromHeaders 是否自动从上游响应头解析限流信息。默认 false。
	AutoFromHeaders bool
}

// errors
var (
	ErrInCooldown  = fmt.Errorf("rate limited: channel is in cooldown")
	ErrAcquireBusy = fmt.Errorf("rate limited: max concurrent requests reached")
	ErrWindowFull  = fmt.Errorf("rate limited: sliding window full")
)

// NewChannelLimiter 创建一个新的 ChannelLimiter。
func NewChannelLimiter(cfg Config, now time.Time) *ChannelLimiter {
	l := &ChannelLimiter{
		timestamps:   make([]time.Time, 0),
		lastActivity: now,
	}
	l.applyConfig(cfg)
	return l
}

// applyConfig 将配置应用到 limiter。
func (l *ChannelLimiter) applyConfig(cfg Config) {
	if cfg.RPM > 0 {
		l.maxRequests = cfg.RPM
		if cfg.WindowSeconds > 0 {
			l.window = time.Duration(cfg.WindowSeconds) * time.Second
		} else {
			l.window = 60 * time.Second // 默认1分钟
		}
	} else {
		l.maxRequests = 0
		l.window = 0
	}

	l.maxConcurrent = max(0, cfg.MaxConcurrent)
	l.grantWaitersLocked()
}

// UpdateConfig 热更新上限，保留在途请求、RPM 窗口和 cooldown。
func (l *ChannelLimiter) UpdateConfig(cfg Config) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.configMatchesLocked(cfg) {
		return
	}
	l.applyConfig(cfg)
}

// configMatchesLocked 在持有 l.mu 时判断 cfg 是否已与 limiter 当前生效配置一致。
func (l *ChannelLimiter) configMatchesLocked(cfg Config) bool {
	// RPM / window
	if cfg.RPM > 0 {
		if l.maxRequests != cfg.RPM {
			return false
		}
		wantWindow := time.Duration(cfg.WindowSeconds) * time.Second
		if cfg.WindowSeconds <= 0 {
			wantWindow = 60 * time.Second
		}
		if l.window != wantWindow {
			return false
		}
	} else {
		if l.maxRequests != 0 || l.window != 0 {
			return false
		}
	}
	return l.maxConcurrent == max(0, cfg.MaxConcurrent)
}

// InCooldown 返回当前是否处于动态 cooldown 期。
func (l *ChannelLimiter) InCooldown(now time.Time) (bool, time.Time) {
	if l == nil {
		return false, time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cooldownUntil.IsZero() || !now.Before(l.cooldownUntil) {
		return false, time.Time{}
	}
	return true, l.cooldownUntil
}

// SetCooldown 将渠道置入短期冷却；如果已有更晚的冷却截止时间，则保持原值。
func (l *ChannelLimiter) SetCooldown(until time.Time) {
	if l == nil || until.IsZero() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if until.After(l.cooldownUntil) {
		l.cooldownUntil = until
	}
	l.lastActivity = time.Now()
}

// ClearCooldown 立即清除动态冷却，但保留 RPM 窗口、并发上限和在途请求。
func (l *ChannelLimiter) ClearCooldown() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cooldownUntil = time.Time{}
	l.lastActivity = time.Now()
}

// LastActivity 返回最后一次使用该限速器的时间。
func (l *ChannelLimiter) LastActivity() time.Time {
	if l == nil {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastActivity
}

// 在 manager 读锁下登记引用，防止清理与取得许可之间拆出第二个限速器。
func (l *ChannelLimiter) touch() *ChannelLimiter {
	if l != nil {
		l.mu.Lock()
		l.lastActivity = time.Now()
		l.mu.Unlock()
	}
	return l
}

func (l *ChannelLimiter) idleSince(cutoff, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanOldTimestampsLocked(now)
	return l.lastActivity.Before(cutoff) && l.activeRequests == 0 && l.waiters.Len() == 0 &&
		len(l.timestamps) == 0 && !now.Before(l.cooldownUntil)
}

// Acquire 尝试获取一个请求许可。返回 release 函数（必须在请求完成后调用以释放并发信号量）。
// maxWait 是最长排队等待时间；ctx 支持客户端断开取消。
// 返回的 error 可能是 ErrInCooldown / ErrAcquireBusy / ErrWindowFull / context.Canceled。
func (l *ChannelLimiter) Acquire(ctx context.Context, maxWait time.Duration, now time.Time) (release func(), err error) {
	if l == nil {
		return func() {}, nil
	}
	if err := ctx.Err(); err != nil {
		return func() {}, err
	}

	// 1. 检查 cooldown
	if released, ok := l.tryCooldown(now); !ok {
		return released, ErrInCooldown
	}

	// 2. 获取令牌（等待期间不占用并发信号量，避免排队请求挤占并发槽位）
	if err := l.acquireToken(ctx, maxWait, now); err != nil {
		return func() {}, err
	}

	// 3. 获取并发信号量（拿到令牌后才占槽，确保信号量反映真实在途请求数）
	release, err = l.acquireSemaphore(ctx, maxWait)
	if err != nil {
		return func() {}, err
	}

	return release, nil
}

// tryCooldown 检查并返回是否可继续。不可继续时返回一个空 release + false。
func (l *ChannelLimiter) tryCooldown(now time.Time) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.cooldownUntil.IsZero() || !now.Before(l.cooldownUntil) {
		return func() {}, true
	}
	return func() {}, false
}

// acquireSemaphore 在当前上限下取得许可，等待始终使用同一个超时期限。
func (l *ChannelLimiter) acquireSemaphore(ctx context.Context, maxWait time.Duration) (func(), error) {
	l.mu.Lock()
	if l.waiters.Len() == 0 && (l.maxConcurrent == 0 || l.activeRequests < l.maxConcurrent) {
		l.activeRequests++
		l.mu.Unlock()
		return sync.OnceFunc(l.releaseSlot), nil
	}
	if maxWait <= 0 {
		l.mu.Unlock()
		return nil, ErrAcquireBusy
	}
	ready := make(chan struct{})
	waiter := l.waiters.PushBack(ready)
	deadline := time.Now().Add(maxWait)
	timer := time.NewTimer(maxWait)
	l.mu.Unlock()
	defer timer.Stop()

	select {
	case <-ready:
		if ctx.Err() == nil && time.Now().Before(deadline) {
			return sync.OnceFunc(l.releaseSlot), nil
		}
	case <-ctx.Done():
	case <-timer.C:
	}

	l.mu.Lock()
	select {
	case <-ready:
		// 取消或超时与授予并发发生，归还已为本请求预留的名额。
		l.activeRequests--
		l.grantWaitersLocked()
	default:
		l.waiters.Remove(waiter)
	}
	l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrAcquireBusy
}

func (l *ChannelLimiter) releaseSlot() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.activeRequests--
	l.lastActivity = time.Now()
	l.grantWaitersLocked()
}

func (l *ChannelLimiter) grantWaitersLocked() {
	for l.waiters.Len() > 0 && (l.maxConcurrent == 0 || l.activeRequests < l.maxConcurrent) {
		ready := l.waiters.Remove(l.waiters.Front()).(chan struct{})
		l.activeRequests++
		close(ready)
	}
}

// acquireToken 使用滑动窗口检查是否允许请求。需要等待时循环 sleep，支持 ctx/timeout 取消。
func (l *ChannelLimiter) acquireToken(ctx context.Context, maxWait time.Duration, now time.Time) error {
	l.mu.Lock()

	if l.maxRequests <= 0 {
		// 不限速
		l.mu.Unlock()
		return nil
	}

	// 清理过期的时间戳（窗口外）
	l.cleanOldTimestampsLocked(now)

	if len(l.timestamps) < l.maxRequests {
		// 窗口未满，允许请求
		l.timestamps = append(l.timestamps, now)
		l.lastActivity = now
		l.mu.Unlock()
		return nil
	}

	// 窗口已满，计算最早的请求何时过期
	oldest := l.timestamps[0]
	waitDuration := l.window - now.Sub(oldest)
	l.mu.Unlock()

	if waitDuration > maxWait {
		return ErrWindowFull
	}

	// 等待窗口滚动
	deadline := time.After(maxWait)
	ticker := time.NewTicker(waitDuration)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return ErrWindowFull
		case <-ticker.C:
			l.mu.Lock()
			currentNow := time.Now()
			l.cleanOldTimestampsLocked(currentNow)
			if len(l.timestamps) < l.maxRequests {
				l.timestamps = append(l.timestamps, currentNow)
				l.mu.Unlock()
				return nil
			}
			// 还是满的，缩小等待间隔
			if len(l.timestamps) > 0 {
				oldest := l.timestamps[0]
				nextWait := l.window - currentNow.Sub(oldest)
				if nextWait < 10*time.Millisecond {
					nextWait = 10 * time.Millisecond
				}
				ticker.Reset(nextWait)
			}
			l.mu.Unlock()
		}
	}
}

// cleanOldTimestampsLocked 清理窗口外的旧时间戳（需持有锁）。
func (l *ChannelLimiter) cleanOldTimestampsLocked(now time.Time) {
	cutoff := now.Add(-l.window)
	validIdx := 0
	for validIdx < len(l.timestamps) && l.timestamps[validIdx].Before(cutoff) {
		validIdx++
	}
	if validIdx > 0 {
		l.timestamps = l.timestamps[validIdx:]
	}
}

// Status 返回当前 limiter 状态快照（用于调试/日志）。
func (l *ChannelLimiter) Status(now time.Time) LimiterStatus {
	if l == nil {
		return LimiterStatus{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanOldTimestampsLocked(now)

	inCooldown := !l.cooldownUntil.IsZero() && now.Before(l.cooldownUntil)
	l.lastActivity = now
	return LimiterStatus{
		WindowSize:      len(l.timestamps),
		MaxRequests:     l.maxRequests,
		MaxConcurrent:   l.maxConcurrent,
		ActiveRequests:  l.activeRequests,
		InCooldown:      inCooldown,
		CooldownUntil:   l.cooldownUntil,
		AutoFromHeaders: false, // 由 Manager 层设置
	}
}

// LimiterStatus 是 limiter 的只读快照。
type LimiterStatus struct {
	WindowSize     int // 当前窗口内请求数
	MaxRequests    int // 窗口最大请求数（RPM）
	MaxConcurrent  int
	ActiveRequests int
	InCooldown     bool
	CooldownUntil  time.Time

	AutoFromHeaders bool
}

// Utilization 返回当前限速器的最大使用率：请求窗口使用率与并发使用率取较大值。
func (s LimiterStatus) Utilization() float64 {
	utilization := 0.0
	if s.MaxRequests > 0 {
		utilization = float64(s.WindowSize) / float64(s.MaxRequests)
	}
	if s.MaxConcurrent > 0 {
		concurrentUtilization := float64(s.ActiveRequests) / float64(s.MaxConcurrent)
		if concurrentUtilization > utilization {
			utilization = concurrentUtilization
		}
	}
	return utilization
}
