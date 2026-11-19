# Lalinterm Go 代码规约

> 版本：v1.1  
> 状态：生效  
> 日期：2026-11-19  
> 适用范围：`cmd/`、`internal/` 及所有 Go 测试代码

本文档定义 Lalinterm 的 Go 编码规范、质量门禁和测试要求。文中使用 RFC 2119 的关键词：

- **MUST / MUST NOT**：强制要求，CI 或代码评审必须阻断；
- **SHOULD / SHOULD NOT**：默认遵守，偏离时需在 PR 中说明理由；
- **MAY**：可选。

> **核心要求：所有主要流程必须有单元测试，并且测试通过后才能进行下一步编码。**  
> **资源要求：所有资源必须可证明安全释放，所有缓冲必须有界；不允许因实现缺陷导致 OOM 或泄漏。**  
> 任何新功能、重构或缺陷修复，未完成对应测试并通过质量门禁，不得进入下一阶段。

---

## 1. 工具链与版本

| 项目 | 要求 |
|---|---|
| Go | 1.27.x，以 `go.mod` 为准；升级需单独评审 |
| 格式化 | `gofmt`（MUST）、`goimports`（MUST） |
| 静态检查 | `go vet`（MUST）、`golangci-lint`（MUST） |
| 漏洞扫描 | `govulncheck`（MUST，CI 执行） |
| 测试 | 标准库 `testing`；允许 `testify` 做断言 |
| 前端 | Node 24.x、TypeScript strict、ESLint、Prettier、Vitest |
| 构建 | Wails v3.1.0 CLI `wails3`（Linux 默认 GTK4）、Taskfile、Makefile、GitHub Actions |

- 工具版本必须固定并写入 CI 配置或 `tools.go`，禁止依赖开发者本地最新版。
- 新增依赖 MUST 说明用途、许可证和维护状态；优先标准库。
- 禁止提交 `replace` 指向本地路径的 `go.mod`。
- Linux 构建 MUST 使用 `wails3 build`（默认 GTK4 + WebKitGTK 6.0）；`wails3` 的 Taskfile 会再次调用 `wails3`，因此 `~/go/bin` MUST 位于 `PATH`。仅当目标环境只有 GTK3 + WebKitGTK 4.1 时，才允许使用 `-tags gtk3` 回退，并须在 CI 中单独验证。

### 1.1 常用命令

```bash
make fmt          # gofmt + goimports
make lint         # go vet + golangci-lint
make test         # go test -count=1 ./...
make test-race    # go test -race -count=1 ./...
make cover        # 覆盖率报告
make verify       # fmt 检查 + lint + test + race + cover
make build        # 构建应用
make frontend     # 前端 lint + test + build
```

CI 必须执行 `make verify`；涉及 SSH/SFTP/隧道的改动还必须执行集成测试。

---

## 2. 目录与包组织

```text
cmd/lalinterm/           # 入口，只做参数解析和依赖装配
internal/vault/          # 加密存储
internal/auth/           # 认证与 PromptBroker
internal/hostkey/        # host key 与 known_hosts
internal/connection/     # 连接组、channel 管理
internal/terminal/       # PTY、流控、OSC
internal/sftp/           # 文件浏览、传输、远程编辑
internal/tunnel/         # 本地/远程/SOCKS5
internal/broadcast/      # 广播与批量执行
internal/ai/             # Provider、Orchestrator
internal/agent/          # 工具注册表、MCP、本地 API
internal/policy/         # 安全策略
internal/audit/          # 审计
internal/settings/       # 配置与主题
internal/diagnostics/    # 日志、诊断包
internal/app/            # 应用服务，Wails 绑定层
internal/testutil/       # 测试辅助（仅测试使用）
frontend/                # Vue 3 前端
docs/                    # 设计、规约、ADR
```

规则：

- MUST 使用 `internal/` 防止外部误引用；只有明确需要公开的包才放 `pkg/`，v1 暂不需要。
- MUST 按业务领域划分包，禁止 `util`、`common`、`helpers`、`misc` 这类无边界包。
- MUST 避免循环依赖；依赖方向为 `app → 领域模块 → 基础库`。
- SHOULD 让每个包只有一个明确职责，包名能说明“它提供什么”。
- MUST NOT 在包里放全局可变状态；依赖通过构造函数显式注入。
- `main` 包只负责解析参数、初始化、启动和关闭，不写业务逻辑。

---

## 3. 格式与导入

- MUST 通过 `gofmt`；CI 检查 `gofmt -l .` 无输出。
- MUST 使用 `goimports` 管理导入分组：标准库、第三方、本项目。
- MUST NOT 使用点导入（`.`），测试中也不建议。
- 空白导入只允许用于副作用注册，并且必须写明原因。
- 每行长度没有硬性上限；SHOULD 控制在 120 字符以内，长签名可换行。
- MUST NOT 提交被注释掉的代码、调试输出、无 issue 的 TODO。
- TODO 格式：`// TODO(#123): 说明`；没有 issue 时必须写明负责人和原因。

---

## 4. 命名

- MUST 遵循 Go 习惯：`MixedCaps`，不使用下划线命名普通标识符。
- 常见缩写保持全大写：`ID`、`URL`、`HTTP`、`SSH`、`SFTP`、`API`、`JSON`、`TLS`、`TCP`、`UDP`、`UUID`。
- 包名 MUST 小写、简短、单数，避免与标准库冲突。
- MUST 避免口吃：`ssh.SSHClient` 应为 `ssh.Client`，`vault.VaultStore` 应为 `vault.Store`。
- 错误变量：`ErrXxx`；错误类型：`XxxError`。
- 接口优先使用 `-er` 后缀（`Reader`、`Dialer`），但不要为了后缀造词。
- 布尔字段避免 `Is` 前缀歧义；使用 `Enabled`、`Protected`、`Connected`。
- 测试函数：`TestSubject_Behavior_WhenCondition`，例如 `TestVault_Unlock_WrongPassword`。
- 导出标识符 MUST 有 doc comment，以标识符名开头。
- 注释语言：中文或英文均可，同一文件保持一致；标识符、错误码、日志字段使用英文。

---

## 5. 包与接口设计

- MUST 遵循“接受接口，返回具体类型”。
- SHOULD 在消费方定义接口，而不是在实现方定义大接口。
- 接口 SHOULD 保持小（1–3 个方法）；超过 5 个方法需说明理由。
- MUST NOT 为了测试而给每个结构体预先造接口；先写具体实现，确有替换需求再抽象。
- 构造函数命名 `NewX`；返回 `(*X, error)` 或 `*X`，不要返回接口。
- MUST NOT 在构造函数里启动不可取消的后台 goroutine；启动和关闭必须显式。
- 使用泛型时 MUST 能明显提升类型安全或减少重复；禁止为炫技引入复杂约束。
- `init()` 只允许用于注册等无副作用场景；业务初始化必须显式调用。

---

## 6. 错误处理

- MUST 返回错误，MUST NOT 在库代码中 `panic`。`panic` 只允许用于不可恢复的程序错误，且必须在顶层 recover 并记录。
- MUST 使用 `%w` 包装错误，保留错误链：

```go
if err != nil {
    return fmt.Errorf("open vault %q: %w", path, err)
}
```

- MUST 使用 `errors.Is` / `errors.As` 判断错误，禁止字符串匹配。
- 预期错误 MUST 定义 sentinel error 或类型：

```go
var ErrLocked = errors.New("vault is locked")

type AuthError struct {
    Host string
    Err  error
}
```

- 多个错误合并使用 `errors.Join`。
- MUST NOT 既记录日志又返回错误；在边界层统一记录一次。
- 错误信息 MUST 包含操作上下文，但 MUST NOT 包含密码、OTP、私钥、token、完整终端输出。
- Context 取消：返回包装后的 `ctx.Err()`，不要吞掉。
- 面向 UI 的错误 MUST 使用稳定错误码：

```go
type Error struct {
    Code    string         // 例如 ssh.auth_failed
    Op      string
    Message string         // 英文，供日志/诊断
    Err     error
    Details map[string]any // 脱敏后的结构化信息
}
```

- `Code` 一旦发布 MUST 保持稳定；UI 根据 Code 做本地化。
- 禁止把底层库的原始错误直接展示给用户；应转换为可操作的信息。

---

## 7. Context 与生命周期

- `context.Context` MUST 作为第一个参数，命名 `ctx`。
- MUST NOT 把 `context.Context` 存进结构体；需要时通过方法参数传入。
- 生产代码 MUST NOT 使用 `context.TODO()`；顶层入口使用 `context.Background()`。
- 所有网络拨号、认证、文件传输、AI 请求 MUST 支持取消和超时。
- 每个 goroutine MUST 有明确的拥有者和退出路径；禁止“发射后不管”。
- 推荐使用 `errgroup.Group` 管理一组任务；必须在函数返回前 `Wait`。
- 资源使用 `defer Close()`；需要检查关闭错误的场景显式处理。
- 后台服务 MUST 提供 `Start(ctx)` / `Close(ctx)` 或等价生命周期方法。
- 退出时 MUST 先停止接受新任务，再取消 context，最后等待 goroutine 退出。

---

## 8. 并发

- 共享状态优先用 `sync.Mutex` 保护；状态转移用 channel 表达所有权。
- MUST NOT 在持有锁时做网络 I/O、文件 I/O 或等待 channel。
- MUST NOT 复制包含 `sync.Mutex` 的结构体；使用指针传递。
- channel 由发送方关闭；接收方不得关闭。
- MUST 避免向已关闭 channel 发送；必要时使用 `sync.Once`。
- 计数器使用 `sync/atomic` 或锁，禁止无保护读写。
- 每个 SSH session/channel MUST 只有一个写入者；广播必须串行化写入，避免交错。
- 队列 MUST 有界；禁止无界 `chan` 或无界内存缓冲。
- 热路径 MUST 考虑背压，终端输出遵循 design.md 的 seq/ack 方案。
- 所有并发相关改动 MUST 通过 `go test -race`。
- 并发模块 MUST 按第 9 节检查 goroutine 退出、队列上限和泄漏；复杂模块 SHOULD 增加压力测试和 `goleak` 检查。

---

## 9. 内存与资源管理（强制）

> 目标：任何合法输入、异常输入和故障路径下，都不得因无界缓冲、资源泄漏或缺少背压导致 OOM。外部资源不得依赖 GC 回收，必须在成功、失败、取消、超时路径上可证明释放。

### 9.1 所有权与释放

- 每一份资源（goroutine、连接、文件、channel、定时器、订阅、临时文件、缓存）MUST 有唯一、明确的拥有者，并在创建它的地方完成释放。
- 资源获取成功后 MUST 立即 `defer` 释放；禁止把释放责任留给调用方却不写进接口契约。
- 释放顺序 MUST 与获取顺序相反；组合资源（如 `ssh.Client` → `ssh.Session` → PTY）MUST 按依赖顺序关闭。
- 可写资源的 `Close` MUST 检查错误并向上返回或记录，确保 flush/fsync 失败不被吞掉；只读且关闭错误无意义的场景 MAY 忽略，但 MUST 注释原因。
- `Close` MUST 幂等，重复关闭不得 panic；使用 `sync.Once` 或“置空 + 判空”实现。
- 部分获取失败时 MUST 释放此前已获取的全部资源（例如 dial 成功但认证失败、sftp 成功但 PTY 失败）。
- 临时文件、下载缓存、解压目录 MUST 在 `defer` 或 `t.Cleanup` 中删除；异常退出后残留的缓存 MUST 有启动清理策略。
- `context.CancelFunc`、`time.Timer`、`time.Ticker` MUST 在所有路径上调用 `Cancel` / `Stop`；循环中禁止使用 `time.After`。
- MUST NOT 在 `defer` 中执行业务逻辑、网络请求或可能长时间阻塞的操作；`defer` 只做释放和必要的收尾，需要组合错误时使用命名返回值 + `errors.Join`。

必须覆盖的资源清单：

| 资源 | 释放要求 |
|---|---|
| goroutine | 有退出条件，`Close` 时取消并等待（`WaitGroup`/`errgroup`） |
| `net.Conn` / `net.Listener` | 关闭后等待读写 goroutine 退出 |
| `ssh.Client` / `ssh.Session` / channel | 先关 session/channel，再关 client |
| `sftp.Client` | 关闭前完成或取消所有传输 |
| `os.File` / PTY fd | 关闭前停止轮询与读写 |
| `context.CancelFunc` | 每个分支都调用 |
| `time.Timer` / `Ticker` | `Stop`，必要时排空 |
| 事件订阅 / watcher | 取消订阅，避免回调持有对象 |
| 临时文件与缓存 | 删除或按容量淘汰 |
| 大块 `[]byte` | 不长期持有；归还池前重置，敏感数据先清零 |

### 9.2 禁止无界内存增长

以下规则适用于所有输入，包括本地文件、远端文件、终端输出、目录列表、事件、日志、AI 响应和粘贴内容：

- MUST NOT 对无界流使用 `io.ReadAll`；必须使用 `io.LimitReader`、分块读写或流式解析，并显式定义上限。
- 单次文件传输 MUST 分块流式处理（建议 32 KiB–1 MiB），禁止把整个文件读入内存。
- 远程编辑、预览、图片、diff、解压和粘贴 MUST 有字节上限；超过上限时拒绝并提示用户，不得静默截断关键数据。
- 终端输出 MUST 使用有界队列 + `seq`/`ack` 背压；scrollback MUST 有硬上限；隐藏 pane MUST 降频或暂停渲染。
- 目录列表 MUST 分页或虚拟滚动；单目录条目数 MUST 有上限，超过时提示用户而不是继续累积。
- 事件队列、日志缓冲、审计缓冲 MUST 有界；满了必须丢弃、合并或阻塞生产者，禁止无限增长。
- 缓存 MUST 同时限制条目数和总字节数，并使用 LRU/LFU 等淘汰策略；禁止只限制条目数。
- AI 请求/响应 MUST 限制 body 大小、流式消费并限制历史长度；工具输出进入上下文前 MUST 截断或摘要。
- 热点路径复用缓冲时 SHOULD 使用 `sync.Pool`，但 MUST 先重置；含 secrets 的缓冲 MUST 清零后再归还。
- 长时间存活的 map/slice MUST 在删除元素后考虑缩容或重建，避免只增不减。

### 9.3 并发上限与背压

- 会话、传输、预览、AI 请求、后台任务 MUST 有全局和每主机并发上限；超出时排队、拒绝或提示，禁止无限制创建 goroutine。
- 所有队列 MUST 有界，并在设计文档或代码注释中写明容量、满载策略和度量方式。
- 每个后台 goroutine MUST 能被取消并等待退出；函数返回前 MUST `Wait`，禁止“发射后不管”。
- 生产者速度超过消费者时 MUST 施加背压；禁止用丢弃关键数据的方式掩盖设计缺陷。
- 启动时 SHOULD 设置软内存上限（`runtime/debug.SetMemoryLimit`）并记录；接近阈值时 MUST 拒绝新增大任务并提示用户，而不是等待 OOM。
- 关键路径 SHOULD 暴露内存、goroutine 数、队列深度和打开 fd 数的指标，便于定位泄漏。

### 9.4 测试与检查

- 含 goroutine 的包 MUST 使用 `go.uber.org/goleak` 在 `TestMain` 中检查泄漏。
- 资源管理测试 MUST 使用计数 fake（`Close` 次数、是否关闭、关闭顺序），覆盖成功、错误、取消、超时和部分失败路径。
- MUST 测试重复关闭、关闭报错、nil 资源、调用方提前取消等边界。
- 热路径和大缓冲 SHOULD 提供 `-benchmem` 基准，断言分配次数和内存不随输入无界增长。
- 并发与传输模块 SHOULD 增加压力测试：终端 10 MB 输出、20 个会话、1 GB 传输、超大目录，断言内存进入平台期且 goroutine/fd 不持续增长。
- Linux 集成测试 SHOULD 通过 `/proc/self/fd` 检查 fd 泄漏。
- 所有内存与资源相关改动 MUST 通过 `go test -race`；涉及并发的模块 MUST 通过 `go test -count=10` 或压力测试。

### 9.5 评审阻断项

出现以下任一情况，PR MUST NOT 合并：

- 无界缓冲、无界队列或无上限的 `ReadAll`；
- 资源没有明确拥有者或缺少释放路径；
- 忽略 `Close` 错误导致数据未落盘；
- goroutine 无法退出或没有等待；
- 大文件、大目录、大响应没有大小上限；
- 只测 happy path，未验证取消、超时和失败时的释放。

---

## 10. 日志与可观测性

- MUST 使用 `log/slog`，禁止生产代码使用 `fmt.Println` / `log.Printf`。
- 日志字段使用常量 key，避免拼写漂移。
- 级别约定：
  - `Debug`：开发诊断；
  - `Info`：连接、隧道、传输等正常状态变化；
  - `Warn`：可恢复异常、降级；
  - `Error`：需要用户或开发者处理的失败。
- MUST NOT 记录密码、OTP、私钥、token、API Key、vault 明文、完整终端输出。
- 需要记录敏感上下文时 MUST 使用统一脱敏函数。
- 日志 MUST 包含可关联的 ID：`session_id`、`host_id`、`transfer_id`、`request_id`。
- 错误只在边界层记录一次，避免重复刷屏。
- 审计日志与运行日志分离；审计内容见 design.md。
- 高频事件（进度、统计）必须节流，禁止每字节打日志。

---

## 11. 安全编码

- 安全随机数 MUST 使用 `crypto/rand`；`math/rand/v2` 只能用于非安全场景。
- 比较敏感数据 SHOULD 使用 `crypto/subtle.ConstantTimeCompare`。
- 文件权限：目录 0700，敏感文件 0600；创建时显式设置，不能依赖 umask。
- MUST NOT 通过 shell 拼接执行命令；使用 `exec.CommandContext` + 参数列表。
- 外部输入进入路径前 MUST 校验，防止 `..` 路径穿越；本地缓存路径必须限定在缓存根目录内。
- TLS MUST 默认校验证书；禁止无提示的 `InsecureSkipVerify`。
- 下载/解压/导入主题等外部数据 MUST 限制大小并做格式校验。
- 终端转义序列必须遵循 design.md 的安全策略（OSC 52、OSC 8、标题清洗）。
- AI 工具调用 MUST 经过 Policy 和审批；禁止绕过 `Tool Registry` 直接执行。
- 依赖 MUST 通过 `govulncheck` 和 `gosec` 检查。
- MUST NOT 把 secrets 写入测试快照、golden 文件或示例配置。

---

## 12. 持久化

- 所有配置文件 MUST 使用“临时文件 + fsync + rename”原子写入。
- 写入前 MUST 校验数据；读取时 MUST 处理损坏并回退安全默认值。
- 每个持久化格式 MUST 带版本号，并提供迁移函数。
- 迁移 MUST 可重入；失败时保留原文件和备份。
- Vault、history、audit 的加密格式变更 MUST 有迁移测试和兼容性说明。
- MUST NOT 在 vault 之外保存密码、私钥、token 等秘密。
- 单实例锁 MUST 覆盖所有写路径；检测并处理残留锁文件。
- 时间统一以 UTC 存储，展示时转本地时区。

---

## 13. Wails / API 边界

- Wails 绑定层放在 `internal/app`，MUST NOT 直接暴露领域结构体中的敏感字段。
- 输入 DTO 和输出 DTO 分离；JSON 字段使用 `snake_case` 或统一约定，禁止混用。
- 所有绑定方法 MUST 做参数校验，并返回结构化错误 `{code, message, details}`。
- 长耗时操作 MUST 异步执行，通过事件汇报进度；禁止阻塞 WebView 调用线程。
- 事件 MUST 版本化或保持向后兼容；终端流使用 `seq`/`ack`。
- 前端不得直接访问文件系统或网络；全部通过 Go 绑定/事件。
- 事件名使用 `domain:event` 形式，例如 `terminal:data`、`transfer:progress`。

---

## 14. 前端约定（简要）

- Vue 3 `<script setup>` + TypeScript strict；禁止 `any` 逃逸，确需时写 `unknown` 并收窄。
- 组件文件 PascalCase；composable 使用 `useXxx`。
- 业务状态放 Pinia store；组件只做展示和交互。
- xterm.js 相关逻辑 MUST 封装在独立组件/composable 中，禁止散落。
- 分屏布局 reducer、设置映射、主题转换等纯逻辑 MUST 有 Vitest 单元测试。
- ESLint + Prettier 必须通过；提交前运行 `npm run lint` 和 `npm run test`。
- MUST 考虑键盘导航、焦点样式和高对比主题。

---

## 15. 测试规约（强制）

### 15.1 核心门禁

**任何主要流程的代码变更，MUST 先有对应测试，并且测试通过后才能继续下一步编码。**

流程：

1. 编写/更新测试（缺陷修复必须先写复现测试）；
2. 运行单元测试；
3. 运行竞态测试；
4. 运行静态检查和 lint；
5. 检查覆盖率；
6. 含 goroutine 或外部资源的包运行泄漏检查与压力测试；
7. 涉及 SSH/SFTP/隧道的改动运行集成测试；
8. 全部通过后，才允许进入下一个任务或里程碑。

必须执行的命令：

```bash
gofmt -l .                         # 必须无输出
go vet ./...
golangci-lint run
go test -count=1 ./...             # 含 goleak TestMain 检查
go test -race -count=1 ./...
go test -shuffle=on -count=1 ./...
go test -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

涉及并发、队列、传输或缓存的模块还必须执行：

```bash
go test -race -count=10 ./internal/...
make test-stress
```

CI 必须阻断以下情况：

- 编译失败；
- 单元测试失败；
- `-race` 失败；
- goroutine、fd 或资源泄漏检查失败；
- lint 失败；
- 覆盖率低于阈值；
- 集成测试失败（涉及对应模块时）。

### 15.2 “主要流程”的定义

以下流程 MUST 有单元测试；涉及真实 SSH/SFTP 行为的再补集成测试：

| 模块 | 主要流程 |
|---|---|
| Vault | 创建、解锁、错误密码、锁定、改密码、钥匙串回退、损坏恢复、备份 |
| Auth | 密码、私钥、agent、keyboard-interactive 多轮、取消、超时、每跳认证 |
| HostKey | 新主机、已知主机、指纹变更、并发去重、算法覆盖 |
| Connection | 复用、channel 上限扩容、keepalive、重连、取消 |
| Terminal | PTY、seq/ack、背压、resize、OSC 解析、隐藏 pane |
| SFTP | 浏览、上传、下载、递归、冲突、符号链接、权限、远程编辑冲突 |
| Tunnel | L/R/D 启停、端口冲突、重连、SOCKS5 握手、非法请求 |
| Broadcast | 选择、武装、解除、受保护主机、一次性命令超时/退出码/导出 |
| AI | 流式、工具调用、审批、只读、脱敏、上下文截断、注入防护 |
| MCP | token、socket 权限、工具 schema、错误、限流 |
| Settings | 默认值、迁移、损坏回退、主题校验、字体变更 |
| Policy | 危险命令、广播保护、隧道暴露确认 |
| Audit | 脱敏、轮转、锁定、导出 |
| 所有模块 | 成功、失败、取消、超时、部分失败下的资源释放；重复关闭；无界输入拒绝 |

### 15.3 测试写法

- MUST 使用 `testing`；断言库可选 `testify/require`、`testify/assert`。
- MUST 使用表驱动测试；每个用例有清晰名称。
- 推荐结构：Arrange / Act / Assert，用空行分隔。
- 子测试使用 `t.Run`；无共享状态时使用 `t.Parallel()`。
- 辅助函数 MUST 调用 `t.Helper()`。
- 资源和清理使用 `t.Cleanup`；临时目录使用 `t.TempDir()`。
- 环境变量使用 `t.Setenv`，且不得与 `t.Parallel()` 同时使用。
- MUST NOT 使用 `time.Sleep` 等待异步结果；使用 fake clock、channel 同步或带超时的轮询 helper。
- MUST NOT 断言完整错误字符串；使用 `errors.Is`、`errors.As` 或错误码。
- 时间、随机数、网络、文件系统等外部依赖 SHOULD 通过接口注入，便于测试。
- 测试 MUST 可重复、与执行顺序无关；CI 使用 `-shuffle=on`。
- 测试 MUST NOT 依赖本机已有文件、SSH 配置或网络。
- 并发测试 MUST 使用 `-race`；必要时增加压力测试。
- 含 goroutine 的包 MUST 在 `TestMain` 中调用 `goleak.VerifyTestMain`。
- 资源管理测试 MUST 使用计数 fake，覆盖关闭次数、关闭顺序和部分失败回滚；详见第 9.4 节。
- 解析器、主题导入、SOCKS5 握手 SHOULD 增加 fuzz test。
- 热路径（终端流控、SFTP 传输）SHOULD 增加 benchmark，并使用 `-benchmem` 防止分配和内存回退。

示例：

```go
func TestVault_Unlock_WrongPassword(t *testing.T) {
    t.Parallel()

    tests := []struct {
        name     string
        password string
        wantErr  error
    }{
        {name: "wrong password", password: "bad", wantErr: ErrInvalidPassword},
        {name: "empty password", password: "", wantErr: ErrInvalidPassword},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            t.Parallel()

            v := newTestVault(t, "correct-password")

            err := v.Unlock(tt.password)
            if !errors.Is(err, tt.wantErr) {
                t.Fatalf("Unlock() error = %v, want %v", err, tt.wantErr)
            }
        })
    }
}
```

### 15.4 覆盖率要求

| 范围 | 最低要求 |
|---|---|
| `internal/...` 总体 | 80% |
| `vault`、`auth`、`hostkey`、`policy`、`agent` | 90% |
| 新增/修改代码 | 80%（推荐用 diff-cover 检查） |
| `cmd/`、生成代码、纯装配代码 | 不计入，但关键错误路径需测试 |

- 覆盖率 MUST 不下降；下降需在 PR 中说明理由并获得批准。
- 覆盖率不是目的：必须断言行为、边界和错误路径，禁止用无意义调用刷覆盖率。
- 安全相关代码 MUST 包含负向测试：错误密码、篡改数据、非法路径、越权工具调用、恶意 OSC 序列。

### 15.5 集成测试

- 集成测试 MUST 使用构建标签：

```go
//go:build integration
```

- SSH/SFTP 集成测试使用 Docker 启动 OpenSSH，覆盖：
  - 密码、私钥、keyboard-interactive；
  - 跳板链；
  - 禁用转发、限制 `MaxSessions`；
  - SFTP 子系统；
  - 常见 shell 工具（vim、htop、tmux）。
- 隧道测试优先使用 `net.Pipe` 和本地回环，不依赖外网。
- 集成测试中的临时容器、端口、目录 MUST 在 `t.Cleanup` 中清理。
- 集成测试失败 MUST 视为阻断，不允许“重跑直到通过”。

### 15.6 测试替身

- 优先手写 fake，而不是引入重型 mock 框架。
- 接口在消费方定义，fake 放在 `internal/testutil` 或测试文件内。
- SSH/SFTP 的单元测试应抽象出最小接口；不要 mock 整个协议栈。
- 时间使用 `Clock` 接口；随机数使用可注入 reader。
- 文件系统优先 `t.TempDir()`，不要 mock `os`。
- PromptBroker 使用 fake 实现，验证请求顺序、取消和超时。

### 15.7 禁止事项

- MUST NOT 提交失败的测试；
- MUST NOT 用 `t.Skip` 长期跳过失败测试；跳过必须有 issue 和负责人；
- MUST NOT 用重试掩盖不稳定的测试；
- MUST NOT 在单元测试中访问真实网络或真实 SSH 服务器；
- MUST NOT 依赖测试执行顺序；
- MUST NOT 把 secrets 写进测试数据或 golden 文件；
- MUST NOT 只测试 happy path；
- MUST NOT 在没有测试的情况下合并主要流程代码。

---

## 16. 提交与评审

### 16.1 Commit

使用 Conventional Commits：

```text
feat(sftp): support recursive upload
fix(auth): handle multi-round keyboard-interactive
test(vault): cover wrong password lockout
refactor(terminal): extract flow controller
docs(design): update milestone acceptance
chore(ci): pin golangci-lint
security(policy): block broadcast to protected hosts
```

- 一个 commit 只做一件事；测试与实现尽量放在同一个 commit。
- 禁止提交 secrets、token、私钥、真实主机地址。
- 禁止 force push 到主分支。

### 16.2 PR 检查清单

- [ ] 变更范围清晰，描述包含动机和行为变化；
- [ ] 主要流程有单元测试；
- [ ] `make verify` 通过；
- [ ] 涉及 SSH/SFTP/隧道的集成测试通过；
- [ ] 覆盖率未下降；
- [ ] 所有新增资源有明确拥有者和释放路径，取消/超时/失败路径已测试；
- [ ] 所有新增缓冲、队列、缓存和文件读取有大小上限；
- [ ] goroutine 泄漏检查通过，压力测试内存进入平台期；
- [ ] 无敏感信息进入日志、测试或提交；
- [ ] 文档/注释已更新；
- [ ] UI 变更附截图或录屏；
- [ ] 破坏性变更已说明迁移方案。

### 16.3 评审重点

- 边界条件、错误路径、取消和超时；
- 并发安全和 goroutine 泄漏；
- 内存是否有界，是否存在 `ReadAll`、无界队列或只增不减的缓存；
- 资源所有权、释放顺序、重复关闭和部分失败回滚；
- 敏感信息处理；
- 资源释放；
- 测试是否真正验证行为，而不是验证实现细节；
- 是否引入不必要的抽象或依赖。

---

## 17. 文档

- 导出标识符 MUST 有 doc comment。
- 包 MUST 有包注释，说明职责和边界。
- 复杂逻辑注释解释“为什么”，而不是重复“做什么”。
- 设计变更 MUST 更新 `docs/design.md`。
- 重要技术决策 SHOULD 写 ADR（`docs/adr/NNNN-title.md`）。
- 用户可见行为变更 MUST 更新 README 或用户文档。
- 示例代码必须可运行，不能引用不存在的 API。

---

## 18. 构建与 CI

- Makefile 必须提供：`fmt`、`lint`、`test`、`test-race`、`test-stress`、`cover`、`verify`、`build`、`frontend`。
- 版本号通过 `-ldflags "-X main.version=..."` 注入。
- Linux 构建注意 WebKitGTK 依赖；Wails 可能需要 CGO，按平台配置。
- CI 矩阵：Linux、macOS、Windows；至少 Linux 跑完整测试和集成测试。
- CI MUST 执行：
  - `gofmt -l .`
  - `go vet ./...`
  - `golangci-lint run`
  - `go test -race -count=1 ./...`
  - `govulncheck ./...`
  - 覆盖率阈值检查
  - goroutine/fd 泄漏检查（`goleak`、`/proc/self/fd`）
  - 并发与传输模块的压力测试
  - 前端 lint/test/build
- 发布包 SHOULD 签名；v1 不做自动更新。

---

## 19. Definition of Done

一个任务只有满足以下条件才算完成：

- [ ] 行为符合 `docs/design.md`；
- [ ] 主要流程有单元测试，且覆盖正常、边界、错误路径；
- [ ] `go test -count=1 ./...` 通过；
- [ ] `go test -race -count=1 ./...` 通过；
- [ ] `go vet ./...` 和 `golangci-lint run` 通过；
- [ ] 覆盖率满足阈值且未下降；
- [ ] 所有资源在成功、失败、取消、超时路径上均已释放，并通过计数 fake 验证；
- [ ] 无界输入、缓冲、队列和缓存均有硬上限，压力测试内存进入平台期；
- [ ] 含 goroutine 的包通过 `goleak` 检查；
- [ ] 相关集成测试通过；
- [ ] 无 secrets 进入代码、日志、测试或提交；
- [ ] 文档、注释、错误码已更新；
- [ ] UI 变更完成手工冒烟测试；
- [ ] 代码评审通过。

> 未满足以上条件，不得进入下一个任务或里程碑。

---

## 20. 参考资料

- Effective Go：https://go.dev/doc/effective_go
- Go Code Review Comments：https://go.dev/wiki/CodeReviewComments
- Google Go Style Guide：https://google.github.io/styleguide/go/
- Go Test Comments：https://go.dev/wiki/TestComments
- Go Fuzzing：https://go.dev/doc/fuzz/
- Go 诊断与内存剖析：https://go.dev/doc/diagnostics
- `runtime/debug.SetMemoryLimit`：https://pkg.go.dev/runtime/debug#SetMemoryLimit
- `go.uber.org/goleak`：https://pkg.go.dev/go.uber.org/goleak
- OWASP Go Secure Coding Practices：https://owasp.org/www-project-go-secure-coding-practices-guide/
- Wails v3 文档：https://v3.wails.io/
- Vue 3 文档：https://vuejs.org/
- xterm.js 文档：https://xtermjs.org/docs/
