package main

import (
	"log"
	"time"

	"github.com/BenedictKing/ccx/internal/scheduler"
)

type keyRecoveryFunc func(time.Time) ([]scheduler.ScheduledRecoveryResult, error)

// startScheduledRecoveryLoop 启动 UTC 槽位恢复；recoverDue（可选）在每次唤醒（启动及每分钟）时
// 恢复已到上游重置时间的周期用量上限 Key，不读写槽位检查点。
func startScheduledRecoveryLoop(statePath string, recoverKeys keyRecoveryFunc, recoverDue keyRecoveryFunc) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		fallback := time.NewTicker(time.Minute)
		defer fallback.Stop()
		runScheduledRecoveryLoop(stop, fallback.C, statePath, recoverKeys, recoverDue)
	}()
	return func() {
		close(stop)
		<-done
	}
}

func runScheduledRecoveryLoop(stop <-chan struct{}, fallback <-chan time.Time, statePath string, recoverKeys keyRecoveryFunc, recoverDue keyRecoveryFunc) {
	lastCheck, err := loadScheduledRecoveryLastCheck(statePath)
	if err != nil {
		log.Printf("[Scheduler-Recovery] 警告: 读取恢复检查时间失败: %v", err)
		lastCheck = time.Time{}
	}
	check := func(now time.Time) {
		if recoverDue != nil {
			if results, err := recoverDue(now); err != nil {
				log.Printf("[Scheduler-Recovery] 警告: 用量上限到点恢复失败，下一分钟重试: %v", err)
			} else if len(results) > 0 {
				logRecoveryResults("用量上限到点恢复", results)
			}
		}
		if !now.After(lastCheck) {
			return
		}
		// 首次启动只建立检查点，之后只扫描 (lastCheck, now] 中最近的槽位。
		if slot, due := scheduler.MissedScheduledRecoveryTimeUTC(lastCheck, now); !lastCheck.IsZero() && due {
			log.Printf("[Scheduler-Recovery] 检查 UTC 恢复槽位 %s", slot.Format(time.RFC3339))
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

	for {
		select {
		case <-stop:
			return
		default:
		}
		// 定时器只负责唤醒，排队的分钟 tick 可能早于已提交的检查点。
		check(time.Now().UTC())
		next := scheduler.NextScheduledRecoveryTimeUTC(time.Now())
		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
		case <-fallback:
			timer.Stop()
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
	logRecoveryResults("UTC 自动恢复", results)
}

func logRecoveryResults(label string, results []scheduler.ScheduledRecoveryResult) {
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
	log.Printf("[Scheduler-Recovery] %s完成：恢复 %d 个 key，%d 个 (key,模型) 组合，激活 %d 个渠道", label, restoredKeys, restoredKeyModels, activatedChannels)
}
