package siteaccess

import (
	"context"
	"slices"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

func provisionedResponsesByGroup(cm *config.ConfigManager) map[string]config.UpstreamConfig {
	channels := map[string]config.UpstreamConfig{}
	for _, channel := range cm.GetConfig().ResponsesUpstream {
		channels[channel.SiteGroup] = channel
	}
	return channels
}

func TestProvisionProtocol_PassesModelsThroughWithoutAgentAlias(t *testing.T) {
	for _, tc := range []struct {
		agent, protocol, alias string
	}{
		{"codex", "responses", "sol"},
		{"claude", "messages", "claude"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			site, uid, store, cm, adapter := newProvisionTestDeps(t)
			site.mu.Lock()
			site.models["default"] = []string{"gpt-6.3-astra", tc.alias}
			site.mu.Unlock()
			result, err := ProvisionProtocol(context.Background(), store, cm, adapter, ProvisionRequest{
				AccountUID: uid, Agent: tc.agent, Groups: []string{"default"}, Models: []string{"gpt-6.3-astra"},
			})
			if err != nil || result.Groups[0].Skipped != "" {
				t.Fatalf("接入失败: result=%+v err=%v", result, err)
			}
			cfg := cm.GetConfig()
			channels := cfg.ResponsesUpstream
			if tc.protocol == "messages" {
				channels = cfg.Upstream
			}
			if len(channels) != 1 {
				t.Fatalf("渠道数量不符: %+v", channels)
			}
			channel := channels[0]
			if _, exists := channel.ModelMapping[tc.alias]; exists || slices.Contains(channel.SupportedModels, tc.alias) {
				t.Fatalf("不应自动添加 Agent 别名 %q: %+v", tc.alias, channel)
			}
			if len(channel.ModelMapping) != 0 || !slices.Contains(channel.SupportedModels, "gpt-6.3-astra") {
				t.Fatalf("目标模型应原名透传，不生成映射: %+v", channel)
			}
			for _, model := range []string{tc.alias, "gpt-6.3-astra"} {
				if policy := cm.ResolveModelFallbackPolicy(tc.protocol, model); policy != nil {
					t.Fatalf("未开启备用模型时不应生成路由规则: %+v", policy)
				}
			}
		})
	}
}

func TestProvisionProtocol_KeepsExplicitAgentAliasMapping(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	site.mu.Lock()
	site.models["default"] = []string{"gpt-6.3-astra", "sol"}
	site.mu.Unlock()
	result, err := ProvisionProtocol(context.Background(), store, cm, adapter, ProvisionRequest{
		AccountUID: uid, Agent: "codex", Protocol: "responses", Groups: []string{"default"},
		Models: []string{"gpt-6.3-astra"}, ModelMapping: map[string]string{"sol": "gpt-6.3-astra"},
	})
	if err != nil || result.Groups[0].Skipped != "" {
		t.Fatalf("接入失败: result=%+v err=%v", result, err)
	}
	channel := provisionedResponsesByGroup(cm)["default"]
	policy := cm.ResolveModelFallbackPolicy("responses", "sol")
	if channel.ModelMapping["sol"] != "gpt-6.3-astra" || policy == nil || !slices.Equal(policy.Models, []string{"gpt-6.3-astra"}) {
		t.Fatalf("显式映射未生效: channel=%+v policy=%+v", channel, policy)
	}
}

func TestAgentRoutingPolicies_OnlyMappingsAndFallback(t *testing.T) {
	base := ProvisionRequest{Agent: "codex", Protocol: "responses", Models: []string{"model-a", "model-b"}}
	if err := applyAgentDefaults(&base); err != nil {
		t.Fatal(err)
	}
	if policies := agentRoutingPolicies(base); len(policies) != 0 {
		t.Fatalf("透传模型不应生成规则: %+v", policies)
	}

	fallback := base
	fallback.AllowModelFallback = true
	policies := agentRoutingPolicies(fallback)
	if len(policies) != 1 || policies[0].RequestModel != "model-a" || !slices.Equal(policies[0].Models, []string{"model-a", "model-b"}) {
		t.Fatalf("备用模型规则不符: %+v", policies)
	}

	legacy := ProvisionRequest{Agent: "codex", Models: []string{"model-a"}, ModelMapping: map[string]string{"model-a": "model-a", "sol": "model-a"}}
	if err := applyAgentDefaults(&legacy); err != nil {
		t.Fatal(err)
	}
	if _, exists := legacy.ModelMapping["model-a"]; exists || legacy.ModelMapping["sol"] != "model-a" {
		t.Fatalf("应清理同名映射并保留显式映射: %+v", legacy.ModelMapping)
	}
}
