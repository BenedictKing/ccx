package common

import (
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

// BlacklistReasonUsageLimit 周期用量上限（5 小时/每周/每月套餐额度）耗尽。
// 与余额不足同属可自动恢复原因，但上游通常给出明确重置时间。
const BlacklistReasonUsageLimit = config.DisabledReasonUsageLimit

// 短时限流措辞：命中时既不按余额也不按周期上限拉黑。
var transientRateLimitPhrases = []string{
	"rate limit exceeded",
	"rate_limit_error",
	"ratelimit exceeded",
	"too many requests",
	"requests per",
	"tokens per",
	"perminute",
	"请求过于频繁",
	"请求频率",
	"限流",
}

// 周期上限额外排除的短时措辞（速率/并发上限同样会说“已达到…上限”）。
var usageLimitTransientPhrases = []string{"速率", "并发", "concurren", "per minute", "每分钟"}

func containsTransientRateLimitPhrase(msgLower string) bool {
	for _, p := range transientRateLimitPhrases {
		if strings.Contains(msgLower, p) {
			return true
		}
	}
	return false
}

// isUsageLimitMessage 识别周期用量上限错误（如“已达到 5 小时的使用上限”“reached your weekly usage limit”）。
func isUsageLimitMessage(msg string) bool {
	msgLower := strings.ToLower(strings.TrimSpace(msg))
	if msgLower == "" || containsTransientRateLimitPhrase(msgLower) {
		return false
	}
	for _, p := range usageLimitTransientPhrases {
		if strings.Contains(msgLower, p) {
			return false
		}
	}
	zh := (strings.Contains(msgLower, "使用上限") || strings.Contains(msgLower, "用量上限")) && strings.Contains(msgLower, "达到")
	en := strings.Contains(msgLower, "usage limit") &&
		(strings.Contains(msgLower, "reached") || strings.Contains(msgLower, "exceeded") || strings.Contains(msgLower, "exhausted"))
	return zh || en
}

// IsBalanceBlacklistReason 余额类拉黑原因（受渠道 autoBlacklistBalance 开关约束）。
func IsBalanceBlacklistReason(reason string) bool {
	return reason == "insufficient_balance" || reason == BlacklistReasonUsageLimit
}
