# 会话续接与子代理路由

> 状态：现行规格
> 代码基线：`061b308a`

## 1. 目标与范围

本文定义 Responses 多轮会话、成功来源恢复、Trace 亲和、thinking/encrypted_content 缓存，以及四类文本协议子代理独立渠道序列的现行契约。

- 子代理策略只适用于 `messages`、`responses`、`chat`、`gemini`；Images/Vectors 不参与。
- 只有精确识别的子代理才应用独立策略；启发式角色只用于观测，主代理和未知角色保持普通调度。
- Responses 的 `previous_response_id`、reasoning `encrypted_content` 和 sealed 状态要求来源兼容，不能为追求 failover 而跨上游重放无法解密的历史。
- Web/Desktop 共用同一后端策略；驾驶舱及 `/api/conversations` 人工 override 已退役，旧 Web 地址跳转渠道页。

非目标：网关不改写子代理请求模型（子代理模型由客户端自身配置决定，如 Claude Code `CLAUDE_CODE_SUBAGENT_MODEL` 或 agent 定义的 `model`）；不按内容自动识别任务难度，不提供每会话临时模型规则或子代理专用 Key，不保证无角色标记客户端会自动进入子代理池。

## 2. 页面与配置契约

文本协议渠道列表不再单独占用一行 Tab：“普通请求｜子代理”分段切换嵌在各自工具栏最左侧（普通请求页与子代理页均与搜索同行），切换状态写入 `?tab=subagent`；渠道列表不显示“渠道编排”标题和单/多渠道模式标签。Images、Vectors 不显示该切换。Desktop 渠道管理把同一切换放在顶部工具栏“添加渠道”之后，不单独占行，统计格不再显示单/多渠道模式；Desktop 子代理页不单设标题区，启用状态、重新加载（图标按钮）与策略说明（悬停提示）并入工具栏。窄屏下切换按钮隐藏图标、只保留文字。子代理页包含：

- 渠道搜索、顺序、参与开关、共享暂停状态及与普通请求列表一致的分组倍率徽标（视图透出 `siteGroup` / `groupMultiplier`，未设置倍率不显示）；备用池渠道不进入列表，Web 子代理渠道行高、拖拽手柄与序号的间距对齐普通请求列表。
- 每个子代理渠道行复用普通请求列表的实时请求活动柱状图作为背景，按 `channelIndex` 关联当前协议 dashboard 的 `subagentRecentActivity`（只统计实际经子代理渠道池路由的上游尝试；退回普通池或普通请求不计入），拖拽、搜索和重排不得串渠道；柱高表示时间片请求量、颜色表示成功率，无活动数据时保持空白。普通请求页继续使用全部请求的 `recentActivity`。Web/Desktop 沿用现有 dashboard 轮询，页面不可见或 Desktop 后端停止时随之暂停，不为子代理页新增统计接口或独立轮询。子代理标记只保存在内存请求历史中，服务重启前的子代理请求不回放到子代理活动柱。
- 与普通请求列表一致采用自动保存：拖拽调整顺序结束、切换参与开关后立即以当前 revision 写回完整可见策略，不提供保存/取消按钮与离开确认；Web 序列标题旁提示“拖拽调整优先级，自动保存”，保存中显示进度。
- 策略未激活时额外显示“启用”按钮，可不做任何调整直接激活当前草稿；任一自动保存也会激活策略。
- 未启用任何渠道时显示警示但允许保存；无渠道时展示空态。
- 首次加载显示骨架；Web/Desktop 错误均可关闭；保存期间锁定开关、拖拽与重新加载，防止并发提交。
- 自动保存失败时回滚到最近一次服务端视图并提示错误；过期 revision（409）先读回最新配置再提示用户重新调整。
- 搜索时禁止拖拽，避免可见子集覆盖完整顺序；Web/Desktop 提供键盘可操作的参与开关，窄屏不依赖横向表格。
- 后台刷新：Web/Desktop 仅在当前协议渠道列表中影响子代理视图的字段（UID、名称、服务类型、状态、优先级、分组、倍率）变化时重新读取，dashboard 轮询本身不触发读取；拖拽进行中、保存中或已有读取进行时跳过，无保存进行时直接采用服务端视图；保存发起后到达的旧刷新结果被丢弃。

配置形如 `subagentRouting[protocol].channels[{channelUid,enabled}]`（有序）。策略不存在表示未激活并兼容旧行为；首次自动保存或点击“启用”后才激活。

管理接口为 `GET/PUT /api/{type}/channels/subagent-routing`：

- GET 返回策略、可见渠道和 revision，不返回真实 Key。
- revision 只覆盖影响子代理视图与校验的内容：本协议各渠道的 UID、名称、服务类型、状态、优先级、分组与倍率（保持渠道顺序），以及策略与激活状态。Key、促销、价格快照等运行时写盘不改变 revision，避免自动保存无故 409。
- PUT 校验 revision、UID 属于本协议且互不重复；过期 revision 返回 409，不能覆盖他人修改。
- 已激活策略中属于备用池、且未出现在本次 PUT 的条目由服务端保留原参与状态与相对位置（可见条目按提交顺序依次填入原可见位置，新提交的条目追加在末尾）；渠道移出备用池后沿用原设置，不重置为参与。
- 保存以配置锁内副本完成校验和写盘，成功后返回服务端真实视图；新增渠道默认参与，删除渠道清理引用。
- 已退役的 `subagentRouting[protocol].model` 与渠道级 `subagentModel` 字段：配置加载时忽略并记录 `[Config-Subagent]` 警告，下次写盘不再输出；管理接口收到这些字段时静默忽略。旧驾驶舱及 override API 不再提供。

## 3. 角色识别与独立调度

### 识别门槛

识别优先级：系统提示文本（exact）→ Codex 元数据（exact）→ Claude Code 头（exact）。只做精确识别，不做启发式猜测。

- **系统提示模式匹配**：从 `system` 字段（支持字符串或内容块数组）提取文本，精确识别：
  - 包含 `"You are a security monitor"` → `security_monitor/exact`（auto 模式权限分类器）；Messages 渠道可用 `claude-auto-review` 单独指定其模型与思考强度，见[渠道与模型规格](channels-and-models.md)的“映射与白名单”
  - 包含 `"naming a coding session"` → `session_naming/exact`（会话命名助手）
  - 两者统称旁路工具角色（`types.IsAuxiliaryRole`），上下文独立于主对话：进入子代理渠道池；Trace 亲和与凭证亲和按各自角色独立隔离；不写入会话卡片（标题、最近消息、渠道、计数），避免与主对话共用 session 时污染卡片。

- Codex Responses：`client_metadata.x-openai-subagent` 或 `x-codex-parent-thread-id` 非空，标记 `subagent/exact`。
- Claude Code Messages：具有 Claude Code session 标记且 `X-Claude-Code-Agent-Id` 非空，标记 `subagent/exact`。
- 具有 Claude Code session 标记但无 `X-Claude-Code-Agent-Id` 的请求一律标记 `main`，不再按工具数量或 user 消息数推测 subagent（启发式在会话首轮会误判主对话、在 subagent 后续轮次又漏判，且调度上本就按主对话处理，标记只会误导观测）。
- `AgentContext.RoutingRole()` 仍对非 `exact` 的 subagent 兜底返回 `main`，保证任何非精确识别都不影响调度。
- HTTP 与 Responses WebSocket 使用同一提取逻辑；日志同时记录观测角色、置信度和策略是否实际应用。

### 策略执行

1. 请求入口固定配置快照并解析策略；所有候选、重试和日志使用该快照，不混用保存前后版本。
2. 子代理始终使用原请求模型，经各渠道 `modelMapping` 得出实际模型；渠道限于子代理启用集合。
3. 加密来源保护启用时，子代理阶段不使用普通模型候选链；其余情况沿用普通模型候选链。失败先在当前子代理池内转移。
4. 候选依次经过参与集合、前缀/模型/上下文/共享运行限制、合法显式渠道、子代理亲和、子代理序列及降级。
5. 单渠道与多渠道路径都必须应用相同角色规则，不能从当前渠道直连绕过策略。

子代理池选不出可用渠道（全部关闭、暂停、无 Key、熔断/冷却、不支持模型或能力不足），或池内渠道均已在本次请求失败时，按普通请求退回普通池：使用普通模型候选链、普通排序与 Promotion，本次已失败的渠道不再重试，渠道日志不再标记子代理策略。以下情况不退回、明确失败：Responses 加密续轮（来源保护）、显式 `X-Channel`。原生 Responses WebSocket 只能在握手建立前退回普通池。子代理阶段内普通排序、Promotion 和旧 override 不得越出该集合。Web/Desktop 面板在没有“参与且 active”的渠道时提示将改走普通渠道。

## 4. 会话、亲和与续聊运行逻辑

### Responses 会话

- `SessionManager` 维护 responseID → session 映射及完整 Responses items；`previous_response_id` 未命中且流程必须读取本地历史时返回明确错误，不能伪造空历史。
- 每个网关拥有一个内存 `SessionManager`，注入 Responses HTTP、WebSocket 和 compact 路径。网关启动一个每 5 分钟执行的清理循环，退出时停止并等待循环结束。会话默认 24 小时未访问过期，最多 100 条消息和 100k tokens，重启后不保证恢复。
- 获取 provider 和转换请求不创建会话管理器或启动后台任务。无本地历史的首轮可直接转换，原生续轮将 ID 交给上游。跨协议续轮需要本地历史时，未注入管理器与未命中 ID 均返回既有的查找失败。普通 Responses 请求的 `store:false` 跳过本轮会话回写。
- 流式路径收集 input/output items，包括完整 `encrypted_content`；即使客户端中途断连也按实现完成必要会话回写，读取会话返回深拷贝。
- 原生续轮保留 `previous_response_id`；跨协议或本地 compact 才从快照重建/压缩历史，辅助调用关联原请求但不重复计为默认业务请求。
- `/v1/responses/compact` 与 Responses HTTP 使用同一会话标识、角色识别和子代理策略：精确子代理与旁路角色进入子代理池，池耗尽时退回普通池；请求体含 `encrypted_content` 或 `previous_response_id` 时按来源保护选渠道，子代理不退回普通池。compact 成功只按路由角色写 Trace 亲和与会话活跃信息，不写入或覆盖成功来源；原生 compact 发送原始请求体，固定来源时仅固定渠道与 BaseURL。

### 成功来源与 Trace 亲和

- 成功来源记录渠道 UID、调用时 index/name、请求模型、实际模型、BaseURL 和 serviceType；旧记录允许缺新增字段。成功来源按路由角色隔离（主对话 / subagent / security_monitor / session_naming，`main` 与空角色共用主对话来源），只由带实际模型的成功记录写入完整字段；会话追踪（含 compact）仅在来源渠道变化时写入基础条目（index/名称），同一渠道保留已有完整记录，不得降级为缺少 UID/模型的条目。
- `conversation_state.json` 持久保存会话标识、标题/最近用户消息、recap、状态和成功来源；默认闲置 1 小时标记 idle、24 小时过期，停止时 flush。
- 普通 Trace 亲和保存在内存，默认 30 分钟无活动过期；按路由角色隔离（主对话 / subagent / security_monitor / session_naming，`main` 与空角色共用主对话亲和），上下文桶也隔离，避免大上下文来源污染小请求。
- HTTP 和 compact 成功写入 Trace 亲和时使用本次实际选中的渠道 UID。列表变化时可以按 UID 随渠道迁移；该 UID 已删除时不写入，不把成功归给接替原下标的渠道。
- 子代理加密续轮按成功记录固定渠道 UID、实际模型和记录的 BaseURL，HTTP 与 WebSocket 重连共用此规则。首轮若退回普通池，续轮仍固定到该普通池来源，无需该渠道参与子代理池。来源被关闭、当前适用的池策略不再允许或兼容性无法证明时明确失败，不跨渠道发送密文、不降为普通文本、不静默改发其他模型。
- 主对话加密续轮（Responses 请求体带 `encrypted_content` 或 `previous_response_id`）同样关闭普通模型候选链：优先回到成功来源渠道，只以原请求模型在渠道、地址、Key 之间 failover，不进入模型回退策略的其他目标。该规则不依赖子代理策略是否激活。
- 常规 HTTP 代理在渠道内记录会话最近一次成功的 Key。该内存亲和按协议、渠道 UID、会话和路由角色（主对话、subagent 及旁路工具角色）隔离，成功续期，30 分钟未使用过期。新会话按 Key 水位选择；已绑定的会话仅在该 Key 无法使用时切换，切换成功才更新亲和。没有可识别会话的请求按当前水位独立选择。这一规则不改变渠道亲和、显式路由或 Responses 加密续轮的来源选择。

### Thinking 缓存

- `thinking_cache.db` 保存 Claude thinking 和 Responses reasoning 加密快照，默认 TTL 48 小时，可配置 1–720 小时，当前内存索引上限 512 条。
- SQLite 初始化失败时降级为内存缓存并记录警告，不阻断代理；过期条目清理，关闭时释放数据库。
- 只有符合目标上游及会话条件的请求才回填 thinking；已有 thinking 不重复注入，无缓存时不凭空生成。

## 5. 状态、异常与迁移边界

- 未激活策略按普通请求优先级形成草稿。旧版本配置中的子代理模型（策略 `model` 或渠道 `subagentModel`）升级后不再生效，子代理改用客户端请求模型；加载时记录警告提示迁移到客户端配置。
- 首次保存才激活新策略。加载失败不得提交空策略；自动保存失败回滚到服务端视图，过期 revision 自动重新加载后由用户重新调整。
- 新增渠道默认参与子代理序列；普通渠道改名、重排、复制和 Key 变更不得改变子代理 UID 序列。
- 普通 `suspended`、Key 禁用、熔断和限速仍是共享硬限制；子代理参与开关与普通请求开关独立，但不能绕过普通请求的备用池状态。
- 普通请求中设为 `disabled` 的备用池渠道不出现在子代理列表，也不属于子代理候选集合；迁移草稿、激活策略、保存视图和调度候选必须使用同一过滤规则，面板保存只写回可见渠道，服务端保留已激活策略中备用池条目的参与状态与相对位置。
- 策略修改后新任务使用新配置；已有加密续轮仍须满足来源兼容。不得通过删除会话、密文或成功来源来“修复”无候选。
- 驾驶舱页面、导航、会话级人工排序及 `/api/conversations` 已删除；保留 conversation tracker 仅用于日志关联、成功来源和加密续聊，不代表人工驾驶舱仍存在。
- `conversation_state.json` 含最近消息/标题等敏感元数据，`thinking_cache.db` 含思考或加密推理快照，文件权限、备份和删除必须与业务数据同级处理。
- 回退到不理解新策略的旧版本前必须恢复对应配置备份，否则旧版本可能忽略策略。

## 6. 验收标准

| 场景                      | 必须结果                                                                                                                                                            |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 主代理、精确/启发式子代理 | 只有精确子代理应用策略；HTTP/WS 一致，日志能区分观测角色与实际应用。                                                                                                |
| 独立序列                  | 子代理使用原请求模型经各渠道映射发送；跨渠道重试不越出启用集合。                                                                                                    |
| 全池关闭或能力不足        | 子代理退回普通池；加密续轮与显式渠道仍明确失败；恢复参与后按保存顺序执行。                                                                                          |
| 保存与并发                | 拖拽/开关自动保存、刷新读回、过期 revision 409 读回最新、失败回滚、保存中丢弃旧刷新、UID 不串渠道。                                                                 |
| 旧配置迁移                | 旧子代理模型字段被忽略并告警；旧 override 和驾驶舱不再影响请求。                                                                                                    |
| Responses 加密续聊        | HTTP/WS 两轮均恢复成功来源和实际模型；来源不兼容时不跨渠道发送密文。                                                                                                |
| 会话与缓存重启            | conversation 成功来源按保留期恢复；内存 Session 不冒充持久；thinking TTL 和降级正确。                                                                               |
| Web/Desktop 展示          | 加载、空态、无启用、长名称、搜索、窄屏、键盘和保存锁定均可用；备用池条目不展示，Web 子代理行尺寸对齐普通请求；活动柱按 `channelIndex` 关联并随后台 dashboard 刷新。 |

真实 Codex/Claude Code 子任务与生产上游验收必须单独记录；mock 上游通过只证明网关规则，不代表客户端识别或供应商兼容性已全部验证。

## 7. 实现与测试索引

- 角色识别：`backend-go/internal/utils/headers.go`；调度角色归一：`backend-go/internal/types/types.go`（`RoutingRole`）。
- 子代理配置/API：`config/subagent_routing.go`、`handlers/subagent_routing_handler.go`及测试。
- 调度与重试：`scheduler/subagent_routing_test.go`、`common/subagent_routing_integration_test.go`。
- Responses 会话：`session/manager.go`、`responses/stream_session.go`、`subagent_continuation_test.go`、`encrypted_affinity_test.go`。
- 网关拥有清理任务的代码见 `backend-go/main.go`。清理启停、历史隔离和 `store:false` 回写边界分别由 `session/manager_lifecycle_test.go`、`providers/responses_session_test.go` 和 `handlers/responses/handler_session_test.go` 覆盖。
- 成功来源：`conversation/tracker.go`、`persistence.go`及测试。渠道内 Key 亲和见 `session/trace_affinity.go` 与 `common/upstream_failover_test.go`。
- 普通池来源的加密续轮由 `scheduler/subagent_routing.go` 固定。`responses/subagent_continuation_test.go` 覆盖 HTTP 与 WS 重连在模型映射和候选地址修改后仍使用原来源，以及来源暂停后的拒绝。
- Thinking：`thinkingcache/thinking_cache.go`及收集器测试。
- Web 面板：`SubagentRoutingPanel.vue`及组件测试，模式切换为 `RoutingModeToggle.vue`，由 `ChannelsView.vue` 注入两侧面板的 `leading` 插槽；普通与子代理列表共用 `channel-orchestration/ChannelActivityGradientDefs.vue`、`ChannelActivityBars.vue` 和 `useChannelActivity.ts`。Desktop 对应面板位于 `desktop/frontend/src/components/`，子代理行复用 `console/ActivityChart.vue`，由 `console/ChannelManager.vue` 传入当前协议活动数据。
- 2026-11-25 实现差异：备用池在配置视图、Web/Desktop 列表、普通候选和加密续聊中统一排除；新增及策略中缺失的非备用渠道默认开启；Web 子代理行高改为 60px，手柄/序号列宽与间距复用普通请求尺寸。
- 本次验证：`go test ./...`、Web/Desktop 全量组件测试、Web 生产构建、Desktop 类型检查及本次 Web 文件 ESLint 通过；隔离浏览器模拟视图实测两种列表行高均为 60px、手柄至序号间距均为 2px。
- 未验证项：未调用真实客户端或生产上游；全量 Web ESLint 仍有本任务未修改图表文件中的既有 `ApexCharts` 未定义错误。
- 2026-12-02 实现差异：移除子代理默认模型（策略 `model`）与渠道级 `subagentModel`，网关不再改写子代理请求模型；子代理阶段非加密续轮沿用普通模型候选链；Web/Desktop 面板移除模型选择、映射预览与旧模型迁移提示，渠道日志移除 `subagentPolicyModel`。
- 2026-12-02 验证：`go vet ./...`、`go test ./...`、Web/Desktop 全量 vitest、Web/Desktop `vue-tsc`、Web 生产构建及改动文件 ESLint 通过；未调用真实客户端或生产上游。
- 2026-12-04 实现差异：Web 普通请求页与子代理页共用活动柱展示组件和渐变定义，子代理面板按 `channelIndex` 消费现有 dashboard `recentActivity`；Desktop 子代理行复用 `ActivityChart`，父级传入同一轮询缓存。未新增后端接口或子代理独立轮询，空活动保持空白。
- 2026-12-04 验证：两端 `vue-tsc`、生产构建和定向组件测试通过，Desktop 全量 vitest 178 项通过；Web 全量 vitest 452/453 项通过，唯一失败为本任务未修改的 `edit-channel/ModelMappingSection.test.ts` 按钮 `disabled` 属性断言。改动文件 ESLint 0 error，保留 `ChannelOrchestration.vue` 既有 3 个未使用变量 warning。真实浏览器核对 Claude 子代理页桌面与 390px 窄屏的活动柱、实时刷新和无横向溢出，并核对普通请求页共享组件未回归；未验证原生 Wails 窗口或真实上游请求。
- 2026-12-04 实现差异（子代理活动柱过滤）：`RequestRecord` 新增内存字段 `Subagent`，`upstream_failover.go` 在建连计数时按 `ccxSubagentRoutingApplied` 标记；dashboard 对文本协议额外返回 `subagentRecentActivity`（`metrics.GetSubagentRecentActivityMultiURL`），Web `ChannelsView.vue` 与 Desktop `ChannelManager.vue` 改为向子代理面板传入该字段。
- 2026-12-04 验证（子代理活动柱过滤）：`go vet` 与 `go test ./internal/metrics/ ./internal/handlers/...` 通过（新增 `TestGetSubagentRecentActivityMultiURL_OnlyCountsSubagentRequests`），两端 `vue-tsc` 通过，Desktop `ChannelManager.test.ts` 新增子代理面板活动来源断言并通过，Web `SubagentRoutingPanel` 与 store 测试通过；未在真实浏览器或真实上游中验证。
- 2026-12-07 实现差异（状态树审查修复）：`responses/compact.go` 改用与主入口相同的会话标识与角色识别，多渠道 compact 经 `SelectChannelWithOptions` 应用子代理池、普通池退回与加密来源保护，按路由角色写 Trace 亲和；`conversation/tracker.go` 成功来源按四类路由角色隔离，同渠道追踪不再降级完整来源；`config/subagent_routing.go` 的 revision 改为只投影视图相关字段，保存时保留备用池条目的参与状态与相对位置；Web/Desktop 面板后台刷新改为按渠道字段签名触发并在拖拽时跳过，Desktop 新增后台刷新、可关闭错误与 409 读回后的序号校验。
- 2026-12-07 验证：`go vet ./...`、`go test ./...` 通过（新增 `config/subagent_routing_test.go` 的 revision 与备用池保留用例、`conversation/successful_channel_test.go` 的同渠道保留与旁路角色隔离用例、`responses/compact_subagent_test.go`）；Web 全量 vitest 462 项、Desktop 全量 vitest 188 项、两端 `vue-tsc` 与 Web 生产构建通过，Web 改动文件 ESLint 0 error（Desktop 前端无 ESLint 配置）。未在真实浏览器、Wails 窗口或真实 Codex 子代理 compact 中验证。
