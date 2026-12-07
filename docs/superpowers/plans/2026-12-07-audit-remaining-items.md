# 全域审计遗留项处理计划

日期：2026-12-07
基线：`main` @ `84dc86cb`（工作区干净，未 push）

## 1. 背景与范围

2026-12 的全域只读审计按状态分类树核对了 8 份现行规格（`docs/specs/`）。已交付的修复：

| 提交 | 范围 |
|---|---|
| `81bf31c5` `34f71fd5` | 子代理路由：compact 策略、成功来源、revision 收窄、备用池偏好、面板刷新 |
| `c270155c` | 渠道写接口 UID 校验、Key 基线合并、恢复/促销语义、防重复提交、定时恢复 half-open |
| `866bcb89` | 路由前缀与关闭 Web UI、`/api` 后缀绕过、占位密钥、备份失败中止、热重载顺序 |
| `83cc7ffe` | Chat/Responses 流中途失败、thinking 首内容、非法 JSON、解压上限、Gemini action、OpenAI 流内错误 |
| `4cf19411` `84dc86cb` | Desktop：auth_mode 还原、实际端口、启动中状态、`.env` 原子写入、渠道编辑对齐 Web |

本计划只覆盖上述提交**未处理**的条目。每条都在 `84dc86cb` 上重新核对过代码位置；结论是“读代码确认”，没有在真实上游或浏览器中复现。

## 2. 处理原则与完成定义

1. **先规格后代码。** 行为变化先改 `docs/specs/` 对应章节，同一提交回写实现位置与未验证项。
2. **一批一提交。** 按关注点提交，不跨批混改；同一文件被多批改动时随主提交一起提交。
3. **每条必须有回归测试。** 测试先写成失败用例，确认能抓到问题后再改实现。
4. **不改变未涉及的语义。** 原生透传路径保持字节透传；只在跨协议或显式改写路径修改 JSON。
5. **验证门**（每批提交前全部通过）：
   - 后端：`gofmt -l` 为空、`go vet ./...`、`go test -count=1 ./...`
   - Web（涉及时）：`npm run type-check`、`npx vitest run`、`npm run build`、改动文件 ESLint
   - Desktop 前端（涉及时）：`npm run type-check`、`npx vitest run`、`npm run build`
   - 环境注意：`bun` 不可用时改用 `npm run`；缺依赖属于环境阻塞，不记为测试失败。

完成定义：代码、回归测试、规格回写三者齐全，并在交付说明中列出未在真实环境验证的部分。

## 3. 复核结论（移出或改为规格修正）

审计时列出的部分条目，在 `84dc86cb` 上对照规格原文复核后不再按代码缺陷处理：

| 原条目 | 复核结论 | 处理 |
|---|---|---|
| 共享重试预算只在命中模型回退策略时生效 | `scheduling-and-resilience.md` §请求预算第 2 条明确：未配置显式模型策略时沿用渠道、URL、Key 循环，**不虚构**统一的 6 次 / 90 秒默认。代码与规格一致 | 移出，不修 |
| `sitePricing` 解绑：规格保留、代码清空 | 两份规格互相矛盾：`channels-and-models.md:14` 写“解绑保留”，`accounts-and-keys.md:30` 写“解绑清除”。代码（`config_utils.go:729`、`binding.go:405`）按清除实现，且无归属的快照会让费用估算错用旧站点价格 | 改 `channels-and-models.md:14` 对齐“清除”，见批次 D |
| 规格写支持 query `key` | 后端没有任何 `Query("key")` 读取；`deployment-and-data.md:57` 已写不支持，`protocol-gateway.md:36` 仍写“当前兼容的 query key” | 改 `protocol-gateway.md:36`，见批次 D |
| 规格要求 dashboard 不暴露完整 Key | 规格只约束观测、日志、账号 API 和自定义头不泄露完整 Key，没有约束已鉴权的渠道管理视图；Web / Desktop 编辑弹窗依赖完整 Key 做基线合并 | 降为可选加固，见决策点 D3 |

## 4. 待决策点

以下条目规格与代码不一致，或修法有多种合理取舍，开工前需确认。未确认前按“推荐”执行。

| # | 问题 | 选项 | 推荐 |
|---|---|---|---|
| D1 | 显式输出上限超过模型 `maxOutputTokens`：规格（`channels-and-models.md:69`、验收表 `:123`）要求**过滤渠道**；代码（`scheduler/select.go:741-745`、`:813-815`）把它作为低优先级候选，发送前**下调到模型上限** | A. 改代码为过滤；B. 改规格对齐下调 | **B**。过滤会把能成功的请求变成“无候选”失败；下调只在客户端显式给出上限时发生，并已有日志。补充：选路记录写明下调前后的值 |
| D2 | 规格（`management-and-clients.md:56`）要求 GitHub 安装包应用内更新并校验 SHA256；Windows / Linux 目前只打开发布页 | A. 实现 Windows 安装器 / Linux AppImage 下载与 SHA256 校验；B. 规格改为“仅 macOS 应用内更新”，其余列为后续功能 | **B**。安装器替换涉及签名与权限，单独立项；当前打开发布页不存在未校验执行的风险 |
| D3 | 渠道管理视图（dashboard）返回完整 Key | A. 保持，规格写明“仅已鉴权的管理视图返回完整 Key”；B. 改为 Key ID 引用，编辑弹窗只显示脱敏值 | **A**。B 需重写 Web 与 Desktop 的 Key 编辑、基线合并和 Key 运维接口，收益只是防管理端浏览器侧泄露 |
| D4 | Agent 状态缺规格要求的“备份状态”，只有内部 `HasState` | A. 状态接口增加备份字段（有无可还原备份、备份时间），前端展示；B. 删规格条目 | **A**。改动小，且“还原”按钮本就依赖它判断可用 |
| D5 | `.env` 同名键重复时：Desktop 编辑器、管理凭证读**最后一项**，进程管理器、Agent 配置读**第一项**（`docs/architecture-governance/backlog.md`） | 统一为第一项或最后一项 | 以**后端进程实际加载语义**为准（开工前先用测试确认 godotenv 的取值），全部 Desktop 读取统一到同一个解析函数 |
| D6 | Web 切换路由时丢弃编辑中的内容 | A. 编辑弹窗有未保存改动时拦截离开并确认；B. 不处理 | **A**，只对渠道编辑弹窗生效，不做全局表单脏检查 |

## 5. 批次 A：协议网关一致性

规格：`protocol-gateway.md`、`scheduling-and-resilience.md`、`sessions-and-subagents.md`。提交：`fix(gateway): ...`

**A1 Gemini 上游转 Messages 时，流内错误被当作空响应**
- 位置：`providers/gemini.go:486` `HandleStreamResponse`。
- 现象：Gemini 在 SSE 中返回 `{"error":{...}}` 时没有被识别，最终走空响应 failover，客户端收到 503，原始错误丢失，也不会拉黑 Key。
- 修法：复用 `83cc7ffe` 中 OpenAI 流内错误的识别与分类函数，把 Gemini 错误对象映射为同一种上游错误，交给已有的拉黑 / failover 判定。
- 测试：`gemini_stream_test.go` 增加认证错误、配额错误、普通 5xx 三种流内错误用例。

**A2 主对话加密续轮仍走模型候选链**
- 位置：`handlers/common/multi_channel_failover.go:144`，条件只覆盖子代理（`subagentPolicyActive && preserveTraceAffinity`）。
- 现象：主对话带 `encrypted_content` 或 `previous_response_id` 时，若该模型配置了回退策略，失败后会换到其他模型，而密文只能由原上游解密。
- 修法：条件改为只要 `preserveTraceAffinity` 成立就关闭候选链；先确认主对话加密续轮时 `preserveTraceAffinity` 的取值来源。
- 测试：主对话 + 加密内容 + 回退策略，断言只尝试原模型；无加密内容时候选链照常生效。

**A3 跨协议转换丢失大整数精度**
- 位置：`internal/converters/` 中解码到 `map[string]interface{}` 的路径（`responses_to_chat.go`、`responses_tools.go` 等）。
- 修法：新增统一的解码辅助函数（开启 `UseNumber`），替换跨协议入口的解码；同时审计全部 `.(float64)` 断言，改用兼容 `json.Number` 的取值辅助函数，避免类型断言静默失败。原生透传路径不动。
- 风险：`.(float64)` 遗漏会让 `max_tokens`、`temperature` 等字段被忽略。先 `rg '\.\(float64\)' internal/converters internal/providers` 列清单逐个改。
- 测试：工具参数中 `9007199254740993` 往返不变；`max_tokens`、`temperature` 转换结果不变。

**A4 跨协议时上游错误体原样透传**
- 现象：例如 Messages 客户端经 OpenAI 上游失败时，收到的是 OpenAI 格式的错误体，客户端 SDK 无法解析。
- 修法：在跨协议路径按目标协议包装错误（保留原始 `message` 与状态码）；原生路径继续原样透传。
- 测试：四个入口各一条跨协议错误用例，断言错误体符合目标协议结构。

**A5 Responses WebSocket 原生模式没有故障转移**
- 先核对规格是否写明 WebSocket 的故障转移边界。
- 推荐口径：握手建立前可以换 Key / 渠道；握手建立后不再切换。规格没写则补写；握手前的切换若改动小再实现，否则只补规格并列为后续项。

## 6. 批次 B：账号、对账与观测

规格：`accounts-and-keys.md`、`observability-and-reporting.md`。提交：`fix(accounts): ...`、`fix(observability): ...`

**B1 站点证据每个请求同步重写整个账号文件**
- 位置：`siteaccess/evidence.go:103` `mutateAccountEvidence` → `AccountStore.Patch` → `store.go:309` `saveLocked`（读全文件、写回、rename，全局锁串行）。
- 现象：每个经站点绑定渠道的请求都在请求路径上做一次文件写入，并发时互相排队。
- 修法：在内存记录每个（账号, 协议, 分组）最近一次写入的证据摘要；证据等级、诊断信息没变且距上次写入不足 10 分钟时跳过写盘。只在状态真正变化时调用 `Patch`。不引入异步队列（避免进程退出丢失状态变化）。
- 测试：连续 100 次成功只写 1 次；成功→失败、诊断变化、超过节流窗口各触发 1 次写入。

**B2 对账不扫描禁用中的 Key**
- 位置：`siteaccess/reconcile.go:142` 只遍历 `APIKeys`。
- 现象：Key 因余额等原因禁用期间被远端删除，对账发现不了；之后定时恢复把这个已失效的 Key 放回可用池。
- 修法：同时遍历 `DisabledAPIKeys`；命中远端已删除时，把禁用原因改为 `remote_token_deleted`（不可自动恢复），并确认定时恢复与 `ResumeChannelKeys` 都跳过这个原因。
- 测试：禁用中的 Key 被远端删除 → 原因改写 → 定时恢复后仍为禁用。

**B3 路由记录写盘队列满时丢掉最终状态**
- 位置：`metrics/routing_observability.go:225-230`（非阻塞发送，满了只计 `dropped`）；`key_operations.go:88` 同样模式。
- 现象：丢掉的往往是请求的最后一次更新，历史里长期显示“进行中”。
- 修法：写入通道改为“脏记录集合”：更新时只在锁内标记 ID，写盘协程每次取走集合并写入各记录的最新快照。同一请求的多次更新合并，最终状态不会丢；内存上限仍由 `maxRoutingRequests` 约束。启动加载时，把超过保留窗口仍为“进行中”的记录标为“已中断”。`key_operations` 只做追加写，评估后决定是否同改。
- 测试：写盘协程暂停时连续更新 1000 次，恢复后数据库中是最终状态；启动加载的过期“进行中”记录被改写。

**B4 渠道日志原样保存上游错误体**
- 修法：保存前对错误体做脱敏（`sk-`、`Bearer`、`x-api-key`、`key=` 等形态），复用现有 `MaskAPIKey` 规则；并限制保存长度。
- 测试：错误体中包含 Key 和 Bearer 令牌时，保存结果只含脱敏值。

**B5 内存请求历史只按时间裁剪、没有条数上限**
- 先定位具体是哪个内存结构（`routing_observability` 已有 `maxRoutingRequests`，需排查渠道日志与指标历史）。确认后加条数上限，超限淘汰最旧的已结束记录。

**B6 超过 90 天的趋势图按 UTC 日对齐，CSV 按本地日**
- 修法：两者统一使用服务进程本地时区分日；规格写明口径。
- 测试：固定时区（如 `Asia/Shanghai`）下，同一批数据的趋势与 CSV 日合计一致。
- **口径修正（实施中发现）**：上面的写法不成立。服务的 `time.Local` 在容器部署中通常就是 UTC，趋势图等于没修；而 Web 导出 CSV 时显式传浏览器时区（`api.ts` 的 `timezone`），按上面写法会让 CSV 从「用户所在时区分日」退化成「服务时区分日」。改为：趋势与 CSV 都按请求的 `timezone` 参数（合法 IANA 名，非法返回 400）分日，不传时才用服务进程 `time.Local`；Web/Desktop 发趋势请求时带浏览器时区，与导出 CSV 同源。现行口径以 `docs/specs/observability-and-reporting.md` 为准。

## 7. 批次 C：管理端体验（Web / Desktop）

规格：`management-and-clients.md`、`scheduling-and-resilience.md`。提交：`fix(ui): ...`、`fix(desktop): ...`。每条默认 Web 与 Desktop 同时改，除非注明。

**C1 初次加载失败显示成“暂无渠道”**
- 修法：渠道列表区分 `loading` / `error` / `empty` / `ready` 四种状态；`error` 显示错误信息和“重试”按钮，不显示空态引导。后台刷新失败时保留当前列表（与子代理面板一致）。
- 测试：首次请求失败 → 显示错误与重试；重试成功 → 显示列表；后台刷新失败 → 列表不清空。

**C2 编辑中切换页面不提示未保存（决策点 D6）**
- 修法：渠道编辑弹窗有未保存改动时，切换路由或关闭弹窗前确认。只覆盖渠道编辑弹窗。Desktop 先确认是否存在路由切换场景，没有就只拦截关闭弹窗。
- 测试：有改动时离开被拦截；无改动或已保存时直接离开。

**C3 编辑保存遇到 409 后需要关掉弹窗重开**
- 修法：409 刷新列表后，按打开时的渠道 UID 在新列表中重新定位下标，更新弹窗持有的下标并保留表单；UID 已不存在时关闭弹窗并提示“渠道已被删除”。Key 基线不自动更新（避免把别处的改动当作用户改动），提示用户确认后重试。
- 测试：409 后渠道下标变化 → 弹窗仍打开、再次保存写到同一 UID；渠道被删 → 弹窗关闭并提示。

**C4 其他管理页面遇到 409 只显示通用失败**
- 修法：先列出后端所有返回 409 的错误码（`rg 'StatusConflict' backend-go/internal`），前端按错误码映射明确提示与刷新动作，未知 409 仍走通用提示。
- 测试：每个错误码一条映射用例。

**C5 熔断 half-open 状态的徽标显示为“正常”**
- 修法：增加“探测中”徽标与中英文案；颜色与熔断、正常区分。
- 测试：`half_open` 渲染探测中徽标。

**C6 Agent 状态缺“备份状态”（决策点 D4，仅 Desktop）**
- 修法：Desktop Go 端状态结构增加备份字段（是否有可还原备份、备份时间），前端展示，并用它控制“还原”按钮是否可用。
- 测试：Go 端有/无备份两种状态；前端无备份时“还原”禁用。

**C7 `.env` 重复键取值口径不统一（决策点 D5，仅 Desktop）**
- 修法：先写测试确认后端进程加载 `.env` 时重复键取哪一项；Desktop 所有读取入口（编辑器、管理凭证、进程管理器、Agent 配置）统一调用同一个解析函数。完成后从 `docs/architecture-governance/backlog.md` 移除该项。
- 测试：重复键文件在四个入口读出同一个值。

## 8. 批次 D：规格对齐

只改文档，不改行为（轻微项已并入 A–C 对应批次）。提交：`docs(specs): ...`。建议最先做，为后续批次扫清规格冲突。

| # | 文件 | 改动 |
|---|---|---|
| S1 | `channels-and-models.md:14` | “解绑账号时保留最近快照”改为“解绑、切换账号或分组时清除”，与 `accounts-and-keys.md:30` 和代码一致 |
| S2 | `protocol-gateway.md:36` | 删去“当前兼容的 query `key`”，引用 `deployment-and-data.md:57` 的口径 |
| S3 | `channels-and-models.md:69`、`:123` | 按 D1 结论改写输出上限行为与验收描述 |
| S4 | `management-and-clients.md:56` | 按 D2 结论写明各平台更新方式 |
| S5 | `management-and-clients.md`（渠道管理视图） | 按 D3 结论写明“仅已鉴权的管理视图返回完整 Key，观测与日志不返回” |

S3–S5 依赖决策点结论；未确认前按推荐项写，确认结果不同则在对应批次回改。

## 9. 需真实环境的验收项（不阻塞代码批次）

这些项目需要真实账号、上游或设备，代码批次完成后由用户在实际环境中验收，结果回写对应规格的“未验证”条目：

- **子代理**：真实 Codex / Claude Code 子任务，含 Codex 子代理的 compact 请求；子代理活动柱在浏览器中的过滤。
- **协议网关**：Chat / Responses 流中途断开、Messages 长思考（超过 90 秒）在真实上游的表现；ZeroCat、通义千问 Images 上游；#263 的 llama.cpp 请求样本与 Codex App。
- **账号**：真实 new-api 站点的价格快照与充值价格；对账扫描禁用 Key（B2）。
- **模型**：GLM-5.4 最大输出与定价；MiniMax M4 / M3.1 Flash 的真实上游；MiniMax、GLM、MiMo 一键模板。
- **Desktop**：原生 Wails 窗口中的渠道编辑、409 提示、端口回退、Codex 还原 `auth_mode`；签名安装包；iOS 15 浏览器兼容。

## 10. 执行顺序与验证门

| 顺序 | 批次 | 依赖 | 可并行 | 预计提交 |
|---|---|---|---|---|
| 1 | D 规格对齐 | 决策点 D1–D3 | — | 1 |
| 2 | A 协议网关（A1–A4，A5 先核对） | 无 | 与 B 并行：文件不重叠（`providers/`、`converters/`、`handlers/common` vs `siteaccess/`、`metrics/`） | 1–2 |
| 2 | B 账号与观测（B1–B6） | 无 | 与 A 并行 | 2 |
| 3 | C 管理端（C1–C7） | D4–D6；C3 依赖已交付的 UID 校验 | Web 与 Desktop 可分开做，C6/C7 只涉及 Desktop | 2 |

**优先级**（单人串行时）：A2 > B2 > A1 > B3 > C1 > C3 > A3 > B1 > 其余。
- A2、B2 会让请求失败或失效 Key 重新参与调度，影响最直接。
- A3 改动面最广（全部 `.(float64)` 断言），放在测试补齐之后。

**验证门**：见第 2 节。另外每批交付说明须列出：
- 行为变化（例如 A2 后主对话加密续轮不再换模型）；
- 只用本地假上游或 `httptest` 验证的部分；
- 规格“未验证”条目的增减。

**不在本计划内**：
- 新功能（Windows / Linux 应用内更新、Key ID 化管理视图）——按 D2、D3 结论另行立项。
- 推送、发布版本、关闭 issue——需用户另行确认。
