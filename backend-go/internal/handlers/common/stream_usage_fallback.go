package common

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// streamUsageRejected 记录不接受 stream_options 的 Chat 上游（地址 + 模型），仅进程内有效。
var streamUsageRejected sync.Map

// sendWithStreamUsageFallback 发送由网关转换的请求；Chat 上游明确拒绝 stream_options 时，去掉后对同一目标重发一次。
// Chat 原生入口的 stream_options 属于客户端，不得经过此函数。
func sendWithStreamUsageFallback(req *http.Request, upstream *config.UpstreamConfig, envCfg *config.EnvConfig, isStream bool, apiType string, lifecycleTrace *RequestLifecycleTrace) (*http.Response, error) {
	body := streamUsageRequestBody(req, isStream)
	if body == nil {
		return SendRequestWithLifecycleTrace(req, upstream, envCfg, isStream, apiType, lifecycleTrace)
	}
	target := req.URL.Host + req.URL.Path + "\n" + gjson.GetBytes(body, "model").String()
	if _, rejected := streamUsageRejected.Load(target); rejected {
		return SendRequestWithLifecycleTrace(withoutStreamOptions(req, body), upstream, envCfg, isStream, apiType, lifecycleTrace)
	}

	resp, err := SendRequestWithLifecycleTrace(req, upstream, envCfg, isStream, apiType, lifecycleTrace)
	if err != nil || !rejectsStreamOptions(resp) {
		return resp, err
	}
	resp.Body.Close()
	logWithTag(requestLogTagFromRequest(req), "[%s-StreamUsage] 上游不接受 stream_options (状态: %d)，去掉后重发", apiType, resp.StatusCode)

	resp, err = SendRequestWithLifecycleTrace(withoutStreamOptions(req, body), upstream, envCfg, isStream, apiType, lifecycleTrace)
	if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		streamUsageRejected.Store(target, struct{}{})
	}
	return resp, err
}

// streamUsageRequestBody 返回带 stream_options 的 Chat 流式请求体；其他请求返回 nil。
func streamUsageRequestBody(req *http.Request, isStream bool) []byte {
	if !isStream || req.GetBody == nil || !strings.HasSuffix(req.URL.Path, "/chat/completions") {
		return nil
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil || !gjson.GetBytes(body, "stream_options").Exists() {
		return nil
	}
	return body
}

func withoutStreamOptions(req *http.Request, body []byte) *http.Request {
	stripped, err := sjson.DeleteBytes(body, "stream_options")
	if err != nil {
		stripped = body
	}
	retry := req.Clone(req.Context())
	retry.ContentLength = int64(len(stripped))
	retry.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(stripped)), nil }
	retry.Body, _ = retry.GetBody()
	return retry
}

// rejectsStreamOptions 判断错误正文是否明确提到该参数；读取后恢复正文，供既有错误分类继续使用。
func rejectsStreamOptions(resp *http.Response) bool {
	if resp.StatusCode < 400 {
		return false
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		// 保留已读内容与原始读错误，交由调用方按原有方式处理。
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
		return false
	}
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	text := strings.ToLower(string(utils.DecompressGzipIfNeeded(resp, raw)))
	return strings.Contains(text, "stream_options") || strings.Contains(text, "include_usage")
}
