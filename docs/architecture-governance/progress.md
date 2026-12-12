# 治理进度

## 运行基线

- 日期：2026-11-28。
- 源工作区：`main`，HEAD `3a2af51e`，相对 `origin/main` ahead 2；初始工作区干净。
- 隔离 worktree：`/Users/petaflops/works/unsorted/ccx-architecture-governance`，分支 `codex/architecture-governance`。
- 规模快照：Go 536 个文件、Web 134 个 TS/Vue 文件、Desktop 209 个 TS/Vue 文件、全仓约 365 个测试文件。计数包含测试文件，仅供趋势参考。
- 初始 Go 模块包含 32 个包。G-004 新增叶级 `channeladmin` 后共 33 个包；`make embed-frontend` 已在隔离 worktree 生成忽略的嵌入产物，后端全量测试与构建均通过。
- Web、Desktop 和 VitePress 依赖按各自权威锁文件在 worktree 安装。文档站安装时 npm 报告 8 项审计告警（2 moderate、6 high），尚未核对具体 advisory 或修改依赖。

## 批次记录

### D-001 架构基线与治理工作台

- 状态：完成。
- 范围：记录模块、依赖、状态所有权、技术方案、重复实现线索和治理候选；补充现行架构文档中 Desktop/共享数据边界。
- 验收：Markdown 结构与相对链接检查、VitePress 构建、变更文件复审、单独本地提交。
- 验证：文档相对链接检查通过；`cd docs && bun run build` 通过；`git diff --check` 通过。
- 提交：`a5dfeb3f`。

### G-002 Desktop 前端 PR 验证

- 状态：完成。
- 依赖预检：worktree 相对基线包含 2 个本地提交，无额外漂移；使用 Desktop 明确指定的 Bun 权威锁文件 `desktop/frontend/bun.lock`；没有 `.env` 文件或开发服务器端口依赖；`node_modules` 与 `dist` 为独立 worktree 忽略产物。仓库同时保留的 `pnpm-lock.yaml` 按模块文档标注为兼容验证用途。
- 基线：`bun install --frozen-lockfile` 成功；`bun run test` 通过 20 个文件、112 项测试；`bun run build` 中的 `vue-tsc` 与 Vite 生产构建通过。
- 改进：在 `.github/workflows/pr-checks.yml` 增加 Desktop 前端依赖安装、测试和构建步骤；不再为这组已有脚本另造验证命令。
- 验证：依赖安装、测试、完整 Desktop 生产构建和 workflow YAML 解析通过。构建输出有 VueUse PURE 注释与较大 chunk 警告，现有基线中存在，未改变代码。
- 提交：`f5711181`。

### G-001 共享生成物漂移检查

- 状态：完成。
- 范围：为模型注册表及渠道预设生成器提供只读比对模式，并在 PR 检查运行。
- 验收：干净基线通过；人为制造的生成物偏差能使检查失败且不覆写文件；默认生成模式保持现有输出。
- 验证：两个 `--check` 分别确认 3/3 与 11/11 产物同步；伪造过期 TS 产物后检查失败且原样保留；默认生成可重跑；`go test ./internal/config`、Node 语法检查、workflow YAML 解析和 `git diff --check` 通过。Go 注册表重建的差异经 `git diff -w` 验证仅含格式变化。
- 全量 `go test ./...` 未运行，因为 worktree 缺少嵌入目录 `backend-go/frontend/dist`；`go test ./internal/config` 已覆盖本批 Go 产物所属包。
- 生成脚本使用 `gofmt` 规范 Go 产物，两个生成命令均可再次运行且无差异。
- 提交：`bd170745`。

### G-003 服务组合根评估

- 状态：继续治理，暂不拆分组合根。
- 方案比较：保持 `main` 作为单一组合根；把路由注册抽成需要传入大量服务的工厂；抽出负责启动、后台循环、服务器和关闭顺序的 application/runtime 模块。
- 结论：暂不改动。路由工厂会将复杂度搬入宽依赖结构；runtime 模块有价值，但当前需要先建立独立的启动、取消和关闭契约，避免一次重构同时改变资源所有权。
- 本批改进：站点账号对账循环现在返回可重复调用的停止函数；六协议指标清理和 TraceAffinity 清理均在关闭前收到停止并等待退出；配置 watcher 在相关 stores 关闭前停止；传入 Vectors 指标管理器时不再额外创建并丢弃默认管理器。
- 验证：后端全量测试、siteaccess/metrics/session/scheduler 四包 race 测试、`go vet ./...` 通过。现有 Unix 子进程验收仍覆盖 SIGINT/SIGTERM 下的 HTTP 请求和 WebSocket 收尾。
- 提交：`33b9caab`。
- 剩余：capability-test 全局 dispatcher、job 与 snapshot GC 尚无统一关闭入口；15 秒总期限触发时的活动任务收尾未验证。结合这些边界再决定是否抽取 runtime。

### G-004 Handler 父子包依赖

- 状态：完成。
- 基线：六个协议 handler 包都导入父包 `internal/handlers`，仅为调用共享的渠道状态和促销 HTTP handler；父包存在重复的促销 setter interface，并承担请求解析和响应格式化。
- 方案：将通用 HTTP 管理契约迁入叶级 `internal/channeladmin`，调用方传入窄 setter 函数；协议路由包装器保留各自文案和配置写入方法。
- 删除范围：移除父包状态/促销 handler、重复 interface 和转发 wrapper，协议子包直接调用叶级能力。
- 验证：协议子包不再导入父 `internal/handlers`；新模块 10 项表驱动场景通过；`go test ./internal/handlers/...`、`go test ./...`、`make build`、Web 嵌入构建和文档站构建均通过；文档相对链接与 `git diff --check` 通过。
- 前端构建产生大型 chunk 警告，属于当前构建基线，与该批变更无关。
- 提交：`e9421baa`。

### G-007 协议包依赖防回归

- 状态：完成。
- 改进：在父 `internal/handlers` 包增加 Go AST 架构测试，扫描六个协议包的生产 Go 文件并拒绝直接导入父包；模块路径按后缀判断，避免重复维护仓库完整 import path。
- 验证：`go test ./...`、gofmt 和导入图检查通过；六个协议包均无父包依赖。
- 提交：`db5b7651`。

### G-009 构建与工具链来源统一

- 状态：完成。
- 基线：后端与 Desktop 是独立 Go module，分别声明 Go 1.25.11 和 1.27.3；工作流硬编码版本。Web 和 Desktop 使用 Bun 1.4.5，但 CI 未固定版本。根嵌入缓存不跟踪依赖 manifest/lock，Desktop 依赖任务还将兼容 pnpm 锁文件作为安装输入。
- 改进：所有 Go setup 改为从对应 `go.mod` 读取；根 `.bun-version` 固定 Bun 1.4.5，六个 PR/发布 setup-bun 步骤引用它；根 Makefile 前端嵌入缓存纳入 Bun 版本、package.json、bun.lock 和图标校验脚本；Desktop 安装缓存改为只跟踪权威 Bun 锁文件。
- 验证：六个 Bun 步骤与全部 Go setup 配置按清单验证；三个 workflow YAML 可解析；`.bun-version` 与本机 Bun 都是 1.4.5；`make embed-frontend` 首次因新增 hash 输入触发构建，重复 `make build` 命中 hash 并完成后端构建；Desktop 依赖冻结安装、20 个测试文件/112 项测试及生产构建通过。
- Desktop Vite 构建现有 VueUse 注释与大 chunk 警告仍存在，本批没有更改依赖或代码来规避它们。
- 验证缺口：没有在 CI runner 上实测 `setup-bun`/`setup-go` 动作本身，仅验证输入文件、YAML 和本地同版本行为。
- 提交：`cd0b72b4`。

### G-006 Desktop 凭证读取与环境所有权

Desktop Manager 与 ConfigService 的首项字面值读取现由 `desktop/internal/envfile.ReadFirst` 实现。两类调用方继续分别处理缺失文件与 IO 错误。回归用例同时覆盖重复定义、CRLF、export、引号、特殊字符和无关无效行。Desktop Go 全量测试通过。

复核确认子进程工作目录为 Desktop 数据目录，网关会自行加载其中的 `.env`。将所有文件项覆盖到继承环境会改变部署契约，已舍弃该方案。其他读取器保留既有的首项或末项行为，产品决策记入任务池。

### 指标与 Web 编排

- `090978f9` 把六协议的指标、渠道历史和 Key 历史路由归入统一注册入口。保留不同协议的默认时间窗口、错误响应、费用统计和运行状态字段。
- `288ff217` 把编排客户端的状态、恢复、促销、排序及读取方法改成显式接收渠道类型。随后用 Vue 和 Pinia 的延迟响应测试复现跨协议写入、旧指标覆盖和快速添加跳过排序。
- `11201a18` 绑定点击时的协议，限制失效页面对加载、提示和数据的回写。Web 全量 317 项测试与生产构建通过；测试中的 HTTP 响应由本地替身控制。

### 配置更新与定时恢复

- `c8d42ace` 在候选配置上完成六协议编辑和迁移，写盘成功后才发布。失败测试覆盖后置校验、序列化和写盘错误。
- `67787a5d` 抽取六协议相同的 Key 迁移、五类超时和限速字段更新。各入口仍控制协议特有字段的处理顺序；配置包竞态测试通过。
- `d276974c` 将恢复循环从网关组合根移出。`fc449f76` 修复过期 tick 使检查点回退，关闭存储前等待恢复扫描。后端全量测试和主包竞态测试通过。
- Unix 子进程测试分别发送 SIGINT 和 SIGTERM，在途 HTTP 请求完成后可读回路由记录、Token 指标和对话；超时排空和 WebSocket 会话仍待单独验证。
- `a3ac4fa1` 让注册表生成器直接使用 gofmt 的布局，生成文件可用只读模式比较。

### 管理客户端与渠道身份

| 提交                   | 已验证的行为                                                                                                                                               |
| ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `2aca651c`、`41fd29b7` | Web 按协议保存 dashboard。旧响应无法覆盖新页面；编排行使用当前 dashboard 的对象，测试同时断言原页面缓存和 DOM。                                            |
| `89189872`、`6a40a81e` | Web 与 Desktop 共用渠道合并、批量测速转换和结果归属检查。复用同一索引时丢弃无法归属的在途结果；Web 区分成功的 0ms 和业务失败。Desktop 当前只在状态层消费。 |
| `f53322a1`、`5998e535` | 六协议 DELETE 可提供预期 UID；同一渠道并发确认时一方成功、一方返回 409。Web 跨页编辑、删除确认与能力复制有独立契约测试。                                   |
| `b3aca032`、`7106711d` | Web 显式注销、重新登录及 401 使旧会话的刷新与续写失效。快速添加创建成功后，排序、促销或读回失败会提示放置未完成。                                          |

整合到 `6a40a81e` 的客户端版本通过 Web 374 项、Desktop 131 项测试及两端生产构建。Desktop 六协议共 12 个 GET 入口使用本地后端和测试上游验证。

G-005 已完成。Web CRUD/Key 方法使用协议参数，Desktop 通过 `getChannelTypeApi` 绑定协议前缀；两端维持独立 HTTP 认证和会话边界。Desktop 删除也传递所点击渠道的 UID，避免列表索引换位后误删。六协议契约测试覆盖 CRUD 方法、请求体、Key 编码和 UID 删除守卫；Desktop 前端 21 个测试文件、143 项测试与生产构建通过。提交：`d73ceab0`。

### 构建、指标与依赖

- `2cdc668c` 统一 Make/CI 的嵌入入口；构建回归覆盖环境变化、入口与懒加载资源缺失、并发构建和预构建复制。根构建通过；完整 Docker 镜像及远端发布工作流仍待验收。
- `b4a27193` 在 PR 中用 `bun run type-check:shared` 独立编译共享 TypeScript，临时加入反向源码依赖时 tsc 报 TS6059。
- `40c3ed14` 用独立计数区分六协议 manager 的真实接线，并用 SQLite 验证近期及七天数据。临时交换 Images、Vectors manager 时，新测试按预期失败。
- `486a7042` 通过 17 个兼容传递包更新，将文档站受影响包从 8 个降到 3 个。独立冻结安装、依赖树与 68 页构建通过。

### 网关状态与热路径

- `5a2cf287` 给非活跃 Key 配置保留确定顺序；六协议重复保存同一请求时配置文件、修改时间及备份数量保持稳定。
- `dd8e49ad` 修复热重载时许可释放归属，验证 1→0、1→2、2→1、取消及幂等释放。限速回归通过 50 轮随机顺序竞态检查。
- `5111ad39` 由网关持有 Responses 会话清理周期。48 次无状态调用在基线上留下 48 个清理协程，修复后为 0；SIGINT 与 SIGTERM 后的清理协程均退出。
- `bb0a4e7e` 让过载和账号池暂不可用共用一次错误体解析。691 组对照与分类优先级回归保持原有重试、冷却和透传语义。

### 六协议删除失败的重试

`ebddebc6` 将渠道及其子代理引用的移除放在候选配置中。六个真实 DELETE 入口都通过写盘失败、恢复后重试和再次重放的 500 → 200 → 409 回归。失败时渠道、失败 Key 状态、日志与指标可读，重试成功后才清理。

### 六协议配置写入与全局运行设置

- `bc3b1377` 统一模型目标与推理档位的保存。六协议故障注入均在基线上复现写盘失败后旧请求读取新映射，修复后重试可同时发布两项。
- `3bae3c8f` 将新增渠道及子代理成员置于同一候选配置。六协议通过真实 POST/GET 验证失败不留渠道，重试只新增一次。
- `66d16ade` 集中管理 Key 的增删、置顶和置底；`d9d2a6bd` 覆盖暂停、恢复、模型与配额组限制。HTTP 重试覆盖 24 个入口；运维用例覆盖 72 个写入失败与重试场景。
- `8ed5982c` 收敛 18 个排序、状态与促销入口。部分排序、暂停与禁用的差异、同协议唯一促销和旧 UID 均通过失败重试回归。
- `3c4c3c04` 将故障转移成功后的 Key 降级接入候选排序，保留四个受扫描的协议、顺序及末位匹配的继续查找语义。
- `e91f1ecd` 修复 Fuzzy 开关、熔断设置与 Agent 模型回退策略的编码失败和写盘失败；原有回调时机、作用范围与取值裁剪均有回归。

### G-008 全仓重复与规范偏离审计

- 状态：完成审计，实施候选与待决定项继续由对应任务跟踪。
- 基线：`9e6611ca`；使用 `git show`/`git grep` 读取提交树的实现和测试。审计期间 worktree 前移到 `5c7580c4` 并出现并行未提交改动，未将其纳入结论。
- 证据：六域调用方、响应/失败语义、保留理由和候选项见 [G-008 审计报告](g008-codebase-audit.md)。确认 chartSampling 两端字节一致，Base URL 和 capability reducers 存在需要保留/协调的契约差异，存储写入与鉴权边界不宜机械合并。
- 已补缺口：PR workflow 增加 Desktop 独立 Go module 测试，安装 Linux Wails 所需 GTK4、WebKit6 和 pkg-config 依赖。macOS 本地测试通过，GitHub Linux runner 尚未实跑。
- 提交：`977290de`。
- 排除：不复查正在处理的 Web CRUD/Key、生命周期、config_loader 热重载及 G-012 主配置替换决策。
- 验证：工作区状态、Git 基线、相似实现及测试调用方静态核对；本批应用代码不变。报告链接校验与 VitePress 构建结果见报告。
- 工作区随后变化：审计文档和本记录未暂存、未提交，未改动并行应用代码。

### G-008 全仓模块与规范复核

- 基线 `9e6611ca` 上的六域审计记录于 `g008-codebase-audit.md`；审计未吸收其他并行未提交改动。
- Web/Desktop 完全相同的采样算法与六协议端点矩阵由 `7c17ddde` 迁入 shared，删除旧实现并在两端测试。
- PR workflow 新增 Desktop 独立 Go module 测试。macOS 本地 `go test ./...` 和 `go vet ./...` 通过；GitHub Linux runner 尚未实际运行。

### G-003 组合根关闭生命周期验收

- `runGateway` 继续作为单一组合根，SIGINT/SIGTERM 后 15 秒预算从信号时刻开始；HTTP 与 Responses WebSocket 共用前 10 秒排空期，HTTP 排空超时会关闭活动连接。
- 能力测试 job worker 会取消并等待；job、snapshot、dispatcher pool 的 GC 和 dispatcher 调度循环均有停止信号，停止后的队列拒绝新请求。空闲 dispatcher 被 GC 移除时也会退出运行循环。
- 新增 worker/队列关闭竞态测试、HTTP 截止后连接关闭测试和总期限测试；Unix SIGINT/SIGTERM 与 WebSocket 子进程测试仍覆盖组合根真实退出路径。
- 验证通过：能力测试相关包 race 测试；HTTP 强制关闭、15 秒 deadline、SIGINT/SIGTERM 与 WebSocket 生命周期测试；后端 `go test ./...`、`go vet ./...`、`make build`；前端 `bun run build` 与 VitePress 文档构建。
- `b8fa19fb` 接入能力队列关闭。后续回归覆盖队列满时唤醒等待者，以及连接断开后 handler 持续阻塞的情况。真实 SIGTERM 子进程在 15 秒总期限退出。

## 下一步

主配置同目录替换、单文件挂载迁移和符号链接热重载已在 [G-012](backlog.md) 验收。Windows 分支已交叉编译，仍需在 Windows 上实跑共享句柄与 DACL 回归。Desktop 环境键的兼容决策及完整容器镜像验收继续跟踪。
