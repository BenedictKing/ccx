package conversation

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSuccessfulChannelProvenanceSurvivesStreamingAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversation_state.json")
	tracker := NewConversationTracker(time.Hour, 24*time.Hour, path)
	tracker.Track("responses", "child", "astra", 0, "source", "", "hello", 1, "subagent")
	source := SuccessfulChannel{
		ChannelEntry: ChannelEntry{ChannelIndex: 0, ChannelName: "source"},
		ChannelUID:   "uid-source", RequestModel: "sol", Model: "cheap-actual",
		BaseURL: "https://source.example", ServiceType: "responses",
	}
	tracker.RecordSuccessfulChannel("responses", "child", "subagent", source)
	tracker.TrackWithStatus("responses", "child", "astra", 1, "trying", "", "continue", 2, "subagent", "streaming")
	tracker.Stop()
	restored := NewConversationTracker(time.Hour, 24*time.Hour, path)
	defer restored.Stop()
	got, ok := restored.GetSuccessfulChannel("responses", "child", "subagent")
	if !ok || got != source {
		t.Fatalf("成功模型和来源未完整恢复: %+v", got)
	}
	if _, ok := restored.GetSuccessfulChannel("responses", "child", "main"); ok {
		t.Fatal("成功来源跨角色串用")
	}
}

func TestTrackSameChannelKeepsFullSuccessfulSource(t *testing.T) {
	tracker := NewConversationTracker(time.Hour, 24*time.Hour)
	defer tracker.Stop()
	tracker.Track("responses", "child", "astra", 0, "source", "", "hello", 1, "subagent")
	source := SuccessfulChannel{
		ChannelEntry: ChannelEntry{ChannelIndex: 0, ChannelName: "source"},
		ChannelUID:   "uid-source", RequestModel: "astra", Model: "cheap-actual",
		BaseURL: "https://source.example", ServiceType: "responses",
	}
	tracker.RecordSuccessfulChannel("responses", "child", "subagent", source)
	// compact 等只追踪会话的调用落在同一渠道时，不得把完整来源降级为缺字段条目。
	tracker.Track("responses", "child", "astra", 0, "source", "", "", 0, "subagent")
	if got, _ := tracker.GetSuccessfulChannel("responses", "child", "subagent"); got != source {
		t.Fatalf("同渠道追踪降级了成功来源: %+v", got)
	}
	tracker.Track("responses", "child", "astra", 1, "other", "", "", 0, "subagent")
	if got, _ := tracker.GetSuccessfulChannel("responses", "child", "subagent"); got.ChannelName != "other" || got.ChannelUID != "" {
		t.Fatalf("换渠道后应记录新的基础来源: %+v", got)
	}
}

func TestSuccessfulChannelSeparatesAuxiliaryRoles(t *testing.T) {
	tracker := NewConversationTracker(time.Hour, 24*time.Hour)
	defer tracker.Stop()
	tracker.Track("responses", "user", "astra", 0, "main", "", "hello", 1, "main")
	main := SuccessfulChannel{ChannelEntry: ChannelEntry{ChannelIndex: 0, ChannelName: "main"}, ChannelUID: "uid-main", Model: "m"}
	tracker.RecordSuccessfulChannel("responses", "user", "", main)
	for _, role := range []string{"security_monitor", "session_naming"} {
		tracker.RecordSuccessfulChannel("responses", "user", role, SuccessfulChannel{ChannelEntry: ChannelEntry{ChannelIndex: 1, ChannelName: role}, ChannelUID: "uid-" + role, Model: "m"})
	}
	if got, _ := tracker.GetSuccessfulChannel("responses", "user", "main"); got != main {
		t.Fatalf("旁路角色覆盖了主对话来源: %+v", got)
	}
	for _, role := range []string{"security_monitor", "session_naming"} {
		if got, ok := tracker.GetSuccessfulChannel("responses", "user", role); !ok || got.ChannelUID != "uid-"+role {
			t.Fatalf("role=%s 来源未隔离: %+v", role, got)
		}
	}
}
