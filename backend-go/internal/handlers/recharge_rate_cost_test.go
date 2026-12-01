package handlers

import (
	"math"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
)

func TestChannelCostTableCNYUsesChannelRechargeRate(t *testing.T) {
	low, high := 1.0, 2.0
	channel := func(baseURL, key string, rate *float64) config.UpstreamConfig {
		return config.UpstreamConfig{BaseURL: baseURL, APIKeys: []string{key}, ServiceType: "openai", RechargeRate: rate}
	}
	identity := func(baseURL, key string) string {
		return metrics.GenerateMetricsIdentityKey(baseURL, key, "openai")
	}
	tests := []struct {
		name      string
		upstreams []config.UpstreamConfig
		key       string
		want      float64
	}{
		{"channel rate applies", []config.UpstreamConfig{channel("https://a.example", "sk-a", &low)}, identity("https://a.example", "sk-a"), 10},
		{"unset rate uses default", []config.UpstreamConfig{channel("https://a.example", "sk-a", nil)}, identity("https://a.example", "sk-a"), 10 * config.DefaultUSDToCNYRate},
		{"unknown identity uses default", []config.UpstreamConfig{channel("https://a.example", "sk-a", &low)}, "unknown", 10 * config.DefaultUSDToCNYRate},
		{
			"shared identity with conflicting rates uses default",
			[]config.UpstreamConfig{channel("https://a.example", "sk-shared", &low), channel("https://a.example", "sk-shared", &high)},
			identity("https://a.example", "sk-shared"),
			10 * config.DefaultUSDToCNYRate,
		},
		{
			"shared identity with same rate keeps rate",
			[]config.UpstreamConfig{channel("https://a.example", "sk-shared", &high), channel("https://a.example", "sk-shared", &high)},
			identity("https://a.example", "sk-shared"),
			20,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := newChannelCostTable(tt.upstreams, scheduler.ChannelKindChat, nil)
			if got := table.costCNY(tt.key, 10); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("costCNY = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyChannelLogCostsConvertsCNY(t *testing.T) {
	price, rate := 2.0, 1.5
	upstream := &config.UpstreamConfig{
		RechargeRate: &rate,
		ModelCapabilities: map[string]config.UpstreamModelCapability{
			"private-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: &price}},
		},
	}
	entry := metrics.ChannelLog{Model: "private-model", InputTokens: 1_000_000}
	applyChannelLogCosts([]*metrics.ChannelLog{&entry}, upstream, nil)
	if math.Abs(entry.CostUSD-2) > 1e-9 || math.Abs(entry.CostCNY-3) > 1e-9 {
		t.Fatalf("cost = USD %v / CNY %v, want 2 / 3", entry.CostUSD, entry.CostCNY)
	}
}
