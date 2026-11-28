package session

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSessionManagerCleanupLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := NewSessionManager(time.Minute, 100, 100000)
		manager.CreateCompactedSession("before-start", nil, 0)
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if _, err := manager.GetSessionByResponseID("before-start"); err != nil {
			t.Fatalf("未启动清理即丢失历史: %v", err)
		}

		stop := manager.StartCleanup()
		defer stop()
		synctest.Wait()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if stats := manager.GetStats(); stats["total_sessions"] != 0 || stats["total_mappings"] != 0 {
			t.Fatalf("清理后仍有过期会话或孤立映射: %v", stats)
		}

		go stop()
		stop()
		manager.CreateCompactedSession("after-stop", nil, 0)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if _, err := manager.GetSessionByResponseID("after-stop"); err != nil {
			t.Fatalf("停止后历史又被定时清理: %v", err)
		}
	})
}
