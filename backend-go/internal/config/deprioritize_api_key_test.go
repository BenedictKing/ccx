package config

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDeprioritizeAPIKeyFailureAndRetry(t *testing.T) {
	const key = "secret-for-test-123"
	protocols := []string{"messages", "responses", "chat", "images"}
	for first, protocol := range protocols {
		t.Run(protocol, func(t *testing.T) {
			cm := &ConfigManager{selfWriteSum: "old"}
			for i, label := range []string{"Messages", "Responses", "Chat", "Images", "Gemini", "Vectors"} {
				channels := []UpstreamConfig{{Name: "already-last", APIKeys: []string{"other", key}}}
				if i >= first {
					channels = append(channels, UpstreamConfig{Name: "selected", APIKeys: []string{key, "a", key, "b"}})
				}
				*cm.getUpstreamSliceLocked(label) = channels
			}
			before := cm.GetConfig()
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			cm.configFile = filepath.Join(path, "child")
			run := func() (string, error) {
				var logs bytes.Buffer
				writer := log.Writer()
				log.SetOutput(&logs)
				err := func() error {
					defer log.SetOutput(writer)
					return cm.DeprioritizeAPIKey(key)
				}()
				return logs.String(), err
			}
			output, err := run()
			var pathErr *os.PathError
			if !errors.As(err, &pathErr) {
				t.Fatalf("期望写盘失败，实际 %v", err)
			}
			if !reflect.DeepEqual(cm.config, before) || cm.selfWriteSum != "old" {
				t.Error("失败的降级改变了已发布配置或摘要")
			}
			if strings.Contains(output, "降低优先级") {
				t.Error("失败的降级记录了成功日志")
			}

			cm.configFile = path
			output, err = run()
			if err != nil {
				t.Fatalf("重试失败: %v", err)
			}
			prefix := []string{"[Messages-Key]", "[Responses-Key]", "[Chat-Key]", "[Images-Key]"}[first]
			label := []string{"渠道", "Responses渠道", "Chat渠道", "Images渠道"}[first]
			wantLog := prefix + " 已将API密钥移动到末尾以降低优先级: secret***123 (" + label + ": selected)"
			if strings.Count(output, wantLog) != 1 || strings.Contains(output, key) {
				t.Errorf("降级日志 = %q", output)
			}

			UpstreamsForProtocol(before, protocol)[1].APIKeys = []string{"a", key, "b", key}
			for _, kind := range []string{"messages", "responses", "chat", "images", "gemini", "vectors"} {
				for i, ch := range UpstreamsForProtocol(cm.config, kind) {
					if ch.ChannelUID == "" {
						t.Fatalf("重试未发布旧渠道 UID: %s[%d]", kind, i)
					}
					want := UpstreamsForProtocol(before, kind)[i]
					if !slices.Equal(ch.APIKeys, want.APIKeys) {
						t.Fatalf("%s[%d] 的 Key 顺序 = %v，期望 %v", kind, i, ch.APIKeys, want.APIKeys)
					}
				}
			}
			if cm.selfWriteSum == "old" || !cm.skipReloadIfSelfWritten() {
				t.Fatal("重试未保存配置与对应摘要")
			}
		})
	}
}

func TestDeprioritizeAPIKeyNoEligibleChannel(t *testing.T) {
	cm := &ConfigManager{configFile: filepath.Join(t.TempDir(), "missing", "config.json"), config: Config{
		Upstream:        []UpstreamConfig{{APIKeys: []string{"other", "target"}}},
		ChatUpstream:    []UpstreamConfig{{APIKeys: []string{"target"}}},
		GeminiUpstream:  []UpstreamConfig{{APIKeys: []string{"target", "other"}}},
		VectorsUpstream: []UpstreamConfig{{APIKeys: []string{"target", "other"}}},
	}}
	before := cm.GetConfig()
	for _, key := range []string{"missing", "target"} {
		if err := cm.DeprioritizeAPIKey(key); err != nil {
			t.Fatalf("没有可降级渠道时不应保存: %v", err)
		}
	}
	if !reflect.DeepEqual(cm.config, before) || cm.selfWriteSum != "" {
		t.Fatal("空操作更改了配置")
	}
}
