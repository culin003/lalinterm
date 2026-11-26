# Lalinterm 设计文档

> 版本：v1.1  
> 状态：定稿（v1 设计基线）  
> 日期：2026-11-19  
> 适用范围：v1 实现、测试与验收

---

## 1. 项目概述

Lalinterm 是一个跨平台 SSH 工作台，目标是把日常 SSH 运维中分散的工具整合到一个桌面应用里：

- 加密保存 SSH 凭据；
- 多 tab 终端，支持鼠标拖拽分屏；
- 真实 PTY，兼容 vim、htop、tmux 等全屏程序；
- SFTP 双栏文件管理，支持批量上传下载和远程编辑；
- 多级跳板登录；
- 本地、远程和 SOCKS5 动态隧道；
- 批量广播与一次性命令汇总；
- 内置 AI 对话面板，并通过 MCP 向外部 agent 暴露能力；
- 设置与主题系统。

### 1.1 设计原则

1. **终端必须是真 PTY**：不做假终端，不牺牲 vim/htop/tmux 兼容性。
2. **连接复用**：同一台机器尽量复用一条 SSH 连接，终端、SFTP、隧道共享底层连接。
3. **敏感信息只在解锁后的内存中出现**：落盘必须加密，日志必须脱敏。
4. **核心流程必须有测试**：主要流程未通过单元测试，不进入下一步编码。
5. **安全默认**：危险操作需要显式确认，AI 写操作默认审批。
6. **可扩展**：AI、MCP、主题、未来多窗口都通过清晰边界接入，不侵入核心。

### 1.2 术语

| 术语 | 含义 |
|---|---|
| Host | 一台可连接的 SSH 主机 |
| Credential | 密码、私钥、agent 或 keyboard-interactive 认证配置 |
| Connection Group | 一台主机及其跳板链对应的底层连接集合 |
| Session / Tab | 一条独立的 SSH shell channel |
| Pane | 分屏树中的一个显示区域，显示一个 Session |
| Jump Chain | 按顺序经过的跳板主机列表 |
| Vault | 加密保存主机、凭据、隧道、AI 配置的容器 |
| Tool Registry | AI 与 MCP 共用的工具注册表 |

---

## 2. 范围与决策

### 2.1 已确认决策

| 维度 | 决策 |
|---|---|
| 应用形态 | Wails 桌面应用（Go + WebView + Vue 3 + xterm.js） |
| 目标平台 | Linux 优先，架构兼容 macOS / Windows |
| 窗口 | v1 单窗口；多窗口列入 v1.1 |
| 凭据解锁 | 主密码 + 可选系统钥匙串；**不提供恢复密钥** |
| SSH 认证 | 密码、私钥（含口令）、ssh-agent、keyboard-interactive / 2FA |
| SSH 配置 | 不导入 `~/.ssh/config`，主机全部手工添加 |
| 终端 | 真 PTY，支持鼠标上报、resize、搜索、字体缩放 |
| tab/分屏 | 全局 tab 栏，拖 tab 到边缘分屏；关闭 pane 不断开会话 |
| 会话日志 | 不做终端录制；只保留应用日志和操作审计 |
| SFTP | 本地/远程双栏，递归批量传输，远程编辑 |
| 断点续传 | v1.1；v1 使用临时文件 + rename 保证完整性 |
| 跳板 | 支持多级跳板链，每跳独立认证和 host key 校验 |
| 隧道 | 本地 `-L`、远程 `-R`、SOCKS5 `-D` |
| 批量 | 实时广播 + 一次性命令汇总 |
| AI | 独立页只做配置；对话在终端右侧栏与命令历史以 Tab 共存（M6a，默认只建议不执行）；M6b 起可配置允许 AI 执行命令（默认关闭）；MCP Server 放 M6d；支持 OpenAI 兼容、Anthropic（Ollama 走兼容端点） |
| 对话记录 | 加密保存，可继续历史会话 |
| 重启恢复 | 恢复 tab 与分屏布局，手动重连 |
| 设置与主题 | 最后一个功能里程碑 |
| 自动更新 | v1 不做，手动下载新版本 |

### 2.2 v1 非目标

- X11 转发、ZMODEM、串口 Console；
- VNC；RDP 已规划为 v1.1 里程碑 M9，详见 [RDP 接入方案](rdp-plan.md) 与 [ADR 0004](adr/0004-rdp-web-wasm.md)；
- 团队共享、云同步、多设备同步；
- 手机端；
- 终端会话录制；
- 多窗口；
- 自动更新；
- `~/.ssh/config` 自动导入与同步；
- 大文件断点续传；
- 远程文件版本管理 / Git 集成；
- 内置代码编辑器（远程编辑使用系统默认编辑器）。

---

## 3. 技术选型

| 层 | 选型 | 说明 |
|---|---|---|
| 语言 | Go 1.27.x | 以 `go.mod` 为准，升级需评审 |
| 桌面壳 | Wails v3.1.0（CLI `wails3`） | Go 后端 + 系统 WebView，单应用进程；Linux 默认使用 GTK4 + WebKitGTK 6.0 |
| 前端 | Vue 3 + TypeScript + Vite + Pinia | 分屏、拖拽、状态管理 |
| 终端 | xterm.js + FitAddon + SearchAddon + WebLinksAddon + Unicode11Addon | 可选 WebGL 渲染，失败回退 Canvas |
| SSH | `golang.org/x/crypto/ssh` | PTY、跳板、转发、agent |
| SFTP | `github.com/pkg/sftp` | 文件操作、递归传输 |
| 加密 | Argon2id + XChaCha20-Poly1305 | 主密码派生、vault 加密 |
| 日志 | `log/slog` | 结构化日志，统一脱敏 |
| 测试 | 标准库 `testing` + 可选 `testify` 断言 | 单元、集成、竞态、模糊测试 |
| Lint | `gofmt`、`goimports`、`go vet`、`golangci-lint`、`govulncheck` | 详见 `docs/coding-standards.md` |

> Linux 运行 Wails 需要 WebKitGTK；Windows 需要 WebView2；macOS 使用系统 WKWebView。打包文档必须写明依赖。
>
> 当前开发环境为 EndeavourOS/Arch，Wails v3 默认后端所需的 GTK4 + `webkitgtk-6.0` 已安装并验证构建通过。Linux 构建默认不追加标签；仅在需要兼容仅有 GTK3 + WebKitGTK 4.1 的环境时，才使用 `-tags gtk3` 回退。

---

## 4. 总体架构

### 4.1 架构图

```
┌──────────────────────────── Wails WebView 前端 ────────────────────────────┐
│  全局 Tab 栏  │  分屏布局  │  终端(xterm.js)  │  SFTP 双栏  │  隧道面板    │
│  批量命令     │  设置/主题 │  AI 对话侧栏（流式 + 工具审批）               │
└───────────────────────────────────┬────────────────────────────────────────┘
                                    │ Wails bindings（控制面）
                                    │ 事件流（终端 seq/ack、进度、通知）
┌───────────────────────────────────┴────────────────────────────────────────┐
│                                Go 核心层                                    │
│  Vault  │  Auth/PromptBroker  │  HostKey  │  Connection Groups             │
│  Terminal  │  SFTP  │  Tunnel  │  Broadcast  │  AI Orchestrator            │
│  Tool Registry / MCP Server  │  Policy  │  Audit  │  Settings             │
│  EventBus  │  Diagnostics  │  Single-instance lock                      │
└───────────────────────────────────┬────────────────────────────────────────┘
                                    │ x/crypto/ssh + pkg/sftp
                        SSH 连接组（每主机/跳板链，多 channel 复用）
                                    │
                          直连 / 多级跳板 / 未来出站代理
```

### 4.2 进程模型

- 正常运行时只有一个桌面进程：Wails 后端 + WebView。
- `lalinterm mcp` 是独立短生命周期进程，通过 Unix socket（Windows 命名管道）连接运行中的应用。
- 应用未运行时，MCP 返回明确错误，不静默启动第二个实例。
- 单实例锁：同一数据目录只允许一个主进程写入。

### 4.3 数据通道

- **控制面**：Wails bindings，传输 JSON DTO。
- **终端数据面**：事件流，按 16ms 合并、最大 64KB 分块、带递增 `seq`；前端 `xterm.write` 回调后回 `ack`。
- **背压**：后端待发送缓冲超过 4MB 时暂停读取 SSH channel，避免内存无界增长。
- **进度事件**：SFTP、批量执行、隧道统计做节流（默认 100ms），避免刷爆 UI。

---

## 5. 领域模型

```go
type Host struct {
    ID            string
    Name          string
    Addr          string
    Port          int
    User          string
    AuthID        string
    JumpIDs       []string
    Tags          []string
    Group         string
    Color         string
    StartDir      string
    KeepAlive     time.Duration
    DialTimeout   time.Duration
    AgentForward  bool
    HostKeyPolicy HostKeyPolicy // strict | tofu
    AlgoOverrides []string
    Protected     bool // 禁止批量广播 / 默认高风险提示
}

type Credential struct {
    ID         string
    Name       string
    Type       CredentialType // password | key | agent | keyboard-interactive
    Secret     []byte         // 密文
    Passphrase []byte         // 密文
    KeyPath    string
}

type Tunnel struct {
    ID         string
    HostID     string
    Name       string
    Type       TunnelType // local | remote | dynamic
    BindAddr   string
    TargetAddr string
    AutoStart  bool
}

type TabState struct {
    ID      string
    HostID  string
    Title   string
    Color   string
    Manual  bool // 标题是否被用户锁定
}

type Workspace struct {
    Tabs   []TabState
    Layout LayoutNode
}

type LayoutNode struct {
    Type     string // leaf | split
    TabID    string // leaf
    Dir      string // row | column
    Ratio    float64
    Children []LayoutNode
}

type Snippet struct {
    ID          string
    Name        string
    Description string
    Body        string // 命令模板，支持 ${var} 与内置变量
    Variables   []SnippetVar
    Group       string
    Tags        []string
    Scope       SnippetScope // global | tag | host
    ScopeRef    string       // tag 名或 host ID
    Risk        string
    Sensitive   bool // 为真时正文加密存入 vault
    Order       int
    CreatedAt   time.Time
    UpdatedAt   time.Time
    UseCount    int
}

type SnippetVar struct {
    Name     string
    Default  string
    Options  []string // 非空时以下拉选择
    Required bool
}

type Settings struct {
    Version int
    UI      UISettings
    Terminal TerminalSettings
    Behavior BehaviorSettings
    Keybindings map[string]string
}

type AIConfig struct {
    Profiles              []ProviderProfile
    RedactionRules        []string
    ApprovalPolicy        string // always | session | allowlist | readonly
    ReadOnly              bool
    AllowCommandExecution bool   // 默认 false；开启后 AI 执行命令仍需逐次审批与危险检测
}

type AuditEntry struct {
    Time       time.Time
    Actor      string // user | ai | mcp
    Action     string
    HostID     string
    SessionID  string
    ParamsHash string
    Result     string
    Approval   string
}

type ConnectionGroup struct {
    Key      string
    Clients  []*ssh.Client
    Channels map[string]int
}
```

### 5.1 枚举

```go
type CredentialType string
const (
    CredPassword          CredentialType = "password"
    CredKey               CredentialType = "key"
    CredAgent             CredentialType = "agent"
    CredKeyboardInteractive CredentialType = "keyboard-interactive"
)

type TunnelType string
const (
    TunnelLocal   TunnelType = "local"
    TunnelRemote  TunnelType = "remote"
    TunnelDynamic TunnelType = "dynamic"
)

type HostKeyPolicy string
const (
    HostKeyStrict HostKeyPolicy = "strict"
    HostKeyTOFU   HostKeyPolicy = "tofu"
)

type SnippetScope string
const (
    SnippetGlobal SnippetScope = "global"
    SnippetTag    SnippetScope = "tag"
    SnippetHost   SnippetScope = "host"
)
```

---

## 6. 模块设计

### 6.1 Vault（`internal/vault`）

职责：加密保存主机、凭据、隧道、AI Provider 配置、MCP token。

- 主密码 → **Argon2id**（内存 64MiB、迭代 3、并行 4、随机 salt）→ KEK。
- 随机生成 DEK，KEK 只包裹 DEK；修改主密码时只重新包裹 DEK。
- 内容使用 **XChaCha20-Poly1305** 加密。
- 原子写入：临时文件 → fsync → rename；保留上一版 `vault.bin.bak`。
- 可选系统钥匙串保存 DEK，实现免输入解锁；钥匙串不可用时回退主密码。
- 自动锁定：默认 15 分钟闲置，可配置；系统锁屏时锁定；手动“立即锁定”。
- 锁定时默认保留 SSH 连接但遮挡界面；可配置为同时断开所有会话。
- **不提供恢复密钥**：首次创建强提示“忘记主密码将永久丢失数据”，要求用户确认。
- 支持加密导出/导入 vault（仍需主密码），用于备份和迁移。

### 6.2 Auth 与 PromptBroker（`internal/auth`）

职责：统一处理所有需要用户输入的认证环节。

- 认证方式：password、public key、ssh-agent、keyboard-interactive。
- `PromptBroker` 支持以下请求：
  - 登录密码；
  - 私钥口令；
  - keyboard-interactive 问题（支持多轮、echo 控制）；
  - host key 指纹确认；
  - host key 变更确认；
  - 危险操作确认。
- 每次请求有唯一 ID，支持取消、超时、并发排队。
- 连接拨号在后台 goroutine 执行，UI 不阻塞。
- 跳板链每一跳都可以独立触发认证提示。
- OTP / TOTP 只在内存中存在，不落盘、不进日志。
- 私钥支持 OpenSSH 新格式、PEM、PKCS#8；带口令私钥使用 `ParsePrivateKeyWithPassphrase`。
- ssh-agent：
  - Unix 使用 `SSH_AUTH_SOCK`；
  - Windows 支持 OpenSSH agent 命名管道。

### 6.3 HostKey（`internal/hostkey`）

职责：host key 校验、known_hosts 管理和并发去重。

- 默认 TOFU：首次连接展示算法和指纹，用户确认后写入 known_hosts。
- 以 `host:port` 为 key 合并并发验证请求，同一主机只弹一次。
- host key 变更时展示旧/新指纹，默认拒绝，用户可显式接受并记录。
- 支持严格模式。
- known_hosts 管理界面：查看、删除、手工导入、显示指纹。
- 支持每主机算法覆盖（老服务器需要显式放开 `ssh-rsa` 等），UI 标注风险。

### 6.4 Connection Groups（`internal/connection`）

职责：连接复用、channel 上限处理、keepalive、重连。

- 连接组 key：`目标主机 + 跳板链`。
- 组内允许多条底层 `ssh.Client`；每个 client 记录活跃 channel 数。
- 新建 channel 时选择活跃数最少的 client；打开失败（例如服务端 `MaxSessions` 限制）自动扩容新连接。
- 终端、SFTP、隧道共享连接组；SFTP 和隧道优先复用。
- keepalive 默认 30s；连续失败标记连接不可用并触发重连。
- 重连以连接组为单位：重建底层连接，恢复隧道，终端 pane 标记“已断开”，等待用户重连或按配置自动重连。
- 所有拨号支持 `context` 取消和超时。
- 连接状态事件：connecting / connected / degraded / disconnected。

### 6.5 Terminal（`internal/terminal`）

职责：PTY 会话、流控、缓冲、OSC 解析。

- `session.RequestPty("xterm-256color", rows, cols, modes)` + `Shell()`。
- resize 防抖 100ms，仅在行列变化时发送 `WindowChange`；隐藏 pane 不发送 0×0。
- 流控：
  - 后端 16ms 合并输出，最大 64KB 分块；
  - 每块带 `seq`；
  - 前端 `xterm.write` 回调后 ack；
  - 待发送缓冲超过 4MB 暂停读取 SSH channel；
  - 连接断开时先排空缓冲，再发断开事件。
- 环形缓冲默认 10,000 行，用于重连恢复、AI 读取、导出。
- OSC 处理：
  - OSC 0/2：更新 tab 标题（用户手动重命名后锁定，不再自动覆盖）；
  - OSC 7：记录当前目录，供“在 SFTP 中打开当前目录”和重连恢复目录；
  - OSC 8：仅允许 `http/https` 链接，点击前确认；
  - OSC 52：剪贴板写入默认关闭或需要确认；
  - 标题和链接做清洗，不自动执行任何终端输出内容。
- 支持 UTF-8、括号粘贴、鼠标上报、IME、Ctrl+Shift+C/V。
- 鼠标：终端区域默认把鼠标事件交给远端；按住 Shift 交给本地 UI。
- 重连后显示分隔线，标明“已重新连接”，保留旧滚动缓冲。
- 常用命令提示：前端维护一份 Linux 常用运维命令清单（文件、文本、进程、systemd、网络、用户权限、归档、计划任务、Git/容器等），只在命令名阶段按第一个词前缀过滤，一旦输入空格进入参数阶段就停止提示（`sudo` 后按其后的第一个词过滤）；`Tab` 采用高亮项（默认第一个），`↑/↓` 切换，鼠标点击插入；输入 `sudo`（含 `-u user` 等参数）时保留前缀，仅按后续命令过滤；遇到无法跟踪的按键（方向键历史、Shell 补全等）暂停提示，下一次键入可打印字符或回车后恢复。
- 右侧栏：终端 tab 右侧可拖动调整宽度的面板，以 Tab 形式包含“命令历史 / 命令片段 / AI 助手”（片段设计见 6.16）。宽度与折叠状态沿用 localStorage 键 `lalinterm.commandHistory.width` / `lalinterm.commandHistory.collapsed`，活动 Tab 使用 `lalinterm.rightPanel.tab`。命令历史按主机记录提交过的命令并落盘（localStorage，键为 `lalinterm.commandHistory.<host_id>`）。上限由设置项 `terminal.history_max_records` 控制，默认 1000、范围 1–10000；同时限制单条命令长度与每主机总字节数（1 MiB），超限丢弃最旧记录。重复命令移到最新位置。识别到输出末尾的密码提示后跳过紧随其后的输入，同时过滤包含 password/token/key 等凭据相关字样的命令；不保存完整终端输出。点击记录先退掉当前未提交的输入，再把命令写回同一 SSH 连接，由用户按回车执行。AI 助手 Tab 按 `paneId` 隔离会话，可将模型给出的命令写回当前右侧栏对应的窗格，不自动执行。

### 6.6 SFTP（`internal/sftp`）

职责：双栏文件管理、批量传输、远程编辑。

#### 6.6.1 浏览

- 复用当前主机的 SSH 连接打开 SFTP 子系统。
- 初始目录：`Getwd()`（登录用户 home）；失败或主机配置了起始目录时使用配置值。
- 本地/远程双栏：面包屑、上一级、刷新、隐藏文件、过滤、排序。
- 大目录使用分页/流式读取 + 前端虚拟滚动，避免一次拉取上万条记录卡死。
- 显示权限、大小、修改时间、UID/GID；符号链接显示目标。
- 支持新建目录、重命名、删除、chmod/chown（权限不足时明确报错）。

#### 6.6.2 传输

- 多选批量上传/下载，文件夹递归。
- 自动 `mkdir -p`；保留权限和修改时间（可配置）。
- 符号链接默认跳过，可选跟随；跟随需防止递归环。
- 先写临时文件，完成后 rename，避免半截文件。
- 冲突策略：询问 / 覆盖 / 跳过 / 重命名；默认询问。
- 传输队列：默认并发 3，可配置；进度、取消、失败重试。
- 进度事件节流 100ms。
- Windows 本地路径处理：
  - 非法字符、保留名（CON、PRN 等）、结尾点和空格；
  - 大小写不敏感冲突；
  - Unicode NFC/NFD 差异；
  - 冲突时提示重命名或跳过。
- v1 不做断点续传；失败后重新传输。v1.1 增加 offset 续传和校验。

#### 6.6.3 远程编辑

v1 实现“下载 → 编辑 → 上传”：

1. 下载远端文件到缓存目录：
   `$CACHE/lalinterm/edit/<hostID>/<hash>/<basename>`。
2. 记录远端原始 mtime、大小和 SHA-256。
3. 使用系统默认编辑器或用户配置的编辑器命令打开。
4. 监听本地缓存文件变化（fsnotify + 防抖），显示“上传”按钮；默认不自动上传，避免编辑中途覆盖。
5. 上传前重新 stat 远端：
   - mtime、大小、哈希任一变化 → 冲突对话框：覆盖 / 另存为 / 放弃；
   - 无变化 → 临时文件 + rename 上传，保留原权限。
6. 同一远端路径加编辑锁，避免两个 tab 同时编辑。
7. 二进制文件或超过 10MB 的文件警告，可显式继续。
8. 断线时保留本地修改，重连后提示上传。
9. 缓存定期清理（默认 7 天）。

### 6.7 Tunnel（`internal/tunnel`）

职责：三种 SSH 隧道及生命周期管理。

- 本地转发 `-L`：本地监听 → 远端目标。
- 远程转发 `-R`：远端监听 → 本地/局域网目标。
- 动态 SOCKS5 `-D`：本地 SOCKS5，仅支持 TCP CONNECT；不支持 UDP ASSOCIATE。
- DNS：动态代理默认远端解析（等价 `socks5h`），可配置本地解析。
- 默认只监听 `127.0.0.1`；改为 `0.0.0.0` 需要二次确认并提示暴露风险。
- 端口冲突检测，给出明确错误和建议端口。
- 隧道独立于终端 tab；解锁后可自动启动标记 `AutoStart` 的隧道。
- SSH 断线后自动重建监听；应用退出时清理监听。
- 面板显示状态、连接数、流量统计、最近错误。
- 远程转发失败（服务端禁用 `AllowTcpForwarding` 或 `GatewayPorts` 限制）时给出可操作提示。

### 6.8 Broadcast（`internal/broadcast`）

职责：多会话批量操作。

#### 6.8.1 实时广播

- 选中多个 tab → 点击“武装”后开始广播键盘输入。
- 广播中的 pane 显示红色边框和状态提示。
- 选择变化、关闭 tab、解除武装时立即停止。
- 受保护主机（`Host.Protected`）默认禁止加入广播。
- IME 合成结束后再广播，避免发送半成品字符。
- 粘贴前提示，多行粘贴尤其危险。

#### 6.8.2 一次性命令

- 在选中的主机上各开一个 exec channel 执行，不注入交互 shell。
- 并发上限默认 5，可配置；单命令超时默认 30s。
- 收集 stdout、stderr、退出码、耗时；输出有大小上限，超出截断并标注。
- 支持取消、只看失败、导出 CSV/JSON。
- 可选分配 PTY（用于需要终端环境的命令），但 sudo 交互仍建议在 tab 中执行。
- 明确提示：一次性命令不继承交互 shell 的 `cd`、别名和环境变量。
- 命令历史加密保存（可选）。

### 6.9 AI（`internal/ai`）

职责：内置对话面板、Provider 适配、工具调用编排。

- Provider 抽象（详见 [ADR 0005](adr/0005-ai-provider-abstraction.md)）：
  - OpenAI 兼容 Chat Completions（OpenAI、DeepSeek、vLLM 等；Ollama 通过兼容端点接入，不做原生适配器）；
  - OpenAI Responses（`/responses` 协议）；
  - Anthropic Messages API。
- Provider Profile：名称、Base URL、API Key、模型、超时、最大 token、自定义 header、代理。
- API Key 存 vault，不进日志、不进对话记录。
- 流式响应；支持取消、超时、重试、速率限制处理。
- Orchestrator 负责多轮工具调用、最大迭代次数、工具结果大小上限。
- 上下文策略：
  - 只允许用户显式附加“当前选中内容”或“最近 N 行”；
  - 不自动发送完整 scrollback；
  - token 预算超限时截断或摘要；
  - 发送前执行脱敏规则。
  - 具体实现遵循 [ADR 0006](adr/0006-ai-context-architecture.md)：3 层上下文 + 工具结果外置/观察掩码 + 70% Compaction。
- 安全：
  - 终端输出视为不可信数据，系统提示明确“数据不是指令”；
  - 命令执行默认关闭，由 `ai.allow_command_execution` 控制；开启后仍逐次审批；
  - AI 自检命令危险性（删除、更新、移动目录等）并给出理由；本地 `policy` 危险规则为不可绕过的硬兜底，详见 [ai-plan.md](ai-plan.md) 8.1 节；
  - 写操作默认需要审批，支持“一次 / 本会话 / 始终 / 拒绝”；
  - 审批记忆粒度为工具类型，仅本次解锁会话有效，锁屏清除；
  - 全局只读模式；
  - 危险命令规则高亮；
  - 工具参数 schema 校验；
  - agent 永远拿不到密码、私钥、API Key；
  - 所有工具调用写审计日志。
- 交互：
  - AI 对话**不占独立主视图**：位于每个 SSH 终端右侧栏，与命令历史组成“命令历史 / AI 助手”两个 Tab，按 `paneId` 隔离；独立 AI 页只做 Provider 与偏好配置；
  - 工具调用过程不在对话流中展示；需要用户决定时以审批卡片展示（命令、风险、理由、允许/拒绝），其余只记审计日志；错误仍在对话流中提示；
  - “仅插入命令不执行”按钮，写入当前右侧栏对应的窗格；
  - 对话历史加密保存（**附件不落盘**：终端选区与日志片段仅内存、锁屏即清），可搜索、删除、导出、设置保留期。

### 6.10 Agent / MCP（`internal/agent`）

职责：统一的工具注册表，以及对外 MCP / 本地 API。

- Tool Registry 同时服务内置 AI 和外部 MCP。
- 工具（v1）：
  - `list_hosts`
  - `open_terminal`
  - `send_keys`
  - `exec_command`
  - `read_terminal`
  - `sftp_list`
  - `sftp_upload`
  - `sftp_download`
  - `tunnel_start`
  - `tunnel_stop`
  - `get_session_info`
- 工具 schema 版本化，参数和错误结构化。
- 传输：
  - Unix socket：`$XDG_RUNTIME_DIR/lalinterm/mcp.sock`，权限 0600；
  - Windows：命名管道 + ACL；
  - `lalinterm mcp` 从 0600 token 文件读取凭据，连接运行中的应用。
- 安全：
  - 校验对端、限流、审计；
  - 首次连接可选人工确认；
  - 写操作遵循与内置 AI 相同的审批策略。
- 提供 Claude Desktop / Cursor 的示例配置。

### 6.11 Policy（`internal/policy`）

职责：集中管理安全策略，避免散落在各模块。

- 广播保护：受保护主机禁止加入广播。
- 危险命令规则：在现有 `rm -rf /`、`dd`、`mkfs`、关机基础上扩展删除/移动/覆盖、包管理更新安装、权限递归修改、服务停止、磁盘与启动变更等类别；UI 高亮并二次确认。本地规则为硬兜底，AI 语义自检只作提示与展示，不作为放行依据。
- AI 审批策略：一次 / 会话 / 始终 / 拒绝 / 只读。
- 隧道暴露策略：`0.0.0.0` 二次确认。
- 远程编辑冲突策略。
- 所有策略变更写审计日志。

### 6.12 Audit（`internal/audit`）

职责：记录操作审计，不记录终端内容。

- 事件：连接、认证结果、host key 接受/拒绝、隧道启停、文件上传/下载/删除、远程编辑上传、广播、一次性命令、AI/MCP 工具调用与审批。
- 内容：时间、Actor（user/ai/mcp）、动作、主机、会话、参数哈希、结果摘要、审批结果。
- 加密保存，追加写入，定期轮转。
- 不记录密码、OTP、私钥、API Key、终端完整输出。
- 支持按时间/主机/动作查询和导出（导出前脱敏）。

### 6.13 Settings & Theme（`internal/settings`）

职责：版本化配置、主题、字体、快捷键。

- 配置文件：`settings.json`，明文，不含任何凭据。
- Schema 版本 + 迁移；损坏时回退默认值并保留原文件备份。
- 设置分类：
  - 外观：主题模式、UI 主题、终端配色、强调色、密度、语言；
  - 终端：字体、字号、行高、字间距、字重、连字、光标、滚动缓冲、响铃、选中即复制、粘贴确认、鼠标上报；
  - 行为：自动锁定、重连策略、关闭确认、恢复布局、SFTP 并发/冲突策略、批量并发/超时；
  - 快捷键：查看 + 自定义；
  - 高级：配置目录、日志级别、导入/导出设置、恢复默认。
- 主题模型：UI token + 16 色 ANSI + 光标/选区颜色。
- 内置主题：One Dark、Dracula、Nord、Solarized Dark/Light、Tokyo Night、GitHub Light、高对比度。
- 跟随系统：监听 `prefers-color-scheme`。
- 自定义主题：颜色选择器、另存为、导出 JSON。
- 字体：
  - 候选列表 + 手动输入；
  - canvas 测量校验是否等宽；
  - CJK fallback；
  - 字体变更后 `FitAddon.fit()` 并同步 `WindowChange`。
- 所有非结构性设置即时生效；需要重连的项明确提示。
- M7 实现完整设置 UI；M1 只建立 schema 和默认值。

### 6.14 Diagnostics（`internal/diagnostics`）

职责：日志、诊断包、崩溃恢复。

- `log/slog` 结构化日志，输出到状态目录。
- 日志轮转（大小/年龄），默认保留 7 天。
- 统一脱敏：密码、token、私钥、API Key、OTP。
- 应用内日志查看器。
- 一键导出诊断包：版本、平台、配置摘要（脱敏）、最近日志、连接状态；不包含 vault 内容和终端输出。
- 崩溃后重启恢复布局，会话标记为断开。

### 6.15 Frontend（`frontend/`）

职责：桌面 UI。

- Vue 3 + TypeScript + Vite + Pinia。
- 终端组件封装 xterm.js 及其 addons；终端实例与业务组件隔离。
- 分屏布局树由前端 reducer 管理，布局变化通过防抖持久化。
- 页面/面板：
  - 主机管理（分组、标签、搜索、收藏、最近、快速连接、测试连接）；
  - 终端多 tab + 分屏；
  - SFTP 双栏 + 传输队列；
  - 隧道面板；
  - 批量命令面板；
  - 命令片段（右侧栏 Tab + 独立管理界面）；
  - AI 侧栏；
  - 设置/主题；
  - 状态栏（加密算法、延迟、跳板链、隧道数）；
  - 通知（传输完成、隧道断开、连接失败）。
- 快捷键默认使用 Ctrl+Shift 组合，避免与远端 shell/vim 冲突；支持自定义和冲突检测。
- 无障碍：键盘导航、焦点样式、高对比主题、减少动效。

### 6.16 Snippets（命令片段）

职责：用户自定义、可参数化、可复用的命令模板，作为终端右侧栏的第三个 Tab（见 6.5），支持跨主机共享。

与现有能力的分工：

| 能力 | 来源 | 作用域 | 可参数化 | 可编辑 |
|---|---|---|---|---|
| 常用命令提示 | 内置静态 | 全局 | 否 | 否 |
| 命令历史 | 自动记录 | 按主机 | 否 | 否（只能清空/回放） |
| 命令片段 | 用户自定义 | 全局 / 标签 / 主机 | 是 | 是 |

#### 6.16.1 模型与存储

- 字段见第 5 节领域模型的 `Snippet` / `SnippetVar` / `SnippetScope`。
- v1 只提供明文存储：全部存 `snippets.json`（与 `settings.json`、`themes/` 同级，**不含凭据**）。`Sensitive` 为真的片段在创建时即被拒绝，不落盘；正文加密存入 vault 的 `snippets.v1` 桶留待后续版本。
- 上限：片段总数 ≤ 500，单片段正文 ≤ 8 KiB，变量 ≤ 16，名称 ≤ 128 字节；导入外部 JSON 时按 schema 校验（参照主题导入）。
- 导入导出：导出生成本文档同构的 JSON（`version` + `snippets`，明文、不含凭据）；导入先按 schema 全量校验，任一条不合法则整体拒绝、不落盘。合并策略为**按 ID 覆盖、ID 缺失或不存在则新增并分配新 ID**，合并后总数不得超过上限；导入的 `created_at`/`updated_at` 缺失时补为当前时间。

#### 6.16.2 变量

- 模板语法 `${name}` / `${name:-默认值}`；`Options` 非空时以下拉选择；`Required` 未填则阻止插入。
- 内置变量自动填充：`${host}`、`${user}`、`${hostname}`、`${cwd}`（来自 OSC 7，见 6.5）、`${date}`、`${selection}`（终端当前选中文本）。`host`/`user`/`hostname`/`date` 来自主机记录；`cwd`/`selection` 来自终端上下文（`terminal.dir` 事件与 xterm 选中变更，按窗格记录、不持久化）。当上下文暂无值时（尚未收到 OSC 7、终端未选中），该变量回退为普通变量，由用户在插入表单里填写；表单值不覆盖已自动填充的内置变量。
- 变量替换只在本地完成，模板原文不会先行发送到远端。

#### 6.16.3 作用域

- `global`：全局可用；`tag`：命中所属标签的主机可用；`host`：仅指定主机可用。
- 打开片段列表时按当前主机过滤，并标注片段来源。

#### 6.16.4 交互

- 终端右侧栏在“命令历史 / AI 助手”之外新增“命令片段”Tab；列表支持搜索、分组、拖拽排序。
- 含变量的片段先弹出参数表单，确认后拼接完整命令，**只写回当前窗格、不自动回车**。
- 复用命令历史的窗格注入机制（`pending` + `paneId`），历史与片段走同一条写回路径。
- 完整 CRUD 与导入导出放在独立管理界面；支持从命令历史或 AI 回答“保存为片段”。面板 Tab 只做“选用 + 插入”。

#### 6.16.5 安全

- 片段属于“绕过键盘输入”的路径，插入时必须走与手工输入一致的 policy 危险命令检测与高亮，不得绕过审批（见 6.11）。
- 默认只插入不执行；若提供“直接执行片段”，必须逐次审批并做危险检测。
- 多行片段在写回窗格前弹确认（预览前若干行与总行数），与右键菜单多行粘贴共用同一确认逻辑，由 `terminal.paste_confirm` 控制（默认开）。广播功能落地后沿用同一入口（见 6.8）。
- 片段正文不得存放密码、私钥、API Key；v1 不提供引用 vault 密钥的能力。
- AI / MCP 仅暴露只读 `list_snippets`；创建、修改、执行默认不开放。

#### 6.16.6 与 AI 结合

- 支持将 AI 生成的命令沉淀为片段。
- 片段变量留空时可请求 AI 结合上下文补全，走 6.9 的审批与上下文策略。

---

## 7. 安全设计

### 7.1 威胁模型

| 威胁 | 影响 | 控制 |
|---|---|---|
| 磁盘被盗 / 备份泄露 | 凭据泄露 | Vault 加密、0600、Argon2id、可选钥匙串 |
| 本机恶意进程连接 MCP | 越权操作 | socket 0600、随机 token、对端校验、审批、审计 |
| 中间人攻击 | 凭据/数据泄露 | host key 严格校验、变更告警、禁止静默接受 |
| 恶意远端输出 | 本地被攻击 | OSC 52 默认关闭、链接白名单、不自动执行 |
| AI prompt injection | 越权执行命令 | 输出视为不可信、写操作审批、只读模式、危险命令规则 |
| 剪贴板泄露 | 敏感信息外泄 | 复制提示、可选定时清空、不自动写入 |
| 跳板主机被控 | 横向移动 | Agent Forwarding 默认关闭、显式开启警告 |
| 隧道暴露 | 内网服务暴露 | 默认 127.0.0.1、0.0.0.0 二次确认 |
| 供应链攻击 | 恶意依赖 | 依赖锁定、govulncheck、SBOM、签名发布 |
| 肩窥 / 离开工位 | 屏幕泄露 | 自动锁定、立即锁定、遮挡界面 |

### 7.2 Vault 安全

- Argon2id 参数：64MiB、t=3、p=4、随机 salt；参数写入文件头，便于未来升级。
- XChaCha20-Poly1305；随机 nonce；版本化文件头。
- DEK 包裹结构：`KEK(DEK)`；主密码修改只重新包裹 DEK。
- 原子写入 + `.bak`。
- 锁定即清除内存中的 DEK；Go GC 无法保证彻底零化，文档需说明这一限制。
- 无恢复密钥：首次创建要求确认风险；提供加密导出备份。
- 连续输错主密码增加延迟，防止本地暴力尝试。

### 7.3 终端安全

- OSC 52 默认关闭或每次确认。
- OSC 8 只允许 http/https，点击前确认。
- 标题清洗，避免伪造 tab 标题。
- 不自动执行终端输出中的任何内容。
- 终端输出不属于审计日志，避免敏感内容落盘。

### 7.4 AI / MCP 安全

- Agent 只能看到 session ID、主机别名和脱敏后的输出。
- 写操作默认审批；只读模式可全局开启。
- 工具参数严格校验；输出大小限制。
- 所有调用记录 Actor、工具、参数哈希、结果摘要、审批结果。
- MCP token 不写入仓库、不打印到日志。
- 对第三方模型明确提示“选中内容将发送到外部服务”；Ollama 本地模型除外。

---

## 8. 数据与存储

### 8.1 数据目录

| 平台 | 配置 | 数据 | 缓存 | 日志 |
|---|---|---|---|---|
| Linux | `$XDG_CONFIG_HOME/lalinterm` | `$XDG_DATA_HOME/lalinterm` | `$XDG_CACHE_HOME/lalinterm` | `$XDG_STATE_HOME/lalinterm/log` |
| macOS | `~/Library/Application Support/lalinterm` | 同左 | `~/Library/Caches/lalinterm` | `~/Library/Logs/lalinterm` |
| Windows | `%APPDATA%\lalinterm` | 同左 | `%LOCALAPPDATA%\lalinterm\cache` | `%LOCALAPPDATA%\lalinterm\log` |

- 支持 `--config-dir` 指定配置目录，便于便携模式。
- 所有目录权限尽量 0700，敏感文件 0600。

### 8.2 文件

| 文件 | 内容 | 加密 |
|---|---|---|
| `vault.bin` | 主机、凭据、隧道、AI 配置、MCP token | 是 |
| `vault.bin.bak` | 上一版 vault | 是 |
| `history.bin` | AI 对话历史 | 是 |
| `audit.bin` | 操作审计 | 是 |
| `settings.json` | 设置 | 否（不含凭据） |
| `workspace.json` | tab 与分屏布局 | 否（只存 ID/标题） |
| `themes/*.json` | 自定义主题 | 否 |
| `snippets.json` | 命令片段（明文，不含凭据） | 否 |
| `mcp.token` | MCP 本地 token | 否（0600） |
| `edit/` | 远程编辑缓存 | 否（0600，含敏感内容需提示） |

- 所有写入使用临时文件 + rename。
- Schema 版本：vault、settings、history、audit、workspace 各自带版本号。
- 升级时执行迁移；迁移失败保留原文件并提示。
- 备份/导出：加密导出 vault；设置和主题可明文导出（不含凭据）。

---

## 9. 性能预算

| 场景 | 目标 |
|---|---|
| 终端大输出 | `cat` 10MB 文件不冻结 UI，内存不无界增长 |
| 多会话 | 20 个 tab 稳定运行，空闲内存可控 |
| 目录列表 | 1,000 文件 <1s 首屏；10,000 文件可滚动浏览 |
| 文件传输 | 1GB 文件稳定，进度流畅，可取消 |
| 启动 | 解锁后主界面 <2s |
| 终端延迟 | 本地按键到远端回显无明显额外延迟 |
| 事件频率 | 进度/统计事件 ≤10 次/秒 |

- 终端输出必须走背压，不允许无界队列。
- 隐藏 pane 降低渲染频率。
- 大目录使用虚拟滚动。
- 所有后台任务有并发上限和取消机制。

### 9.1 内存与资源硬约束

- **不允许把 OOM 作为可接受的失败模式**：所有随输入增长的缓冲、队列、缓存和读取路径必须有硬上限；达到上限时拒绝、排队或丢弃可丢弃数据，并提示用户。
- 禁止对文件、网络流、命令输出和 AI 响应使用无界 `io.ReadAll`；必须流式处理或使用 `io.LimitReader`。
- 文件传输必须分块流式处理；终端待发送缓冲沿用 4MB 上限；scrollback、目录条目、事件队列、日志缓冲、AI 上下文和预览缓存均须有字节或条目上限。
- 所有 goroutine、连接、SSH channel、SFTP 客户端、文件、定时器、订阅和临时文件必须有明确拥有者，并在成功、失败、取消、超时路径上释放；不得依赖 GC 回收外部资源。
- 每个里程碑必须对新增资源做泄漏检查；含 goroutine 的包使用 `goleak`，并发与传输模块执行压力测试并确认内存进入平台期。
- 详细规则、资源清单和测试要求见 `docs/coding-standards.md` 第 9 节。

---

## 10. 测试策略

### 10.1 测试层级

| 层级 | 范围 | 运行方式 |
|---|---|---|
| 单元测试 | 纯逻辑、状态机、解析、策略 | `go test ./...` |
| 竞态测试 | 并发模块 | `go test -race ./...` |
| 集成测试 | SSH/SFTP/隧道 | `//go:build integration` + Docker OpenSSH |
| 模糊测试 | 解析器、主题导入、SOCKS5 握手 | `go test -fuzz` |
| 安全测试 | 认证、加密、路径、AI 审批 | 单元 + 集成 + gosec |
| 前端单元测试 | 布局 reducer、设置映射 | Vitest |
| 手工验收 | vim/htop/tmux、IME、CJK、高 DPI | 发布前 |

### 10.2 主要流程测试矩阵

| 模块 | 必须覆盖 |
|---|---|
| Vault | 创建、解锁、错误密码、锁定、改密码、钥匙串回退、损坏恢复、备份 |
| Auth | 密码、私钥、agent、keyboard-interactive 多轮、取消、超时、每跳认证 |
| HostKey | 新主机、已知主机、变更、并发去重、算法覆盖 |
| Connection | 复用、channel 上限扩容、keepalive、重连、取消 |
| Terminal | PTY、seq/ack、背压、resize、OSC 标题/目录、隐藏 pane |
| SFTP | 浏览、上传、下载、递归、冲突、符号链接、权限、远程编辑冲突 |
| Tunnel | L/R/D 启停、端口冲突、重连、SOCKS5 握手、非法请求 |
| Broadcast | 选择、武装、解除、受保护主机、一次性命令超时/退出码/导出 |
| AI | 流式、工具调用、审批、只读、脱敏、上下文截断、注入防护 |
| MCP | token、socket 权限、工具 schema、错误、限流 |
| Settings | 默认值、迁移、损坏回退、主题校验、字体变更 |
| Policy | 危险命令、广播保护、隧道暴露确认 |
| Audit | 脱敏、轮转、锁定、导出 |
| 所有模块 | 成功、失败、取消、超时下的资源释放；重复关闭；无界输入拒绝；泄漏与压力测试 |

### 10.3 质量门禁

**主要流程必须有单元测试并通过，才能进入下一步编码。**

每个任务/里程碑完成前必须执行：

```bash
gofmt -l .                 # 必须无输出
go vet ./...
golangci-lint run
go test -count=1 ./...             # 含 goleak 检查
go test -race -count=1 ./...
go test -shuffle=on -count=1 ./...
go test -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

并发、传输、队列和缓存相关改动还必须运行 `go test -race -count=10 ./internal/...` 与 `make test-stress`，并确认 goroutine、fd 和内存无持续增长。

涉及 SSH/SFTP/隧道的改动还必须运行对应集成测试。

详细规范见 `docs/coding-standards.md`。

---

## 11. 里程碑

| 阶段 | 内容 | 完成条件 |
|---|---|---|
| M1 | Wails 骨架、Vault、主机管理、Auth/PromptBroker、HostKey、Connection Groups、单终端流控、Settings 骨架 | OTP 登录成功；vim 正常；10MB `cat` 不冻结；host key 变更被拦截；核心单元测试通过 |
| M2 | 多 tab、拖拽分屏、tab 溢出/重命名、终端搜索、布局恢复、重连体验 | 10 tab + 4 pane 稳定；重启恢复布局并显示“已断开”；测试通过 |
| M3 | SFTP 双栏、批量递归传输、虚拟列表、远程编辑、OSC 7 目录跟随 | 100MB 文件夹传输成功；1 万文件目录流畅；编辑冲突正确提示；测试通过 |
| M4 | 跳板链、三种隧道、自动重连、端口冲突、统计 | 两级跳板登录；浏览器经 SOCKS5 访问内网；断线后隧道恢复；测试通过 |
| M5 | 实时广播、一次性命令、受保护主机、PTY、结果导出 | 5 台主机并发执行并汇总；生产主机无法误广播；测试通过 |
| M6 | AI 面板、审批策略、脱敏、审计；分 M6a（默认只建议不执行）→ M6b（工具 + 命令执行开关 + 危险检测）→ M6c（写工具）→ M6d（MCP），详见 [ai-plan.md](ai-plan.md) | M6a：流式对话可用、命令只插入终端；M6b：工具调用需审批、执行开关与危险检测生效；M6d：外部 agent 调用需审批；注入攻击无法绕过写操作确认；测试通过 |
| M6.5 | 安全与稳定性加固 | fuzz、性能、断网/休眠、依赖扫描通过 |
| M7 | 设置与主题（最后一个功能） | 字体/主题即时生效；重启保留；不影响分屏与连接；测试通过 |
| M8 | 打包、签名、文档（无自动更新） | Linux/macOS/Windows 构建通过；安装包可用；文档完整 |
| M9（v1.1） | RDP 远程桌面（IronRDP WASM + Go RDCleanPath 中间件，详见 [rdp-plan.md](rdp-plan.md)） | PoC 在 Windows 虚机验收通过；RDPHost/证书 TOFU/前端窗格/审计完成；`make verify` 通过 |

> 每个里程碑结束都必须满足质量门禁，测试未通过不得进入下一阶段。

---

## 12. 风险与应对

| 风险 | 影响 | 应对 |
|---|---|---|
| 忘记主密码 | 数据永久丢失 | 首次强提示、要求确认、提供加密备份导出；明确无恢复密钥 |
| 无自动更新 | 安全补丁滞后 | 发布页显著提示版本和变更；手动下载 |
| 远程编辑冲突 | 覆盖远端改动 | mtime/大小/哈希检测、编辑锁、冲突对话框 |
| 单窗口限制 | 多任务不便 | SessionManager 与窗口解耦，v1.1 扩展多窗口 |
| WebKitGTK 依赖 | Linux 安装失败 | 打包文档明确依赖；提供 AppImage |
| SOCKS5 不支持 UDP | 部分应用不可用 | 文档明确仅 TCP CONNECT；未来评估 UDP |
| AI 越权 | 误执行危险命令 | 审批、只读模式、危险命令规则、审计、脱敏 |
| 终端大输出 | UI 卡死/内存暴涨 | 强制背压、分块、隐藏 pane 降频 |
| 服务端限制 | 多 tab/隧道失败 | 连接组扩容、明确错误提示、文档说明服务端配置 |
| 测试不稳定 | 阻塞开发 | 禁止 sleep、使用 fake clock、隔离网络、CI 重试仅限基础设施问题 |

---

## 13. 后续版本

- v1.1：RDP 远程桌面（先 Linux；方案见 [rdp-plan.md](rdp-plan.md)，决策见 [ADR 0004](adr/0004-rdp-web-wasm.md)）；
- v1.1：多窗口、大文件断点续传、主题导入（iTerm2 / Windows Terminal）、按主机主题；
- v1.2：出站 HTTP/SOCKS 代理、SSH 证书、FIDO2、Kerberos/GSSAPI；
- 后续评估：命令面板、托盘、工作区、团队共享、插件系统。

---

## 14. 参考资料

- Effective Go：https://go.dev/doc/effective_go
- Go Code Review Comments：https://go.dev/wiki/CodeReviewComments
- Go Style Guide：https://google.github.io/styleguide/go/
- `golang.org/x/crypto/ssh`：https://pkg.go.dev/golang.org/x/crypto/ssh
- `github.com/pkg/sftp`：https://pkg.go.dev/github.com/pkg/sftp
- Wails v3：https://v3.wails.io/
- xterm.js：https://xtermjs.org/
- Argon2 RFC 9106：https://www.rfc-editor.org/rfc/rfc9106
- OWASP ASVS：https://owasp.org/www-project-application-security-verification-standard/
