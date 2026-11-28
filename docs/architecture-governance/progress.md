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

- 状态：评估完成，继续排队。
- 方案比较：保持 `main` 作为单一组合根；把路由注册抽成需要传入大量服务的工厂；抽出负责启动、后台循环、服务器和关闭顺序的 application/runtime 模块。
- 结论：暂不改动。路由工厂会将复杂度搬入宽依赖结构；runtime 模块有价值，但当前需要先建立独立的启动、取消和关闭契约，避免一次重构同时改变资源所有权。
- 后续：补隔离端口启动、信号关闭、排空/flush 顺序和后台任务停止的契约测试后再选择方案。该评估不阻止其他模块独立降耦。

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

| 提交 | 已验证的行为 |
| --- | --- |
| `2aca651c`、`41fd29b7` | Web 按协议保存 dashboard。旧响应无法覆盖新页面；编排行使用当前 dashboard 的对象，测试同时断言原页面缓存和 DOM。 |
| `89189872`、`6a40a81e` | Web 与 Desktop 共用渠道合并、批量测速转换和结果归属检查。复用同一索引时丢弃无法归属的在途结果；Web 区分成功的 0ms 和业务失败。Desktop 当前只在状态层消费。 |
| `f53322a1`、`5998e535` | 六协议 DELETE 可提供预期 UID；同一渠道并发确认时一方成功、一方返回 409。Web 跨页编辑、删除确认与能力复制有独立契约测试。 |
| `b3aca032`、`7106711d` | Web 显式注销、重新登录及 401 使旧会话的刷新与续写失效。快速添加创建成功后，排序、促销或读回失败会提示放置未完成。 |

整合到 `6a40a81e` 的客户端版本通过 Web 374 项、Desktop 131 项测试及两端生产构建。Desktop 六协议共 12 个 GET 入口使用本地后端和测试上游验证。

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

## 下一步

沿 G-012 验证新增渠道、Key 运维、排序、状态和促销的保存失败，以及配置文件写入中断时的持久化边界。Desktop 重复环境键的兼容决策、VitePress 主版本迁移和完整容器镜像验收仍单独跟踪。
