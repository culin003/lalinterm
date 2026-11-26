# MCP 接入说明（`lalinterm mcp`）

> 状态：已实现（首期 Linux）
> 相关：[ADR 0007](adr/0007-mcp-security-boundary.md)、[AI 方案](ai-plan.md)

外部 agent（Claude Desktop、Cursor 或其他支持 MCP stdio 的客户端）可以通过 `lalinterm mcp` 驱动 Lalinterm 已保存的 SSH 能力。内置 AI 与外部 agent **共用同一套工具、审批策略和审计**，区别只在审计里的 actor：内置 AI 记为 `ai`，外部 MCP 记为 `mcp`。

## 1. 前置条件

- 应用**正在运行且 vault 已解锁**；应用未运行或锁屏时，`lalinterm mcp` 会返回明确错误，不会启动第二个实例。
- 首期仅 Linux：使用 Unix socket。
- socket：`$XDG_RUNTIME_DIR/lalinterm/mcp.sock`（未设置 `XDG_RUNTIME_DIR` 时回退到 `/tmp/lalinterm-runtime/mcp.sock`），权限 0600。
- token：`$XDG_CONFIG_HOME/lalinterm/mcp.token`（通常是 `~/.config/lalinterm/mcp.token`），权限 0600，解锁时生成、锁定时删除。
- 二进制路径必须是**绝对路径**；下文用 `/path/to/lalinterm` 占位，请替换为本机 `bin/lalinterm` 或安装路径。

## 2. 工作原理

`lalinterm mcp` 只做本地桥接：

```
外部 agent (stdio NDJSON)
        │  request（无 token）
        ▼
lalinterm mcp  ──注入 0600 token──▶  unix socket ──▶ 运行中的应用
        ◀──────────── response ──────────────────────┘
```

token 只在本机桥接进程中使用，不下发给外部 agent，也不进入日志。

## 3. Claude Desktop 配置

配置文件：`~/.config/Claude/claude_desktop_config.json`（macOS 为 `~/Library/Application Support/Claude/claude_desktop_config.json`）。

```json
{
  "mcpServers": {
    "lalinterm": {
      "command": "/path/to/lalinterm",
      "args": ["mcp"]
    }
  }
}
```

保存后重启 Claude Desktop。若已有其他 MCP server，把 `lalinterm` 条目合并进 `mcpServers` 即可。

## 4. Cursor 配置

配置文件：`~/.cursor/mcp.json`（项目级也可放在项目根目录的 `.cursor/mcp.json`）。

```json
{
  "mcpServers": {
    "lalinterm": {
      "command": "/path/to/lalinterm",
      "args": ["mcp"]
    }
  }
}
```

在 Cursor 设置里确认 MCP server 已启用；工具列表出现 `lalinterm` 即表示连接成功。

## 5. 可用工具

| 工具 | 权限 | 说明 |
|---|---|---|
| `list_hosts` | 只读 | 列出已保存主机 |
| `get_session_info` | 只读 | 查询某个 pane 的连接信息 |
| `read_terminal` | 只读 | 读取最近终端输出（有界） |
| `sftp_list` | 只读 | 列出远端目录 |
| `read_file` | 只读 | 有界读取远端文本 |
| `read_tool_result` / `search_tool_result` | 只读 | 按句柄读取/搜索之前的大输出 |
| `exec_command` | 写 | 远端执行一条命令；需在设置中开启“允许 AI 执行命令” |
| `sftp_upload` / `sftp_download` | 写 | 上传/下载；冲突自动改名 |
| `batch_command` | 写 | 多主机批量命令；支持 `dry_run` |

所有写工具都需要用户在应用里审批，审批卡片会显示命令、来源（`mcp`）、风险等级和理由。审批支持“允许一次 / 允许并记住（仅本次解锁会话）/ 拒绝”。受保护主机不会加入批量执行。

## 6. 安全与生命周期

- 每个连接必须通过 token 校验；token 文件与 socket 都强制 0600。
- 每客户端令牌桶限流，单请求与单输出都有硬上限。
- 工具输入会剥离 `password`、`token`、`secret`、`private_key`、`otp` 等敏感字段；工具结果有界并标记为不可信数据。
- 所有工具调用写审计（`audit.jsonl`），actor 为 `mcp`，不记录终端完整内容。
- **锁屏或退出时**：关闭 socket、删除 token、取消在途请求清空工具结果缓存；外部 agent 需要用户重新解锁后才能连接。

## 7. 排错

| 现象 | 处理 |
|---|---|
| `MCP server is not running` | 确认桌面应用已启动且 vault 已解锁；锁屏后需重新解锁。 |
| token 权限错误 | 检查 `~/.config/lalinterm/mcp.token` 是否为 0600；删除后重新解锁应用会重建。 |
| socket 权限错误 | 删除 `$XDG_RUNTIME_DIR/lalinterm/mcp.sock` 后重新解锁应用。 |
| 工具列表为空 | 确认应用版本支持 MCP（v1 M6d 之后），并检查 agent 配置里的命令路径为绝对路径。 |
| 写操作被拒绝 | 在“AI 配置”页开启“允许 AI 执行命令”，并在弹出审批卡片时确认。 |
