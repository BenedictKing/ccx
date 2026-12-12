package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeFrontendLogFieldPreservesUTF8(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		maxLen int
		want   string
	}{
		{name: "换行归一为竖线", value: " first\r\nsecond ", maxLen: 80, want: "first | second"},
		{name: "ASCII 超长", value: strings.Repeat("x", 12), maxLen: 10, want: strings.Repeat("x", 10) + "...(truncated)"},
		{name: "多字节字符超长", value: strings.Repeat("余", 12), maxLen: 10, want: strings.Repeat("余", 10) + "...(truncated)"},
		{name: "字节数超限但字符数未超限", value: strings.Repeat("余", 8), maxLen: 20, want: strings.Repeat("余", 8)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeFrontendLogField(tt.value, tt.maxLen)
			if got != tt.want {
				t.Fatalf("normalizeFrontendLogField() = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("normalizeFrontendLogField() returned invalid UTF-8: %q", got)
			}
		})
	}
}
