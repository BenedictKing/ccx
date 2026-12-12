# 可观测性、请求历史与用量报表

> 状态：现行规格
> 代码基线：`53b79829`

## 1. 目标与范围

可观测性回答四类问题：渠道是否健康、一次客户端请求经历了什么、请求模型最终流向哪里、某时间段的用量和估算是多少。

- 六类入口分别维护指标和渠道日志；逻辑请求与上游尝试分开计数，不能将重试当成多个客户端请求。
- 覆盖聚合指标、最近渠道日志、模型去向、长期请求历史、Key 运维、运行诊断和月度 CSV 报表。
- 历史以调用时快照为准，渠道改名、删除、重排和映射热更新不得重写旧记录。
- 观测写入失败不得阻断代理，但覆盖范围、丢弃、未知结果和数据库异常必须可见。

非目标：不记录完整提示词/响应作为观测事实，不推断上游内部重定向，不用最近 50 条内存日志冒充全量统计，不把估算费用当作上游账单。

## 2. 页面与交互契约

Web 提供以下观测入口。Desktop 原生控制台提供全局统计、渠道日志和 Key 趋势。使用模型去向、持久化请求历史、Key 运维、运行诊断和 CSV 导出时，从 Desktop 打开 Web 管理界面。

- **全局统计**：协议页共享时间范围和刷新状态，展示请求、成功率、延迟、Token、缓存和费用趋势；局部模型去向筛选不得改变原趋势。
- **模型去向**：位于全局统计内，采用“请求模型 → 渠道 → 实际发送模型”三列流向；支持三维筛选、成功请求去向/全部上游尝试、路径下钻和请求详情。窄屏使用路径卡片和全屏详情，不以横向表格替代。
- **渠道日志**：展示生命周期、状态码、来源、BaseURL、脱敏 Key、原模型/实际模型、重试和耗时；Images 额外显示 operation，缓存与 TPS 等字段按实际记录展示；调度轨迹（`selectionTraceSummary`：阶段计数、跳过的候选及原因、最终选中项）不在界面展示，只随“复制日志”导出的 JSON 提供。列表行以“时间/状态 · 流式 · Token · 费用 · 耗时”五栏摘要呈现：流式栏显示客户端请求为流/非流及 TPS；Token 栏显示输入/输出与缓存读写，读取以 `R`（info 色）、写入以 `W`（accent 色）标签前缀区分，上游给出缓存 TTL 分档时，`W` 的提示和展开详情额外显示 5 分钟/1 小时写入量（日志字段 `cacheCreation5mTokens`/`cacheCreation1hTokens`，无分档时不返回）；费用栏为按当前模型价格与渠道分组倍率在查询时估算的 USD，无定价或无 usage 时显示占位；耗时栏显示首字与总耗时并按首字延迟着色。未记录流式标识的旧日志不得猜测流/非流。
- **请求历史**：支持状态、搜索、请求模型、渠道、实际模型和 Key 筛选，游标分页；提供 15m/1h/6h/24h/7d/30d/全部保留范围，超出保留期明确拒绝。
- **Key 运维**：渠道菜单按脱敏 Key 展示 15 分钟请求量、成功率、最近失败及操作记录，可携带渠道、Key、attempt ID 跳转请求历史。
- **运行诊断**：顶栏展示版本、持久化配置、保留范围、待写入、丢弃和清理异常；可导出仅含低敏字段的 JSON。
- **报表导出**：全局统计的下载对话框包含月份、全部/单渠道、hour/day 粒度；未来月份禁止，导出期间显示加载，价格仅为估算提示。

加载、空态、筛选无结果、覆盖不足、游标过期、数据库失败和已删除渠道都必须有独立展示，不能一律显示“暂无数据”。

## 3. 请求、尝试与指标口径

| 概念      | 统计契约                                                                                                     |
| --------- | ------------------------------------------------------------------------------------------------------------ |
| 逻辑请求  | 通过鉴权并进入代理处理的客户端调用，以 `gatewayRequestId` 去重；包含选渠前失败。                             |
| 上游尝试  | 进入实际出站边界的渠道/URL/Key 调用，含连接失败；候选过滤和请求构造失败不伪造尝试。                          |
| 重试/切渠 | 尝试数大于 1 为重试；不同渠道数大于 1 为切渠。同渠换 Key/URL 不误标切渠。                                    |
| 终态      | 成功、失败、取消互斥，未结束为进行中；崩溃遗留为未知，HTTP 200 后断流不等于成功。                            |
| 时间      | 请求及全部尝试按逻辑请求接收时间归属；跨窗口重试不拆开同一请求。                                             |
| 模型      | 保存 requested/effective/mapped/sent 四层及有序变换步骤，不从响应模型或当前映射反推历史。                    |
| 渠道      | 保存 UID、调用时名称、serviceType 和配置版本；同 URL/Key 的不同渠道不合并，删除后标已删除。                  |
| 来源      | 默认业务分布仅 `requestSource=proxy`；模型连通性测试、发现、ping、预热不混入，compact 作为内部辅助调用关联。 |

- “成功请求去向”每个成功请求只归最终成功路径；“全部上游尝试”包含失败、取消和进行中尝试。两个分母和占比不得复用。
- 首字节与首内容是独立样本；首内容只统计已结束且观测到内容的请求，客户端取消和内部忽略重试不计入。P50/P95 使用有界近似，样本少于 5 时提示不足。
- 渠道日志按 metricsKey 最近保留 50 条且为内存态，生命周期含 pending/connecting/streaming/completed/failed/cancelled。`ErrorInfo` 在存储边界统一脱敏 `sk-` Key、Bearer 令牌、`x-api-key`/`x-goog-api-key`、`api_key`、`access_token` 与 `key=` 等凭证形态，超过 4,096 个字符按 UTF-8 安全截断；首次记录和后续更新采用同一规则。代理与模型连通性测试入口在写入前先将 `ErrorInfo` 归一化并按字符数截断到 200 个字符，超出时以 `...` 结尾；截断一律落在 UTF-8 字符边界，不得按字节切点。
- 日志与展示文本的截断同样不得从字符中间切断。上游响应体预览保持字节预算：前缀预览的截断点回退到完整字符（`[Messages-InvalidBody]`、`[Messages-Protocol-Debug]`、`[Responses-InvalidBody]`、`[Gemini-InvalidBody]`），后缀预览跳过被切断字符的续字节；流内上游错误按 400 个字符截断，`user_id` 掩码按字符取首尾；Web/Desktop 渠道日志的 reasoning effort 按码点截断，Desktop 前端错误上报字段按字符截断。
- 每个 `KeyMetrics.requestHistory` 除 24 小时裁剪外最多保留 10,000 条记录，超限优先淘汰最旧的已结束记录；进行中记录不淘汰，全部在途时允许暂时超限，任一请求结束后立即收敛。聚合后的指标身份沿用同一上限。
- 模型去向内存窗口最多 50,000 个逻辑请求，固定查询快照额外保留 15 分钟宽限；达到容量或覆盖起点必须显示不完整。

## 4. 历史、诊断与报表运行逻辑

### 存储与查询

- `routing_records_v1` 以逻辑请求 ID 保存请求及全部尝试的原子 JSON 快照。异步持久化使用有界内存请求表中的“脏 ID”集合，更新只标记请求 ID，写盘协程取走集合并写各请求的最新快照；同一请求多次更新可合并；内存裁剪不淘汰仍待写盘的记录，写盘协程取走快照后才可淘汰。达到 50,000 个逻辑请求上限且没有可淘汰的记录时，本次新请求不再纳入观测，计入丢弃并标记覆盖不完整，不影响代理响应。关闭时排空全部脏记录。启动时分批将全部持久化遗留在途请求及其在途尝试标为未知，再加载最近内存窗口；超过内存窗口或容量的记录同样恢复，已完成尝试与已有耗时不得改写。
- Key 运维事件使用独立的待写入序号集合，事件之间不得合并覆盖；内存事件和待写入集合均受 1,000 条上限约束，尚未持久化即被容量淘汰时计入丢弃，关闭时排空待写事件。
- 模型去向接口为 `/api/{type}/models/routing`、`/requests`、`/requests/{id}`；首屏聚合使用同一快照和 `asOf`，键集游标绑定筛选与窗口。
- 长期历史使用 `/history`，支持独立状态/搜索/Key 过滤。同一请求以内存快照为准，磁盘旧快照不得因状态、模型、搜索或 Key 筛选重新出现，也不得造成短页或漏页。
- 游标固定首次查询的时间范围，15 分钟内可翻页；“全部保留范围”同样适用，不能因保留窗口随时间推进而提前拒绝。范围长度仍不得超过保留期，清理额外保留 15 分钟分页宽限；超时返回 410，改变筛选必须重新查询。
- 请求历史与 Key 操作保留期由 `REQUEST_HISTORY_RETENTION_DAYS` 独立控制，默认 14 天、范围 1–366；聚合指标由 `METRICS_RETENTION_DAYS` 控制。
- 最近失败摘要最多扫描该渠道最近 1000 个保留请求，包含最终成功请求中的失败尝试；达到扫描上限时展示覆盖提示。

### 用量报表

- `GET /api/reports/usage/channels` 只返回报表渠道 ID、名称和协议，不返回凭证或上游地址。
- `GET /api/reports/usage.csv` 需要 SQLite，参数为 YYYY-MM 月份、all/单渠道及 hour/day。分日/分时的时区由 `timezone` 参数（IANA 时区名）决定：显式传入时按该时区划分日历边界，缺省或为空时取服务进程 `time.Local`。月份默认取实际时区的当前月份，CSV 的桶开始时间带该时区实际偏移，timezone 列报告实际使用的时区名（缺省且进程未设置 `TZ` 时为 `Local`）；未来月份及非法参数返回 400。服务必须能加载 IANA 时区数据库：后端二进制在 `main.go` 嵌入 `time/tzdata`，不依赖系统 zoneinfo（Windows Desktop 与精简容器同样可用；Docker 镜像另装 `tzdata`），无法识别的时区名按非法参数处理。
- 长期趋势（超过 24 小时的 SQLite 聚合）的 24 小时粒度与 CSV 使用同一套时区口径：全局统计 `/api/{type}/global/stats/history`、渠道指标 `/api/{type}/channels/metrics/history`、Key 指标 `/api/{type}/channels/{id}/keys/metrics/history` 都解析 `timezone`，缺省同样为服务进程 `time.Local`，非法时区名一律返回 400「无效的时区」。日桶起点是该时区当日零点，覆盖非整点时区与夏令时切换日（23/25 小时的一天仍是一个日桶）；其他粒度仍按固定秒数对齐，不受 `timezone` 影响。Web 的趋势、导出请求与 Desktop 的趋势请求携带客户端时区（`Intl.DateTimeFormat().resolvedOptions().timeZone`），未携带时按上述缺省口径。
- 24 小时粒度先按 15 分钟预聚合再合并为请求时区的日历日，渠道/Key 趋势的补零序列同样按该时区的日历日期逐日推进，遇到午夜被夏令时跳过时以当天第一个有效时刻作为日桶起点；不得按 86400 秒 UTC 对齐步进，否则真实日桶与补零序列错位，趋势只剩零值。
- CSV 带 UTF-8 BOM，包含桶开始时间、协议、渠道、模型、请求/成功/失败、Token、缓存、平均 RPM/TPM、估算 USD 和 attribution。
- 渠道归属按协议+指标身份匹配：唯一匹配为 matched，多渠道共享身份为 shared，无法归属为 unattributed；选择单渠道时不把共享/未知记录强行归入。
- 人民币折算：全局统计和 Key 趋势的汇总返回 `totalCostCNY`，渠道日志每条返回 `costCNY`，按“该渠道 USD 费用 × 渠道 `rechargeRate`”计算，未设置汇率的渠道按 6.8。跨渠道统计中，若同一指标身份被多个汇率不同的渠道共享，按 6.8 计算。Web/Desktop 在汇总卡片的 USD 总费用旁显示“≈ ¥X”；Web/Desktop 渠道日志在费用提示和详情中显示人民币。图表序列与 CSV 仍只用 USD。
- 费用按当前模型/渠道价格配置计算，只作估算。单价来源的优先级：渠道手工 `modelCapabilities` 价格 → 渠道站点价格快照 `sitePricing`（先按重定向后的实际模型匹配，再按请求模型）→ 全局能力覆盖 → 内置注册表；得到的单价再乘渠道分组倍率。渠道名、serviceType、模型等 CSV 文本防公式注入。
- 缓存写入按 TTL 分两档计价。`modelCapabilities.pricing` 及其 `tiers` 可显式配置 `cacheCreation5mPrice`/`cacheCreation1hPrice`（USD/1M，与其他单价同币种）；未配置时按 Anthropic 官方比例取当前生效输入价（命中阶梯时为阶梯输入价）的 1.25 倍和 2 倍。站点快照的 `cacheWrite` 视为 5 分钟写入价，1 小时写入价取其 1.6 倍（即 2/1.25，与 new-api 对 Claude 1h 缓存的折算一致）。缓存写入总量减去 1 小时写入量按 5 分钟价计，上游未给出分档时全部按 5 分钟价计。
- 用量解析同时接受 Anthropic 官方嵌套格式 `usage.cache_creation.ephemeral_5m_input_tokens`/`ephemeral_1h_input_tokens` 与部分中转使用的平铺字段 `cache_creation_5m_input_tokens`/`cache_creation_1h_input_tokens`，平铺字段优先。`cache_creation_input_tokens` 缺失时以两档之和为总量。只解析不改写，透传给客户端的响应保持上游原样。
- 指标库 `request_records` 在缓存写入总量 `cache_creation_tokens` 之外记录 `cache_creation_1h_tokens`（加列迁移，旧记录为 0，按 5 分钟价估算）；内存请求历史、聚合桶、渠道/全局趋势、Key 趋势和 CSV 估算 USD 均按两档计费。CSV 列保持不变。

## 5. 持久化、安全与异常边界

- 观测只保存模型、渠道、状态、时间、延迟、用量和必要调度元信息；不保存提示词、响应正文、完整 Key、Authorization 或带查询参数 URL。
- Key 运维使用 SHA-256 Key ID 和脱敏显示，操作记录不保存完整 Key、上游错误正文或操作者身份；单管理密钥模式不能区分人员。
- 渠道日志及已知渠道的 Key 趋势使用当前渠道倍率，脱敏 Key 冲突不影响费用。跨渠道统计在历史指标身份由多个渠道共享、且倍率不同时按倍率 1 估算；不同倍率的渠道应使用不同上游 Key 来保持可归属。
- 所有历史、Key 运维、诊断和报表接口要求管理员认证，并按入口协议隔离，跨协议 request ID 不可读取。
- `/api/diagnostics` 只返回版本、策略、计数和时间等白名单字段，不包含 Key、正文、内部路径或环境变量。
- SQLite 不可用时相关接口明确返回失败或 503，不把查询失败当成空库；指标可降级内存，但导出和长期历史能力随之受限。
- 写入队列丢弃、清理失败、覆盖起点、遗留未知和最近操作时间必须暴露；计数主要从本次启动累计的字段不得包装成永久总量。
- 观测写入不阻断客户端响应，关闭时尽量排空；报表 CSV 流式写失败记录错误，不能继续宣称文件完整。
- 历史数据清理按各自保留期执行，备份和删除 `metrics.db` 时同时考虑聚合指标、请求历史与 Key 操作。

## 6. 验收标准

| 场景                 | 必须结果                                                                                                                                                                                            |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 单请求直接透传       | 1 请求、1 尝试、未命中且模型不变，成功去向计数一致。                                                                                                                                                |
| 同渠重试与跨渠道成功 | 请求数不增加，尝试数和切渠标记准确，成功图只归最终成功路径。                                                                                                                                        |
| 无候选/构造失败/取消 | 无候选不产生尝试；取消不归成功；失败原因可下钻。                                                                                                                                                    |
| 渠道与配置变化       | 改名/重排/删除/映射更新后历史仍使用调用时快照，UID 不串。                                                                                                                                           |
| 六协议与内部调用     | 协议隔离，模型连通性测试/发现/预热不计默认分布，compact 不重复计入。                                                                                                                                |
| 重启与部分写入失败   | 遗留在途标未知，丢弃和覆盖可见，不伪造完整历史。                                                                                                                                                    |
| 历史筛选与游标       | 状态/搜索/Key 正确，保留期超限拒绝，过期游标返回 410 且可重新查询。                                                                                                                                 |
| 缓存写入分档计费     | 官方嵌套与平铺分档均被解析且不改写透传响应；1 小时写入按 2 倍输入价（或显式价）计费，旧记录与无分档用量按 5 分钟价；渠道日志与 `[Messages-Token]`/`[Messages-Stream-Token]` 日志显示 5m/1h 写入量。 |
| 报表与诊断           | 时区/月/粒度/归属正确，24 小时粒度趋势与 CSV 按同一时区分日且日合计一致，非法时区返回 400，CSV 防公式注入，诊断无敏感字段，DB 失败不显示空成功。                                                    |

统计验收用手工构造的固定请求集核对计数、占比和时间窗口，再与本地假上游实际收到的模型对照；前端覆盖长短名称、空态、窄屏和键盘路径。

## 7. 实现与测试索引

- 请求记录与存储：`backend-go/internal/metrics/routing_observability.go`；脏 ID 合并写盘、内存裁剪保护终态、丢弃计数与关闭排空回归见 `dirty_write_regression_test.go`。启动恢复位于 `metrics/routing_recovery.go`，历史快照、分批恢复与清理宽限回归位于 `metrics/routing_history_regression_test.go`，超过保留期的在途记录恢复见 `dirty_write_regression_test.go`。
- Key 运维待写序号集合：`metrics/key_operations.go`；写盘暂停后 1,000 条追加事件不丢失的回归见 `dirty_write_regression_test.go`。
- 查询接口：`handlers/routing_handler.go`、`routing_handler_test.go`、`routing_integration_test.go`；完整保留范围的游标寿命、过期和越界回归位于 `handlers/routing_history_regression_test.go`。
- 渠道日志：`metrics/channel_log.go`；存储边界脱敏与长度限制位于 `metrics/channel_log_sanitization.go`，回归见 `channel_log_sanitization_test.go`。写入钩子位于 `handlers/common/routing_observation.go`；流式标识由 `handlers/common/channel_log_helper.go` 的 `WithStreamMode` 写入，单条费用在 `handlers/channel_logs_handler.go` 查询时估算，指标身份与脱敏 Key 冲突回归位于 `handlers/channel_logs_cost_test.go`；Web 展示为 `ChannelLogsDialog.vue` 及测试，Desktop 为 `console/ChannelLogsDialog.vue` 及测试，两端列表五栏、展开详情三区和复制导出行为保持一致（Desktop 不含复测模型和调度历史入口）。
- 日志与展示文本的字符边界截断：响应体前后缀预览位于 `utils/json.go` 的 `PreviewBytesPrefix`/`PreviewBytesSuffix`，按字符数截断为同文件的 `TruncateStringForLog`，回归见 `utils/json_utf8_test.go`；`[Messages-InvalidBody]`/`[Messages-Protocol-Debug]`、`[Responses-InvalidBody]`、`[Gemini-InvalidBody]` 的日志回归见 `handlers/{messages,responses,gemini}` 下的 `invalid_body_preview_test.go`；流内上游错误截断位于 `providers/provider.go`（回归 `stream_error_log_test.go`），`user_id` 掩码位于 `scheduler/delegates.go` 与 `conversation/tracker.go`，reasoning effort 按码点截断由 Web/Desktop 的 `ChannelLogsDialog.test.ts` 覆盖。
- Key 请求历史容量：`metrics/channel_metrics_recording.go`、`channel_metrics.go`；淘汰与 pending 索引回归见 `history_bounds_test.go` 的 `TestKeyRequestHistoryCapEvictsOldestFinishedRecords`。
- Key 运维：`handlers/key_observability.go`、`metrics/key_operations.go`及测试。
- 运行诊断：`handlers/diagnostics.go`。
- 用量报表：`handlers/usage_report_handler.go`、`usage_report_handler_test.go`、`group_multiplier_cost_test.go`；趋势与 CSV 共用的时区解析位于 `handlers/report_timezone.go`（解析、非法时区 400、入口透传与日桶补零回归见 `handlers/report_timezone_test.go`），日历日合并位于 `metrics/sqlite_aggregated_calendar_day.go`，非整点时区、夏令时切换日与 nil 时区回归见 `metrics/sqlite_calendar_day_test.go`，趋势与 CSV 日合计一致性见 `metrics/history_bounds_test.go` 的 `TestLongTrendDailyBucketsMatchUsageCSVInTimezone` 与 `metrics/report_timezone_integration_test.go`。
- 单价来源优先级：`metrics/cost.go` 的 `CalculateTokenCostUSDWithConfig`/`lookupSitePrice`，回归见 `metrics/cost_test.go` 的 `TestCalculateTokenCostUSDWithConfigSitePricingPriority`。缓存写入分档计价见 `metrics/cost.go` 的 `cacheCreationPrices`，用量分档解析见 `types/types.go` 的 `Usage.CacheCreationSplit`、`handlers/common/stream_usage_patch.go` 的 `extractUsageFromMap` 与 `converters/claude_to_responses.go`，统计口径归一化见 `metrics/channel_metrics.go` 的 `ExtractUsageTokens`，指标库加列见 `metrics/sqlite_store.go`；回归见 `metrics/cost_test.go`、`types/usage_cache_creation_test.go`、`handlers/common/stream_usage_patch_test.go`。人民币折算：`metrics.CostCNYForChannel`、`handlers/global_stats_handler.go` 的 `channelCostTable`、Key 趋势汇总与渠道日志写入点，回归见 `handlers/recharge_rate_cost_test.go`；Web `GlobalStatsChart.vue`、`KeyTrendChart.vue`、`ChannelLogsDialog.vue`，Desktop `console/charts/GlobalStatsChart.vue`、`KeyTrendChart.vue`。
- Web 展示：`GlobalStatsChart.vue`、`ModelRoutingFlow.vue`、`ModelRoutingPanel.vue`、`KeyOperationsDialog.vue`及对应测试。

2026-12-12 字符边界截断本地验收：新增回归在旧实现下均失败、修复后通过；后端全量测试与 `go vet`、Desktop Go 模块测试、`make build`、Web/Desktop 前端全量单测与 Desktop 类型检查、文档站构建通过。未用真实上游验证，运行实例需重启后生效。

2026-12-07 缓存写入分档计费本地验收：Go 全量测试、`go vet`、Web/Desktop `vue-tsc` 与渠道日志组件测试通过；真实对账样例（Opus 5.5、256,664 个 1 小时写入、倍率 1.3）复算为 $2.6804，与上游账单一致。尚未用真实上游确认响应携带官方嵌套分档，运行实例需重启后生效。

2026-11-23 本地验收：定向回归、后端全量测试、metrics/handlers race、`go vet`、全栈与前端构建通过；使用临时 SQLite，不涉及真实上游或运行实例重启。运行实例生效与真实环境验收仍需另行执行。
