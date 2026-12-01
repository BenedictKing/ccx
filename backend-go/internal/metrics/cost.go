package metrics

import (
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

const cnyToUSD = 1.0 / config.DefaultUSDToCNYRate

// CalculateTokenCostUSD 根据当前模型价格估算 token 成本，返回 USD。
func CalculateTokenCostUSD(model string, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64) float64 {
	return CalculateTokenCostUSDWithConfig(model, nil, nil, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens)
}

// CalculateTokenCostUSDWithConfig 优先使用渠道及全局模型价格，内置价格只作兜底。
func CalculateTokenCostUSDWithConfig(model string, upstream *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64) float64 {
	if model == "" || model == "unknown" {
		return 0
	}
	resolved := config.ResolveUpstreamCapability(model, upstream, global)
	pricing := resolved.Capability.Pricing
	if resolved.Source != "channel" || pricing == nil {
		// 站点快照只让位于渠道手工价格，优先于全局与内置价格。
		if price, ok := lookupSitePrice(upstream, resolved.ActualModel, resolved.RequestModel); ok {
			return calcCostWithSitePrice(price, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens)
		}
	}
	if pricing == nil && upstream != nil {
		pricing = upstream.DefaultCapability.Pricing
	}
	if pricing == nil {
		pricing = config.ResolveUpstreamCapability(resolved.ActualModel, nil, global).Capability.Pricing
	}
	if pricing == nil {
		return 0
	}
	return calcCostWithPricing(pricing, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens)
}

// CalculateTokenCostUSDForChannel 在模型成本上应用渠道分组倍率，未配置倍率按 1 计算。
func CalculateTokenCostUSDForChannel(model string, upstream *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64) float64 {
	multiplier := upstream.BillingMultiplier()
	if multiplier == 0 {
		return 0
	}
	return multiplier * CalculateTokenCostUSDWithConfig(model, upstream, global, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens)
}

// lookupSitePrice 先按重定向后的实际模型、再按请求模型精确匹配站点价格快照。
func lookupSitePrice(upstream *config.UpstreamConfig, actualModel, requestModel string) (config.SiteModelPrice, bool) {
	if upstream == nil || len(upstream.SitePricing) == 0 {
		return config.SiteModelPrice{}, false
	}
	if price, ok := upstream.SitePricing[actualModel]; ok {
		return price, true
	}
	price, ok := upstream.SitePricing[requestModel]
	return price, ok
}

// calcCostWithSitePrice 按站点快照估算 token 成本（USD），缓存写入使用独立单价。
func calcCostWithSitePrice(price config.SiteModelPrice, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64) float64 {
	return (float64(inputTokens)*price.Input +
		float64(cacheCreationTokens)*price.CacheWrite +
		float64(cacheReadTokens)*price.CacheRead +
		float64(outputTokens)*price.Output) / 1_000_000
}

// CostCNYForChannel 按渠道充值汇率把 USD 费用折算为人民币，未设置汇率时按默认汇率。
func CostCNYForChannel(costUSD float64, upstream *config.UpstreamConfig) float64 {
	return costUSD * upstream.EffectiveRechargeRate()
}

// calcCostWithPricing 根据给定价格估算 token 成本（USD）。
func calcCostWithPricing(pricing *config.ModelPricing, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64) float64 {
	if pricing == nil {
		return 0
	}

	inputPrice := valueOrZero(pricing.InputCacheMissPrice)
	cacheCreatePrice := valueOrDefault(pricing.InputCacheMissPrice, inputPrice)
	cacheReadPrice := valueOrDefault(pricing.InputCacheHitPrice, inputPrice)
	outputPrice := valueOrZero(pricing.OutputPrice)

	if len(pricing.Tiers) > 0 {
		if tier := selectPricingTier(pricing.Tiers, inputTokens+cacheCreationTokens+cacheReadTokens); tier != nil {
			inputPrice = valueOrDefault(tier.InputCacheMissPrice, inputPrice)
			cacheCreatePrice = valueOrDefault(tier.InputCacheMissPrice, cacheCreatePrice)
			cacheReadPrice = valueOrDefault(tier.InputCacheHitPrice, cacheReadPrice)
			outputPrice = valueOrDefault(tier.OutputPrice, outputPrice)
		}
	}

	cost := (float64(inputTokens)*inputPrice +
		float64(cacheCreationTokens)*cacheCreatePrice +
		float64(cacheReadTokens)*cacheReadPrice +
		float64(outputTokens)*outputPrice) / 1_000_000

	if strings.EqualFold(pricing.Currency, "CNY") || strings.Contains(strings.ToLower(pricing.Unit), "cny") {
		cost *= cnyToUSD
	}
	return cost
}

func valueOrZero(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func valueOrDefault(v *float64, fallback float64) float64 {
	if v == nil {
		return fallback
	}
	return *v
}

func selectPricingTier(tiers []config.ModelPricingTier, inputTokens int64) *config.ModelPricingTier {
	for i := range tiers {
		tier := &tiers[i]
		if tier.InputTokensAbove > 0 && inputTokens <= int64(tier.InputTokensAbove) {
			continue
		}
		if tier.InputTokensUpTo > 0 && inputTokens > int64(tier.InputTokensUpTo) {
			continue
		}
		return tier
	}
	return nil
}
