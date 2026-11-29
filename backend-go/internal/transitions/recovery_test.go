package transitions

import (
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
)

func TestHalfOpenRestoredKeys(t *testing.T) {
	manager := metrics.NewMetricsManager()
	defer manager.Stop()
	recovery := config.ScheduledKeyRecovery{
		BaseURLs:          []string{"https://a.example.com", "https://b.example.com"},
		RestoredKeys:      []string{"ready1", "ready2"},
		RestoredKeyModels: []string{"cooling|model"},
	}
	HalfOpenRestoredKeys(manager, recovery, "claude")
	for _, url := range recovery.BaseURLs {
		for _, key := range recovery.RestoredKeys {
			if got := manager.GetKeyCircuitState(url, key, "claude"); got != metrics.CircuitStateHalfOpen {
				t.Errorf("%s/%s state = %v, want half-open", url, key, got)
			}
		}
		if got := manager.GetKeyCircuitState(url, "cooling", "claude"); got != metrics.CircuitStateClosed {
			t.Errorf("model-only recovery changed key state to %v", got)
		}
	}
}
