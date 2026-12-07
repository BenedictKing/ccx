package config

import (
	"strings"
	"testing"
)

func TestEnvConfig_ValidateAccessKeys_ProductionPlaceholder(t *testing.T) {
	tests := []struct {
		name       string
		envCfg     *EnvConfig
		wantErrSub string // 为空表示应通过；否则为错误信息必须包含的片段
	}{
		{
			name:       "生产环境代理密钥为占位默认值",
			envCfg:     &EnvConfig{Env: "production", ProxyAccessKey: DefaultProxyAccessKey},
			wantErrSub: "PROXY_ACCESS_KEY",
		},
		{
			name:       "生产环境显式管理密钥为占位默认值",
			envCfg:     &EnvConfig{Env: "production", ProxyAccessKey: "proxy-key", AdminAccessKey: DefaultProxyAccessKey},
			wantErrSub: "ADMIN_ACCESS_KEY",
		},
		{
			name: "生产环境配置额外代理 Key 时管理密钥为占位默认值",
			envCfg: &EnvConfig{
				Env:                  "production",
				ProxyAccessKey:       "proxy-key",
				ExtraProxyAccessKeys: []string{"extra-a"},
				AdminAccessKey:       DefaultProxyAccessKey,
			},
			wantErrSub: "ADMIN_ACCESS_KEY",
		},
		{
			name:   "生产环境未设置管理密钥时回退代理密钥",
			envCfg: &EnvConfig{Env: "production", ProxyAccessKey: "proxy-key"},
		},
		{
			name:   "生产环境代理与管理密钥均为自定义值",
			envCfg: &EnvConfig{Env: "production", ProxyAccessKey: "proxy-key", AdminAccessKey: "admin-key"},
		},
		{
			name:   "开发环境允许占位默认值",
			envCfg: &EnvConfig{Env: "development", ProxyAccessKey: DefaultProxyAccessKey, AdminAccessKey: DefaultProxyAccessKey},
		},
		{
			name:   "ENV 未设置时不按生产环境处理",
			envCfg: &EnvConfig{ProxyAccessKey: DefaultProxyAccessKey, AdminAccessKey: DefaultProxyAccessKey},
		},
		{
			name: "占位值出现在额外代理 Key 中仍被拒绝",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "proxy-key",
				ExtraProxyAccessKeys: []string{DefaultProxyAccessKey},
				AdminAccessKey:       "admin-key",
			},
			wantErrSub: "placeholder",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.envCfg.ValidateAccessKeys()
			if tt.wantErrSub == "" {
				if err != nil {
					t.Fatalf("ValidateAccessKeys() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Fatalf("ValidateAccessKeys() error = %v, want包含 %q", err, tt.wantErrSub)
			}
		})
	}
}

// TestNewEnvConfig_ProductionRejectsPlaceholderKeys 覆盖环境变量到启动校验的完整路径。
func TestNewEnvConfig_ProductionRejectsPlaceholderKeys(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("NODE_ENV", "")
	t.Setenv("EXTRA_PROXY_ACCESS_KEYS", "")
	t.Setenv("ADMIN_ACCESS_KEY", "")

	tests := []struct {
		name         string
		proxyKey     string
		adminKey     string
		wantErrSub   string
		wantAdminKey string
	}{
		{name: "未设置 PROXY_ACCESS_KEY 时拒绝启动", proxyKey: "", wantErrSub: "PROXY_ACCESS_KEY"},
		{name: "PROXY_ACCESS_KEY 为占位默认值时拒绝启动", proxyKey: DefaultProxyAccessKey, wantErrSub: "PROXY_ACCESS_KEY"},
		{name: "仅设置自定义 PROXY_ACCESS_KEY 时通过", proxyKey: "proxy-key"},
		{name: "ADMIN_ACCESS_KEY 为占位默认值时拒绝启动", proxyKey: "proxy-key", adminKey: DefaultProxyAccessKey, wantErrSub: "ADMIN_ACCESS_KEY"},
		{name: "代理与管理密钥均为自定义值时通过", proxyKey: "proxy-key", adminKey: "admin-key", wantAdminKey: "admin-key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PROXY_ACCESS_KEY", tt.proxyKey)
			t.Setenv("ADMIN_ACCESS_KEY", tt.adminKey)

			envCfg := NewEnvConfig()
			if tt.wantAdminKey != "" && envCfg.AdminAccessKey != tt.wantAdminKey {
				t.Fatalf("AdminAccessKey = %q, want %q", envCfg.AdminAccessKey, tt.wantAdminKey)
			}

			err := envCfg.ValidateAccessKeys()
			if tt.wantErrSub == "" {
				if err != nil {
					t.Fatalf("ValidateAccessKeys() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Fatalf("ValidateAccessKeys() error = %v, want包含 %q", err, tt.wantErrSub)
			}
		})
	}
}
