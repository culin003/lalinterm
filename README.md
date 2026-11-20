# Lalinterm

Lalinterm 是一个基于 Go + Wails v3 + Vue 3 的 SSH 管理桌面应用，目标是把终端会话、SFTP、跳板、隧道、批量操作和 AI 辅助整合到一个工作区中。

当前状态：**后端模块已接入 Wails 桌面应用，可完成解锁、主机管理、SSH 终端与 SFTP 浏览**。

## 技术栈

- Go 1.27
- Wails v3.1.0（Linux 使用 GTK4 + WebKitGTK 6.0）
- Vue 3 + TypeScript + Vite + Pinia
- xterm.js（后续终端里程碑引入）
- `golang.org/x/crypto/ssh`、`github.com/pkg/sftp`（后续里程碑引入）
- `go.uber.org/goleak`（MIT，测试期 goroutine 泄漏检查）

设计与规范：

- [设计文档](docs/design.md)
- [Go 代码规约](docs/coding-standards.md)
- [开发环境说明](docs/dev-setup.md)
- [ADR](docs/adr/)

## 目录结构

```text
cmd/lalinterm/           # 应用入口，只做参数解析和依赖装配
internal/app/            # Wails 绑定层
internal/settings/       # 设置 schema 与默认值
internal/vault/          # 主密码加密的文档存储、钥匙串与损坏恢复
internal/host/           # 主机 CRUD、校验、搜索与加密持久化
internal/auth/           # 凭据存储、交互式提示队列与 SSH 认证方法
internal/hostkey/        # OpenSSH known_hosts 存储与 TOFU/严格校验
internal/connection/     # SSH 连接组复用、扩容、keepalive 与重连
internal/terminal/       # PTY 会话、seq/ack 流控、背压、OSC 清洗、滚动缓冲
internal/workspace/      # 版本化 tab/分屏布局与持久化
internal/sftp/           # 有界目录浏览、分块传输、冲突策略与远程编辑
internal/tunnel/         # local/remote/SOCKS5 隧道、端口冲突与自动重连
internal/policy/         # 集中安全策略：广播保护、危险命令、AI 审批与隧道暴露
internal/broadcast/      # 多会话广播与有界一次性命令执行
internal/audit/          # 脱敏、轮转、可查询的操作审计
internal/agent/          # MCP 工具注册表、限流、token/socket 校验与 NDJSON 服务
internal/ai/             # 流式编排、工具审批、上下文截断与注入防护
internal/                # 后续领域模块（diagnostics/...）
frontend/                # Vue 3 前端
build/                   # Wails 构建配置与平台资源
docs/                    # 设计、规约、ADR
```

## 开发环境

必需组件：

- Go 1.27+
- Node.js 24+、npm
- Wails v3.1.0 CLI：`wails3`
- GTK4、WebKitGTK 6.0、gcc、pkg-config
- `golangci-lint`、`govulncheck`、`goimports`

安装与验证步骤见 [docs/dev-setup.md](docs/dev-setup.md)。

## 常用命令

```bash
make build            # wails3 build
make dev              # wails3 dev
make fmt              # gofmt + goimports
make lint             # 格式检查 + go vet + golangci-lint
make test             # 单元测试（含 goleak 检查）
make test-race        # 竞态测试
make test-stress      # 并发/传输压力与内存基准
make cover            # internal/... 覆盖率（默认阈值 80%）
make audit            # govulncheck
make frontend         # 前端生产构建
make frontend-lint    # ESLint + Prettier
make frontend-test    # Vitest
make verify           # 完整质量门禁
```

单个命令示例：

```bash
wails3 build
go test ./internal/...
cd frontend && npm run test
```

## 版本注入

`build/*/Taskfile.yml` 使用 `git describe --tags --always --dirty` 生成版本号，并通过
`-ldflags "-X main.version=..."` 注入。没有 git 标签时回退为 `dev`。

```bash
./bin/lalinterm --version
```

## 基本使用

1. 启动应用后首次创建主密码（用于加密本地 vault）。
2. 在“主机”页填写地址、端口、用户名与密码并保存。
3. 点击主机的“连接”：应用会建立 SSH 连接，首次连接需确认 host key 指纹。
4. 在“终端”页输入命令，输出通过 seq/ack 流控显示；关闭窗格会释放会话。
5. 在“SFTP”页选择主机即可浏览远端目录（双击目录进入）。

可选的真实 SSH 冒烟测试（不写入仓库凭据）：

```bash
LALINTERM_LIVE_SSH=1 LALINTERM_SSH_ADDR=host:port \
LALINTERM_SSH_USER=user LALINTERM_SSH_PASSWORD=pass \
go test -run TestLiveSSH ./internal/app
```

## 打包与签名

- Linux 优先：GTK4 + WebKitGTK 6.0；`wails3 build` 默认产出 `bin/lalinterm`。
- `gtk3` 构建标签仅作为旧系统回退，不作为默认配置。
- 版本号由 `git describe` 注入，`./bin/lalinterm --version` 可校验。
- 正式发布包需在 CI 中完成 GPG/代码签名；私钥不进入仓库，仅通过 CI secret 提供。
- v1 不包含自动更新；用户手动下载新版本。

## 质量门禁

任何主要流程的变更必须先有测试，并通过 `make verify`。最低要求：

- `gofmt` / `goimports` 无差异
- `go vet`、`golangci-lint` 通过
- 单元测试、竞态测试、随机顺序测试通过
- 所有资源在成功、失败、取消、超时路径上安全释放；无界输入、缓冲、队列和缓存均有硬上限
- 含 goroutine 的包通过 `goleak` 检查；并发/传输模块通过压力测试且内存进入平台期
- `internal/...` 覆盖率 ≥ 80%
- `govulncheck` 通过
- 前端 ESLint、Prettier、Vitest、生产构建通过

详细规则见 [docs/coding-standards.md](docs/coding-standards.md)。

## 说明

- v1 不提供恢复密钥、不导入 `~/.ssh/config`、不做会话录制、不做自动更新。
- 首次创建 vault 时会明确提示：忘记主密码将永久丢失数据。
- 本项目不会记录终端完整输出、密码、OTP、私钥或 API Key。
