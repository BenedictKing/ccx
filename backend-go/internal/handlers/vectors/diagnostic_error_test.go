package vectors

import (
	"errors"
	"strings"
	"testing"
)

func TestSanitizeDiagnosticError_TruncatesByRune(t *testing.T) {
	tests := []struct {
		name string
		msg  string
		want string
	}{
		{"ascii", strings.Repeat("x", 260), strings.Repeat("x", 200) + "..."},
		// 中文每字符占 3 字节：按字节截断会切断字符，字节数超限但字符数未超限时应保持完整。
		{"multibyte_within_limit", strings.Repeat("余额不足，", 20), strings.Repeat("余额不足，", 20)},
		{"multibyte", strings.Repeat("余额不足，", 60), strings.Repeat("余额不足，", 40) + "..."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeDiagnosticError(errors.New(tt.msg)); got != tt.want {
				t.Fatalf("sanitizeDiagnosticError() = %q, want %q", got, tt.want)
			}
		})
	}
}
