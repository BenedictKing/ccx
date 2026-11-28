# 治理进度

## 运行基线

- 日期：2026-11-28。
- 源工作区：`main`，HEAD `3a2af51e`，相对 `origin/main` ahead 2；初始工作区干净。
- 隔离 worktree：`/Users/petaflops/works/unsorted/ccx-architecture-governance`，分支 `codex/architecture-governance`。
- 规模快照：Go 536 个文件、Web 134 个 TS/Vue 文件、Desktop 209 个 TS/Vue 文件、全仓约 365 个测试文件。计数包含测试文件，仅供趋势参考。
- Go 模块包含 32 个包。`go list`/`go test ./...` 需要 `backend-go/frontend/dist`，该忽略目录在新 worktree 中不存在；尚未运行全量测试。
- worktree 未安装 Web、Desktop 依赖。文档站已按 `docs/package-lock.json` 安装依赖；npm 提示 8 项审计告警（2 moderate、6 high），尚未核对具体 advisory 或修改依赖。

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
- 提交：待提交。

### G-001 共享生成物漂移检查

- 状态：完成。
- 范围：为模型注册表及渠道预设生成器提供只读比对模式，并在 PR 检查运行。
- 验收：干净基线通过；人为制造的生成物偏差能使检查失败且不覆写文件；默认生成模式保持现有输出。
- 验证：两个 `--check` 分别确认 3/3 与 11/11 产物同步；伪造过期 TS 产物后检查失败且原样保留；默认生成可重跑；`go test ./internal/config`、Node 语法检查、workflow YAML 解析和 `git diff --check` 通过。Go 注册表重建的差异经 `git diff -w` 验证仅含格式变化。
- 全量 `go test ./...` 未运行，因为 worktree 缺少嵌入目录 `backend-go/frontend/dist`；`go test ./internal/config` 已覆盖本批 Go 产物所属包。
- 生成脚本使用 `gofmt` 规范 Go 产物，两个生成命令均可再次运行且无差异。
- 提交：待提交。

## 下一步

G-001 已完成。下一步预检 Desktop 前端依赖并建立当前 PR 验证基线，之后继续评估服务组合根和 Handler 包边界。每个改动批次开始前更新架构地图和本页状态。
