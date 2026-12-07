package utils

import "testing"

func TestExtractQuotaRecoverAt(t *testing.T) {
	for _, tc := range []struct {
		name, message, want string
	}{
		{"chinese zone-less uses UTC+8", "已达到 5 小时的使用上限。您的限额将在 2026-12-07 13:49:29 重置。", "2026-12-07T13:49:29+08:00"},
		{"english zone-less uses UTC+8", "Usage limit reached. Your limit will reset at 2026-12-07 13:49:29", "2026-12-07T13:49:29+08:00"},
		{"english without seconds", "quota reset time: 2026-12-07 13:49", "2026-12-07T13:49:00+08:00"},
		{"explicit utc", "Your quota will reset at 2026-12-07T05:49:29Z", "2026-12-07T05:49:29Z"},
		{"explicit offset", "resets at 2026-12-07 13:49:29 +09:00", "2026-12-07T13:49:29+09:00"},
		{"no time", "Your quota will reset when the current 7-day window ends.", ""},
		{"time without reset wording", "request 2026-12-07 13:49:29 failed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractQuotaRecoverAt(tc.message); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
