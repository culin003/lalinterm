# ADR 0007: MCP 放 M6d，复用工具注册表并沿用审批与审计边界

- 状态：已接受
- 日期：2026-11-24
- 相关：[AI 接入与上下文工程方案](../ai-plan.md)、[ADR 0005](0005-ai-provider-abstraction.md)、[设计文档 6.10](../design.md)

## 背景

设计文档 6.10 要求通过 MCP 把 Lalinterm 的能力暴露给 Claude Desktop / Cursor 等外部 agent。`internal/agent` 已有注册表、NDJSON Server、token/socket 权限校验，但主流程未接入，也没有任何业务工具注册。

把 MCP 与内置 AI 同时放进 M6a 会显著扩大范围：外部 agent 的鉴权、生命周期、审批回传、审计主体都需要独立验证。而内置 AI 链路本身还未跑通。

## 决策

- **MCP 不在 v1，放 M6d**；M6a–M6c 只做内置 AI。
- 外部 MCP 与内置 AI **共用同一个 `agent.Registry`**，工具只实现一次；同一个 `policy.Set` 与同一个审计存储。
- 传输：Unix socket `$XDG_RUNTIME_DIR/lalinterm/mcp.sock`，权限 0600；token 文件 0600，随机生成，长度 16–256 字节；Windows 后续评估命名管道 + ACL。
- `lalinterm mcp` 子命令从 token 文件读取凭据，连接运行中的应用；**应用未运行时不自动启动第二个实例**，返回明确错误。
- 外部 agent **永远拿不到**密码、私钥、API Key；工具输入在 `Registry.Call` 中剥离敏感字段，输出有界并脱敏。
- 默认只读：写工具必须审批；审批模式沿用 `policy`（once/session/always/deny/readonly）。外部 actor 在审计中记为 `mcp`。
- 按场景分组暴露工具，不一次性把全部工具丢给外部 agent；每客户端令牌桶限流，单请求与单输出均有硬上限。
- 生命周期绑定 vault：解锁时启动 socket server，**锁屏/退出时关闭 server、撤销 token、取消在途调用**。
- 回退条件：若 socket 权限/对端校验在目标平台无法可靠实现，则先禁用 MCP，不影响内置 AI 链路。

## 理由

- M6a 的核心风险在 Provider 与上下文，先跑通内置链路能更早验证价值并控制安全面。
- 共用注册表避免两套工具实现产生行为漂移；共用 policy/审计让“内置 AI 与外部 agent 同权”可被证明。
- 0600 socket + 随机 token + 限流 + 审批 + 审计构成纵深防御，匹配设计文档 7.4 的威胁模型。
- 未运行时不自动启动，避免本机恶意进程借 CLI 拉起第二个实例绕过 UI 审批。

## 后果

### 正面

- M6a–M6c 范围可控，MCP 可独立验收。
- 工具、策略、审计只有一份实现，内置与外部行为一致。
- 锁屏即撤销外部访问，不留下长期有效的后门。

### 负面 / 需要接受

- v1 交付时外部 agent 无法驱动 Lalinterm，需在文档中明示。
- 审批回传需要把现有 `auth.Broker` 模式扩展到 `mcp` actor，前端审批卡片要显示来源。
- Windows 命名管道与 ACL 需后续单独验证，首期仅 Linux。

## 验收

- token 文件/socket 权限校验；错误 token、超长输入、未知方法、限流路径的测试。
- 外部 agent 调用写工具必须经过审批，且审计 actor 为 `mcp`。
- 锁屏后 socket 关闭、token 失效、在途调用取消；`goleak` 检查通过。
