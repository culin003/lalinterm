# ADR 0004: RDP 接入采用 IronRDP WASM + Go RDCleanPath 中间件

- 状态：已接受（PoC 先行；回退条件见下文）
- 日期：2026-11-24
- 相关：[RDP 接入方案](../rdp-plan.md)、[ADR 0001](0001-wails-v3-gtk4.md)、[ADR 0003](0003-resource-bounds.md)

## 背景

`docs/design.md` 的 v1 范围把 RDP / VNC 列为非目标。现在要把 RDP 作为 v1.1 里程碑 M9 纳入 Lalinterm，目标是在现有 Wails + Vue 工作台里以 tab/窗格方式连接 Windows 远程桌面，同时保持 vault 加密、认证提示、审计、资源硬上限等既有约束。

候选方案：

1. Apache Guacamole（guacd + guacamole-common-js）：协议成熟，但需分发 guacd 及其 C 依赖，三平台打包成本高。
2. 外部 RDP 客户端进程：最快，但独立窗口无法融入分屏，凭据传递与生命周期难以统一。
3. 纯 Go RDP 库：现代 Windows 要求的 NLA / CredSSP 支持不完整，不适合生产。
4. FreeRDP cgo 绑定：协议兼容性最好，但破坏纯 Go 交叉编译，CI 与各平台打包负担重。
5. IronRDP WASM：协议栈在浏览器内运行，Go 后端保持纯 Go，单二进制分发；代价是需要 RDCleanPath 中间件。
6. IronRDP sidecar（`ironrdp-agent`）：原生 daemon + 本地 RPC，密码留在后端；代价是随包分发 Rust 二进制。

## 决策

- 采用 **IronRDP WebAssembly 客户端**（`@devolutions/iron-remote-desktop` + `iron-remote-desktop-rdp`，MIT/Apache-2.0），由 WASM 处理 RDP 连接、图形解码、输入和虚拟通道。
- Go 侧实现**最小 RDCleanPath 中间件**：本地 `ws://127.0.0.1` + 一次性 token，解析 RDCleanPath PDU，TCP 拨号，在代理侧终结 RDP 的 TLS 握手，回传证书链，然后转发明文 RDP 字节。
- **证书 TOFU 在 Go 中间件的 TLS 握手处实现**：指纹存独立文件，复用 `auth.Broker` 弹窗，变更默认拒绝；证书链回传供 CredSSP 绑定。
- 主机模型采用**独立 `RDPHost` 类型**（独立 vault bucket），密码凭据复用 `auth.Store` 的 password 类型。
- 接受密码在连接时经 Wails 绑定下发到 WebView 的 JS 内存；不落盘、用完清除、不进日志和审计，并在文档中明示该风险。
- 首期只支持 Linux（GTK4 + WebKitGTK 6.0）。
- 先做 PoC（含 Windows 虚机验收）；若 RDCleanPath 握手/CredSSP 在 3–5 个工作日内无法打通，或 WebKitGTK 存在不可解的 WASM/canvas/组合键/剪贴板问题，则**回退到方案 6（IronRDP sidecar）**：密码留在 Go 后端，其余设计（RDPHost、TOFU、审计、前端 pane）保持不变。

## 理由

- 与本项目"单一 Wails 进程 + WebView 前端"的形态最契合：不需要新增守护进程或 C 依赖，打包与 CI 成本最低。
- IronRDP 是被 Devolutions Gateway、Cloudflare Access、Teleport 等生产使用的协议实现，NLA/CredSSP、图形管线、剪贴板、文件传输等能力完备；Web Component 已提供 canvas、键鼠、resize、Ctrl+Alt+Del 等通用接口。
- 中间件终结 TLS 的位置天然适合做证书 TOFU，体验可与 SSH host key 对齐。
- 独立 RDPHost 避免把 SSH 专属字段（host key policy、跳板链、SFTP 等）塞进 SSH Host，模型边界清晰。

## 后果

### 正面

- Go 后端保持纯 Go，三平台分发无需新增原生库（PoC 与首期仅 Linux）。
- RDP 会话可复用现有 tab/分屏、prompt overlay、审计、vault 解锁/锁定体系。
- 证书安全不依赖浏览器：由 Go 掌握握手与指纹决策。

### 负面 / 需要接受

- 必须自研 RDCleanPath 中间件与 TLS 终结，协议细节需与 IronRDP 对齐，PoC 风险最高。
- RDP 密码进入 WebView JS 内存，安全边界比 SSH 方案弱；需要文档明示并在实现中严格限制生命周期。
- Web 包未发布到公共 npm，需要 vendor 构建产物并锁定版本。
- 回退到 sidecar 时，协议承载层需要重做，但数据层与前端设计可保留。

## 验收与回退

验收标准、任务分解与回退预案详见 [RDP 接入方案](../rdp-plan.md) 第 5 节与第 11 节。PoC 完成后应更新本 ADR 状态（继续 / 回退）与方案文档第 2 节决策表。
