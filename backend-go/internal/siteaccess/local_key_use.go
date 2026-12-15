package siteaccess

import (
	"context"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

// localKeyUse 描述远端 Key 已被哪个本地渠道使用，供接入向导默认绑定已有渠道。
type localKeyUse struct {
	Protocol    string `json:"protocol"`
	ChannelUID  string `json:"channelUid"`
	ChannelName string `json:"channelName"`
	Enabled     bool   `json:"enabled"`
}

// remoteKeyView 是向导看到的远端 Key：不含明文，附带本地使用情况。
type remoteKeyView struct {
	NewApiToken
	LocalUses []localKeyUse `json:"localUses,omitempty"`
}

type localKeyRef struct {
	key string
	use localKeyUse
}

var provisionProtocols = []string{"messages", "chat", "responses", "gemini"}

// sameSiteLocalKeys 收集与账号同站点的四协议渠道 Key（含禁用列表）。
func sameSiteLocalKeys(cfg config.Config, account SiteAccount) []localKeyRef {
	var refs []localKeyRef
	for _, protocol := range provisionProtocols {
		apiType, _, _ := provisionProtocolInfo(protocol)
		for _, channel := range channelsByProtocol(cfg, apiType) {
			if NormalizeSiteURL(channel.BaseURL) != account.BaseURL {
				continue
			}
			use := localKeyUse{Protocol: protocol, ChannelUID: channel.ChannelUID, ChannelName: channel.Name}
			for _, key := range channel.APIKeys {
				use.Enabled = channel.IsAPIKeyEnabled(key)
				refs = append(refs, localKeyRef{key: key, use: use})
			}
			use.Enabled = false
			for _, disabled := range channel.DisabledAPIKeys {
				refs = append(refs, localKeyRef{key: disabled.Key, use: use})
			}
		}
	}
	return refs
}

// bareKey 去掉 sk- 前缀：new-api 存储与掩码均不带前缀，本地 Key 通常带。
func bareKey(key string) string {
	return strings.TrimPrefix(strings.TrimSpace(key), "sk-")
}

// maskMayMatch 按掩码保留的首尾字符判断本地 Key 是否可能是该远端 Key。
func maskMayMatch(masked, local string) bool {
	first := strings.IndexAny(masked, "*•")
	if first < 0 {
		return false
	}
	prefix, suffix := masked[:first], strings.TrimLeft(masked[first:], "*•")
	if prefix == "" && suffix == "" {
		return false
	}
	return strings.HasPrefix(local, prefix) && strings.HasSuffix(local, suffix)
}

// annotateLocalKeyUses 标出已被本地渠道使用的远端 Key。
// 揭示接口受站点严格限流，只对掩码首尾匹配的候选调用；揭示失败视为未识别，不影响列表。
func annotateLocalKeyUses(ctx context.Context, cfg config.Config, site siteAdapter, account SiteAccount, accessToken string, remote []NewApiToken) []remoteKeyView {
	locals := sameSiteLocalKeys(cfg, account)
	views := make([]remoteKeyView, 0, len(remote))
	for _, item := range remote {
		view := remoteKeyView{NewApiToken: item}
		view.Key = ""
		if len(locals) > 0 && item.Key != "" {
			view.LocalUses = matchLocalKeyUses(ctx, site, account, accessToken, item, locals)
		}
		views = append(views, view)
	}
	return views
}

func matchLocalKeyUses(ctx context.Context, site siteAdapter, account SiteAccount, accessToken string, item NewApiToken, locals []localKeyRef) []localKeyUse {
	plain := item.Key
	if IsMaskedNewApiKey(plain) {
		candidate := false
		for _, ref := range locals {
			if maskMayMatch(plain, bareKey(ref.key)) {
				candidate = true
				break
			}
		}
		if !candidate {
			return nil
		}
		revealed, err := site.GetTokenKey(ctx, account.BaseURL, accessToken, account.UserID, account.AuthTokenMode, item.ID)
		if err != nil || revealed == "" || IsMaskedNewApiKey(revealed) {
			return nil
		}
		plain = revealed
	}
	var uses []localKeyUse
	for _, ref := range locals {
		if bareKey(ref.key) == bareKey(plain) {
			uses = append(uses, ref.use)
		}
	}
	return uses
}
