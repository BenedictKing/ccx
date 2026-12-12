package providers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/converters"
	"github.com/BenedictKing/ccx/internal/copilot"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/gin-gonic/gin"
)

// ResponsesProvider Responses API 提供商
type ResponsesProvider struct {
	// 本地续轮借用网关注入的历史，其他请求可直接使用零值 provider。
	SessionManager *session.SessionManager
}

// responsesStreamToolState 保存一个 Responses function_call 的独立流状态。
// Responses 允许多个工具调用交错输出，不能用单个 currentTool 覆盖前一个调用。
type responsesStreamToolState struct {
	id     string
	name   string
	index  int
	args   strings.Builder
	closed bool
}

// ConvertToProviderRequest 将请求转换为上游格式
func (p *ResponsesProvider) ConvertToProviderRequest(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
) (*http.Request, []byte, error) {
	bodyBytes, err := getRequestBodyBytes(c)
	if err != nil {
		return nil, nil, fmt.Errorf("读取请求体失败: %w", err)
	}

	return p.ConvertBodyToProviderRequest(c, upstream, apiKey, bodyBytes, c.Request.URL.Path)
}

// ConvertBodyToProviderRequest 将指定 body 转换为上游请求（公共入口，供 compact 等场景复用）
func (p *ResponsesProvider) ConvertBodyToProviderRequest(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
	bodyBytes []byte,
	requestPath string,
) (*http.Request, []byte, error) {
	// 合法原生请求保留原始字节，仅修复协议无效的工具历史。
	reqBody, reqBodyForURL := bodyBytes, bodyBytes
	native := upstream.ServiceType == "responses" || upstream.ServiceType == "copilot"
	rewrite := len(upstream.ModelMapping) > 0 || len(upstream.ReasoningMapping) > 0 ||
		upstream.ReasoningParamStyle == "thinking" || upstream.ReasoningParamStyle == "reasoning_effort" ||
		upstream.CodexNativeToolPassthrough || upstream.IsCodexToolCompatEnabled() || upstream.StripImageGenerationTool ||
		upstream.TextVerbosity != "" || upstream.FastMode
	if native && !rewrite && !strings.HasSuffix(requestPath, "/v1/messages") && json.Valid(bodyBytes) {
		resetCodexToolContext(c)
	} else {
		providerReq, urlBody, err := p.buildProviderRequestBody(c, requestPath, bodyBytes, upstream)
		if err != nil {
			return nil, bodyBytes, err
		}
		reqBodyForURL = urlBody
		reqBody, err = utils.MarshalJSONNoEscape(providerReq)
		if err != nil {
			return nil, bodyBytes, fmt.Errorf("序列化请求失败: %w", err)
		}
	}
	if native && !strings.HasSuffix(requestPath, "/v1/messages") {
		normalizedBody, err := repairNativeResponsesToolHistory(reqBody)
		if err != nil {
			return nil, bodyBytes, fmt.Errorf("修复 Responses 工具历史失败: %w", err)
		}
		reqBody = normalizedBody
	}

	targetURL, err := p.buildRequestURL(upstream, reqBodyForURL)
	if err != nil {
		return nil, bodyBytes, err
	}

	requestAPIKey := apiKey
	if upstream.ServiceType == "copilot" {
		copilotToken, copilotBaseURL, err := copilot.ResolveTokenWithProxy(c.Request.Context(), apiKey, upstream.ProxyURL)
		if err != nil {
			return nil, bodyBytes, fmt.Errorf("获取 GitHub Copilot token 失败: %w", err)
		}
		requestAPIKey = copilotToken
		if copilotBaseURL != "" {
			targetURL = strings.TrimRight(copilotBaseURL, "/") + "/responses"
		}
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, targetURL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, bodyBytes, err
	}

	req.Header = utils.PrepareUpstreamHeaders(c, req.URL.Host)
	if upstream.ServiceType == "responses" && !strings.HasSuffix(requestPath, "/v1/messages") {
		utils.ForwardRequestQuery(req.URL, c.Request.URL)
	}
	req.Header.Del("authorization")
	req.Header.Del("x-api-key")
	req.Header.Del("x-goog-api-key")

	switch upstream.ServiceType {
	case "gemini":
		if utils.HasAuthenticationHeaderOverride(upstream.AuthHeader) {
			utils.SetAuthenticationHeaderWithOverride(req.Header, requestAPIKey, upstream.AuthHeader)
		} else {
			utils.SetGeminiAuthenticationHeader(req.Header, requestAPIKey)
		}
	case "claude":
		utils.SetAuthenticationHeaderWithOverride(req.Header, requestAPIKey, "x-api-key")
		if utils.HasAuthenticationHeaderOverride(upstream.AuthHeader) {
			utils.SetAuthenticationHeaderWithOverride(req.Header, requestAPIKey, upstream.AuthHeader)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
	case "copilot":
		copilot.ApplyRuntimeHeaders(req.Header, requestAPIKey)
	default:
		utils.SetAuthenticationHeaderWithOverride(req.Header, requestAPIKey, upstream.AuthHeader)
	}

	req.Header.Set("Content-Type", "application/json")
	if upstream.ServiceType == "copilot" {
		utils.ApplyCustomHeadersProtected(req.Header, upstream.CustomHeaders, utils.CopilotProtectedHeaders)
		copilot.ApplyRuntimeHeaders(req.Header, requestAPIKey)
	} else {
		utils.ApplyCustomHeaders(req.Header, upstream.CustomHeaders)
	}

	return req, bodyBytes, nil
}

func (p *ResponsesProvider) buildProviderRequestBody(c *gin.Context, requestPath string, bodyBytes []byte, upstream *config.UpstreamConfig) (interface{}, []byte, error) {
	resetCodexToolContext(c)
	if strings.HasSuffix(requestPath, "/v1/messages") {
		responsesReq, err := p.buildResponsesRequestFromClaude(c, bodyBytes, upstream)
		if err != nil {
			return nil, nil, fmt.Errorf("解析 Claude Messages 请求失败: %w", err)
		}
		return responsesReq, bodyBytes, nil
	}

	return p.buildResponsesProviderRequestBody(c, bodyBytes, upstream)
}

func resetCodexToolContext(c *gin.Context) {
	if c != nil {
		c.Set("codex_tool_context", nil)
		c.Set("codex_additional_tools_hoisted", false)
		c.Set("codex_merged_raw_tools", nil)
	}
}

func (p *ResponsesProvider) buildResponsesProviderRequestBody(c *gin.Context, bodyBytes []byte, upstream *config.UpstreamConfig) (interface{}, []byte, error) {
	var hoistedTools []interface{}
	var hoisted bool
	var rawRequest map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(bodyBytes))
	decoder.UseNumber()
	if err := decoder.Decode(&rawRequest); err != nil {
		return nil, nil, fmt.Errorf("解析 Responses 请求失败: %w", err)
	}
	// 原生透传保留工具声明的历史位置；兼容提升只由协议转换或显式开关触发。
	converter := converters.NewConverter(upstream.ServiceType)
	_, passthrough := converter.(*converters.ResponsesPassthroughConverter)
	sess := &session.Session{}
	if previous := toString(rawRequest["previous_response_id"]); !passthrough && previous != "" {
		saved, err := p.SessionManager.GetSessionByResponseID(previous)
		if err != nil {
			return nil, nil, fmt.Errorf("get session failed: %w", err)
		}
		if c != nil && c.GetString("copilot_route_source") != "" {
			for _, item := range saved.Messages {
				if item.EncryptedContent != "" || len(item.EncryptedFunctionArgs) > 0 {
					return nil, nil, fmt.Errorf("无法为 Copilot 跨协议续轮无损重建加密历史")
				}
			}
		}
		// 拼接快照后再归一化，避免续轮漏掉此前的增量声明；不改写持久历史。
		data, err := json.Marshal(saved.Messages)
		if err != nil {
			return nil, nil, err
		}
		var history []interface{}
		if err = converters.UnmarshalJSONPreserveNumbers(data, &history); err != nil {
			return nil, nil, err
		}
		switch input := rawRequest["input"].(type) {
		case string:
			history = append(history, map[string]interface{}{"type": "message", "role": "user", "content": input})
		case []interface{}:
			history = append(history, input...)
		default:
			return nil, nil, fmt.Errorf("不支持的 input 类型: %T", input)
		}
		rawRequest["input"] = history
		sess = &session.Session{}
	}
	if !passthrough || upstream.IsCodexToolCompatEnabled() || upstream.CodexNativeToolPassthrough {
		hoistedTools, hoisted = hoistCodexAdditionalTools(c, rawRequest)
	}

	if hoisted || !passthrough {
		normalized, err := utils.MarshalJSONNoEscape(rawRequest)
		if err != nil {
			return nil, nil, err
		}
		bodyBytes = normalized
	}
	var providerReq interface{}

	if _, ok := converter.(*converters.ResponsesPassthroughConverter); ok {
		reqMap := rawRequest
		if upstream.CodexNativeToolPassthrough {
			normalizeResponsesInputForPassthrough(reqMap)
			convertCodexToolsForPassthrough(reqMap)
		} else if upstream.IsCodexToolCompatEnabled() {
			normalizeResponsesInputForPassthrough(reqMap)
			stripCodexClientOnlyTools(reqMap)
		}
		if upstream.StripImageGenerationTool {
			stripImageGenerationFromTools(reqMap)
		}
		if model, ok := reqMap["model"].(string); ok {
			reqMap["model"] = config.RedirectModel(model, upstream)
			if effort := config.ResolveReasoningEffort(model, upstream); effort != "" {
				config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, effort)
			} else if reasoning, hasReasoning := reqMap["reasoning"]; hasReasoning {
				// 无 ReasoningMapping 配置时，按 ReasoningParamStyle 转换客户端原始 reasoning
				if upstream.ReasoningParamStyle == "thinking" {
					config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, extractEffortFromReasoning(reasoning))
				} else if upstream.ReasoningParamStyle == "reasoning_effort" {
					config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, extractEffortFromReasoning(reasoning))
				}
				// 默认样式保持原样透传（原始 reasoning 对象直接转发）
			}
		}
		if upstream.TextVerbosity != "" {
			reqMap["text"] = map[string]interface{}{"verbosity": upstream.TextVerbosity}
		}
		if upstream.FastMode {
			reqMap["service_tier"] = "priority"
		}
		providerReq = reqMap
	} else {
		var responsesReq types.ResponsesRequest
		if err := converters.UnmarshalJSONPreserveNumbers(bodyBytes, &responsesReq); err != nil {
			return nil, nil, fmt.Errorf("解析 Responses 请求失败: %w", err)
		}

		originalModel := responsesReq.Model
		responsesReq.Model = config.RedirectModel(responsesReq.Model, upstream)
		// codexToolCompat applies to Responses -> Chat/Claude/Gemini conversion.
		// codexNativeToolPassthrough is handled only in the Responses passthrough branch above.
		if responsesReq.TransformerMetadata == nil {
			responsesReq.TransformerMetadata = make(map[string]interface{})
		}
		responsesReq.TransformerMetadata["codex_tool_compat_enabled"] = upstream.IsCodexToolCompatEnabled() || hoisted
		if hoisted {
			responsesReq.TransformerMetadata["codex_tool_context"] = converters.BuildCodexToolContextFromRaw(hoistedTools)
			responsesReq.TransformerMetadata["codex_merged_raw_tools"] = hoistedTools
		}
		responsesReq.RawTools = extractRawToolsFromRequest(bodyBytes)
		// ResponsesRequest.UnmarshalJSON 内部仍使用普通解码；从已保留精度的原始 map
		// 恢复接口字段，避免 Input、工具 schema 等扩展数字被改成 float64。
		restoreResponsesRequestJSONNumbers(&responsesReq, rawRequest)
		convertedReq, err := converter.ToProviderRequest(sess, &responsesReq)
		if err != nil {
			return nil, nil, fmt.Errorf("convert request failed: %w", err)
		}
		if c != nil {
			if ctx, ok := responsesReq.TransformerMetadata["codex_tool_context"]; ok {
				c.Set("codex_tool_context", ctx)
			}
			if tools, ok := responsesReq.TransformerMetadata["codex_merged_raw_tools"]; ok {
				c.Set("codex_merged_raw_tools", tools)
			}
		}

		// converter 路径：注入 reasoning/thinking 参数
		if reqMap, ok := convertedReq.(map[string]interface{}); ok {
			model := originalModel
			if effort := config.ResolveReasoningEffort(model, upstream); effort != "" {
				config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, effort)
			} else {
				// 无 ReasoningMapping 配置时，透传客户端原始 reasoning 并按 style 转换
				var rawReq map[string]interface{}
				if converters.UnmarshalJSONPreserveNumbers(bodyBytes, &rawReq) == nil {
					if reasoning, hasReasoning := rawReq["reasoning"]; hasReasoning {
						if upstream.ReasoningParamStyle == "thinking" {
							config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, extractEffortFromReasoning(reasoning))
						} else if upstream.ReasoningParamStyle == "reasoning_effort" {
							config.ApplyReasoningParamStyle(reqMap, upstream.ReasoningParamStyle, extractEffortFromReasoning(reasoning))
						} else {
							reqMap["reasoning"] = reasoning
						}
					}
				}
			}
			config.NormalizeReasoningObjectForUpstream(reqMap, upstream)
			if upstream.TextVerbosity != "" {
				reqMap["text"] = map[string]interface{}{"verbosity": upstream.TextVerbosity}
			}
			if upstream.FastMode {
				reqMap["service_tier"] = "priority"
			}

			// converter 路径转成 Claude/Messages 风格后，MiMo 等上游同样需要回传 reasoning_content
			if upstream.PassbackReasoningContent {
				if marshaledReq, err := utils.MarshalJSONNoEscape(reqMap); err == nil {
					var normalized map[string]interface{}
					if normalizedBytes := convertThinkingToReasoningContent(marshaledReq); converters.UnmarshalJSONPreserveNumbers(normalizedBytes, &normalized) == nil {
						reqMap = normalized
						convertedReq = reqMap
					}
				}
			}
			if upstream.StripEmptyTextBlocks {
				if normalized := stripEmptyTextBlocksFromRequestMap(reqMap); normalized != nil {
					reqMap = normalized
					convertedReq = reqMap
				}
			}
			if !upstream.PassbackThinkingBlocks {
				if normalized := stripThinkingBlocksFromRequestMap(reqMap); normalized != nil {
					reqMap = normalized
					convertedReq = reqMap
				}
			}
			if upstream.PassbackThinkingBlocks {
				if marshaledReq, err := utils.MarshalJSONNoEscape(reqMap); err == nil {
					var normalized map[string]interface{}
					if normalizedBytes := convertReasoningContentToThinkingBlocks(marshaledReq, upstream.PassbackReasoningContent); converters.UnmarshalJSONPreserveNumbers(normalizedBytes, &normalized) == nil {
						reqMap = normalized
						convertedReq = reqMap
					}
				}
			}
		}

		providerReq = convertedReq
	}

	if reqMap, ok := providerReq.(map[string]interface{}); ok {
		config.NormalizeReasoningRequestForModel(reqMap, upstream)
	}
	if upstream.NormalizeNonstandardChatRoles {
		if reqMap, ok := providerReq.(map[string]interface{}); ok {
			converters.NormalizeNonstandardChatRolesInRequest(reqMap)
		}
	}

	return providerReq, bodyBytes, nil
}

func (p *ResponsesProvider) buildResponsesRequestFromClaude(c *gin.Context, bodyBytes []byte, upstream *config.UpstreamConfig) (map[string]interface{}, error) {
	var claudeReq types.ClaudeRequest
	if err := converters.UnmarshalJSONPreserveNumbers(bodyBytes, &claudeReq); err != nil {
		return nil, err
	}

	input := make([]map[string]interface{}, 0, len(claudeReq.Messages))
	for _, msg := range claudeReq.Messages {
		role := normalizeRole(msg.Role)
		contentBlocks := make([]map[string]interface{}, 0)
		flushMessage := func() {
			if len(contentBlocks) == 0 {
				return
			}
			input = append(input, map[string]interface{}{
				"type":    "message",
				"role":    role,
				"content": contentBlocks,
			})
			contentBlocks = make([]map[string]interface{}, 0)
		}
		switch content := msg.Content.(type) {
		case string:
			if content != "" {
				contentBlocks = append(contentBlocks, map[string]interface{}{
					"type": responsesTextContentType(role),
					"text": content,
				})
			}
		case []interface{}:
			for _, rawBlock := range content {
				block, ok := rawBlock.(map[string]interface{})
				if !ok {
					continue
				}
				switch block["type"] {
				case "thinking":
					if thinking, ok := block["thinking"].(string); ok && thinking != "" {
						flushMessage()
						input = append(input, map[string]interface{}{
							"type": "reasoning",
							"summary": []map[string]interface{}{{
								"type": "summary_text",
								"text": thinking,
							}},
						})
					}
				case "text":
					if text, ok := block["text"].(string); ok && text != "" {
						contentBlocks = append(contentBlocks, map[string]interface{}{
							"type": responsesTextContentType(role),
							"text": text,
						})
					}
				case "tool_use":
					flushMessage()
					arguments, _ := utils.MarshalJSONNoEscape(block["input"])
					input = append(input, map[string]interface{}{
						"type":      "function_call",
						"call_id":   block["id"],
						"name":      block["name"],
						"arguments": string(arguments),
					})
				case "tool_result":
					flushMessage()
					resultText := extractClaudeToolResult(block["content"])
					input = append(input, map[string]interface{}{
						"type":    "function_call_output",
						"call_id": block["tool_use_id"],
						"output":  resultText,
					})
				}
			}
		}

		flushMessage()
	}

	responsesReq := map[string]interface{}{
		"model":  config.RedirectModel(claudeReq.Model, upstream),
		"input":  input,
		"stream": claudeReq.Stream,
	}
	if effort := config.ResolveReasoningEffort(claudeReq.Model, upstream); effort != "" {
		config.ApplyReasoningParamStyle(responsesReq, upstream.ReasoningParamStyle, effort)
	}
	if instructions := extractResponsesInstructions(claudeReq.System); instructions != "" {
		responsesReq["instructions"] = instructions
	}
	if claudeReq.MaxTokens > 0 {
		responsesReq["max_output_tokens"] = claudeReq.MaxTokens
	}
	if claudeReq.Temperature > 0 {
		responsesReq["temperature"] = claudeReq.Temperature
	}
	if claudeReq.TopP > 0 {
		responsesReq["top_p"] = claudeReq.TopP
	}
	if claudeReq.ToolChoice != nil {
		responsesReq["tool_choice"] = claudeReq.ToolChoice
	}
	if userID, ok := claudeReq.Metadata["user_id"].(string); ok && userID != "" {
		responsesReq["user"] = userID
	}
	if schema := claudeStructuredOutputSchema(&claudeReq); schema != nil {
		responsesReq["text"] = map[string]interface{}{
			"format": map[string]interface{}{"type": "json_schema", "name": structuredOutputName, "schema": schema},
		}
	}
	if len(claudeReq.Tools) > 0 {
		tools := make([]map[string]interface{}, 0, len(claudeReq.Tools))
		for _, tool := range claudeReq.Tools {
			item := map[string]interface{}{
				"type":       "function",
				"name":       tool.Name,
				"parameters": tool.InputSchema,
			}
			if tool.Description != "" {
				item["description"] = tool.Description
			}
			tools = append(tools, item)
		}
		responsesReq["tools"] = tools
		if claudeReq.ParallelToolCalls != nil {
			responsesReq["parallel_tool_calls"] = *claudeReq.ParallelToolCalls
		} else {
			responsesReq["parallel_tool_calls"] = true
		}
	}
	if cacheKey := utils.ExtractUnifiedSessionID(c, bodyBytes); cacheKey != "" {
		responsesReq["prompt_cache_key"] = cacheKey
	}
	return responsesReq, nil
}

func extractResponsesInstructions(system interface{}) string {
	arr, ok := system.([]interface{})
	if !ok || len(arr) == 0 {
		return extractSystemText(system)
	}

	first, ok := arr[0].(map[string]interface{})
	if !ok || first["type"] != "text" {
		return extractSystemText(system)
	}

	text, ok := first["text"].(string)
	if !ok || !strings.HasPrefix(text, "x-anthropic-billing-header:") {
		return extractSystemText(system)
	}

	return extractSystemTextBlocks(system, 1)
}

func responsesTextContentType(role string) string {
	if role == "assistant" {
		return "output_text"
	}
	return "input_text"
}

func extractClaudeToolResult(content interface{}) string {
	switch v := content.(type) {
	case string:
		return v
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			block, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if text, ok := block["text"].(string); ok && text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	default:
		bytes, _ := utils.MarshalJSONNoEscape(v)
		return string(bytes)
	}
}

func (p *ResponsesProvider) buildRequestURL(upstream *config.UpstreamConfig, bodyBytes []byte) (string, error) {
	if upstream.ServiceType == "gemini" {
		var responsesReq types.ResponsesRequest
		if err := converters.UnmarshalJSONPreserveNumbers(bodyBytes, &responsesReq); err != nil {
			return "", fmt.Errorf("解析 Responses 请求失败: %w", err)
		}
		model := config.RedirectModel(responsesReq.Model, upstream)
		action := "generateContent"
		if responsesReq.Stream {
			action = "streamGenerateContent?alt=sse"
		}
		baseURL := strings.TrimSuffix(upstream.GetEffectiveBaseURL(), "/")
		versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
		if !versionPattern.MatchString(baseURL) && !strings.HasSuffix(upstream.BaseURL, "#") {
			baseURL += "/v1beta"
		}
		return fmt.Sprintf("%s/models/%s:%s", baseURL, model, action), nil
	}
	return p.buildTargetURL(upstream), nil
}

// buildTargetURL 根据上游类型构建目标 URL
func (p *ResponsesProvider) buildTargetURL(upstream *config.UpstreamConfig) string {
	baseURL := upstream.BaseURL
	skipVersionPrefix := strings.HasSuffix(baseURL, "#")
	if skipVersionPrefix {
		baseURL = strings.TrimSuffix(baseURL, "#")
	}
	baseURL = strings.TrimSuffix(baseURL, "/")

	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	hasVersionSuffix := versionPattern.MatchString(baseURL)

	var endpoint string
	switch upstream.ServiceType {
	case "responses", "copilot":
		endpoint = "/responses"
	case "claude":
		endpoint = "/messages"
	case "gemini":
		endpoint = ""
	default:
		endpoint = "/chat/completions"
	}

	if upstream.ServiceType == "copilot" {
		if baseURL == "" {
			baseURL = copilot.DefaultAPIBaseURL
		}
		return baseURL + endpoint
	}
	if endpoint != "" && strings.HasSuffix(strings.ToLower(baseURL), endpoint) {
		return baseURL
	}
	if hasVersionSuffix || skipVersionPrefix {
		return baseURL + endpoint
	}
	return baseURL + "/v1" + endpoint
}

// ConvertToClaudeResponse 将上游响应转换为 Claude 响应
func (p *ResponsesProvider) ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error) {
	var responsesResp map[string]interface{}
	if err := converters.UnmarshalJSONPreserveNumbers(providerResp.Body, &responsesResp); err != nil {
		return nil, err
	}

	claudeResp := &types.ClaudeResponse{
		ID:      generateID(),
		Type:    "message",
		Role:    "assistant",
		Content: []types.ClaudeContent{},
	}

	if id, ok := responsesResp["id"].(string); ok && id != "" {
		claudeResp.ID = id
	}

	hasRefusal := false
	if output, ok := responsesResp["output"].([]interface{}); ok {
		for _, rawItem := range output {
			item, ok := rawItem.(map[string]interface{})
			if !ok {
				continue
			}
			switch item["type"] {
			case "reasoning":
				if thinking := responsesReasoningText(item); thinking != "" {
					claudeResp.Content = append(claudeResp.Content, types.ClaudeContent{Type: "thinking", Thinking: thinking})
				}
			case "message":
				if content, ok := item["content"].([]interface{}); ok {
					for _, rawBlock := range content {
						block, ok := rawBlock.(map[string]interface{})
						if !ok {
							continue
						}
						text := toString(block["text"])
						if block["type"] == "refusal" {
							hasRefusal = true
							text = toString(block["refusal"])
						}
						if text != "" {
							claudeResp.Content = append(claudeResp.Content, types.ClaudeContent{Type: "text", Text: text})
						}
					}
				}
			case "function_call":
				var input interface{}
				if args, ok := item["arguments"].(string); ok && args != "" {
					_ = converters.UnmarshalJSONPreserveNumbers([]byte(args), &input)
				}
				input = sanitizeClaudeToolInput(toString(item["name"]), input)
				claudeResp.Content = append(claudeResp.Content, types.ClaudeContent{
					Type:  "tool_use",
					ID:    toString(item["call_id"]),
					Name:  toString(item["name"]),
					Input: input,
				})
			}
		}
	}

	if usageRaw, ok := responsesResp["usage"].(map[string]interface{}); ok {
		claudeResp.Usage = &types.Usage{}
		if v, ok := converters.JSONInt(usageRaw["input_tokens"]); ok {
			claudeResp.Usage.InputTokens = v
			claudeResp.Usage.PromptTokensTotal = v
		}
		if v, ok := converters.JSONInt(usageRaw["output_tokens"]); ok {
			claudeResp.Usage.OutputTokens = v
		}
		if cacheCreation, ok := converters.JSONInt(usageRaw["cache_creation_input_tokens"]); ok {
			claudeResp.Usage.CacheCreationInputTokens = cacheCreation
		}
		if cacheRead, ok := converters.JSONInt(usageRaw["cache_read_input_tokens"]); ok {
			claudeResp.Usage.CacheReadInputTokens = cacheRead
		} else {
			claudeResp.Usage.CacheReadInputTokens = extractResponsesCacheReadTokens(usageRaw)
		}
		if cacheCreation5m, ok := converters.JSONInt(usageRaw["cache_creation_5m_input_tokens"]); ok {
			claudeResp.Usage.CacheCreation5mInputTokens = cacheCreation5m
		}
		if cacheCreation1h, ok := converters.JSONInt(usageRaw["cache_creation_1h_input_tokens"]); ok {
			claudeResp.Usage.CacheCreation1hInputTokens = cacheCreation1h
		}
		if cacheTTL, ok := usageRaw["cache_ttl"].(string); ok {
			claudeResp.Usage.CacheTTL = cacheTTL
		}
	}

	hasToolUse := false
	for _, block := range claudeResp.Content {
		if block.Type == "tool_use" {
			hasToolUse = true
			break
		}
	}
	if hasRefusal {
		claudeResp.StopReason = "refusal"
	} else if hasToolUse {
		claudeResp.StopReason = "tool_use"
	} else if status, _ := responsesResp["status"].(string); status == "incomplete" {
		claudeResp.StopReason = responsesIncompleteStopReason(responsesResp)
	} else {
		claudeResp.StopReason = "end_turn"
	}

	return claudeResp, nil
}

// ConvertToResponsesResponse 将上游响应转换为 Responses 格式
func (p *ResponsesProvider) ConvertToResponsesResponse(
	providerResp *types.ProviderResponse,
	upstreamType string,
	sessionID string,
) (*types.ResponsesResponse, error) {
	respMap, err := converters.JSONToMap(providerResp.Body)
	if err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}
	converter := converters.NewConverter(upstreamType)
	if upstreamType == "responses" {
		converters.NormalizeOpenRouterReasoningResponseBody(respMap)
	}
	return converter.FromProviderResponse(respMap, sessionID)
}

// HandleStreamResponse 处理流式响应
func (p *ResponsesProvider) HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error) {
	eventChan := make(chan string, 100)
	errChan := make(chan error, 1)

	go func() {
		defer close(eventChan)
		defer body.Close()

		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 0, 64*1024), utils.ResponsesSSEScannerMaxBufferSize)

		pendingEventType := ""
		messageStartSent := false
		textBlockStarted := false
		thinkingBlockStarted := false
		blockIndex := 0 // 下一个可用的 content_block 索引（thinking/text/tool_use 共享）
		textBlockIndex := -1
		thinkingBlockIndex := -1
		toolStates := make(map[string]*responsesStreamToolState)
		toolKeyByItemID := make(map[string]string)
		toolKeyByOutputIndex := make(map[int]string)
		latestInputTokens := 0
		latestOutputTokens := 0
		latestCacheCreationTokens := 0
		latestCacheReadTokens := 0
		latestCacheCreation5mTokens := 0
		latestCacheCreation1hTokens := 0
		latestCacheTTL := ""
		stopReason := "end_turn"
		emittedAnyConvertedEvent := false
		unknownEventTypes := map[string]int{}

		emitJSON := func(eventName string, payload map[string]interface{}) {
			payload["type"] = eventName
			b, _ := json.Marshal(payload)
			eventChan <- fmt.Sprintf("event: %s\ndata: %s\n\n", eventName, string(b))
			emittedAnyConvertedEvent = true
		}

		ensureMessageStart := func() {
			if !messageStartSent {
				eventChan <- buildMessageStartEvent("responses")
				messageStartSent = true
				emittedAnyConvertedEvent = true
			}
		}

		// closeOpenContentBlocks 在切换到新内容类型或结束前，闭合已打开的 thinking/text 块。
		closeOpenContentBlocks := func() {
			if thinkingBlockStarted {
				emitJSON("content_block_stop", map[string]interface{}{"index": thinkingBlockIndex})
				thinkingBlockStarted = false
			}
			if textBlockStarted {
				emitJSON("content_block_stop", map[string]interface{}{"index": textBlockIndex})
				textBlockStarted = false
			}
		}

		emitTextDelta := func(delta string) {
			ensureMessageStart()
			if thinkingBlockStarted {
				emitJSON("content_block_stop", map[string]interface{}{"index": thinkingBlockIndex})
				thinkingBlockStarted = false
			}
			if !textBlockStarted {
				textBlockIndex = blockIndex
				blockIndex++
				emitJSON("content_block_start", map[string]interface{}{
					"index":         textBlockIndex,
					"content_block": map[string]interface{}{"type": "text", "text": ""},
				})
				textBlockStarted = true
			}
			if delta != "" {
				emitJSON("content_block_delta", map[string]interface{}{
					"index": textBlockIndex,
					"delta": map[string]interface{}{"type": "text_delta", "text": delta},
				})
			}
		}

		// 同一拒答可能先发增量，再由 part、item 和 completed 重复提供完整快照。
		refusals := make(map[[2]int]*strings.Builder)
		emitRefusal := func(outputIndex, contentIndex int, text string, snapshot bool) {
			key := [2]int{outputIndex, contentIndex}
			sent := refusals[key]
			if sent == nil {
				sent = &strings.Builder{}
				refusals[key] = sent
			}
			if snapshot {
				var ok bool
				text, ok = strings.CutPrefix(text, sent.String())
				if !ok {
					return
				}
			}
			if text != "" {
				sent.WriteString(text)
				emitTextDelta(text)
			}
		}
		emitItemRefusals := func(outputIndex int, item map[string]interface{}) {
			content, _ := item["content"].([]interface{})
			for i, raw := range content {
				part, _ := raw.(map[string]interface{})
				if part["type"] == "refusal" {
					emitRefusal(outputIndex, i, toString(part["refusal"]), true)
				}
			}
		}

		responseOutputIndex := func(data map[string]interface{}) (int, bool) {
			value, ok := converters.JSONInt(data["output_index"])
			return value, ok
		}

		responseItemID := func(data map[string]interface{}, item map[string]interface{}) string {
			for _, value := range []interface{}{data["item_id"], item["id"], item["call_id"]} {
				if id := toString(value); id != "" {
					return id
				}
			}
			return ""
		}

		responseToolName := func(data map[string]interface{}, item map[string]interface{}) string {
			if name := toString(item["name"]); name != "" {
				return name
			}
			return toString(data["name"])
		}

		lookupToolState := func(data map[string]interface{}, item map[string]interface{}) *responsesStreamToolState {
			if itemID := responseItemID(data, item); itemID != "" {
				if key := toolKeyByItemID[itemID]; key != "" {
					return toolStates[key]
				}
			}
			if outputIndex, ok := responseOutputIndex(data); ok {
				if key := toolKeyByOutputIndex[outputIndex]; key != "" {
					return toolStates[key]
				}
			}
			return nil
		}

		startToolState := func(data map[string]interface{}, item map[string]interface{}) *responsesStreamToolState {
			if state := lookupToolState(data, item); state != nil {
				if name := responseToolName(data, item); name != "" {
					state.name = name
				}
				if id := toString(item["call_id"]); id != "" {
					state.id = id
				}
				return state
			}

			itemID := responseItemID(data, item)
			outputIndex, hasOutputIndex := responseOutputIndex(data)
			key := itemID
			if key == "" && hasOutputIndex {
				key = fmt.Sprintf("output_index:%d", outputIndex)
			}
			if key == "" {
				key = fmt.Sprintf("sequence:%d", blockIndex)
			}
			state := &responsesStreamToolState{
				id:    toString(item["call_id"]),
				name:  responseToolName(data, item),
				index: blockIndex,
			}
			if state.id == "" {
				state.id = state.name
			}
			blockIndex++
			toolStates[key] = state
			if itemID != "" {
				toolKeyByItemID[itemID] = key
			}
			if hasOutputIndex {
				toolKeyByOutputIndex[outputIndex] = key
			}
			ensureMessageStart()
			closeOpenContentBlocks()
			emitJSON("content_block_start", map[string]interface{}{
				"index": state.index,
				"content_block": map[string]interface{}{
					"type": "tool_use",
					"id":   state.id,
					"name": state.name,
				},
			})
			return state
		}

		closeToolState := func(state *responsesStreamToolState, item map[string]interface{}) {
			if state == nil || state.closed {
				return
			}
			if name := responseToolName(nil, item); name != "" {
				state.name = name
			}
			if id := toString(item["call_id"]); id != "" {
				state.id = id
			}
			argsJSON := state.args.String()
			if strings.TrimSpace(argsJSON) == "" {
				argsJSON = toString(item["arguments"])
			}
			if strings.TrimSpace(argsJSON) == "" {
				argsJSON = toString(item["input"])
			}
			if strings.TrimSpace(argsJSON) == "" {
				argsJSON = "{}"
			}
			argsJSON = sanitizeClaudeToolArgsJSON(state.name, argsJSON)
			emitJSON("content_block_delta", map[string]interface{}{
				"index": state.index,
				"delta": map[string]interface{}{"type": "input_json_delta", "partial_json": argsJSON},
			})
			emitJSON("content_block_stop", map[string]interface{}{"index": state.index})
			state.closed = true
			stopReason = "tool_use"
		}

		finalizeOutput := func(response map[string]interface{}) {
			output, _ := response["output"].([]interface{})
			for i, rawItem := range output {
				item, _ := rawItem.(map[string]interface{})
				if item["type"] == "message" {
					emitItemRefusals(i, item)
				}
				if item["type"] != "function_call" {
					continue
				}
				state := lookupToolState(map[string]interface{}{"item_id": item["id"]}, item)
				if state == nil {
					state = startToolState(map[string]interface{}{}, item)
				}
				closeToolState(state, item)
			}
			pending := make([]*responsesStreamToolState, 0)
			for _, state := range toolStates {
				if !state.closed {
					pending = append(pending, state)
				}
			}
			sort.SliceStable(pending, func(i, j int) bool {
				return pending[i].index < pending[j].index
			})
			for _, state := range pending {
				// 有些上游的 response.completed 只有 status/usage，没有 output 数组；
				// 这里仍需闭合已累积的工具参数，避免下游收到孤立 content_block_start。
				closeToolState(state, nil)
			}
		}

		// emitClaudeError 把上游错误体转成 Claude 风格的 error 事件，
		// 使下游 PreflightStreamEvents 的 DetectStreamBlacklistError 能识别认证/余额错误并拉黑 Key，
		// 同时让空流诊断携带具体错误信息而非笼统的"未收到任何 SSE 事件"。
		emitClaudeError := func(errType, errMsg, errCode string) {
			errObj := map[string]interface{}{}
			if errType != "" {
				errObj["type"] = errType
			} else {
				errObj["type"] = "api_error"
			}
			if errMsg != "" {
				errObj["message"] = errMsg
			}
			if errCode != "" {
				errObj["code"] = errCode
			}
			payload := map[string]interface{}{"type": "error", "error": errObj}
			b, _ := json.Marshal(payload)
			eventChan <- fmt.Sprintf("event: error\ndata: %s\n\n", string(b))
			emittedAnyConvertedEvent = true
		}

		// extractUpstreamError 从 Responses 错误体（顶层 error / response.error / event:error）中提取错误信息。
		extractUpstreamError := func(data map[string]interface{}) (errType, errMsg, errCode string, ok bool) {
			candidates := []interface{}{data["error"]}
			if resp, isMap := data["response"].(map[string]interface{}); isMap {
				candidates = append(candidates, resp["error"])
			}
			for _, cand := range candidates {
				switch e := cand.(type) {
				case map[string]interface{}:
					return toString(e["type"]), toString(e["message"]), toString(e["code"]), true
				case string:
					if strings.TrimSpace(e) != "" {
						return "", e, "", true
					}
				}
			}
			// 顶层 message（部分 new-api 风格错误）
			if msg := toString(data["message"]); msg != "" {
				if dataType := toString(data["type"]); dataType == "error" {
					return "", msg, toString(data["code"]), true
				}
			}
			return "", "", "", false
		}

		for scanner.Scan() {
			line := strings.TrimSpace(normalizeSSEFieldLine(scanner.Text()))
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				pendingEventType = strings.TrimPrefix(line, "event: ")
				continue
			}
			if !strings.HasPrefix(line, "data: ") {
				continue
			}

			payloadStr := strings.TrimPrefix(line, "data: ")
			if strings.TrimSpace(payloadStr) == "[DONE]" {
				pendingEventType = ""
				continue
			}

			var data map[string]interface{}
			if err := converters.UnmarshalJSONPreserveNumbers([]byte(payloadStr), &data); err != nil {
				pendingEventType = ""
				continue
			}

			eventType := pendingEventType
			if eventType == "" {
				eventType = toString(data["type"])
			}
			pendingEventType = ""

			switch eventType {
			case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
				delta := toString(data["delta"])
				if delta == "" {
					if t := toString(data["text"]); t != "" {
						delta = t
					}
				}
				if delta == "" {
					continue
				}
				ensureMessageStart()
				// reasoning 必须在 text 之前；若已开 text 块则先闭合（异常顺序兜底）
				if textBlockStarted {
					emitJSON("content_block_stop", map[string]interface{}{"index": textBlockIndex})
					textBlockStarted = false
				}
				if !thinkingBlockStarted {
					thinkingBlockIndex = blockIndex
					blockIndex++
					emitJSON("content_block_start", map[string]interface{}{
						"index":         thinkingBlockIndex,
						"content_block": map[string]interface{}{"type": "thinking", "thinking": ""},
					})
					thinkingBlockStarted = true
				}
				emitJSON("content_block_delta", map[string]interface{}{
					"index": thinkingBlockIndex,
					"delta": map[string]interface{}{"type": "thinking_delta", "thinking": delta},
				})
			case "response.output_text.delta":
				emitTextDelta(toString(data["delta"]))
			case "response.refusal.delta", "response.refusal.done", "response.content_part.done":
				outputIndex, _ := responseOutputIndex(data)
				contentIndex, _ := converters.JSONInt(data["content_index"])
				switch eventType {
				case "response.refusal.delta":
					emitRefusal(outputIndex, contentIndex, toString(data["delta"]), false)
				case "response.refusal.done":
					emitRefusal(outputIndex, contentIndex, toString(data["refusal"]), true)
				case "response.content_part.done":
					part, _ := data["part"].(map[string]interface{})
					if part["type"] == "refusal" {
						emitRefusal(outputIndex, contentIndex, toString(part["refusal"]), true)
					}
				}
			case "response.output_item.added":
				item, _ := data["item"].(map[string]interface{})
				if toString(item["type"]) != "function_call" {
					continue
				}
				startToolState(data, item)
			case "response.function_call_arguments.delta":
				state := lookupToolState(data, nil)
				if state == nil {
					state = startToolState(data, nil)
				}
				state.args.WriteString(toString(data["delta"]))
			case "response.function_call_arguments.done":
				item, _ := data["item"].(map[string]interface{})
				state := lookupToolState(data, item)
				if state == nil {
					state = startToolState(data, item)
				}
				if name := responseToolName(data, item); name != "" {
					state.name = name
				}
				if args := toString(data["arguments"]); args != "" {
					state.args.Reset()
					state.args.WriteString(args)
				}
			case "response.output_item.done":
				item, _ := data["item"].(map[string]interface{})
				if item["type"] == "message" {
					outputIndex, _ := responseOutputIndex(data)
					emitItemRefusals(outputIndex, item)
				} else if item["type"] == "function_call" {
					state := lookupToolState(data, item)
					if state == nil {
						state = startToolState(data, item)
					}
					closeToolState(state, item)
				}
			case "response.failed", "response.error", "error":
				// 上游以 200 + SSE 形式返回错误体（new-api 等常见）。转成 Claude error 事件，
				// 让下游识别拉黑条件并给出精确诊断，而非被笼统判为空流。
				if errType, errMsg, errCode, ok := extractUpstreamError(data); ok {
					emitClaudeError(errType, errMsg, errCode)
				} else {
					emitClaudeError("", "upstream returned an error event without details", "")
				}
			case "response.completed", "response.incomplete":
				response, _ := data["response"].(map[string]interface{})
				usage, _ := response["usage"].(map[string]interface{})
				if v, ok := converters.JSONInt(usage["input_tokens"]); ok {
					latestInputTokens = v
				}
				if v, ok := converters.JSONInt(usage["output_tokens"]); ok {
					latestOutputTokens = v
				}
				if v, ok := converters.JSONInt(usage["cache_creation_input_tokens"]); ok {
					latestCacheCreationTokens = v
				}
				if v, ok := converters.JSONInt(usage["cache_read_input_tokens"]); ok {
					latestCacheReadTokens = v
				} else {
					latestCacheReadTokens = extractResponsesCacheReadTokens(usage)
				}
				if v, ok := converters.JSONInt(usage["cache_creation_5m_input_tokens"]); ok {
					latestCacheCreation5mTokens = v
				}
				if v, ok := converters.JSONInt(usage["cache_creation_1h_input_tokens"]); ok {
					latestCacheCreation1hTokens = v
				}
				if v, ok := usage["cache_ttl"].(string); ok {
					latestCacheTTL = v
				}
				status := toString(response["status"])
				finalizeOutput(response)
				if len(refusals) > 0 {
					stopReason = "refusal"
				} else if status == "incomplete" || eventType == "response.incomplete" {
					stopReason = responsesIncompleteStopReason(response)
				}
				closeOpenContentBlocks()
				ensureMessageStart()
				usagePayload := map[string]interface{}{
					"input_tokens":  latestInputTokens,
					"output_tokens": latestOutputTokens,
				}
				if latestCacheCreationTokens > 0 {
					usagePayload["cache_creation_input_tokens"] = latestCacheCreationTokens
				}
				if latestCacheReadTokens > 0 {
					usagePayload["cache_read_input_tokens"] = latestCacheReadTokens
				}
				if latestCacheCreation5mTokens > 0 {
					usagePayload["cache_creation_5m_input_tokens"] = latestCacheCreation5mTokens
				}
				if latestCacheCreation1hTokens > 0 {
					usagePayload["cache_creation_1h_input_tokens"] = latestCacheCreation1hTokens
				}
				if latestCacheTTL != "" {
					usagePayload["cache_ttl"] = latestCacheTTL
				}
				emitJSON("message_delta", map[string]interface{}{
					"delta": map[string]interface{}{
						"stop_reason":   stopReason,
						"stop_sequence": nil,
						"stop_details":  nil,
					},
					"usage": usagePayload,
				})
				emitJSON("message_stop", map[string]interface{}{})
			default:
				// 记录未识别事件类型，便于在空流时给出诊断线索。
				// 已知但无需转换的良性事件（created/in_progress/output_text.done/reasoning_summary_*.{added,done} 等）也会落到这里，
				// 仅做计数，不影响流转。
				if eventType != "" {
					unknownEventTypes[eventType]++
				}
			}
		}

		// 流自然结束但本地未产出任何可转换事件：注入一个 error 事件，
		// 使下游诊断从"未收到任何 SSE 事件"升级为携带上游事件线索，便于排查上游不兼容问题。
		if !emittedAnyConvertedEvent && len(unknownEventTypes) > 0 {
			summary := summarizeUnknownResponsesEvents(unknownEventTypes)
			emitClaudeError("upstream_unconvertible", "Responses 流仅含无法转换的事件: "+summary, "")
		}

		if err := scanner.Err(); err != nil {
			errChan <- err
		}
	}()

	return eventChan, errChan, nil
}

// summarizeUnknownResponsesEvents 把未识别事件类型按出现次数汇总成稳定字符串（用于诊断日志）。
func summarizeUnknownResponsesEvents(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s×%d", k, counts[k]))
	}
	return strings.Join(parts, ", ")
}

func extractResponsesCacheReadTokens(usage map[string]interface{}) int {
	if cacheRead, ok := converters.JSONInt(usage["cache_read_input_tokens"]); ok {
		return cacheRead
	}
	inputDetails, ok := usage["input_tokens_details"].(map[string]interface{})
	if !ok {
		return 0
	}
	if cachedTokens, ok := converters.JSONInt(inputDetails["cached_tokens"]); ok {
		return cachedTokens
	}
	return 0
}

func responsesReasoningText(item map[string]interface{}) string {
	return reasoningTextFromRaw(firstNonNil(item["summary"], item["content"]))
}

func firstNonNil(values ...interface{}) interface{} {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func reasoningTextFromRaw(raw interface{}) string {
	switch v := raw.(type) {
	case string:
		return v
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, rawPart := range v {
			if part, ok := rawPart.(map[string]interface{}); ok {
				if text, ok := part["text"].(string); ok && text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func toString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func stripCodexClientOnlyToolsFromBody(bodyBytes []byte) []byte {
	var reqMap map[string]interface{}
	if err := converters.UnmarshalJSONPreserveNumbers(bodyBytes, &reqMap); err != nil {
		return bodyBytes
	}
	stripCodexClientOnlyTools(reqMap)
	updated, err := json.Marshal(reqMap)
	if err != nil {
		return bodyBytes
	}
	return updated
}

// stripCodexClientOnlyTools 在 /v1/responses 中剥离仅对官方 Codex 有效的工具条目。
// Codex CLI 0.130+ 会在 tools 数组里混入字符串简写（如 "exec_command"、"mcp__chrome_devtools__"）
// 以及 type=namespace/custom/tool_search 等客户端侧约定对象，第三方 Responses 镜像通常不认识，
// 会直接 400（例如 anyrouter 报 "Missing required parameter: 'tools[15].tools'"）。
// 这里只保留第三方上游普遍支持的对象型工具（function/tool 等），其它条目连同 tool_choice 一起剥掉。
func stripCodexClientOnlyTools(reqMap map[string]interface{}) {
	rawTools, ok := reqMap["tools"].([]interface{})
	if !ok || len(rawTools) == 0 {
		return
	}

	kept := make([]interface{}, 0, len(rawTools))
	removed := 0
	for _, item := range rawTools {
		switch v := item.(type) {
		case string:
			removed++
		case map[string]interface{}:
			if shouldDropResponsesToolObject(v) {
				removed++
				continue
			}
			kept = append(kept, v)
		default:
			removed++
		}
	}

	if removed == 0 {
		return
	}

	if len(kept) == 0 {
		delete(reqMap, "tools")
		delete(reqMap, "tool_choice")
		delete(reqMap, "parallel_tool_calls")
		return
	}
	reqMap["tools"] = kept
	normalizeToolChoiceAfterToolStrip(reqMap, kept)
}

func stripImageGenerationFromTools(reqMap map[string]interface{}) {
	rawTools, ok := reqMap["tools"].([]interface{})
	if !ok || len(rawTools) == 0 {
		return
	}

	kept := make([]interface{}, 0, len(rawTools))
	removed := 0
	for _, item := range rawTools {
		switch v := item.(type) {
		case string:
			if strings.EqualFold(v, "image_generation") {
				removed++
				continue
			}
			kept = append(kept, v)
		case map[string]interface{}:
			if strings.EqualFold(toString(v["type"]), "image_generation") {
				removed++
				continue
			}
			kept = append(kept, v)
		default:
			kept = append(kept, item)
		}
	}

	if removed == 0 {
		return
	}

	if len(kept) == 0 {
		delete(reqMap, "tools")
		delete(reqMap, "tool_choice")
		delete(reqMap, "parallel_tool_calls")
		return
	}
	reqMap["tools"] = kept
	normalizeToolChoiceAfterToolStrip(reqMap, kept)
}

// convertCodexToolsForPassthrough 将 Codex 原生工具（custom/namespace/web_search 等）
// 转换为 OpenAI function 格式，用于透传分支。转换失败时回退到剥离逻辑。
func convertCodexToolsForPassthrough(reqMap map[string]interface{}) {
	rawTools, ok := reqMap["tools"].([]interface{})
	if !ok || len(rawTools) == 0 {
		return
	}

	converted := converters.ConvertRawToolsToOpenAI(rawTools)
	if len(converted) == 0 {
		stripCodexClientOnlyTools(reqMap)
		return
	}

	tools := make([]interface{}, 0, len(converted))
	for _, t := range converted {
		tools = append(tools, t)
	}
	reqMap["tools"] = tools

	ctx := converters.BuildCodexToolContextFromRaw(rawTools)
	reqMap["tool_choice"] = converters.ConvertToolChoiceForCodex(reqMap["tool_choice"], ctx)
}

// hoistCodexAdditionalTools 绑定协议归一化结果供流式和非流式响应还原。
func hoistCodexAdditionalTools(c *gin.Context, reqMap map[string]interface{}) ([]interface{}, bool) {
	raw, ctx, ok := converters.HoistCodexAdditionalTools(reqMap)
	if ok && c != nil {
		c.Set("codex_tool_context", ctx)
		c.Set("codex_additional_tools_hoisted", true)
		c.Set("codex_merged_raw_tools", raw)
	}
	return raw, ok
}

func normalizeToolChoiceAfterToolStrip(reqMap map[string]interface{}, keptTools []interface{}) {
	choice, ok := reqMap["tool_choice"].(map[string]interface{})
	if !ok {
		return
	}
	choiceName := extractToolChoiceName(choice)
	if choiceName == "" {
		return
	}
	if hasToolName(keptTools, choiceName) {
		return
	}
	reqMap["tool_choice"] = "auto"
}

func extractToolChoiceName(choice map[string]interface{}) string {
	if name := toString(choice["name"]); name != "" {
		return name
	}
	function, ok := choice["function"].(map[string]interface{})
	if !ok {
		return ""
	}
	return toString(function["name"])
}

func hasToolName(tools []interface{}, name string) bool {
	for _, raw := range tools {
		tool, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if toolName := toString(tool["name"]); toolName == name {
			return true
		}
		function, ok := tool["function"].(map[string]interface{})
		if !ok {
			continue
		}
		if functionName := toString(function["name"]); functionName == name {
			return true
		}
	}
	return false
}

// shouldDropResponsesToolObject 判断对象型工具条目是否为 Codex 客户端专属。
// 仅识别明确的客户端约定类型，未知类型保守保留，避免误伤上游自定义扩展。
func shouldDropResponsesToolObject(tool map[string]interface{}) bool {
	toolType := strings.ToLower(toString(tool["type"]))
	switch toolType {
	case "namespace", "custom", "local_shell", "computer_use", "tool_search":
		return true
	}
	return false
}

// 原生 HTTP Responses 不接受缺少 call_id 的工具结果；其他请求保持原始字节。
func repairNativeResponsesToolHistory(bodyBytes []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(bodyBytes))
	decoder.UseNumber()
	var reqMap map[string]interface{}
	if err := decoder.Decode(&reqMap); err != nil {
		return nil, err
	}
	input, ok := reqMap["input"].([]interface{})
	if !ok {
		return bodyBytes, nil
	}

	changed := false
	for i, rawItem := range input {
		item, ok := rawItem.(map[string]interface{})
		if !ok || toString(item["type"]) != "function_call_output" || toString(item["call_id"]) != "" {
			continue
		}
		input[i] = responsesToolHistoryMessage("user", formatFunctionCallOutputHistory(item))
		changed = true
	}
	if !changed {
		return bodyBytes, nil
	}
	reqMap["input"] = input
	return utils.MarshalJSONNoEscape(reqMap)
}

func normalizeResponsesInputForPassthrough(reqMap map[string]interface{}) {
	delete(reqMap, "internal_chat_message_metadata_passthrough")
	delete(reqMap, "transformer_metadata")

	input, ok := reqMap["input"].([]interface{})
	if !ok {
		return
	}

	stateless := toString(reqMap["previous_response_id"]) == ""
	if stateless {
		input = normalizeStatelessResponsesToolHistory(input)
		reqMap["input"] = input
	}

	for _, rawItem := range input {
		item, ok := rawItem.(map[string]interface{})
		if !ok {
			continue
		}

		stripResponsesClientOnlyInputMetadata(item)
		delete(item, "status")

		if toString(item["type"]) != "message" {
			continue
		}

		role := normalizeRole(toString(item["role"]))
		targetTextType := responsesTextContentType(role)
		content, ok := item["content"].([]interface{})
		if !ok {
			continue
		}

		for _, rawBlock := range content {
			block, ok := rawBlock.(map[string]interface{})
			if !ok {
				continue
			}
			blockType := toString(block["type"])
			if blockType == "input_text" || blockType == "output_text" {
				block["type"] = targetTextType
			}
		}
	}
}

func stripResponsesClientOnlyInputMetadata(item map[string]interface{}) {
	delete(item, "internal_chat_message_metadata_passthrough")
}

func normalizeStatelessResponsesToolHistory(input []interface{}) []interface{} {
	knownCalls := make(map[string]struct{}, len(input))
	for _, rawItem := range input {
		item, ok := rawItem.(map[string]interface{})
		if !ok {
			continue
		}
		if toString(item["type"]) == "function_call" {
			if id := toString(item["call_id"]); id != "" {
				knownCalls[id] = struct{}{}
			}
		}
	}

	normalized := make([]interface{}, 0, len(input))
	for _, rawItem := range input {
		item, ok := rawItem.(map[string]interface{})
		if !ok {
			normalized = append(normalized, rawItem)
			continue
		}

		switch toString(item["type"]) {
		case "function_call":
			normalized = append(normalized, rawItem)
		case "function_call_output":
			callID := toString(item["call_id"])
			if _, paired := knownCalls[callID]; paired {
				normalized = append(normalized, rawItem)
			} else {
				normalized = append(normalized, responsesToolHistoryMessage("user", formatFunctionCallOutputHistory(item)))
			}
		default:
			normalized = append(normalized, rawItem)
		}
	}
	return normalized
}

func responsesToolHistoryMessage(role, text string) map[string]interface{} {
	return map[string]interface{}{
		"type": "message",
		"role": role,
		"content": []interface{}{
			map[string]interface{}{
				"type": responsesTextContentType(role),
				"text": text,
			},
		},
	}
}

func formatFunctionCallOutputHistory(item map[string]interface{}) string {
	callID := toString(item["call_id"])
	output := toString(item["output"])
	if output == "" && item["output"] != nil {
		if outputJSON, err := json.Marshal(item["output"]); err == nil {
			output = string(outputJSON)
		}
	}
	if callID != "" {
		return fmt.Sprintf("Function call output (%s): %s", callID, output)
	}
	return fmt.Sprintf("Function call output: %s", output)
}

func extractEffortFromReasoning(reasoning interface{}) string {
	switch v := reasoning.(type) {
	case map[string]interface{}:
		if effort, ok := v["effort"].(string); ok {
			return effort
		}
	case string:
		return v
	}
	return ""
}

func extractRawToolsFromRequest(bodyBytes []byte) []interface{} {
	var reqMap map[string]interface{}
	if err := converters.UnmarshalJSONPreserveNumbers(bodyBytes, &reqMap); err != nil {
		return nil
	}
	rawTools, _ := reqMap["tools"].([]interface{})
	return rawTools
}

func restoreResponsesRequestJSONNumbers(req *types.ResponsesRequest, raw map[string]interface{}) {
	if req == nil || raw == nil {
		return
	}
	req.Input = raw["input"]
	req.Stop = raw["stop"]
	req.StreamOptions = raw["stream_options"]
	req.ToolChoice = raw["tool_choice"]
	req.Tools = nil
	for _, rawTool := range req.RawTools {
		if tool, ok := rawTool.(map[string]interface{}); ok {
			req.Tools = append(req.Tools, tool)
		}
	}
}
