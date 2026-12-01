package siteaccess

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/BenedictKing/ccx/internal/config"
)

// new-api 计价语义：model_ratio=1 等于 $0.002/1K token，即输入 $2/1M。
const (
	newApiUSDPerMillionPerRatio  = 2.0
	newApiDefaultCacheRatio      = 1.0
	newApiDefaultCreateCacheRate = 1.25
)

// NewApiPricingItem 对应 GET /api/pricing data 数组的单项，只解析本集成用到的字段。
type NewApiPricingItem struct {
	ModelName        string   `json:"model_name"`
	QuotaType        int      `json:"quota_type"`
	ModelRatio       float64  `json:"model_ratio"`
	CompletionRatio  float64  `json:"completion_ratio"`
	CacheRatio       *float64 `json:"cache_ratio"`
	CreateCacheRatio *float64 `json:"create_cache_ratio"`
	EnableGroups     []string `json:"enable_groups"`
	BillingExpr      string   `json:"billing_expr"`
}

// FetchPricing 拉取站点模型价格表。对应 GET /api/pricing。
// 空列表按不可用处理，避免 fork 的空响应清掉最近可信快照。
func (a *NewApiAdapter) FetchPricing(ctx context.Context, baseURL, accessToken, userID, authTokenMode string) ([]NewApiPricingItem, error) {
	var items []NewApiPricingItem
	if err := a.doRequest(ctx, http.MethodGet, baseURL, "/api/pricing", accessToken, userID, authTokenMode, nil, &items); err != nil {
		return nil, fmt.Errorf("[NewApiAdapter-FetchPricing] %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("[NewApiAdapter-FetchPricing] 站点未返回模型价格")
	}
	return items, nil
}

// FetchSiteRechargePrice 读取站点公示充值价格。对应公开的 GET /api/status 的 price 字段。
// 只接受有限正数；new-api 默认值 7.3 也会原样返回，调用方只能作参考展示。
func (a *NewApiAdapter) FetchSiteRechargePrice(ctx context.Context, baseURL, accessToken, userID, authTokenMode string) (float64, error) {
	var status struct {
		Price float64 `json:"price"`
	}
	if err := a.doRequest(ctx, http.MethodGet, baseURL, "/api/status", accessToken, userID, authTokenMode, nil, &status); err != nil {
		return 0, fmt.Errorf("[NewApiAdapter-FetchSiteRechargePrice] %w", err)
	}
	if !validNewApiGroupRatio(status.Price) || status.Price == 0 {
		return 0, fmt.Errorf("[NewApiAdapter-FetchSiteRechargePrice] 站点未公示有效充值价格")
	}
	return status.Price, nil
}

// siteModelPricesForChannel 按渠道分组与支持模型筛选站点价格，并换算为 USD/1M 单价。
// 按次计费、计费表达式和无效倍率不写入，费用回退到原有价格来源。
func siteModelPricesForChannel(items []NewApiPricingItem, channel config.UpstreamConfig) map[string]config.SiteModelPrice {
	targets := make(map[string]bool, len(channel.ModelMapping))
	for _, target := range channel.ModelMapping {
		targets[target] = true
	}
	prices := make(map[string]config.SiteModelPrice)
	for _, item := range items {
		if item.ModelName == "" || item.QuotaType != 0 || item.BillingExpr != "" {
			continue
		}
		if channel.SiteGroup != "" && !slices.Contains(item.EnableGroups, channel.SiteGroup) && !slices.Contains(item.EnableGroups, "all") {
			continue
		}
		if !targets[item.ModelName] && !channel.SupportsModel(item.ModelName) {
			continue
		}
		cacheRatio := ratioOrDefault(item.CacheRatio, newApiDefaultCacheRatio)
		createCacheRatio := ratioOrDefault(item.CreateCacheRatio, newApiDefaultCreateCacheRate)
		if !validNewApiGroupRatio(item.ModelRatio) || !validNewApiGroupRatio(item.CompletionRatio) ||
			!validNewApiGroupRatio(cacheRatio) || !validNewApiGroupRatio(createCacheRatio) {
			continue
		}
		input := item.ModelRatio * newApiUSDPerMillionPerRatio
		prices[item.ModelName] = config.SiteModelPrice{
			Input:      input,
			Output:     input * item.CompletionRatio,
			CacheRead:  input * cacheRatio,
			CacheWrite: input * createCacheRatio,
		}
	}
	return prices
}

func ratioOrDefault(value *float64, fallback float64) float64 {
	if value == nil {
		return fallback
	}
	return *value
}

// syncSitePricing 为绑定到账号的四文本渠道刷新站点价格快照。
// 拉取失败只返回 pricing_unavailable 诊断并保留最近可信快照，不作为同步错误。
func syncSitePricing(ctx context.Context, cfgManager *config.ConfigManager, adapter *NewApiAdapter, account SiteAccount, accessToken string) []ReconcileAction {
	if account.SiteType == "sub2api" || account.CredentialMode == "key" {
		return nil
	}
	items, err := adapter.FetchPricing(ctx, account.BaseURL, accessToken, account.UserID, account.AuthTokenMode)
	if err != nil {
		return []ReconcileAction{{Action: "pricing_unavailable", Detail: err.Error()}}
	}
	var actions []ReconcileAction
	for _, protocol := range []string{"messages", "chat", "responses", "gemini"} {
		apiType, _, _ := provisionProtocolInfo(protocol)
		for i, channel := range protocolChannels(cfgManager, apiType) {
			if channel.SiteAccountUID != account.UID {
				continue
			}
			prices := siteModelPricesForChannel(items, channel)
			if maps.Equal(channel.SitePricing, prices) {
				continue
			}
			snapshot := channel
			if _, err := updateProtocolChannel(cfgManager, apiType, i, config.UpstreamUpdate{SitePricing: &prices, ExpectedSiteSnapshot: &snapshot}); err != nil {
				actions = append(actions, ReconcileAction{Protocol: protocol, Group: channel.SiteGroup, ChannelName: channel.Name, Action: "error", Detail: "站点价格写入失败: " + err.Error()})
			}
		}
	}
	return actions
}
