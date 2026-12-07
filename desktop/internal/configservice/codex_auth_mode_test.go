package configservice

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// gone 是“还原后该字段应被删除”的哨兵值。
var gone = &struct{}{}

func TestRestoreCodexAuthMode(t *testing.T) {
	chatgptAuth := func() map[string]any {
		return map[string]any{
			"OPENAI_API_KEY": "user-key",
			"auth_mode":      "chatgpt",
			"tokens":         `{"id_token":"user-token"}`,
		}
	}

	tests := []struct {
		name        string
		auth        map[string]any // Apply 前的 auth.json；nil 表示文件不存在
		req         ApplyAgentConfigRequest
		applyCount  int
		appliedMode any // Apply 后的 auth_mode；nil 表示字段不存在
		// restored 描述还原后应存在的字段值；值为 gone 表示该字段应被删除。
		restored        map[string]any
		wantAuthRemoved bool // 还原后 auth.json 应被删除
	}{
		{
			name:        "ChatGPT 登录用户应用快捷模式后还原恢复 chatgpt",
			auth:        chatgptAuth(),
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX, Mode: "quick"},
			appliedMode: "apikey",
			restored: map[string]any{
				"auth_mode":      "chatgpt",
				"OPENAI_API_KEY": "user-key",
				"tokens":         `{"id_token":"user-token"}`,
			},
		},
		{
			name:        "原本没有 auth_mode 时还原删除该字段",
			auth:        map[string]any{"OPENAI_API_KEY": "user-key"},
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX},
			appliedMode: "apikey",
			restored: map[string]any{
				"auth_mode":      gone,
				"OPENAI_API_KEY": "user-key",
			},
		},
		{
			name:        "原本 auth_mode 为空串时还原为空串而不是删除",
			auth:        map[string]any{"OPENAI_API_KEY": "user-key", "auth_mode": ""},
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX},
			appliedMode: "apikey",
			restored: map[string]any{
				"auth_mode":      "",
				"OPENAI_API_KEY": "user-key",
			},
		},
		{
			name:        "插件模式不改动已有 auth.json 的认证方式",
			auth:        chatgptAuth(),
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX, Mode: "plugin"},
			appliedMode: "chatgpt",
			restored: map[string]any{
				"auth_mode":      "chatgpt",
				"OPENAI_API_KEY": "user-key",
			},
		},
		{
			name:        "第三方快捷模式还原恢复 chatgpt",
			auth:        chatgptAuth(),
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderKimi, Mode: "quick", APIKey: "kimi-key"},
			appliedMode: "apikey",
			restored: map[string]any{
				"auth_mode":      "chatgpt",
				"OPENAI_API_KEY": "user-key",
			},
		},
		{
			name:        "第三方插件模式还原后认证方式保持 chatgpt",
			auth:        chatgptAuth(),
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderKimi, Mode: "plugin", APIKey: "kimi-key"},
			appliedMode: "chatgpt",
			restored: map[string]any{
				"auth_mode":      "chatgpt",
				"OPENAI_API_KEY": "user-key",
			},
		},
		{
			name:        "重复应用沿用首次记录的原值",
			auth:        chatgptAuth(),
			req:         ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX, Mode: "quick"},
			applyCount:  2,
			appliedMode: "apikey",
			restored: map[string]any{
				"auth_mode": "chatgpt",
			},
		},
		{
			name:            "auth.json 原本不存在时还原删除文件",
			auth:            nil,
			req:             ApplyAgentConfigRequest{Platform: PlatformCodex, Provider: ProviderCCX},
			appliedMode:     "apikey",
			restored:        nil,
			wantAuthRemoved: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t)
			authPath := svc.codexAuthPath()
			if err := os.MkdirAll(filepath.Dir(authPath), 0o755); err != nil {
				t.Fatalf("创建 .codex 目录失败: %v", err)
			}
			if tt.auth != nil {
				writeJSON(authPath, tt.auth)
			}

			applyCount := tt.applyCount
			if applyCount == 0 {
				applyCount = 1
			}
			for i := 0; i < applyCount; i++ {
				if err := svc.Apply(tt.req, 3688, "proxy-key"); err != nil {
					t.Fatalf("Apply 第 %d 次失败: %v", i+1, err)
				}
			}

			applied, _, err := readJSONMap(authPath)
			if err != nil {
				t.Fatalf("读取 Apply 后的 auth.json 失败: %v", err)
			}
			if got, has := applied["auth_mode"]; got != tt.appliedMode || has == (tt.appliedMode == nil) {
				t.Errorf("Apply 后 auth_mode = %v (存在=%v), want %v", got, has, tt.appliedMode)
			}

			if err := svc.Restore(PlatformCodex); err != nil {
				t.Fatalf("Restore 失败: %v", err)
			}

			if tt.wantAuthRemoved {
				if _, err := os.Stat(authPath); !os.IsNotExist(err) {
					t.Fatalf("还原后 auth.json 应被删除，Stat err = %v", err)
				}
				return
			}
			restored, _, err := readJSONMap(authPath)
			if err != nil {
				t.Fatalf("读取还原后的 auth.json 失败: %v", err)
			}
			for key, want := range tt.restored {
				got, has := restored[key]
				if want == gone {
					if has {
						t.Errorf("还原后 %s 应被删除，实际为 %v", key, got)
					}
					continue
				}
				if !has || !reflect.DeepEqual(got, want) {
					t.Errorf("还原后 %s = %v (存在=%v), want %v", key, got, has, want)
				}
			}
		})
	}
}

func TestRestoreCodexLegacyStateKeepsAuthMode(t *testing.T) {
	svc := newTestService(t)
	configPath := svc.codexConfigPath()
	authPath := svc.codexAuthPath()
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("创建 .codex 目录失败: %v", err)
	}
	// 旧版本 Apply 后的落盘状态：config.toml 与 auth.json 已指向 CCX，状态文件没有 auth_mode 记录。
	writeTextForTest(t, configPath, "model_provider = \"openai\"\nopenai_base_url = \"http://127.0.0.1:3688/v1\"\n")
	writeJSON(authPath, map[string]any{"OPENAI_API_KEY": "proxy-key", "auth_mode": "apikey"})
	writeJSON(svc.codexStatePath(), map[string]any{
		"version":               1,
		"configPath":            configPath,
		"authPath":              authPath,
		"configFileExisted":     true,
		"authFileExisted":       true,
		"originalModelProvider": "openai",
		"originalOpenaiApiKey":  "user-key",
		"injectedBaseUrl":       "http://127.0.0.1:3688/v1",
		"injectedApiKey":        "proxy-key",
	})

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	preview, err := svc.PreviewRestore(PlatformCodex)
	if err != nil {
		t.Fatalf("PreviewRestore 失败: %v", err)
	}
	if lines := changedDiffLines(preview, "auth_mode"); len(lines) > 0 {
		t.Errorf("旧版状态的还原预览不应包含 auth_mode 变更，实际: %v", lines)
	}
	if lines := changedDiffLines(preview, "OPENAI_API_KEY"); len(lines) == 0 {
		t.Error("旧版状态的还原预览仍应包含 OPENAI_API_KEY 变更")
	}

	if err := svc.Restore(PlatformCodex); err != nil {
		t.Fatalf("Restore 失败: %v", err)
	}
	restored, _, err := readJSONMap(authPath)
	if err != nil {
		t.Fatalf("读取还原后的 auth.json 失败: %v", err)
	}
	if restored["auth_mode"] != "apikey" {
		t.Errorf("旧版状态还原后 auth_mode = %v, want 保持 apikey", restored["auth_mode"])
	}
	if restored["OPENAI_API_KEY"] != "user-key" {
		t.Errorf("旧版状态还原后 OPENAI_API_KEY = %v, want user-key", restored["OPENAI_API_KEY"])
	}
	if !strings.Contains(logs.String(), "未记录原 auth_mode") {
		t.Errorf("旧版状态还原应写日志说明保留当前认证方式，实际日志: %q", logs.String())
	}
}

func TestPreviewRestoreCodexAuthModeDiff(t *testing.T) {
	tests := []struct {
		name        string
		auth        map[string]any
		wantAdded   string // 预览中应出现的 auth_mode 新增行；空串表示不应有新增
		wantRemoved string // 预览中应出现的 auth_mode 删除行
	}{
		{
			name:        "记录了 chatgpt 时预览显示恢复 chatgpt",
			auth:        map[string]any{"OPENAI_API_KEY": "user-key", "auth_mode": "chatgpt"},
			wantAdded:   `"auth_mode": "chatgpt"`,
			wantRemoved: `"auth_mode": "apikey"`,
		},
		{
			name:        "原本没有 auth_mode 时预览只显示删除",
			auth:        map[string]any{"OPENAI_API_KEY": "user-key"},
			wantRemoved: `"auth_mode": "apikey"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t)
			authPath := svc.codexAuthPath()
			if err := os.MkdirAll(filepath.Dir(authPath), 0o755); err != nil {
				t.Fatalf("创建 .codex 目录失败: %v", err)
			}
			writeJSON(authPath, tt.auth)
			if err := svc.Apply(ApplyAgentConfigRequest{Platform: PlatformCodex}, 3688, "proxy-key"); err != nil {
				t.Fatalf("Apply 失败: %v", err)
			}

			preview, err := svc.PreviewRestore(PlatformCodex)
			if err != nil {
				t.Fatalf("PreviewRestore 失败: %v", err)
			}
			for _, want := range []struct{ kind, content string }{{"added", tt.wantAdded}, {"removed", tt.wantRemoved}} {
				if want.content == "" {
					continue
				}
				found := false
				for _, line := range changedDiffLines(preview, "auth_mode") {
					if line.Type == want.kind && strings.Contains(line.Content, want.content) {
						found = true
					}
				}
				if !found {
					t.Errorf("还原预览缺少 %s 行 %q，实际变更: %v", want.kind, want.content, changedDiffLines(preview, "auth_mode"))
				}
			}
			if tt.wantAdded == "" {
				for _, line := range changedDiffLines(preview, "auth_mode") {
					if line.Type == "added" {
						t.Errorf("还原预览不应新增 auth_mode 行，实际: %+v", line)
					}
				}
			}
		})
	}
}

// changedDiffLines 返回 diff 中内容包含 substr 的新增/删除行。
func changedDiffLines(result ConfigDiffResult, substr string) []DiffLine {
	var lines []DiffLine
	for _, file := range result.Files {
		for _, line := range file.Lines {
			if line.Type != "context" && strings.Contains(line.Content, substr) {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

// 以下保证状态文件确实落盘了 auth_mode 记录，且不会把原值序列化丢失。
func TestCodexStateRecordsAuthMode(t *testing.T) {
	svc := newTestService(t)
	authPath := svc.codexAuthPath()
	if err := os.MkdirAll(filepath.Dir(authPath), 0o755); err != nil {
		t.Fatalf("创建 .codex 目录失败: %v", err)
	}
	writeJSON(authPath, map[string]any{"OPENAI_API_KEY": "user-key", "auth_mode": ""})
	if err := svc.Apply(ApplyAgentConfigRequest{Platform: PlatformCodex}, 3688, "proxy-key"); err != nil {
		t.Fatalf("Apply 失败: %v", err)
	}

	raw, err := os.ReadFile(svc.codexStatePath())
	if err != nil {
		t.Fatalf("读取状态文件失败: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("解析状态文件失败: %v", err)
	}
	if fields["authModeRecorded"] != true {
		t.Errorf("状态文件 authModeRecorded = %v, want true", fields["authModeRecorded"])
	}
	if value, ok := fields["originalAuthMode"]; !ok || value != "" {
		t.Errorf("状态文件 originalAuthMode = %v (存在=%v), want 空串且字段存在", value, ok)
	}
}
