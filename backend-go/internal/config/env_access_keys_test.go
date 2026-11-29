package config

import (
	"reflect"
	"testing"
)

func TestParseExtraProxyAccessKeys(t *testing.T) {
	got := parseExtraProxyAccessKeys(" key-a, ,key-b,key-a, key-c ")
	want := []string{"key-a", "key-b", "key-c"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %#v, want %#v", got, want)
	}
}

func TestEnvConfig_IsValidProxyAccessKey(t *testing.T) {
	envCfg := &EnvConfig{
		ProxyAccessKey:       "primary-key",
		ExtraProxyAccessKeys: []string{"extra-a", "extra-b"},
	}

	tests := []struct {
		name string
		key  string
		want bool
	}{
		{name: "primary key", key: "primary-key", want: true},
		{name: "extra key", key: "extra-a", want: true},
		{name: "unknown key", key: "unknown", want: false},
		{name: "empty key", key: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := envCfg.IsValidProxyAccessKey(tt.key); got != tt.want {
				t.Fatalf("IsValidProxyAccessKey(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func TestEnvConfig_IsValidAdminAccessKey(t *testing.T) {
	t.Run("falls back to primary proxy key without extra keys", func(t *testing.T) {
		envCfg := &EnvConfig{ProxyAccessKey: "primary-key"}

		if !envCfg.IsValidAdminAccessKey("primary-key") {
			t.Fatal("primary proxy key should be valid admin key without extra keys")
		}
	})

	t.Run("requires admin key when extra keys exist", func(t *testing.T) {
		envCfg := &EnvConfig{
			ProxyAccessKey:       "primary-key",
			ExtraProxyAccessKeys: []string{"extra-a"},
			AdminAccessKey:       "admin-key",
		}

		if !envCfg.IsValidAdminAccessKey("admin-key") {
			t.Fatal("admin key should be valid")
		}
		if envCfg.IsValidAdminAccessKey("primary-key") {
			t.Fatal("primary proxy key should not be valid admin key when extra keys exist")
		}
		if envCfg.IsValidAdminAccessKey("extra-a") {
			t.Fatal("extra proxy key should not be valid admin key")
		}
	})
}

func TestEnvConfig_ValidateAccessKeys(t *testing.T) {
	tests := []struct {
		name    string
		envCfg  *EnvConfig
		wantErr bool
	}{
		{
			name:    "no extra keys allows fallback",
			envCfg:  &EnvConfig{ProxyAccessKey: "primary-key"},
			wantErr: false,
		},
		{
			name: "extra keys require admin key",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "primary-key",
				ExtraProxyAccessKeys: []string{"extra-a"},
			},
			wantErr: true,
		},
		{
			name: "admin key must differ from primary proxy key",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "same-key",
				ExtraProxyAccessKeys: []string{"extra-a"},
				AdminAccessKey:       "same-key",
			},
			wantErr: true,
		},
		{
			name: "extra key must differ from primary proxy key",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "primary-key",
				ExtraProxyAccessKeys: []string{"primary-key"},
				AdminAccessKey:       "admin-key",
			},
			wantErr: true,
		},
		{
			name: "extra keys must not contain default placeholder",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "primary-key",
				ExtraProxyAccessKeys: []string{"your-proxy-access-key"},
				AdminAccessKey:       "admin-key",
			},
			wantErr: true,
		},
		{
			name: "admin key must differ from extra proxy keys",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "primary-key",
				ExtraProxyAccessKeys: []string{"admin-key"},
				AdminAccessKey:       "admin-key",
			},
			wantErr: true,
		},
		{
			name: "valid extra keys",
			envCfg: &EnvConfig{
				ProxyAccessKey:       "primary-key",
				ExtraProxyAccessKeys: []string{"extra-a"},
				AdminAccessKey:       "admin-key",
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.envCfg.ValidateAccessKeys()
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateAccessKeys() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestSecureCompare(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "equal keys", a: "primary-key", b: "primary-key", want: true},
		{name: "different content, same length", a: "primary-key", b: "primary-ke!", want: false},
		{name: "different length", a: "short", b: "a-bit-longer-key", want: false},
		{name: "empty vs non-empty", a: "", b: "primary-key", want: false},
		{name: "both empty", a: "", b: "", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := secureCompare(tt.a, tt.b); got != tt.want {
				t.Fatalf("secureCompare(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestNewEnvConfig_ParsesExtraProxyAccessKeys(t *testing.T) {
	t.Setenv("EXTRA_PROXY_ACCESS_KEYS", "extra-a, extra-b")

	envCfg := NewEnvConfig()
	want := []string{"extra-a", "extra-b"}

	if !reflect.DeepEqual(envCfg.ExtraProxyAccessKeys, want) {
		t.Fatalf("ExtraProxyAccessKeys = %#v, want %#v", envCfg.ExtraProxyAccessKeys, want)
	}
}
