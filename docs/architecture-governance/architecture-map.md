# 架构与所有权地图

基线对应仓库提交 `3a2af51e`。地图描述已核对的入口和依赖方向，不把目录名称视为边界本身。

## 可交付单元

| 单元 | 入口与职责 | 主要事实源 / 产物 |
| --- | --- | --- |
| Go 网关 | `backend-go/main.go` 组合配置、调度器、存储、HTTP 中间件和路由；`internal/handlers` 实现管理与代理 API | `backend-go/internal/config`、业务包；Web 构建产物嵌入服务 |
| Web 管理端 | `frontend/` 中 Vue 3、Vuetify、Pinia、Vite；通过 `services/api.ts` 访问管理 API | 页面状态在 Web stores；API 行为以 Go 路由和规格为准 |
| Desktop | `desktop/` 独立 Go module 与 Wails 3；`desktop/frontend/` 使用 Vue 3、Tailwind、Reka UI | Wails Go 服务产生 bindings；桌面 Agent 配置和本地应用状态由 Desktop 专属模块持有 |
| 跨端数据与逻辑 | `shared/` 保存渠道预设、模型注册表，以及模型映射和优先级逻辑 | JSON 数据经 `scripts/generate-*.mjs` 生成 Go 与两端 TypeScript 产物；映射和优先级逻辑由两端直接导入 |
| 文档站 | `docs/` 使用 VitePress，含教程和现行特性规格 | `docs/specs/README.md` 声明业务规格为当前产品行为事实源 |

## Go 依赖方向

`go list -e` 可解析后端模块的 33 个包，其中 G-004 新增的 `channeladmin` 保持为只依赖 Gin 的叶包。当前主路径为：

```text
main → config / handlers / scheduler / metrics / middleware / siteaccess / session
protocol handlers → handlers/common / channeladmin / scheduler / config / providers
handlers/common → config / metrics / providers / scheduler / session / ratelimit / keypool
scheduler → config / metrics / conversation / session / ratelimit / warmup / transitions
providers → config / converters / session / thinkingcache / types
```

`internal/handlers` 根包聚合跨协议管理能力。渠道状态和促销 HTTP 契约现在由叶级 `internal/channeladmin` 持有，协议子包不再导入父 `handlers` 包。其他管理领域仍留在根包，后续按业务所有权逐域评估。

## 状态与持久化所有权

| 状态 | 当前所有者 | 持久化 / 生命周期 |
| --- | --- | --- |
| 渠道配置、模型能力和兼容迁移 | `internal/config.ConfigManager` | 配置 JSON、热重载和备份 |
| 进程环境与监听/认证参数 | `internal/config.EnvConfig` | 环境变量与后端 `.env` |
| 站点账号凭证 | `internal/siteaccess` | 独立账号文件，凭证加密 |
| 请求历史、指标、路由记录和 Key 运维 | `internal/metrics` | SQLite 数据库 |
| 会话、对话成功来源与缓存 | `internal/session`、`conversation`、`thinkingcache` | 各自内存或专属状态文件；按对应规格核对具体恢复语义 |
| 桌面 Agent 配置和应用偏好 | `desktop/internal/configservice` 与桌面服务 | 用户目录下 Agent 文件及 Desktop 状态目录 |
| Web 界面认证、偏好、渠道和对话框 | `frontend/src/stores` | Pinia；具体持久化范围按 store 插件配置核实 |
| Desktop 界面临时状态 | `desktop/frontend/src/composables`、组件本地状态与 Wails bindings | 页面/应用生命周期；桌面后端数据通过绑定服务或网关 API 获取 |

## 规范、生成和运行边界

- API 与运行时规则由 [`docs/specs/`](../specs/README.md) 描述，代码索引列在各规格末尾。
- `shared/model-registry/ccx_model_registry.json` 与 `shared/channel-presets/*.json` 是已确认的跨端数据源；生成产物必须由脚本重建。
- Web 与 Desktop 的 API 客户端、状态容器和组件系统分别服务不同运行环境，不能仅因技术栈相似就合并。
- 根 `VERSION` 是发布版本源；各模块有独立构建入口和依赖锁文件。
- `backend-go/go.mod` 声明后端 Go 1.25.11，`desktop/go.mod` 声明桌面端 Go 1.27.3；Go CI 从对应模块清单读取版本。根 `.bun-version` 固定 Web 与 Desktop 的 Bun 1.4.5，依赖源各自为 `bun.lock`，pnpm 锁文件只服务显式兼容验证。
- 当前 PR 检查覆盖 Web 与 Desktop 前端、Go 后端、共享模型注册表和渠道预设生成物；Wails bindings 有独立同步检查。
- Go 架构测试强制六个协议包不得直接导入父 `internal/handlers`，由 `go test ./...` 自动执行。
- 根 `backend-go/main.go` 约 1,150 行，`internal/handlers` 约 230 个 Go 文件，Web `services/api.ts` 约 1,300 行。这些是复审热点，不是预先认定的拆分要求。
