package transitions

import (
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
)

// openKeyCircuit 通过连续可重试失败把 Key 推到 open 熔断状态。
func openKeyCircuit(t *testing.T, manager *metrics.MetricsManager, baseURL, key string) {
	t.Helper()
	for i := 0; i < 5; i++ {
		manager.RecordFailure(baseURL, key, "claude")
	}
	if got := manager.GetKeyCircuitState(baseURL, key, "claude"); got != metrics.CircuitStateOpen {
		t.Fatalf("precondition %s/%s state = %v, want open", baseURL, key, got)
	}
}

func TestHalfOpenRestoredKeys(t *testing.T) {
	baseURLs := []string{"https://a.example.com", "https://b.example.com"}

	tests := []struct {
		name  string
		setup func(t *testing.T, manager *metrics.MetricsManager, baseURL, key string)
		want  metrics.CircuitState
	}{
		{
			name:  "open 的 Key 转 half-open",
			setup: openKeyCircuit,
			want:  metrics.CircuitStateHalfOpen,
		},
		{
			name: "closed 的 Key 保持 closed",
			setup: func(t *testing.T, manager *metrics.MetricsManager, baseURL, key string) {
				manager.RecordSuccess(baseURL, key, "claude")
			},
			want: metrics.CircuitStateClosed,
		},
		{
			name:  "无熔断记录的 Key 保持 closed",
			setup: func(t *testing.T, manager *metrics.MetricsManager, baseURL, key string) {},
			want:  metrics.CircuitStateClosed,
		},
		{
			name: "已在 half-open 的 Key 不重置探测状态",
			setup: func(t *testing.T, manager *metrics.MetricsManager, baseURL, key string) {
				manager.MoveKeyToHalfOpen(baseURL, key, "claude")
			},
			want: metrics.CircuitStateHalfOpen,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := metrics.NewMetricsManager()
			defer manager.Stop()
			for _, url := range baseURLs {
				tt.setup(t, manager, url, "restored")
			}
			recovery := config.ScheduledKeyRecovery{
				BaseURLs:          baseURLs,
				RestoredKeys:      []string{"restored"},
				RestoredKeyModels: []string{"cooling|model"},
			}
			HalfOpenRestoredKeys(manager, recovery, "claude")
			for _, url := range baseURLs {
				if got := manager.GetKeyCircuitState(url, "restored", "claude"); got != tt.want {
					t.Errorf("%s state = %v, want %v", url, got, tt.want)
				}
				if got := manager.GetKeyCircuitState(url, "cooling", "claude"); got != metrics.CircuitStateClosed {
					t.Errorf("model-only recovery changed key state to %v", got)
				}
			}
		})
	}
}

// 混合场景：同一次恢复中 open 与 closed 的 Key 分别处理，closed Key 不会被拖进 half-open。
func TestHalfOpenRestoredKeysOnlyMovesOpenKeys(t *testing.T) {
	manager := metrics.NewMetricsManager()
	defer manager.Stop()
	const baseURL = "https://a.example.com"
	openKeyCircuit(t, manager, baseURL, "was-open")
	manager.RecordSuccess(baseURL, "was-closed", "claude")

	HalfOpenRestoredKeys(manager, config.ScheduledKeyRecovery{
		BaseURLs:     []string{baseURL},
		RestoredKeys: []string{"was-open", "was-closed"},
	}, "claude")

	if got := manager.GetKeyCircuitState(baseURL, "was-open", "claude"); got != metrics.CircuitStateHalfOpen {
		t.Fatalf("open key state = %v, want half-open", got)
	}
	if got := manager.GetKeyCircuitState(baseURL, "was-closed", "claude"); got != metrics.CircuitStateClosed {
		t.Fatalf("closed key state = %v, want closed", got)
	}
	// closed Key 不受探针资格限制：half-open 才会只放行一个探针。
	if manager.TryAcquireProbe(baseURL, "was-closed", "claude") {
		t.Fatal("closed key should not be in probe mode")
	}
}
