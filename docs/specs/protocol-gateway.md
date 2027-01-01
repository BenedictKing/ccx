# 协议网关与转换

> 状态：现行规格
> 代码基线：`53b79829`

## 1. 目标与范围

CCX 在同一监听端口提供六类代理入口，将客户端协议适配到所选渠道的上游协议，并保留状态码、响应头、流式事件和错误语义。

- 入口类型为 `messages`、`chat`、`responses`、`gemini`、`images`、`vectors`，六类配置、调度指标和日志相互隔离。
- 原生同协议默认透明转发；模型映射、显式参数覆盖、兼容开关、必要的数据修复或跨协议转换才允许改写请求。
- 大多数代理端点及 `/health` 同时支持 `/:routePrefix/...` 形式，路由前缀只参与候选过滤，不改变对外协议。
- 本文定义线上请求契约；渠道选择、重试预算、会话保存和观测口径分别见[调度规格](scheduling-and-resilience.md)、[会话规格](sessions-and-subagents.md)和[观测规格](observability-and-reporting.md)。

非目标：不把 Images/Vectors 模拟成文本聊天，不推断上游内部行为，不保证任意两个协议间所有扩展字段均可无损转换。

## 2. 协议与能力边界

| 对外入口  | 当前端点与行为                                                                                                                                                                                                                                 |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Messages  | `POST /v1/messages`；支持 Claude 原生及跨协议流式/非流式请求。`POST /v1/messages/count_tokens` 在本地估算并返回 `input_tokens`，不调用上游。                                                                                                   |
| Chat      | `POST /v1/chat/completions`；支持 OpenAI Chat 原生及与其他文本协议的转换。                                                                                                                                                                     |
| Responses | `POST /v1/responses`；`GET` 同路径仅接受 WebSocket Upgrade。`POST /v1/responses/compact` 使用上游原生 compact，或在非 Responses 上游/不支持场景走本地压缩流程。                                                                                |
| Gemini    | `POST /v1beta/models/*modelAction`；只接受 `generateContent` 与 `streamGenerateContent`，是否流式由 action 决定。其他 action（如 `countTokens`、`embedContent`）在选渠前返回 Gemini 风格 404 `NOT_FOUND`，不改写成生成请求，也不发起上游调用。 |
| Images    | `POST /v1/images/generations \| edits \| variations`；保留 JSON 或 multipart 语义，操作类型记录为 `generations`、`edits`、`variations`。                                                                                                       |
| Vectors   | `POST /v1/embeddings`；要求非空 `model` 和合法 `input`，`dimensions` 若存在必须为正整数；只接受当前 OpenAI 兼容 serviceType。                                                                                                                  |
| Models    | `GET /v1/models`、`GET /v1/models/:model`；按渠道聚合或查询模型信息，模型能力可包含上下文与输出上限。                                                                                                                                          |

- 文本协议之间的转换由 provider/converter 执行；原生响应中的未知扩展字段和大整数不得因无条件 JSON 往返而丢失。
- 跨协议改写路径统一使用开启 `UseNumber` 的 JSON 解码：工具参数、工具结果、扩展字段中的整数以 `json.Number` 保留，超过 2^53 的整数（如 `9007199254740993`）往返后不得变成相邻的 float64 可表示值；usage、索引及 `max_tokens`、`temperature`、`top_p` 等既有数值字段仍按原类型和口径读取。原生同协议透传不经过这组解码改写，继续遵守原始字节契约。
- Messages 结构化输出：GA 字段 `output_config.format` 优先，缺失时兼容旧 beta 顶层 `output_format`；仅 `type: "json_schema"` 且 `schema` 为 JSON 对象时转换，schema 字节原样保留（不经工具 schema 清洗）。Chat 写入 `response_format: {type: "json_schema", json_schema: {name: "output", schema}}`，Responses 写入 `text.format: {type: "json_schema", name: "output", schema}`，Gemini 写入 `generationConfig.responseMimeType: "application/json"` 与 `responseJsonSchema`（标准 JSON Schema，接受 `additionalProperties`）。转换路径不设置 `strict`，上游按自身能力约束输出；不支持 JSON Schema 输出的上游会以 4xx 拒绝并按普通错误处理，不静默丢弃字段。Claude 原生路径透传原字段；其他 format 类型及其他入口方向的结构化输出转换不在当前范围。
- Messages 转接 Chat 或 Responses 时，`message.refusal`、`delta.refusal` 或 Responses 的 `refusal` 内容转成文本，结束原因为 `stop_reason: "refusal"`。拒答不是 schema 结果，不包装成 JSON。流式拒答按内容块输出一次，终态快照只补缺失文本；仅有明确内容过滤终态时也不按空响应重试。真正的空回答仍按原规则处理。
- Responses WebSocket 每个文本消息是独立的 `response.create` 逻辑请求；非文本或非法消息明确关闭。原生 WS、HTTP/SSE bridge 的选择取决于实际上游模型端点能力，不能把连接握手计为成功推理。
- Responses 原生 WebSocket 在上游握手前允许按请求预算和错误分类尝试其他 Key、BaseURL 或原生渠道。每次拨号独立记录为同一轮的上游尝试。显式渠道、加密来源和子代理池约束与 HTTP 一致。握手建立后固定渠道、地址和 Key，后续读写失败只关闭当前连接，不重放。非原生上游经 HTTP/SSE bridge，沿用 HTTP 在响应提交前的 failover 与提交后不切换规则。
- Images 的 generations 按请求 Schema 分流校验：OpenAI 形态必须含顶层 `model`、`prompt`；通义千问等原生形态以非空 `input.messages` 数组承载提示词，不强制顶层 `prompt`，缺省 `model` 时使用与 edits/variations 相同的实现默认值。空 `input.messages`、`input` 非对象或 `messages` 非数组都不算有效提示词，仍按 OpenAI 形态报错。edits/variations 缺省模型使用当前实现默认值。
- 两种 generations Schema 都按原生 JSON 透传，`input`、`parameters` 等扩展字段不丢弃，模型映射只重写 `model`；不保证原生形态响应被转换成 OpenAI `data[]` 结构。
- `convertImageUrlToB64Json` 仅在客户端请求 `b64_json` 且显式开启时下载并转换 URL。
- Vectors 校验响应为包含 `data[].embedding` 数组的 JSON；不同向量空间、维度或归一化语义不得因 fallback 混用。
- 所有代理入口使用代理访问密钥鉴权；密钥只从请求头读取（`x-api-key`、`Authorization: Bearer`、Gemini SDK 的 `x-goog-api-key`），不支持 query `key`，详见[部署规格](deployment-and-data.md)。

## 3. 请求与响应运行逻辑

1. 中间件完成请求日志、CORS、压缩和 Web 访问控制；代理 handler 再执行代理密钥认证。
2. handler 在配置的上限内读取原始请求体，解析模型、流式标记、会话和 Agent 上下文；请求体解析失败在进入调度前返回 400，错误体沿用入口自身协议格式（Messages 为 Claude 风格 `invalid_request_error`，Chat/Responses 为 OpenAI 风格，Gemini 为 `INVALID_ARGUMENT`），空请求体保持既有处理。带 `Content-Encoding` 的压缩请求体按“请求体上限 + 1 字节”受限解压，解压结果超过上限返回 413；上游响应解压不受此限制。zstd 数据的解码窗口上限为 8 MiB（RFC 9659），请求体与上游响应均适用；请求体声明的窗口超限时按解压失败返回 400。
3. 调度器按当前配置快照选择渠道；每次渠道、URL、Key 尝试独立构造出站请求，不能复用上一次已改写的正文。
4. 原生路径默认使用原始字节。需要模型映射或兼容处理时使用请求副本；JSON 重写保留大整数精度，查询参数保留重复值和编码，CCX 的 `key` 鉴权参数不转发。
5. 上游请求清除 CCX 专用及转发头，设置上游认证，再应用渠道自定义头。Base URL 末尾 `#` 表示跳过自动 `/v1` 拼接的当前约定，具体端点构造由各 provider 负责。
6. 原生非流式响应保留上游状态码、Content-Type 和正文；原生 SSE 字节透传，解析仅用于预检、指标、会话及观测，不默认合成终态或补 usage。
7. 跨协议响应经转换器生成目标协议事件与最终响应；首字节提交后持续监控流活动并记录真实终态。非原生的 Responses 非流式响应在 usage 缺失或明显偏低时，按 Responses item 类型本地估算输出 token，覆盖推理摘要和函数调用参数。
8. 首内容判定中，非空的 `thinking`/`redacted_thinking` 增量与 Gemini thought、Responses reasoning 增量同等计为首内容，用于结束首字等待并维持活动检测；Messages 入口在流结束时的判空口径不变，仅有 thinking 而没有文本或工具调用的流仍按空响应 failover。
9. 首字节提交后出现上游读错误、上游 `error`/`response.failed` 事件或缺少终态的截断流时不记成功：Chat 入口不补 `[DONE]`；Responses 入口不合成 `response.completed`，已向客户端写出数据时补一个 `response.failed`（上游已发 `response.failed` 时不再补），已收到的内容原样保留，按渠道故障记录且不透明重放另一上游。Responses 结束方式分三类：（a）转换路径上游正常 EOF 但未发终止符（如 MiniMax 不发 `[DONE]`）仍补发 `response.completed` 并记成功；原生透传以 `response.completed`/`response.incomplete` 为成功终态，正常 EOF 却没有任何终态按截断失败处理；（b）读流出错中断、或上游发出 `error`/`response.error`/`response.failed`（含转换路径上游原始的 `{"error":…}` 行）按失败返回给调用方，指标、Key 与渠道记失败；（c）客户端在终态事件写出前断开或写回失败记为取消，不记成功也不标记 Key 失败。
10. Messages 入口的 OpenAI 兼容上游或 Gemini 上游在 HTTP 200 流内返回错误对象（`data: {"error":…}` 或裸 `{"error":…}` 行）时，provider 以携带原始 JSON 的流内错误上报，预检不再把它判成空响应：按与 Chat/Gemini 预检相同的流内错误词汇表分类，并复用非流式 `ShouldBlacklistKey` 的认证/权限/余额 type、code 判定（流内错误没有 HTTP 状态码语义），认证/权限/余额按既有 Key 拉黑逻辑处理并 failover，`invalid_request_error`/`context_length_exceeded` 等请求侧确定性错误终态返回 400（Messages 为 Claude 风格错误体）且不 failover，其余错误可 failover 但不做“短空响应”同 Key 重试。Gemini 错误对象没有 `type` 字段，按 `error.status` 归入同一词汇表：`UNAUTHENTICATED` 按认证类、`PERMISSION_DENIED` 按权限类处理；`INVALID_ARGUMENT`（Gemini 对无效 API Key 也用这个状态）、`RESOURCE_EXHAUSTED`、`UNAVAILABLE` 等其余状态不按状态名归类，仍按 `error.message` 的既有余额/认证文案判定，判定不命中即可 failover，最终错误体的 type 使用该 status 原文。Gemini 无效 API Key 的固定文案 `API key not valid` 纳入认证文案词汇表，流内错误据此拉黑 Key；该词汇表与非流式路径共用，因此非流式 HTTP 错误带同一文案时同样拉黑。所有候选都以此类错误失败时，最终沿用入口既有状态码（单渠道 500 / 多渠道 503）以 Claude 风格错误体返回最后一次上游原始错误的 type/message；模糊模式不透传上游原文。提交后（已向客户端写出内容）才出现的流内错误则向客户端补一个 Claude 风格 `error` 事件，透传原始 type/message，已交付内容保留，不合成 `message_stop` 等正常结束事件，请求按渠道故障记录而不重放上游。预检与提交后处理都在 eventChan 关闭时优先取回带缓冲的流内错误，避免 channel 关闭与错误同时就绪的 select 竞态把错误当成正常结束或空响应。
11. Messages 入口转换 Chat 或 Responses 上游的工具调用时，空字符串、空白或 `null` 的 `arguments` 按空对象 `{}` 下发，无参工具不得被丢弃或判成空响应。Chat 流式上游的工具参数在凑成合法 JSON 前先缓冲，仅当非空 `finish_reason` 确认以工具调用结束时补发仍在缓冲的调用：缺少 `id` 时生成唯一标识，不合法的参数原样写入 `partial_json`，由预检识别为畸形工具调用。空字符串 `finish_reason` 不视为结束；`length`、`content_filter` 等终态不补发未完成的调用。
12. Messages、Responses、Gemini 入口转换到 Chat 上游的流式请求必须带 `stream_options.include_usage: true`，客户端已有的其他 `stream_options` 字段保留；非流式请求不添加。llama-server 等上游不带该参数就不返回流式用量，网关只能本地估算，上下文用量会明显偏低且缓存恒为 0。上游以 4xx/5xx 拒绝且错误正文明确提到 `stream_options` 或 `include_usage` 时，去掉该参数对同一地址和 Key 重发一次；重发成功后，本进程内对同一地址与模型的后续请求直接省略，用量回到本地估算。其他错误不触发重发，错误正文原样进入既有分类。Chat 原生入口保持透明转发，既不添加也不去除该参数。

- 客户端明确发送单一 `Accept-Encoding: identity` 时，HTTP 上游请求保留该禁用响应压缩意图；其他编码协商头仍移除，非流式由 Go transport 协商和解压 gzip，流式保持 transport 禁用自动压缩的原有行为。渠道自定义头继续按显式配置覆盖，客户端请求头不被原地修改。
- 上游 HTTP 错误响应（非 2xx）写回客户端时区分原生与跨协议。原生路径（Messages↔`claude`、Chat↔`openai`、Responses↔`responses`/`copilot`、Gemini↔`gemini`，以及未填 serviceType 的渠道）保持既有透传，错误体字节不变。跨协议路径按入口协议的错误结构重新包装，保留上游状态码与原始 `message`：Messages 为 `{"type":"error","error":{"type","message"}}`，type 按状态码取 Claude 错误类型（400 `invalid_request_error`、401 `authentication_error`、403 `permission_error`、404 `not_found_error`、413 `request_too_large`、429 `rate_limit_error`、529 `overloaded_error`，其余 5xx 为 `api_error`）；Chat 与 Responses 为 OpenAI 风格 `{"error":{"message","type","param","code"}}`，上游给出 type 时保留，否则按状态码补，code 取上游字符串 code 或 Gemini `status`；Gemini 为 `{"error":{"code","message","status"}}`，status 按状态码取 Google 规范状态名。上游错误体没有可识别的 message 时，以原始正文（截断到 4KB）作为 message。该规则覆盖终态错误（不可 failover 的 4xx）与全部候选失败后返回的最后一个上游错误，两处使用同一函数；模糊模式下的通用 503 与模型路由错误归一仍按既有逻辑。Images、Vectors 以及 Responses 本地 compact 的错误体不在此规则内。
- 转换后的 Responses 客户端出口 `input_tokens` 包含缓存，`total_tokens = input_tokens + output_tokens`；内部指标仍使用不含缓存的输入计数。低质量模式不覆盖有缓存信号的输入计数，本地估算不等同于上游模型 tokenizer 或 llama.cpp 的 `n_tokens`。
- Messages 入口经 Chat 或 Responses 上游（含 Copilot）返回的用量使用 Claude 口径：`input_tokens` 不含 `cache_read_input_tokens`，流式与非流式一致；这些上游的输入总量包含缓存，转换时扣除一次。缓存读取大于输入时视为上游已按不含缓存返回，不再扣除。内部指标的输入与缓存计数与客户端一致。
- 原生 OpenAI Responses 的低质量 usage 修补保留包含缓存的输入口径，重新计算 `total_tokens` 时不得重复加缓存；转换路径在完成内部修补后仅在出口加回一次缓存。

Responses 特殊流程：

- `previous_response_id` 在原生路径保留；需要转换时使用会话快照重建必要历史，不能把其他尝试的工具上下文混入。
- `responsesReasoningFold` 默认 false，只有显式开启才允许推理续轮折叠触发额外上游请求。开启时正文与工具调用缓冲到确定不再续接后下发；未开启时，即使因 Codex 工具兼容/原生透传进入同一处理流程，正文也必须实时转发，仅需还原 Codex 形态的工具调用缓冲到该项完成。
- 本地 compact 从会话历史构造压缩输入，有长度截断与最近 reasoning 保留策略；`compactModel` 是实际上游模型且不再经过普通 `modelMapping`。
- Copilot 按映射后的实际模型及其 `supported_endpoints` 选择 HTTP 或 WS；缺元数据时只保留带诊断的历史默认，不声称已验证。

### 模型列表

- 手动暂停且仍有活跃 Key 的渠道不占模型列表探测名额，也不贡献原生测试结果。配置回退仅列出通过该渠道包含和排除规则、且按该 ID 不会被重定向的明确模型。

- `GET /v1/models` 与带路由前缀的入口对六类渠道分别采集。每类按过去 72 小时由各渠道成功完成的正式代理请求数降序选择最多五个渠道；一次请求只计入最终成功的非辅助尝试，渠道重排或改名不影响计数。请求数相同（包括无用量记录）时按配置优先级排列。历史不可用时使用可读到的内存记录。
- 同一协议内并行查询所选渠道，单个上游拒绝访问或超时不影响其他渠道结果。在网络探测预算内保留已有的停用 Key 回退，不能跨越指定渠道或路由前缀。
- 渠道列表不可用时，仍纳入所选渠道配置的明确模型 ID，排除通配规则、排除规则及重定向源名称。实时列表只保留上游实际返回的模型 ID 及现有视觉回退模型，不根据重定向源名称生成列表项。另合并所有符合该路由范围、仍有正常 Key 的同协议渠道上，在有效连通性快照中通过原生协议测试且允许按原模型 ID 路由的模型。转换测试、未运行的默认候选和失败结果不作为模型来源。Images/Vectors 不提供此类测试来源。
- 模型按 ID 去重，不改变响应结构或推理调度。全部实时列表均不可用时，仍可利用同路由范围内的短期列表缓存；配置和原生测试结果按当次读取合并。没有可返回结果时保留 404/503 区分。连通性证据沿用进程内快照保留期。

## 4. 状态、异常与重试边界

| 场景                                                    | 必须行为                                                                                                                                                                                                                 |
| ------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 鉴权失败、请求过大（含解压后超限）、JSON/multipart 非法 | 在选渠前终止，不产生上游尝试或渠道熔断样本。                                                                                                                                                                             |
| 无合格渠道、无可用 Key                                  | 返回明确的无可用上游错误；候选过滤不伪造一次上游调用。                                                                                                                                                                   |
| 连接失败、可重试状态码、空响应、可识别的畸形响应        | 按故障分类在剩余 URL/Key/渠道和请求预算内 failover；保留每次尝试诊断。                                                                                                                                                   |
| 鉴权/权限/余额/模型缺失                                 | 按 Key、Key×模型或渠道粒度处理，不能把所有 4xx 都当作可重试过载。                                                                                                                                                        |
| 流式首内容或活动超时                                    | 响应尚未提交时可换尝试；已经向客户端提交后不得透明重放另一上游流。                                                                                                                                                       |
| 客户端取消或写回失败                                    | 终止当前请求及可取消的上游读取，记录取消而非成功，不继续无界重试。                                                                                                                                                       |
| 提交后上游读错误或 error/response.failed 事件           | 不补写终态（Chat 不补 `[DONE]`，Responses 不合成 `response.completed`），按渠道故障记录。                                                                                                                                |
| Responses 原生透传缺少终态事件                          | 流正常结束却没有 `response.completed`/`response.incomplete`/`response.failed` 时按渠道故障记录，不合成 `response.completed`；已写出数据时补 `response.failed`。上游 `response.failed` 事件本身即失败终态，不再补第二个。 |
| Responses 客户端在终态前断开                            | 停止写回，记为取消而非成功，不标记 Key 失败；终态已写出后的断开不影响成功记录。                                                                                                                                          |
| Responses 原生 WS 握手失败                              | 可重试错误在握手前按预算换 Key、URL 或原生渠道；握手建立后发生错误只终止当前连接。                                                                                                                                       |
| Messages 流内错误对象（OpenAI 兼容上游）                | 提交前按流内错误分类：拉黑类拉黑 Key 并 failover，请求侧错误终态 400，其余可 failover；全部失败时返回携带上游原始 message 的 Claude 风格错误体。                                                                         |
| Messages 流内错误对象（Gemini 上游）                    | 与 OpenAI 上游同一处理，Gemini 的 `error.status` 先归入同一词汇表；首块内容之后出现的错误不再被当作正常结束，不补 `message_stop`。                                                                                       |
| Gemini 非 generateContent 的 action                     | 在选渠前返回 Gemini 风格 404 `NOT_FOUND`，不产生上游尝试。                                                                                                                                                               |
| 所有候选失败                                            | 返回最后有效错误及适当状态码；不得用空 200 掩盖失败。                                                                                                                                                                    |
| 跨协议上游 HTTP 错误                                    | 保留状态码与原始 message，按入口协议的错误结构包装；原生路径错误体字节不变。                                                                                                                                             |

- 一次请求共享总尝试次数和重试时间预算；同渠换 Key/URL 与跨渠道都受约束。已经交付正常长流后，预算不强制截断客户端响应。
- 渠道发现、模型连通性测试、ping 和 compact 辅助调用具有独立 `requestSource`/调用角色，不进入默认正式代理分布。
- Images URL 转 base64 失败属于响应处理失败，不得返回半转换结果；下载限制为 30 秒、25 MiB，且校验 HTTP 状态和图片内容。

## 5. 安全、兼容与持久化约束

- CCX 代理密钥、管理密钥和上游 Key 是三种独立凭证；上游请求不得转发 CCX 的代理鉴权参数或 `x-proxy-key`。
- 自定义头可以按渠道覆盖上游请求头，属于显式受信配置；管理 API、日志和观测响应不得因此泄露完整 Key 或 Authorization。
- 请求正文不写入观测记录；开发环境的详细请求/响应日志可能包含敏感内容，生产环境默认保持响应日志关闭。
- `insecureSkipVerify`、图片远程下载和自定义 Base URL 都是显式网络边界；图片下载只允许 HTTP/HTTPS 或受支持的 data URL，并限制大小、超时、状态和内容类型。
- 请求体解压受请求体上限约束，防止压缩炸弹无上限占用内存；上游响应的解压结果大小不设上限。
- zstd 解码器会按帧头声明的窗口预先分配内存，因此请求体与上游响应统一限制窗口不超过 8 MiB，超限时在分配前返回解压错误；单段帧以内容长度作为窗口，同样受限。
- 代理转发本身不持久化提示词和响应。会话、thinking、路由观测和聚合指标分别使用各自最小数据集与保留期。
- 新增协议字段时，原生路径默认保留；转换路径必须补字段级矩阵和流式/非流式测试，不能以“未知字段被丢弃”作为隐式兼容策略。
- 配置热重载不得改变已固定请求快照的重试语义；协议升级不得把现有显式兼容开关自动改成开启。

## 6. 验收标准

| 场景                             | 必须结果                                                                                                                                                                                                                                                                |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 六类原生 HTTP 请求               | 未启用改写时上游收到原始正文；响应状态、Content-Type 和扩展字段保留。                                                                                                                                                                                                   |
| 原生 SSE 与跨协议流              | 原生字节不被规范化；转换流事件顺序、工具 ID、终态和错误符合目标协议。                                                                                                                                                                                                   |
| 大整数与未知字段                 | 需要 JSON 重写时不损失整数精度；原生未知字段不丢弃。                                                                                                                                                                                                                    |
| Responses HTTP/WS/compact        | 每轮独立关联请求与终态；续轮字段保留；本地/上游 compact 分支及辅助调用口径正确。                                                                                                                                                                                        |
| 首内容前失败与提交后断流         | 前者可按预算 failover，后者不拼接其他上游响应；取消和失败终态准确。                                                                                                                                                                                                     |
| Images JSON/multipart            | 操作路径、模型映射、二进制 part 和 Content-Type 保留；URL 转 base64 遵守大小与安全限制。generations 的 OpenAI 与 `input.messages` 原生 Schema 分别按各自规则校验，非法形态在选渠前返回 400。                                                                            |
| Vectors 请求与响应               | 非法 model/input/dimensions 返回 400；合法 fallback 不混向量空间，非法响应不当作成功。                                                                                                                                                                                  |
| 鉴权与查询参数                   | CCX key 不泄露到上游，重复查询参数保留；非法代理认证在选渠前失败。                                                                                                                                                                                                      |
| 禁用响应压缩                     | Messages HTTP/SSE 的假上游实际收到 `identity`；默认 HTTP 协商 gzip、SSE 不自动协商，客户端收到可读响应。                                                                                                                                                                |
| Chat 转 Responses 缓存用量       | 多轮 HTTP/SSE 的客户端用量包含缓存；原生 Responses 不重复加缓存，内部统计口径保持一致。                                                                                                                                                                                 |
| 转换到 Chat 上游的流式用量       | 上游仅在收到 `include_usage` 时返回用量的情况下，Messages/Responses/Gemini 客户端得到上游真实用量与缓存；拒绝该参数的上游重发一次后成功，之后不再携带；无关的 400 不重发；Chat 原生请求正文不变。                                                                       |
| Messages 结构化输出              | `output_config.format` 与旧 `output_format` 在 Chat/Responses/Gemini 上游分别出现为 `response_format`、`text.format`、`responseJsonSchema`，流式与非流式请求一致，schema 内容不被改写；非 `json_schema` 类型不产生字段。                                                |
| 通用模型列表                     | 六类各选最多五个近期常用渠道；合并可用上游、配置的明确模型和通过原生测试的模型；保持路由隔离，重定向源名称本身不产生列表项。                                                                                                                                            |
| Gemini action                    | `generateContent`/`streamGenerateContent` 正常代理；`countTokens`、`embedContent` 及未知 action 返回 404 `NOT_FOUND`，上游零调用。                                                                                                                                      |
| 非法 JSON 请求体                 | Messages/Chat/Responses/Gemini 入口在选渠前返回 400 与各自协议的错误体；空请求体、count_tokens 与 compact 行为不变。                                                                                                                                                    |
| 提交后读错误与客户端断开         | Chat 不补 `[DONE]`、Responses 不合成 `response.completed` 并在已写出数据时补 `response.failed`，读错误和上游错误事件按失败记录；客户端断开按取消记录且不标记 Key 失败；转换路径正常 EOF 缺 `[DONE]` 仍补 `response.completed`。                                         |
| 长思考首内容                     | Messages 原生与 Chat→Claude 上游只有 thinking 增量时不再触发首字超时；thinking-only 完整流在 Messages 入口仍按空响应处理。                                                                                                                                              |
| 压缩请求体                       | gzip/deflate/zstd 请求体解压后超过请求体上限时返回 413，解压读取量不超过上限 + 1 字节。                                                                                                                                                                                 |
| zstd 解码窗口                    | 8 MiB 窗口的 zstd 数据正常解压；声明窗口（或单段帧内容长度）超过 8 MiB 时，请求体返回 400，上游响应读取返回解压错误，且不按声明值预分配内存。                                                                                                                           |
| 跨协议上游错误体                 | Messages 经 OpenAI 上游、Chat 经 Claude 上游、Responses 经 Claude 上游、Gemini 经 OpenAI 上游的 4xx 错误分别以 Claude、OpenAI、OpenAI、Gemini 错误结构返回，状态码与原始 message 不变；原生上游的错误体字节不变。                                                       |
| Messages 流内错误（OpenAI 上游） | 200 + `data:{"error":…}` 的认证/余额错误触发 Key 拉黑，`invalid_request_error`/`context_length_exceeded` 终态返回 Claude 风格 400；其余错误 failover，全部失败时客户端收到含上游原始 message 的 Claude 风格错误体，而非“空响应”503。                                    |
| Messages 流内错误（Gemini 上游） | 200 + `data:{"error":{"status":"UNAUTHENTICATED",…}}` 触发 Key 拉黑并 failover；`RESOURCE_EXHAUSTED` 的配额文案按余额类拉黑；`UNAVAILABLE` 等其余错误 failover，全部失败时客户端收到含上游原始 message 的 Claude 风格错误体；首块内容之后出现的错误不再被当作正常结束。 |

验收使用本地假上游覆盖 HTTP、SSE、WS 和 multipart，至少核对上游实际收到的字节/模型与客户端实际收到的事件；不只验证 handler 返回 200。

## 7. 实现与测试索引

- Messages 拒答：`providers/openai.go`、`providers/responses.go`，空响应判定见 `handlers/common/empty_response.go` 和 `stream_processor.go`。`handlers/messages/refusal_test.go` 使用本地 HTTP 上游验证流式、非流式和 Fuzzy 开关下的请求次数与响应，真实账号另验。
- 转换到 Chat 上游的流式用量：`converters/stream_usage.go` 的 `RequestStreamUsage`（三条转换路径共用），拒绝后的降级重发见 `common/stream_usage_fallback.go`。`common/stream_usage_fallback_test.go` 覆盖降级、记忆与不重发边界，`messages`、`responses`、`gemini` 目录的 `stream_usage_test.go` 使用本地 HTTP 上游验证客户端用量；真实 llama-server 未验证。
- Messages 无参工具调用：`providers/openai.go` 的 `flushPendingToolCalls`，`providers/tool_sanitizer.go` 的 `parseClaudeToolInput`（Chat 与 Responses 非流式共用）。`providers/empty_tool_arguments_test.go` 覆盖转换结果，`handlers/messages/empty_tool_arguments_test.go` 使用本地 HTTP 上游验证请求次数与客户端响应；真实上游未验证。

- 路由注册：`backend-go/main.go`。
- 通用模型列表：`messages/models.go`、`messages/models_collection.go`；用量排序见 `metrics/routing_channel_usage.go`，原生测试来源见 `capability_snapshot_store.go`。本地回归覆盖 72 小时时间窗、并行查询、部分故障、测试结果过期、路由隔离及重定向源名称不生成列表项；真实上游未复测。
- 公共重试与流处理：`backend-go/internal/handlers/common/`。
- Responses 流结束分类（正常 EOF / 上游失败 / 客户端断开）：`responses/stream.go`（scanner 结束哨兵携带读错误、`processLine` 提交后错误识别、终态交付跟踪与取消/失败判定）、`converters.SynthesizeResponsesFailed`（补 `response.failed`）；回归 `responses/stream_outcome_test.go`：上游 `response.failed`/`error` 事件、读流中断、原生 EOF 缺终态、转换路径错误对象后不再合成 `response.completed`、MiniMax 式缺 `[DONE]` 仍补 `response.completed`、终态前客户端断开按取消，并经 `TryUpstreamWithAllKeys` 断言失败记 `FailureCount` 与 Key 失败、取消不计成功也不计失败。
- Messages 流内错误对象（OpenAI 兼容上游）：`providers/provider.go` 的 `UpstreamStreamError` 保留原始 data JSON，`providers/openai.go` 在流内 `error` 键处上报；`common/stream.go` 的 `ClassifyUpstreamStreamDataError`、`UpstreamStreamDataError`（可 failover 且保留原文）、`PreflightStreamEventsWithOptions` 的 channel 关闭竞态处理，`common/stream_processor.go` 的提交后错误统一处理，`common/stream_helpers.go` 的 `upstreamStreamErrorDetail` 与 `BuildStreamErrorEvent`（透传原始 type/message）、`DetectStreamDataError` 复用 `ShouldBlacklistKey`，`common/failover.go` 的 `respondMessagesUpstreamStreamError`（Claude 风格终态错误体）。回归 `messages/stream_upstream_error_test.go`（真 handler + 假上游：拉黑、请求侧 400 且不换 Key、其余错误 failover 且不同 Key 重试）、`common/upstream_stream_data_error_test.go`（分类表、竞态、提交后原文透传、终态错误体）。以上均用本地假上游验证（`go test ./...` 全绿），未复测真实上游。Gemini 上游的流内错误对象见 `providers/gemini.go` 的 `HandleStreamResponse`（同一 `UpstreamStreamError` 载体）与 `common/stream_helpers.go` 的 `parseStreamErrorPayload`（`error.status` 归入同一词汇表）；回归 `providers/gemini_stream_test.go` 的 `TestGeminiHandleStreamResponse_InBandErrorObject`（认证、配额、5xx 与首块内容后出错不补正常结束）、`common/upstream_stream_data_error_test.go` 的 `TestClassifyUpstreamStreamDataError_GeminiStatus`、`messages/stream_gemini_upstream_error_test.go`（真 handler + 假上游：拉黑、逐 Key failover、终态 Claude 风格错误体）。同样只用本地假上游验证；非流式 Gemini 错误体仍只按 HTTP 状态码与 `error.message` 文案判定，不按 `error.status` 拉黑（`API key not valid` 文案除外，见 `common/failover.go` 的 `isAuthenticationMessage`，回归 `common/failover_blacklist_test.go` 的 `TestShouldBlacklistKey_GeminiInvalidAPIKeyMessage`）；Responses 上游转换到 Claude 时的流内错误对象识别不在本次范围。
- Messages 结构化输出：`providers/structured_output.go`（字段提取），接入 `openai.go`、`responses.go`、`gemini.go`；测试 `providers/structured_output_test.go` 覆盖三类上游、GA/旧字段优先级、流式/非流式及非法形态。真实上游未复测，DeepSeek 等仅支持 `json_object` 的 Chat 兼容上游预期返回 4xx。
- 跨协议数字精度：`converters/json_number.go` 的 `UnmarshalJSONPreserveNumbers`、`JSONInt`、`JSONFloat64` 及 gjson 解码包装统一保留/读取数字；`responses_converter.go`、`responses_items.go`、`responses_to_chat.go`、`chat_to_responses.go`、`responses_to_gemini.go`、`gemini_converter.go`、`gemini_to_responses.go`、`responses_reasoning_normalize.go`、`codex_tools.go` 接入跨协议转换；`providers/openai.go`、`responses.go`、`gemini.go`、`tool_sanitizer.go` 接入请求、响应与流式解析，`providers/claude.go` 的 `transformRequestMap` 仅修复 Responses 跨协议后处理。回归 `converters/json_number_test.go`（大整数、gjson、整数/小数读取、尾随非法 JSON）与 `providers/json_number_precision_test.go`（Messages/Responses/OpenAI/Gemini 请求响应往返、usage、流式工具参数、`max_tokens`/`temperature`/`top_p`）。原生透传路径未改动；仅本地假响应/内存转换验证，未复测真实上游。
- 原生字节契约：`messages/native_passthrough_test.go`、`chat/native_passthrough_test.go`、`responses/native_passthrough_test.go`、`gemini/native_passthrough_test.go`。
- Responses WS 与 compact：`websocket.go`、`compact.go`、`compact_local.go`及同目录测试。`TestResponsesWebSocketHandshakeFailover` 使用本地上游验证换 Key、URL、渠道、握手终态错误、不重放及单轮尝试记录。真实上游验收另计。
- Images/Vectors：`images/handler.go`、`vectors/handler.go`及各自 `native_passthrough_test.go`、`handler_test.go`；generations 的 OpenAI/原生 Schema 分流校验见 `images/native_schema_test.go` 与 `handlers/images_native_schema_integration_test.go`（假上游字节级透传）。真实 ZeroCat/通义千问上游尚未实测。
- 响应与错误矩阵：`messages`、`chat`、`responses`、`gemini` 四个目录的 `handler_response_matrix_test.go`，公共 `upstream_rejected_response_test.go`、`stream_data_error_test.go`、`client_error_test.go`。
- 跨协议上游错误体包装：`common/cross_protocol_error.go`（`UpstreamErrorBodyForClient` 判定原生/跨协议并按入口协议重建错误体，`WriteFailoverErrorBody` 供各入口的全部失败处理复用），接入 `common/upstream_failover.go` 的终态错误写回、`common/failover.go` 的 `HandleAllChannelsFailed`/`HandleAllKeysFailed`，以及 `chat/stream_tools.go`、`gemini/handler.go` 的全部失败处理；`FailoverError.ServiceType` 记录产生该错误的上游类型。回归 `common/cross_protocol_error_test.go`（三种目标结构、原生原样、无 message 回退）与四个入口的 `cross_protocol_error_test.go`（真 handler + 假上游，各一条跨协议错误与一条原生对照）。仅用本地假上游验证；Images、Vectors、Responses 本地 compact 的错误体未纳入。
- 请求体与响应解压：`utils/compression.go`（大小上限与 `maxZstdWindowSize`）、`common/request.go` 的 `ReadRequestBody`；回归 `utils/compression_test.go`（含窗口边界、单段帧与内存分配量）、`common/request_test.go`。真实客户端与上游的 zstd 流量未验证。
- 压缩协商：`utils/headers.go`、`utils/headers_test.go`、`messages/native_passthrough_test.go`；用量口径：`responses/stream.go`、`responses/usage.go`、`responses/usage_context_regression_test.go`。后者覆盖本地假上游的三轮高缓存 HTTP/SSE、低质量开关及重复 developer 消息；#263 的 llama.cpp 请求样本与 Codex App 实测仍待验证。
