package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func newSubagentRoutingTestManager(t *testing.T, cfg Config) *ConfigManager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.Close() })
	return cm
}

func TestSubagentRoutingDraftAndAtomicSave(t *testing.T) {
	cm := newSubagentRoutingTestManager(t, Config{ResponsesUpstream: []UpstreamConfig{
		{Name: "a", ChannelUID: "uid-a", Status: "active"},
		{Name: "b", ChannelUID: "uid-b", Status: "suspended"},
		{Name: "standby", ChannelUID: "uid-c", Status: "disabled"},
	}})
	view, err := cm.GetSubagentRouting("responses")
	if err != nil {
		t.Fatal(err)
	}
	if view.Activated || len(view.Policy.Channels) != 2 || len(view.Channels) != 2 {
		t.Fatalf("unexpected draft: %+v", view)
	}
	for _, channel := range view.Channels {
		if channel.ChannelUID == "uid-c" || channel.Status == "disabled" {
			t.Fatalf("备用池渠道不得出现在迁移草稿: %+v", channel)
		}
	}

	saved, err := cm.UpdateSubagentRouting("responses", view.Revision, SubagentRoutingPolicy{
		Channels: []SubagentRoutingChannel{{ChannelUID: "uid-b", Enabled: true}, {ChannelUID: "uid-a", Enabled: false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Activated || saved.Policy.Channels[0].ChannelUID != "uid-b" || saved.Channels[1].Enabled {
		t.Fatalf("unexpected saved policy: %+v", saved)
	}
	if _, err := cm.UpdateSubagentRouting("responses", view.Revision, saved.Policy); !errors.Is(err, ErrSubagentRoutingRevisionConflict) {
		t.Fatalf("过期 revision 应返回冲突，实际 %v", err)
	}
}

func TestRetiredSubagentModelFieldsDroppedOnLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	legacy := `{
		"upstream": [{"name": "a", "channelUid": "uid-a", "status": "active", "subagentModel": "sol"}],
		"responsesUpstream": [],
		"subagentRouting": {"messages": {"model": "luna", "channels": [{"channelUid": "uid-a", "enabled": true}]}}
	}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := NewConfigManager(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cm.Close() })
	if channels := cm.GetConfig().SubagentRouting["messages"].Channels; len(channels) != 1 || channels[0].ChannelUID != "uid-a" {
		t.Fatalf("退役字段不应影响渠道池: %+v", channels)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Upstream        []map[string]any          `json:"upstream"`
		SubagentRouting map[string]map[string]any `json:"subagentRouting"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Upstream[0]["subagentModel"]; ok {
		t.Fatal("加载后应重写配置并移除渠道级 subagentModel")
	}
	if _, ok := raw.SubagentRouting["messages"]["model"]; ok {
		t.Fatal("加载后应重写配置并移除策略 model")
	}
}

func TestRetiredSubagentModelWarningOnlyForNonEmptyValues(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"absent", `{"upstream":[{"name":"a"}]}`, false},
		{"empty", `{"upstream":[{"name":"a","subagentModel":" "}],"subagentRouting":{"chat":{"model":""}}}`, false},
		{"channel", `{"geminiUpstream":[{"name":"a","subagentModel":"sol"}]}`, true},
		{"policy", `{"subagentRouting":{"responses":{"model":"sol"}}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tt.raw), &raw); err != nil {
				t.Fatal(err)
			}
			if got := warnRetiredSubagentModels(raw); got != tt.want {
				t.Fatalf("warnRetiredSubagentModels = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSubagentRoutingViewExposesGroupMultiplier(t *testing.T) {
	free, ratio := 0.0, 0.04
	cm := newSubagentRoutingTestManager(t, Config{ChatUpstream: []UpstreamConfig{
		{Name: "free", ChannelUID: "uid-free", Status: "active", SiteGroup: "vip", GroupMultiplier: &free},
		{Name: "cheap", ChannelUID: "uid-cheap", Status: "active", GroupMultiplier: &ratio},
		{Name: "plain", ChannelUID: "uid-plain", Status: "active"},
	}})
	view, err := cm.GetSubagentRouting("chat")
	if err != nil {
		t.Fatal(err)
	}
	byUID := map[string]SubagentRoutingChannelView{}
	for _, channel := range view.Channels {
		byUID[channel.ChannelUID] = channel
	}
	tests := []struct {
		uid   string
		group string
		want  *float64
	}{
		{"uid-free", "vip", &free},
		{"uid-cheap", "", &ratio},
		{"uid-plain", "", nil},
	}
	for _, tt := range tests {
		got := byUID[tt.uid]
		if got.SiteGroup != tt.group || (got.GroupMultiplier == nil) != (tt.want == nil) || (tt.want != nil && *got.GroupMultiplier != *tt.want) {
			t.Fatalf("%s 分组倍率未透出: %+v", tt.uid, got)
		}
	}
}

func TestSubagentRoutingRejectsInvalidUIDAndCopiesSlices(t *testing.T) {
	cm := newSubagentRoutingTestManager(t, Config{Upstream: []UpstreamConfig{{Name: "a", ChannelUID: "uid-a", Status: "active"}}})
	view, err := cm.GetSubagentRouting("messages")
	if err != nil {
		t.Fatal(err)
	}
	_, err = cm.UpdateSubagentRouting("messages", view.Revision, SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{{ChannelUID: "uid-other", Enabled: true}}})
	if !errors.Is(err, ErrInvalidSubagentRouting) {
		t.Fatalf("跨协议 UID 应被拒绝，实际 %v", err)
	}
	_, err = cm.UpdateSubagentRouting("messages", view.Revision, SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{{ChannelUID: "uid-a"}, {ChannelUID: "uid-a"}}})
	if !errors.Is(err, ErrInvalidSubagentRouting) {
		t.Fatalf("重复 UID 应被拒绝，实际 %v", err)
	}
	policy := SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: true}}}
	if _, err := cm.UpdateSubagentRouting("messages", view.Revision, policy); err != nil {
		t.Fatal(err)
	}
	policy.Channels[0].Enabled = false
	if !cm.GetConfig().SubagentRouting["messages"].Channels[0].Enabled {
		t.Fatal("调用方切片不应修改已保存配置")
	}
}

func TestSubagentRoutingReloadAndDiskFailure(t *testing.T) {
	cm := newSubagentRoutingTestManager(t, Config{Upstream: []UpstreamConfig{{Name: "a", ChannelUID: "uid-a", Status: "active"}}})
	view, _ := cm.GetSubagentRouting("messages")
	_, err := cm.UpdateSubagentRouting("messages", view.Revision, view.Policy)
	if err != nil {
		t.Fatal(err)
	}
	path := cm.configFile
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["subagentRouting"].(map[string]any)["messages"].(map[string]any)["channels"].([]any)[0].(map[string]any)["enabled"] = false
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cm.loadConfig(); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := cm.GetSubagentRouting("messages")
	if reloaded.Policy.Channels[0].Enabled {
		t.Fatalf("热重载后参与开关未生效: %+v", reloaded.Policy.Channels)
	}

	cm.configFile = t.TempDir()
	_, err = cm.UpdateSubagentRouting("messages", reloaded.Revision, SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: true}}})
	if err == nil {
		t.Fatal("写盘失败应返回错误")
	}
	current, _ := cm.GetSubagentRouting("messages")
	if current.Policy.Channels[0].Enabled || current.Revision != reloaded.Revision {
		t.Fatalf("写盘失败不应发布半更新: %+v", current)
	}
}

func TestSubagentRoutingTracksAddedAndRemovedChannels(t *testing.T) {
	cm := newSubagentRoutingTestManager(t, Config{Upstream: []UpstreamConfig{{Name: "a", ChannelUID: "uid-a", Status: "active"}}})
	view, _ := cm.GetSubagentRouting("messages")
	if _, err := cm.UpdateSubagentRouting("messages", view.Revision, view.Policy); err != nil {
		t.Fatal(err)
	}
	if err := cm.AddUpstream(UpstreamConfig{Name: "b", BaseURL: "https://b.example", APIKeys: []string{"key"}, ServiceType: "claude"}); err != nil {
		t.Fatal(err)
	}
	cfg := cm.GetConfig()
	added := cfg.SubagentRouting["messages"].Channels[1]
	if added.ChannelUID != cfg.Upstream[0].ChannelUID || !added.Enabled {
		t.Fatalf("新增渠道应追加且默认开启: %+v", added)
	}
	if _, err := cm.RemoveUpstream(0); err != nil {
		t.Fatal(err)
	}
	channels := cm.GetConfig().SubagentRouting["messages"].Channels
	if len(channels) != 1 || channels[0].ChannelUID != "uid-a" {
		t.Fatalf("删除渠道应清理 UID 引用: %+v", channels)
	}
}

func TestSubagentRoutingDefaultsNewChannelsEnabledAndHidesStandby(t *testing.T) {
	cfg := Config{
		Upstream: []UpstreamConfig{
			{Name: "existing", ChannelUID: "uid-a", Status: "active"},
			{Name: "new", ChannelUID: "uid-b", Status: "active"},
			{Name: "standby", ChannelUID: "uid-c", Status: "disabled"},
		},
		SubagentRouting: map[string]SubagentRoutingPolicy{
			"messages": {Channels: []SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: false}}},
		},
	}
	cm := newSubagentRoutingTestManager(t, cfg)
	view, err := cm.GetSubagentRouting("messages")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Policy.Channels) != 2 || len(view.Channels) != 2 {
		t.Fatalf("视图应只包含两个非备用渠道: %+v", view)
	}
	for _, channel := range view.Channels {
		if channel.ChannelUID == "uid-c" || channel.Status == "disabled" {
			t.Fatalf("备用池渠道不得进入子代理视图: %+v", channel)
		}
		if channel.ChannelUID == "uid-b" && !channel.Enabled {
			t.Fatal("已激活策略中缺失的新渠道应默认开启")
		}
	}

	policy, apply := ResolveSubagentRouting(cfg, "messages", "subagent", "exact")
	if !apply || policy == nil || len(policy.Channels) != 2 {
		t.Fatalf("调度策略应补全新渠道并排除备用池: %+v", policy)
	}
	for _, channel := range policy.Channels {
		if channel.ChannelUID == "uid-c" {
			t.Fatal("备用池渠道不得补入调度策略")
		}
		if channel.ChannelUID == "uid-b" && !channel.Enabled {
			t.Fatal("调度策略中的新渠道应默认开启")
		}
	}
}

func TestResolveSubagentRoutingAppliesOnlyToExactPoolRoles(t *testing.T) {
	cfg := Config{
		Upstream:        []UpstreamConfig{{Name: "a", ChannelUID: "uid-a", BaseURL: "https://a.example", APIKeys: []string{"k"}, Status: "active"}},
		SubagentRouting: map[string]SubagentRoutingPolicy{"messages": {Channels: []SubagentRoutingChannel{{ChannelUID: "uid-a", Enabled: true}}}},
	}
	for _, tc := range []struct {
		role, confidence string
		wantApply        bool
	}{
		{"subagent", "exact", true},
		{"security_monitor", "exact", true},
		{"session_naming", "exact", true},
		{"subagent", "heuristic", false},
		{"main", "exact", false},
	} {
		policy, apply := ResolveSubagentRouting(cfg, "messages", tc.role, tc.confidence)
		if apply != tc.wantApply || policy == nil || len(policy.Channels) != 1 {
			t.Fatalf("role=%s/%s apply=%v policy=%+v", tc.role, tc.confidence, apply, policy)
		}
	}
}

func TestSubagentRoutingRevisionIgnoresRuntimeOnlyFields(t *testing.T) {
	base := Config{ResponsesUpstream: []UpstreamConfig{{Name: "a", ChannelUID: "uid-a", Status: "active", APIKeys: []string{"k1"}}}}
	revision := SubagentRoutingRevision(base, "responses")

	runtime := base.deepCopy()
	runtime.ResponsesUpstream[0].APIKeys = []string{"k1", "k2"}
	runtime.ResponsesUpstream[0].BaseURL = "https://changed.example"
	if got := SubagentRoutingRevision(runtime, "responses"); got != revision {
		t.Fatal("Key/地址等与子代理视图无关的字段不应改变 revision")
	}
	for name, mutate := range map[string]func(*UpstreamConfig){
		"name":     func(u *UpstreamConfig) { u.Name = "renamed" },
		"status":   func(u *UpstreamConfig) { u.Status = "disabled" },
		"priority": func(u *UpstreamConfig) { u.Priority = 9 },
		"group":    func(u *UpstreamConfig) { u.SiteGroup = "vip" },
	} {
		changed := base.deepCopy()
		mutate(&changed.ResponsesUpstream[0])
		if SubagentRoutingRevision(changed, "responses") == revision {
			t.Fatalf("%s 变化应改变 revision", name)
		}
	}
}

func TestSubagentRoutingSavePreservesStandbyEntries(t *testing.T) {
	cm := newSubagentRoutingTestManager(t, Config{ResponsesUpstream: []UpstreamConfig{
		{Name: "a", ChannelUID: "uid-a", Status: "active", APIKeys: []string{"k"}},
		{Name: "standby", ChannelUID: "uid-s", Status: "active", APIKeys: []string{"k"}},
		{Name: "b", ChannelUID: "uid-b", Status: "active", APIKeys: []string{"k"}},
	}})
	view, err := cm.GetSubagentRouting("responses")
	if err != nil {
		t.Fatal(err)
	}
	view, err = cm.UpdateSubagentRouting("responses", view.Revision, SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{
		{ChannelUID: "uid-a", Enabled: true}, {ChannelUID: "uid-s", Enabled: false}, {ChannelUID: "uid-b", Enabled: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := cm.SetResponsesChannelStatus(1, "disabled"); err != nil {
		t.Fatal(err)
	}
	view, err = cm.GetSubagentRouting("responses")
	if err != nil {
		t.Fatal(err)
	}
	// 面板只提交可见渠道并交换顺序；备用池条目保留原参与状态与相对位置。
	if _, err := cm.UpdateSubagentRouting("responses", view.Revision, SubagentRoutingPolicy{Channels: []SubagentRoutingChannel{
		{ChannelUID: "uid-b", Enabled: true}, {ChannelUID: "uid-a", Enabled: true},
	}}); err != nil {
		t.Fatal(err)
	}
	policy, _ := SubagentRoutingForConfig(cm.GetConfig(), "responses")
	want := []SubagentRoutingChannel{{ChannelUID: "uid-b", Enabled: true}, {ChannelUID: "uid-s", Enabled: false}, {ChannelUID: "uid-a", Enabled: true}}
	if len(policy.Channels) != len(want) {
		t.Fatalf("unexpected policy: %+v", policy.Channels)
	}
	for i := range want {
		if policy.Channels[i] != want[i] {
			t.Fatalf("unexpected policy: %+v", policy.Channels)
		}
	}
	if err := cm.SetResponsesChannelStatus(1, "active"); err != nil {
		t.Fatal(err)
	}
	view, err = cm.GetSubagentRouting("responses")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Channels) != 3 || view.Channels[1].ChannelUID != "uid-s" || view.Channels[1].Enabled {
		t.Fatalf("移出备用池后应沿用原设置: %+v", view.Channels)
	}
}
