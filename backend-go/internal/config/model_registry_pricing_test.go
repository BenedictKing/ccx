package config

import "testing"

func TestBuiltinOfficialPricing(t *testing.T) {
	tests := []struct {
		model, display, currency             string
		input, hit, output, write5m, write1h float64
	}{
		{model: "glm-5.4", display: "GLM-5.4", input: 8, hit: 2, output: 28},
		{model: "glm-5.4[1m]", display: "GLM-5.4", input: 8, hit: 2, output: 28},
		{model: "DeepSeek-V4.1-Flash-1214", display: "DeepSeek V4.1 Flash", input: 1, hit: 0.02, output: 4},
		{model: "gemini-helium", display: "Gemini Helium", currency: "USD", input: 1.5, hit: 0.075, output: 7.5},
		{model: "gemini-4-neon", display: "Gemini 4 Neon", currency: "USD", input: 3, hit: 0.15, output: 15},
		{model: "kimi-k3.1-pro", display: "Kimi K3.1 Pro", input: 13, hit: 1.3, output: 68, write5m: 13, write1h: 26},
		{model: "kimi-k3.1-pro-highspeed", display: "Kimi K3.1 Pro Highspeed", input: 26, hit: 1.3, output: 136, write5m: 26, write1h: 52},
		{model: "kimi-k3", display: "Kimi K3 (1M)", input: 20, hit: 2, output: 100, write5m: 20, write1h: 40},
		{model: "kimi-k2.7-code", display: "Kimi K2.7 Code", input: 6.5, hit: 1.3, output: 27},
		{model: "kimi-k2.7-code-highspeed", display: "Kimi K2.7 Code HighSpeed", input: 13, hit: 2.6, output: 54},
		{model: "kimi-k2.6", display: "Kimi K2.6", input: 6.5, hit: 1.1, output: 27},
		// Kimi Code 会员模型按规格映射到对应 API 单价，仅用于费用估算。
		{model: "k3", display: "Kimi Code K3 (会员)", input: 20, hit: 2, output: 100, write5m: 20, write1h: 40},
		{model: "k3-256k", display: "Kimi Code K3 (256K) (会员)", currency: "USD", input: 1.48, hit: 0.15, output: 7.41},
		{model: "k3.1-pro", display: "Kimi Code K3.1 Pro (会员)", input: 13, hit: 1.3, output: 68, write5m: 13, write1h: 26},
		{model: "k3.1-pro-highspeed", display: "Kimi Code K3.1 Pro Highspeed (会员)", input: 26, hit: 1.3, output: 136, write5m: 26, write1h: 52},
		{model: "kimi-for-coding", display: "Kimi K2.8 Preview (Kimi Code 会员)", input: 6.5, hit: 1.3, output: 27},
		{model: "kimi-for-coding-highspeed", display: "Kimi K2.7 Code HighSpeed", input: 13, hit: 2.6, output: 54},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(tt.model, nil, nil)
			capability := resolved.Capability
			if !resolved.Known || capability.DisplayName != tt.display {
				t.Fatalf("resolved = %+v, want %s", resolved, tt.display)
			}
			pricing := capability.Pricing
			if pricing == nil {
				t.Fatal("missing registered pricing")
			}
			wantUnit, wantCurrency := "per_1m_tokens_cny", "CNY"
			if tt.currency == "USD" {
				wantUnit, wantCurrency = "per_1m_tokens_usd", "USD"
			}
			if pricing.Unit != wantUnit || pricing.Currency != wantCurrency {
				t.Errorf("unit/currency = %s/%s, want %s/%s", pricing.Unit, pricing.Currency, wantUnit, wantCurrency)
			}
			if len(pricing.Tiers) != 0 {
				t.Errorf("tiers = %+v, want single tier", pricing.Tiers)
			}
			assertFloatPointerValue(t, pricing.InputCacheMissPrice, tt.input, "input price")
			assertFloatPointerValue(t, pricing.InputCacheHitPrice, tt.hit, "cache hit price")
			assertFloatPointerValue(t, pricing.OutputPrice, tt.output, "output price")

			// 官方未公布缓存写入价时必须留空，交由费用估算的通用比例兜底。
			if tt.write5m == 0 {
				if pricing.CacheCreation5mPrice != nil || pricing.CacheCreation1hPrice != nil {
					t.Fatalf("unexpected cache write pricing: %v/%v", pricing.CacheCreation5mPrice, pricing.CacheCreation1hPrice)
				}
				return
			}
			assertFloatPointerValue(t, pricing.CacheCreation5mPrice, tt.write5m, "5m cache write price")
			assertFloatPointerValue(t, pricing.CacheCreation1hPrice, tt.write1h, "1h cache write price")
		})
	}
}
