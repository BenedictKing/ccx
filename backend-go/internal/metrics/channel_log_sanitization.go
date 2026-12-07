package metrics

import (
	"regexp"
	"strings"

	"github.com/BenedictKing/ccx/internal/utils"
)

const maxChannelLogErrorInfoRunes = 4096

// credentialPattern 一次匹配完整凭证上下文，避免脱敏结果被后续规则再次截短。
var credentialPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+|(["']?(?:x-api-key|x-goog-api-key|api[-_]?key|access[-_]?token|key)["']?\s*(?::|=)\s*["']?)([A-Za-z0-9._~+/=-]+)|\bsk-[A-Za-z0-9_-]+`)

func sanitizeChannelLogErrorInfo(value string) string {
	redacted := credentialPattern.ReplaceAllStringFunc(value, func(match string) string {
		parts := credentialPattern.FindStringSubmatch(match)
		switch {
		case parts[1] != "":
			return parts[1] + utils.MaskAPIKey(strings.TrimPrefix(match, parts[1]))
		case parts[2] != "":
			return parts[2] + utils.MaskAPIKey(parts[3])
		default:
			return utils.MaskAPIKey(match)
		}
	})
	return utils.TruncateStringForLog(redacted, maxChannelLogErrorInfoRunes)
}
