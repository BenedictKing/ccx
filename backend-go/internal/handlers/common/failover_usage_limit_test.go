package common

import (
	"testing"
)

func TestShouldBlacklistKeyUsageLimit(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		body          string
		wantBlacklist bool
		wantReason    string
		wantRecoverAt string
	}{
		{
			name:          "zhipu 1308 chinese",
			status:        429,
			body:          `{"type":"error","error":{"type":"rate_limit_error","code":"1308","message":"已达到 5 小时的使用上限。您的限额将在 2026-12-07 13:49:29 重置。"}}`,
			wantBlacklist: true, wantReason: BlacklistReasonUsageLimit, wantRecoverAt: "2026-12-07T13:49:29+08:00",
		},
		{
			name:          "zhipu 1308 bracketed with request id",
			status:        429,
			body:          `{"error":{"type":"rate_limit_error","code":"1308","message":"[1308][已达到 5 小时的使用上限。您的限额将在 2026-12-07 13:49:29 重置。][20261207112342fd17b98fb0114bbb]"}}`,
			wantBlacklist: true, wantReason: BlacklistReasonUsageLimit, wantRecoverAt: "2026-12-07T13:49:29+08:00",
		},
		{
			name:          "zhipu weekly",
			status:        429,
			body:          `{"error":{"code":"1310","message":"已达到每周使用上限。您的限额将在 2026-12-10 09:00:00 重置。"}}`,
			wantBlacklist: true, wantReason: BlacklistReasonUsageLimit, wantRecoverAt: "2026-12-10T09:00:00+08:00",
		},
		{
			name:          "english with reset time",
			status:        429,
			body:          `{"error":{"message":"Usage limit reached for 5 hour. Your limit will reset at 2026-12-07 13:49:29"}}`,
			wantBlacklist: true, wantReason: BlacklistReasonUsageLimit, wantRecoverAt: "2026-12-07T13:49:29+08:00",
		},
		{
			name:          "kimi weekly without reset time",
			status:        429,
			body:          `{"error":{"type":"rate_limit_reached_error","message":"You've reached your weekly (7-day) usage limit. Your quota will reset when the current 7-day window ends."}}`,
			wantBlacklist: true, wantReason: BlacklistReasonUsageLimit,
		},
		{
			name:   "zhipu rate limit is transient",
			status: 429,
			body:   `{"error":{"code":"1302","message":"您的账户已达到速率限制，请您控制请求频率"}}`,
		},
		{
			name:   "concurrency cap is transient",
			status: 429,
			body:   `{"error":{"code":"1303","message":"已达到并发使用上限，请稍后再试"}}`,
		},
		{
			name:   "per minute usage limit is transient",
			status: 429,
			body:   `{"error":{"message":"Usage limit exceeded: too many requests per minute"}}`,
		},
		{
			name:          "plain balance stays balance",
			status:        402,
			body:          `{"error":{"message":"insufficient balance"}}`,
			wantBlacklist: true, wantReason: "insufficient_balance",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldBlacklistKey(tc.status, []byte(tc.body))
			if got.ShouldBlacklist != tc.wantBlacklist || got.Reason != tc.wantReason || got.RecoverAt != tc.wantRecoverAt {
				t.Fatalf("got %+v, want blacklist=%v reason=%q recoverAt=%q", got, tc.wantBlacklist, tc.wantReason, tc.wantRecoverAt)
			}
		})
	}
}

func TestIsBalanceBlacklistReason(t *testing.T) {
	for reason, want := range map[string]bool{
		"insufficient_balance":    true,
		BlacklistReasonUsageLimit: true,
		"authentication_error":    false,
		"permission_error":        false,
	} {
		if got := IsBalanceBlacklistReason(reason); got != want {
			t.Errorf("%s = %v, want %v", reason, got, want)
		}
	}
}
