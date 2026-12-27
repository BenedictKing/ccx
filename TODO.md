# TODO

## 更新规范

### 提交问题

在本文档末尾添加新条目，格式：

```markdown
## [ ] 简短标题

问题描述，包含复现条件和预期行为。
```

如有对应 GitHub Issue，在标题中标注，如 `## [ ] 标题 (#issue号)`。

### 解决更新

问题修复后，将 `[ ]` 改为 `[x]`，并在描述下方追加：

```markdown
**关键提交：**

- `commit_hash` commit message
```

如涉及多文件变更，可补充 `**关键变更：**` 列出受影响文件。

---

## [x] 管理后台使用报表导出 (#229)

来源：https://github.com/BenedictKing/ccx/issues/229

需求：在管理后台为渠道使用统计增加“导出使用报表”能力，支持按月份（默认当前月，后续可考虑自定义日期范围）导出当前渠道或全部渠道的使用数据。

建议范围：优先支持浏览器下载 CSV；JSON 可作为可选格式；XLSX 和定时邮件属于 nice-to-have，暂不作为首批必做项。

导出内容应覆盖当前仪表盘已有的核心指标：渠道名、服务类型、日期/小时桶、请求数、可用率、输入/输出 token、缓存读写、RPM、TPM。

完成：管理后台可选择月份、全部或单个渠道、按小时或按日导出 CSV；报表覆盖六协议及核心用量指标。费用按当前价格估算，历史数据受指标保留期限制。

---

## [x] Codex 自动审批模型映射说明 (#269)

来源：https://github.com/BenedictKing/ccx/issues/269

完成：Codex 请求 `codex-auto-review` 时，应在 Responses 渠道映射到上游支持的模型；文档同时说明模型白名单检查。

---

## [x] Codex 上下文窗口配置说明 (#271)

来源：https://github.com/BenedictKing/ccx/issues/271

完成：文档说明 CCX 渠道上游能力用于网关上下文路由，不会改变 Codex App 自身的上下文预算显示；渠道能力需配置在映射后的实际模型名上。

---

## [ ] Chat 转 Responses 的上下文用量差异 (#263)

来源：https://github.com/BenedictKing/ccx/issues/263

部分完成：Responses 渠道应用“低质量”开关的本地 usage 估算，偏差超过 5% 时修补；有缓存信号时保留上游输入计数。转换器内部输入不含缓存，客户端出口会加回缓存，不能只检查转换器中间值判断上下文低报。

2026-11-24 本地核查：三轮高缓存、Chat 转 Responses / 原生 Responses、HTTP / SSE、低质量开 / 关共 24 次假上游请求验证了出口用量和重复 developer 消息的保留。发现并修复原生 Responses 流低质量修补重复累加缓存的问题；该问题不等同于 #263 的 llama.cpp 低报。

2026-12-27 定位到很可能的原因并修复：转换到 Chat 的流式请求没有带 `stream_options.include_usage`，llama-server 因此不返回流式用量，网关只能本地估算，表现为用量偏低、缓存恒为 0。现在 Messages、Responses、Gemini 三个入口转换到 Chat 上游时都会带上；上游明确拒绝该参数时去掉后重发一次并记住。同时修正 Messages 客户端经 Chat 或 Responses 上游时 `input_tokens` 重复包含缓存读取的问题。本地假上游已验证，真实 llama-server 未验证。

待评估：Messages 客户端经 Gemini 上游时，流式 `input_tokens` 已扣除 `cachedContentTokenCount`，但没有返回 `cache_read_input_tokens`，缓存部分在客户端和统计中都看不到；非流式不扣除，两者不一致。

仍需真实验收：同一轮的原始 Responses 请求、转换后 Chat 请求、上游完整 usage、llama.cpp `n_tokens` 和 Codex App 显示值；目前 issue 没有这些脱敏样本，本地估算不保证等于上游 tokenizer 计数。

**关键提交：**

- `4cc04b13` 转换路径 usage 出口对齐官方 OpenAI 口径（#274）。
- `68d7b282` 增加多轮高缓存出口回归并修正原生 Responses 缓存总量。

---

> **上游版本变更**

## [x] Claude Code v2.1.330 上游协议/工具变更评估

发现协议/工具/用法变更：`max_tokens`、`system`。2.1.330 恢复了 `max_tokens` 超过模型或网关限制时的自动重试，并将包含 `sonnet` 或 `haiku` 的未识别模型名改为使用较短系统提示词。请评估对 ccx Messages 渠道请求构造、错误重试和自定义模型兼容性的影响。

评估完成（2026-11-24）：两项均由客户端执行，未新增 Messages 字段或工具类型。CCX 已按渠道模型输出上限 clamp `max_tokens`；当前无需新增重试或系统提示词改写。输出上限回归通过，未进行 Claude Code 真实上游超限验收。

来源：https://github.com/anthropics/claude-code/releases/tag/v2.1.330

**关键提交：**

- `eedc7f3c` 按模型限制下调输出 token。

## [x] Codex rust-v0.171.0 上游协议/工具变更评估

发现协议/工具/用法变更：Responses 请求国家元数据、上游代理工具调用归因、Bedrock incremental tools。请评估对 ccx Responses 渠道请求元数据、工具调用和上游兼容性的影响。

评估完成（2026-11-24）：`request_country` 仅在 Codex 后端路径注入；归因头针对执行网络代理的 HTTP/CONNECT 请求；incremental tools 的默认开关针对 Bedrock。常规 CCX 自定义 API Key 接入无新增适配要求，现有原生增量工具透传回归通过。

来源：https://github.com/openai/codex/releases/tag/rust-v0.171.0 （PR #61535、#61860、#61426）。

**关键提交：**

- `b72d8dcf` 原生协议默认透明转发。

## [x] Claude Code v2.1.331 上游协议/工具变更评估

发现协议/工具/用法变更：`CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION`、无名称工具调用的响应处理。新增代理兼容开关可请求未压缩的模型响应，并将自定义 API 端点返回无名称工具调用改为报错后继续会话。请评估对 ccx Messages 渠道压缩响应转发和工具调用解析的影响。

评估完成（2026-11-24）：修复明确的 `Accept-Encoding: identity` 被移除的问题；Messages HTTP/SSE 假上游验证了实际编码协商、可读响应和请求头不被原地修改。其他编码仍按原有 transport 行为处理。无名称工具调用变化属于客户端容错，保留 CCX 现有工具校验边界。未启动 2.1.331 客户端做真实上游验收。

来源：https://github.com/anthropics/claude-code/releases/tag/v2.1.331

**关键提交：**

- `68d7b282` 保留禁用压缩请求并修正 Responses 缓存总量。

## [x] Codex rust-v0.172.0 上游协议/工具变更评估

发现协议/工具/用法变更：Responses 请求支持可选 Apps 工具结果、连接器结果透传及 WebSocket 传递，并即时上报响应流中的 provider 错误。请评估对 ccx Responses 渠道请求转换、工具结果透传、WebSocket 和流式错误处理的影响。

评估完成（2026-11-24）：私有 Apps 结果仅向官方 ChatGPT 地址发送，并要求匹配的 ChatGPT 认证、请求头和无自定义查询参数；自定义 CCX 地址不启用该路径。错误即时上报改变客户端处理时机，没有要求新事件类型；CCX 已识别 `error` / `response.error` / `response.failed`，现有错误、提交后不重放及 WS 回归通过。无需新增 Apps 结果转发功能，真实连接器验收不在本次范围。

来源：https://github.com/openai/codex/releases/tag/rust-v0.172.0 （PR #62388、#62392、#62421、#62474、#62356）。

**关键提交：**

- `b72d8dcf` 原生协议默认透明转发，保留现有流式错误边界。

## [ ] Messages 结构化输出：仅支持 json_object 的 Chat 上游返回 4xx

`4589e4cd` 起，Messages 请求中的 `output_config.format` / `output_format`（`json_schema`）会转为 Chat 上游的 `response_format: {type: "json_schema"}`。只支持 `json_object` 的 Chat 兼容上游（如 OpenAI 协议的 DeepSeek）预期返回 4xx 并触发 failover；此前这类请求成功但没有结构约束。最可能受影响的是 Claude Code 会话标题生成（子代理池路由到此类渠道时）。DeepSeek 走 Anthropic 兼容接口为原生透传，不受影响。

遇到真实报错时再处理，候选方案：按渠道开关关闭结构化输出转换，或对该类上游降级为 `json_object`。需先改 `docs/specs/protocol-gateway.md`。

## [ ] Messages 结构化输出：转换路径未设置 strict

Chat/Responses 转换未设置 `strict`，上游只按 schema 尽量约束输出，不如 Claude 原生强制保证。未开启的原因：OpenAI `strict: true` 要求所有属性均为必填，Anthropic schema 允许可选属性，强行开启会被拒绝。

若出现输出不符合 schema 导致客户端解析失败，再评估：仅在 schema 满足 strict 约束（全部属性必填、各层 `additionalProperties: false`）时开启 strict。

## [x] 结构化输出：Messages 保留上游拒答

Chat `message.refusal` / `delta.refusal` 和 Responses `refusal` 在流式与非流式下均转成文本并标记 `stop_reason: "refusal"`，明确拒答不触发空响应重试。本地 HTTP 回归见 `handlers/messages/refusal_test.go`。

**关键提交：**

- `c24ffffd` fix(messages): 保留 Chat 和 Responses 拒答并避免空响应重试

## [ ] 结构化输出：反方向转换未处理

Chat `response_format`、Responses `text.format`、Gemini `responseSchema`/`responseJsonSchema` 转给 Claude 上游时，未映射为 `output_config.format`。

遇到客户端依赖这些行为时再补，需先更新规格并补流式/非流式测试。

## [x] Claude Code v2.1.341 上游协议/工具变更评估

`customHeadersHelper` 可为模型请求动态附加 HTTP 头，用于发送短期令牌；标准 `Authorization` / `x-api-key` 凭证仍使用 `apiKeyHelper`。

评估完成（2026-12-10，隔离 CCX `v2.11.0-rc1` / `77262904`）：用 Claude Code 2.1.341 配置 helper 实发 Messages 请求，主渠道返回 503 后切换备用渠道成功。两个本地测试上游都收到附加头及各自配置的上游凭证；仅带附加头时，CCX 返回 401，未发起上游请求。开发模式开启请求详情日志时，测试头原值可见。仅供前置网关使用的短期令牌应在该层验证并移除，再转发给 CCX。

来源：[v2.1.341 发布说明](https://github.com/anthropics/claude-code/releases/tag/v2.1.341)、[Claude Code 网关接入文档](https://code.claude.com/docs/en/llm-gateway-connect.md#send-additional-headers)。

## [x] Codex rust-v0.175.0 上游协议/工具变更评估

自定义提供方可选配置 `model_providers.<id>.usage_url`，供 Codex app-server 使用提供方自己的凭证读取当前用户的 UTC 月度美元消费和限额（典型路径为 `GET /v1/usage/me`）。CCX 尚无此端点；评估是否支持前先明确用户身份和计费口径，不能用渠道汇总替代用户消费。另核对 `/status` 所用的提供方限速信息在 Responses HTTP/SSE 和 WebSocket 路径上的回传边界。

评估完成（2026-12-10，隔离 CCX `v2.11.0-rc1` / `77262904`）：Codex 0.175.0 的 `account/rateLimits/read` 指向 CCX 时收到 HTTP 404；指向本地测试上游时携带了配置的提供方凭证，并正确读出已用 $12.50、限额 $25.00、剩余 50%。普通 Responses 接入不需要配置 `usage_url`。原生 HTTP/SSE 保留上游 `x-codex-*` 限速头；原生 WebSocket 不转发上游握手中的限速头，但会转发 `codex.rate_limits` 消息。

来源：[rust-v0.175.0 发布说明](https://github.com/openai/codex/releases/tag/rust-v0.175.0)、[#65091](https://github.com/openai/codex/pull/65091)、[#65168](https://github.com/openai/codex/pull/65168)、[#65193](https://github.com/openai/codex/pull/65193)。

## [x] Claude Code v2.1.346 上游协议/工具变更评估

Claude Code 通过 LLM 网关发送模型请求时，会在 `metadata.user_id` 中加入 `cc_entrypoint`。设置 `CLAUDE_CODE_ATTRIBUTION_HEADER=0` 时省略该字段。用 2.1.346 核对带和不带该字段的 Messages 请求，确认原生路径保留归因、开启 `normalizeMetadataUserId` 时仍兼容严格校验的上游，以及两种请求在各自会话内保持渠道亲和性。对 Messages 转 Chat/Responses，核对映射后的用户标识是否影响上游接受请求。

来源：[v2.1.346 发布说明](https://github.com/anthropics/claude-code/releases/tag/v2.1.346)。

评估完成（2026-12-12，隔离 CCX `v2.11.0-rc1` / `c69dfb65`）：Claude Code 2.1.346 实际请求显示 `cc_entrypoint: "sdk-cli"`，设置 `CLAUDE_CODE_ATTRIBUTION_HEADER=0` 后省略。启用 `normalizeMetadataUserId` 的 Messages 上游接受扁平化标识；同一标识经 Messages→Chat 和 Messages→Responses 转换后分别作为 `user_id` 与 `user` 被本地严格校验的上游接受。相同设备/会话在开关切换后继续选中 `trace_affinity` 渠道。使用本地 HTTP/SSE 上游桩验证，未请求真实第三方模型服务。

## [x] Codex rust-v0.177.3 上游协议/工具变更评估

Codex 内置目录的默认模型改为 `gpt-6.3-astra`。CCX 已登记模型能力和定价（`4824e6f0`）。用未固定 `model` 且采用内置目录的 Codex 会话验证 Responses 请求的模型 ID、渠道白名单、模型映射及原生 SSE/WebSocket，确认实际发往支持该模型的上游。内置目录支持音频输入，Bedrock 与 Vertex AI 的目录仅支持文本和图片，验收以实际提供方能力为准。

同轮检查 0.176.0 在 Search MCP 不可用时回退为原生搜索工具，以及 0.177.1 对 `response.metadata` 事件中 `metadata.type: "safety_buffering_released"` 的处理。核对原生工具和事件的透传，确认跨协议路径按其上游工具能力处理。

来源：[rust-v0.177.3 发布说明](https://github.com/openai/codex/releases/tag/rust-v0.177.3)、[默认模型与提供方能力](https://github.com/openai/codex/pull/67276)、[搜索回退](https://github.com/openai/codex/pull/66498)、[流内缓冲元数据](https://github.com/openai/codex/pull/66951)。

评估完成（2026-12-12，隔离 CCX `v2.11.0-rc1` / `c69dfb65`）：Codex CLI 0.177.3 不指定模型时发出 GPT-6.3 Astra 请求；该请求跳过仅支持 `gpt-5*` 的相邻渠道，命中仅允许 Astra 的 Responses 渠道并按映射发送模型。在 `supports_websockets` 开关两种配置下，HTTP/SSE 与原生 WebSocket 均收到映射模型且成功返回。客户端请求的 `web_search` 工具及 `response.metadata` 的 `safety_buffering_released` 事件在 HTTP/SSE、WebSocket 路径均被保留。由本地协议桩验收，未调用真实 OpenAI、Bedrock 或 Vertex AI 模型服务；Bedrock/Vertex 能力仍以实际模型提供方限制为准。

## [ ] Claude Code v2.1.354 上游协议/工具变更评估

v2.1.347–v2.1.354（本地 2.1.346）中与网关相关的变更：

- 新模型 `claude-opus-5-6` / `claude-sonnet-5-6`（1M 上下文，$4/$20 与 $2/$10 每 Mtok）成为多数计划与提供商的 `opus` / `sonnet` 默认模型；CCX 模型注册目前只有 5.5 条目。网关拒绝新模型时，Claude Code 2.1.352+ 会把后续轮次回退到上一版模型。需核对渠道模型列表、模型映射与能力测试是否识别 5.6，并补齐注册与定价。
- v2.1.347 起发往 Bedrock / Google Cloud / Claude apps gateway 的请求多带一个 beta 头，网关以 403 点名拒绝时 2.1.348 会自动回退。需用真实请求确认新 beta 名称，核对原生透传、DeepSeek 的 beta 过滤（`stripUnsupportedDeepSeekBetaHeaders`）以及 Messages→Chat/Responses 转换对该 beta 的处理。
- v2.1.352 起订阅会话在自定义证书 / TLS 或代理下，部分模型请求改走 `/v1/messages/` 下的子路径；2027-01-05 起覆盖所有经代理或自定义 CA 的订阅会话。CCX 仅注册精确的 `/v1/messages` 与 `/v1/messages/count_tokens`，需确认子路径请求的实际路径、在 CCX 上的回退行为，以及是否需要按 `/v1/messages` 前缀匹配。
- v2.1.354 起 Sonnet 5.6 对 `thinking.type: "disabled"` / `"between_tools"` 返回错误。CCX 渠道级 effort 为 `off` / `none` 时会注入 `thinking: {type: "disabled"}`（`providers/claude.go` 的 `applyClaudeThinkingEffort`），对 Sonnet 5.6 上游会报错，需改为移除 `thinking` 字段。

已核对无需处理：v2.1.353 起 `ANTHROPIC_AUTH_TOKEN` + 自定义 `ANTHROPIC_BASE_URL` 不再附带 `x-api-key`，CCX `getAPIKey` 已兼容 `Authorization: Bearer`；v2.1.354 的 `inference_geo` 顶层字段随请求体透传；CCX 输出的 `stop_reason` 均为小写，`END_TURN` 兼容修复只影响客户端；v2.1.352 起客户端可解析一次性下发完整 `input_json_delta` 的网关。另需留意：v2.1.347 起网关首字节等待缩短为 5 分钟（`CLAUDE_STREAM_IDLE_TIMEOUT_MS` 可调），未说明原因的 400 会让客户端重试一次后关闭可选 API 功能直到 `/clear`；v2.1.349 起单会话默认并发子代理由 20 提升到 64。

来源：[v2.1.347](https://github.com/anthropics/claude-code/releases/tag/v2.1.347)、[v2.1.348](https://github.com/anthropics/claude-code/releases/tag/v2.1.348)、[v2.1.349](https://github.com/anthropics/claude-code/releases/tag/v2.1.349)、[v2.1.352](https://github.com/anthropics/claude-code/releases/tag/v2.1.352)、[v2.1.353](https://github.com/anthropics/claude-code/releases/tag/v2.1.353)、[v2.1.354](https://github.com/anthropics/claude-code/releases/tag/v2.1.354)。

## [ ] Desktop 升级 Wails v3.2.0（已评估，暂缓）

2026-12-27 在 `710db5c2` 上评估，决定暂不升级，Desktop 保持 Wails v3.1.0。当日最新正式版为 v3.2.0（2026-12-23）；changelog 顶部的 3.3.0 只有预览版 `v3.3.0-nightly.20261226`，改动以 CCX 未使用的 FluidUI 为主，不跟进。

v3.2.0 中与 CCX 相关的修复：

- macOS 26+ 页面加载未完成时 WebView 不绘制，窗口可能空白或停在旧内容（[#6758](https://github.com/wailsapp/wails/pull/6758)）。v3.1.0 写死 `suppressesIncrementalRendering = true`，应用侧没有配置项。仓库记录和 GitHub Issue 中未找到 CCX 桌面窗口因此白屏的报告。
- `app.Quit()` 不会真正销毁窗口，Windows 上 WebView2 会在窗口未关闭时结束（[#6615](https://github.com/wailsapp/wails/pull/6615)）。CCX 托盘“退出”走这条路径。
- Windows 上 WebView2 启动过程中退出会报致命错误并以退出码 1 结束（[#6767](https://github.com/wailsapp/wails/pull/6767)）。

已核对不受影响：updater 重定向泄露凭据的安全修复（[#6715](https://github.com/wailsapp/wails/pull/6715)）只涉及带凭据的请求，CCX 的 GitHub provider 未配置 token；大事件丢失修复（[#6766](https://github.com/wailsapp/wails/pull/6766)）针对超过 8 KB 的事件，CCX 只发送短字符串和布尔值；Linux 托盘左键修复（[#6687](https://github.com/wailsapp/wails/pull/6687)）针对未设置 `OnClick` 的托盘，CCX 已设置。升级也不能解决 Windows 上窗口高于屏幕时标题栏超出顶部的问题（[#6805](https://github.com/wailsapp/wails/issues/6805)，评估时未修复），3.1.0 与 3.2.0 的居中计算相同。

临时副本试升级结果（未改动仓库）：

- Go 业务代码无需修改，`go vet .`、`go test ./...`、macOS arm64 构建和 Windows amd64/arm64 交叉编译通过；间接依赖仅 `purego` 由 v0.11.1 升至 v0.11.3。
- 用 3.2.0 CLI 重新生成的绑定与仓库一致。
- 前端 `vue-tsc`、275 项 vitest 和生产构建通过。
- 图标与 Windows syso 无变化；`wails3 update build-assets` 只改动 iOS 模板和 `nfpm.yaml` 的空行，当前发布流程不使用这些文件。

未验证：真实窗口中的托盘、退出和应用内更新，Linux 构建，签名安装包。

重新评估时机：出现 macOS 26+ 窗口空白或 Windows 退出异常的反馈，或 v3.3.0 正式版发布。升级时修改 `desktop/go.mod`、`desktop/go.sum`、`desktop/frontend/package.json`、`bun.lock` 和 `pnpm-lock.yaml`；CI 通过 `scripts/install-wails3.sh` 从 `go.mod` 读取 CLI 版本，无需另改。发布前在 macOS 和 Windows 上实测“托盘退出 → 重新打开”，确认窗口位置恢复且后端进程正常结束。

来源：[Wails changelog](https://wails.io/changelog/)、[v3.2.0 发布说明](https://github.com/wailsapp/wails/releases/tag/v3.2.0)。

---
