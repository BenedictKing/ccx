package metrics

import (
	"math"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

func floatPtr(v float64) *float64 { return &v }

// usageTokens 按 输入/输出/缓存写入(全部 5m)/缓存读取 构造测试用量。
func usageTokens(input, output, cacheCreation, cacheRead int64) UsageTokens {
	return UsageTokens{Input: input, Output: output, CacheCreation: cacheCreation, CacheRead: cacheRead}
}

func TestCalculateTokenCostUSD_NoPricing(t *testing.T) {
	if cost := CalculateTokenCostUSD("", usageTokens(1_000_000, 1_000_000, 0, 0)); cost != 0 {
		t.Fatalf("expected 0 for empty model, got %v", cost)
	}
	if cost := CalculateTokenCostUSD("unknown", usageTokens(1_000_000, 1_000_000, 0, 0)); cost != 0 {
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
	if got := CalculateTokenCostUSDWithConfig("private-model", upstream, global, usageTokens(1_000_000, 1_000_000, 0, 0)); got != 6 {
		t.Fatalf("channel pricing should take precedence, got %v", got)
	}
	if got := CalculateTokenCostUSDWithConfig("private-model", nil, global, usageTokens(1_000_000, 0, 0, 0)); got != 9 {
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
		// 1M 输入 2 + 输出 4 + 5m 写入 2*1.25 + 读取 0.5 = 9
		{"free", floatPtr(0), 0}, {"discount", floatPtr(0.5), 4.5}, {"double", floatPtr(2), 18}, {"unset", nil, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream.GroupMultiplier = tc.multiplier
			if got := CalculateTokenCostUSDForChannel("private-model", upstream, nil, usageTokens(1_000_000, 1_000_000, 1_000_000, 1_000_000)); got != tc.want {
				t.Fatalf("cost = %v, want %v", got, tc.want)
			}
		})
	}
	global := upstream.ModelCapabilities
	if got := CalculateTokenCostUSDForChannel("private-model", nil, global, usageTokens(1_000_000, 0, 0, 0)); got != 2 {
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
	cost := calcCostWithPricing(pricing, usageTokens(1_000_000, 1_000_000, 0, 0))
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
	cost := calcCostWithPricing(pricing, usageTokens(1_000_000, 1_000_000, 0, 0))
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
	cost := calcCostWithPricing(pricing, usageTokens(0, 1_000_000, 1_000_000, 1_000_000))
	// cache create 1M @ 1*1.25（5m 默认倍率） + cache read 1M @ 1 (fallback) + output 1M @ 2 = 4.25
	if math.Abs(cost-4.25) > 0.0001 {
		t.Fatalf("expected 4.25 USD, got %v", cost)
	}
}

func TestCalculateTokenCostUSD_PublishedCacheWritePricing(t *testing.T) {
	// 内置 Kimi K3 显式公布缓存写入价：5m 写入等于输入价，1h 写入为输入价的 2 倍，不套用通用倍率。
	tokens := UsageTokens{Input: 1_000_000, Output: 1_000_000, CacheCreation: 2_000_000, CacheCreation1h: 1_000_000, CacheRead: 1_000_000}
	// 输入 20 + 5m 写入 20 + 1h 写入 40 + 缓存命中 2 + 输出 100 = 182 CNY
	want := 182 * cnyToUSD
	if got := CalculateTokenCostUSD("kimi-k3", tokens); math.Abs(got-want) > 0.0001 {
		t.Fatalf("expected %.4f USD, got %v", want, got)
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
			want: 3 + 3 + 3*1.25 + 3,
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
			want:     9 + 9 + 9*1.25 + 9,
		},
		{
			name:     "old snapshot without binding is ignored",
			model:    "site-model",
			upstream: &config.UpstreamConfig{SitePricing: site},
			want:     9 + 9 + 9*1.25 + 9,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateTokenCostUSDWithConfig(tt.model, tt.upstream, global, usageTokens(1_000_000, 1_000_000, 1_000_000, 1_000_000))
			if math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

// 复现真实对账：Opus 5.5 内置价 输入 $4 / 输出 $20 / 读取 $0.2，256,664 token 全部为 1 小时写入，分组倍率 1.3，
// 上游账单 $2.6804；按旧口径（写入按输入价）只能算出约 $1.3457。
func TestCalculateTokenCostUSDForChannelBillsOneHourCacheWrite(t *testing.T) {
	upstream := &config.UpstreamConfig{GroupMultiplier: floatPtr(1.3)}
	tokens := UsageTokens{Input: 2, Output: 165, CacheCreation: 256_664, CacheCreation1h: 256_664, CacheRead: 26_034}
	got := CalculateTokenCostUSDForChannel("claude-opus-5-5", upstream, nil, tokens)
	if math.Abs(got-2.6804) > 0.0001 {
		t.Fatalf("cost = %.6f, want ≈ 2.6804", got)
	}
}

func TestCalcCostWithPricingCacheCreationTTL(t *testing.T) {
	base := func() *config.ModelPricing {
		return &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(4)}
	}
	tests := []struct {
		name    string
		pricing *config.ModelPricing
		tokens  UsageTokens
		want    float64
	}{
		{"default 5m only", base(), UsageTokens{CacheCreation: 1_000_000}, 5},
		{"default 1h only", base(), UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: 1_000_000}, 8},
		{"default mixed", base(), UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: 250_000}, 0.75*5 + 0.25*8},
		{"1h clamped to total", base(), UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: 3_000_000}, 8},
		{"negative 1h ignored", base(), UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: -5}, 5},
		{
			name: "explicit write prices override ratios",
			pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(4),
				CacheCreation5mPrice: floatPtr(4), CacheCreation1hPrice: floatPtr(6)},
			tokens: UsageTokens{CacheCreation: 2_000_000, CacheCreation1h: 1_000_000},
			want:   4 + 6,
		},
		{
			name: "tier input price derives tier write prices",
			pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(4), CacheCreation1hPrice: floatPtr(7),
				Tiers: []config.ModelPricingTier{{InputTokensAbove: 200_000, InputCacheMissPrice: floatPtr(8)}}},
			tokens: UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: 500_000},
			want:   0.5*10 + 0.5*16,
		},
		{
			name: "tier explicit write price wins",
			pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(4),
				Tiers: []config.ModelPricingTier{{InputTokensAbove: 200_000, InputCacheMissPrice: floatPtr(8), CacheCreation1hPrice: floatPtr(12)}}},
			tokens: UsageTokens{CacheCreation: 1_000_000, CacheCreation1h: 1_000_000},
			want:   12,
		},
		{
			name: "tier without input price keeps base write prices",
			pricing: &config.ModelPricing{Currency: "USD", InputCacheMissPrice: floatPtr(4), CacheCreation5mPrice: floatPtr(4.5),
				Tiers: []config.ModelPricingTier{{InputTokensAbove: 200_000, OutputPrice: floatPtr(30)}}},
			tokens: UsageTokens{CacheCreation: 1_000_000},
			want:   4.5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := calcCostWithPricing(tt.pricing, tt.tokens); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCalcCostWithSitePriceOneHourWrite(t *testing.T) {
	price := config.SiteModelPrice{Input: 4, CacheWrite: 5}
	got := calcCostWithSitePrice(price, UsageTokens{CacheCreation: 2_000_000, CacheCreation1h: 1_000_000})
	if want := 5 + 5*1.6; math.Abs(got-want) > 1e-9 {
		t.Fatalf("cost = %v, want %v", got, want)
	}
}
