# 架构与所有权地图

基线对应仓库提交 `3a2af51e`。地图描述已核对的入口和依赖方向，不把目录名称视为边界本身。

## 可交付单元

| 单元           | 入口与职责                                                                                             | 主要事实源 / 产物                                                                                   |
| -------------- | ------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------- |
| Go 网关        | `backend-go/main.go` 组合配置、调度器、存储、HTTP 中间件和路由；`internal/handlers` 实现管理与代理 API | `backend-go/internal/config`、业务包；Web 构建产物嵌入服务                                          |
| Web 管理端     | `frontend/` 中 Vue 3、Vuetify、Pinia、Vite；通过 `services/api.ts` 访问管理 API                        | 页面状态在 Web stores；API 行为以 Go 路由和规格为准                                                 |
| Desktop        | `desktop/` 独立 Go module 与 Wails 3；`desktop/frontend/` 使用 Vue 3、Tailwind、Reka UI                | Wails Go 服务产生 bindings；桌面 Agent 配置和本地应用状态由 Desktop 专属模块持有                    |
| 跨端数据与逻辑 | `shared/` 保存渠道预设、模型注册表，以及模型映射和优先级逻辑                                           | JSON 数据经 `scripts/generate-*.mjs` 生成 Go 与两端 TypeScript 产物；映射和优先级逻辑由两端直接导入 |
| 文档站         | `docs/` 使用 VitePress，含教程和现行特性规格                                                           | `docs/specs/README.md` 声明业务规格为当前产品行为事实源                                             |

## Go 依赖方向

以 `5111ad39` 的 `cd backend-go && go list -json ./...` 为基线。33 个生产包之间有 154 条直接导入边；表中省略模块前缀和 `internal/`。更新时可从同一命令的 `ImportPath` 与 `Imports` 重新核对。

<details>
<summary>展开完整的 Go 包依赖表</summary>

| 包                   | 直接导入的仓库内包                                                                                                                                                                                                                                                                                                 |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `main`               | `config`, `conversation`, `handlers`, `handlers/chat`, `handlers/common`, `handlers/copilot`, `handlers/gemini`, `handlers/images`, `handlers/messages`, `handlers/responses`, `handlers/vectors`, `logger`, `metrics`, `middleware`, `ratelimit`, `scheduler`, `session`, `siteaccess`, `thinkingcache`, `warmup` |
| `cmd/stream_verify`  | 无                                                                                                                                                                                                                                                                                                                 |
| `channeladmin`       | 无                                                                                                                                                                                                                                                                                                                 |
| `config`             | `statelog`, `utils`                                                                                                                                                                                                                                                                                                |
| `conversation`       | `types`                                                                                                                                                                                                                                                                                                            |
| `converters`         | `session`, `types`                                                                                                                                                                                                                                                                                                 |
| `copilot`            | `httpclient`                                                                                                                                                                                                                                                                                                       |
| `handlers`           | `config`, `converters`, `copilot`, `handlers/common`, `httpclient`, `metrics`, `providers`, `scheduler`, `transitions`, `types`, `utils`                                                                                                                                                                           |
| `handlers/chat`      | `channeladmin`, `config`, `converters`, `copilot`, `handlers/common`, `httpclient`, `middleware`, `scheduler`, `types`, `utils`                                                                                                                                                                                    |
| `handlers/common`    | `config`, `httpclient`, `keypool`, `logger`, `metrics`, `providers`, `ratelimit`, `scheduler`, `session`, `siteaccess`, `thinkingcache`, `types`, `utils`, `warmup`                                                                                                                                                |
| `handlers/copilot`   | `copilot`, `httpclient`                                                                                                                                                                                                                                                                                            |
| `handlers/gemini`    | `channeladmin`, `config`, `converters`, `copilot`, `handlers/common`, `httpclient`, `middleware`, `scheduler`, `types`, `utils`                                                                                                                                                                                    |
| `handlers/images`    | `channeladmin`, `config`, `handlers/common`, `httpclient`, `middleware`, `scheduler`, `types`, `utils`                                                                                                                                                                                                             |
| `handlers/messages`  | `channeladmin`, `config`, `copilot`, `handlers/common`, `httpclient`, `keypool`, `metrics`, `middleware`, `providers`, `scheduler`, `types`, `utils`                                                                                                                                                               |
| `handlers/responses` | `channeladmin`, `config`, `converters`, `copilot`, `handlers/common`, `httpclient`, `metrics`, `middleware`, `providers`, `scheduler`, `session`, `thinkingcache`, `types`, `utils`                                                                                                                                |
| `handlers/vectors`   | `channeladmin`, `config`, `handlers/common`, `httpclient`, `middleware`, `scheduler`, `types`, `utils`                                                                                                                                                                                                             |
| `httpclient`         | `config`, `utils`                                                                                                                                                                                                                                                                                                  |
| `keypool`            | `config`, `ratelimit`                                                                                                                                                                                                                                                                                              |
| `logger`             | 无                                                                                                                                                                                                                                                                                                                 |
| `metrics`            | `config`, `statelog`, `types`, `utils`                                                                                                                                                                                                                                                                             |
| `middleware`         | `config`                                                                                                                                                                                                                                                                                                           |
| `providers`          | `config`, `converters`, `copilot`, `session`, `thinkingcache`, `types`, `utils`                                                                                                                                                                                                                                    |
| `ratelimit`          | 无                                                                                                                                                                                                                                                                                                                 |
| `scheduler`          | `config`, `conversation`, `keypool`, `metrics`, `ratelimit`, `session`, `transitions`, `types`, `utils`, `warmup`                                                                                                                                                                                                  |
| `session`            | `types`                                                                                                                                                                                                                                                                                                            |
| `siteaccess`         | `config`, `httpclient`, `providers`, `upstreamprobe`, `utils`                                                                                                                                                                                                                                                      |
| `statelog`           | 无                                                                                                                                                                                                                                                                                                                 |
| `thinkingcache`      | `config`, `utils`                                                                                                                                                                                                                                                                                                  |
| `transitions`        | `metrics`, `statelog`                                                                                                                                                                                                                                                                                              |
| `types`              | 无                                                                                                                                                                                                                                                                                                                 |
| `upstreamprobe`      | `httpclient`, `utils`                                                                                                                                                                                                                                                                                              |
| `utils`              | `types`                                                                                                                                                                                                                                                                                                            |
| `warmup`             | 无                                                                                                                                                                                                                                                                                                                 |

</details>

`internal/handlers` 根包聚合跨协议管理能力。渠道状态和促销 HTTP 契约现在由叶级 `internal/channeladmin` 持有，协议子包不再导入父 `handlers` 包。其他管理领域仍留在根包，后续按业务所有权逐域评估。

## 状态与持久化所有权

| 状态                                | 当前所有者                                                        | 持久化 / 生命周期                                          |
| ----------------------------------- | ----------------------------------------------------------------- | ---------------------------------------------------------- |
| 渠道配置、模型能力和兼容迁移        | `internal/config.ConfigManager`                                   | 配置 JSON、热重载和备份                                    |
| 进程环境与监听/认证参数             | `internal/config.EnvConfig`                                       | 环境变量与后端 `.env`                                      |
| 站点账号凭证                        | `internal/siteaccess`                                             | 独立账号文件，凭证加密                                     |
| 请求历史、指标、路由记录和 Key 运维 | `internal/metrics`                                                | SQLite 数据库                                              |
| 会话、对话成功来源与缓存            | `internal/session`、`conversation`、`thinkingcache`               | 各自内存或专属状态文件；按对应规格核对具体恢复语义         |
| 桌面 Agent 配置和应用偏好           | `desktop/internal/configservice` 与桌面服务                       | 用户目录下 Agent 文件及 Desktop 状态目录                   |
| Web 界面认证、偏好、渠道和对话框    | `frontend/src/stores`                                             | Pinia；具体持久化范围按 store 插件配置核实                 |
| Desktop 界面临时状态                | `desktop/frontend/src/composables`、组件本地状态与 Wails bindings | 页面/应用生命周期；桌面后端数据通过绑定服务或网关 API 获取 |

## 配置读取与写入

| 来源                      | 谁解释、谁写入                                                                                                   | 兼容边界                                                                                                                             |
| ------------------------- | ---------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| 进程环境和工作目录 `.env` | 网关启动时通过 godotenv 加载，再由 `EnvConfig` 定义默认值。Desktop 启动子进程时将其工作目录设为 Desktop 数据目录 | 已存在的进程变量优先。Manager 为所选端口、Web UI 和部分启动字段构造子进程环境。普通字段由网关自行加载                                |
| `config.json`             | `ConfigManager` 锁内修改、持久化并跟踪自身写入，外部文件更新触发热重载                                           | 保留 2.9 格式与 UID 迁移，拒绝 3.0 权威配置。熔断配置覆盖环境默认值，渠道可另行覆盖超时                                              |
| 站点凭证与客户端文件      | SiteAccess 管理加密账号文件，Desktop 的 ConfigService 管理个人 Agent 配置的预览、写入和恢复                      | 账号文件跟随配置目录，凭证解密依赖原密钥或机器身份。Agent 备份跟随 Desktop 的状态目录                                                |
| Desktop 环境编辑          | 编辑器保留原行、引号和注释；管理凭证、进程管理器和 Agent 配置统一经 Go `envfile.Parse`/`Read`/`Lookup` 读取      | 同名键重复时取最后一项，与网关的 godotenv 一致；取字面值，不展开变量；无法解析的行跳过。注释符、美元符以及 IO 错误按已有调用契约处理 |

## 管理请求与运行时所有权

| 操作             | 入口与状态所有者                                                                                                                     | 跨模块契约                                                                                                                                                |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Web 管理请求     | `services/api.ts` 读取 AuthStore，处理 HTTP、204 和管理认证；渠道 store 管理路由选定的协议和页面数据                                 | `getChannelDashboard`、编排写入和指标方法显式标出渠道类型。组件负责仍在展示的页面及提示                                                                   |
| Desktop 管理请求 | `composables/useAdminApi.ts` 从 Wails 取得管理凭证，从 `useStatus` 取得运行实例地址；`utils/channel-type-api.ts` 绑定协议前缀        | Wails 管理进程与凭证。网关 HTTP API 持有管理操作语义                                                                                                      |
| 渠道编辑         | 六个 `ConfigManager.Update*Upstream` 构造候选配置并保留各自允许字段                                                                  | 写盘成功后发布，按换 Key 结果提示调用方重置指标                                                                                                           |
| 恢复任务         | 网关创建并停止定时循环，scheduler 实施 Key 恢复，检查点文件记录最后成功检查                                                          | 分钟 tick 唤醒扫描，恢复失败留待重试。关闭存储前等待正在执行的扫描退出                                                                                    |
| 服务关闭         | `runGateway` 拥有站点对账、恢复、会话清理、配置 watcher、调度器、限速器、指标清理、TraceAffinity 和 capability-test 运行时的停止顺序 | 收到信号时建立 15 秒总截止时间；能力测试 worker 先取消并等待，随后停止 job/snapshot GC、dispatcher pool GC 与 dispatcher；HTTP/WebSocket 共用前 10 秒期限 |

## 规范、生成和运行边界

- API 与运行时规则由 [`docs/specs/`](../specs/README.md) 描述，代码索引列在各规格末尾。
- `shared/model-registry/ccx_model_registry.json` 与 `shared/channel-presets/*.json` 是已确认的跨端数据源；生成产物必须由脚本重建。
- Web 与 Desktop 的 API 客户端、状态容器和组件系统分别服务不同运行环境，不能仅因技术栈相似就合并。
- 根 `VERSION` 是发布版本源；各模块有独立构建入口和依赖锁文件。
- `backend-go/go.mod` 声明后端 Go 1.25.11，`desktop/go.mod` 声明桌面端 Go 1.27.3；Go CI 从对应模块清单读取版本。根 `.bun-version` 固定 Web 与 Desktop 的 Bun 1.4.5，依赖源各自为 `bun.lock`，pnpm 锁文件只服务显式兼容验证。
- 当前 PR 检查覆盖 Web 与 Desktop 前端、后端和 Desktop Go 模块测试、共享模型注册表和渠道预设生成物；Wails bindings 有独立同步检查。
- Go 架构测试强制六个协议包不得直接导入父 `internal/handlers`，由 `go test ./...` 自动执行。
- 根 `backend-go/main.go` 约 1,150 行，`internal/handlers` 约 230 个 Go 文件，Web `services/api.ts` 约 1,300 行。这些是复审热点，不是预先认定的拆分要求。
