package siteaccess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

// ProvisionRequest 协议级接入请求：每次只为选定协议建立渠道。
// 与 3.0 的「账号有任意模型即自动建 Key」不同：目标模型由用户显式指定，
// 分组中没有任何目标模型时跳过该分组，不创建可用渠道。
type ProvisionRequest struct {
	AccountUID         string         `json:"-"`
	Agent              string         `json:"agent,omitempty"`
	AllowModelFallback bool           `json:"allowModelFallback"`
	AutoSyncGroups     bool           `json:"autoSyncGroups"`
	MaxAttempts        int            `json:"maxAttempts"`
	MaxWaitSeconds     int            `json:"maxWaitSeconds"`
	ExistingTokenIDs   map[string]int `json:"existingTokenIds,omitempty"`
	// BindChannelUIDs 按分组指定要绑定的已有本地渠道，须同时选择该渠道使用的远端 Key；只用于本次接入。
	BindChannelUIDs map[string]string `json:"bindChannelUids,omitempty"`
	// Placement 决定新建渠道排在队列最前（top）或末尾（bottom）；为空时沿用旧行为放在最前。
	Placement     string            `json:"placement,omitempty"`
	Protocol      string            `json:"protocol"`
	Groups        []string          `json:"groups"`
	ExcludeGroups []string          `json:"excludeGroups,omitempty"`
	MaxMultiplier *float64          `json:"maxMultiplier,omitempty"`
	Models        []string          `json:"models"`
	ModelMapping  map[string]string `json:"modelMapping,omitempty"`
}

// ProvisionGroupResult 单个分组的接入结果。
type ProvisionGroupResult struct {
	Group       string `json:"group"`
	KeyName     string `json:"keyName"`
	ChannelName string `json:"channelName"`
	Skipped     string `json:"skipped"` // 非空表示该分组被跳过及原因
	Reused      bool   `json:"reused"`  // 是否复用远端已有同名 Key
}

// ProvisionResult 一次协议接入的完整结果。
type ProvisionResult struct {
	AccountUID string                 `json:"accountUID"`
	Protocol   string                 `json:"protocol"`
	Groups     []ProvisionGroupResult `json:"groups"`
}

// ProvisionedChannelName 是 CCX 托管渠道的稳定命名约定，用于幂等查找与对账定位。
func ProvisionedChannelName(baseURL, protocol, group string) string {
	host := baseURL
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil && u.Host != "" {
		host = u.Host
	}
	return fmt.Sprintf("ccx: %s / %s / %s", host, protocol, group)
}

// keyFingerprint 是推理 Key 的不可逆指纹，用于对账时在不存明文的前提下匹配本地 Key。
func keyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

func provisionedKeyName(protocol, group string, models []string) string {
	ordered := append([]string(nil), models...)
	sort.Strings(ordered)
	sum := sha256.Sum256([]byte(strings.Join(ordered, "\x00")))
	return fmt.Sprintf("%s-%s-%x", defaultNewApiProvisionKeyNameForGroup(group), protocol, sum[:4])
}

// provisionProtocolInfo 归一协议名到 2.9 配置层的 apiType 与默认 ServiceType。
func provisionProtocolInfo(protocol string) (apiType, serviceType string, err error) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "messages":
		return "Messages", "claude", nil
	case "chat":
		return "Chat", "openai", nil
	case "responses":
		return "Responses", "responses", nil
	case "gemini":
		return "Gemini", "gemini", nil
	default:
		return "", "", fmt.Errorf("[SiteAccess-Provision] 不支持的协议: %q", protocol)
	}
}

// ProvisionProtocol 为指定协议执行分组接入：校验分组倍率与目标模型 →
// 逐组建或复用远端 Key → 写入该协议的独立渠道 → 记录 Key 元数据。
// 渠道创建失败时，本次新建的远端 Key 会被删除回收（复用的已有 Key 不动）。
func ProvisionProtocol(ctx context.Context, store *AccountStore, cm *config.ConfigManager, adapter *NewApiAdapter, req ProvisionRequest) (*ProvisionResult, error) {
	return provisionProtocol(ctx, store, cm, adapter, req, nil)
}

func provisionProtocol(ctx context.Context, store *AccountStore, cm *config.ConfigManager, adapter *NewApiAdapter, req ProvisionRequest, expected *provisionPreview) (*ProvisionResult, error) {
	store.operations.Lock()
	defer store.operations.Unlock()
	account, found, err := store.Get(req.AccountUID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("[SiteAccess-Provision] 账号不存在: %s", req.AccountUID)
	}
	plan, err := prepareProvision(ctx, cm, adapter, account, req)
	if err != nil {
		if expected != nil {
			return nil, fmt.Errorf("%w: %v", errProvisionPreviewChanged, err)
		}
		return nil, err
	}
	if expected != nil && !plan.matchesPreview(expected) {
		return nil, errProvisionPreviewChanged
	}

	result := &ProvisionResult{AccountUID: account.UID, Protocol: plan.request.Protocol, Groups: make([]ProvisionGroupResult, 0, len(plan.groups))}
	configured := false
	var created []string
	site := adapterForAccount(account, adapter)
	for _, group := range plan.groups {
		groupResult := executeProvisionGroup(ctx, store, cm, site, account, plan.apiType, plan.serviceType, plan.request, group)
		result.Groups = append(result.Groups, groupResult)
		configured = configured || groupResult.Skipped == ""
		if groupResult.Skipped == "" && group.preview.ChannelAction == "create" {
			created = append(created, groupResult.ChannelName)
		}
	}
	if configured {
		if err := placeCreatedChannels(cm, plan.apiType, created, plan.request.Placement); err != nil {
			return result, fmt.Errorf("渠道已写入，但调整队列位置失败: %w", err)
		}
		if plan.preview.Routing != nil {
			if err := cm.ReplaceAgentModelFallbackPolicies(plan.request.Agent, plan.request.Protocol, plan.preview.Routing.After); err != nil {
				return result, err
			}
		}
		remembered := plan.request
		remembered.BindChannelUIDs = nil
		if err := rememberPlan(store, account.UID, remembered); err != nil {
			return result, err
		}
	}
	return result, nil
}

func resolveProvisionGroups(ctx context.Context, site siteAdapter, account SiteAccount, token string, req ProvisionRequest) ([]newApiResolvedGroup, error) {
	groupRatios, err := site.FetchGroups(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode)
	if err != nil {
		return nil, fmt.Errorf("[SiteAccess-Provision] 拉取分组失败: %s", accountDiagnostic(account, err))
	}

	// 显式选定/排除分组 → 逐组校验倍率
	selected := make(map[string]float64)
	excluded := make(map[string]bool, len(req.ExcludeGroups))
	for _, g := range req.ExcludeGroups {
		excluded[strings.TrimSpace(g)] = true
	}
	if len(req.Groups) > 0 {
		for _, name := range req.Groups {
			name = strings.TrimSpace(name)
			if excluded[name] {
				continue
			}
			ratio, ok := groupRatios[name]
			if !ok {
				return nil, fmt.Errorf("[SiteAccess-Provision] 分组 %q 不在账号可用分组中", name)
			}
			selected[name] = ratio
		}
	} else {
		for name, ratio := range groupRatios {
			if !excluded[name] {
				selected[name] = ratio
			}
		}
	}

	// 逐组解析：单分组模式复用守卫的单组校验；多分组走倍率阈值过滤。
	resolved := make([]newApiResolvedGroup, 0, len(selected))
	if len(req.Groups) > 0 {
		for name := range selected {
			group, err := resolveNewApiSingleProvisionGroup(selected, name, provisionMaxMultiplier(req.MaxMultiplier))
			if err != nil {
				return nil, fmt.Errorf("[SiteAccess-Provision] %w", err)
			}
			resolved = append(resolved, group)
		}
	} else {
		resolved, err = resolveNewApiProvisionGroups(selected, "", true, req.MaxMultiplier)
		if err != nil {
			return nil, fmt.Errorf("[SiteAccess-Provision] %w", err)
		}
	}

	sort.Slice(resolved, func(i, j int) bool {
		if resolved[i].Ratio != resolved[j].Ratio {
			return resolved[i].Ratio < resolved[j].Ratio
		}
		return resolved[i].Name < resolved[j].Name
	})
	return resolved, nil
}

func provisionMaxMultiplier(requested *float64) float64 {
	if requested == nil {
		return DefaultNewApiMaxGroupMultiplier
	}
	return *requested
}

// aProvisionGroup 执行单组接入，供定期补接沿用已授权计划。
func aProvisionGroup(ctx context.Context, store *AccountStore, cm *config.ConfigManager, adapter siteAdapter, account SiteAccount, apiType, serviceType string, req ProvisionRequest, group newApiResolvedGroup) ProvisionGroupResult {
	prepared := prepareManagedGroup(ctx, adapter, account, req, group)
	prepared.locateChannel(protocolChannels(cm, apiType), account, req.Protocol)
	result := executeProvisionGroup(ctx, store, cm, adapter, account, apiType, serviceType, req, prepared)
	if result.Skipped == "" && prepared.preview.ChannelAction == "create" {
		if err := placeCreatedChannels(cm, apiType, []string{result.ChannelName}, req.Placement); err != nil {
			result.Skipped = fmt.Sprintf("渠道已写入，但调整队列位置失败: %v", err)
		}
	}
	return result
}

func executeProvisionGroup(ctx context.Context, store *AccountStore, cm *config.ConfigManager, adapter siteAdapter, account SiteAccount, apiType, serviceType string, req ProvisionRequest, prepared preparedProvisionGroup) ProvisionGroupResult {
	preview := prepared.preview
	result := ProvisionGroupResult{Group: preview.Group, ChannelName: preview.ChannelName, KeyName: preview.KeyName, Skipped: preview.Skipped}
	if result.Skipped != "" {
		return result
	}
	token, err := account.plaintextAccessToken()
	if err != nil {
		result.Skipped = err.Error()
		return result
	}
	key, tokenID, imported := token, 0, account.CredentialMode == "key"
	result.Reused = imported
	if !imported {
		tokenID, key, result.Reused, result.KeyName, err = prepared.key.execute(ctx, adapter, account, token)
		if err != nil {
			result.Skipped = "建 Key 失败: " + accountDiagnostic(account, err)
			return result
		}
	}
	if prepared.bind {
		local, err := bindProvisionedChannel(cm, apiType, account, req.Protocol, prepared, tokenID, result.KeyName, key)
		if err != nil {
			result.Skipped = fmt.Sprintf("绑定已有渠道失败: %v", err)
			return result
		}
		key = local
	} else if err := writeProvisionedChannel(cm, apiType, serviceType, account, prepared, tokenID, key); err != nil {
		result.Skipped = fmt.Sprintf("写入渠道失败: %v", err)
		if !result.Reused {
			if deleteErr := adapter.DeleteToken(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, tokenID); deleteErr != nil {
				result.Skipped += fmt.Sprintf("；新建远端 Key 回收也失败: %s，请到站点后台手动删除 %s", accountDiagnostic(account, deleteErr), result.KeyName)
			}
		}
		return result
	}
	if err := recordProvisionedKey(store, account, req.Protocol, prepared.group, tokenID, result.KeyName, key, imported || prepared.key.selected); err != nil {
		result.Skipped = fmt.Sprintf("渠道已写入，但托管记录保存失败，请重试: %v", err)
		return result
	}
	RecordConfigured(store, account.UID, req.Protocol, prepared.group.Name)
	return result
}

// writeProvisionedChannel 使用预览计算的目标，渠道并发编辑仍由配置层快照保护。
func writeProvisionedChannel(cm *config.ConfigManager, apiType, serviceType string, account SiteAccount, plan preparedProvisionGroup, tokenID int, apiKey string) error {
	group := plan.group
	keyConfig := config.APIKeyConfig{Key: apiKey, QuotaGroup: account.UID + "/" + group.Name,
		SourceAccountUID: account.UID, SourceRemoteTokenID: tokenID}
	var multiplier *float64
	if account.CredentialMode != "key" {
		multiplier = &group.Ratio
	}
	if plan.target != nil {
		channel := plan.target.channel
		keys := make([]string, 0, len(channel.APIKeys)+1)
		found := false
		for _, k := range channel.APIKeys {
			if plan.previousFingerprint != "" && keyFingerprint(k) == plan.previousFingerprint && k != apiKey {
				continue
			}
			if k == apiKey {
				found = true
			}
			keys = append(keys, k)
		}
		if !found {
			keys = append(keys, apiKey)
		}
		configs := append([]config.APIKeyConfig(nil), channel.APIKeyConfigs...)
		for j := range configs {
			if configs[j].Key == apiKey {
				previous := configs[j]
				previous.QuotaGroup = keyConfig.QuotaGroup
				previous.SourceAccountUID, previous.SourceRemoteTokenID = keyConfig.SourceAccountUID, keyConfig.SourceRemoteTokenID
				keyConfig = previous
				configs = append(configs[:j], configs[j+1:]...)
				break
			}
		}
		configs = append(configs, keyConfig)
		_, err := updateProtocolChannel(cm, apiType, plan.target.index, config.UpstreamUpdate{APIKeys: keys, APIKeyConfigs: configs,
			ExpectedSiteSnapshot: &channel,
			SiteAccountUID:       &account.UID, SiteGroup: &group.Name, GroupMultiplier: config.OptionalMultiplier{Present: multiplier != nil, Value: multiplier},
			ModelMapping: plan.mapping, SupportedModels: withLocalExclusionRules(plan.supportedModels, channel.SupportedModels), ServiceType: &serviceType})
		return err
	}

	channel := config.UpstreamConfig{
		Name:            plan.preview.ChannelName,
		BaseURL:         account.BaseURL,
		SiteAccountUID:  account.UID,
		SiteGroup:       group.Name,
		GroupMultiplier: multiplier,
		APIKeys:         []string{apiKey},
		APIKeyConfigs:   []config.APIKeyConfig{keyConfig},
		ServiceType:     serviceType,
		Status:          "active",
		ModelMapping:    plan.mapping,
		SupportedModels: plan.supportedModels,
	}
	return addProtocolChannel(cm, apiType, channel)
}

// bindProvisionedChannel 把所选远端 Key 对应的已有渠道归属到账号分组：只写归属、分组、可信倍率与 Key 来源，
// 不改渠道模型、映射、其他 Key 或启用状态。返回渠道中实际保存的 Key 原文，供记录指纹。
func bindProvisionedChannel(cm *config.ConfigManager, apiType string, account SiteAccount, protocol string, plan preparedProvisionGroup, tokenID int, keyName, apiKey string) (string, error) {
	channel := plan.target.channel
	local := ""
	for _, key := range channel.APIKeys {
		if bareKey(key) == bareKey(apiKey) {
			local = key
			break
		}
	}
	if local == "" {
		for _, disabled := range channel.DisabledAPIKeys {
			if bareKey(disabled.Key) == bareKey(apiKey) {
				return "", fmt.Errorf("所选远端 Key 在渠道 %s 中已被拉黑，请先恢复后再绑定", channel.Name)
			}
		}
		return "", fmt.Errorf("所选远端 Key 不在渠道 %s 中", channel.Name)
	}
	meta := ProvisionedKeyMeta{Name: keyName, Group: plan.group.Name, TokenID: tokenID, Protocol: protocol, KeyFingerprint: keyFingerprint(local), Imported: true}
	ratio := plan.group.Ratio
	updates := config.UpstreamUpdate{
		APIKeyConfigs:        upsertBoundKeyConfig(append([]config.APIKeyConfig(nil), channel.APIKeyConfigs...), local, account, meta),
		ExpectedSiteSnapshot: &channel,
		SiteAccountUID:       &account.UID,
		SiteGroup:            &plan.group.Name,
	}
	if account.CredentialMode != "key" {
		updates.GroupMultiplier = config.OptionalMultiplier{Present: true, Value: &ratio}
	}
	if _, err := updateProtocolChannel(cm, apiType, plan.target.index, updates, channel.ChannelUID); err != nil {
		return "", err
	}
	return local, nil
}

// recordProvisionedKey 把远端 Key 元数据（含明文指纹，不含明文）记回账号。
// 记录失败返回给接入流程；重试会复用远端 Key 和本地渠道。
func recordProvisionedKey(store *AccountStore, account SiteAccount, protocol string, group newApiResolvedGroup, tokenID int, keyName, keyPlaintext string, imported bool) error {
	return store.Patch(account.UID, func(account *SiteAccount) error {
		meta := ProvisionedKeyMeta{
			Name:           keyName,
			Group:          group.Name,
			TokenID:        tokenID,
			Protocol:       protocol,
			KeyFingerprint: keyFingerprint(keyPlaintext),
			Imported:       imported,
		}
		keys := account.ProvisionedKeys[:0]
		for _, k := range account.ProvisionedKeys {
			if k.Protocol == protocol && k.Group == group.Name {
				continue
			}
			keys = append(keys, k)
		}
		account.ProvisionedKeys = append(keys, meta)
		return nil
	})
}

// Explicit ownership (including detach) wins over legacy URL/fingerprint matching.
func matchesAccountChannel(channel config.UpstreamConfig, account SiteAccount, group, fingerprint string, tokenID ...int) bool {
	matchesConfig := func(cfg config.APIKeyConfig) (matched, explicit bool) {
		if cfg.SiteDetached {
			return false, true
		}
		if cfg.SourceAccountUID == "" {
			return false, false
		}
		return cfg.SourceAccountUID == account.UID &&
			(len(tokenID) == 0 || cfg.SourceRemoteTokenID == 0 || cfg.SourceRemoteTokenID == tokenID[0]), true
	}
	if fingerprint != "" {
		for _, cfg := range channel.APIKeyConfigs {
			if keyFingerprint(cfg.Key) == fingerprint {
				if matched, explicit := matchesConfig(cfg); explicit {
					return matched
				}
				break
			}
		}
		for _, disabled := range channel.DisabledAPIKeys {
			if disabled.Config != nil && keyFingerprint(disabled.Key) == fingerprint {
				if matched, explicit := matchesConfig(*disabled.Config); explicit {
					return matched
				}
				break
			}
		}
	}
	if channel.SiteAccountUID != "" {
		return channel.SiteAccountUID == account.UID && channel.SiteGroup == group
	}
	if fingerprint == "" || NormalizeSiteURL(channel.BaseURL) != account.BaseURL {
		return false
	}
	for _, key := range channel.APIKeys {
		if keyFingerprint(key) == fingerprint {
			return true
		}
	}
	for _, key := range channel.DisabledAPIKeys {
		if keyFingerprint(key.Key) == fingerprint {
			return true
		}
	}
	return false
}

// withLocalExclusionRules 重新接入时用分组模型刷新白名单，但保留用户在渠道上添加的 ! 排除规则（禁用模型）。
// managed 为 nil 表示本次不改写 supportedModels，原样返回。
func withLocalExclusionRules(managed, existing []string) []string {
	if managed == nil {
		return nil
	}
	merged := append([]string{}, managed...)
	_, exclusions := config.SplitSupportedModelRules(existing)
	for _, pattern := range exclusions {
		rule := "!" + pattern
		if !slices.Contains(merged, rule) {
			merged = append(merged, rule)
		}
	}
	return merged
}

func protocolChannels(cfgManager *config.ConfigManager, apiType string) []config.UpstreamConfig {
	return channelsByProtocol(cfgManager.GetConfig(), apiType)
}

func channelsByProtocol(cfg config.Config, apiType string) []config.UpstreamConfig {
	switch apiType {
	case "Messages":
		return cfg.Upstream
	case "Chat":
		return cfg.ChatUpstream
	case "Responses":
		return cfg.ResponsesUpstream
	case "Gemini":
		return cfg.GeminiUpstream
	default:
		return nil
	}
}

func updateProtocolChannel(cfgManager *config.ConfigManager, apiType string, index int, updates config.UpstreamUpdate, expectedUID ...string) (bool, error) {
	switch apiType {
	case "Messages":
		return cfgManager.UpdateUpstream(index, updates, expectedUID...)
	case "Chat":
		return cfgManager.UpdateChatUpstream(index, updates, expectedUID...)
	case "Responses":
		return cfgManager.UpdateResponsesUpstream(index, updates, expectedUID...)
	case "Gemini":
		return cfgManager.UpdateGeminiUpstream(index, updates, expectedUID...)
	default:
		return false, fmt.Errorf("不支持的 apiType: %s", apiType)
	}
}
