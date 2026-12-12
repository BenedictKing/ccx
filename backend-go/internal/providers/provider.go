package providers

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/gin-gonic/gin"
)

const requestBodyBytesContextKey = "requestBodyBytes"

// Provider 提供商接口
type Provider interface {
	// ConvertToProviderRequest 将 gin context 中的请求转换为目标上游的 http.Request，并返回用于日志的原始请求体
	ConvertToProviderRequest(c *gin.Context, upstream *config.UpstreamConfig, apiKey string) (*http.Request, []byte, error)

	// ConvertToClaudeResponse 将提供商响应转换为 Claude 响应
	ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error)

	// HandleStreamResponse 处理流式响应
	HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error)
}

// UpstreamStreamError 表示上游在 HTTP 200 的 SSE 流内返回了错误对象
// （如 OpenAI 兼容上游的 data: {"error":{...}}）。
// RawJSON 保留去掉 "data:" 前缀后的原始 JSON，供 handlers 层按与非流式上游错误
// 相同的词汇表分类（Key 拉黑 / 请求侧终态 / 可 failover），并在最终错误体中透传原文。
type UpstreamStreamError struct {
	// RawJSON 为上游错误事件的原始 data JSON；无法解析为 JSON 时保存原始文本。
	RawJSON string
	// Err 为面向日志的摘要，不参与 errors.Is/As 的分类匹配。
	Err error
}

func (e *UpstreamStreamError) Error() string {
	if e == nil {
		return "upstream stream error"
	}
	if e.Err == nil {
		return "upstream stream error: " + e.RawJSON
	}
	return e.Err.Error()
}

// NewUpstreamStreamError 从一条 SSE data 行构造流内错误；jsonData 为去掉 "data:" 前缀后的内容。
func NewUpstreamStreamError(jsonData string) *UpstreamStreamError {
	jsonData = strings.TrimSpace(jsonData)
	return &UpstreamStreamError{
		RawJSON: jsonData,
		Err:     fmt.Errorf("upstream stream error: %s", truncateStreamErrorForLog(jsonData, 400)),
	}
}

// truncateStreamErrorForLog 按字符数截断流内错误摘要，避免切断 UTF-8 多字节字符。
func truncateStreamErrorForLog(msg string, maxLen int) string {
	runes := []rune(msg)
	if len(runes) <= maxLen {
		return msg
	}
	return string(runes[:maxLen]) + "...(truncated)"
}

// normalizeSSEFieldLine 标准化 SSE 字段行的格式
// SSE 规范允许 "data:value" 和 "data: value" 两种格式，
// 但下游解析统一使用 "data: " 前缀，因此需要标准化。
// 例如: "data:{...}" → "data: {...}", "event:message_start" → "event: message_start"
func normalizeSSEFieldLine(line string) string {
	for _, prefix := range []string{"data:", "event:", "id:", "retry:"} {
		if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, prefix+" ") {
			return prefix + " " + line[len(prefix):]
		}
	}
	return line
}

func getRequestBodyBytes(c *gin.Context) ([]byte, error) {
	if cached, ok := c.Get(requestBodyBytesContextKey); ok {
		if bodyBytes, ok := cached.([]byte); ok {
			c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			return bodyBytes, nil
		}
	}

	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	c.Set(requestBodyBytesContextKey, bodyBytes)
	return bodyBytes, nil
}

// GetProvider 根据服务类型获取提供商
func GetProvider(serviceType string) Provider {
	switch serviceType {
	case "openai":
		return &OpenAIProvider{}
	case "gemini":
		return &GeminiProvider{}
	case "claude":
		return &ClaudeProvider{}
	case "responses", "copilot":
		return &ResponsesProvider{}
	default:
		return nil
	}
}
