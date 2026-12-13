package siteaccess

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

// ListAllTokens 只有完整分页成功才返回列表，防止不完整响应被当作远端删除。
func (a *NewApiAdapter) ListAllTokens(ctx context.Context, account SiteAccount, token string) ([]NewApiToken, error) {
	return listAllTokens(ctx, a, account, token)
}

func listAllTokens(ctx context.Context, a siteAdapter, account SiteAccount, token string) ([]NewApiToken, error) {
	all := make([]NewApiToken, 0)
	seen := map[int]bool{}
	for page := 1; page <= 1000; page++ {
		items, err := a.ListTokens(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, page, 100)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.ID <= 0 || seen[item.ID] {
				return nil, fmt.Errorf("Key 分页返回重复或无效 ID，停止同步")
			}
			seen[item.ID] = true
			all = append(all, item)
		}
		if len(items) < 100 {
			return all, nil
		}
	}
	return nil, fmt.Errorf("Key 列表分页超过限制，停止同步")
}

func syncRemoteKey(cm *config.ConfigManager, apiType string, index int, channel config.UpstreamConfig, account SiteAccount, meta ProvisionedKeyMeta, remote NewApiToken, ratios map[string]float64) (*float64, error) {
	configs := append([]config.APIKeyConfig(nil), channel.APIKeyConfigs...)
	ratio, exists := ratios[remote.Group]
	matches := func(key string) bool { return keyFingerprint(key) == meta.KeyFingerprint }
	canManageMultiplier := account.CredentialMode != "key" && channel.SiteAccountUID == account.UID &&
		channel.SiteGroup == meta.Group && remote.Group == meta.Group && exists
	if exists && !validNewApiGroupRatio(ratio) {
		return nil, fmt.Errorf("远端分组倍率无效，保留最近可信配置")
	}
	var multiplier config.OptionalMultiplier
	if canManageMultiplier && (channel.GroupMultiplier == nil || *channel.GroupMultiplier != ratio) {
		for _, key := range channel.APIKeys {
			if matches(key) {
				multiplier = config.OptionalMultiplier{Present: true, Value: &ratio}
				break
			}
		}
		for _, key := range channel.DisabledAPIKeys {
			if matches(key.Key) {
				multiplier = config.OptionalMultiplier{Present: true, Value: &ratio}
				break
			}
		}
	}
	for _, key := range channel.APIKeys {
		if !matches(key) {
			continue
		}
		pos := -1
		for j := range configs {
			if configs[j].Key == key {
				pos = j
				break
			}
		}
		if pos < 0 {
			configs = append(configs, config.APIKeyConfig{Key: key})
			pos = len(configs) - 1
		}
		cfg := &configs[pos]
		cfg.RemoteStatus = ""
		if !exists {
			cfg.RemoteStatus = "group_missing"
		}
		if remote.Status != 0 && remote.Status != 1 {
			cfg.RemoteStatus = "disabled"
		}
		if remote.Group != meta.Group {
			cfg.RemoteStatus = "group_changed"
		}
		if remote.ExpiredTime > 0 && remote.ExpiredTime <= time.Now().Unix() {
			cfg.RemoteStatus = "expired"
		}
		if remote.UnlimitedQuota != nil && !*remote.UnlimitedQuota && remote.RemainQuota != nil && *remote.RemainQuota <= 0 {
			cfg.RemoteStatus = "quota_exhausted"
		}
		cfg.SourceAccountUID = account.UID
		cfg.QuotaGroup = account.UID + "/" + remote.Group
		cfg.SourceRemoteTokenID = remote.ID
	}
	configsChanged := !reflect.DeepEqual(channel.APIKeyConfigs, configs)
	if !multiplier.Present && !configsChanged {
		return nil, nil
	}
	if !configsChanged {
		configs = nil
	}
	_, err := updateProtocolChannel(cm, apiType, index, config.UpstreamUpdate{APIKeyConfigs: configs, GroupMultiplier: multiplier, ExpectedSiteSnapshot: &channel})
	if err != nil {
		return nil, err
	}
	return multiplier.Value, nil
}
