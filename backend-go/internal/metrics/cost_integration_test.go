package metrics

import (
	"math"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

// TestGetGlobalHistoricalStatsWithTokens_ComputesCostUSD 验证全局统计会按模型价格
// 把 token 折算为 USD 成本，并汇总到 summary。
func TestGetGlobalHistoricalStatsWithTokens_ComputesCostUSD(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	baseURL := "https://example.com"
	apiKey := "sk-test"
	now := time.Now()

	// kimi-k2.7-code: input miss 6.5, output 27 (CNY per 1M)
	m.mu.Lock()
	metrics := m.getOrCreateKey(baseURL, apiKey, "openai")
	metrics.requestHistory = append(metrics.requestHistory, RequestRecord{
		Timestamp:    now.Add(-2 * time.Minute),
		Success:      true,
		Model:        "kimi-k2.7-code",
		InputTokens:  1_000_000,
		OutputTokens: 1_000_000,
	})
	m.mu.Unlock()

	result := m.GetGlobalHistoricalStatsWithTokens(time.Hour, 5*time.Minute)

	if result.Summary.TotalCostUSD <= 0 {
		t.Fatalf("expected positive totalCostUSD, got %v", result.Summary.TotalCostUSD)
	}
	// 1M input @ ¥6.5 + 1M output @ ¥27，再按默认汇率折算为 USD。
	expectedCost := (6.5 + 27) / config.DefaultUSDToCNYRate
	if math.Abs(result.Summary.TotalCostUSD-expectedCost) > 0.01 {
		t.Fatalf("expected ~%v USD, got %v", expectedCost, result.Summary.TotalCostUSD)
	}

	points, ok := result.ModelDataPoints["kimi-k2.7-code"]
	if !ok || len(points) == 0 {
		t.Fatalf("expected model data points for kimi-k2.7-code")
	}
	var modelCost float64
	for _, p := range points {
		modelCost += p.CostUSD
	}
	if math.Abs(modelCost-expectedCost) > 0.01 {
		t.Fatalf("expected model cost ~%v USD, got %v", expectedCost, modelCost)
	}

	// 全局点成本之和应等于 summary
	var pointCost float64
	for _, dp := range result.DataPoints {
		pointCost += dp.CostUSD
	}
	if math.Abs(pointCost-result.Summary.TotalCostUSD) > 0.0001 {
		t.Fatalf("dataPoints cost %v != summary %v", pointCost, result.Summary.TotalCostUSD)
	}
}

func TestGlobalHistoryUsesMetricIdentityForCustomPrices(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()
	prices := map[string]float64{}
	now := time.Now().Add(-2 * time.Minute)
	m.mu.Lock()
	for _, tc := range []struct {
		url   string
		key   string
		price float64
	}{{"https://one.example", "sk-one", 1}, {"https://two.example", "sk-two", 3}} {
		km := m.getOrCreateKey(tc.url, tc.key, "openai")
		km.requestHistory = append(km.requestHistory, RequestRecord{
			Timestamp: now, Success: true, Model: "private-model", InputTokens: 1_000_000,
		})
		prices[km.MetricsKey] = tc.price
	}
	m.mu.Unlock()
	result := m.GetGlobalHistoricalStatsWithTokens(time.Hour, 5*time.Minute, func(key string, record RequestRecord) float64 {
		return prices[key] * float64(record.InputTokens) / 1_000_000
	})
	if result.Summary.TotalCostUSD != 4 || result.ModelDataPoints["private-model"] == nil {
		t.Fatalf("custom prices were not accumulated per channel: %+v", result.Summary)
	}
}

// TestGetKeyModelHistoricalStatsMultiURL_ComputesCostUSD 验证 key+model 维度也带成本。
func TestGetKeyModelHistoricalStatsMultiURL_ComputesCostUSD(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()

	baseURL := "https://example.com"
	apiKey := "sk-test"
	now := time.Now()

	m.mu.Lock()
	metrics := m.getOrCreateKey(baseURL, apiKey, "openai")
	metrics.requestHistory = append(metrics.requestHistory, RequestRecord{
		Timestamp:    now.Add(-2 * time.Minute),
		Success:      true,
		Model:        "kimi-k2.7-code",
		InputTokens:  500_000,
		OutputTokens: 500_000,
	})
	m.mu.Unlock()

	modelData := m.GetKeyModelHistoricalStatsMultiURL([]string{baseURL}, apiKey, "openai", time.Hour, 5*time.Minute)
	points, ok := modelData["kimi-k2.7-code"]
	if !ok || len(points) == 0 {
		t.Fatalf("expected model data points for kimi-k2.7-code")
	}
	var cost float64
	for _, p := range points {
		cost += p.CostUSD
	}
	// 0.5M input @ ¥6.5 + 0.5M output @ ¥27，再按默认汇率折算为 USD。
	expectedCost := (6.5 + 27) / 2 / config.DefaultUSDToCNYRate
	if math.Abs(cost-expectedCost) > 0.01 {
		t.Fatalf("expected ~%v USD, got %v", expectedCost, cost)
	}
}
