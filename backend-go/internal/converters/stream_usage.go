package converters

// RequestStreamUsage 要求 Chat 上游在流式响应末尾返回 usage。
// llama-server 等上游不带 include_usage 就不返回用量，网关只能退回偏低的本地估算。
func RequestStreamUsage(chatReq map[string]interface{}) {
	options := map[string]interface{}{}
	// 复制客户端字段，避免改写其他重试仍会使用的原始请求。
	if existing, ok := chatReq["stream_options"].(map[string]interface{}); ok {
		for key, value := range existing {
			options[key] = value
		}
	}
	options["include_usage"] = true
	chatReq["stream_options"] = options
}
