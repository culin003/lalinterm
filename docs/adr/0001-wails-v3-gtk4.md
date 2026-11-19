# ADR 0001：使用 Wails v3 与 GTK4 后端

- 状态：已接受
- 日期：2026-11-19

## 背景

Lalinterm 需要一个 Go 后端 + 系统 WebView 的桌面壳。设计文档只要求“Wails 稳定版”，需要在 Wails v2 与 v3 之间做出选择，并确定 Linux 的 GTK/WebKit 后端。

当前开发机为 EndeavourOS/Arch，已安装：

- GTK4 4.24.1
- WebKitGTK 6.0 2.54.1
- GTK3 3.24.52 与 WebKitGTK 4.1 2.54.1（兼容保留）

## 决策

1. 使用 **Wails v3.1.0**，CLI 为 `wails3`。
2. Linux 默认使用 **GTK4 + WebKitGTK 6.0** 后端，构建命令为 `wails3 build`。
3. 仅当目标环境只有 GTK3 + WebKitGTK 4.1 时，使用 `-tags gtk3` 回退。
4. 应用入口放在 `cmd/lalinterm`，Wails 服务放在 `internal/app`，前端资源通过根包按构建标签嵌入或从目录读取。

## 备选方案

- **Wails v2.17.1**：成熟稳定，但 Linux 需要 `-tags webkit2_41`，且项目结构与 v3 差异较大。v3 已是稳定版本，长期维护更合适。
- **Wails v3 + GTK3 回退**：在 `webkitgtk-6.0` 未安装时可行，但 GTK3 后端在 v3 中标记为 legacy，不应作为默认。

## 后果

- 开发与 CI 的 Linux 环境必须安装 GTK4 与 `webkitgtk-6.0`。
- `wails3` 的 Taskfile 会再次调用 `wails3`，因此 `~/go/bin` 必须在 `PATH` 中。
- 生产构建使用 `production` 构建标签嵌入 `frontend/dist`；开发构建从磁盘读取该目录，因此 `go test ./...` 不依赖前端构建产物。
- 若未来需要支持仅 GTK3 的发行版，必须单独验证 `-tags gtk3` 构建并更新 CI。
