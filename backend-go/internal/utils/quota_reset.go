package utils

import (
	"regexp"
	"strings"
	"time"
)

const quotaTimeValue = `(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2})?(?:Z|\s*[+-]\d{2}:?\d{2}(?:\s+[A-Z]{2,5})?)?)`

var (
	// 英文：“will reset at <时间>”“quota reset time: <时间>”“resets at <时间>”。
	quotaResetTimePattern = regexp.MustCompile(`(?i)(?:will\s+reset|quota\s+reset(?:\s+time)?|resets?)\s*(?:at|:|is)?\s*` + quotaTimeValue)
	// 中文：“将在 <时间> 重置”“于 <时间> 重置”。
	quotaResetTimePatternZH = regexp.MustCompile(quotaTimeValue + `\s*(?:后)?\s*重置`)
)

// quotaResetDefaultZone 不带时区的重置时间按北京时间解释：已知输出该格式的上游（智谱等）均以北京时间给出，
// 不能依赖网关进程时区（容器默认 UTC 会把恢复时间推迟 8 小时）。
var quotaResetDefaultZone = time.FixedZone("UTC+8", 8*3600)

// ExtractQuotaRecoverAt 从上游额度错误消息中提取明确的重置时间。
// 返回 RFC3339；无法识别时返回空字符串。
func ExtractQuotaRecoverAt(message string) string {
	var match []string
	for _, pattern := range []*regexp.Regexp{quotaResetTimePattern, quotaResetTimePatternZH} {
		if match = pattern.FindStringSubmatch(message); len(match) == 2 {
			break
		}
	}
	if len(match) != 2 {
		return ""
	}

	value := strings.TrimSpace(match[1])
	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02 15:04:05 -0700",
		"2006-01-02 15:04:05 -07:00 MST",
		"2006-01-02 15:04:05 -07:00",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Format(time.RFC3339)
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if parsed, err := time.ParseInLocation(layout, value, quotaResetDefaultZone); err == nil {
			return parsed.Format(time.RFC3339)
		}
	}
	return ""
}
