package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/conversation"
)

func TestSubagentRoutingUsesIndependentUIDOrderAndExcludesStandby(t *testing.T) {
	cfg := config.Config{ChatUpstream: []config.UpstreamConfig{
		{Name: "ordinary-disabled", ChannelUID: "uid-a", BaseURL: "https://a.example", APIKeys: []string{"a"}, Status: "disabled", Priority: 0, ModelMapping: map[string]string{"astra": "actual-a"}},
		{Name: "subagent-first", ChannelUID: "uid-b", BaseURL: "https://b.example", APIKeys: []string{"b"}, Status: "active", Priority: 2, ModelMapping: map[string]string{"astra": "actual-b"}},
		{Name: "main-first", ChannelUID: "uid-c", BaseURL: "https://c.example", APIKeys: []string{"c"}, Status: "active", Priority: 1},
	}}
	s, cleanup := createTestScheduler(t, cfg)
	defer cleanup()
	policy := &config.SubagentRoutingPolicy{Channels: []config.SubagentRoutingChannel{
		{ChannelUID: "uid-b", Enabled: true}, {ChannelUID: "uid-a", Enabled: true}, {ChannelUID: "uid-c", Enabled: false},
	}}
	result, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		Kind: ChannelKindChat, Model: "astra", AgentRole: "subagent", AgentConfidence: "exact",
		SubagentRouting: policy, ApplySubagentRouting: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ChannelIndex != 1 || config.RedirectModel("astra", result.Upstream) != "actual-b" {
		t.Fatalf("子代理应使用独立顺序和映射，实际 channel=%d upstream=%+v", result.ChannelIndex, result.Upstream)
	}
	_, err = s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		Kind: ChannelKindChat, Model: "astra", AgentRole: "subagent", AgentConfidence: "exact",
		SubagentRouting: policy, ApplySubagentRouting: true, FailedChannels: map[int]bool{1: true},
	})
	if err == nil {
		t.Fatal("唯一剩余候选在备用池时，子代理应明确失败而不是选择备用渠道")
	}
	main, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		Kind: ChannelKindChat, Model: "astra", AgentRole: "main", SubagentRouting: policy,
	})
	if err != nil {
		t.Fatal(err)
	}
	if main.ChannelIndex != 2 {
		t.Fatalf("主代理应继续使用普通渠道，实际 %d", main.ChannelIndex)
	}
}

func TestSubagentRoutingRequiresExactRole(t *testing.T) {
	cfg := config.Config{
		ChatUpstream:    []config.UpstreamConfig{{Name: "main", ChannelUID: "uid-a", BaseURL: "https://a.example", APIKeys: []string{"a"}, Status: "active"}},
		SubagentRouting: map[string]config.SubagentRoutingPolicy{"chat": {Channels: []config.SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: true}}}},
	}
	s, cleanup := createTestScheduler(t, cfg)
	defer cleanup()
	policy, apply := s.ResolveSubagentRouting(ChannelKindChat, "subagent", "heuristic")
	if policy == nil || apply {
		t.Fatal("启发式角色不得应用子代理策略")
	}
	result, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		Kind: ChannelKindChat, Model: "astra", AgentRole: "subagent", AgentConfidence: "heuristic", SubagentRouting: policy, ApplySubagentRouting: apply,
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.RedirectModel("astra", result.Upstream) != "astra" {
		t.Fatalf("启发式请求应保持原请求模型: %+v", result.Upstream)
	}
}

func TestSubagentRoutingRejectsEmptyPool(t *testing.T) {
	cfg := config.Config{ChatUpstream: []config.UpstreamConfig{{Name: "main", ChannelUID: "uid-a", BaseURL: "https://a.example", APIKeys: []string{"a"}, Status: "active"}}}
	s, cleanup := createTestScheduler(t, cfg)
	defer cleanup()
	_, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		Kind: ChannelKindChat, Model: "astra", AgentRole: "subagent", AgentConfidence: "exact",
		SubagentRouting: &config.SubagentRoutingPolicy{Channels: []config.SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: false}}}, ApplySubagentRouting: true,
	})
	if err == nil {
		t.Fatal("全部子代理渠道关闭时应明确失败")
	}
}

func TestEncryptedContinuationKeepsRequestModelOnSuccessfulChannel(t *testing.T) {
	cfg := config.Config{ResponsesUpstream: []config.UpstreamConfig{
		{Name: "new", ChannelUID: "uid-a", BaseURL: "https://a.example", APIKeys: []string{"a"}, Status: "active", Priority: 0},
		{Name: "source", ChannelUID: "uid-b", BaseURL: "https://b.example", APIKeys: []string{"b"}, Status: "active", Priority: 1, ModelMapping: map[string]string{"astra": "original-actual", "sol": "new-actual"}},
	}}
	s, cleanup := createTestScheduler(t, cfg)
	defer cleanup()
	tracker := conversation.NewConversationTracker(time.Hour, 24*time.Hour)
	defer tracker.Stop()
	tracker.Track("responses", "user", "astra", 1, "source", "", "child", 1, "subagent")
	s.SetConversationTracker(tracker)
	s.RecordSuccessfulResponse("user", "astra", "subagent", 1, s.configManager.GetConfig().ResponsesUpstream[1].Clone(), "original-actual", "https://b.example", false)
	policy := &config.SubagentRoutingPolicy{Channels: []config.SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: true}, {ChannelUID: "uid-b", Enabled: true}}}
	result, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		UserID: "user", Kind: ChannelKindResponses, Model: "astra", AgentRole: "subagent", AgentConfidence: "exact",
		SubagentRouting: policy, ApplySubagentRouting: true, PreserveTraceAffinity: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ChannelIndex != 1 || config.RedirectModel("astra", result.Upstream) != "original-actual" {
		t.Fatalf("加密续聊应保持成功来源和原模型，实际 channel=%d model=%s", result.ChannelIndex, config.RedirectModel("astra", result.Upstream))
	}
	// 客户端续轮换了请求模型，密文仍须发往成功来源的实际模型。
	switched, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{
		UserID: "user", Kind: ChannelKindResponses, Model: "sol", AgentRole: "subagent", AgentConfidence: "exact",
		SubagentRouting: policy, ApplySubagentRouting: true, PreserveTraceAffinity: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if switched.ChannelIndex != 1 || config.RedirectModel("sol", switched.Upstream) != "original-actual" {
		t.Fatalf("加密续聊换请求模型后不应改发其他模型，实际 channel=%d model=%s", switched.ChannelIndex, config.RedirectModel("sol", switched.Upstream))
	}
}

// 显式 X-Channel 不享有绕过权：暂停、无 Key 的渠道直接拒绝并给出原因。
func TestChannelPinRejectsUnavailableChannel(t *testing.T) {
	cfg := config.Config{Upstream: []config.UpstreamConfig{
		{Name: "paused", ChannelUID: "uid-paused", BaseURL: "https://a.example", APIKeys: []string{"a"}, Status: "suspended"},
		{Name: "active", ChannelUID: "uid-active", BaseURL: "https://b.example", APIKeys: []string{"b"}, Status: "active"},
		{Name: "keyless", ChannelUID: "uid-keyless", BaseURL: "https://c.example", Status: "active"},
	}}
	cases := []struct {
		channel    string
		wantReason string
	}{
		{channel: "paused", wantReason: "inactive_status"},
		// 配置加载会把无 Key 渠道自动置为 suspended，因此同样按暂停拒绝
		{channel: "keyless", wantReason: "inactive_status"},
		{channel: "active"},
	}
	for _, tc := range cases {
		t.Run(tc.channel, func(t *testing.T) {
			s, done := createTestScheduler(t, cfg)
			defer done()
			result, err := s.SelectChannelWithOptions(context.Background(), SelectionOptions{Kind: ChannelKindMessages, Model: "sonnet", ChannelName: tc.channel})
			if tc.wantReason == "" {
				if err != nil || result.Upstream.Name != tc.channel || result.Reason != "channel_pin" {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("指定不可用渠道 %s 却被选中: %s", tc.channel, result.Upstream.Name)
			}
			if !strings.Contains(err.Error(), tc.wantReason) {
				t.Fatalf("错误未说明原因 %s: %v", tc.wantReason, err)
			}
		})
	}
}
