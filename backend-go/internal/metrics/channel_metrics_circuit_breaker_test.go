package metrics

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestMoveKeyToHalfOpenCreatesMetricsAndSwitchesState(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	m.MoveKeyToHalfOpen("https://example.com", "sk-test", "claude")

	if got := m.GetKeyCircuitState("https://example.com", "sk-test", "claude"); got != CircuitStateHalfOpen {
		t.Fatalf("circuit state = %v, want %v", got, CircuitStateHalfOpen)
	}

	metricsKey := GenerateMetricsIdentityKey("https://example.com", "sk-test", "claude")
	m.mu.RLock()
	metrics := m.keyMetrics[metricsKey]
	m.mu.RUnlock()
	if metrics == nil {
		t.Fatal("metrics should be created")
	}
	if metrics.NextRetryAt != nil {
		t.Fatalf("NextRetryAt = %v, want nil", metrics.NextRetryAt)
	}
	if metrics.HalfOpenAt == nil {
		t.Fatal("HalfOpenAt should be set")
	}
}

func TestMoveKeyToHalfOpenKeepsBreakerHistory(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	m.mu.Lock()
	metrics := m.getOrCreateKey("https://example.com", "sk-test", "claude")
	metrics.breakerResults = []bool{false, false, true}
	metrics.BackoffLevel = 2
	nextRetryAt := time.Now().Add(time.Minute)
	metrics.NextRetryAt = &nextRetryAt
	metrics.CircuitState = CircuitStateOpen
	m.mu.Unlock()

	m.MoveKeyToHalfOpen("https://example.com", "sk-test", "claude")

	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(metrics.breakerResults) != 3 {
		t.Fatalf("breakerResults len = %d, want 3", len(metrics.breakerResults))
	}
	if metrics.BackoffLevel != 2 {
		t.Fatalf("BackoffLevel = %d, want 2", metrics.BackoffLevel)
	}
	if metrics.CircuitState != CircuitStateHalfOpen {
		t.Fatalf("CircuitState = %v, want %v", metrics.CircuitState, CircuitStateHalfOpen)
	}
}

// MoveKeyToHalfOpenIfOpen 只切换 open 状态，不新建指标、不改动 closed/half-open。
func TestMoveKeyToHalfOpenIfOpen(t *testing.T) {
	const baseURL, key = "https://example.com", "sk-test"
	tests := []struct {
		name       string
		setup      func(m *MetricsManager)
		wantMoved  bool
		wantState  CircuitState
		wantRecord bool
	}{
		{
			name:       "open 转 half-open",
			setup:      func(m *MetricsManager) { m.RecordFailureWithClass(baseURL, key, "claude", FailureClassOverloaded) },
			wantMoved:  true,
			wantState:  CircuitStateHalfOpen,
			wantRecord: true,
		},
		{
			name:       "closed 保持不变",
			setup:      func(m *MetricsManager) { m.RecordSuccess(baseURL, key, "claude") },
			wantState:  CircuitStateClosed,
			wantRecord: true,
		},
		{
			name:       "half-open 保持不变",
			setup:      func(m *MetricsManager) { m.MoveKeyToHalfOpen(baseURL, key, "claude") },
			wantState:  CircuitStateHalfOpen,
			wantRecord: true,
		},
		{
			name:      "无记录不新建指标",
			setup:     func(m *MetricsManager) {},
			wantState: CircuitStateClosed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewMetricsManager()
			defer m.Stop()
			tt.setup(m)
			if moved := m.MoveKeyToHalfOpenIfOpen(baseURL, key, "claude"); moved != tt.wantMoved {
				t.Fatalf("moved = %v, want %v", moved, tt.wantMoved)
			}
			m.mu.RLock()
			_, exists := m.keyMetrics[GenerateMetricsIdentityKey(baseURL, key, "claude")]
			m.mu.RUnlock()
			if exists != tt.wantRecord {
				t.Fatalf("metrics record exists = %v, want %v", exists, tt.wantRecord)
			}
			if got := m.GetKeyCircuitState(baseURL, key, "claude"); got != tt.wantState {
				t.Fatalf("state = %v, want %v", got, tt.wantState)
			}
		})
	}
}

func TestOverloadedFailureClassOpensCircuitImmediately(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	m.RecordFailureWithClass("https://example.com", "sk-test", "claude", FailureClassOverloaded)

	if got := m.GetKeyCircuitState("https://example.com", "sk-test", "claude"); got != CircuitStateOpen {
		t.Fatalf("circuit state = %v, want %v", got, CircuitStateOpen)
	}

	metricsKey := GenerateMetricsIdentityKey("https://example.com", "sk-test", "claude")
	m.mu.RLock()
	keyMetrics := m.keyMetrics[metricsKey]
	m.mu.RUnlock()
	if keyMetrics == nil {
		t.Fatal("metrics should be created")
	}
	if keyMetrics.NextRetryAt == nil {
		t.Fatal("NextRetryAt should be set")
	}
	if keyMetrics.ConsecutiveFailures != 1 {
		t.Fatalf("ConsecutiveFailures = %d, want 1", keyMetrics.ConsecutiveFailures)
	}
}

func TestQuotaFailureClassDoesNotAffectCircuit(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	m.RecordFailureWithClass("https://example.com", "sk-test", "claude", FailureClassQuota)

	if got := m.GetKeyCircuitState("https://example.com", "sk-test", "claude"); got != CircuitStateClosed {
		t.Fatalf("circuit state = %v, want %v", got, CircuitStateClosed)
	}

	metricsKey := GenerateMetricsIdentityKey("https://example.com", "sk-test", "claude")
	m.mu.RLock()
	keyMetrics := m.keyMetrics[metricsKey]
	m.mu.RUnlock()
	if keyMetrics == nil {
		t.Fatal("metrics should be created")
	}
	if keyMetrics.ConsecutiveFailures != 0 {
		t.Fatalf("ConsecutiveFailures = %d, want 0", keyMetrics.ConsecutiveFailures)
	}
}

func TestToResponseMultiURLCircuitStateUsesChannelAvailability(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	m.MoveKeyToHalfOpen("https://example.com", "sk-recovered", "claude")
	m.RecordSuccess("https://example.com", "sk-active", "claude")

	resp := m.ToResponseMultiURL(0, []string{"https://example.com"}, []string{"sk-active", "sk-recovered"}, "claude", 0)

	if resp.CircuitState != "closed" {
		t.Fatalf("CircuitState = %q, want closed when another active key is healthy", resp.CircuitState)
	}
}

func TestToResponseMultiURLCircuitStateClosedWhenOneBaseURLRecovered(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	baseURLs := []string{"https://primary.example.com", "https://backup.example.com"}
	for _, baseURL := range baseURLs {
		m.MoveKeyToHalfOpen(baseURL, "sk-recovered", "claude")
	}
	m.RecordSuccess("https://primary.example.com", "sk-recovered", "claude")

	resp := m.ToResponseMultiURL(0, baseURLs, []string{"sk-recovered"}, "claude", 0)

	if resp.CircuitState != "closed" {
		t.Fatalf("CircuitState = %q, want closed when any baseURL/key candidate is healthy", resp.CircuitState)
	}
}

func TestCircuitLogsIncludeTransitionFields(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	var buf bytes.Buffer
	origWriter := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origWriter)

	for i := 0; i < 5; i++ {
		m.RecordFailure("https://example.com", "sk-test", "claude")
	}
	m.MoveKeyToHalfOpen("https://example.com", "sk-test", "claude")
	m.RecordSuccess("https://example.com", "sk-test", "claude")

	output := buf.String()
	if !strings.Contains(output, "from=closed") || !strings.Contains(output, "to=open") || !strings.Contains(output, "cause=breaker_threshold") {
		t.Fatalf("open transition fields missing: %q", output)
	}
	if !strings.Contains(output, "from=half_open") || !strings.Contains(output, "to=closed") || !strings.Contains(output, "cause=probe_success") {
		t.Fatalf("probe success transition fields missing: %q", output)
	}
}
