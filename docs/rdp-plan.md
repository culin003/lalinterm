# RDP 接入方案（实施计划）

> 状态：已定案，待实现
> 日期：2026-11-24
> 适用范围：v1.1 / 里程碑 M9
> 决策记录：[ADR 0004](adr/0004-rdp-web-wasm.md)
> 说明：本文只固化方案，不代表功能已实现。

## 1. 背景与目标

Lalinterm 当前是 SSH 工作台：主机与凭据存于加密 vault，终端走 `internal/connection` + `internal/terminal`，前端用 Pinia 管理 tab/分屏。`docs/design.md` 的 v1 范围明确把 RDP / VNC 列为非目标；本方案把 **RDP 作为 v1.1 的新里程碑 M9** 纳入规划。

目标：在不破坏现有 SSH 体验和质量门禁的前提下，让用户在同一工作台里以 tab/窗格方式连接 Windows 远程桌面，支持 NLA 登录、画面与键鼠交互、分辨率变更、剪贴板，并与现有的 vault / 认证提示 / 审计 / 工作区布局体系保持一致。

## 2. 已确认决策

| 维度 | 决策 |
|---|---|
| 协议引擎 | IronRDP 的 WebAssembly 客户端：`@devolutions/iron-remote-desktop` + `@devolutions/iron-remote-desktop-rdp`（底层 `ironrdp-web`） |
| 协议承载 | 浏览器 WASM 直接处理 RDP 连接、图形解码、输入与虚拟通道；Go 不解码 RDP 帧 |
| 中间件 | Go 自研**最小 RDCleanPath 中间件**：本地 WebSocket 接入、解析 RDCleanPath PDU、TLS 终结、证书 TOFU、字节双向转发 |
| 回退方案 | PoC 不通则切换 `ironrdp-agent` sidecar（Rust 原生 daemon + 本地 RPC），密码留在 Go 后端 |
| 主机模型 | 独立 `RDPHost` 类型，存独立 vault bucket；**不**复用 `host.Host` |
| 凭据 | 复用 `auth.Store` 的 password 类型凭据；密码只以密文存 vault |
| 证书 | TOFU：首次连接展示指纹并确认，变更默认拒绝；复用 `auth.Broker` 弹窗 |
| 密码边界 | 接受密码在连接时通过 Wails 绑定下发到 WebView 的 JS 内存；不落盘、用完清除、不进日志与审计，文档中明确该风险 |
| 平台 | 首期 Linux（GTK4 + WebKitGTK 6.0）；Windows / macOS 后续评估 |
| 默认安全 | 剪贴板、音频、驱动器重定向默认关闭，开启需显式确认 |

### 2.1 为什么需要 RDCleanPath 中间件

Web 环境不能开裸 TCP。IronRDP Web 客户端把 `destination`、`auth_token`、X.224 连接请求封装为 **RDCleanPath PDU（DER 编码）** 通过 WebSocket 发给代理，并期待代理：

1. 解析请求并 TCP 拨号到目标；
2. 在代理侧**代替客户端完成 RDP 的 TLS 握手**（避免 TLS-in-TLS）；
3. 在 RDCleanPath 响应中回传服务器证书链，供 WASM 端做 CredSSP 通道绑定；
4. 此后在 WebSocket 与 TCP 之间转发明文 RDP 字节。

因此简单的 "WebSocket → TCP" 透传不可用。证书 TOFU 恰好落在第 2 步：Go 中间件能看到服务器证书，可校验指纹、弹确认、写存储，然后把证书链回给 WASM。

## 3. 目标架构

```
┌──────────────────────── Wails WebView (Vue 3) ────────────────────────┐
│  RdpPane.vue                                                            │
│   ├─ <iron-remote-desktop> Web Component + RDP backend (WASM)           │
│   │     canvas 渲染 / 键鼠 / Ctrl+Alt+Del / resize / 剪贴板 / 虚拟通道   │
│   └─ rdp store：连接状态、token 生命周期、错误展示                       │
└──────────────────────────────┬─────────────────────────────────────────┘
                               │ ws://127.0.0.1:<随机端口>/rdp + 一次性 token
┌──────────────────────────────▼─────────────────────────────────────────┐
│  Go internal/rdp                                                        │
│   ├─ RDCleanPath PDU 编解码（DER）                                      │
│   ├─ TLS 终结 + 证书 TOFU（rdp_certs + auth.Broker）                    │
│   ├─ 有界双向帧转发 / 背压 / 空闲超时 / 每 pane 一会话                   │
│   └─ 审计：connect / disconnect / cert_accept / cert_reject             │
└──────────────────────────────┬─────────────────────────────────────────┘
                               │ TCP 直连，或经 ProxyHostID 的 SSH 隧道
                               ▼
                        Windows 主机（NLA / CredSSP）
```

## 4. 依赖与许可证

- `ironrdp-web`、`iron-remote-desktop`、`iron-remote-desktop-rdp`：MIT / Apache-2.0（与使用方选择一致）。
- Web 包未发布到公共 npm：从 IronRDP 源码构建 `dist/`，vendor 到 `frontend/vendor/iron/`，锁定版本与构建命令，写入 `docs/dev-setup.md`。
- 构建期需要 Node.js ≥ 24、Rust / `wasm-pack`；**运行期不需要** Rust 工具链或额外原生库。
- Go 侧新增依赖仅标准库（`crypto/tls`、`encoding/asn1`、`net/http` 的 WebSocket 升级可自行实现或引入小型库，引入前需过 `govulncheck` 与依赖评审）。

## 5. 阶段 0：PoC（先做，使用 Windows 虚机）

### 5.1 任务

1. 从 IronRDP 构建并 vendor 两个 web 包到 `frontend/vendor/iron/`，写清版本与重建步骤。
2. 最小页面：在 `wails3 dev` 中挂载 Web Component，验证 WebKitGTK 6.0 能加载 WASM 并渲染 canvas。
3. Go 最小 RDCleanPath 中间件：DER 请求解析 → TCP 拨号 → TLS 握手（含证书提取）→ 带证书链的响应 → 双向转发。
4. 配置 WASM 端：`configBuilder().withDestination(...).withProxyAddress(...).withAuthToken(...)`，连接 Windows 虚机。
5. 端到端验收 NLA 登录、桌面渲染、键鼠、Ctrl+Alt+Del、resize、剪贴板。
6. 证书 TOFU 验证：首次弹指纹确认、拒绝即断开、变更告警。
7. 安全验证：密码只在连接时进入 JS、断开后清除；日志中无密码与屏幕内容。

### 5.2 通过条件

上述 1–7 全部通过，且 PoC 代码中的中间件协议处理可抽离为正式包 → 写 ADR 定案并进入阶段 1。

### 5.3 回退触发

出现以下任一情况即停止 WASM 路线，切换回退方案：

- RDCleanPath 握手或 CredSSP 在 3–5 个工作日内无法打通；
- WebKitGTK 下 WASM / canvas / 组合键 / 剪贴板存在不可解问题；
- 自研中间件的安全审查无法达到项目威胁模型要求。

PoC 结束后更新 ADR 状态与本文第 2 节决策表。

## 6. 阶段 1：数据层

### 6.1 `internal/rdphost`（独立类型）

```
RDPHost {
  ID, Name, Addr string
  Port int                 // 默认 3389
  Domain string
  AuthID string            // auth.Store 中 password 类型凭据
  Width, Height int        // 默认 1280x720
  ColorDepth int           // 16 / 24 / 32
  Admin bool               // 管理会话 / console
  KeyboardLayout uint32
  Clipboard, Audio, DriveRedir bool
  ProxyHostID string       // 可选：经该 SSH 主机（含跳板链）拨号
  Tags, Group, Color string
}
```

- vault bucket：`rdp_hosts.v1`，schema v1，与 `hosts.v1` 隔离；
- `newID` / CRUD / `List` / `Search` / 校验与长度/数量上限，风格对齐 `internal/host`；
- `AuthID` 指向现有 `auth.Store` 的 password 凭据，不复制密钥管理代码；
- 测试：创建/更新/删除/校验/损坏恢复/向后兼容。

### 6.2 证书存储

- `internal/rdp/certs.go`：以 `rdp_host_id + addr` 为键保存证书 DER 的 SHA-256 指纹，原子写入、文件权限 0600；
- 状态机：`unknown` → 提示确认 → `known`；指纹变化为 `changed`，默认拒绝，用户可显式接受并记录；
- 提示复用 `auth.Broker`，新增 RDP 证书提示类型（旧/新指纹展示）。

## 7. 阶段 2：Go 中间件 `internal/rdp/`

| 文件 | 职责 |
|---|---|
| `rdcleanpath.go` | RDCleanPath 请求/响应的 DER 编解码；对照 IronRDP 测试向量写单测 |
| `proxy.go` | 本地 WS 监听（127.0.0.1 + 随机端口）、一次性 token、Origin 校验、并发上限、有界帧队列、16ms 合并、空闲超时 |
| `tls.go` | 识别 RDP 协商中的 TLS 升级并终结 TLS；握手前调用 TOFU 校验；提取证书链供响应使用 |
| `session.go` | 每 pane 一会话的生命周期：connect / close / cancel / timeout 全路径释放资源 |
| `certs.go` | 证书指纹存储与状态机（见 6.2） |
| `events.go` | 连接状态与错误事件，审计事件构造 |

约束（沿用 ADR 0003 / `docs/coding-standards.md`）：

- 所有随输入增长的数据有硬上限；禁止无界 `io.ReadAll`；WS 帧、TCP 流、事件队列必须有界并背压；
- goroutine / 连接 / 监听器 / 定时器有明确 owner，成功、失败、取消、超时路径均释放；使用 `safego` 并过 `goleak`；
- 日志脱敏：不记录密码、证书私钥、RDP 屏幕内容；
- `ProxyHostID` 非空时经 `internal/connection` / 现有 SOCKS5 能力拨号，复用跳板链。

## 8. 阶段 3：Wails 绑定层 `internal/app/`

- 主机管理：`RdpHostList` / `RdpHostCreate` / `RdpHostUpdate` / `RdpHostDelete` / `RdpHostTest`（测试不落盘）。
- 会话控制：`RdpTunnelOpen(paneID, hostID) → {ws_url, token}`、`RdpTunnelClose(paneID)`、`RdpCertRespond(id, accepted)`。
- `appRuntime`：新增 `rdpHosts`、`rdpCerts`、`rdpTunnels` 字段；`bind()` 初始化，`close()` / 锁屏时与 SSH 会话一起清理。
- `internal/app/rdp.go`、`internal/app/rdphost.go` 为新增绑定文件；前端 bindings 由 `wails3` 生成，不手改生成目录。
- 工作区：`Pane.Kind` 增加 `"rdp"`，用现有 `Pane.HostID` 存 RDPHost ID；`workspace.json` 的 schema 版本保持 1，Go 侧可补充 Kind 常量但保持校验兼容。

## 9. 阶段 4：前端

- `frontend/vendor/iron/`：vendor 构建产物；页面通过相对路径 import，不改动 `@bindings` 别名。
- 新组件 `RdpPane.vue`：挂载 Web Component，`ready` 事件取得 `UserInteraction`，用 `configBuilder()` 配置 destination / proxy / token / 桌面尺寸 / 色深；工具栏含断开、Ctrl+Alt+Del、Windows 键、fit/real 缩放、全屏、重连、剪贴板开关；断开时显示重连入口。
- `workspace/layout.ts`：`PaneKind` 增加 `'rdp'`，新增 `addRdpTab`；workspace store 增加 `createRdpTab`。
- `LayoutNodeView.vue`：按 `pane.kind` 路由到 `RdpPane`。
- `HostsView.vue`：RDP 主机的独立列表与表单（Domain、分辨率、色深、Admin、代理主机等），行操作增加"RDP 连接"，复用 `nextTabTitle` 和现有 prompt overlay。
- `stores/rdp.ts`：token / URL 生命周期、连接状态、错误展示；`rdp/config.ts`：后端配置到 Web config 的纯映射，便于 Vitest。
- 安全默认：剪贴板、音频、驱动器重定向默认关闭，开启需二次确认。

## 10. 阶段 5：测试、文档、门禁

- 单元测试：RDPHost CRUD/校验、TOFU 状态机、RDCleanPath 编解码、WS 桥有界队列/取消/超时、前端配置映射与 layout 纯函数。
- 集成/手工验收（Windows 虚机）：NLA 登录、Ctrl+Alt+Del、动态分辨率、剪贴板双向、证书首次/变更、断线重连、多 RDP pane、长时会话内存平台期。
- 质量门禁：`make verify`（含 goleak、-race、-shuffle、覆盖率 ≥80%、govulncheck、前端 ESLint/Prettier/Vitest/build）。
- 文档：更新 `docs/design.md`（架构、威胁模型、测试矩阵、里程碑）、`README.md`、`docs/dev-setup.md`（vendor 构建步骤）；本方案随实现进展更新状态。

## 11. 回退预案：IronRDP sidecar

若阶段 0 触发回退：

- 使用 `ironrdp-agent` 的 daemon + 本地 RPC（Unix socket / Windows 命名管道），凭据用 0600 overlay 文件预加载，**密码不进入 WebView**；
- Go 负责启动/监管 sidecar、按需下发连接指令、把帧经本地 WS 或 Wails 事件送到 Vue canvas；
- 随应用分发 Linux 单平台 Rust 二进制，CI 增加构建与校验和步骤；
- 更新 ADR 与本文第 2 节，保留 RDPHost / TOFU / 审计 / 前端 pane 的设计，替换协议承载层。

## 12. 安全增补

| 威胁 | 控制 |
|---|---|
| RDP 服务器证书伪造 / MITM | Go 中间件 TLS 握手处做 TOFU 指纹校验，变更默认拒绝；证书链回传用于 CredSSP 绑定 |
| 密码泄露到前端 | 仅在连接时按需下发到 JS，不持久化、不进日志与审计；断开即清除引用；文档明示该风险 |
| 本地恶意进程连本地 WS | 只绑定 127.0.0.1、一次性 token、Origin 校验、空闲超时、并发上限（参照 MCP socket 模型） |
| 剪贴板 / 本地资源外泄 | 剪贴板、音频、驱动器重定向默认关闭，开启二次确认 |
| 帧流打爆 UI | 有界队列 + 合并 + 背压 + 空闲超时，遵循 ADR 0003 |
| 凭据/屏幕内容落盘 | vault 加密保存凭据；`workspace.json` 只存 ID；审计只记摘要 |

## 13. 风险清单

- RDCleanPath 为自研协议代码：以 IronRDP 测试向量做单测，并在 PoC 阶段打通握手。
- WebKitGTK 与 WASM / canvas / 组合键 / 剪贴板的兼容性：PoC 阶段验证。
- 证书链的 DER 结构与 CredSSP 绑定要求需与 IronRDP 实现逐字节对齐（PoC 验收项）。
- 密码进入 JS 属架构取舍，须在发布说明与威胁模型中明示。
- IronRDP web 包版本升级可能破坏 vendor 集成：锁定版本并定期评估升级。

## 14. 关键文件清单（待创建/修改）

```
docs/rdp-plan.md                       （本文）
docs/adr/0004-rdp-web-wasm.md          （决策记录）
docs/design.md                         （范围/架构/里程碑/威胁模型更新）
README.md                              （入口链接）
docs/dev-setup.md                      （vendor 构建步骤，实现阶段补）

internal/rdphost/{host,store,validate,*_test}.go
internal/rdp/{rdcleanpath,proxy,tls,session,certs,events,*_test}.go
internal/app/{rdp,rdphost}.go
internal/workspace/layout.go           （Kind 常量，保持 schema 兼容）

frontend/vendor/iron/                  （vendor 构建产物）
frontend/src/components/RdpPane.vue
frontend/src/stores/rdp.ts
frontend/src/rdp/config.ts
frontend/src/workspace/layout.ts
frontend/src/components/{HostsView,LayoutNodeView}.vue
```

## 15. 里程碑出口条件

| 阶段 | 出口条件 |
|---|---|
| 0 PoC | Windows 虚机 NLA 登录 + WebKitGTK 渲染 + TOFU + 回退判据评估完成，ADR 定案 |
| 1 数据层 | RDPHost CRUD / 校验 / TOFU 存储单测通过，覆盖率达标 |
| 2 中间件 | RDCleanPath 握手 + TLS/TOFU + 有界转发通过单测与 goleak，手工连虚机成功 |
| 3 绑定层 | Wails 绑定可用，生命周期与锁屏清理正确，事件不重复注册 |
| 4 前端 | RDP tab/窗格可开可关，工具栏与剪贴板策略生效，Vitest 通过 |
| 5 收尾 | `make verify` 全过，Windows 虚机验收清单完成，文档更新 |
