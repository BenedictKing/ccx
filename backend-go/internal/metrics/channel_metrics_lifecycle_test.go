package metrics

import "testing"

func TestMetricsManagerStopWaitsAndIsIdempotent(t *testing.T) {
	manager := NewMetricsManager()
	manager.Stop()
	manager.Stop()

	select {
	case <-manager.cleanupDone:
	default:
		t.Fatal("Stop returned before the cleanup goroutine exited")
	}
}
