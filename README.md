# Lalinterm

Lalinterm 是一个基于 Go + Wails v3 + Vue 3 的 SSH 管理桌面应用，目标是把终端会话、SFTP、跳板、隧道、批量操作和 AI 辅助整合到一个工作区中。

当前状态：**v1 功能已实现并通过 `make verify` 质量门禁**，覆盖解锁与主机管理、SSH 终端、SFTP、跳板、隧道、批量操作、审计，以及内置 AI 对话/工具审批与 MCP 接入。首次发布面向 Linux（GTK4 + WebKitGTK 6.0）与 Windows（WebView2，NSIS 安装包）。

## 技术栈

- Go 1.27
- Wails v3.1.0（Linux 使用 GTK4 + WebKitGTK 6.0，Windows 使用 WebView2）
- Vue 3 + TypeScript + Vite + Pinia
- xterm.js（`@xterm/xterm`，终端渲染与 Fit/Search/WebLinks 插件）
- `golang.org/x/crypto/ssh`、`github.com/pkg/sftp`（SSH 连接、PTY 与 SFTP 传输）
- `go.uber.org/goleak`（MIT，测试期 goroutine 泄漏检查）

设计与规范：

- [设计文档](docs/design.md)
- [AI 接入与上下文工程方案](docs/ai-plan.md)
- [MCP 接入说明](docs/mcp-setup.md)
- [ADR 0005：AI Provider 抽象](docs/adr/0005-ai-provider-abstraction.md)
- [ADR 0006：AI 上下文架构](docs/adr/0006-ai-context-architecture.md)
- [ADR 0007：MCP 安全边界](docs/adr/0007-mcp-security-boundary.md)
- [Go 代码规约](docs/coding-standards.md)
- [开发环境说明](docs/dev-setup.md)
- [ADR](docs/adr/)
- [RDP 接入方案（规划，未实现）](docs/rdp-plan.md)
- [ADR 0004：RDP 引擎选型](docs/adr/0004-rdp-web-wasm.md)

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
4. 在“终端”页输入命令，输出通过 seq/ack 流控显示；关闭窗格会释放会话。输入时会下拉提示 Linux 常用运维命令（含 `systemctl` 等），只在命令名阶段按第一个词匹配，输入空格后不再提示，按 `Tab` 采用第一个提示（也可用 `↑/↓` 选择或鼠标点击）；输入 `sudo` 后会按其后的第一个词继续提示命令。终端右侧是可拖动调宽的栏位，以“命令历史 / AI 助手”两个 Tab 展示；命令历史按主机持久化记录输入过的命令（跳过密码相关输入），点击记录会把命令写回终端，按回车执行，最大记录数在“设置 → 终端 → 历史命令上限”中配置（默认 1000，最大 10000）；AI 助手按当前连接隔离会话，可把建议命令写回本窗格，不自动执行。独立“AI”页只做 Provider 与偏好配置。
5. 在“SFTP”页选择主机即可浏览远端目录（双击目录进入）。

## AI 使用

### 配置

在独立“AI”页添加 Provider Profile：支持 OpenAI 兼容 Chat Completions（OpenAI / DeepSeek / vLLM / Ollama `/v1`）、OpenAI Responses（`/responses`，如讯飞星辰 `spark-x2.6`）与 Anthropic Messages。名称、Base URL、模型、超时、token 上限与上下文窗口都可配置；API Key 加密保存在 vault，列表只显示掩码。非本机端点需勾选“云端端点”，发送用户选中内容前会弹出预览并要求确认。

### 终端右侧栏

每个 SSH 连接的右侧栏以 Tab 展示“命令历史”和“AI 助手”。AI 助手按连接隔离会话：

- 可粘贴终端选中内容，或显式“附加最近 N 行”（默认 50 行）；**不会自动发送完整 scrollback**。
- 模型给出的命令可点击“插入终端”，只写回当前窗格，**不自动执行、不自动回车**。
- 对话窗口只显示你的提问、模型回答和错误，不显示工具调用过程；需要你授权时才会出现审批卡片。
- 同一窗格内的多轮对话会继承上下文：模型能看到本次解锁期间该窗格之前的问答。这些上下文只在内存中，不落盘，锁定即清；点击“清空”会同时清除模型看到的上下文。
- 同一栏位可编辑“主机笔记”，加密保存到 vault。

### 命令执行与审批

默认**只建议不执行**。在“AI 配置”页开启“允许 AI 执行命令”后，工具调用仍逐次审批：

- 模型需在参数中给出 `risk` 与 `reason`；审批卡片显示命令、风险等级、理由与目标主机。
- 本地危险规则（删除、移动覆盖、更新安装、递归改权限、服务停止等）是硬兜底，模型判断不能覆盖。
- 审批可选“允许一次”“允许并记住”（仅本次解锁会话）或“拒绝”。
- `batch_command` 支持 `dry_run`，只返回计划不执行命令；受保护主机自动跳过。

### 上下文与历史

对话使用分层上下文预算：System 永不截断、工具输出外置/按需读取、接近上限时压缩为结构化会话状态。工具结果只保留最近若干个全文，更早的以句柄占位。

对话历史只保存**用户问题与模型回答**，不保存终端选区、日志片段等附件；历史加密存于 vault，可在“AI”页查看、删除、清空和编辑摘要。

### 外部 agent（MCP）

先启动应用并解锁，再把 `lalinterm mcp` 配置为 stdio MCP server。socket 与 token 均为 0600，锁屏即撤销；外部工具调用与内置 AI 共用审批和审计（actor 为 `mcp`）。详见 [MCP 接入说明](docs/mcp-setup.md)。

## 可选的真实 SSH 冒烟测试（不写入仓库凭据）

```bash
LALINTERM_LIVE_SSH=1 LALINTERM_SSH_ADDR=host:port \
LALINTERM_SSH_USER=user LALINTERM_SSH_PASSWORD=pass \
go test -run TestLiveSSH ./internal/app
```

## 打包与签名

- 许可证：MIT，全文见仓库根目录 [LICENSE](LICENSE)。
- Linux：GTK4 + WebKitGTK 6.0；`wails3 task package` 产出 `bin/lalinterm-<version>-linux-<arch>.tar.gz` 与同名 `.sha256` 校验和，内含 README 与 LICENSE。压缩包内的 `lalinterm` 是静态启动器，负责在缺库时给出安装提示；`lalinterm.bin` 是 GUI 程序本体，两者须放在同一目录。
- Windows：WebView2；`wails3 task package` 产出 `bin/lalinterm-<version>-<arch>-installer.exe` 与同名 `.sha256` 校验和，安装包包含许可页。
- `gtk3` 构建标签仅作为旧系统回退，不作为默认配置。
- 版本号由 `git describe` 注入，`./bin/lalinterm --version` 可校验；安装包版本号取最近标签并转换为纯数字。
- v1 发布包暂未做 GPG/代码签名，请以 Release 页面的 `.sha256` 校验下载内容；密钥型签名后续版本再引入。
- v1 不包含自动更新；用户手动下载新版本。
- 推送 `v*` 标签会触发 `.github/workflows/release.yml`，在 Linux 与 Windows 上构建并自动附加到 GitHub Release。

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

- Linux 默认通过 XWayland（`GDK_BACKEND=x11`）运行。在 KDE Wayland 下 GTK 可能因输入法候选窗缩放被合成器断开而崩溃；需要原生 Wayland 时手动设置 `GDK_BACKEND=wayland`。
- v1 不提供恢复密钥、不导入 `~/.ssh/config`、不做会话录制、不做自动更新。
- 外部 agent 可通过 `lalinterm mcp` 接入（Unix socket + 0600 token；需先解锁应用，首期仅 Linux），工具调用与内置 AI 共用审批和审计，详见 [MCP 接入说明](docs/mcp-setup.md)。
- v1.1 规划：以 IronRDP WASM + Go RDCleanPath 中间件接入 RDP（先 Linux），详见 [RDP 接入方案](docs/rdp-plan.md)；当前尚未实现。
- 首次创建 vault 时会明确提示：忘记主密码将永久丢失数据。
- 本项目不会记录终端完整输出、密码、OTP、私钥或 API Key。
