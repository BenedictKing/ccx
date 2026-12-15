package siteaccess

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

var errProvisionPreviewChanged = errors.New("接入影响已变化，请重新预览并确认")

type provisionPreview struct {
	Protocol string                   `json:"protocol"`
	Groups   []provisionGroupPreview  `json:"groups"`
	Routing  *provisionRoutingPreview `json:"routing,omitempty"`
}

type provisionGroupPreview struct {
	Group         string   `json:"group"`
	Ratio         *float64 `json:"ratio,omitempty"`
	Models        []string `json:"models,omitempty"`
	KeyName       string   `json:"keyName"`
	RemoteTokenID int      `json:"remoteTokenId,omitempty"`
	ChannelName   string   `json:"channelName"`
	ChannelUID    string   `json:"channelUid,omitempty"`
	KeyAction     string   `json:"keyAction"`
	ChannelAction string   `json:"channelAction"`
	Skipped       string   `json:"skipped,omitempty"`
}

type provisionRoutingPreview struct {
	Agent    string                       `json:"agent"`
	Protocol string                       `json:"protocol"`
	Before   []config.ModelFallbackPolicy `json:"before"`
	After    []config.ModelFallbackPolicy `json:"after"`
}

type provisionPlan struct {
	request     ProvisionRequest
	apiType     string
	serviceType string
	groups      []preparedProvisionGroup
	preview     provisionPreview
}

func (p provisionPlan) matchesPreview(expected *provisionPreview) bool {
	return reflect.DeepEqual(&p.preview, expected)
}

type preparedProvisionGroup struct {
	group               newApiResolvedGroup
	key                 provisionKeyPlan
	mapping             map[string]string
	supportedModels     []string
	previousFingerprint string
	target              *provisionChannelTarget
	preview             provisionGroupPreview
}

type provisionChannelTarget struct {
	index   int
	channel config.UpstreamConfig
}

func prepareProvision(ctx context.Context, cm *config.ConfigManager, adapter *NewApiAdapter, account SiteAccount, req ProvisionRequest) (provisionPlan, error) {
	if err := applyAgentDefaults(&req); err != nil {
		return provisionPlan{}, err
	}
	req.Protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
	apiType, serviceType, err := provisionProtocolInfo(req.Protocol)
	if err != nil {
		return provisionPlan{}, err
	}
	selectedModels := make(map[string]bool, len(req.Models))
	for _, model := range req.Models {
		selectedModels[model] = true
	}
	for alias, target := range req.ModelMapping {
		if strings.TrimSpace(alias) == "" || !selectedModels[target] {
			return provisionPlan{}, fmt.Errorf("[SiteAccess-Provision] 模型映射 %q 的目标 %q 不在所选模型中", alias, target)
		}
	}
	plan := provisionPlan{request: req, apiType: apiType, serviceType: serviceType, preview: provisionPreview{
		Protocol: req.Protocol, Groups: []provisionGroupPreview{},
	}}
	token, err := account.plaintextAccessToken()
	if err != nil {
		return provisionPlan{}, err
	}
	if strings.TrimSpace(token) == "" {
		return provisionPlan{}, fmt.Errorf("账号缺少接入凭据")
	}
	if account.CredentialMode == "key" {
		plan.groups = append(plan.groups, preparedProvisionGroup{
			group: newApiResolvedGroup{Name: "imported"}, previousFingerprint: keyFingerprint(token),
			preview: provisionGroupPreview{Group: "imported", KeyName: "imported", KeyAction: "import", Models: req.Models},
			mapping: req.ModelMapping, supportedModels: groupSupportedModels(req.Models, req.ModelMapping),
		})
	} else {
		site := adapterForAccount(account, adapter)
		groups, err := resolveProvisionGroups(ctx, site, account, token, req)
		if err != nil {
			return provisionPlan{}, err
		}
		for _, group := range groups {
			plan.groups = append(plan.groups, prepareManagedGroup(ctx, site, account, req, group))
		}
	}
	// 远端查询可能较慢；完成后再读取当前渠道和路由规则，避免拿网络请求前的配置确认。
	cfg := cm.GetConfig()
	channels := channelsByProtocol(cfg, apiType)
	for i := range plan.groups {
		group := &plan.groups[i]
		group.locateChannel(channels, account, req.Protocol)
		plan.preview.Groups = append(plan.preview.Groups, group.preview)
		if group.preview.Skipped == "" && plan.preview.Routing == nil {
			plan.preview.Routing = previewAgentRouting(cfg, req)
		}
	}
	return plan, nil
}

func previewAgentRouting(cfg config.Config, req ProvisionRequest) *provisionRoutingPreview {
	if req.Agent == "" || req.Agent == "custom" {
		return nil
	}
	after := agentRoutingPolicies(req)
	keys := make(map[string]bool, len(after))
	for _, p := range after {
		keys[p.Protocol+":"+p.RequestModel] = true
	}
	before := []config.ModelFallbackPolicy{}
	for key, p := range cfg.ModelFallbackPolicies {
		if (p.Agent == req.Agent && p.Protocol == req.Protocol) || keys[key] {
			before = append(before, p)
		}
	}
	sort.Slice(before, func(i, j int) bool { return before[i].RequestModel < before[j].RequestModel })
	// 新计划无规则但旧规则仍在时也要预览，确认后清理同 Agent 的遗留规则。
	if len(after) == 0 && len(before) == 0 {
		return nil
	}
	return &provisionRoutingPreview{Agent: req.Agent, Protocol: req.Protocol, Before: before, After: after}
}

func (prepared *preparedProvisionGroup) locateChannel(channels []config.UpstreamConfig, account SiteAccount, protocol string) {
	group := prepared.group.Name
	for _, meta := range account.ProvisionedKeys {
		if meta.Protocol == protocol && meta.Group == group {
			prepared.previousFingerprint = meta.KeyFingerprint
			break
		}
	}
	name := ProvisionedChannelName(account.BaseURL, protocol, group)
	if prepared.preview.Skipped == "" {
		prepared.preview.ChannelAction = "create"
	}
	usedNames := make(map[string]bool, len(channels))
	for i, channel := range channels {
		// 逐 Key 的次要关联不能用来接管其他账号的整个渠道。
		if (channel.SiteAccountUID == "" || (channel.SiteAccountUID == account.UID && channel.SiteGroup == group)) &&
			matchesAccountChannel(channel, account, group, prepared.previousFingerprint) {
			prepared.preview.ChannelName = channel.Name
			if prepared.preview.Skipped == "" {
				prepared.target = &provisionChannelTarget{index: i, channel: channel}
				prepared.preview.ChannelAction = "update"
				prepared.preview.ChannelUID = channel.ChannelUID
			}
			return
		}
		usedNames[channel.Name] = true
	}
	if usedNames[name] {
		base := name + " / " + account.UID
		name = base
		for suffix := 2; usedNames[name]; suffix++ {
			name = fmt.Sprintf("%s / %d", base, suffix)
		}
	}
	prepared.preview.ChannelName = name
}

func prepareManagedGroup(ctx context.Context, site siteAdapter, account SiteAccount, req ProvisionRequest, group newApiResolvedGroup) preparedProvisionGroup {
	prepared := preparedProvisionGroup{group: group, preview: provisionGroupPreview{Group: group.Name, Ratio: &group.Ratio}}
	skip := func(message string) preparedProvisionGroup {
		prepared.preview.KeyAction, prepared.preview.ChannelAction, prepared.preview.Skipped = "skip", "skip", message
		return prepared
	}
	token, err := account.plaintextAccessToken()
	if err != nil {
		return skip(err.Error())
	}
	models, err := site.FetchGroupModels(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, group.Name)
	if errors.Is(err, ErrGroupModelsUnknown) {
		models, err = req.Models, nil
	}
	if err != nil {
		return skip("查询分组模型失败: " + accountDiagnostic(account, err))
	}
	if len(models) == 0 {
		return skip("分组无可用模型")
	}
	available := make(map[string]bool, len(models))
	for _, model := range models {
		available[model] = true
	}
	var groupModels []string
	for _, model := range req.Models {
		if available[model] {
			groupModels = append(groupModels, model)
		}
	}
	if len(groupModels) == 0 {
		return skip("分组不含任何目标模型")
	}
	prepared.preview.Models = groupModels
	prepared.mapping = make(map[string]string)
	for alias, target := range req.ModelMapping {
		if available[target] {
			prepared.mapping[alias] = target
		}
	}
	prepared.supportedModels = groupSupportedModels(groupModels, prepared.mapping)
	keyName := provisionedKeyName(req.Protocol, group.Name, groupModels)
	for _, meta := range account.ProvisionedKeys {
		// 保留旧版本为同名异组避让后记录的名称；模型变化仍会按新的模板重新选 Key。
		if meta.Protocol == req.Protocol && meta.Group == group.Name && !meta.Imported && strings.HasPrefix(meta.Name, keyName+"-") {
			keyName = meta.Name
			break
		}
	}
	prepared.key, err = selectProvisionKey(ctx, site, account, token, req.ExistingTokenIDs[group.Name], NewApiProvisionOptions{
		Name: keyName, Group: group.Name, Models: groupModels,
	})
	prepared.preview.KeyName = prepared.key.options.Name
	if err != nil {
		return skip("建 Key 失败: " + accountDiagnostic(account, err))
	}
	if prepared.key.existing != nil {
		prepared.preview.RemoteTokenID = prepared.key.existing.ID
	}
	prepared.preview.KeyAction = "create"
	if prepared.key.selected {
		prepared.preview.KeyAction = "selected"
	} else if prepared.key.existing != nil {
		prepared.preview.KeyAction = "reuse"
	}
	return prepared
}

func groupSupportedModels(models []string, mapping map[string]string) []string {
	supported := append([]string(nil), models...)
	for alias := range mapping {
		supported = append(supported, alias)
	}
	sort.Strings(supported)
	return slices.Compact(supported)
}
