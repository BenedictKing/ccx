package scheduler

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMaskUserIDPreservesUTF8(t *testing.T) {
	tests := []struct {
		name   string
		userID string
		want   string
	}{
		{name: "短 ID 完全掩码", userID: "short-user", want: "***"},
		{name: "ASCII 长 ID", userID: "user_0123456789_abcd", want: "user_012***abcd"},
		{name: "中文长 ID 按字符掩码", userID: strings.Repeat("甲", 12) + "乙丙丁戊己庚", want: strings.Repeat("甲", 8) + "***丁戊己庚"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MaskUserIDForLog(tt.userID)
			if got != tt.want {
				t.Fatalf("MaskUserIDForLog() = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("MaskUserIDForLog() returned invalid UTF-8: %q", got)
			}
		})
	}
}
