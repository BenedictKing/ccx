package siteaccess

import (
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/utils"
)

type linkedSiteChannel struct {
	UID               string          `json:"uid"`
	Protocol          string          `json:"protocol"`
	Name              string          `json:"name"`
	Group             string          `json:"group"`
	Primary           bool            `json:"primary"`
	MultiplierManaged bool            `json:"multiplierManaged"`
	GroupMultiplier   *float64        `json:"groupMultiplier,omitempty"`
	Keys              []linkedSiteKey `json:"keys"`
}

type linkedSiteKey struct {
	MaskedKey     string `json:"maskedKey"`
	Group         string `json:"group"`
	RemoteTokenID int    `json:"remoteTokenId,omitempty"`
	Name          string `json:"name,omitempty"`
	Status        string `json:"status,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

func linkedAccountChannels(cfg config.Config, account SiteAccount) []linkedSiteChannel {
	var linked []linkedSiteChannel
	for _, source := range []struct {
		protocol string
		channels []config.UpstreamConfig
	}{
		{"messages", cfg.Upstream}, {"chat", cfg.ChatUpstream}, {"responses", cfg.ResponsesUpstream}, {"gemini", cfg.GeminiUpstream},
	} {
		for _, channel := range source.channels {
			item := linkedSiteChannel{UID: channel.ChannelUID, Protocol: source.protocol, Name: channel.Name, Group: channel.SiteGroup,
				Primary: channel.SiteAccountUID == account.UID, GroupMultiplier: channel.GroupMultiplier, Keys: []linkedSiteKey{}}
			for _, key := range channel.APIKeys {
				var keyConfig *config.APIKeyConfig
				for i := range channel.APIKeyConfigs {
					if channel.APIKeyConfigs[i].Key == key {
						keyConfig = &channel.APIKeyConfigs[i]
						break
					}
				}
				appendLinkedKey(&item, channel, account, key, keyConfig, "", false)
			}
			for _, key := range channel.DisabledAPIKeys {
				appendLinkedKey(&item, channel, account, key.Key, key.Config, key.Reason, true)
			}
			if item.Primary || len(item.Keys) != 0 {
				linked = append(linked, item)
			}
		}
	}
	return linked
}

func appendLinkedKey(item *linkedSiteChannel, channel config.UpstreamConfig, account SiteAccount, key string, cfg *config.APIKeyConfig, disabledReason string, disabled bool) {
	if cfg != nil && (cfg.SiteDetached || (cfg.SourceAccountUID != "" && cfg.SourceAccountUID != account.UID)) {
		return
	}
	link := linkedSiteKey{MaskedKey: utils.MaskAPIKey(key), Group: channel.SiteGroup, Status: disabledReason, Disabled: disabled}
	if cfg != nil {
		link.RemoteTokenID, link.Name = cfg.SourceRemoteTokenID, cfg.Name
		if cfg.RemoteStatus != "" && disabledReason != "remote_token_deleted" {
			link.Status = cfg.RemoteStatus
		}
		link.Disabled = link.Disabled || (cfg.Enabled != nil && !*cfg.Enabled)
	}
	fingerprint := keyFingerprint(key)
	var meta *ProvisionedKeyMeta
	for i := range account.ProvisionedKeys {
		m := &account.ProvisionedKeys[i]
		if m.Protocol == item.Protocol && m.KeyFingerprint == fingerprint && (link.RemoteTokenID == 0 || link.RemoteTokenID == m.TokenID) {
			meta = m
			break
		}
	}
	if cfg == nil || cfg.SourceAccountUID == "" {
		if meta == nil || !matchesAccountChannel(channel, account, meta.Group, fingerprint, meta.TokenID) {
			return
		}
	}
	if meta != nil {
		link.Group, link.RemoteTokenID = meta.Group, meta.TokenID
		if link.Name == "" {
			link.Name = meta.Name
		}
	}
	if cfg != nil {
		if group, ok := strings.CutPrefix(cfg.QuotaGroup, account.UID+"/"); ok {
			link.Group = group
		}
	}
	boundGroup := link.Group
	if meta != nil {
		boundGroup = meta.Group
	}
	if item.Primary && account.CredentialMode != "key" && link.RemoteTokenID > 0 && boundGroup == channel.SiteGroup && channel.SiteGroup != "" {
		item.MultiplierManaged = true
	}
	item.Keys = append(item.Keys, link)
}
