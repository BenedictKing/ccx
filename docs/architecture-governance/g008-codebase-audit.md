# G-008 全仓重复实现与边界审计

## 基线与范围

- 审计基线为 `9e6611ca`。审计期间共享 worktree 已前移到 `5c7580c4`，并出现其他人的未提交 Web、生命周期与配置改动。
- 为避免把并行变更误归为既有事实，本报告调用方、差异和行号均以 `9e6611ca` Git 树读取。未据并行 diff 作结论，也未修改应用代码。
- 按 UI/领域、API/状态、存储/缓存、配置/权限、日志/重试、构建/测试六域检查实现、路由/引用和现有测试。
- 已治理的生成物、六协议配置候选发布、管理 CRUD/Key、生命周期与 `config_loader` 热重载不重复盘点。G-012 主配置文件替换及外部热重载迁移失败议题保持原记录。
- 本文区分可证实的不一致、可共享的小型纯逻辑、必须保留的运行边界和后续决策。没有执行实现、安装依赖、提交或暂存。

## 审计方法与判据

- 以调用方和服务端路由为入口追踪行为，不按相似文件名或行数判定重复。
- 对候选复用项逐项比较输入输出、失败语义、权限来源、生命周期和协议顺序；发现差异时记录边界。
- 仅将能避免两处产品行为或安全策略漂移，且能在现有 `shared/` 边界表达的纯规则列为复用候选。
- 对存储和重试按数据敏感度、并发所有权、幂等与恢复契约评估；相同的机械步骤不足以支持跨域抽象。

## 1. UI / 领域

### 保留产品端组件与状态容器

- Web 编排由 ChannelOrchestration.vue (`frontend/src/components/ChannelOrchestration.vue`)、Pinia `channel` store 和 Vuetify 对话框承载；Desktop 由 ConsoleTab.vue (`desktop/frontend/src/components/console/ConsoleTab.vue`)、ChannelManager.vue (`desktop/frontend/src/components/console/ChannelManager.vue`) 和组合式状态承载。实际调用包含协议选择、未保存编辑确认、Desktop 控制台可见性和独立窗口状态。
- 组件中的排序、拖动、空态、图表、错误呈现不可整体合并。它们的交互框架、DOM 生命周期和页面活动条件不同。既有 [ADR-001](decisions.md#adr-001-web-与-desktop-保持独立产品边界) 明确要求只共享相同业务契约。

### 高价值纯函数候选

- Web 与 Desktop 原采样实现字节完全一致（SHA-256 `f1150a2138d33fb957e5bca555cc8313d156ea0f9170b7f90a0735f34ed548cc`）。在 `7c17ddde` 中已迁至 `shared/chart-sampling.ts`，Web 两张图表及 Desktop ChannelManager 直接调用；新增长周期、密集区间、已有采样精度、无效时间和可见性边界测试。两端全量测试和生产构建通过。
- Web 与 Desktop 的六协议目标端点矩阵在 `7c17ddde` 收敛到 `shared/channel-endpoint.ts`，URL 校验和 Base URL 归一仍由各端持有。共用函数测试六种协议与常见 serviceType 组合，两套既有版本前缀、Vectors 和显式 `#` 用例均通过。
- 它们下层的 Base URL 策略目前不同。Web baseUrlSemantics.ts (`frontend/src/utils/baseUrlSemantics.ts`) 清理 10 类仪表盘路径，Desktop base-url-semantics.ts (`desktop/frontend/src/utils/base-url-semantics.ts`) 只裁剪尾斜线。Web 现行测试要求无 `#` 的 `/console/token` 归一到 origin，同时要求带 `#` 的 `/token/v1#` 保留路径；Desktop 的预期 URL 测试仅覆盖 Vectors 两例。对同一直接编辑的旧渠道值，两端可能给出不同的预期 URL。六协议的目标端点矩阵已在 `7c17ddde` 归入 `shared/channel-endpoint.ts`，两端保留 URL 校验和版本前缀、显式 `#` 归一适配。原有 Web/Destkop 路径策略差异仍需产品确认。
- 两端 capability-test composable 重复 job 归一化、生命周期聚合、模型合并、进度计算和 retry optimistic 状态计算。Web 调用 useCapabilityTestManager.ts (`frontend/src/composables/useCapabilityTestManager.ts`)，Desktop 调用 useCapabilityTests.ts (`desktop/frontend/src/composables/useCapabilityTests.ts`)。仍需保留各自的 HTTP、通知、对话框、取消及轮询所有权。
- 这组 reducer 并非可直接复制的同义实现。Web aggregate 的全成功判断用 `tests.length`，Desktop 用非 idle 测试数；Desktop 的活动 job ID 收集在协议引用缺失时回退主 job ID，Web 不回退；retry pending 对 lifecycle active 与 queued 的处理也不同。Desktop 已有多模型重试与取消测试，Web 现有能力测试偏向对话框和可选模型。共享前先确定上述响应兼容规则并增加两端同一组 reducer 契约测试，再迁移纯 reducer。即时轮询和 stale UI 响应逻辑留在客户端。

## 2. API / 状态

- G-005 期间 Web 六协议 CRUD/Key API 已由 `892a44bd` 统一入口；Desktop 仍保留 API facade 与 Wails 认证边界。测速桥接保留 Web ApiService 与 Desktop channel-type-api 的传输和错误处理，批量 wire 形状在 `6a40a81e` 迁入 `shared/channel-ping.ts`。
- Web API 从 Pinia AuthStore 取得代理密钥，隔离 session、401 注销和响应时序；Desktop useAdminApi (`desktop/frontend/src/composables/useAdminApi.ts`) 从 Wails 取管理凭证，并从运行状态取得网关地址。两端授权主体、失效处理和启动依赖不同，维持传输分离可避免把 Desktop 的管理密钥或 Web 的用户会话错误共用。
- 渠道身份与测速结果已有 channel-merge.ts (`shared/channel-merge.ts`) 和 channel-ping.ts (`shared/channel-ping.ts`) 统一规则。当前不能把协议索引当永久 ID，且两端必须拒绝有歧义的延迟回写。
- capability API 的 Start DTO 在 Web `services/api-types.ts` 和 Desktop `services/admin-api.ts` 重复定义。服务端 `CapabilityTestRequest` 支持 `reasoningEffort` 与 `force`；Web 的 channel-log retest 会发送 reasoning effort 和 `force: true`。Desktop `useCapabilityTests.startProtocolTest` 当前只传协议、模型、RPM、前序 job 和 source tab。故字段差异对应实际调用差异，先决定 Desktop 是否要有等价的单模型强制复测行为，再决定共享/扩展 DTO，不应仅因字段名相似而扩大 Desktop API。

## 3. 存储 / 缓存

- conversation persistence (`backend-go/internal/conversation/persistence.go`) 保存含用户 ID、最近消息和对话摘要的会话快照；siteaccess store (`backend-go/internal/siteaccess/store.go`) 持有加密站点令牌并在锁内读改写；Desktop preferences (`desktop/internal/uipreferences/preferences.go`) 与 windowstate (`desktop/internal/windowstate/state.go`) 保存低敏、小型 UI 状态；指标则由 SQLiteStore (`backend-go/internal/metrics/sqlite_store.go`) 负责 WAL、单连接、批量刷新、清理协程和关闭排空。
- 这些调用都出现临时文件加 rename，但权限、锁、格式损坏处理、备份语义和 flush 生命周期不同。siteaccess 用 0600 并持互斥锁；窗口与语言文件用唯一临时文件且损坏时回默认值；对话快照有专属写入循环；指标有数据库事务及后台队列。当前没有证据支持通用 JSON store 或共享缓存仓库。继续按存储所有者保留本地实现。
- Web 的渠道 store 按路由/登录会话管理 dashboard 和过期响应；Desktop 的 channelsByType 单例依控制台访问管理读取和缓存。二者页面生命周期和认证隔离不同。渠道身份、测速 wire 格式现已单独共享，继续保留两端缓存容器。
- 主渠道配置文件的原位写入、挂载兼容和外部热重载保存失败已登记在 G-012 与现有进度中，本审计不重复提出迁移方案。

## 4. 配置 / 权限

- Web key mask (`frontend/src/utils/apiKeyMask.ts`)、Desktop key mask (`desktop/frontend/src/utils/api-key-mask.ts`) 和 Go MaskAPIKey (`backend-go/internal/utils/json.go`) 具有相同 ASCII 长度阈值及展示形式。它们的真实消费者分别是两端渠道/API Key UI 与大量网关日志和错误摘要。Go 采用 UTF-8 字节长度及切片，TypeScript 采用 UTF-16 字符串长度；不能把前端 helper 移入 Go 共用层。建议保留运行时本地函数，并增加一组跨语言固定输入/预期输出用例，特别约定非 ASCII 凭证的掩码边界。
- Web 使用登录会话中的代理密钥调用管理 API；Desktop 通过 Wails 读取本机管理密钥，并根据服务进程状态选择实际 URL。站点令牌解密只在 Go SiteAccess 内，个人 Agent 文件读写只在 Desktop ConfigService。它们虽都涉及 credentials，权限主体、秘密存储和失效生命周期不同，禁止抽象成共享 API client 或客户端配置管理器。
- .env 读取优先级、外部配置加载和保存失败后的回滚不作重新审计。它们已有独立治理记录，避免覆盖正在进行的 config-loader 热重载工作。

## 5. 日志 / 重试

- QuietPollingLogs 的 defaultSkipPrefixes 已由同一 middleware logger.go (`backend-go/internal/middleware/logger.go`) 同时提供给请求访问日志和认证成功日志；认证失败与写操作仍保留日志。这项重复治理已经闭合，不应再各自维护端点前缀表。
- 上游错误体日志摘要 errorBodySummaryForLog 为排障保留协议错误文本，并对 Vectors 使用字段白名单；routing attempt summary (`backend-go/internal/handlers/common/routing_attempt_details.go`) 会移除凭证、查询串并省略请求体；流前置诊断另用 assignment/Bearer 规则。三者输出表面相似，消费面却分别是运维日志、持久历史和流日志，保留差异并用各自脱敏测试保护，避免把宽松诊断输出接到持久记录。
- ShouldRetryWithNextKeyNormal 与 Fuzzy 分支共享内容审核和错误分类，但先后顺序刻意不同。Fuzzy 默认扩大服务端故障 failover，仍排除审核与不可重试参数；Normal 还识别上游请求解析错误。合并成单一条件表达式会改变重试、配额降级与熔断输入，现有 failover_classify_test.go、failover_retry_test.go 和协议错误分类应继续作为独立行为门。
- 配置模型回退的请求尝试预算按最大次数和时间窗口限流；常规 upstream 循环按失败渠道、Key、空响应及熔断探针推进。两者封装都可表现为重试，但计数对象、窗口和状态副作用不同。维持分层，只复用已统一的错误分类结果，不共用一个计数器。

## 6. 构建 / 测试

- 根 PR workflow (`.github/workflows/pr-checks.yml`) 已构建并测试 Web、Desktop 前端、共享 TypeScript 和 backend-go。G-008 基线树还未测试 Desktop 独立 Go module。复核时确认其声明 Go 1.27.3，仓库有 18 个 Go 测试文件和 169 个 Test 函数。当前 PR workflow 现按 `desktop/go.mod` 选择 Go，安装 Linux Wails 测试所需 GTK4、WebKit6 与 pkg-config 后运行 `go test ./...`。本机 Desktop 工作树的 `go test ./...`、`go vet ./...` 均通过；GitHub runner 和容器打包尚未实测。check-bindings workflow 仍负责对应路径变更时生成 Wails bindings。
- Desktop Taskfile build:frontend (`desktop/build/Taskfile.yml`) 和 PR workflow 的职责边界清晰：Taskfile 负责开发、发布构建及 bindings；PR workflow 固定安装 Bun lockfile、运行前端测试和 vue-tsc/Vite 构建。保留模块独立版本与各自 lockfile，不合并安装步骤。
- 文档部署 workflow deploy-docs.yml (`.github/workflows/deploy-docs.yml`) 只在 main 接收 docs push 后构建 VitePress，PR 检查未构建 docs。文档站是与代码构建分离的模块，当前发布前才暴露构建错误。可考虑在 PR 加独立 docs build job；本次审计文档会在临时副本执行现有 docs build，不改依赖。
- 共享目录已有专门 type-check 和生成漂移检查，根嵌入脚本也有并发、缓存与坏产物回归。保留这些针对各自失效模式的检查，不用一个全仓 smoke test 替代。Docker 完整镜像和远端发布仍按 G-008 之外的既有验收缺口跟踪。

## 结论与剩余决定

### 可进入小范围实现评估

1. 把字节完全一致且 4 个自适应采样调用点分布于 3 个组件的 `chartSampling` 算法迁入现有 `shared/`，Web 与 Desktop 保留图表数据和请求适配。
2. 先确认 Base URL 中 dashboard 路径的跨端预期，再将六协议 endpoint resolver 与确认一致的 URL 归一核心共享；为六协议、版本前缀、Vectors、显式 `#` 和 dashboard path 建两端同表测试。
3. 在 PR CI 执行 Desktop 的 18 个 Go 测试文件，并验证 Linux Wails 原生依赖。
4. capability-test 的纯 reducer 可作为共享候选；先规定 retry pending、全成功聚合和缺失子 job ID 的兼容语义。两端 HTTP、通知、取消和轮询继续由各客户端拥有。

### 需要产品或兼容性决策

- Base URL dashboard 路径是两端共用的输入清洗规则，还是 Web 快速输入专用便利。显式 `#` 表示完整路径，必须保留现有约定。
- Desktop capability-test 是否需要支持 Web 已发送的 `reasoningEffort` 与 `force`；在决定字段支持前，不共享 Start options DTO。
- 是否将 VitePress 构建前移到 PR。
- 前端和 Go API Key mask 的非 ASCII 输入显示约定。现有 ASCII 密钥输出一致，但 Go 以字节计长，TS 以 UTF-16 code unit 计长。

### 本次明确保留

- Web 与 Desktop 的表单、对话框、组件和 transport/auth/session 不共享。
- JSON 存储的原子写法按数据敏感级别、锁、损坏恢复和后台生命周期分别保留；SQLite 不纳入 JSON store 抽象。
- 错误摘要/日志脱敏按短时调试、流文本和持久化路由记录分开；Normal/Fuzzy failover 优先级及模型回退预算和 Key/channel 尝试预算保持分层。
- G-005 的六协议 CRUD/Key 传输差异、G-006 已留待决的 Desktop 环境键优先级和 G-012 配置加载/热重载及主配置写盘策略不在本次重复审计内。

## 可复核命令与验收界限

- 基线核对：`git rev-parse --short=8 HEAD` 起始返回 `9e6611ca`；逐项通过 `git show 9e6611ca:<path>` 和 `git grep 9e6611ca` 查调用方、策略及测试。
- 复用差异核对：两份 chart sampling 源文件 SHA-256 完全一致；两份 expected-request-urls 的端点分支相同；Base URL normalization、capability reducers 和 key mask 另有本文指出的可见差异。
- 规模核对：Desktop module 有 18 个 Go 测试文件和 169 个 Test 函数；PR workflow 只运行 backend-go 的 Go tests。
- 审计期间另实测 Desktop Go 模块的 `go test ./...`（169 个 Test 函数）及 `go vet ./...`，均通过。CI 测试步骤和 Linux Wails 原生依赖由工作流配置单独约束，未在 GitHub runner 上触发。VitePress 1.6.4 构建及报告链接校验通过。
- 审计过程中 HEAD 前移到 `5c7580c4`，且工作区出现其他人的 Web、WebSocket 生命周期和 config-loader 未提交改动。结论仍锚定 `9e6611ca` 的已提交树；未据未提交 diff 增删结论，保留所有并行改动。
