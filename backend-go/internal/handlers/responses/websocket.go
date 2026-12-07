package responses

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/copilot"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/middleware"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"golang.org/x/net/proxy"
)

const (
	responsesWebSocketWriteTimeout      = 15 * time.Second
	responsesWebSocketReadLimit         = 32 << 20
	responsesWebSocketV2BetaHeader      = "OpenAI-Beta"
	responsesWebSocketV2BetaHeaderValue = "responses_websockets=2026-02-06"
)

var responsesWebSocketUpgrader = websocket.Upgrader{
	CheckOrigin: func(*http.Request) bool { return true },
}

// WebSocketHandler 支持 Codex 原生 Responses WebSocket 协议。
// 对原生 Responses 上游使用 WebSocket v2 透传；其他上游保留 HTTP/SSE bridge。
func WebSocketHandler(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	channelScheduler *scheduler.ChannelScheduler,
	trackers ...*WebSocketConnectionTracker,
) gin.HandlerFunc {
	var tracker *WebSocketConnectionTracker
	if len(trackers) > 0 {
		tracker = trackers[0]
	}
	httpHandler := Handler(envCfg, cfgManager, sessionManager, channelScheduler)
	bridgeRouter := gin.New()
	bridgeRouter.POST("/v1/responses", httpHandler)
	bridgeRouter.POST("/:routePrefix/v1/responses", httpHandler)

	return gin.HandlerFunc(func(c *gin.Context) {
		if !isWebSocketUpgrade(c.Request) {
			c.Status(http.StatusMethodNotAllowed)
			return
		}
		middleware.ProxyAuthMiddleware(envCfg)(c)
		if c.IsAborted() {
			return
		}

		conn, err := responsesWebSocketUpgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		ctx, cancel := context.WithCancel(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		if tracker != nil {
			if !tracker.Register(conn, cancel) {
				cancel()
				return
			}
			defer tracker.Unregister(conn)
		}
		defer cancel()
		defer conn.Close()
		conn.SetReadLimit(responsesWebSocketReadLimit)

		for {
			messageType, payload, err := conn.ReadMessage()
			if err != nil {
				if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					closeWithWebSocketError(conn, http.StatusBadRequest, "websocket_read_error", err.Error())
				}
				return
			}
			if messageType != websocket.TextMessage {
				closeWithWebSocketError(conn, http.StatusBadRequest, "invalid_message_type", "only text messages are supported")
				return
			}
			if _, err := parseWebSocketResponseCreatePayload(payload); err != nil {
				writeWebSocketError(conn, http.StatusBadRequest, "invalid_request", err.Error())
				continue
			}

			route, err := newResponsesWebSocketRoute(c, cfgManager, channelScheduler, payload)
			var selection *scheduler.SelectionResult
			if err == nil {
				selection, err = route.selectNext(false)
			}
			if err != nil {
				observer := common.NewSocketRoutingObserver(c)
				observer.Begin(payload)
				observer.Close(metrics.RoutingStatusFailed)
				writeWebSocketError(conn, http.StatusServiceUnavailable, "channel_selection_error", err.Error())
				return
			}
			if selection != nil && selection.Upstream != nil && (selection.Upstream.ServiceType == "responses" || selection.Upstream.ServiceType == "copilot") {
				if err := serveNativeResponsesWebSocket(c, cancel, conn, sessionManager, channelScheduler, route, selection, payload); err != nil {
					if ctx.Err() != nil {
						return
					}
					if errors.Is(err, copilot.ErrUnsupportedWebSocket) {
						serveResponsesWebSocketBridgeLoop(c, conn, bridgeRouter, payload)
						return
					}
					if !isWebSocketClosed(err) {
						writeWebSocketError(conn, http.StatusBadGateway, "upstream_websocket_error", err.Error())
					}
				}
				return
			}
			// 非原生上游继续使用 HTTP/SSE bridge 完成协议转换。
			serveResponsesWebSocketBridgeLoop(c, conn, bridgeRouter, payload)
			return
		}
	})
}

func isWebSocketUpgrade(r *http.Request) bool {
	return headerContainsToken(r.Header, "Connection", "upgrade") &&
		headerContainsToken(r.Header, "Upgrade", "websocket")
}

func headerContainsToken(header http.Header, key, token string) bool {
	for _, value := range header.Values(key) {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func parseWebSocketResponseCreatePayload(payload []byte) (map[string]interface{}, error) {
	var req map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if !json.Valid(payload) {
		return nil, errors.New("解析 response.create 失败: invalid JSON")
	}
	if err := decoder.Decode(&req); err != nil {
		return nil, fmt.Errorf("解析 response.create 失败: %w", err)
	}

	msgType, _ := req["type"].(string)
	if msgType != "response.create" {
		return nil, fmt.Errorf("不支持的 WebSocket 消息类型: %s", msgType)
	}
	return req, nil
}

func normalizeWebSocketResponseCreatePayload(payload []byte) ([]byte, bool, error) {
	req, err := parseWebSocketResponseCreatePayload(payload)
	if err != nil {
		return nil, false, err
	}
	warmup := req["generate"] == false

	delete(req, "type")
	delete(req, "client_metadata")
	delete(req, "generate")
	req["stream"] = true

	body, err := json.Marshal(req)
	if err != nil {
		return nil, false, fmt.Errorf("序列化 response.create 失败: %w", err)
	}
	return body, warmup, nil
}

func normalizeNativeWebSocketResponseCreatePayload(payload []byte) ([]byte, error) {
	req, err := parseWebSocketResponseCreatePayload(payload)
	if err != nil {
		return nil, err
	}
	req["stream"] = true

	body, err := utils.MarshalJSONNoEscape(req)
	if err != nil {
		return nil, fmt.Errorf("序列化 response.create 失败: %w", err)
	}
	return body, nil
}

func selectResponsesWebSocketChannel(c *gin.Context, cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler, payload []byte) (*scheduler.SelectionResult, error) {
	route, err := newResponsesWebSocketRoute(c, cfgManager, channelScheduler, payload)
	if err != nil {
		return nil, err
	}
	return route.selectNext(false)
}

type responsesWebSocketRoute struct {
	context              *gin.Context
	scheduler            *scheduler.ChannelScheduler
	options              scheduler.SelectionOptions
	baseRequirement      *scheduler.ContextRequirement
	subagent             bool
	allowRegularFallback bool
	budget               *common.RetryBudget
	fuzzyMode            bool
}

func newResponsesWebSocketRoute(c *gin.Context, cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler, payload []byte) (*responsesWebSocketRoute, error) {
	if cfgManager == nil || channelScheduler == nil {
		return nil, errors.New("Responses WebSocket 渠道调度器未初始化")
	}
	req, err := parseWebSocketResponseCreatePayload(payload)
	if err != nil {
		return nil, err
	}
	model, _ := req["model"].(string)
	userID := utils.ExtractUnifiedSessionID(c, common.NormalizeMetadataUserID(payload))
	agentCtx := utils.ExtractAgentContext(c, payload)
	var role, confidence string
	if agentCtx != nil {
		role, confidence = agentCtx.RoutingRole(), agentCtx.Confidence
		c.Set("agentContext", agentCtx)
	}
	common.SetRequestLogContextWithAgent(c, userID, countResponsesUserMessages(req["input"]), agentCtx)
	cfg := cfgManager.GetConfig()
	subagentPolicy, subagent := config.ResolveSubagentRouting(cfg, "responses", role, confidence)
	preserveSource := common.RequiresResponsesSourceAffinity(payload)
	requirement := common.BuildResponsesContextRequirement(payload, cfg.ContextRouting)
	common.ApplyAgentModelProfile(requirement, model, cfg)
	options := scheduler.SelectionOptions{
		UserID: userID, Kind: scheduler.ChannelKindResponses, Model: model,
		FailedChannels: make(map[int]bool), RoutePrefix: c.Param("routePrefix"), ChannelName: c.GetHeader("X-Channel"),
		PreserveTraceAffinity: preserveSource, AgentRole: role, AgentConfidence: confidence,
		SubagentRouting: subagentPolicy, ApplySubagentRouting: subagent, ConfigSnapshot: &cfg,
	}
	var budget *common.RetryBudget
	// An explicitly configured policy also bounds dialing across URLs, Keys and channels.
	if policy := channelScheduler.ModelFallbackPolicy(options.Kind, model, options.RoutePrefix, cfg); policy != nil {
		budget = common.NewRetryBudget(*policy)
	}
	return &responsesWebSocketRoute{
		context: c, scheduler: channelScheduler, options: options, baseRequirement: requirement, subagent: subagent,
		allowRegularFallback: common.SubagentPoolFallbackAllowed(c, subagentPolicy, subagent, preserveSource),
		budget:               budget, fuzzyMode: cfg.FuzzyModeEnabled,
	}, nil
}

func (route *responsesWebSocketRoute) selectNext(nativeOnly bool) (*scheduler.SelectionResult, error) {
	for {
		options := route.options
		common.SetSubagentRoutingContext(route.context, options.ApplySubagentRouting, route.subagent && !options.ApplySubagentRouting)
		if route.baseRequirement != nil {
			requirement := *route.baseRequirement
			options.ContextRequirement = &requirement
		}
		if nativeOnly {
			options.CandidateFilter = func(channels []scheduler.ChannelInfo, getUpstream func(scheduler.ChannelInfo) *config.UpstreamConfig, _ func(scheduler.ChannelInfo, *config.UpstreamConfig) bool) ([]scheduler.ChannelInfo, error) {
				var native []scheduler.ChannelInfo
				for _, ch := range channels {
					if upstream := getUpstream(ch); upstream != nil && (upstream.ServiceType == "responses" || upstream.ServiceType == "copilot") {
						native = append(native, ch)
					}
				}
				return native, nil
			}
		}
		selection, err := route.scheduler.SelectChannelWithOptions(route.context.Request.Context(), options)
		if err == nil {
			if selection.ContinuesRegularPoolFallback {
				common.SetSubagentRoutingContext(route.context, false, true)
			}
			return selection, nil
		}
		if !options.ApplySubagentRouting || !route.allowRegularFallback {
			return nil, err
		}
		route.options.ApplySubagentRouting = false
	}
}

func serveResponsesWebSocketBridgeLoop(
	c *gin.Context,
	conn *websocket.Conn,
	bridgeRouter http.Handler,
	firstPayload []byte,
) {
	payload := firstPayload
	for {
		if payload == nil {
			messageType, nextPayload, err := conn.ReadMessage()
			if err != nil {
				if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					closeWithWebSocketError(conn, http.StatusBadRequest, "websocket_read_error", err.Error())
				}
				return
			}
			if messageType != websocket.TextMessage {
				closeWithWebSocketError(conn, http.StatusBadRequest, "invalid_message_type", "only text messages are supported")
				return
			}
			payload = nextPayload
		}

		requestBody, warmup, err := normalizeWebSocketResponseCreatePayload(payload)
		payload = nil
		if err != nil {
			writeWebSocketError(conn, http.StatusBadRequest, "invalid_request", err.Error())
			continue
		}
		if warmup {
			if err := writeWebSocketWarmupResponse(conn); err != nil {
				return
			}
			continue
		}

		if err := serveResponseCreateOverWebSocket(c, conn, bridgeRouter, requestBody); err != nil {
			if isWebSocketClosed(err) {
				return
			}
			writeWebSocketError(conn, http.StatusInternalServerError, "stream_error", err.Error())
		}
	}
}

type nativeResponsesWebSocketRequest struct {
	URL    string
	Header http.Header
	Body   []byte
}

func serveNativeResponsesWebSocket(
	c *gin.Context,
	cancel context.CancelFunc,
	clientConn *websocket.Conn,
	sessionManager *session.SessionManager,
	channelScheduler *scheduler.ChannelScheduler,
	route *responsesWebSocketRoute,
	selection *scheduler.SelectionResult,
	firstPayload []byte,
) error {
	baseURL := ""
	userID := utils.ExtractUnifiedSessionID(c, firstPayload)
	agentCtx := common.AgentContextFromGin(c)
	agentRole := ""
	if agentCtx != nil {
		agentRole = agentCtx.RoutingRole()
	}
	observer := common.NewSocketRoutingObserver(c, func(model, actualModel string) {
		channelScheduler.TrackConversation(scheduler.ChannelKindResponses, userID, model, selection.ChannelIndex, selection.Upstream.Name, "", "", 0, agentRole, agentCtx)
		channelScheduler.RecordSuccessfulResponse(userID, model, agentRole, selection.ChannelIndex, selection.Upstream, actualModel, baseURL, c.GetBool(common.SubagentPoolFallbackKey))
	})
	firstTurn := observer.Begin(firstPayload)
	defer func() {
		if c.Request.Context().Err() != nil {
			observer.Close(metrics.RoutingStatusCancelled)
		} else {
			observer.Close(metrics.RoutingStatusFailed)
		}
	}()
	var upstreamConn *websocket.Conn
	var upstreamCopy *config.UpstreamConfig
	var firstRequest *nativeResponsesWebSocketRequest
	var apiKey string
	var err error
	for {
		var stop bool
		upstreamConn, upstreamCopy, firstRequest, apiKey, stop, err = dialNativeResponsesChannel(
			c, sessionManager, channelScheduler, route, selection, firstPayload, observer, firstTurn,
		)
		if err == nil {
			break
		}
		if stop || c.Request.Context().Err() != nil {
			return err
		}
		route.options.FailedChannels[selection.ChannelIndex] = true
		next, selectionErr := route.selectNext(true)
		if selectionErr != nil {
			return err
		}
		selection = next
	}
	baseURL = upstreamCopy.BaseURL
	defer upstreamConn.Close()
	upstreamConn.SetReadLimit(responsesWebSocketReadLimit)

	if err := writeWebSocketText(upstreamConn, firstRequest.Body); err != nil {
		return err
	}

	errCh := make(chan bool, 2)
	var relays sync.WaitGroup
	relays.Go(func() {
		_ = copyNativeResponsesClientToUpstream(c, clientConn, upstreamConn, upstreamCopy, apiKey, sessionManager, observer, agentRole)
		errCh <- true
	})
	relays.Go(func() {
		_ = copyNativeResponsesUpstreamToClient(upstreamConn, clientConn, observer)
		errCh <- false
	})
	status := metrics.RoutingStatusFailed
	select {
	case <-c.Request.Context().Done():
		status = metrics.RoutingStatusCancelled
	case clientClosed := <-errCh:
		if clientClosed || c.Request.Context().Err() != nil {
			status = metrics.RoutingStatusCancelled
		}
	}
	observer.Close(status)

	cancel()
	_ = upstreamConn.Close()
	_ = clientConn.Close()
	relays.Wait()
	return nil
}

func dialNativeResponsesChannel(
	c *gin.Context, sessions *session.SessionManager,
	channels *scheduler.ChannelScheduler, route *responsesWebSocketRoute, selection *scheduler.SelectionResult,
	payload []byte, observer *common.SocketRoutingObserver, turn *common.SocketRoutingTurn,
) (*websocket.Conn, *config.UpstreamConfig, *nativeResponsesWebSocketRequest, string, bool, error) {
	const kind = scheduler.ChannelKindResponses
	upstream := selection.Upstream
	urls := channels.GetSortedURLsForChannel(kind, selection.ChannelIndex, upstream.GetAllBaseURLs())
	manager := channels.GetResponsesMetricsManager()
	service := scheduler.NormalizedMetricsServiceType(kind, upstream.ServiceType)
	blockedKeys := make(map[string]bool)
	var lastErr error
	for _, candidate := range urls {
		attempt := upstream.Clone()
		attempt.BaseURL = candidate.URL
		actualModel := config.RedirectModel(route.options.Model, upstream)
		for _, candidateKey := range keypool.CandidatesForModel(attempt, blockedKeys, actualModel) {
			apiKey := candidateKey.APIKey
			if _, load, cooling := channels.CredentialRateLimitLoad(kind, attempt, candidateKey, time.Now()); cooling || load >= 1 {
				continue
			}
			probe := false
			if !attempt.CircuitBreakerDisabled {
				switch manager.GetKeyCircuitState(candidate.URL, apiKey, service) {
				case metrics.CircuitStateOpen:
					continue
				case metrics.CircuitStateHalfOpen:
					probe = manager.TryAcquireProbe(candidate.URL, apiKey, service)
					if !probe {
						continue
					}
				}
			}
			conn, request, stop, blocked, err := dialNativeResponsesAttempt(
				c, attempt, selection, payload, apiKey, sessions, route, observer, turn,
			)
			if probe {
				manager.ReleaseProbe(candidate.URL, apiKey, service)
			}
			if err == nil {
				channels.MarkURLSuccess(kind, selection.ChannelIndex, candidate.URL)
				return conn, attempt, request, apiKey, false, nil
			}
			lastErr = err
			if stop {
				return nil, nil, nil, "", true, err
			}
			if blocked {
				blockedKeys[apiKey] = true
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("Responses 渠道 %q 没有可用的 WebSocket 凭证", upstream.Name)
	}
	return nil, nil, nil, "", false, lastErr
}

func dialNativeResponsesAttempt(
	c *gin.Context, upstream *config.UpstreamConfig, selection *scheduler.SelectionResult,
	payload []byte, apiKey string, sessions *session.SessionManager, route *responsesWebSocketRoute,
	observer *common.SocketRoutingObserver, turn *common.SocketRoutingTurn,
) (*websocket.Conn, *nativeResponsesWebSocketRequest, bool, bool, error) {
	firstUpstream, decision := common.PinSocketModelMapping(upstream, payload)
	request, err := buildNativeResponsesWebSocketRequest(c, firstUpstream, apiKey, payload, sessions)
	if err != nil {
		// Copilot's HTTP-only models retain the existing bridge path.
		return nil, nil, true, false, err
	}
	dialer, err := newResponsesWebSocketDialer(c.Request.Context(), upstream)
	if err != nil {
		return nil, nil, false, false, err
	}
	if err := route.budget.Consume(); err != nil {
		return nil, nil, true, false, err
	}
	ctx, cancel := route.budget.AttemptContext(c.Request.Context())
	defer cancel()

	observer.Sending(turn, request.Body, firstUpstream, selection.Reason, decision, apiKey, request.Header.Get("Authorization"), request.Header.Get("x-api-key"))
	conn, response, err := dialer.DialContext(ctx, request.URL, request.Header)
	if err == nil {
		return conn, request, false, false, nil
	}
	code := 0
	var body []byte
	if response != nil {
		code = response.StatusCode
		if response.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
		}
		err = fmt.Errorf("上游 WebSocket 握手失败: HTTP %d", code)
	}
	cancelled := c.Request.Context().Err() != nil
	observer.HandshakeFailed(turn, code, cancelled)
	if cancelled {
		return nil, nil, true, false, err
	}
	if code == 0 {
		route.scheduler.MarkURLFailure(scheduler.ChannelKindResponses, selection.ChannelIndex, upstream.BaseURL)
		return nil, nil, false, false, err
	}
	retry, _ := common.ShouldRetryWithNextKeyWithLogTag(code, body, route.fuzzyMode, "Responses", "Responses-WS")
	return nil, nil, !retry, code == http.StatusUnauthorized || code == http.StatusForbidden, err
}

func buildNativeResponsesWebSocketRequest(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
	payload []byte,
	sessionManager *session.SessionManager,
) (*nativeResponsesWebSocketRequest, error) {
	providerReq, body, err := buildNativeResponsesProviderRequest(c, upstream, apiKey, payload, sessionManager)
	if err != nil {
		return nil, err
	}
	targetURL, err := httpURLToWebSocketURL(providerReq.URL.String())
	if err != nil {
		return nil, err
	}
	header := providerReq.Header.Clone()
	stripWebSocketRequestHeaders(header)
	header.Set(responsesWebSocketV2BetaHeader, responsesWebSocketV2BetaHeaderValue)
	header.Set("Content-Type", "application/json")

	return &nativeResponsesWebSocketRequest{
		URL:    targetURL,
		Header: header,
		Body:   body,
	}, nil
}

func buildNativeResponsesWebSocketBody(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
	payload []byte,
	sessionManager *session.SessionManager,
) ([]byte, error) {
	_, body, err := buildNativeResponsesProviderRequest(c, upstream, apiKey, payload, sessionManager)
	return body, err
}

func buildNativeResponsesProviderRequest(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
	payload []byte,
	sessionManager *session.SessionManager,
) (*http.Request, []byte, error) {
	body, err := normalizeNativeWebSocketResponseCreatePayload(payload)
	if err != nil {
		return nil, nil, err
	}
	upstream = upstream.Clone()
	c.Set("requestBodyBytes", body)
	route, requestAPIKey, err := providers.PrepareCopilotRoute(c, upstream, apiKey, gjson.GetBytes(body, "model").String(), "responses", true)
	if err != nil {
		return nil, nil, err
	}
	providerReq, _, err := (&providers.ResponsesProvider{SessionManager: sessionManager}).ConvertBodyToProviderRequest(
		c,
		upstream,
		requestAPIKey,
		body,
		c.Request.URL.Path,
	)
	if err != nil {
		return nil, nil, err
	}
	if err := providers.ApplyCopilotRoute(providerReq, route, upstream.CustomHeaders); err != nil {
		return nil, nil, err
	}
	if providerReq.Body == nil {
		return providerReq, body, nil
	}
	converted, err := io.ReadAll(providerReq.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 Responses WebSocket 上游请求体失败: %w", err)
	}
	return providerReq, converted, nil
}

func copyNativeResponsesClientToUpstream(
	c *gin.Context,
	clientConn *websocket.Conn,
	upstreamConn *websocket.Conn,
	upstream *config.UpstreamConfig,
	apiKey string,
	sessionManager *session.SessionManager,
	observer *common.SocketRoutingObserver,
	agentRole string,
) error {
	for {
		messageType, payload, err := clientConn.ReadMessage()
		if err != nil {
			return err
		}
		if messageType != websocket.TextMessage {
			observer.Close(metrics.RoutingStatusFailed)
			return errors.New("only text messages are supported")
		}
		turn := observer.Begin(payload)
		pinned, decision := common.PinSocketModelMapping(upstream, payload)
		body, err := buildNativeResponsesWebSocketBody(c, pinned, apiKey, payload, sessionManager)
		if err != nil {
			observer.Close(metrics.RoutingStatusFailed)
			return err
		}
		observer.Sending(turn, body, pinned, "websocket_connection", decision, apiKey)
		if err := writeWebSocketText(upstreamConn, body); err != nil {
			observer.Close(metrics.RoutingStatusFailed)
			return err
		}
	}
}

func copyNativeResponsesUpstreamToClient(upstreamConn *websocket.Conn, clientConn *websocket.Conn, observer *common.SocketRoutingObserver) error {
	for {
		messageType, payload, err := upstreamConn.ReadMessage()
		if err != nil {
			return err
		}
		if messageType != websocket.TextMessage {
			continue
		}
		if err := writeWebSocketText(clientConn, payload); err != nil {
			observer.Close(metrics.RoutingStatusCancelled)
			return err
		}
		observer.Event(payload)
	}
}

func writeWebSocketText(conn *websocket.Conn, payload []byte) error {
	_ = conn.SetWriteDeadline(time.Now().Add(responsesWebSocketWriteTimeout))
	return conn.WriteMessage(websocket.TextMessage, payload)
}

func stripWebSocketRequestHeaders(header http.Header) {
	for _, key := range []string{
		"Connection",
		"Upgrade",
		"Sec-WebSocket-Accept",
		"Sec-WebSocket-Extensions",
		"Sec-WebSocket-Key",
		"Sec-WebSocket-Protocol",
		"Sec-WebSocket-Version",
		"Host",
	} {
		header.Del(key)
	}
}

func httpURLToWebSocketURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("无效的 Responses WebSocket URL: %s", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("不支持的 Responses WebSocket URL 协议: %s", u.Scheme)
	}
	return u.String(), nil
}

func newResponsesWebSocketDialer(ctx context.Context, upstream *config.UpstreamConfig) (*websocket.Dialer, error) {
	dialer := *websocket.DefaultDialer
	if upstream != nil && upstream.InsecureSkipVerify {
		dialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	if upstream != nil && strings.TrimSpace(upstream.ProxyURL) != "" {
		if err := applyResponsesWebSocketProxy(&dialer, upstream.ProxyURL); err != nil {
			return nil, err
		}
	}
	dialTCP := dialer.NetDialContext
	if dialTCP == nil {
		dialTCP = (&net.Dialer{}).DialContext
	}
	dialer.NetDialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialTCP(dialCtx, network, addr)
		if err == nil {
			// Gorilla 升级及代理 CONNECT 会直接读写 socket，TCP 连通后的取消也要唤醒它们。
			// dialCtx 的握手超时在升级成功后即取消，连接生命周期由外层请求控制。
			context.AfterFunc(ctx, func() { _ = conn.Close() })
		}
		return conn, err
	}
	return &dialer, nil
}

func applyResponsesWebSocketProxy(dialer *websocket.Dialer, proxyAddr string) error {
	u, err := url.Parse(proxyAddr)
	if err != nil {
		return fmt.Errorf("解析 WebSocket 代理地址失败: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		dialer.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			password, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: password}
		}
		socksDialer, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
		if err != nil {
			return fmt.Errorf("创建 WebSocket SOCKS5 代理失败: %w", err)
		}
		if contextDialer, ok := socksDialer.(proxy.ContextDialer); ok {
			dialer.NetDialContext = contextDialer.DialContext
			return nil
		}
		dialer.NetDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return socksDialer.Dial(network, addr)
		}
	default:
		return fmt.Errorf("不支持的 WebSocket 代理协议: %s", u.Scheme)
	}
	return nil
}

func serveResponseCreateOverWebSocket(
	parent *gin.Context,
	conn *websocket.Conn,
	httpHandler http.Handler,
	requestBody []byte,
) error {
	req, err := http.NewRequestWithContext(
		parent.Request.Context(),
		http.MethodPost,
		parent.Request.URL.RequestURI(),
		bytes.NewReader(requestBody),
	)
	if err != nil {
		return err
	}
	copyWebSocketRequestHeaders(parent.Request.Header, req.Header)
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = int64(len(requestBody))

	writer := newResponsesWebSocketWriter(conn)
	httpHandler.ServeHTTP(writer, req)
	return writer.finish()
}

func copyWebSocketRequestHeaders(src http.Header, dst http.Header) {
	for key, values := range src {
		switch strings.ToLower(key) {
		case "connection", "upgrade", "sec-websocket-key", "sec-websocket-version", "sec-websocket-extensions", "sec-websocket-protocol":
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

type responsesWebSocketWriter struct {
	conn        *websocket.Conn
	header      http.Header
	status      int
	size        int
	written     bool
	writeErr    error
	mu          sync.Mutex
	sseBuffer   bytes.Buffer
	currentData strings.Builder
}

func newResponsesWebSocketWriter(conn *websocket.Conn) *responsesWebSocketWriter {
	return &responsesWebSocketWriter{
		conn:   conn,
		header: make(http.Header),
		status: http.StatusOK,
		size:   -1,
	}
}

func (w *responsesWebSocketWriter) Header() http.Header {
	return w.header
}

func (w *responsesWebSocketWriter) WriteHeader(statusCode int) {
	if statusCode <= 0 {
		return
	}
	if w.Written() && w.status != statusCode {
		return
	}
	w.status = statusCode
	if statusCode >= http.StatusBadRequest {
		w.writeErr = writeWebSocketError(w.conn, statusCode, "upstream_error", http.StatusText(statusCode))
	}
}

func (w *responsesWebSocketWriter) WriteHeaderNow() {
	w.written = true
	if w.size < 0 {
		w.size = 0
	}
}

func (w *responsesWebSocketWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.writeErr != nil {
		return 0, w.writeErr
	}
	w.WriteHeaderNow()
	w.size += len(data)
	if w.status >= http.StatusBadRequest {
		return len(data), nil
	}

	w.sseBuffer.Write(data)
	w.flushSSEFrames(false)
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(data), nil
}

func (w *responsesWebSocketWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *responsesWebSocketWriter) Status() int {
	return w.status
}

func (w *responsesWebSocketWriter) Size() int {
	return w.size
}

func (w *responsesWebSocketWriter) Written() bool {
	return w.written
}

func (w *responsesWebSocketWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.WriteHeaderNow()
	w.flushSSEFrames(false)
}

func (w *responsesWebSocketWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("websocket response writer does not support hijack")
}

func (w *responsesWebSocketWriter) CloseNotify() <-chan bool {
	ch := make(chan bool)
	return ch
}

func (w *responsesWebSocketWriter) Pusher() http.Pusher {
	return nil
}

func (w *responsesWebSocketWriter) finish() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushSSEFrames(true)
	return w.writeErr
}

func (w *responsesWebSocketWriter) flushSSEFrames(final bool) {
	for {
		line, ok := takeSSELine(&w.sseBuffer)
		if !ok {
			break
		}
		w.processSSELine(line)
		if w.writeErr != nil {
			return
		}
	}
	if final && w.sseBuffer.Len() > 0 {
		w.processSSELine(w.sseBuffer.String())
		w.sseBuffer.Reset()
	}
	if final && strings.TrimSpace(w.currentData.String()) != "" {
		w.sendCurrentData()
	}
}

func (w *responsesWebSocketWriter) processSSELine(line string) {
	line = strings.TrimRight(line, "\r")
	if line == "" {
		w.sendCurrentData()
		return
	}
	if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
		return
	}
	if !strings.HasPrefix(line, "data:") {
		return
	}

	data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if data == "" || data == "[DONE]" {
		return
	}
	if w.currentData.Len() > 0 {
		w.currentData.WriteByte('\n')
	}
	w.currentData.WriteString(data)
}

func (w *responsesWebSocketWriter) sendCurrentData() {
	data := strings.TrimSpace(w.currentData.String())
	w.currentData.Reset()
	if data == "" || w.writeErr != nil {
		return
	}

	_ = w.conn.SetWriteDeadline(time.Now().Add(responsesWebSocketWriteTimeout))
	w.writeErr = w.conn.WriteMessage(websocket.TextMessage, []byte(data))
}

func takeSSELine(buf *bytes.Buffer) (string, bool) {
	data := buf.Bytes()
	for i, b := range data {
		if b == '\n' {
			lineBytes := make([]byte, i)
			copy(lineBytes, data[:i])
			buf.Next(i + 1)
			return string(lineBytes), true
		}
	}
	return "", false
}

func writeWebSocketError(conn *websocket.Conn, status int, code, message string) error {
	payload, err := json.Marshal(gin.H{
		"type":        "error",
		"status_code": status,
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(responsesWebSocketWriteTimeout))
	return conn.WriteMessage(websocket.TextMessage, payload)
}

func writeWebSocketWarmupResponse(conn *websocket.Conn) error {
	created := gin.H{
		"type": "response.created",
		"response": gin.H{
			"id":     "",
			"status": "in_progress",
			"output": []interface{}{},
		},
	}
	completed := gin.H{
		"type": "response.completed",
		"response": gin.H{
			"id":       "",
			"status":   "completed",
			"output":   []interface{}{},
			"end_turn": false,
			"usage": gin.H{
				"input_tokens":  0,
				"output_tokens": 0,
				"total_tokens":  0,
			},
		},
	}
	for _, event := range []gin.H{created, completed} {
		payload, err := json.Marshal(event)
		if err != nil {
			return err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(responsesWebSocketWriteTimeout))
		if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
			return err
		}
	}
	return nil
}

func closeWithWebSocketError(conn *websocket.Conn, status int, code, message string) {
	_ = writeWebSocketError(conn, status, code, message)
	closePayload := websocket.FormatCloseMessage(websocket.CloseUnsupportedData, message)
	_ = conn.WriteControl(websocket.CloseMessage, closePayload, time.Now().Add(responsesWebSocketWriteTimeout))
}

func isWebSocketClosed(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) ||
		errors.Is(err, net.ErrClosed)
}
