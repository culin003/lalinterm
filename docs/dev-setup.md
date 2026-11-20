# 开发环境说明

> 日期：2026-11-19  
> 环境：EndeavourOS（Arch Linux rolling）  
> 用途：记录 Lalinterm 开发所需组件、版本、安装位置和验证方式。

---

## 1. 环境概览

| 组件 | 版本 | 状态 |
|---|---|---|
| OS | EndeavourOS（Arch rolling） | 已就绪 |
| Go | 1.27.2 | 已安装 |
| Node.js | 24.16.0 | 已安装 |
| npm | 12.0.1 | 已安装 |
| Wails CLI | v3.1.0 | 已安装到 `~/go/bin/wails3` |
| golangci-lint | v2.15.0 | 已安装到 `~/go/bin/golangci-lint` |
| govulncheck | v1.10.0 | 已安装到 `~/go/bin/govulncheck` |
| goimports | v0.53.0 | 已安装到 `~/go/bin/goimports` |
| Docker | 29.9.0 | 已安装，当前用户可访问 |
| Git | 2.56.0 | 已安装 |
| GTK3 | 3.24.52 | 已安装 |
| WebKitGTK 4.1 | 2.54.1 | 已安装 |
| GTK4 | 4.24.1 | 已安装 |
| webkitgtk-6.0 | 2.54.1 | 已安装（Wails v3 默认依赖） |
| gcc | 16.2.1 | 已安装 |
| pkgconf | 3.0.7 | 已安装 |
| base-devel | 1-2 | 已安装 |

> Node.js/npm 来自 `/home/cooper/MySoft/node-v24.16.0-linux-x64`，不是 pacman 包，版本以 `node --version` 为准。

---

## 2. 已完成的安装

### 2.1 Go 工具

安装位置：`/home/cooper/go/bin`

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
go install golang.org/x/tools/cmd/goimports@v0.53.0
```

当前实际版本：

- Wails：`v3.1.0`（命令名 `wails3`）
- golangci-lint：`2.15.0`
- govulncheck：`v1.10.0`
- goimports：`v0.53.0`（`golang.org/x/tools v0.53.0`）

> `wails3` CLI 按默认 GTK4 + WebKitGTK 6.0 环境安装；项目构建默认也使用该后端，无需额外标签。

### 2.2 PATH

已在 `~/.bashrc` 末尾加入：

```bash
# lalinterm: Go tools (wails3, golangci-lint, govulncheck, goimports)
export PATH="$HOME/go/bin:$PATH"
```

新开终端后生效；当前终端可执行：

```bash
source ~/.bashrc
```

验证：

```bash
command -v wails3 golangci-lint govulncheck goimports
```

> `wails3` 生成的 `Taskfile.yml` 会再次调用同名的 `wails3` 命令，因此构建时 `~/go/bin` 必须在 `PATH` 中，不能只用绝对路径调用 CLI。

### 2.3 代理

开发机代理：`http://127.0.0.1:7897`

`~/.bashrc` 已包含：

```bash
export http_proxy="http://127.0.0.1:7897"
export https_proxy="http://127.0.0.1:7897"
```

本次安装 Go 工具和 npm 依赖时也显式传入了：

```bash
HTTPS_PROXY=http://127.0.0.1:7897
HTTP_PROXY=http://127.0.0.1:7897
npm_config_proxy=http://127.0.0.1:7897
npm_config_https_proxy=http://127.0.0.1:7897
```

### 2.4 系统依赖

当前环境已经具备：

- `gtk4`
- `webkitgtk-6.0`
- `gtk3`（兼容回退）
- `webkit2gtk-4.1`（兼容回退）
- `gcc`
- `make`
- `pkgconf` / `pkg-config`
- `base-devel`
- `docker`
- `git`
- `curl`

本次没有执行需要 sudo 的系统包安装。

---

## 3. 验证结果

### 3.1 版本检查

```bash
wails3 version
golangci-lint --version
govulncheck -version
go version
node --version
npm --version
docker info --format '{{.ServerVersion}}'
```

预期输出：

```text
v3.1.0
golangci-lint has version 2.15.0 ...
Scanner: govulncheck@v1.10.0
go version go1.27.2 ...
v24.16.0
12.0.1
29.9.0
```

### 3.2 Wails 构建冒烟测试

已用临时 Vue + TypeScript 模板验证：

```bash
wails3 init -n wails3-smoke -t vue -mod github.com/cooper/wails3-smoke
cd wails3-smoke
wails3 build
```

结果：构建成功，生成 Linux ELF 可执行文件 `bin/wails3-smoke`。

构建流程包含：

- `wails3 generate icons`
- `wails3 generate bindings`
- `npm install`
- `npm run build`
- `go build -tags production -trimpath -buildvcs=false -ldflags="-w -s"`

动态链接验证：

```text
libwebkitgtk-6.0.so.4 => /usr/lib/libwebkitgtk-6.0.so.4
libgtk-4.so.1       => /usr/lib/libgtk-4.so.1
libjavascriptcoregtk-6.0.so.1 => /usr/lib/libjavascriptcoregtk-6.0.so.1
```

构建过程中会出现 GTK4/GDK X11 弃用 API 的 C 编译警告（`gdk_x11_surface_get_xid` 等），来自 Wails 运行时，不影响构建结果。

### 3.3 关于 `wails3 doctor`

`wails3 doctor -json` 当前结果：

```json
{
  "build": { "wailsVersion": "v3.1.0" },
  "dependencies": {
    "gtk3 (legacy)": "1:3.24.52-2",
    "webkit2gtk (legacy)": "2.54.1-1",
    "gtk4": "1:4.24.1-1",
    "webkitgtk-6.0": "2.54.1-1"
  },
  "ready": true
}
```

Wails v3 默认使用 GTK4 + `webkitgtk-6.0`，本机已安装并验证构建通过，直接使用：

```bash
wails3 build
```

GTK3 + WebKitGTK 4.1 仍保留在系统中，仅作为兼容回退：

```bash
wails3 build -tags gtk3
```

除非目标环境确实只有 GTK3，否则不要使用 `-tags gtk3`。

---

## 4. 构建约定

### 4.1 Linux

Linux 默认使用 GTK4 + WebKitGTK 6.0，构建和开发命令不需要额外标签：

```bash
wails3 build
wails3 dev
```

后续 `Makefile` 会封装为：

```bash
make build
make dev
```

仅在需要兼容只有 GTK3 + WebKitGTK 4.1 的环境时，才使用 `-tags gtk3`，且必须在 CI 中单独验证。

### 4.2 前端

Wails 构建会自动执行前端依赖安装和构建。需要单独执行时：

```bash
cd frontend
npm install
npm run build
```

npm 会继承 `http_proxy` / `https_proxy`。如果遇到网络问题，可显式设置：

```bash
npm_config_proxy=http://127.0.0.1:7897
npm_config_https_proxy=http://127.0.0.1:7897
```

### 4.3 Go

Go 默认使用 `proxy.golang.org`，会继承 `HTTPS_PROXY`。如果代理不可用，可临时切换：

```bash
GOPROXY=https://proxy.golang.org,direct
```

---

## 5. 与 Wails v2 的差异

项目已从 Wails v2.17.1 切换到 Wails v3.1.0，相关差异：

| 项目 | Wails v2.17.1 | Wails v3.1.0 |
|---|---|---|
| CLI | `wails` | `wails3` |
| 项目结构 | `main.go` + `frontend/` + `wails.json` | `main.go` + `frontend/` + `Taskfile.yml` + `build/` |
| 构建配置 | `wails.json` | `build/config.yml` + `Taskfile.yml` |
| Linux 后端 | GTK3 + WebKitGTK 4.1（`-tags webkit2_41`） | GTK4 + WebKitGTK 6.0（默认，无需标签） |
| 应用 API | `wails.Run(&options.App{...})` | `application.New(...)` / `app.Run()` |
| 绑定生成 | `wails generate module` | `wails3 generate bindings` |

v2 CLI 已从 `~/go/bin` 移除，避免误用。旧 v2 项目不能直接用 `wails3` 构建，需要按 v3 模板重建结构。

---

## 6. 项目初始化状态

环境已就绪，项目骨架已初始化并提交：

1. 已创建 `go.mod`、`cmd/lalinterm`、`internal/app`、`internal/settings`；
2. 已初始化 Wails v3 + Vue 3 + TypeScript + Pinia 前端；
3. 已添加 `Makefile`、`.golangci.yml`、`.editorconfig`、`.gitignore`、CI 工作流；
4. 已添加 Go 单元测试、前端 Vitest 测试，并验证 `make verify` 通过；
5. 已添加 ADR：`docs/adr/0001-wails-v3-gtk4.md`；
6. 已实现 `internal/vault`：Argon2id + XChaCha20-Poly1305、原子写入与 `.bak`、损坏回退、密码修改、可选钥匙串和失败锁定；
7. 已实现 `internal/host`：主机 CRUD、默认值、字段校验、标签/分组搜索、并发安全与加密持久化；
8. 已实现 `internal/auth`：加密凭据存储、单对话框提示队列（取消/超时/排队）、密码/私钥/agent/keyboard-interactive 认证方法；
9. 已实现 `internal/hostkey`：OpenSSH 格式 known_hosts、原子写入、TOFU 首次确认、变更告警与严格模式、同主机并发去重、导入与指纹展示；
10. 已实现 `internal/connection`：按目标+跳板链复用连接组、最少活跃数选路、channel 失败扩容、keepalive 连续失败摘除、重连与状态事件、全局组/连接上限；
11. 已实现 `internal/terminal`：真 PTY、16ms/64KB 分块 seq/ack、4MB 背压、断线前排空、OSC 0/2/7/8/52 清洗、10,000 行滚动缓冲与 10MB 流式测试；
12. 已补齐 `internal/settings`：版本化 JSON、默认值、校验、迁移、损坏备份回退、原子写入与有界键位映射；
13. 已完成 M2：Go `internal/workspace` 布局模型/持久化与 Wails 绑定、前端多标签/分屏拖拽/溢出菜单/重命名/搜索/断线重连提示、10 标签 × 4 窗格持久化测试；
14. 已完成 M3：`internal/sftp` 有界目录列表、分块递归传输（并发 3、限速进度、取消、冲突策略、原子改名）、远程编辑缓存与冲突检测，前端 SFTP 双栏/虚拟列表/传输队列；
15. 已完成 M4：`internal/connection` 跳板链与每跳独立配置、`internal/tunnel` local/remote/SOCKS5 三种转发、端口冲突提示、暴露二次确认、断线重建与流量统计；
16. 已完成 M5：`internal/policy` 集中安全策略（广播保护、危险命令、AI 审批、隧道暴露、编辑冲突）与 `internal/broadcast` 广播武装/IME 与粘贴保护、一次性命令并发上限/超时/输出截断/失败过滤/CSV/JSON 导出；
17. 已完成 M6：`internal/audit` 脱敏轮转审计、`internal/agent` MCP 工具注册表/限流/token 与 socket 校验/NDJSON 服务、`internal/ai` 流式编排/工具审批/上下文截断/注入防护，前端 AI 面板与审批交互；
18. 已完成 M6.5：vault/terminal/hostkey/workspace 四个 fuzz 目标（各 3 秒实际 fuzz 通过）、审计/导出/传输/流控基准测试、`govulncheck` 依赖扫描与既有压力测试；
19. 已完成 M7：`internal/settings` 扩展主题/字体/行为/高级 schema 与 8 个内置主题，Wails 设置读写与主题列表绑定，前端设置面板即时应用 CSS 变量并持久化；
20. 已完成 M8：README 打包/签名说明、ADR 0002/0003、最终门禁与桌面运行验证；
21. 已接入完整桌面流程：主密码解锁、主机 CRUD、SSH 连接（凭据/host key 提示）、PTY 终端 seq/ack、SFTP 目录浏览，真实 SSH 冒烟测试通过。

后续改动仍需遵循：

- 每个主要流程先写测试，通过质量门禁后再进入下一步；
- 安全关键包覆盖率不低于 90%；
- 涉及 SSH/SFTP/隧道的改动必须补充集成测试。
