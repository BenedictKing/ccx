# 发布指南

本文档说明 CCX 的标准发布流程。

## 版本来源

项目使用根目录 `VERSION` 作为唯一版本源。

- 根版本文件：`VERSION`
- 构建注入位置：`backend-go/Makefile`
- 运行时版本变量：`backend-go/version.go`

后端构建时会读取根目录 `VERSION`，并通过 `-ldflags` 注入版本、构建时间和 Git 提交信息。

## 版本规范

项目遵循语义化版本（Semantic Versioning）：`MAJOR.MINOR.PATCH`。

- `MAJOR`：不兼容的 API 变更
- `MINOR`：向下兼容的功能新增
- `PATCH`：向下兼容的问题修复

## 发布流程

### 推荐方式：优先使用项目内技能

本仓库发布时，优先使用 `.claude/skills/` 下的两个技能：

1. **`version-bump`**（`.claude/skills/version-bump/`）
   - 用于升级根目录 `VERSION`
   - 自动更新或生成根目录 `CHANGELOG.md`
   - 可按约定创建 commit、tag，并推送到远程

2. **`github-release`**（`.claude/skills/github-release/`）
   - 用于根据 `CHANGELOG.md` 生成发布公告
   - 更新或发布 GitHub Release / Draft Release

推荐顺序：

1. 先使用 `version-bump` 完成版本号、changelog、commit/tag/push
2. 再使用 `github-release` 生成并发布 Release 公告

下面的手工步骤作为兜底流程：

### 步骤 1：准备工作

1. 确保本地 `main` 已同步最新代码。
2. 确认计划内功能和修复已经合并。
3. 发布前执行基础验证：

```bash
make build
cd "backend-go" && make test
cd "frontend" && bun run build
```

## 步骤 2：更新 `CHANGELOG.md`

根目录 `CHANGELOG.md` 是唯一持续维护的发布历史。

1. 在文件顶部新增版本标题，格式如下：

```md
## [vX.Y.Z] - YYYY-MM-DD
```

2. 沿用当前 changelog 的分类：

- `### Added`
- `### Changed`
- `### Fixed`
- `### Removed`
- `### Other`

3. 如需整理变更，可查看上一个 tag 之后的提交：

```bash
git log vX.Y.(Z-1)...HEAD --oneline
```

## 步骤 3：更新版本号

编辑根目录 `VERSION` 文件，将内容更新为新版本号：

```text
vX.Y.Z
```

不要更新 `frontend/package.json` 的 `version` 作为发布版本来源；前端包版本不是项目发布的权威版本号。

## 步骤 4：提交发布准备

将发布相关文件加入暂存并提交：

```bash
git add CHANGELOG.md VERSION
git commit -m "chore(release): prepare for vX.Y.Z"
```

## 步骤 5：创建并推送标签

```bash
git tag -a vX.Y.Z -m "Release vX.Y.Z"
git push origin main
git push origin vX.Y.Z
```

推送 tag 后，GitHub Actions 会自动触发多平台构建与 Docker 构建。

## 步骤 6：创建 GitHub Release

1. 进入 GitHub 的 Releases 页面。
2. 选择刚推送的 tag。
3. 将 `CHANGELOG.md` 中对应版本的内容整理到发布说明。
4. 发布 Release。

## 发布检查清单

- [ ] `VERSION` 已更新
- [ ] `CHANGELOG.md` 已补齐
- [ ] `make build` 通过
- [ ] `cd "backend-go" && make test` 通过
- [ ] `cd "frontend" && bun run build` 通过
- [ ] 已创建并推送 `vX.Y.Z` tag

## Release 签名

正式 Release 同时使用两类签名：

- [Sigstore](https://www.sigstore.dev/) / cosign keyless signing 签名 checksums 清单，用于验证 Release assets 的完整性和 CI 来源。
- [SignPath Foundation](https://signpath.org/) 对 Windows GitHub 安装包链路做 Authenticode 代码签名。CI 会签名 Windows 后端 `ccx-windows-*.exe`、桌面主程序 `ccx-desktop.exe`，再生成并签名 `CCX-Desktop-*-windows-*-setup.exe`。

推送 tag 后 CI 会自动完成以下步骤：

1. 各平台将本次构建的文件及 `.sha256` 暂存为 Actions 产物。macOS 安装包先公证，Windows GitHub 安装包先经 SignPath 签名。
2. `finalize` 检查 tag 和 `VERSION` 一致，并核对 macOS 6 件、Windows 6 件、Linux 4 件及其摘要。Linux 包括 amd64 和 arm64 的后端与 AppImage。
3. 生成三份平台清单和 `checksums.txt`，分别用 Sigstore 签名。所有步骤成功后一次性上传至草稿，带预发布后缀的 tag 标记为预发布。

推送候选版前，请 Apple Developer 账号持有人先确认团队协议有效。公证若返回 `A required agreement is missing or has expired`，先在账号侧处理协议，再重跑公证和后续任务。正式版还需确认生产 SignPath 策略并切换工作流，不能用测试证书作为正式签名验收依据。

发布后请确认 Release assets 中存在以下签名文件：

- `checksums.txt` — 全平台合并 SHA256 清单
- `checksums.txt.sigstore.json` — 合并清单的 Sigstore bundle
- `checksums-macos.txt(.sigstore.json)` — macOS 平台
- `checksums-windows.txt(.sigstore.json)` — Windows 平台
- `checksums-linux.txt(.sigstore.json)` — Linux 平台

现有 `.sha256` sidecar 文件保留不变，desktop/backend updater 行为不受影响。

Windows SignPath 集成依赖以下 GitHub 配置：

| 类型     | 名称                                   | 说明                                                     |
| -------- | -------------------------------------- | -------------------------------------------------------- |
| Secret   | `SIGNPATH_API_TOKEN`                   | SignPath API token，需具备对应项目/策略的 submitter 权限 |
| Variable | `SIGNPATH_ARTIFACT_CONFIGURATION_SLUG` | 可选；为空时使用项目默认 artifact configuration          |

当前 workflow 固定使用 SignPath organization `4ffeb1d3-df31-4323-a3e9-15fecdcbaad2`、project `ccx`、signing policy `test-signing`。

`test-signing` 策略可能使用 GitHub runner 不信任的测试证书链；CI 会打印 Authenticode 证书详情，并在存在 signer certificate 时接受 `UnknownError`/`NotTrusted`。切换到正式 signing policy 后，签名校验必须返回 `Valid`。

SignPath artifact configuration 建议保持为单文件 Windows 可执行文件/安装器签名配置；如从样例自动生成配置，需要确认没有把第三方组件纳入本项目证书签名范围。

## Windows Store / MSIX

Windows release job 同时生成 Store/MSIX 验证产物：

- `CCX-Desktop-{version}-windows-amd64-store.msix`
- `CCX-Desktop-{version}-windows-arm64-store.msix`

MSIX 包使用 `DISTRIBUTION=store` 构建，桌面端不会初始化 GitHub Releases 自动更新器，更新由 Microsoft Store 负责。正式提交 Store 前，需要在 GitHub repository variables 中配置 Partner Center 的包身份：

| 变量                          | 来源                                       |
| ----------------------------- | ------------------------------------------ |
| `MSIX_PACKAGE_NAME`           | Partner Center 的 Package/Identity Name    |
| `MSIX_PUBLISHER`              | Partner Center 的 Publisher，例如 `CN=...` |
| `MSIX_PUBLISHER_DISPLAY_NAME` | 发布者显示名                               |
| `MSIX_DISPLAY_NAME`           | Store/App 显示名                           |
| `MSIX_DESCRIPTION`            | 包描述                                     |

当前流程只生成 MSIX 包并上传到 Draft Release，不自动提交 Partner Center。Store 提交仍需在 Partner Center 手工上传、填写商店信息并等待认证。

用户验证方式见 [验证发布产物](./verification.md)。
