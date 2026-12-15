# 开发指南

本文档说明 CCX 的本地开发方式、常用命令和验证流程。

> 相关文档：
>
> - 架构设计：[architecture.md](architecture.md)
> - 环境变量：[environment.md](environment.md)
> - 发布流程：[release.md](release.md)

## 环境准备

### 前置依赖

| 工具        | 项目版本                     | 安装方式 (macOS)               | 安装方式 (Linux)                            | 说明                                                    |
| ----------- | ---------------------------- | ------------------------------ | ------------------------------------------- | ------------------------------------------------------- |
| **Go**      | 后端 1.25.11；Desktop 1.27.3 | `brew install go`              | [go.dev/dl](https://go.dev/dl/)             | 版本分别由 `backend-go/go.mod` 与 `desktop/go.mod` 声明 |
| **Node.js** | 24                           | `brew install node@24`         | [nodejs.org](https://nodejs.org/)           | 前端 CI 使用的 Node 运行时                              |
| **Bun**     | `.bun-version`               | `brew install oven-sh/bun/bun` | `curl -fsSL https://bun.sh/install \| bash` | 前端依赖管理与构建                                      |
| **Git**     | -                            | Xcode CLT 自带                 | `apt install git` / `yum install git`       | 版本管理                                                |
| **Make**    | -                            | Xcode CLT 自带                 | 通常已预装                                  | 构建脚本                                                |

macOS 用户如果还没有 Xcode Command Line Tools，先执行：

```bash
xcode-select --install
```

### 一键安装所有依赖

项目根目录 Makefile 提供了 `make install`，可自动安装前端依赖、Go 模块和开发工具（Air 热重载、Wails 3）：

```bash
make install
```

### 验证环境

```bash
go version     # 后端要求见 backend-go/go.mod；桌面端要求见 desktop/go.mod
bun --version  # 应与根目录 .bun-version 一致
make help      # 确认可用命令
```

## 推荐开发方式

| 方式            | 适用场景         | 说明                               |
| --------------- | ---------------- | ---------------------------------- |
| 根目录 Make     | 日常联调         | 同时启动前端开发服务器和后端热重载 |
| backend-go Make | 后端专项开发     | 只运行 Go 后端命令                 |
| frontend Bun    | 前端专项开发     | 只运行 Vue/Vite 前端命令           |
| Docker          | 接近生产环境验证 | 不适合作为主要热重载开发方式       |

## 方式一：根目录开发（推荐）

根目录 `Makefile` 是联调开发的事实来源。

```bash
make help
make dev
make run
make frontend-dev
make build
make clean
```

说明：

- `make dev`：启动前端开发服务器，并在 `backend-go/` 下以热重载模式运行 Go 后端
- `make run`：构建前端并运行后端
- `make build`：构建前端并编译 Go 后端
- `make frontend-dev`：仅启动前端开发服务器

仅构建 Web 且需要与其他 Make 命令同时运行时，使用 `make frontend-build`。这些入口共用 worktree 锁，直到 Go 读取完嵌入资源。直接在 `frontend/` 执行 `bun run build` 时请单独运行。

### 用模拟站点验收接入向导

```bash
make build
python3 scripts/site-onboarding-fixture.py
```

打开脚本输出的 `gateway`，用 `gateway_key` 登录；在接入向导中填 `site` 和 `management_token`，无需真实凭据。`standard` 分组提供 Astra、Sol，`priority` 倍率为 `2x`，只提供 Astra。分别试走只勾组自动采用该组模型、先选模型自动匹配分组两条路径；进入第 3 步后无需填写映射即可直接预览。在预览确认前，`GET <site>/_fixture` 的 `creates` 应始终为 `0`。

改用 `limited_token` 可复现缺少 `api_key:reveal`：确认后应显示失败原因，且新建 Key 被回收。`inference_key` 用于试走不创建远端 Key 的接入路径。验证按钮只会请求模拟站点，可从 `GET <site>/_fixture` 查看实际发送的分组和模型。按 `Ctrl+C` 停止隔离网关与模拟站点。

## 方式二：backend-go 目录开发

`backend-go/Makefile` 是后端命令的事实来源。

```bash
cd "backend-go"
make help
make dev
make run
make build
make test
make test-cover
make fmt
make lint
make deps
```

说明：

- `make dev`：使用 Air 热重载
- `make run`：复制前端构建产物后直接运行
- 后端 `build` 和 `build-local` 优先复制仓库根目录已有的 `frontend/dist`。该目录缺失时，要求已有可用的嵌入产物。后端 `make build` 的二进制位于仓库根目录的 `dist/`。
- `make test`：运行所有 Go 测试
- `make test-cover`：生成覆盖率报告

## 方式三：frontend 目录开发

前端脚本以 `frontend/package.json` 为准，优先使用 Bun。

```bash
cd "frontend"
bun install
bun run dev
bun run build
bun run preview
bun run type-check
bun run lint
```

Web 日常开发和构建使用 Bun。修改 `frontend/package.json` 的依赖后，一并更新 `bun.lock` 与 `pnpm-lock.yaml`。在 `frontend/` 运行 `pnpm install --lockfile-only --no-frozen-lockfile` 更新 pnpm 锁文件，再用 `pnpm install --frozen-lockfile` 验证。

## Windows 环境建议

如果没有 `make`，可分别使用 Go 和 Bun 命令：

```powershell
cd backend-go
air
go test ./...
go fmt ./...

cd ../frontend
bun install
bun run dev
```

推荐安装：

- Go
- Bun
- Make
- Git

## 文件变更与重载规则

### 自动热重载

- Go 源码：`make dev` / `cd "backend-go" && make dev` 下自动重载
- 配置文件：`backend-go/.config/config.json` 修改后自动生效

### 需要重启

- 环境变量文件：`backend-go/.env`
- 依赖或构建配置变更

## 常用验证命令

在提交改动前，至少执行以下检查：

```bash
make build
cd "backend-go" && make test
cd "frontend" && bun run build
```

如果只改后端代码，建议额外执行：

```bash
cd "backend-go" && make lint
```

## 本地访问入口

- 先确认目标实例的工作目录与实际监听端口。文档中的 `3688` 是示例，不代表当前 worktree 或已运行实例一定使用该端口。
- 后端 `PORT` 的优先级为：进程环境变量 → 启动工作目录的 `.env` → 程序默认值 `3000`。从 `backend-go/` 启动时读取 `backend-go/.env`；修改文件后，已运行进程的端口不会自动改变。
- Web 管理界面：`http://localhost:<实际端口>`
- 代理 API：`http://localhost:<实际端口>/v1`
- 健康检查：`http://localhost:<实际端口>/health`，同时核对 `version.gitCommit`，确认运行代码版本。
- 前端开发服务器：默认 `http://localhost:5173`

macOS / Linux 可先查看 `lsof -nP -iTCP -sTCP:LISTEN`，再核对目标 PID 的工作目录；不要通过打印完整进程环境或整个 `.env` 暴露密钥。前端开发模式还需确认 `VITE_PROXY_TARGET` 指向实际后端端口。

### Windows / WSL / Docker 访问建议

Windows 下 cmd、PowerShell、WSL 与 Docker 可能处在不同网络环境中，`localhost` / `127.0.0.1` 不一定指向运行 CCX 的进程。跨环境调用时建议使用 Windows 主机的局域网 IPv4 地址，例如：

```text
http://192.168.1.23:3688/v1
```

获取地址：

```powershell
ipconfig
```

验证连通性：

```powershell
curl.exe -i http://192.168.1.23:3688/health
```

CCX 后端在 `BIND_HOST` 留空时默认监听 `:PORT`，等价于监听所有网卡地址；通常不需要额外修改为 `0.0.0.0`。如需仅本机访问，设置 `BIND_HOST=127.0.0.1`。如果局域网 IP 无法访问，优先检查 Windows 防火墙是否允许对应端口入站。

## 常见开发任务

### 只调试后端

```bash
cd "backend-go"
make dev
```

### 只调试前端

```bash
cd "frontend"
bun install
bun run dev
```

### 前后端联调

```bash
make dev
```

### 验证生产构建

```bash
make build
```
