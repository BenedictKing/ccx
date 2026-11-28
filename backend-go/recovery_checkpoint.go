package main

import (
	"log"
	"time"

	"github.com/BenedictKing/ccx/internal/scheduler"
)

// runScheduledRecoveryLoop 由主服务启动和停止，检查点记录最近成功检查的时刻。
func runScheduledRecoveryLoop(stop <-chan struct{}, statePath string, recoverKeys func(time.Time) ([]scheduler.ScheduledRecoveryResult, error)) {
	lastCheck, err := loadScheduledRecoveryLastCheck(statePath)
	if err != nil {
		log.Printf("[Scheduler-Recovery] 警告: 读取恢复检查时间失败: %v", err)
		lastCheck = time.Time{}
	}
	check := func(now, slot time.Time) {
		// 首次启动只建立检查点。启动补跑、分钟检查和延迟的定时器都取最近错过的槽位。
		if !lastCheck.IsZero() && (slot.IsZero() || now.After(slot.Add(time.Second))) {
			if missed, ok := scheduler.MissedScheduledRecoveryTimeUTC(lastCheck, now); ok {
				slot = missed
				log.Printf("[Scheduler-Recovery] 检测到错过 UTC 恢复槽位 %s，立即补跑", missed.Format(time.RFC3339))
			}
		}
		if !slot.IsZero() {
			results, err := recoverKeys(slot)
			if err != nil {
				log.Printf("[Scheduler-Recovery] 警告: 自动恢复执行失败: %v", err)
				log.Printf("[Scheduler-Recovery] 警告: 本轮恢复失败，保留检查点 %s 以便后续重试", lastCheck.Format(time.RFC3339))
				return
			}
			logScheduledRecoveryResults(results)
		}
		lastCheck = now
		if err := saveScheduledRecoveryLastCheck(statePath, now); err != nil {
			log.Printf("[Scheduler-Recovery] 警告: 持久化恢复检查时间失败: %v", err)
		}
	}

	check(time.Now().UTC(), time.Time{})
	fallback := time.NewTicker(time.Minute)
	defer fallback.Stop()
	for {
		next := scheduler.NextScheduledRecoveryTimeUTC(time.Now())
		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
			check(time.Now().UTC(), next)
		case tick := <-fallback.C:
			timer.Stop()
			check(tick.UTC(), time.Time{})
		case <-stop:
			timer.Stop()
			return
		}
	}
}

func logScheduledRecoveryResults(results []scheduler.ScheduledRecoveryResult) {
	if len(results) == 0 {
		log.Printf("[Scheduler-Recovery] UTC 自动恢复完成，本轮无可恢复 key")
		return
	}
	restoredKeys := 0
	restoredKeyModels := 0
	activatedChannels := 0
	for _, result := range results {
		restoredKeys += len(result.RestoredKeys)
		restoredKeyModels += len(result.RestoredKeyModels)
		if result.ActivatedChannel {
			activatedChannels++
		}
	}
	log.Printf("[Scheduler-Recovery] UTC 自动恢复完成：恢复 %d 个 key，%d 个 (key,模型) 组合，激活 %d 个渠道", restoredKeys, restoredKeyModels, activatedChannels)
}
