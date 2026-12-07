package handlers

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// errInvalidTimezone 表示 timezone 参数不是合法的 IANA 时区名。
var errInvalidTimezone = errors.New("无效的时区")

// reportLocation 解析长期趋势与用量报表共用的 timezone 参数（IANA 时区名）。
// 未传或为空时返回服务进程 time.Local；传入合法时区名时按该时区分日，非法时区名返回 errInvalidTimezone。
// 趋势与 CSV 必须使用同一套缺省口径，否则同一用户看到的日合计会不一致。
func reportLocation(c *gin.Context) (*time.Location, error) {
	zone := c.Query("timezone")
	if zone == "" {
		return time.Local, nil
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, errInvalidTimezone
	}
	return location, nil
}

// reportLocationOrReject 解析 timezone 参数；非法时区名直接写入 400 并返回 nil，调用方应立即 return。
func reportLocationOrReject(c *gin.Context) *time.Location {
	location, err := reportLocation(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errInvalidTimezone.Error()})
		return nil
	}
	return location
}
