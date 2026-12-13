package siteaccess

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

// MinReconcileInterval 定期对账的频率硬下限，防止过于频繁地打点上游管理面。
const MinReconcileInterval = 30 * time.Minute

// DefaultReconcileInterval 是后台定时对账与账号状态 API 共用的周期。
const DefaultReconcileInterval = time.Hour

// StartReconcileScheduler 启动定期对账：间隔低于硬下限时收敛到下限。
// 返回幂等停止函数，该函数取消并等待对账循环退出。对账同步状态和倍率；
// 仅在账号已显式启用 AutoSyncGroups 时创建符合原策略的新分组 Key。
func StartReconcileScheduler(ctx context.Context, store *AccountStore, cfgManager *config.ConfigManager, adapter *NewApiAdapter, interval time.Duration) func() {
	if interval < MinReconcileInterval {
		interval = MinReconcileInterval
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		reconcileLoop(ctx, store, cfgManager, adapter, interval)
	}()
	return sync.OnceFunc(func() {
		cancel()
		<-done
	})
}

func reconcileLoop(ctx context.Context, store *AccountStore, cfgManager *config.ConfigManager, adapter *NewApiAdapter, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tickCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			results, err := ReconcileAll(tickCtx, store, cfgManager, adapter)
			cancel()
			if err != nil {
				log.Printf("[SiteAccess-Reconcile] 定期对账失败: %v", err)
				continue
			}
			for uid, actions := range results {
				for _, action := range actions {
					log.Printf("[SiteAccess-Reconcile] 账号 %s: %s/%s %s %s", uid, action.Protocol, action.Group, action.Action, action.Detail)
				}
			}
		}
	}
}
