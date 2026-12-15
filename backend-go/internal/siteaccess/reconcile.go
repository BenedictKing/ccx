package siteaccess

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

// ReconcileAction 对账产生的本地动作记录。
type ReconcileAction struct {
	Protocol           string     `json:"protocol"`
	Group              string     `json:"group"`
	KeyName            string     `json:"keyName"`
	ChannelName        string     `json:"channelName"`
	Action             string     `json:"action"`
	Detail             string     `json:"detail"`
	ChannelUID         string     `json:"channelUid,omitempty"`
	PreviousMultiplier *float64   `json:"previousMultiplier,omitempty"`
	GroupMultiplier    *float64   `json:"groupMultiplier,omitempty"`
	ChangedAt          *time.Time `json:"changedAt,omitempty"`
}

func (a ReconcileAction) MarshalJSON() ([]byte, error) {
	type actionFields ReconcileAction
	if a.Action != "multiplier_updated" {
		return json.Marshal(actionFields(a))
	}
	// 初次同步前没有倍率，显式输出 null，与配置过的零倍率区分。
	return json.Marshal(struct {
		actionFields
		PreviousMultiplier *float64 `json:"previousMultiplier"`
	}{actionFields(a), a.PreviousMultiplier})
}

// ReconcileAccount 按远端 ID 同步 Key 状态与倍率，并按用户授权补接新分组。
// 查询失败保留最近可信值；明确删除才拉黑，不把管理面失败当作推理不可用。
func ReconcileAccount(ctx context.Context, store *AccountStore, cfgManager *config.ConfigManager, adapter *NewApiAdapter, accountUID string) (actions []ReconcileAction, retErr error) {
	store.operations.Lock()
	defer store.operations.Unlock()
	account, found, err := store.Get(accountUID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("账号不存在: %s", accountUID)
	}
	var siteRechargePrice *float64
	defer func() {
		err := store.Patch(accountUID, func(current *SiteAccount) error {
			now := time.Now()
			current.LastSyncAt = &now
			if siteRechargePrice != nil {
				current.SiteRechargePrice = siteRechargePrice
				current.SiteRechargePriceAt = &now
			}
			var changes []ReconcileAction
			for _, action := range actions {
				if action.Action == "multiplier_updated" {
					changes = append(changes, action)
				}
			}
			if len(changes) != 0 {
				current.LastMultiplierChanges = changes
			}
			current.LastSyncError = ""
			if retErr != nil {
				current.LastSyncError = retErr.Error()
			}
			for _, action := range actions {
				if action.Action == "error" {
					current.LastSyncError = action.Detail
					break
				}
			}
			return nil
		})
		if err != nil {
			actions = append(actions, ReconcileAction{Action: "error", Detail: "保存账号同步状态失败: " + err.Error()})
		}
	}()
	// 站点价格按渠道绑定关系同步，不依赖托管 Key，失败只产生诊断动作。
	if account.SiteType != "sub2api" && account.CredentialMode != "key" {
		if token, tokenErr := account.plaintextAccessToken(); tokenErr == nil && token != "" {
			actions = append(actions, syncSitePricing(ctx, cfgManager, adapter, account, token)...)
			// 公示充值价格只作参考展示，读取失败保留旧值且不产生诊断。
			if price, priceErr := adapter.FetchSiteRechargePrice(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode); priceErr == nil {
				siteRechargePrice = &price
			}
		}
	}
	// 余额快照随周期同步刷新，失败保留旧值且不产生诊断。
	if account.CredentialMode != "key" {
		_, _ = refreshAccountBalance(ctx, store, adapter, account)
	}
	// 用量校准随周期同步生成，失败只记录在报告诊断中，不写入账号同步错误。
	if account.SiteType != "sub2api" && account.CredentialMode != "key" && cfgManager != nil {
		_, _ = RunUsageAudit(ctx, store, cfgManager, adapter, account, DefaultUsageAuditWindow)
	}
	managed := false
	for _, meta := range account.ProvisionedKeys {
		if meta.TokenID > 0 {
			managed = true
			break
		}
	}
	if !managed {
		return actions, nil
	}
	site := adapterForAccount(account, adapter)
	accessToken, err := account.plaintextAccessToken()
	if err != nil {
		return actions, err
	}
	tokens, err := site.ListAllTokens(ctx, account, accessToken)
	if err != nil {
		return actions, err
	}
	ratios, err := site.FetchGroups(ctx, account.BaseURL, accessToken, account.UserID, account.AuthTokenMode)
	if err != nil {
		return actions, err
	}
	for _, meta := range account.ProvisionedKeys {
		if meta.TokenID <= 0 {
			continue
		}
		action := ReconcileAction{Protocol: meta.Protocol, Group: meta.Group, KeyName: meta.Name}
		var remote *NewApiToken
		for i := range tokens {
			if tokens[i].ID == meta.TokenID {
				remote = &tokens[i]
				break
			}
		}
		apiType, _, err := provisionProtocolInfo(meta.Protocol)
		if err != nil {
			action.Action, action.Detail = "error", err.Error()
			actions = append(actions, action)
			continue
		}
		foundLocal := false
		for i, channel := range protocolChannels(cfgManager, apiType) {
			if !matchesAccountChannel(channel, account, meta.Group, meta.KeyFingerprint, meta.TokenID) {
				continue
			}
			foundLocal = true
			action.ChannelName = channel.Name
			if remote == nil {
				action.Action, action.Detail = disableLocalProvisionedKey(cfgManager, apiType, channel, meta.KeyFingerprint, func(current config.UpstreamConfig) bool {
					return matchesAccountChannel(current, account, meta.Group, meta.KeyFingerprint, meta.TokenID)
				})
				actions = append(actions, action)
			} else {
				multiplier, err := syncRemoteKey(cfgManager, apiType, i, channel, account, meta, *remote, ratios)
				if err != nil {
					action.Action, action.Detail = "error", err.Error()
					actions = append(actions, action)
				} else if multiplier != nil {
					changedAt := store.nowTime().UTC()
					action.Action = "multiplier_updated"
					action.ChannelUID, action.ChangedAt = channel.ChannelUID, &changedAt
					action.PreviousMultiplier, action.GroupMultiplier = channel.GroupMultiplier, multiplier
					actions = append(actions, action)
				}
			}
		}
		if !foundLocal {
			action.Action, action.Detail = "missing_local", "本地渠道已删除，保留人工选择"
			actions = append(actions, action)
		}
	}
	actions = append(actions, catchUpGroups(ctx, store, cfgManager, site, account, ratios)...)
	return actions, nil
}

// disableLocalProvisionedKey 从对账快照按指纹找到 Key，写入时由 ConfigManager 重新校验归属与当前状态。
func disableLocalProvisionedKey(cfgManager *config.ConfigManager, apiType string, channel config.UpstreamConfig, fingerprint string, stillOwned func(config.UpstreamConfig) bool) (string, string) {
	var apiKey string
	if strings.TrimSpace(fingerprint) != "" {
		for _, key := range channel.APIKeys {
			if keyFingerprint(key) == fingerprint {
				apiKey = key
				break
			}
		}
		if apiKey == "" {
			for _, disabled := range channel.DisabledAPIKeys {
				if keyFingerprint(disabled.Key) == fingerprint {
					apiKey = disabled.Key
					break
				}
			}
		}
	}
	if apiKey != "" {
		found, err := cfgManager.MarkRemoteTokenDeletedKey(apiType, channel.ChannelUID, apiKey, stillOwned)
		if err != nil {
			return "error", fmt.Sprintf("本地停用失败: %v", err)
		}
		if found {
			return "disabled", "远端已删除，本地 Key 已停用并且不会自动恢复"
		}
	}
	return "missing_local", "渠道中未找到对应 Key（可能已被手动调整）"
}

// ReconcileAll 对全部站点账号执行对账；单账号失败不中断其他账号。
func ReconcileAll(ctx context.Context, store *AccountStore, cfgManager *config.ConfigManager, adapter *NewApiAdapter) (map[string][]ReconcileAction, error) {
	accounts, err := store.List()
	if err != nil {
		return nil, err
	}
	results := make(map[string][]ReconcileAction)
	for _, account := range accounts {
		actions, err := ReconcileAccount(ctx, store, cfgManager, adapter, account.UID)
		if err != nil {
			results[account.UID] = append(actions, ReconcileAction{Action: "error", Detail: err.Error()})
			continue
		}
		if len(actions) > 0 {
			results[account.UID] = actions
		}
	}
	return results, nil
}
