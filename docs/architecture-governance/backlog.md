# 优化任务池

条目均为候选治理方向，需在开始时重新核对调用方、规格、测试与现有改动。高风险变更拆分为可回滚的迁移批次。

## 优先处理

- [x] **G-001 共享生成物漂移检查**。两个脚本现支持 `--check`，共享同步逻辑会报告缺失或过期目标而不写文件；PR 检查运行两种校验。首次校验发现模型注册表 Go 产物仅有格式漂移，已按共享 JSON 重建并保持数据不变。
- [x] **G-002 Desktop 前端 PR 验证**。常规 PR 工作流现在按 `bun.lock` 安装 Desktop 前端依赖，运行其 20 个测试文件并执行包含 `vue-tsc` 的生产构建。
- [x] **G-003 服务组合根复杂度**。复核后保留单 composition root，暂不抽取 runtime。收到 SIGINT/SIGTERM 即启动 15 秒总关闭期限，HTTP 与 Responses WebSocket 共用前 10 秒排空期；能力测试 worker、全局 dispatcher pool、job/snapshot GC 均接入关闭，超时会中止等待并继续退出。能力队列关闭、信号期限 helper 和 Unix 子进程关闭均有回归覆盖。组合根仍负责多协议路由与服务装配，后续只有边界或调用方减少时才重评拆分。

## 模块边界复审

- [x] **G-004 Handler 包职责**。渠道状态/促销 HTTP 契约已迁入 `internal/channeladmin`；六协议调用方直接依赖新模块，父包转发器、重复 setter interface 与适配类型已删除。
- [x] **G-005 Web 与 Desktop API 客户端**。Web 与 Desktop 的六协议渠道 CRUD、Key 运维均由协议参数选择路径；保留 HTTP 传输、认证和会话所有权差异。两端方法、请求体、Key 路径编码和删除 UID 守卫均有客户端契约测试。
- [x] **G-006 配置所有权**。环境、热重载、凭证和 Desktop 读取顺序见所有权地图。Desktop 对 `.env` 的读取（环境页表单、管理凭证、进程管理器、Agent 配置）统一到 `desktop/internal/envfile`，同名键重复时取最后一项，与后端进程的 godotenv 一致（godotenv v1.5.1 实测 `Load` 后出现的覆盖先出现的，且不覆盖已存在的进程变量）。回归见 `envfile_test.go`、`manager_env_read_test.go`、`configservice/env_read_test.go`、`env_entries_test.go` 和前端 `env-file.test.ts`。与 godotenv 的已知差异：不执行变量展开（取字面值），无法解析的单行跳过而不使整个文件失效。

## 约束与基线缺口

- [x] **G-007 已确立依赖边界检查**。`internal/handlers/architecture_test.go` 禁止六个协议包直接导入父 `internal/handlers`，并由全量 Go 测试执行。
- [x] **G-008 系统性重复实现盘点**。六域调用链、行为差异、保留理由、共享候选与测试覆盖缺口见[全仓审计证据](g008-codebase-audit.md)。基线为 `9e6611ca`；审计期间工作区前移，未读取其他人的未提交 Web/生命周期/config-loader 改动。G-005 CRUD/Key 已完成，G-012 配置持久化与热重载继续跟踪。
- [x] **G-009 构建与工具链权威版本**。Go CI 现从对应 `go.mod` 读取版本，六个 Bun 工作流统一读取根 `.bun-version`；开发文档说明模块版本；前端嵌入缓存跟踪 `package.json`、`bun.lock`、`.bun-version` 和图标检查器，Desktop 依赖缓存不再追踪兼容用途的 pnpm 锁文件。
- [x] **G-010 文档站依赖审计**。17 个传递包补丁更新后保留 1 项 high、2 项 moderate，来自 Vite 5、其 esbuild 和受传递影响的 VitePress。VitePress 2 当前是预发布版本，主版本迁移另行决策。
- [x] **G-011 共享源码依赖方向**。Go 协议包父子依赖有 AST 检查；共享 TypeScript 独立编译，不能反向导入任一客户端的源码。
- [x] **G-012 配置持久化**。六协议新增、编辑、删除、模型映射、Key 管理、排序、状态和促销已在候选配置中完成；自动 Key 降级、Key 运维及全局设置的失败重试已有覆盖。`5c7580c4` 的 `TestReloadMigrationSaveFailureKeepsLastGoodConfigAndRetries` 已验证外部热重载迁移写盘失败时保留最后有效配置且不触发回调，修复后重试成功并通知。主配置采用方案二，保存行为与部署要求见[部署与数据规格](../specs/deployment-and-data.md)。

  **原位写入的历史基线。** 在 `bfe0751a` 的 `saveConfigLocked` 上交替保存两份约 2 MiB 的配置，独立读者一次实验中打开文件 89 次，其中 1 次读到空文件；另一个读者在保存前后分段读取同一描述符，读到了两版拼接的内容。

  Linux 隔离容器实测：原位保存后，目录路径、单文件 bind mount、硬链接和相对符号链接均读到更新，首次经悬空符号链接保存也会创建其目标。用同目录临时文件替换单文件挂载点返回 `EBUSY`；从目录一侧替换实际目标后，目录路径和符号链接读到新版，单文件挂载与硬链接仍读到旧版。单文件挂载存在时源文件的硬链接数仍可为 1。直接替换符号链接路径则会把链接本身换成普通文件。

  实施后使用保持打开的描述符跨保存分段读取，验证旧读者、重新打开的读者及备份各自读取完整版本。跨目录相对符号链接覆盖首次创建、连续保存和两次外部替换。Linux 容器实测单文件挂载点返回目录挂载提示并保留内容。
