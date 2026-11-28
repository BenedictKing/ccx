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

### G-001 共享生成物漂移检查

- 状态：排队，等待 D-001 完成。
- 范围：为模型注册表及渠道预设生成器提供只读比对模式，并在 PR 检查运行。
- 验收：干净基线通过；人为制造的生成物偏差能使检查失败且不覆写文件；默认生成模式保持现有输出。
- 验证：待执行。

## 下一步

完成当前批次的文档构建并提交后，优先闭环 G-001。随后在每个改动批次开始前更新架构地图和本页状态。
