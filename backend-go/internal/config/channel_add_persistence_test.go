package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// 保存函数会补齐所有协议的旧 UID；这项副作用也必须和新增一起发布。
func TestChannelAddIsolatesLegacyUIDs(t *testing.T) {
	for _, tc := range []struct {
		protocol string
		add      func(*ConfigManager, UpstreamConfig) error
	}{
		{"messages", func(cm *ConfigManager, u UpstreamConfig) error { return cm.AddUpstream(u) }},
		{"responses", func(cm *ConfigManager, u UpstreamConfig) error { return cm.AddResponsesUpstream(u) }},
		{"chat", func(cm *ConfigManager, u UpstreamConfig) error { return cm.AddChatUpstream(u) }},
		{"gemini", func(cm *ConfigManager, u UpstreamConfig) error { return cm.AddGeminiUpstream(u) }},
		{"images", (*ConfigManager).AddImagesUpstream},
		{"vectors", (*ConfigManager).AddVectorsUpstream},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "missing")
			cm := &ConfigManager{
				configFile: filepath.Join(dir, "config.json"),
				config: Config{
					Upstream: []UpstreamConfig{{}}, ResponsesUpstream: []UpstreamConfig{{}},
					ChatUpstream: []UpstreamConfig{{}}, GeminiUpstream: []UpstreamConfig{{}},
					ImagesUpstream: []UpstreamConfig{{}}, VectorsUpstream: []UpstreamConfig{{}},
				},
			}
			before := cm.GetConfig()
			newChannel := UpstreamConfig{Name: "new", APIKeys: []string{"test-key"}}
			if err := tc.add(cm, newChannel); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing directory: %v", err)
			}
			if !reflect.DeepEqual(before, cm.GetConfig()) {
				t.Fatal("new channel or generated legacy UIDs leaked on write failure")
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := tc.add(cm, newChannel); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(cm.configFile)
			if err != nil {
				t.Fatal(err)
			}
			var disk Config
			if err := json.Unmarshal(data, &disk); err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, protocol := range []string{"messages", "responses", "chat", "gemini", "images", "vectors"} {
				live := UpstreamsForProtocol(cm.config, protocol)
				saved := UpstreamsForProtocol(disk, protocol)
				if len(live) != len(saved) {
					t.Fatalf("%s: live=%d saved=%d", protocol, len(live), len(saved))
				}
				for i, ch := range live {
					if ch.ChannelUID == "" || ch.ChannelUID != saved[i].ChannelUID || seen[ch.ChannelUID] {
						t.Fatalf("%s[%d]: missing, duplicate or unpersisted UID", protocol, i)
					}
					seen[ch.ChannelUID] = true
				}
			}
			if len(seen) != 7 {
				t.Fatalf("published %d UIDs, want six legacy channels and one new channel", len(seen))
			}
		})
	}
}
