package config

import (
	"fmt"
	"log"
	"strings"

	"github.com/BenedictKing/ccx/internal/statelog"
	"github.com/BenedictKing/ccx/internal/utils"
)

// ResumeChannelKeys 是渠道级手动“恢复”的配置部分：恢复因余额、配额等允许自动恢复的原因以及 authentication_error 被拉黑的 Key，
// 并沿用其拉黑前的配置快照（快照里的人工暂停标记保留）。
//
// 裁定依据见调度规格 §5：手动 Resume 只恢复其职责范围内的对象。人工暂停的 Key 不在此解除，
// authentication_error 仅在用户显式执行渠道级恢复时解除，不会自动恢复；权限错误、remote_token_deleted 等限制需在 Key 管理中逐个处理。
// 返回实际恢复的唯一 Key 数量；没有可恢复的 Key 时不写配置。
func (cm *ConfigManager) ResumeChannelKeys(apiType string, channelIndex int, expectedUID ...string) (restoredCount int, operationErr error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	upstreams := cm.getUpstreamSliceLocked(apiType)
	if upstreams == nil || channelIndex < 0 || channelIndex >= len(*upstreams) {
		return 0, fmt.Errorf("无效的渠道索引: %s[%d]", apiType, channelIndex)
	}
	if err := checkChannelIdentity(*upstreams, channelIndex, expectedUID); err != nil {
		return 0, err
	}

	eligible := make(map[string]struct{})
	for _, dk := range (*upstreams)[channelIndex].DisabledAPIKeys {
		if dk.Key != "" && (IsAutoRecoverableDisabledReason(dk.Reason) || strings.EqualFold(strings.TrimSpace(dk.Reason), "authentication_error")) {
			eligible[dk.Key] = struct{}{}
		}
	}
	if len(eligible) == 0 {
		return 0, nil
	}

	candidate, upstream := cm.config.forChannelUpdate(strings.ToLower(apiType), channelIndex)
	for key := range eligible {
		defer cm.observeKeyOperationLocked(apiType, channelIndex, key, "restore", "manual", "")(&operationErr)
	}
	restored := restoreDisabledKeys(upstream, eligible)
	if err := cm.saveConfigLocked(candidate); err != nil {
		return 0, err
	}
	for _, key := range restored {
		delete(cm.failedKeysCache, failedKeyCacheKey(apiType, key))
		statelog.LogStateTransition(apiType+"-Blacklist", "key", utils.MaskAPIKey(key), "disabled", "active", "manual_restore", "channel="+upstream.Name)
	}
	log.Printf("[%s-Blacklist] 渠道 [%d] %s 手动恢复了 %d 个被拉黑 Key", apiType, channelIndex, upstream.Name, len(restored))
	return len(restored), nil
}
