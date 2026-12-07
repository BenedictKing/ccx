package configservice

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BenedictKing/ccx/desktop/internal/envfile"
)

// Agent 配置读取 .env 与其余 Desktop 入口共用 envfile：同名键重复时取最后一项。
func TestAgentConfigReadsLastEnvAssignment(t *testing.T) {
	svc := newTestService(t)
	envPath := filepath.Join(svc.currentDataDir(), ".env")
	content := "PROXY_ACCESS_KEY=first\nENABLE_HTTPS=false\nPROXY_ACCESS_KEY=second\nENABLE_HTTPS=true\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	wantKey, err := envfile.Read(envPath, "PROXY_ACCESS_KEY")
	if err != nil || wantKey != "second" {
		t.Fatalf("envfile.Read(PROXY_ACCESS_KEY) = %q, %v; want second", wantKey, err)
	}
	if got := svc.readCurrentProxyAccessKey(); got != wantKey {
		t.Errorf("readCurrentProxyAccessKey = %q, want %q", got, wantKey)
	}
	if !svc.localHTTPS() {
		t.Error("localHTTPS = false, want the last ENABLE_HTTPS=true")
	}
}
