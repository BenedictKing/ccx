package types

import "encoding/json"

// ClaudeRequest Claude 请求结构
// AgentContext 请求的代理上下文信息，用于 subagent 观测与角色路由
type AgentContext struct {
	AgentRole      string `json:"agentRole,omitempty"`       // "main" | "subagent" | "security_monitor" | "session_naming"
	AgentType      string `json:"agentType,omitempty"`       // "codex_subagent" | "claude_code_subagent"
	ParentThreadID string `json:"parentThreadId,omitempty"`  // Codex parent thread id
	Confidence     string `json:"agentConfidence,omitempty"` // "exact"（非 exact 的 subagent 由 RoutingRole 兜底按 main 调度）
}

// RoutingRole 返回参与调度的角色：
// - 精确识别的 subagent、security_monitor、session_naming：返回原角色，隔离亲和与凭证
// - 非 exact 的 subagent（兜底）：返回 "main"，调度上按主对话处理
func (a *AgentContext) RoutingRole() string {
	if a == nil {
		return ""
	}
	if a.AgentRole == "subagent" && a.Confidence != "exact" {
		return "main"
	}
	return a.AgentRole
}

// IsAuxiliaryRole 判断是否为旁路工具角色（安全监控、会话命名）：上下文独立于主对话，
// 走子代理渠道池但保持请求原模型，且不写入会话卡片。
func IsAuxiliaryRole(role string) bool {
	return role == "security_monitor" || role == "session_naming"
}

// UsesSubagentPool 判断路由角色是否进入子代理渠道池与独立亲和（精确 subagent 与旁路工具角色）。
func UsesSubagentPool(role string) bool {
	return role == "subagent" || IsAuxiliaryRole(role)
}

type ClaudeRequest struct {
	Model             string                 `json:"model"`
	Messages          []ClaudeMessage        `json:"messages"`
	System            interface{}            `json:"system,omitempty"` // string 或 content 数组
	MaxTokens         int                    `json:"max_tokens,omitempty"`
	Temperature       float64                `json:"temperature,omitempty"`
	TopP              float64                `json:"top_p,omitempty"`
	Stream            bool                   `json:"stream,omitempty"`
	Tools             []ClaudeTool           `json:"tools,omitempty"`
	ToolChoice        interface{}            `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool                  `json:"parallel_tool_calls,omitempty"`
	Metadata          map[string]interface{} `json:"metadata,omitempty"` // Claude Code CLI 等客户端发送的元数据
	// 结构化输出：保留原始字节，形态异常时不导致整体解析失败
	OutputConfig json.RawMessage `json:"output_config,omitempty"` // GA：{"format":{...},"effort":...}
	OutputFormat json.RawMessage `json:"output_format,omitempty"` // 旧 beta 顶层字段
}

// ClaudeMessage Claude 消息
type ClaudeMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"` // string 或 content 数组
}

// CacheControl Anthropic 缓存控制
// 用于 Claude API 请求，会序列化到 JSON（仅在发送给 Anthropic 时有效）
type CacheControl struct {
	Type string `json:"type,omitempty"` // "ephemeral"
}

// ClaudeContent Claude 内容块
type ClaudeContent struct {
	Type         string        `json:"type"` // text, tool_use, tool_result
	Text         string        `json:"text,omitempty"`
	Thinking     string        `json:"thinking,omitempty"`
	Signature    string        `json:"signature,omitempty"`
	ID           string        `json:"id,omitempty"`
	Name         string        `json:"name,omitempty"`
	Input        interface{}   `json:"input,omitempty"`
	Content      interface{}   `json:"content,omitempty"` // tool_result 的内容字段
	ToolUseID    string        `json:"tool_use_id,omitempty"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
}

// ClaudeTool Claude 工具定义
type ClaudeTool struct {
	Name         string        `json:"name"`
	Description  string        `json:"description,omitempty"`
	InputSchema  interface{}   `json:"input_schema"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
}

// ClaudeResponse Claude 响应
type ClaudeResponse struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	Role       string          `json:"role"`
	Model      string          `json:"model,omitempty"`
	Content    []ClaudeContent `json:"content"`
	StopReason string          `json:"stop_reason,omitempty"`
	Usage      *Usage          `json:"usage,omitempty"`
	// 未建模的上游顶层字段保留原始 JSON，避免数值精度损失。
	ExtraFields map[string]json.RawMessage `json:"-"`
}

type claudeResponseAlias ClaudeResponse

var claudeResponseKnownFields = map[string]struct{}{
	"id": {}, "type": {}, "role": {}, "model": {},
	"content": {}, "stop_reason": {}, "usage": {},
}

func (r *ClaudeResponse) UnmarshalJSON(data []byte) error {
	var response claudeResponseAlias
	if err := json.Unmarshal(data, &response); err != nil {
		return err
	}
	var extra map[string]json.RawMessage
	if err := json.Unmarshal(data, &extra); err != nil {
		return err
	}
	for key := range claudeResponseKnownFields {
		delete(extra, key)
	}
	if len(extra) > 0 {
		response.ExtraFields = extra
	}
	*r = ClaudeResponse(response)
	return nil
}

func (r ClaudeResponse) MarshalJSON() ([]byte, error) {
	base, err := json.Marshal(claudeResponseAlias(r))
	if err != nil || len(r.ExtraFields) == 0 {
		return base, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(base, &fields); err != nil {
		return nil, err
	}
	for key, value := range r.ExtraFields {
		// 已声明字段即使因 omitempty 省略，也不能被扩展字段覆盖。
		if _, known := claudeResponseKnownFields[key]; !known {
			fields[key] = value
		}
	}
	return json.Marshal(fields)
}

// OpenAIRequest OpenAI 请求结构
type OpenAIRequest struct {
	Model               string          `json:"model"`
	Messages            []OpenAIMessage `json:"messages"`
	MaxCompletionTokens int             `json:"max_completion_tokens,omitempty"`
	Temperature         float64         `json:"temperature,omitempty"`
	Stream              bool            `json:"stream,omitempty"`
	Tools               []OpenAITool    `json:"tools,omitempty"`
	ToolChoice          string          `json:"tool_choice,omitempty"`
}

// OpenAIMessage OpenAI 消息
type OpenAIMessage struct {
	Role             string           `json:"role"`
	Content          interface{}      `json:"content"` // string、图文 content 数组或 null
	Refusal          string           `json:"refusal,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	Reasoning        string           `json:"reasoning,omitempty"` // vLLM 兼容：新版 vLLM 使用 reasoning 而非 reasoning_content
	ToolCalls        []OpenAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
}

// GetReasoningContent 返回推理内容，优先 reasoning_content，回退 reasoning（vLLM 兼容）
func (m *OpenAIMessage) GetReasoningContent() string {
	if m.ReasoningContent != "" {
		return m.ReasoningContent
	}
	return m.Reasoning
}

// OpenAIToolCall OpenAI 工具调用
type OpenAIToolCall struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Function OpenAIToolCallFunction `json:"function"`
}

// OpenAIToolCallFunction OpenAI 工具调用函数
type OpenAIToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// OpenAITool OpenAI 工具定义
type OpenAITool struct {
	Type     string             `json:"type"`
	Function OpenAIToolFunction `json:"function"`
}

// OpenAIToolFunction OpenAI 工具函数
type OpenAIToolFunction struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Parameters  interface{} `json:"parameters"`
}

// OpenAIResponse OpenAI 响应
type OpenAIResponse struct {
	ID      string         `json:"id"`
	Choices []OpenAIChoice `json:"choices"`
	Usage   *Usage         `json:"usage,omitempty"`
}

// OpenAIChoice OpenAI 选择
type OpenAIChoice struct {
	Message      OpenAIMessage `json:"message"`
	FinishReason string        `json:"finish_reason,omitempty"`
}

// Usage 使用情况统计
// 完整支持 Claude API 的详细 usage 字段，包括缓存 TTL 细分
type Usage struct {
	InputTokens              int `json:"input_tokens,omitempty"`
	OutputTokens             int `json:"output_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
	// PromptTokensTotal 仅供内部统计使用，用于保留上游返回的总 prompt tokens 口径。
	// 例如 Responses/OpenAI 风格的 input_tokens 可能已包含 cached tokens，metrics 层会据此归一化未命中输入。
	PromptTokensTotal int `json:"-"`
	// 缓存 TTL 细分（参考 claude-code-hub）
	CacheCreation5mInputTokens int    `json:"cache_creation_5m_input_tokens,omitempty"` // 5分钟 TTL
	CacheCreation1hInputTokens int    `json:"cache_creation_1h_input_tokens,omitempty"` // 1小时 TTL
	CacheTTL                   string `json:"cache_ttl,omitempty"`                      // "5m" | "1h" | "mixed"
	// CacheCreation 为 Anthropic 官方嵌套的缓存写入 TTL 细分，原样透传给客户端。
	CacheCreation *CacheCreationBreakdown `json:"cache_creation,omitempty"`
	// OpenAI 兼容字段
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
}

// CacheCreationBreakdown 对应 Anthropic usage.cache_creation 对象。
type CacheCreationBreakdown struct {
	Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
}

// CacheCreationSplit 返回 5 分钟与 1 小时缓存写入量：平铺字段优先，缺失时读取官方嵌套字段。
func (u *Usage) CacheCreationSplit() (fiveMinute, oneHour int) {
	if u == nil {
		return 0, 0
	}
	fiveMinute, oneHour = u.CacheCreation5mInputTokens, u.CacheCreation1hInputTokens
	if fiveMinute == 0 && oneHour == 0 && u.CacheCreation != nil {
		fiveMinute, oneHour = u.CacheCreation.Ephemeral5mInputTokens, u.CacheCreation.Ephemeral1hInputTokens
	}
	return fiveMinute, oneHour
}

// CacheTTLLabel 按缓存写入分档返回 "5m" | "1h" | "mixed"，无分档时返回空串。
func CacheTTLLabel(fiveMinute, oneHour int) string {
	switch {
	case fiveMinute > 0 && oneHour > 0:
		return "mixed"
	case oneHour > 0:
		return "1h"
	case fiveMinute > 0:
		return "5m"
	}
	return ""
}

// EffectiveCacheTTL 优先使用上游显式 cache_ttl，否则按分档推导。
func (u *Usage) EffectiveCacheTTL() string {
	if u == nil {
		return ""
	}
	if u.CacheTTL != "" {
		return u.CacheTTL
	}
	return CacheTTLLabel(u.CacheCreationSplit())
}

// ProviderRequest 提供商请求（通用）
type ProviderRequest struct {
	URL     string
	Method  string
	Headers map[string]string
	Body    interface{}
}

// ProviderResponse 提供商响应（通用）
type ProviderResponse struct {
	StatusCode int
	Headers    map[string][]string
	Body       []byte
	Stream     bool
}
