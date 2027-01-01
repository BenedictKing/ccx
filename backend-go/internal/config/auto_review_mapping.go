package config

// AutoReviewSourceModel 是 Claude Code 自动模式安全检查在 ModelMapping / ReasoningMapping 中的专用源名。
// 客户端不会发送这个名字，只有精确识别为 security_monitor 的请求才使用它。
const AutoReviewSourceModel = "claude-auto-review"

// WithAutoReviewMapping 返回安全检查请求使用的渠道副本：把专用重定向与思考强度挂到请求模型名下，
// 使选渠、能力校验、协议转换和观测沿用既有的精确匹配，无需逐处感知角色。
// 两项各自独立，未配置的一项沿用请求模型原有规则；都未配置时原样返回，不复制。
// 第二个返回值表示是否套用了专用重定向。
func (u *UpstreamConfig) WithAutoReviewMapping(requestModel string) (*UpstreamConfig, bool) {
	if u == nil || requestModel == "" {
		return u, false
	}
	target := u.ModelMapping[AutoReviewSourceModel]
	effort := u.ReasoningMapping[AutoReviewSourceModel]
	if target == "" && effort == "" {
		return u, false
	}

	mapped := u.Clone()
	if target != "" {
		mapped.ModelMapping[requestModel] = target
	}
	if effort != "" {
		mapped.ReasoningMapping[requestModel] = effort
	}
	return mapped, target != ""
}
