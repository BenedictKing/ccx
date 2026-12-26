package handlers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/utils"
)

// ============== 缓存定义 ==============

const (
	capabilityCacheTTL       = 30 * time.Minute
	capabilityCacheMaxTTL    = 4 * time.Hour
	capabilityProbeMaxTokens = 1024
)

type capabilityCacheEntry struct {
	response  CapabilityTestResponse
	createdAt time.Time
	expiresAt time.Time
}

var capabilityCache = struct {
	sync.RWMutex
	entries map[string]*capabilityCacheEntry
}{
	entries: make(map[string]*capabilityCacheEntry),
}

var (
	capabilityClaudeProvider    providers.Provider = &providers.ClaudeProvider{}
	capabilityOpenAIProvider    providers.Provider = &providers.OpenAIProvider{}
	capabilityGeminiProvider    providers.Provider = &providers.GeminiProvider{}
	capabilityResponsesProvider providers.Provider = &providers.ResponsesProvider{}
)

func buildCapabilityCacheKey(baseURL string, apiKey string, serviceType string, protocols []string, models []string, modelMappingHash string, reasoningEfforts ...string) string {
	sorted := make([]string, len(protocols))
	copy(sorted, protocols)
	sort.Strings(sorted)

	normalizedModels := normalizeCapabilityModels(models)
	metricsKey := metrics.GenerateMetricsIdentityKey(baseURL, apiKey, serviceType)
	key := fmt.Sprintf("%s:%s:%s", metricsKey, strings.Join(sorted, ","), strings.Join(normalizedModels, ","))
	if modelMappingHash != "" {
		key += ":" + modelMappingHash
	}
	if len(reasoningEfforts) > 0 && strings.TrimSpace(reasoningEfforts[0]) != "" {
		key += ":effort=" + strings.TrimSpace(reasoningEfforts[0])
	}
	return key
}

func hashModelMapping(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteString("=>")
		sb.WriteString(m[k])
		sb.WriteByte(';')
	}
	h := sha1.Sum([]byte(sb.String()))
	return hex.EncodeToString(h[:8])
}

func normalizeCapabilityModels(models []string) []string {
	if len(models) == 0 {
		return nil
	}
	unique := make(map[string]struct{}, len(models))
	normalized := make([]string, 0, len(models))
	for _, model := range models {
		trimmed := strings.TrimSpace(model)
		if trimmed == "" {
			continue
		}
		if _, exists := unique[trimmed]; exists {
			continue
		}
		unique[trimmed] = struct{}{}
		normalized = append(normalized, trimmed)
	}
	sort.Strings(normalized)
	return normalized
}

func capabilityDefaultModelCacheKey(protocols []string, channel *config.UpstreamConfig) []string {
	models := make([]string, 0)
	for _, protocol := range protocols {
		candidates, err := capabilityModelsForChannel(protocol, channel)
		if err != nil {
			continue
		}
		for _, model := range candidates {
			models = append(models, protocol+":"+model)
		}
	}
	return normalizeCapabilityModels(models)
}

func buildCapabilityTestURL(baseURL, versionPrefix, endpoint string) string {
	skipVersionPrefix := strings.HasSuffix(baseURL, "#")
	if skipVersionPrefix {
		baseURL = strings.TrimSuffix(baseURL, "#")
	}
	baseURL = strings.TrimSuffix(baseURL, "/")

	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	hasVersionSuffix := versionPattern.MatchString(baseURL)
	if !hasVersionSuffix && !skipVersionPrefix {
		baseURL += versionPrefix
	}

	return baseURL + endpoint
}

func getCapabilityCache(key string) (*CapabilityTestResponse, bool) {
	capabilityCache.Lock()
	defer capabilityCache.Unlock()

	entry, ok := capabilityCache.entries[key]
	if !ok {
		return nil, false
	}

	now := time.Now()
	if now.After(entry.expiresAt) {
		delete(capabilityCache.entries, key)
		return nil, false
	}

	newExpiry := now.Add(capabilityCacheTTL)
	maxExpiry := entry.createdAt.Add(capabilityCacheMaxTTL)
	if newExpiry.After(maxExpiry) {
		newExpiry = maxExpiry
	}
	entry.expiresAt = newExpiry

	return &entry.response, true
}

func setCapabilityCache(key string, resp CapabilityTestResponse) {
	now := time.Now()
	capabilityCache.Lock()
	capabilityCache.entries[key] = &capabilityCacheEntry{
		response:  resp,
		createdAt: now,
		expiresAt: now.Add(capabilityCacheTTL),
	}
	capabilityCache.Unlock()
}

// PLACEHOLDER_REQUEST_BUILD

func channelKindToApiType(channelKind string) string {
	switch channelKind {
	case "messages":
		return "Messages"
	case "chat":
		return "Chat"
	case "gemini":
		return "Gemini"
	case "responses":
		return "Responses"
	case "images":
		return "Images"
	default:
		return "Messages"
	}
}

// ============== 请求构建 ==============

func capabilityTestBaseURL(channel *config.UpstreamConfig) string {
	urls := channel.GetAllBaseURLs()
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

func buildTestRequestWithModel(protocol string, channel *config.UpstreamConfig, model string, cfgManagers ...*config.ConfigManager) (*http.Request, error) {
	return buildTestRequestWithModelAndReasoningEffort(protocol, channel, model, "", cfgManagers...)
}

func buildTestRequestWithModelAndReasoningEffort(protocol string, channel *config.UpstreamConfig, model, reasoningEffort string, cfgManagers ...*config.ConfigManager) (*http.Request, error) {
	return buildTestRequestWithContext(context.Background(), protocol, channel, model, reasoningEffort, cfgManagers...)
}

func buildTestRequestWithContext(ctx context.Context, protocol string, channel *config.UpstreamConfig, model, reasoningEffort string, cfgManagers ...*config.ConfigManager) (*http.Request, error) {
	cfgManager := firstCapabilityProbeConfigManager(cfgManagers)
	globalCapabilities := capabilityProbeGlobalCapabilities(cfgManager)
	baseURL := capabilityTestBaseURL(channel)
	if baseURL == "" {
		return nil, fmt.Errorf("no base URL configured")
	}

	apiKey := ""
	if len(channel.APIKeys) > 0 {
		apiKey = channel.APIKeys[0]
	} else if len(channel.DisabledAPIKeys) > 0 {
		apiKey = channel.DisabledAPIKeys[0].Key
	} else {
		return nil, fmt.Errorf("no_api_key")
	}

	probeReasoningEffort := capabilityProbeReasoningEffort(model, channel, globalCapabilities)
	if override := strings.TrimSpace(reasoningEffort); override != "" {
		probeReasoningEffort = override
	}
	if channel.ServiceType == "copilot" {
		return buildCopilotCapabilityRequest(ctx, protocol, channel, apiKey, model, reasoningEffort, globalCapabilities)
	}

	var (
		requestURL     string
		body           []byte
		err            error
		isGemini       bool
		headerProtocol = protocol
	)

	if from, to, ok := parseCompositeProtocol(protocol); ok {
		builder, exists := getCompositePathBuilder(from, to)
		if !exists {
			return nil, unsupportedCompositePathErr(from, to)
		}
		requestURL, body, headerProtocol, err = builder(channel, apiKey, model, globalCapabilities)
		if err != nil {
			return nil, fmt.Errorf("build composite request failed: %w", err)
		}
		isGemini = headerProtocol == "gemini"
	} else {
		switch protocol {
		case "messages":
			requestURL = buildCapabilityTestURL(baseURL, "/v1", "/messages")
			body = buildMessagesProbeBody(model, globalCapabilities, channel)
			body = applyRequiredThinkingToCapabilityProbeBody(body, model, channel, globalCapabilities, reasoningEffort)
			if channel.NormalizeSystemRoleToTopLevel {
				body = providers.NormalizeSystemRoleToTopLevel(body)
			}

		case "chat":
			requestURL = buildCapabilityTestURL(baseURL, "/v1", "/chat/completions")
			body, err = json.Marshal(map[string]interface{}{
				"model": model,
				"messages": []map[string]string{
					{"role": "system", "content": "You are a helpful assistant."},
					{"role": "user", "content": "What are you best at: code generation, creative writing, or math problem solving?"},
				},
				"max_tokens":       capabilityProbeMaxTokens,
				"stream":           true,
				"reasoning_effort": probeReasoningEffort,
			})

			// PLACEHOLDER_REQUEST_BUILD_2

		case "gemini":
			requestURL = buildCapabilityTestURL(baseURL, "/v1beta", "/models/"+model+":streamGenerateContent?alt=sse")
			body, err = json.Marshal(map[string]interface{}{
				"contents": []map[string]interface{}{
					{
						"role":  "user",
						"parts": []map[string]string{{"text": "What are you best at: code generation, creative writing, or math problem solving?"}},
					},
				},
				"systemInstruction": map[string]interface{}{
					"parts": []map[string]string{{"text": "You are Gemini CLI, an interactive CLI agent specializing in software engineering tasks."}},
				},
				"generationConfig": map[string]interface{}{
					"maxOutputTokens": capabilityProbeMaxTokens,
					"thinkingConfig": map[string]interface{}{
						"thinkingLevel": probeReasoningEffort,
					},
				},
			})
			isGemini = true

		case "responses":
			requestURL = buildCapabilityTestURL(baseURL, "/v1", "/responses")
			body, err = json.Marshal(map[string]interface{}{
				"model":             model,
				"input":             "What are you best at: code generation, creative writing, or math problem solving?",
				"instructions":      "You are Codex, a coding agent based on GPT-5.",
				"max_output_tokens": capabilityProbeMaxTokens,
				"stream":            true,
				"reasoning": map[string]interface{}{
					"effort": probeReasoningEffort,
				},
			})

		default:
			return nil, fmt.Errorf("unsupported protocol: %s", protocol)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("marshal request body failed: %w", err)
	}

	req, err := http.NewRequest("POST", requestURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request failed: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	if isGemini && !utils.HasAuthenticationHeaderOverride(channel.AuthHeader) {
		utils.SetGeminiAuthenticationHeader(req.Header, apiKey)
	} else {
		utils.SetAuthenticationHeaderWithOverride(req.Header, apiKey, channel.AuthHeader)
		if headerProtocol == "messages" {
			req.Header.Set("anthropic-version", "2023-06-01")
			req.Header.Set("anthropic-beta", "claude-code-20250219,adaptive-thinking-2026-01-28,prompt-caching-scope-2026-01-05,effort-2025-11-24")
			req.Header.Set("User-Agent", "claude-cli/2.1.330 (external, cli)")
			req.Header.Set("X-App", "cli")
		}
		if headerProtocol == "responses" {
			req.Header.Set("Originator", "codex_cli_rs")
		}
		if headerProtocol == "responses" || headerProtocol == "chat" {
			req.Header.Set("User-Agent", "Codex Desktop/0.171.0-alpha.13 (Mac OS 27.2.1; arm64) unknown (Codex Desktop; 26.1117.31558)")
		}
	}

	if channel.CustomHeaders != nil {
		for key, value := range channel.CustomHeaders {
			req.Header.Set(key, value)
		}
	}

	return req, nil
}

func firstCapabilityProbeConfigManager(cfgManagers []*config.ConfigManager) *config.ConfigManager {
	if len(cfgManagers) == 0 {
		return nil
	}
	return cfgManagers[0]
}

func capabilityProbeGlobalCapabilities(cfgManager *config.ConfigManager) map[string]config.UpstreamModelCapability {
	if cfgManager == nil {
		return nil
	}
	cfg := cfgManager.GetConfig()
	return cfg.UpstreamModelCapabilities
}

func capabilityProbeRequiredThinkingEffort(model string, channel *config.UpstreamConfig, global map[string]config.UpstreamModelCapability) string {
	resolved := config.ResolveUpstreamCapability(model, channel, global)
	if resolved.Capability.ThinkingMode != "thinking" {
		return ""
	}
	for _, effort := range resolved.Capability.ReasoningEfforts {
		if effort == "high" {
			return "high"
		}
	}
	if len(resolved.Capability.ReasoningEfforts) > 0 {
		return resolved.Capability.ReasoningEfforts[0]
	}
	return "high"
}

func capabilityProbeReasoningEffort(model string, channel *config.UpstreamConfig, global map[string]config.UpstreamModelCapability) string {
	if effort := capabilityProbeRequiredThinkingEffort(model, channel, global); effort != "" {
		return effort
	}
	return "low"
}

// capabilityProbeThinkingFields 按模型 thinkingMode 生成 Messages 探测的 thinking / output_config 字段。
// adaptive 系模型的探测统一采用 adaptive 请求形状，档位通过 output_config.effort 指定。
// effort 为空时使用模型默认探测档位。
func capabilityProbeThinkingFields(model string, channel *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, effort string) map[string]interface{} {
	resolved := config.ResolveUpstreamCapability(model, channel, global)
	if isAdaptiveThinkingMode(resolved.Capability.ThinkingMode) {
		if effort == "off" || effort == "none" {
			if resolved.Capability.ThinkingMode == "adaptive_between_tools" && slices.Contains(resolved.Capability.ReasoningEfforts, "low") {
				return map[string]interface{}{
					"thinking":      map[string]interface{}{"type": "between_tools"},
					"output_config": map[string]interface{}{"effort": "low"},
				}
			}
			if resolved.Capability.ThinkingMode == "adaptive_always_on" {
				if slices.Contains(resolved.Capability.ReasoningEfforts, "low") {
					return map[string]interface{}{
						"thinking":      map[string]interface{}{"type": "adaptive"},
						"output_config": map[string]interface{}{"effort": "low"},
					}
				}
				return map[string]interface{}{"thinking": map[string]interface{}{"type": "adaptive"}}
			}
			if slices.Contains(resolved.Capability.ReasoningEfforts, "low") {
				return map[string]interface{}{
					"thinking":      map[string]interface{}{"type": "disabled"},
					"output_config": map[string]interface{}{"effort": "low"},
				}
			}
			return map[string]interface{}{"thinking": map[string]interface{}{"type": "adaptive"}}
		}
		if effort == "" && slices.Contains(resolved.Capability.ReasoningEfforts, "low") {
			effort = "low"
		}
		fields := map[string]interface{}{
			"thinking": map[string]interface{}{"type": "adaptive"},
		}
		if effort != "" {
			fields["output_config"] = map[string]interface{}{"effort": effort}
		}
		return fields
	}

	if effort == "" {
		effort = capabilityProbeRequiredThinkingEffort(model, channel, global)
	}
	if effort == "" {
		return map[string]interface{}{"thinking": map[string]interface{}{"type": "disabled"}}
	}
	return map[string]interface{}{"thinking": map[string]interface{}{"type": "enabled", "effort": effort}}
}

func isAdaptiveThinkingMode(mode string) bool {
	switch mode {
	case "adaptive", "adaptive_only", "adaptive_always_on", "adaptive_between_tools":
		return true
	default:
		return false
	}
}

// applyRequiredThinkingToCapabilityProbeBody 把显式传入的推理档位按模型 thinkingMode 写回探测请求体；
// 未传时保留 buildMessagesProbeBody 已生成的默认思考参数。
func applyRequiredThinkingToCapabilityProbeBody(body []byte, model string, channel *config.UpstreamConfig, global map[string]config.UpstreamModelCapability, reasoningEfforts ...string) []byte {
	if len(reasoningEfforts) == 0 || strings.TrimSpace(reasoningEfforts[0]) == "" {
		return body
	}
	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body
	}
	fields := capabilityProbeThinkingFields(model, channel, global, strings.TrimSpace(reasoningEfforts[0]))
	for key, value := range fields {
		req[key] = value
	}
	if _, hasOutputConfig := fields["output_config"]; !hasOutputConfig {
		if outputConfig, ok := req["output_config"].(map[string]interface{}); ok {
			delete(outputConfig, "effort")
			if len(outputConfig) == 0 {
				delete(req, "output_config")
			}
		}
	}
	updated, err := json.Marshal(req)
	if err != nil {
		return body
	}
	return updated
}

func buildTestRequest(protocol string, channel *config.UpstreamConfig) (*http.Request, error) {
	model, err := getCapabilityProbeModel(protocol)
	if err != nil {
		return nil, err
	}
	return buildTestRequestWithModel(protocol, channel, model)
}

func getCapabilityStreamProvider(protocol string) providers.Provider {
	switch protocol {
	case "messages":
		return capabilityClaudeProvider
	case "chat":
		return capabilityOpenAIProvider
	case "gemini":
		return capabilityGeminiProvider
	case "responses":
		return capabilityResponsesProvider
	default:
		return nil
	}
}

// PLACEHOLDER_STREAM

// ============== 流式响应检测 ==============

func sendAndCheckStream(ctx context.Context, channel *config.UpstreamConfig, req *http.Request, protocol string) (bool, bool, int, []byte, error) {
	envCfg := config.NewEnvConfig()
	targetProtocol := targetProtocolForCapabilityProtocol(protocol)
	if channel.ServiceType == "copilot" {
		targetProtocol = copilotProtocolForRequest(req, targetProtocol)
	}
	apiType := channelKindToApiType(targetProtocol)
	resp, err := common.SendRequest(req, channel, envCfg, true, apiType)
	if err != nil {
		return false, false, 0, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		common.LogUpstreamResponse(nil, resp, bodyBytes, envCfg, apiType)
		return false, false, resp.StatusCode, bodyBytes, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	common.LogUpstreamResponseHeaders(nil, resp, envCfg, apiType)

	provider := getCapabilityStreamProvider(targetProtocol)
	if provider == nil {
		return false, false, resp.StatusCode, nil, fmt.Errorf("unsupported protocol provider: %s", protocol)
	}

	responseLogBuffer := common.NewLimitedLogBuffer(common.MaxUpstreamResponseLogBytes)
	logFailureResponseBody := func() {
		common.LogUpstreamResponseBody(nil, responseLogBuffer.Bytes(), envCfg, apiType)
	}
	bodyReader := io.Reader(resp.Body)
	if envCfg.EnableResponseLogs && envCfg.IsDevelopment() {
		bodyReader = io.TeeReader(resp.Body, responseLogBuffer)
	}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(bodyReader))
	if err != nil {
		logFailureResponseBody()
		return false, false, resp.StatusCode, nil, err
	}

	type streamResult struct {
		preflight *common.StreamPreflightResult
		err       error
	}
	doneCh := make(chan streamResult, 1)

	go func() {
		preflight := common.PreflightStreamEventsWithOptions(eventChan, errChan, common.StreamPreflightTimeouts{}, common.StreamPreflightOptions{
			TreatThinkingAsContent: true,
		})
		if preflight.HasError {
			doneCh <- streamResult{err: preflight.Error}
			return
		}
		doneCh <- streamResult{preflight: preflight}
	}()

	readCtx, readCancel := context.WithTimeout(ctx, 30*time.Second)
	defer readCancel()

	var result streamResult
	select {
	case result = <-doneCh:
	case <-readCtx.Done():
		logFailureResponseBody()
		return false, false, resp.StatusCode, nil, fmt.Errorf("流式响应读取超时")
	}

	if result.err != nil {
		logFailureResponseBody()
		return false, false, resp.StatusCode, nil, result.err
	}

	if result.preflight == nil {
		logFailureResponseBody()
		return false, false, resp.StatusCode, nil, fmt.Errorf("流式响应预检失败")
	}

	if result.preflight.IsEmpty {
		logFailureResponseBody()
		if result.preflight.Diagnostic != "" {
			return false, false, 0, nil, fmt.Errorf("上游返回空响应 (%s)", result.preflight.Diagnostic)
		}
		return false, false, 0, nil, common.ErrEmptyStreamResponse
	}

	if isTimedOutPreflightResult(result.preflight) {
		logFailureResponseBody()
		return false, false, 0, nil, fmt.Errorf("流式响应预检超时，未收到任何 SSE 事件")
	}

	go func(eventChan <-chan string) {
		for range eventChan {
		}
	}(eventChan)

	return true, true, resp.StatusCode, nil, nil
}

func isTimedOutPreflightResult(preflight *common.StreamPreflightResult) bool {
	if preflight == nil {
		return false
	}
	return !preflight.HasError && !preflight.IsEmpty && len(preflight.BufferedEvents) == 0 && preflight.Diagnostic == "" && preflight.UnknownEventType == ""
}

// ============== 错误分类 ==============

func classifyError(err error, statusCode int, ctx context.Context) string {
	if ctx.Err() == context.DeadlineExceeded {
		return "timeout"
	}

	errStr := ""
	if err != nil {
		errStr = err.Error()
		if errors.Is(err, common.ErrEmptyStreamResponse) || strings.Contains(errStr, "上游返回空响应") {
			return "empty_response"
		}
		if errors.Is(err, common.ErrStreamFirstContentTimeout) {
			return "stream_first_content_timeout"
		}
		if errors.Is(err, common.ErrStreamStalled) {
			return "stream_stalled"
		}
	}

	if statusCode == 429 {
		return "rate_limited"
	}

	if statusCode > 0 {
		return fmt.Sprintf("http_error_%d", statusCode)
	}

	if strings.Contains(errStr, "timeout") || strings.Contains(errStr, "deadline exceeded") {
		return "timeout"
	}

	if errStr == "" {
		return "request_failed"
	}
	return "request_failed: " + errStr
}
