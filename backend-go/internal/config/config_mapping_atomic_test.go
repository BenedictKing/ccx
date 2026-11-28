package config

import (
	"os"
	"testing"
)

func TestModelMappingSaveFailure(t *testing.T) {
	for _, p := range allChannelUpdateEntries() {
		t.Run(p.protocol, func(t *testing.T) {
			cm := newChannelUpdateManager(t, p.protocol, UpstreamConfig{
				ModelMapping:     map[string]string{"client": "before"},
				ReasoningMapping: map[string]string{"client": "low"},
			})
			path := cm.configFile
			cm.configFile = t.TempDir() // 目录不能作为配置文件写入。
			update := func(reasoning string) error {
				return cm.UpdateChannelModelMapping(p.protocol, 0, "client", "after", reasoning)
			}
			if err := update("high"); err == nil {
				t.Fatal("写盘失败应返回错误")
			}
			current := channelForUpdateKind(cm.GetConfig(), p.protocol)
			if current.ModelMapping["client"] != "before" || current.ReasoningMapping["client"] != "low" {
				t.Fatal("失败的模型映射已发布")
			}
			cm.configFile = path
			if err := update(""); err != nil {
				t.Fatal(err)
			}
			current = channelForUpdateKind(cm.GetConfig(), p.protocol)
			if current.ModelMapping["client"] != "after" || len(current.ReasoningMapping) != 0 {
				t.Fatal("重试后必须同时提交模型和推理映射")
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}
