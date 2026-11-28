package envfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFirstPreservesDesktopCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	content := "# PROXY_ACCESS_KEY=ignored\r\nother invalid line\r\nexport PROXY_ACCESS_KEY = 'a=b$literal#suffix'\r\nPROXY_ACCESS_KEY=later\r\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := ReadFirst(path, "PROXY_ACCESS_KEY")
	if err != nil || value != "a=b$literal#suffix" {
		t.Fatal("expected the first literal assignment with export and CRLF")
	}
}
