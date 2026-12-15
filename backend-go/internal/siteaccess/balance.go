package siteaccess

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SiteBalance 是按站点自身展示口径换算后的余额快照，仅作只读展示。
type SiteBalance struct {
	Amount float64 `json:"amount"`
	// Currency 为 USD / CNY / CUSTOM / TOKENS；站点展示配置不可读时为 quota（原始额度）。
	Currency  string    `json:"currency"`
	Symbol    string    `json:"symbol,omitempty"`
	Quota     *float64  `json:"quota,omitempty"` // new-api 原始额度，便于和站点日志对照
	FetchedAt time.Time `json:"fetchedAt"`
}

// newApiQuotaDisplay 对应 GET /api/status 中决定余额展示口径的字段。
type newApiQuotaDisplay struct {
	QuotaPerUnit               float64 `json:"quota_per_unit"`
	QuotaDisplayType           string  `json:"quota_display_type"`
	DisplayInCurrency          *bool   `json:"display_in_currency"`
	USDExchangeRate            float64 `json:"usd_exchange_rate"`
	CustomCurrencySymbol       string  `json:"custom_currency_symbol"`
	CustomCurrencyExchangeRate float64 `json:"custom_currency_exchange_rate"`
}

// convert 复刻 new-api 前端 formatQuotaWithCurrency：quota / quota_per_unit 得到美元，再按展示类型换算。
func (d newApiQuotaDisplay) convert(quota float64) (SiteBalance, bool) {
	if d.QuotaPerUnit <= 0 {
		return SiteBalance{}, false
	}
	usd := quota / d.QuotaPerUnit
	displayType := strings.ToUpper(strings.TrimSpace(d.QuotaDisplayType))
	if displayType == "" && d.DisplayInCurrency != nil && !*d.DisplayInCurrency {
		displayType = "TOKENS" // 旧版 new-api 只有 display_in_currency
	}
	switch displayType {
	case "TOKENS":
		return SiteBalance{Amount: quota, Currency: "TOKENS"}, true
	case "CNY":
		if d.USDExchangeRate > 0 {
			return SiteBalance{Amount: usd * d.USDExchangeRate, Currency: "CNY", Symbol: "¥"}, true
		}
	case "CUSTOM":
		if d.CustomCurrencyExchangeRate > 0 {
			symbol := strings.TrimSpace(d.CustomCurrencySymbol)
			if symbol == "" {
				symbol = "¤"
			}
			return SiteBalance{Amount: usd * d.CustomCurrencyExchangeRate, Currency: "CUSTOM", Symbol: symbol}, true
		}
	}
	return SiteBalance{Amount: usd, Currency: "USD", Symbol: "$"}, true
}

// FetchBalance 查询余额并按站点 /api/status 的展示配置换算，与用户在站点上看到的数值一致。
// 展示配置读取失败时退回原始额度，不猜测换算比例。
func (a *NewApiAdapter) FetchBalance(ctx context.Context, baseURL, accessToken, userID, authTokenMode string) (SiteBalance, error) {
	self, err := a.Verify(ctx, baseURL, accessToken, userID, authTokenMode)
	if err != nil {
		return SiteBalance{}, err
	}
	quota := float64(self.Quota)
	raw := SiteBalance{Amount: quota, Currency: "quota", Quota: &quota, FetchedAt: time.Now()}
	var display newApiQuotaDisplay
	if err := a.doRequest(ctx, http.MethodGet, baseURL, "/api/status", accessToken, userID, authTokenMode, nil, &display); err != nil {
		return raw, nil
	}
	balance, ok := display.convert(quota)
	if !ok {
		return raw, nil
	}
	balance.Quota, balance.FetchedAt = &quota, raw.FetchedAt
	return balance, nil
}

// refreshAccountBalance 读取余额并写入账号快照；失败保留旧值，由调用方决定是否展示错误。
func refreshAccountBalance(ctx context.Context, store *AccountStore, adapter *NewApiAdapter, account SiteAccount) (SiteBalance, error) {
	token, err := account.plaintextAccessToken()
	if err != nil {
		return SiteBalance{}, err
	}
	balance, err := adapterForAccount(account, adapter).FetchBalance(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode)
	if err != nil {
		return SiteBalance{}, err
	}
	if err := store.Patch(account.UID, func(current *SiteAccount) error {
		current.LastBalance = &balance
		return nil
	}); err != nil {
		return balance, fmt.Errorf("保存余额快照失败: %w", err)
	}
	return balance, nil
}
