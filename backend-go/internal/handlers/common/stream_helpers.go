// Package common 提供 handlers 模块的公共功能
package common

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/google/uuid"
)

const streamEmptyRetryClientMessage = "Empty response from upstream; please try again."

func streamErrorClientMessage(err error) string {
	if errors.Is(err, ErrStreamPostCommitStalled) || errors.Is(err, ErrEmptyStreamResponse) {
		return streamEmptyRetryClientMessage
	}
	return fmt.Sprintf("Stream processing error: %v", err)
}

// upstreamStreamErrorDetail 从错误中提取上游流内错误的原始 type/message，
// 用于向客户端返回保留原文的错误（Claude 风格错误体或 SSE error 事件）。
// 识别三种载体：provider 上报的原始流内错误、可 failover 的流内错误、以及拉黑/请求侧拒绝分类结果。
func upstreamStreamErrorDetail(err error) (errType string, message string, ok bool) {
	if err == nil {
		return "", "", false
	}
	var rejected *UpstreamRequestRejectedError
	if errors.As(err, &rejected) {
		errType = strings.TrimSpace(rejected.Type)
		if errType == "" {
			errType = strings.TrimSpace(rejected.Code)
		}
		if errType == "" {
			errType = "invalid_request_error"
		}
		if strings.TrimSpace(rejected.Message) == "" {
			return errType, rejected.Error(), true
		}
		return errType, rejected.Message, true
	}
	var blErr *ErrBlacklistKey
	if errors.As(err, &blErr) {
		return blErr.Reason, blErr.Message, true
	}
	rawJSON := ""
	var streamErr *providers.UpstreamStreamError
	if errors.As(err, &streamErr) {
		rawJSON = streamErr.RawJSON
	}
	var dataErr *UpstreamStreamDataError
	if errors.As(err, &dataErr) {
		rawJSON = dataErr.RawJSON
	}
	if strings.TrimSpace(rawJSON) == "" {
		return "", "", false
	}
	p := parseStreamErrorPayload(rawJSON)
	if !p.hasError {
		return "api_error", rawJSON, true
	}
	errType = strings.TrimSpace(p.errType)
	if errType == "" {
		errType = strings.TrimSpace(p.errCode)
	}
	if errType == "" {
		errType = "api_error"
	}
	if strings.TrimSpace(p.errMsg) == "" {
		return errType, rawJSON, true
	}
	return errType, p.errMsg, true
}

// BuildStreamErrorEvent 构建流错误 SSE 事件
func BuildStreamErrorEvent(err error) string {
	errType := "stream_error"
	message := streamErrorClientMessage(err)
	// 上游流内错误对象：透传原始 type/message，不再包装成 "Stream processing error: ..."
	if t, msg, ok := upstreamStreamErrorDetail(err); ok {
		if t != "" {
			errType = t
		}
		if msg != "" {
			message = msg
		}
	}
	errorEvent := map[string]interface{}{
		"type": "error",
		"error": map[string]interface{}{
			"type":    errType,
			"message": message,
		},
	}
	eventJSON, _ := json.Marshal(errorEvent)
	return fmt.Sprintf("event: error\ndata: %s\n\n", eventJSON)
}

// BuildUsageEvent 构建带 usage 的 message_delta SSE 事件
func BuildUsageEvent(requestBody []byte, outputText string) string {
	inputTokens := utils.EstimateRequestTokens(requestBody)
	outputTokens := utils.EstimateTokens(outputText)

	event := map[string]interface{}{
		"type": "message_delta",
		"delta": map[string]interface{}{
			"stop_reason":   "end_turn",
			"stop_sequence": nil,
			"stop_details":  nil,
		},
		"usage": map[string]int{
			"input_tokens":  inputTokens,
			"output_tokens": outputTokens,
		},
	}
	eventJSON, _ := json.Marshal(event)
	return fmt.Sprintf("event: message_delta\ndata: %s\n\n", eventJSON)
}

// IsMessageStartEvent 检测是否为 message_start 事件
func IsMessageStartEvent(event string) bool {
	return strings.Contains(event, "\"type\":\"message_start\"") ||
		strings.Contains(event, "\"type\": \"message_start\"")
}

// PatchMessageStartEvent 修补 message_start 事件中的 id 和 model 字段
func PatchMessageStartEvent(event string, requestModel string, rewriteModel bool, enableLog bool) string {
	return patchMessageStartEventWithLogTag(event, requestModel, rewriteModel, enableLog, "")
}

func patchMessageStartEventWithLogTag(event string, requestModel string, rewriteModel bool, enableLog bool, logTag string) string {
	if !IsMessageStartEvent(event) {
		return event
	}

	var result strings.Builder
	lines := strings.Split(event, "\n")
	patched := false

	for _, line := range lines {
		if !strings.HasPrefix(line, "data: ") {
			result.WriteString(line)
			result.WriteString("\n")
			continue
		}

		jsonStr := strings.TrimPrefix(line, "data: ")
		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			result.WriteString(line)
			result.WriteString("\n")
			continue
		}

		msg, ok := data["message"].(map[string]interface{})
		if !ok {
			result.WriteString(line)
			result.WriteString("\n")
			continue
		}

		// 补全空 id
		if id, _ := msg["id"].(string); id == "" {
			msg["id"] = fmt.Sprintf("msg_%s", uuid.New().String())
			patched = true
			if enableLog {
				logWithTag(logTag, "[Messages-Stream-Patch] 补全空 message.id: %s", msg["id"])
			}
		}

		// 检查 model 一致性（仅在配置启用时改写）
		if rewriteModel {
			if responseModel, _ := msg["model"].(string); responseModel != "" && requestModel != "" && responseModel != requestModel {
				msg["model"] = requestModel
				patched = true
				if enableLog {
					logWithTag(logTag, "[Messages-Stream-Patch] 改写 message.model: %s -> %s", responseModel, requestModel)
				}
			}
		}

		if patched {
			patchedJSON, err := json.Marshal(data)
			if err != nil {
				result.WriteString(line)
				result.WriteString("\n")
				continue
			}
			result.WriteString("data: ")
			result.Write(patchedJSON)
			result.WriteString("\n")
		} else {
			result.WriteString(line)
			result.WriteString("\n")
		}
	}

	return result.String()
}

// IsMessageStopEvent 检测是否为 message_stop 事件
func IsMessageStopEvent(event string) bool {
	if strings.Contains(event, "event: message_stop") {
		return true
	}

	for _, line := range strings.Split(event, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		jsonStr := strings.TrimPrefix(line, "data: ")

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		if data["type"] == "message_stop" {
			return true
		}
	}
	return false
}

// IsMessageDeltaEvent 检测是否为 message_delta 事件
func IsMessageDeltaEvent(event string) bool {
	if strings.Contains(event, "event: message_delta") {
		return true
	}
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}
		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}
		if data["type"] == "message_delta" {
			return true
		}
	}
	return false
}

// ExtractInputTokensFromEvent 从 SSE 事件中提取 input_tokens
// 支持 message_start 事件的 message.usage.input_tokens 和顶层 usage.input_tokens
func ExtractInputTokensFromEvent(event string) int {
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		// 检查 message.usage.input_tokens (message_start 事件)
		if msg, ok := data["message"].(map[string]interface{}); ok {
			if usage, ok := msg["usage"].(map[string]interface{}); ok {
				if v, ok := usage["input_tokens"].(float64); ok && v > 0 {
					return int(v)
				}
			}
		}

		// 检查顶层 usage.input_tokens (message_delta 事件)
		if usage, ok := data["usage"].(map[string]interface{}); ok {
			if v, ok := usage["input_tokens"].(float64); ok && v > 0 {
				return int(v)
			}
		}
	}
	return 0
}

// ExtractTextFromEvent 从 SSE 事件中提取文本内容
func ExtractTextFromEvent(event string, buf *bytes.Buffer) {
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		// Claude SSE: delta.text
		if delta, ok := data["delta"].(map[string]interface{}); ok {
			if text, ok := delta["text"].(string); ok {
				buf.WriteString(text)
			}
			if partialJSON, ok := delta["partial_json"].(string); ok {
				buf.WriteString(partialJSON)
			}
		}

		// content_block_start 中的初始文本
		if cb, ok := data["content_block"].(map[string]interface{}); ok {
			if text, ok := cb["text"].(string); ok {
				buf.WriteString(text)
			}
		}
	}
}

// ExtractThinkingFromEvent 从 SSE 事件中提取 thinking 内容
func ExtractThinkingFromEvent(event string, buf *bytes.Buffer) {
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		if cb, ok := data["content_block"].(map[string]interface{}); ok {
			if cbType, _ := cb["type"].(string); cbType == "thinking" || cbType == "redacted_thinking" {
				if thinking, ok := cb["thinking"].(string); ok {
					buf.WriteString(thinking)
				}
			}
		}

		if delta, ok := data["delta"].(map[string]interface{}); ok {
			if deltaType, _ := delta["type"].(string); deltaType == "thinking_delta" || deltaType == "redacted_thinking_delta" {
				if thinking, ok := delta["thinking"].(string); ok {
					buf.WriteString(thinking)
				}
				if text, ok := delta["text"].(string); ok {
					buf.WriteString(text)
				}
			}
		}
	}
}

// HasClaudeThinkingDelta 判断 Claude SSE 事件是否携带非空的 thinking / redacted_thinking 增量。
// 这类增量说明模型已开始输出：与 Gemini thought、Responses reasoning 增量同等计为首内容，
// 用于结束首字等待（阶段A）。它只参与首内容判定，是否算可交付内容仍由各入口的判空口径决定；
// 空 thinking（占位 content_block_start、空字符串增量）不算。
func HasClaudeThinkingDelta(event string) bool {
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}
		var data struct {
			Type  string `json:"type"`
			Delta struct {
				Type     string `json:"type"`
				Thinking string `json:"thinking"`
				Text     string `json:"text"`
				Data     string `json:"data"`
			} `json:"delta"`
		}
		if json.Unmarshal([]byte(jsonStr), &data) != nil {
			continue
		}
		if data.Type != "content_block_delta" {
			continue
		}
		switch data.Delta.Type {
		case "thinking_delta":
			if !IsEffectivelyEmptyStreamText(data.Delta.Thinking) {
				return true
			}
		case "redacted_thinking_delta":
			// 加密思考增量只有 data 字段，没有明文 thinking；原生客户端会原样收到该块。
			if data.Delta.Data != "" || !IsEffectivelyEmptyStreamText(data.Delta.Thinking) {
				return true
			}
		}
	}
	return false
}

// DetectStreamBlacklistError 检测 SSE error 事件中是否包含应拉黑 Key 的错误
// 返回 (reason, message)，reason 非空表示应拉黑
func DetectStreamBlacklistError(event string) (reason string, message string) {
	// 检查是否为 error 事件
	isErrorEvent := false
	for _, line := range strings.Split(event, "\n") {
		if strings.HasPrefix(line, "event: ") {
			if strings.TrimPrefix(line, "event: ") == "error" {
				isErrorEvent = true
			}
			break
		}
	}

	// 即使不是显式的 event: error，也检查 data 中的 type == "error"
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		// Claude 格式: {"type":"error","error":{"type":"authentication_error","message":"..."}}
		if dataType, _ := data["type"].(string); dataType == "error" || isErrorEvent {
			if errObj, ok := data["error"].(map[string]interface{}); ok {
				errType, _ := errObj["type"].(string)
				errMsg, _ := errObj["message"].(string)
				errCode, _ := errObj["code"].(string)

				typeLower := strings.ToLower(errType)

				// 认证错误
				if typeLower == "authentication_error" || typeLower == "invalid_api_key" {
					return "authentication_error", truncateMsg(errMsg)
				}
				if isAuthenticationMessage(errMsg) {
					return "authentication_error", truncateMsg(errMsg)
				}
				// 权限错误
				if typeLower == "permission_error" || typeLower == "permission_denied" {
					return "permission_error", truncateMsg(errMsg)
				}
				if isPermissionMessage(errMsg) {
					return "permission_error", truncateMsg(errMsg)
				}
				// 周期用量上限（5 小时/每周等）：先于余额词判定，保留可解析的重置时间
				if isUsageLimitMessage(errMsg) {
					return BlacklistReasonUsageLimit, truncateMsg(errMsg)
				}
				// 余额不足（明确的错误类型或错误码）
				if typeLower == "insufficient_balance" || typeLower == "insufficient_quota" || typeLower == "billing_error" {
					return "insufficient_balance", truncateMsg(errMsg)
				}
				// 已知的余额不足错误码（如 Kimi 的 1113）
				if isInsufficientBalanceCode(errCode) || isInsufficientBalanceMessage(errMsg) {
					return "insufficient_balance", truncateMsg(errMsg)
				}
			}
			if errStr, ok := data["error"].(string); ok {
				if isAuthenticationMessage(errStr) {
					return "authentication_error", truncateMsg(errStr)
				}
				if isPermissionMessage(errStr) {
					return "permission_error", truncateMsg(errStr)
				}
				if isUsageLimitMessage(errStr) {
					return BlacklistReasonUsageLimit, truncateMsg(errStr)
				}
				if isInsufficientBalanceMessage(errStr) {
					return "insufficient_balance", truncateMsg(errStr)
				}
			}
			if msg, ok := data["message"].(string); ok {
				if isAuthenticationMessage(msg) {
					return "authentication_error", truncateMsg(msg)
				}
				if isPermissionMessage(msg) {
					return "permission_error", truncateMsg(msg)
				}
				if isUsageLimitMessage(msg) {
					return BlacklistReasonUsageLimit, truncateMsg(msg)
				}
				if isInsufficientBalanceMessage(msg) {
					return "insufficient_balance", truncateMsg(msg)
				}
			}
		}
	}
	return "", ""
}

// isInsufficientBalanceCode 检查错误码是否为已知的余额不足代码
func isInsufficientBalanceCode(code string) bool {
	knownCodes := []string{
		"1113",                 // Kimi: 余额不足或无可用资源包
		"INSUFFICIENT_BALANCE", // 通用余额不足
		"INSUFFICIENT_QUOTA",   // 通用额度不足
		"INSUFFICIENT_USER_QUOTA",
		"API_KEY_QUOTA_EXHAUSTED",
		"USAGE_LIMIT_EXCEEDED",   // 当日/周期额度耗尽
		"DAILY_LIMIT_EXCEEDED",   // 当日额度耗尽
		"SUBSCRIPTION_NOT_FOUND", // 订阅不存在/未激活
		"SUBSCRIPTION_INVALID",
		"PRE_CONSUME_TOKEN_QUOTA_FAILED",
		"PRE_CONSUME_QUOTA_FAILED",
	}
	for _, c := range knownCodes {
		if strings.EqualFold(code, c) {
			return true
		}
	}
	return false
}

// streamErrorPayload 是从单条 SSE data JSON 中提取的上游错误载荷。
type streamErrorPayload struct {
	errType  string
	errCode  string
	errMsg   string
	hasError bool
}

// parseStreamErrorPayload 解析单条 SSE data JSON 的错误形态（DetectStreamDataError
// 与 RequestSideStreamError 的唯一解析入口）：
//   - OpenAI/Gemini 风格：顶层 "error" 键（对象或字符串）
//   - Claude 风格：顶层 type=="error"（详情在 error 对象或退化到 message 键）
//   - Responses 风格：type=="response.failed"/"response.error"（详情在 response.error）
func parseStreamErrorPayload(jsonData string) streamErrorPayload {
	jsonData = strings.TrimSpace(jsonData)
	if jsonData == "" || jsonData == "[DONE]" {
		return streamErrorPayload{}
	}
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(jsonData), &data); err != nil {
		return streamErrorPayload{}
	}

	eventType, _ := data["type"].(string)
	var p streamErrorPayload

	if errObj, ok := data["error"].(map[string]interface{}); ok {
		p.errType, _ = errObj["type"].(string)
		p.errMsg, _ = errObj["message"].(string)
		if code, ok := errObj["code"].(string); ok {
			p.errCode = code
		} else if codeNum, ok := errObj["code"].(float64); ok {
			p.errCode = fmt.Sprintf("%d", int(codeNum))
		}
		// Gemini 错误对象没有 type，类别在 status 字段（UNAUTHENTICATED / PERMISSION_DENIED / ...）。
		if strings.TrimSpace(p.errType) == "" {
			p.errType = geminiStreamErrorType(errObj["status"])
		}
		p.hasError = true
	} else if errStr, ok := data["error"].(string); ok {
		p.errMsg = errStr
		p.hasError = true
	} else if eventType == "error" {
		// Claude 退化形态：type=="error" 且错误详情在顶层 message
		if msg, ok := data["message"].(string); ok && strings.TrimSpace(msg) != "" {
			p.errMsg = msg
			p.hasError = true
		}
	} else if eventType == "response.failed" || eventType == "response.error" {
		if response, ok := data["response"].(map[string]interface{}); ok {
			if errObj, ok := response["error"].(map[string]interface{}); ok {
				p.errType, _ = errObj["type"].(string)
				p.errMsg, _ = errObj["message"].(string)
				p.errCode, _ = errObj["code"].(string)
			}
		}
		p.hasError = true
	}

	return p
}

// geminiStreamErrorType 把 Gemini 错误对象的 status 归入流内错误词汇表：
// UNAUTHENTICATED 按认证类、PERMISSION_DENIED 按权限类，交给既有的 Key 拉黑判定。
// 其余 status 不按状态名归类（Gemini 的无效 Key 也用 INVALID_ARGUMENT 返回，
// 终态与否交给文案词汇表），原样返回作为最终错误体的 type，避免退化成数值 code。
func geminiStreamErrorType(statusValue interface{}) string {
	status, _ := statusValue.(string)
	status = strings.TrimSpace(status)
	switch strings.ToUpper(status) {
	case "UNAUTHENTICATED":
		return "authentication_error"
	case "PERMISSION_DENIED":
		return "permission_error"
	}
	return status
}

// DetectStreamDataError 检测单条 SSE data JSON 是否为错误事件，并复用拉黑分类词汇表。
// 覆盖 chat/gemini 客户端路径的原始上游错误形态（这两个协议的预检测发生在
// 协议转换之前，只能按原始 data 识别）。
//
// jsonData 为去掉 "data:" 前缀后的 JSON 文本；[DONE] 与普通内容 chunk 返回 isErr=false。
// isErr=true 且 reason 非空表示应拉黑 Key（recoverAt 为上游文案中的恢复时间，可为空）；
// isErr=true 且 reason 为空表示普通上游错误（Header 未写，可安全 failover）。
func DetectStreamDataError(jsonData string) (reason string, message string, recoverAt string, isErr bool) {
	p := parseStreamErrorPayload(jsonData)
	if !p.hasError {
		return "", "", "", false
	}
	errMsg := p.errMsg
	if strings.TrimSpace(errMsg) == "" {
		errMsg = "upstream returned an error event"
	}

	// 拉黑分类复用 DetectStreamBlacklistError 的词汇表，保持单一事实源。
	// type 缺失时用 code 回填（与 responses 预检的 detectResponsesErrorBlacklist
	// 及 ShouldBlacklistKey 的 code 兜底语义一致）。
	payloadType := p.errType
	if strings.TrimSpace(payloadType) == "" {
		payloadType = p.errCode
	}
	payload, err := json.Marshal(map[string]interface{}{
		"type": "error",
		"error": map[string]interface{}{
			"type":    payloadType,
			"code":    p.errCode,
			"message": errMsg,
		},
	})
	if err == nil {
		if r, m := DetectStreamBlacklistError("event: error\ndata: " + string(payload) + "\n\n"); r != "" {
			return r, m, utils.ExtractQuotaRecoverAt(m), true
		}
	}
	// 复用非流式路径（HTTP 错误状态码）的拉黑判定：它还覆盖认证/权限/余额的 type、code 词汇表
	// （如 OpenAI 的 type=invalid_request_error + code=invalid_api_key）。
	// statusCode=0 表示流内错误没有 HTTP 状态码语义，不参与按状态码的规则。
	if result := ShouldBlacklistKey(0, []byte(jsonData)); result.ShouldBlacklist {
		return result.Reason, result.Message, utils.ExtractQuotaRecoverAt(result.Message), true
	}
	return "", truncateMsg(errMsg), "", true
}

// ClassifyPreflightStreamError 将预检测阶段的流错误统一映射为 failover 家族错误。
// 预检测完成前 Header 未写，任何非客户端、非哨兵错误（provider 裸包装的上游错误
// 事件、传输层错误）都可以安全换 Key/渠道重试；统一归入 ErrEmptyStreamResponse
// 语义，避免落入 failover 执行器的"真实渠道故障"分支直接终结整个 failover 链。
func ClassifyPreflightStreamError(err error) error {
	if err == nil {
		return nil
	}
	if isClientSideError(err) {
		return err
	}
	var blErr *ErrBlacklistKey
	var rejected *UpstreamRequestRejectedError
	switch {
	case errors.Is(err, ErrStreamFirstContentTimeout),
		errors.Is(err, ErrStreamStalled),
		errors.Is(err, ErrEmptyStreamResponse),
		errors.Is(err, ErrInvalidResponseBody),
		errors.Is(err, ErrEmptyNonStreamResponse),
		errors.As(err, &blErr),
		errors.As(err, &rejected):
		return err
	}
	return fmt.Errorf("%w: %v", ErrEmptyStreamResponse, err)
}

// requestSideStreamErrorCodes 请求侧确定性错误的 type/code 词汇表。
// 与 HTTP 4xx 的「非 failover 错误」分支（invalid_request / bad_request / 内容审核）
// 同一语义：问题出在请求本身，换 Key、渠道、模型都不会让同一个畸形请求成功。
//
// 仅收录与渠道/模型无关的请求形态错误。像 model_not_found、unsupported_parameter、
// 端点不兼容这类可能被其他渠道正常服务的错误必须继续 failover，不得进入本表。
var requestSideStreamErrorCodes = map[string]struct{}{
	"invalid_request_error":    {},
	"invalid_request":          {},
	"bad_request":              {},
	"bad_request_error":        {},
	"context_length_exceeded":  {},
	"string_above_max_length":  {},
	"request_too_large":        {},
	"prompt_is_too_long":       {},
	"content_policy_violation": {},
	"content_filter_triggered": {},
}

// RequestSideStreamError 判定单条 SSE data JSON 是否为请求侧确定性错误。
// 命中时返回带原始 type/code/message 的错误，调用方应把它当作终态返回，
// 不再逐 Key/渠道重放。只按上游明确给出的 type / code 结构化字段判定，
// 不做错误文案猜测，避免把渠道侧问题误判为终态。
func RequestSideStreamError(jsonData string) *UpstreamRequestRejectedError {
	p := parseStreamErrorPayload(jsonData)
	if !p.hasError {
		return nil
	}
	if !isRequestSideStreamErrorCode(p.errType) && !isRequestSideStreamErrorCode(p.errCode) {
		return nil
	}
	errMsg := strings.TrimSpace(p.errMsg)
	if errMsg == "" {
		errMsg = "upstream rejected the request"
	}
	return &UpstreamRequestRejectedError{Type: p.errType, Code: p.errCode, Message: truncateMsg(errMsg)}
}

func isRequestSideStreamErrorCode(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" {
		return false
	}
	_, ok := requestSideStreamErrorCodes[normalized]
	return ok
}

// truncateMsg 截断消息（最多200字符）
func truncateMsg(msg string) string {
	if len(msg) > 200 {
		return utils.TruncateStringForLog(msg, 200)
	}
	return msg
}

// extractSSEEventInfo 从 SSE 事件中提取事件类型、block 索引和 block 类型
func extractSSEEventInfo(event string) (eventType string, blockIndex int, blockType string) {
	for _, line := range strings.Split(event, "\n") {
		jsonStr, ok := extractSSEJSONLine(line)
		if !ok {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
			continue
		}

		eventType, _ = data["type"].(string)
		if idx, ok := data["index"].(float64); ok {
			blockIndex = int(idx)
		}

		// 从 content_block 中提取类型
		if cb, ok := data["content_block"].(map[string]interface{}); ok {
			blockType, _ = cb["type"].(string)
		}

		return
	}
	return
}

// truncateForLog 截断字符串用于日志输出
func truncateForLog(s string, maxLen int) string {
	return utils.TruncateStringForLog(s, maxLen)
}
