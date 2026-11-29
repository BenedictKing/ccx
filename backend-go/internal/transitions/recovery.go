package transitions

import (
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
)

// HalfOpenRestoredKeys 按已提交的恢复结果更新各地址的熔断状态。
func HalfOpenRestoredKeys(manager *metrics.MetricsManager, recovery config.ScheduledKeyRecovery, serviceType string) {
	for _, key := range recovery.RestoredKeys {
		for _, baseURL := range recovery.BaseURLs {
			manager.MoveKeyToHalfOpen(baseURL, key, serviceType)
		}
	}
}
