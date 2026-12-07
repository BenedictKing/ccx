package channeladmin

import (
	"errors"
	"net/http"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// ConflictCode 是渠道写接口在身份校验失败时返回的错误码。
const ConflictCode = config.ChannelIdentityConflictCode

// RejectChannelUIDConflict 把渠道身份冲突写成 409，并返回 true；err 不是身份冲突时返回 false。
//
// 新增渠道会插到列表最前面，另一个会话持有的下标随之整体位移。写接口带上 expectedChannelUid 后，
// 下标位置的渠道 UID 与调用方确认的不一致即视为冲突：不写配置，由前端提示“渠道列表已变化”并刷新。
func RejectChannelUIDConflict(c *gin.Context, err error) bool {
	if !errors.Is(err, config.ErrChannelUIDConflict) {
		return false
	}
	// 统一使用冲突哨兵的文案，避免包装前缀进入用户提示。
	c.JSON(http.StatusConflict, gin.H{"error": config.ErrChannelUIDConflict.Error(), "code": ConflictCode})
	return true
}
