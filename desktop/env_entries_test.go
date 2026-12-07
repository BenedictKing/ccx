package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BenedictKing/ccx/desktop/internal/envfile"
)

// 同名键重复时以后端进程（godotenv.Load）的口径取最后一项：
// 管理凭证、进程管理器与共享解析函数对同一文件必须读出同一个值。
func TestEnvEntriesAgreeOnDuplicateKeys(t *testing.T) {
	dataDir := t.TempDir()
	envPath := filepath.Join(dataDir, ".env")
	content := "PORT=1111\nPROXY_ACCESS_KEY=first\nADMIN_ACCESS_KEY=first-admin\n" +
		"PORT=2222\nPROXY_ACCESS_KEY=second\nADMIN_ACCESS_KEY=second-admin\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newEnvFileService(t, dataDir)

	wantAdmin, err := envfile.Read(envPath, "ADMIN_ACCESS_KEY")
	if err != nil || wantAdmin != "second-admin" {
		t.Fatalf("envfile.Read(ADMIN_ACCESS_KEY) = %q, %v; want second-admin", wantAdmin, err)
	}
	if got, err := svc.adminAccessKey(); err != nil || got != wantAdmin {
		t.Errorf("adminAccessKey = %q, %v; want %q", got, err, wantAdmin)
	}

	wantProxy, err := envfile.Read(envPath, "PROXY_ACCESS_KEY")
	if err != nil || wantProxy != "second" {
		t.Fatalf("envfile.Read(PROXY_ACCESS_KEY) = %q, %v; want second", wantProxy, err)
	}
	if got, err := svc.manager.ReadProxyAccessKey(); err != nil || got != wantProxy {
		t.Errorf("ReadProxyAccessKey = %q, %v; want %q", got, err, wantProxy)
	}
	if port := svc.manager.ReadConfiguredPort(); port != 2222 {
		t.Errorf("ReadConfiguredPort = %d, want 2222", port)
	}
}
