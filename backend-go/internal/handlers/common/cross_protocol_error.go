// Package common 提供 handlers 模块的公共功能
package common

import (
	"encoding/json"
	"strings"

	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// nativeServiceTypes 返回各文本入口的原生上游类型；其余已知文本协议类型与该入口协议不同。
func nativeServiceTypes(kind scheduler.ChannelKind) []string {
	switch kind {
	case scheduler.ChannelKindMessages:
		return []string{"claude"}
	case scheduler.ChannelKindChat:
		return []string{"openai"}
	case scheduler.ChannelKindResponses:
		return []string{"responses", "copilot"}
	case scheduler.ChannelKindGemini:
		return []string{"gemini"}
	default:
		return nil
	}
}

// IsCrossProtocolUpstream 判断上游类型与客户端入口协议是否不同：仅对已知的文本协议类型生效，
// Images、Vectors、未填 serviceType 或未知类型一律按原生处理，不改写错误体。
func IsCrossProtocolUpstream(kind scheduler.ChannelKind, serviceType string) bool {
	serviceType = strings.ToLower(strings.TrimSpace(serviceType))
	switch serviceType {
	case "claude", "openai", "responses", "copilot", "gemini":
	default:
		return false
	}
	for _, native := range nativeServiceTypes(kind) {
		if serviceType == native {
			return false
		}
	}
	return nativeServiceTypes(kind) != nil
}

// upstreamErrorFields 是从上游错误体提取的协议无关字段，
// 兼容 OpenAI（error.type/code/message）、Claude（error.type/message）与 Gemini（error.code/message/status）三种形态。
type upstreamErrorFields struct {
	message string
	errType string
	code    string
	status  string
}

func parseUpstreamErrorFields(body []byte) upstreamErrorFields {
	root := gjson.ParseBytes(body)
	var fields upstreamErrorFields
	errObj := root.Get("error")
	// 部分中转站把文案放在 msg / error_description 而不是 message
	firstMessage := func(obj gjson.Result) string {
		for _, key := range []string{"message", "msg", "error_description"} {
			if value := obj.Get(key); value.Type == gjson.String && strings.TrimSpace(value.Str) != "" {
				return strings.TrimSpace(value.Str)
			}
		}
		return ""
	}
	switch {
	case errObj.IsObject():
		fields.message = firstMessage(errObj)
		fields.errType = strings.TrimSpace(errObj.Get("type").String())
		if code := errObj.Get("code"); code.Type == gjson.String {
			fields.code = strings.TrimSpace(code.Str)
		}
		fields.status = strings.TrimSpace(errObj.Get("status").String())
	case errObj.Type == gjson.String:
		fields.message = strings.TrimSpace(errObj.Str)
	default:
		fields.message = firstMessage(root)
		if eventType, _ := root.Get("type").Value().(string); eventType != "error" {
			fields.errType = strings.TrimSpace(eventType)
		}
		if code := root.Get("code"); code.Type == gjson.String {
			fields.code = strings.TrimSpace(code.Str)
		}
		fields.status = strings.TrimSpace(root.Get("status").String())
	}
	return fields
}

// UpstreamErrorBodyForClient 返回写回客户端的上游错误体。
// 原生同协议路径原样返回上游正文；跨协议路径按入口协议的错误结构重新包装，
// 保留上游状态码（由调用方写回）与原始 message，type/status 按状态码映射。
// 上游正文为空时保持原样；没有可识别的 message 时以原始正文（截断）作为 message。
func UpstreamErrorBodyForClient(kind scheduler.ChannelKind, serviceType string, status int, body []byte) []byte {
	if len(body) == 0 || !IsCrossProtocolUpstream(kind, serviceType) {
		return body
	}
	fields := parseUpstreamErrorFields(body)
	if fields.message == "" {
		if raw := strings.TrimSpace(string(body)); raw != "" {
			fields.message = truncateErrorSummary(raw)
		} else {
			fields.message = "upstream returned an empty error response"
		}
	}

	var payload any
	switch kind {
	case scheduler.ChannelKindMessages:
		payload = gin.H{"type": "error", "error": gin.H{"type": claudeErrorTypeForStatus(status), "message": fields.message}}
	case scheduler.ChannelKindChat, scheduler.ChannelKindResponses:
		payload = gin.H{"error": gin.H{"message": fields.message, "type": openAIErrorType(status, fields), "param": nil, "code": openAIErrorCode(fields)}}
	case scheduler.ChannelKindGemini:
		payload = types.GeminiError{Error: types.GeminiErrorDetail{Code: status, Message: fields.message, Status: geminiErrorStatus(status)}}
	default:
		return body
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return encoded
}

// claudeErrorTypeForStatus 按上游状态码取 Claude 错误类型。
func claudeErrorTypeForStatus(status int) string {
	switch status {
	case 401:
		return "authentication_error"
	case 402:
		return "billing_error"
	case 403:
		return "permission_error"
	case 404:
		return "not_found_error"
	case 413:
		return "request_too_large"
	case 429:
		return "rate_limit_error"
	case 529:
		return "overloaded_error"
	}
	if status >= 400 && status < 500 {
		return "invalid_request_error"
	}
	return "api_error"
}

// openAIErrorType 上游给出 type 时保留，否则按状态码补 OpenAI 风格类型。
func openAIErrorType(status int, fields upstreamErrorFields) string {
	if fields.errType != "" {
		return fields.errType
	}
	switch {
	case status == 402:
		return "insufficient_quota"
	case status == 429:
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

// openAIErrorCode 保留上游的字符串 code；Gemini 上游没有字符串 code，用其 status 代替。
func openAIErrorCode(fields upstreamErrorFields) any {
	if fields.code != "" {
		return fields.code
	}
	if fields.status != "" {
		return fields.status
	}
	return nil
}

// geminiErrorStatus 按上游状态码取 Google 规范的错误状态名。
func geminiErrorStatus(status int) string {
	switch status {
	case 400:
		return "INVALID_ARGUMENT"
	case 401:
		return "UNAUTHENTICATED"
	case 402:
		return "FAILED_PRECONDITION"
	case 403:
		return "PERMISSION_DENIED"
	case 404:
		return "NOT_FOUND"
	case 408, 504:
		return "DEADLINE_EXCEEDED"
	case 409:
		return "ABORTED"
	case 429:
		return "RESOURCE_EXHAUSTED"
	case 499:
		return "CANCELLED"
	case 501:
		return "UNIMPLEMENTED"
	case 502, 503:
		return "UNAVAILABLE"
	}
	if status >= 500 {
		return "INTERNAL"
	}
	return "INVALID_ARGUMENT"
}
