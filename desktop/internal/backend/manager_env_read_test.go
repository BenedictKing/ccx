package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 同名键重复时以后端进程（godotenv.Load）的口径取最后一项：进程管理器的各读取入口必须一致。
func TestProcessManagerReadsLastEnvAssignment(t *testing.T) {
	dataDir := t.TempDir()
	envPath := filepath.Join(dataDir, ".env")
	content := "PORT=1111\nPROXY_ACCESS_KEY=first\nENV=development\nENABLE_HTTPS=false\nTLS_CERT_FILE=/first/cert\n" +
		"BIND_HOST=127.0.0.1\n\nPORT=2222\nPROXY_ACCESS_KEY=second\nENV=debug\nENABLE_HTTPS=true\nTLS_CERT_FILE=/second/cert\nBIND_HOST=\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if port, err := readPortFromEnvFile(envPath); err != nil || port != 2222 {
		t.Errorf("readPortFromEnvFile = %d, %v; want 2222", port, err)
	}
	for key, want := range map[string]string{"ENV": "debug", "ENABLE_HTTPS": "true", "TLS_CERT_FILE": "/second/cert", "BIND_HOST": ""} {
		if value, ok := readEnvValueFromFileWithPresence(envPath, key); !ok || value != want {
			t.Errorf("readEnvValueFromFileWithPresence(%s) = %q, present=%v; want %q", key, value, ok, want)
		}
	}
	if key, err := readProxyAccessKey(envPath); err != nil || key != "second" {
		t.Errorf("readProxyAccessKey = %q, %v; want second", key, err)
	}

	m := NewManager(Options{RootDir: t.TempDir(), DataDir: dataDir})
	if m.CurrentPort() != 2222 || m.ReadConfiguredPort() != 2222 {
		t.Errorf("ports = %d / %d, want 2222", m.CurrentPort(), m.ReadConfiguredPort())
	}
	if key, err := m.ReadProxyAccessKey(); err != nil || key != "second" {
		t.Errorf("ReadProxyAccessKey = %q, %v; want second", key, err)
	}
	// 注入子进程的值决定后端实际使用的端口与密钥。
	for _, want := range []string{"PORT=2222", "ENV=debug", "ENABLE_HTTPS=true", "PROXY_ACCESS_KEY=second", "BIND_HOST="} {
		if !containsEnv(m.buildEnv(2222), want) {
			t.Errorf("buildEnv 缺少 %s", want)
		}
	}
	if url := m.WebURL(); !strings.HasPrefix(url, "https://") {
		t.Errorf("WebURL = %q, want https scheme from the last ENABLE_HTTPS", url)
	}
}
