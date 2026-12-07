package envfile

import (
	"os"
	"path/filepath"
	"testing"
)

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// 后端进程用 godotenv.Load 加载 .env：解析时按顺序写入同一个 map，后出现的同名键覆盖先出现的。
// 该口径已用 godotenv v1.5.1 实测（PORT=1111 … PORT=2222 读到 2222），Desktop 各入口与之对齐。
func TestDuplicateKeysUseLastAssignmentLikeBackend(t *testing.T) {
	path := writeEnv(t, "PORT=1111\nPROXY_ACCESS_KEY=first\nONLY_ONCE=1\n\nexport PORT = 2222\r\nPROXY_ACCESS_KEY='second'\n")

	tests := []struct{ key, want string }{
		{"PORT", "2222"},
		{"PROXY_ACCESS_KEY", "second"},
		{"ONLY_ONCE", "1"},
	}
	for _, tt := range tests {
		got, err := Read(path, tt.key)
		if err != nil || got != tt.want {
			t.Fatalf("Read(%s) = %q, %v; want %q", tt.key, got, err, tt.want)
		}
	}
}

func TestReadPreservesLiteralCredentials(t *testing.T) {
	path := writeEnv(t, "# PROXY_ACCESS_KEY=ignored\r\nother invalid line\r\nPROXY_ACCESS_KEY=earlier\r\nexport PROXY_ACCESS_KEY = 'a=b$literal#suffix'\r\n")
	value, err := Read(path, "PROXY_ACCESS_KEY")
	if err != nil || value != "a=b$literal#suffix" {
		t.Fatalf("Read = %q, %v; want the last literal assignment with export and CRLF", value, err)
	}
}

func TestParseValueRules(t *testing.T) {
	values := Parse("A=plain # trailing comment\n" +
		"B=\"x # y\"\n" +
		"C='single $HOME # z'\n" +
		"export D = spaced\n" +
		"F=a=b\n" +
		"G=$HOME\n" +
		"H=\"line1\\nline2\"\n" +
		"I=  \n" +
		"#J=commented\n" +
		"K=val#notcomment\n" +
		"M=\"a\\\"b\"\n" +
		"not a pair\n" +
		"=missing-key\n")

	tests := []struct {
		key, want string
		present   bool
	}{
		{"A", "plain", true},
		{"B", "x # y", true},
		{"C", "single $HOME # z", true},
		{"D", "spaced", true},
		{"F", "a=b", true},
		{"G", "$HOME", true}, // 字面值：不做变量展开
		{"H", "line1\nline2", true},
		{"I", "", true},
		{"J", "", false},
		{"K", "val#notcomment", true},
		{"M", "a\"b", true},
	}
	for _, tt := range tests {
		got, ok := values[tt.key]
		if ok != tt.present || got != tt.want {
			t.Errorf("Parse()[%s] = %q (present=%v); want %q (present=%v)", tt.key, got, ok, tt.want, tt.present)
		}
	}
	if _, ok := values[""]; ok {
		t.Error("lines without a key must be skipped")
	}
}

// 期望值取自后端同版本 godotenv（v1.5.1）的实际解析结果；本包不做变量展开，
// 因此只对照不含变量引用的写法。
func TestParseMatchesGodotenvEscapesAndInlineComments(t *testing.T) {
	tests := []struct{ name, line, want string }{
		{"双引号内字面反斜杠", `A="\\n"`, `\n`},
		{"双引号内未知转义去掉反斜杠", `A="\x"`, `x`},
		{"双引号内转义引号", `A="a\"b"`, `a"b`},
		{"双引号内换行转义", `A="line1\nline2"`, "line1\nline2"},
		{"行内注释取最后一处空白加井号", `A=a # b # c`, `a # b`},
		{"紧贴值的井号不是注释", `A=a#b # c`, `a#b`},
		{"单引号内不转义", `A='single \\n value'`, `single \\n value`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Parse(tt.line)["A"]; got != tt.want {
				t.Errorf("Parse(%q)[A] = %q; want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestLookupReportsPresenceAndMissingFile(t *testing.T) {
	path := writeEnv(t, "BIND_HOST=\n")
	value, ok, err := Lookup(path, "BIND_HOST")
	if err != nil || !ok || value != "" {
		t.Fatalf("Lookup(BIND_HOST) = %q, %v, %v; want empty but present", value, ok, err)
	}
	if _, ok, err := Lookup(path, "PORT"); err != nil || ok {
		t.Fatalf("Lookup(PORT) present=%v err=%v; want absent", ok, err)
	}
	if _, _, err := Lookup(filepath.Join(t.TempDir(), "missing.env"), "PORT"); !os.IsNotExist(err) {
		t.Fatalf("missing file error = %v; want not-exist", err)
	}
}
