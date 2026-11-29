package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/ratelimit"
)

func TestRequestRateLimitsRejectStaleSnapshot(t *testing.T) {
	const uid = "same:uid"
	cfg := config.Config{ChatUpstream: []config.UpstreamConfig{{
		ChannelUID: uid, RateLimitMaxConcurrent: 1, APIKeys: []string{"test-key"},
		APIKeyConfigs: []config.APIKeyConfig{{Key: "test-key", RateLimitMaxConcurrent: 2}},
	}}}
	manager := ratelimit.NewManagerWithConfigLookup(func(apiType, uid, scope string) (ratelimit.Config, bool) {
		return currentRateLimitConfig(cfg, apiType, uid, scope)
	})
	defer manager.Stop()
	scope := keypool.LimiterScope("test-key", "")
	stale := ratelimit.Config{MaxConcurrent: 10}
	// 配置已发布，请求可先于异步回调到达。
	channel := manager.ForRequest("Chat", uid, "", stale)
	key := manager.ForRequest("Chat", uid, scope, stale)
	if channel.Status(time.Now()).MaxConcurrent != 1 || key.Status(time.Now()).MaxConcurrent != 2 {
		t.Fatal("cold request used obsolete limits")
	}
	cfg.ChatUpstream[0].RateLimitMaxConcurrent = 3
	cfg.ChatUpstream[0].APIKeyConfigs[0].RateLimitMaxConcurrent = 4
	applyChannelRateLimits(manager, cfg)
	if manager.ForRequest("Chat", uid, "", stale) != channel || manager.ForRequest("Chat", uid, scope, stale) != key {
		t.Fatal("reload replaced an existing permit pool")
	}
	if channel.Status(time.Now()).MaxConcurrent != 3 || key.Status(time.Now()).MaxConcurrent != 4 {
		t.Fatal("in-flight request rolled back new limits")
	}
}

func TestRateLimitConfigReloadUsesChannelUID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := ratelimit.NewManager()
		defer manager.Stop()
		const protocol = "Messages"
		a := config.UpstreamConfig{ChannelUID: "a", APIKeys: []string{"shared"}}
		b := config.UpstreamConfig{ChannelUID: "b", APIKeys: []string{"shared"}, RateLimitMaxConcurrent: 1}
		b.APIKeyConfigs = []config.APIKeyConfig{{Key: "shared", RateLimitMaxConcurrent: 1}}
		scope := keypool.LimiterScope("shared", "")
		applyChannelRateLimits(manager, config.Config{Upstream: []config.UpstreamConfig{a, b}})
		acquire := func(l *ratelimit.ChannelLimiter) func() {
			t.Helper()
			release, err := l.Acquire(t.Context(), 0, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return release
		}
		old := manager.Get(protocol, a.ChannelUID)
		releaseA := acquire(old)
		keyA := manager.GetOrCreateScoped(protocol, a.ChannelUID, scope, ratelimit.Config{})
		releaseKeyA := acquire(keyA)
		// 移除持有不限并发许可的 A。B 的首个渠道许可和同名 Key 许可均可立即取得。
		applyChannelRateLimits(manager, config.Config{Upstream: []config.UpstreamConfig{b}})
		channelB := manager.ForRequest(protocol, b.ChannelUID, "", ratelimit.Config{})
		keyB := manager.GetOrCreateScoped(protocol, b.ChannelUID, scope, ratelimit.Config{MaxConcurrent: 1})
		releaseB, releaseKeyB := acquire(channelB), acquire(keyB)
		// A 的迟到释放、冷却，以及旧配置快照的查询，不得影响 B。
		releaseA()
		releaseKeyA()
		old.SetCooldown(time.Now().Add(time.Minute))
		keyA.SetCooldown(time.Now().Add(time.Minute))
		for _, l := range []*ratelimit.ChannelLimiter{channelB, keyB} {
			if s := l.Status(time.Now()); s.InCooldown || s.ActiveRequests != 1 || s.MaxConcurrent != 1 {
				t.Fatalf("B inherited A state or lost its own permit: %+v", s)
			}
		}

		granted := make(chan func(), 2)
		for _, l := range []*ratelimit.ChannelLimiter{channelB, keyB} {
			go func() {
				release, err := l.Acquire(t.Context(), time.Minute, time.Now())
				if err != nil {
					t.Errorf("waiter after B moved: %v", err)
				}
				granted <- release
			}()
		}
		synctest.Wait()
		b.RateLimitMaxConcurrent = 2
		b.APIKeyConfigs[0].RateLimitMaxConcurrent = 2
		applyChannelRateLimits(manager, config.Config{Upstream: []config.UpstreamConfig{a, b}})
		for range 2 {
			(<-granted)()
		}
		releaseB()
		releaseKeyB()
		for _, l := range []*ratelimit.ChannelLimiter{channelB, keyB} {
			if s := l.Status(time.Now()); s.ActiveRequests != 0 || s.MaxConcurrent != 2 {
				t.Fatalf("B lost limit or leaked permit after moving: %+v", s)
			}
		}
	})
}
