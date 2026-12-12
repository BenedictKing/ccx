package providers

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateStreamErrorForLogPreservesUTF8(t *testing.T) {
	// 字节数超过 400 但字符数不足 400：按字节截断会切在汉字中间。
	wideMessage := `{"error":{"message":"` + strings.Repeat("余", 130) + `"}}`

	tests := []struct {
		name   string
		msg    string
		maxLen int
		want   string
	}{
		{name: "ASCII 超长", msg: strings.Repeat("x", 450), maxLen: 400, want: strings.Repeat("x", 400) + "...(truncated)"},
		{name: "多字节字符超长", msg: strings.Repeat("余额不足，", 100), maxLen: 400, want: strings.Repeat("余额不足，", 80) + "...(truncated)"},
		{name: "字节数超限但字符数未超限", msg: wideMessage, maxLen: 400, want: wideMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateStreamErrorForLog(tt.msg, tt.maxLen)
			if got != tt.want {
				t.Fatalf("truncateStreamErrorForLog() = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("truncateStreamErrorForLog() returned invalid UTF-8: %q", got)
			}
		})
	}
}
