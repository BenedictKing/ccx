package siteaccess

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
)

// applyAgentDefaults 只确定协议；目标模型按原名透传，映射只保留用户显式填写的跨模型改写。
func applyAgentDefaults(req *ProvisionRequest) error {
	if req.MaxAttempts < 0 || req.MaxAttempts > 30 || req.MaxWaitSeconds < 0 || req.MaxWaitSeconds > 300 {
		return fmt.Errorf("重试次数须为 1–30，重试窗口须为 1–300 秒")
	}
	models := make([]string, 0, len(req.Models))
	seen := map[string]bool{}
	for _, model := range req.Models {
		model = strings.TrimSpace(model)
		if model != "" && !seen[model] {
			models = append(models, model)
			seen[model] = true
		}
	}
	req.Models = models
	if len(models) == 0 {
		return fmt.Errorf("请至少选择一个目标模型")
	}
	switch req.Agent {
	case "", "custom":
	case "claude":
		req.Protocol = "messages"
	case "codex":
		req.Protocol = "responses"
	case "opencode":
		if req.Protocol == "" {
			req.Protocol = "chat"
		}
	default:
		return fmt.Errorf("不支持的 Agent")
	}
	mapping := make(map[string]string, len(req.ModelMapping))
	for from, to := range req.ModelMapping {
		// 同名映射等同于透传，旧计划遗留的 A → A 一并清理。
		if from != to {
			mapping[from] = to
		}
	}
	req.ModelMapping = mapping
	return nil
}

func agentRoutingPolicies(req ProvisionRequest) []config.ModelFallbackPolicy {
	if req.Agent == "" || req.Agent == "custom" {
		return nil
	}
	attempts, wait := req.MaxAttempts, req.MaxWaitSeconds
	if attempts == 0 {
		attempts = 6
	}
	if wait == 0 {
		wait = 90
	}
	fallbackOrder := func(target string) []string {
		if req.AllowModelFallback {
			if i := slices.Index(req.Models, target); i >= 0 {
				return append([]string(nil), req.Models[i:]...)
			}
		}
		return []string{target}
	}
	policies := make([]config.ModelFallbackPolicy, 0, len(req.ModelMapping)+len(req.Models))
	add := func(from string, order []string) {
		policies = append(policies, config.ModelFallbackPolicy{Agent: req.Agent, Protocol: req.Protocol, RequestModel: from, Models: order, MaxAttempts: attempts, MaxWaitSeconds: wait})
	}
	for from, target := range req.ModelMapping {
		add(from, fallbackOrder(target))
	}
	// 直连模型默认透传，不生成规则；仅在用户开启备用模型且后面还有可回退模型时，才需要规则承载回退顺序。
	if req.AllowModelFallback {
		for _, model := range req.Models[:len(req.Models)-1] {
			if _, mapped := req.ModelMapping[model]; !mapped {
				add(model, fallbackOrder(model))
			}
		}
	}
	sort.Slice(policies, func(i, j int) bool { return policies[i].RequestModel < policies[j].RequestModel })
	return policies
}

func fetchInferenceModels(ctx context.Context, account SiteAccount) ([]string, error) {
	key, err := account.plaintextAccessToken()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, account.BaseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("模型列表查询失败，可手动输入模型")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型列表 HTTP %d，可手动输入模型", resp.StatusCode)
	}
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("模型列表格式不支持，可手动输入模型")
	}
	models := make([]string, 0, len(result.Data))
	for _, m := range result.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

type provisionKeyPlan struct {
	options  NewApiProvisionOptions
	existing *NewApiToken
	selected bool
}

func selectProvisionKey(ctx context.Context, adapter siteAdapter, account SiteAccount, token string, existingID int, opts NewApiProvisionOptions) (provisionKeyPlan, error) {
	choice := provisionKeyPlan{options: opts, selected: existingID != 0}
	if existingID == 0 {
		name, existing, err := adapter.findProvisionKey(ctx, account, token, opts)
		choice.options.Name, choice.existing = name, existing
		return choice, err
	}
	items, err := adapter.ListAllTokens(ctx, account, token)
	if err != nil {
		return choice, err
	}
	for _, item := range items {
		if item.ID != existingID {
			continue
		}
		choice.options.Name = item.Name
		if item.Group != opts.Group || (item.Status != 0 && item.Status != 1) {
			return choice, fmt.Errorf("已有 Key 的分组或状态不符合接入条件")
		}
		if !newApiTokenSupportsModels(item, opts.Models) {
			return choice, fmt.Errorf("已有 Key 未授权所选目标模型")
		}
		choice.existing = &item
		return choice, nil
	}
	return choice, fmt.Errorf("选择的远端 Key 不存在")
}

func (choice provisionKeyPlan) execute(ctx context.Context, adapter siteAdapter, account SiteAccount, token string) (int, string, bool, string, error) {
	if choice.existing == nil {
		id, key, name, err := adapter.createProvisionKey(ctx, account, token, choice.options)
		if err != nil && id > 0 {
			// 远端已建出但无法取回可用明文（如令牌缺 api_key:reveal）时立即回收，
			// 避免站点残留孤儿 Key，且重试时不会卡在复用同名 Key。
			if deleteErr := adapter.DeleteToken(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, id); deleteErr != nil {
				err = fmt.Errorf("%w；新建远端 Key 回收失败: %v，请到站点后台手动删除 %s", err, deleteErr, name)
			} else {
				id = 0
			}
		}
		return id, key, false, name, err
	}
	item := *choice.existing
	plain := item.Key
	if plain == "" || IsMaskedNewApiKey(plain) {
		var err error
		plain, err = adapter.GetTokenKey(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, item.ID)
		if err != nil {
			return item.ID, "", true, item.Name, err
		}
	}
	if plain == "" || IsMaskedNewApiKey(plain) {
		return item.ID, "", true, item.Name, fmt.Errorf("远端未返回完整 Key，请在站点后台获取后导入")
	}
	if account.SiteType == "newapi" {
		plain = normalizeNewApiPlaintextKey(plain)
	}
	return item.ID, plain, true, item.Name, nil
}

func provisionOrImportKey(ctx context.Context, adapter siteAdapter, account SiteAccount, token string, existingID int, opts NewApiProvisionOptions) (int, string, bool, string, error) {
	choice, err := selectProvisionKey(ctx, adapter, account, token, existingID, opts)
	if err != nil {
		if choice.existing != nil {
			return choice.existing.ID, "", true, choice.options.Name, err
		}
		return 0, "", false, choice.options.Name, err
	}
	return choice.execute(ctx, adapter, account, token)
}

func newApiTokenSupportsModels(token NewApiToken, models []string) bool {
	if !token.ModelLimitsEnabled {
		return true
	}
	allowed := map[string]bool{}
	for _, model := range strings.Split(token.ModelLimits, ",") {
		allowed[strings.TrimSpace(model)] = true
	}
	for _, model := range models {
		if !allowed[model] {
			return false
		}
	}
	return true
}
