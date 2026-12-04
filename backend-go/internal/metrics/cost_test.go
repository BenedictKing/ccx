package metrics

import (
	"math"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

func floatPtr(v float64) *float64 { return &v }

func TestCalculateTokenCostUSD_NoPricing(t *testing.T) {
	if cost := CalculateTokenCostUSD("", 1_000_000, 1_000_000, 0, 0); cost != 0 {
		t.Fatalf("expected 0 for empty model, got %v", cost)
	}
	if cost := CalculateTokenCostUSD("unknown", 1_000_000, 1_000_000, 0, 0); cost != 0 {
		t.Fatalf("expected 0 for unknown model, got %v", cost)
	}
}

func TestCalculateTokenCostUSDWithConfigPrefersChannelPrice(t *testing.T) {
	upstream := &config.UpstreamConfig{ModelCapabilities: map[string]config.UpstreamModelCapability{
		"private-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(2), OutputPrice: floatPtr(4)}},
	}}
	global := map[string]config.UpstreamModelCapability{
		"private-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(9)}},
	}
	if got := CalculateTokenCostUSDWithConfig("private-model", upstream, global, 1_000_000, 1_000_000, 0, 0); got != 6 {
		t.Fatalf("channel pricing should take precedence, got %v", got)
	}
	if got := CalculateTokenCostUSDWithConfig("private-model", nil, global, 1_000_000, 0, 0, 0); got != 9 {
		t.Fatalf("global pricing should be used without a channel, got %v", got)
	}
}

func TestCalculateTokenCostUSDForChannelAppliesMultiplierToAllTokens(t *testing.T) {
	upstream := &config.UpstreamConfig{
		ModelCapabilities: map[string]config.UpstreamModelCapability{
			"private-model": {Pricing: &config.ModelPricing{
				Currency: "USD", InputCacheMissPrice: floatPtr(2), InputCacheHitPrice: floatPtr(0.5), OutputPrice: floatPtr(4),
			}},
		},
	}
	for _, tc := range []struct {
		name       string
		multiplier *float64
		want       float64
	}{
		{"free", floatPtr(0), 0}, {"discount", floatPtr(0.5), 4.25}, {"double", floatPtr(2), 17}, {"unset", nil, 8.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream.GroupMultiplier = tc.multiplier
			if got := CalculateTokenCostUSDForChannel("private-model", upstream, nil, 1_000_000, 1_000_000, 1_000_000, 1_000_000); got != tc.want {
				t.Fatalf("cost = %v, want %v", got, tc.want)
			}
		})
	}
	global := upstream.ModelCapabilities
	if got := CalculateTokenCostUSDForChannel("private-model", nil, global, 1_000_000, 0, 0, 0); got != 2 {
		t.Fatalf("unattributed cost = %v, want 2", got)
	}
}

func TestCalculateTokenCostUSD_CNYConversion(t *testing.T) {
	// 直接验证 CNY 单位换算：1M input @ 2 CNY + 1M output @ 8 CNY = 10 CNY ≈ 1.3889 USD
	pricing := &config.ModelPricing{
		Unit:                "per_1m_tokens_cny",
		Currency:            "CNY",
		InputCacheMissPrice: floatPtr(2),
		OutputPrice:         floatPtr(8),
	}
	cost := calcCostWithPricing(pricing, 1_000_000, 1_000_000, 0, 0)
	// 10 CNY * (1/6.8) ≈ 1.4706 USD
	if math.Abs(cost-(10.0*cnyToUSD)) > 0.0001 {
		t.Fatalf("expected %.4f USD, got %v", 10.0*cnyToUSD, cost)
	}
}

func TestCalculateTokenCostUSD_USDNoConversion(t *testing.T) {
	pricing := &config.ModelPricing{
		Unit:                "per_1m_tokens_usd",
		Currency:            "USD",
		InputCacheMissPrice: floatPtr(1),
		OutputPrice:         floatPtr(3),
	}
	cost := calcCostWithPricing(pricing, 1_000_000, 1_000_000, 0, 0)
	if math.Abs(cost-4.0) > 0.0001 {
		t.Fatalf("expected 4 USD, got %v", cost)
	}
}

func TestCalculateTokenCostUSD_CachePricingFallback(t *testing.T) {
	// 缺失 cache hit 价格时，回退到 input miss 价格
	pricing := &config.ModelPricing{
		Unit:                "per_1m_tokens_usd",
		Currency:            "USD",
		InputCacheMissPrice: floatPtr(1),
		OutputPrice:         floatPtr(2),
	}
	cost := calcCostWithPricing(pricing, 0, 1_000_000, 1_000_000, 1_000_000)
	// cache create 1M @ 1 + cache read 1M @ 1 (fallback) + output 1M @ 2 = 4
	if math.Abs(cost-4.0) > 0.0001 {
		t.Fatalf("expected 4 USD, got %v", cost)
	}
}

func TestCalculateTokenCostUSDWithConfigSitePricingPriority(t *testing.T) {
	site := map[string]config.SiteModelPrice{
		"site-model": {Input: 1, Output: 2, CacheRead: 0.5, CacheWrite: 1.25},
	}
	global := map[string]config.UpstreamModelCapability{
		"site-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(9), OutputPrice: floatPtr(9)}},
	}
	tests := []struct {
		name     string
		model    string
		upstream *config.UpstreamConfig
		want     float64
	}{
		{
			name:     "site snapshot beats global and uses separate cache write price",
			model:    "site-model",
			upstream: &config.UpstreamConfig{SiteAccountUID: "account", SitePricing: site},
			want:     1 + 2 + 0.5 + 1.25,
		},
		{
			name:  "channel manual price beats site snapshot",
			model: "site-model",
			upstream: &config.UpstreamConfig{SiteAccountUID: "account", SitePricing: site, ModelCapabilities: map[string]config.UpstreamModelCapability{
				"site-model": {Pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(3), OutputPrice: floatPtr(3)}},
			}},
			want: 3 + 3 + 3 + 3,
		},
		{
			name:  "channel capability without price falls through to site snapshot",
			model: "site-model",
			upstream: &config.UpstreamConfig{SiteAccountUID: "account", SitePricing: site, ModelCapabilities: map[string]config.UpstreamModelCapability{
				"site-model": {ContextWindowTokens: 1000},
			}},
			want: 1 + 2 + 0.5 + 1.25,
		},
		{
			name:     "redirected actual model matches site snapshot",
			model:    "alias",
			upstream: &config.UpstreamConfig{SiteAccountUID: "account", SitePricing: site, ModelMapping: map[string]string{"alias": "site-model"}},
			want:     1 + 2 + 0.5 + 1.25,
		},
		{
			name:     "missing site entry falls back to global",
			model:    "site-model",
			upstream: &config.UpstreamConfig{SiteAccountUID: "account", SitePricing: map[string]config.SiteModelPrice{"other": {Input: 1}}},
			want:     9 + 9 + 9 + 9,
		},
		{
			name:     "old snapshot without binding is ignored",
			model:    "site-model",
			upstream: &config.UpstreamConfig{SitePricing: site},
			want:     9 + 9 + 9 + 9,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateTokenCostUSDWithConfig(tt.model, tt.upstream, global, 1_000_000, 1_000_000, 1_000_000, 1_000_000)
			if math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}
