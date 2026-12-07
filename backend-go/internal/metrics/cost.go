package metrics

import (
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

const cnyToUSD = 1.0 / config.DefaultUSDToCNYRate

// 缓存写入相对输入价的 Anthropic 官方倍率：5 分钟 TTL 为 1.25 倍，1 小时 TTL 为 2 倍。
const (
	cacheWrite5mInputRatio = 1.25
	cacheWrite1hInputRatio = 2.0
	// 站点快照 cacheWrite 视为 5 分钟写入价，1 小时写入价按 2/1.25 折算（与 new-api 的 Claude 1h 倍率一致）。
	siteCacheWrite1hRatio = cacheWrite1hInputRatio / cacheWrite5mInputRatio
)

// UsageTokens 是网关统计口径下的 token 计数。
// CacheCreation 为缓存写入总量，CacheCreation1h 是其中 1 小时 TTL 的部分，其余按 5 分钟 TTL 计。
type UsageTokens struct {
	Input           int64
	Output          int64
	CacheCreation   int64
	CacheCreation1h int64
	CacheRead       int64
}

// IsZero 判断是否没有任何 token 用量。
func (t UsageTokens) IsZero() bool {
	return t.Input == 0 && t.Output == 0 && t.CacheCreation == 0 && t.CacheRead == 0
}

// cacheCreationSplit 返回 5 分钟与 1 小时写入量，1 小时部分不超过写入总量。
func (t UsageTokens) cacheCreationSplit() (fiveMinute, oneHour int64) {
	oneHour = min(max(t.CacheCreation1h, 0), t.CacheCreation)
	return t.CacheCreation - oneHour, oneHour
}

// CalculateTokenCostUSD 根据当前模型价格估算 token 成本，返回 USD。
func CalculateTokenCostUSD(model string, tokens UsageTokens) float64 {
	return CalculateTokenCostUSDWithConfig(model, nil, nil, tokens)
}

// CalculateTokenCostUSDWithConfig 优先使用渠道及全局模型价格，内置价格只作兜底。
func CalculateTokenCostUSDWithConfig(model string, upstream *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, tokens UsageTokens) float64 {
	if model == "" || model == "unknown" {
		return 0
	}
	resolved := config.ResolveUpstreamCapability(model, upstream, global)
	pricing := resolved.Capability.Pricing
	if resolved.Source != "channel" || pricing == nil {
		// 站点快照只让位于渠道手工价格，优先于全局与内置价格。
		if price, ok := lookupSitePrice(upstream, resolved.ActualModel, resolved.RequestModel); ok {
			return calcCostWithSitePrice(price, tokens)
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
	return calcCostWithPricing(pricing, tokens)
}

// CalculateTokenCostUSDForChannel 在模型成本上应用渠道分组倍率，未配置倍率按 1 计算。
func CalculateTokenCostUSDForChannel(model string, upstream *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, tokens UsageTokens) float64 {
	multiplier := upstream.BillingMultiplier()
	if multiplier == 0 {
		return 0
	}
	return multiplier * CalculateTokenCostUSDWithConfig(model, upstream, global, tokens)
}

// lookupSitePrice 先按重定向后的实际模型、再按请求模型精确匹配站点价格快照。
func lookupSitePrice(upstream *config.UpstreamConfig, actualModel, requestModel string) (config.SiteModelPrice, bool) {
	if upstream == nil || upstream.SiteAccountUID == "" {
		return config.SiteModelPrice{}, false
	}
	if price, ok := upstream.SitePricing[actualModel]; ok {
		return price, true
	}
	price, ok := upstream.SitePricing[requestModel]
	return price, ok
}

// calcCostWithSitePrice 按站点快照估算 token 成本（USD），缓存写入按 TTL 分档计价。
func calcCostWithSitePrice(price config.SiteModelPrice, tokens UsageTokens) float64 {
	write5m, write1h := tokens.cacheCreationSplit()
	return (float64(tokens.Input)*price.Input +
		float64(write5m)*price.CacheWrite +
		float64(write1h)*price.CacheWrite*siteCacheWrite1hRatio +
		float64(tokens.CacheRead)*price.CacheRead +
		float64(tokens.Output)*price.Output) / 1_000_000
}

// CostCNYForChannel 按渠道充值汇率把 USD 费用折算为人民币，未设置汇率时按默认汇率。
func CostCNYForChannel(costUSD float64, upstream *config.UpstreamConfig) float64 {
	return costUSD * upstream.EffectiveRechargeRate()
}

// cacheCreationPrices 返回 5 分钟 / 1 小时缓存写入单价：显式配置优先，否则按官方倍率从输入价推导。
func cacheCreationPrices(explicit5m, explicit1h *float64, inputPrice float64) (float64, float64) {
	return valueOrDefault(explicit5m, inputPrice*cacheWrite5mInputRatio),
		valueOrDefault(explicit1h, inputPrice*cacheWrite1hInputRatio)
}

// calcCostWithPricing 根据给定价格估算 token 成本（USD）。
func calcCostWithPricing(pricing *config.ModelPricing, tokens UsageTokens) float64 {
	if pricing == nil {
		return 0
	}

	inputPrice := valueOrZero(pricing.InputCacheMissPrice)
	cacheReadPrice := valueOrDefault(pricing.InputCacheHitPrice, inputPrice)
	outputPrice := valueOrZero(pricing.OutputPrice)
	write5mPrice, write1hPrice := cacheCreationPrices(pricing.CacheCreation5mPrice, pricing.CacheCreation1hPrice, inputPrice)

	if len(pricing.Tiers) > 0 {
		if tier := selectPricingTier(pricing.Tiers, tokens.Input+tokens.CacheCreation+tokens.CacheRead); tier != nil {
			if tier.InputCacheMissPrice != nil {
				inputPrice = *tier.InputCacheMissPrice
				write5mPrice, write1hPrice = cacheCreationPrices(nil, nil, inputPrice)
			}
			write5mPrice = valueOrDefault(tier.CacheCreation5mPrice, write5mPrice)
			write1hPrice = valueOrDefault(tier.CacheCreation1hPrice, write1hPrice)
			cacheReadPrice = valueOrDefault(tier.InputCacheHitPrice, cacheReadPrice)
			outputPrice = valueOrDefault(tier.OutputPrice, outputPrice)
		}
	}

	write5m, write1h := tokens.cacheCreationSplit()
	cost := (float64(tokens.Input)*inputPrice +
		float64(write5m)*write5mPrice +
		float64(write1h)*write1hPrice +
		float64(tokens.CacheRead)*cacheReadPrice +
		float64(tokens.Output)*outputPrice) / 1_000_000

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
