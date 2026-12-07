package transitions

import (
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
)

// HalfOpenRestoredKeys 按已提交的恢复结果更新各地址的熔断状态。
// 只有熔断状态为 open 的 Key 才转 half-open 等待探针验证；
// closed 或没有熔断记录的 Key 保持原状，避免恢复后只有一个探测请求能先通过。
func HalfOpenRestoredKeys(manager *metrics.MetricsManager, recovery config.ScheduledKeyRecovery, serviceType string) {
	for _, key := range recovery.RestoredKeys {
		for _, baseURL := range recovery.BaseURLs {
			manager.MoveKeyToHalfOpenIfOpen(baseURL, key, serviceType)
		}
	}
}
