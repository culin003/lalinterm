# AI 接入与上下文工程方案（实施计划）

> 状态：方案定稿，待实现
> 日期：2026-11-24
> 适用范围：v1 / 里程碑 M6（M6a–M6d）
> 说明：本文固化讨论结论，不代表功能已实现。实现前须按 `docs/coding-standards.md` 先写测试并通过质量门禁。
> 决策记录：[ADR 0005](adr/0005-ai-provider-abstraction.md)、[ADR 0006](adr/0006-ai-context-architecture.md)、[ADR 0007](adr/0007-mcp-security-boundary.md)

---

## 1. 背景与目标

`docs/design.md` 已把内置 AI 对话面板列入 v1 范围（M6；MCP 按本文决策分散到 M6d），`internal/ai`、`internal/agent`、`internal/policy` 也已有独立模块和测试。但截至本文，**这些模块还是互相隔离的零件，主流程没有接通**：没有 Provider 实现、没有 App 层绑定、没有工具注册、前端 AI 面板拿不到 API。

本方案要回答三件事：

1. AI 在 Lalinterm 里解决什么问题、边界在哪里；
2. AI Agent、工具、MCP、LLM 之间整体架构怎么摆；
3. 上下文怎么处理，尤其是工具输出巨大、本地小模型窗口有限、敏感数据不能外发这几个约束下，如何借鉴业界方案并简化落地。

产品定位：

> **Lalinterm 的 AI 不做“自动运维”，而做“只读诊断 + 命令建议 + 审批后执行”。** 模型只输出“想调用什么工具、参数是什么”，真正的执行权和否决权留在本地软件手里。

### 1.1 已确认决策

| 维度 | 决策 |
|---|---|
| 第一版行为边界 | **默认只建议不执行**：模型生成的命令只插入终端；M6b 起可通过设置开启「允许 AI 执行命令」（默认关闭），开启后仍须逐次审批 |
| Provider | 实现 **OpenAI 兼容（Chat Completions）** + **OpenAI Responses** + **Anthropic Messages** 三个适配器；Ollama 通过 OpenAI 兼容端点接入，不做原生适配器 |
| 云端数据 | 保留安全红线：云端 Profile 需显式开启，发送前预览；本地端点（含 Ollama 兼容端点）可简化预览 |
| MCP | 不放 v1，放 **M6d** |
| UI | 独立 AI 页**只做配置**；AI 对话整合到每个 SSH 连接右侧栏，与命令历史组成 Tab（M6a 起）；右侧栏沿用现有宽度/折叠逻辑，事件按 paneId 路由 |
| 对话历史（M6c） | **附件不落盘**：历史只存用户问题与 AI 回答；终端选区/日志片段仅内存、锁屏即清；README 隐私承诺不变 |
| 命令执行（M6b） | 可配置是否允许 AI 执行命令（默认关闭）；开启后由 AI 自检命令危险性（删除/更新/移动目录等），本地 `policy` 危险规则做不可绕过的硬兜底 |
| 记住审批（M6b） | **会话级·按工具**：记住粒度为工具类型，仅本次解锁有效；锁屏即清除；「始终」也只按工具类型且可随时撤销 |
| ADR | 补 3 个：0005 Provider 抽象、0006 上下文架构、0007 MCP 安全边界 |

---

## 2. 现状盘点

### 2.1 已有骨架

| 模块 | 已有内容 |
|---|---|
| `internal/ai` | `Orchestrator`、`Message`、`ToolCall`、事件类型、`SanitizeMessages`、`SanitizeToolInput/Output`、审批钩子、审计钩子 |
| `internal/agent` | 通用工具注册表、schema 校验、策略校验、per-client 限流、密钥字段剥离、NDJSON MCP Server、socket/token 权限校验 |
| `internal/policy` | 审批模式（once/session/always/deny/readonly）、危险命令规则、隧道暴露策略、策略变更通知 |
| `internal/audit` | 有界轮转 JSONL 审计存储、脱敏、参数哈希、查询与导出 |
| `internal/app` | 终端 scrollback、SFTP、连接复用、一次性命令执行等真实能力 |
| 前端 | `AiPanel.vue`、`stores/ai.ts`（事件、审批队列骨架），但未接任何 API |

### 2.2 关键缺口

1. **没有 Provider 实现**：OpenAI 兼容、Ollama、Anthropic 一个都没有。
2. **Orchestrator 不是真正的多轮 Agent**：`Run()`（`internal/ai/orchestrator.go:137`）先流式输出，再执行外部传入的 `calls`，**不把工具结果回填消息，也不再次请求模型**。
3. **没有 App 层绑定**：`internal/app` 无任何 `AI*` 方法、无 `ai:event`；前端 `setApi()` 从未调用，点“发送”无反应。
4. **工具一个都没注册**：设计文档 6.10 列出的 11 个工具尚不存在。
5. **policy / audit / broadcast 未接入 runtime**：`appRuntime` 未实例化审计存储和策略集。
6. **没有配置存储**：Provider Profile 与 API Key 未进 vault；`settings.go` 无 AI 配置段。
7. **没有审批回传桥**：`ApprovalFunc` 有了，但缺“后端发事件 → 前端点允许 → 后端继续”的通道。
8. **没有上下文构建**：只有 `SanitizeMessages`，没有 System Prompt、历史、终端选区、宿主信息、token 预算。

---

## 3. AI 能力范围

### 3.1 高价值、低风险（优先）

1. 自然语言 → 命令：解释参数、标注风险；**默认只插入终端，不执行**。
2. 解释报错、日志、命令输出（用户选中终端内容）。
3. 只读诊断：一次审批跑一组固定只读命令，汇总结论。
4. 日志/文件摘要：经 SFTP 有界读取。
5. 命令历史语义搜索。
6. 跳板、隧道、SSH 配置建议。

### 3.2 高价值、高风险（后置）

7. 代执行命令（可配置开关，默认关闭）：AI 自检危险命令并给出理由，本地 `policy` 规则硬兜底，逐次审批。
8. 批量多主机操作：先 dry-run 展示计划，再审批执行。
9. SFTP 上传/下载/远端编辑。
10. 自动修复：只给方案，不自动改。
11. MCP 暴露给外部 agent（Claude Desktop / Cursor）。

---

## 4. 整体架构

### 4.1 组件图

```
┌───────────────────────────── UI（Vue）─────────────────────────────┐
│ AI 配置页 / 右侧栏 AI 对话 Tab / 终端选中内容 / 审批卡片            │
└──────────────▲──────────────────────────────────┬─────────────────┘
               │ ai:event（delta/tool/approval）   │ AIChat / ApprovalRespond
┌──────────────┴──────────────────────────────────▼─────────────────┐
│                      Go 应用后端（本地进程）                       │
│                                                                   │
│  ┌──────────────┐      ┌────────────────────────────┐             │
│  │ AI Service   │─────▶│ Orchestrator（内置 Agent） │             │
│  │ Wails 绑定   │      │ 多轮循环 / 上下文 / 审批桥 │             │
│  └──────────────┘      └───────┬──────────▲─────────┘             │
│                                │tool call │tool result            │
│                       ┌────────▼──────────┴────────┐              │
│                       │ Tool Registry              │              │
│                       │ schema / policy / rate     │              │
│                       │ secret strip / audit       │              │
│                       └────────┬───────────────────┘              │
│                                │                                  │
│         ┌──────────────────────┼──────────────────────┐           │
│         ▼                      ▼                      ▼           │
│   Terminal/SSH              SFTP                  Tunnel/Broadcast │
└─────────┬──────────────────────┬──────────────────────┬───────────┘
          ▼                      ▼                      ▼
      远程主机               远程文件系统             网络能力

Orchestrator ──HTTPS/SSE──▶ LLM Provider（OpenAI 兼容 / Anthropic；Ollama 走兼容端点）
```

LLM 位于信任边界之外：只接收脱敏后的消息和工具 schema，**永不接触凭据、私钥、完整 scrollback**。

### 4.2 两条链路

- **内置 AI**：软件 = Agent 宿主 + 工具提供方。Orchestrator 把 LLM 和本地工具串起来。
- **外部 MCP**：软件 = 纯工具提供方。外部 agent 带自己的 LLM，通过 MCP 调用同一套工具，同样受 policy / 审批 / 审计约束。

注意命名：`internal/agent` 实际是“工具注册表 + MCP Server”，真正的 Agent 循环在 `internal/ai/orchestrator.go`。

### 4.3 一次工具调用时序

1. 用户提问，或选中终端内容点“询问 AI”。
2. `AI Service` 组装：System + 会话状态 + 当前问题 + 显式附件 + 工具 schema。
3. Provider 流式返回文本或 `tool_calls`。
4. Orchestrator 过 Policy：`allow` 直接执行；`confirm` 发审批事件等待；`deny` 拒绝。
5. `Registry.Call` 执行本地 Go handler，才真正操作 SSH/SFTP。
6. 结果脱敏、截断、标记不可信，作为 tool message 回填，再次请求模型（最多 N 轮）。
7. 最终回答流式显示；所有调用与审批写审计。

### 4.4 职责划分

| 组件 | 职责 |
|---|---|
| LLM | 理解意图、规划、选择工具、生成参数、解释结果 |
| Orchestrator | Agent 循环、上下文预算、多轮工具、取消/超时、审批桥、审计 |
| Tool Registry | 工具发现、schema 校验、策略、限流、密钥剥离 |
| Tool Handler | 实际 SSH/SFTP 操作，最小权限 |
| Policy | allow / confirm / deny，危险命令、只读模式 |
| UI | 选择上下文、审批、展示工具卡片、只插入命令、配置 Provider |

### 4.5 代码落点

```
internal/ai/             Provider 接口、Orchestrator、ContextBuilder、上下文脱敏
internal/ai/openai/      OpenAI 兼容 Provider（含 Ollama 兼容端点）
internal/ai/anthropic/   Anthropic Messages Provider
internal/ai/provider/    Provider 工厂（避免与 ai 包循环依赖）
internal/agent/          保持通用注册表，不放业务依赖
internal/app/ai.go       Wails API、事件、审批桥
internal/app/ai_tools.go 用闭包把 runtime 注册成工具
internal/app/runtime.go  解锁时装配 registry/orchestrator/audit/policy，锁定时关闭
frontend/src/stores/ai.ts 接真实 API 与事件
```

Provider 接口需要扩展，现有 `Stream(ctx, messages, emit)` 无法承载工具调用：

```go
type Provider interface {
    Stream(ctx context.Context, req Request, emit func(Delta) error) (Result, error)
}

type Request struct {
    Model       string
    System      string
    Messages    []Message
    Tools       []ToolSpec
    MaxTokens   int
    Temperature float64
}

type Result struct {
    Text      string
    ToolCalls []ToolCall
    Finish    string
}
```

`Message` 也必须扩展以支持 `ToolCalls` / `ToolCallID` / `Name`，否则表达不了 OpenAI 的 `assistant.tool_calls` 与 `tool` 角色消息。

---

## 5. 当前上下文处理分析

### 5.1 现有实现

唯一的上下文逻辑是 `SanitizeMessages()`（`internal/ai/orchestrator.go:233-264`）：

- 预算：总 32KB（`MaxContextBytes`）、单条 8KB（`MaxMessageBytes`）；
- 清洗：`audit.Redact()` 替换 password/token/api_key/otp/私钥，控制字符（除 `\n`、`\t`）替换为空格；
- 截断：**从最新消息往最旧**遍历，先保留新消息，预算不足时截断或丢弃最旧消息，最后反转回时间顺序。

工具侧另有 `SanitizeToolInput`（敏感字段名替换为 `[redacted]`）和 `SanitizeToolOutput`（过滤注入标记并加 `[untrusted tool output]` 前缀）。

### 5.2 问题

1. **System Prompt 会被第一个丢掉**：System 通常在 `messages[0]`，从新到旧遍历时最后处理，预算用完直接 `break`。
2. **按字节截断会切坏 UTF-8**：`content[:remaining]` 可能把中文/emoji 切成半个 rune。
3. **截断保留头部**：终端日志的错误通常在尾部，现在正好把最有用的部分扔了。
4. **按字节不等于按 token**：不同 Provider 窗口不同，也没为输出预留空间。
5. **没有历史、没有工具结果回填**：`Run()` 每次接收完整 messages，不保存会话；工具结果只发给前端，不进入下一轮上下文。
6. **没有上下文选择、预览与同意**：不接终端选区/最近 N 行/文件片段，云端 Profile 无发送前预览。
7. **没有摘要/压缩**：长会话只能硬截断。

---

## 6. 行业上下文工程方案

### 6.1 四个操作

| 操作 | 含义 | 典型技术 |
|---|---|---|
| Write | 把信息写到上下文之外 | scratchpad、todo、会话笔记、记忆文件 |
| Select | 只把相关信息拿进来 | RAG、工具选择、按需读取、渐进披露 |
| Compress | 减少 token | 截断、摘要、compaction、观察掩码、去重 |
| Isolate | 隔离噪声 | 子 Agent、独立调用、代码执行沙箱 |

### 6.2 关键认知

- **Context rot**：上下文越长，模型对中间信息的召回和推理越差；不是“塞得下就行”，而是“小且高信号”。
- **Just-in-time**：上下文里只放引用（路径、ID），内容运行时通过工具按需读取。
- **Mask, don't remove**：旧工具输出用占位符替换而非删除，保留“发生过什么”的证据和稳定前缀。
- **Filesystem as memory**：长期状态写到外部存储，需要时读回。
- **Compaction**：接近窗口上限时把历史总结成结构化状态，保留最近几轮原文，重新开始。
- **子 Agent 只适合隔离型任务**（并行搜索、分析大日志），不适合“共享上下文”；多 Agent 容易丢隐式决策。
- **反复对摘要做摘要会 context collapse**：摘要要从原始记录生成，并保留原文可回溯。

### 6.3 技术清单与取舍

| 技术 | 作用 | 复杂度 | Lalinterm 建议 |
|---|---|---|---|
| 分层预算 + 硬上限 | 防止爆窗 | 低 | **必做** |
| UTF-8 安全截断、头尾保留 | 控制单条输出 | 低 | **必做** |
| 工具输出观察掩码 | 去掉旧工具输出 | 低 | **首选** |
| 工具结果外置 + 按需读取 | 保留完整信息 | 中 | **推荐** |
| 结构化会话状态 | 压缩历史、抗遗忘 | 中 | **推荐** |
| 滚动摘要 / Compaction | 长会话续命 | 中 | **推荐** |
| 分层摘要 | 超长历史 | 中高 | 后置，注意 collapse |
| RAG / 向量检索 | 大量文档、历史会话 | 高 | 后置 |
| 子 Agent 隔离 | 分析超大日志 | 高 | 先做“摘要工具”，不做完整子 Agent |
| LLMLingua 等学习式压缩 | token 级压缩 | 高 | **不建议 v1**：会误删命令/路径/错误码 |
| Prompt caching | 降本、降延迟 | 低 | 设计时兼容 |
| KV cache 压缩 | 推理侧优化 | 很高 | 不做 |
| 长期记忆（MemGPT/Mem0 类） | 跨会话记忆 | 高 | 后置，先做主机笔记 |

---

## 7. Lalinterm 简化上下文架构

### 7.1 3 层 + 2 机制 + 1 预算

```
┌─────────────────────────────────────────────────────┐
│ 1. 不可变核心（永不截断）                             │
│    System Prompt + 安全规则 + 工具使用规则            │
├─────────────────────────────────────────────────────┤
│ 2. 会话状态（结构化、可压缩）                         │
│    goal / hosts / symptoms / evidence / commands      │
│    / decisions / open_questions / next_steps          │
├─────────────────────────────────────────────────────┤
│ 3. 近期原文（保留最近 K 轮）                          │
│    user / assistant / tool_call / tool_result         │
├─────────────────────────────────────────────────────┤
│ 临时附件（用户显式选择）                              │
│    终端选区 / 最近 N 行 / 文件片段                    │
└─────────────────────────────────────────────────────┘

机制 A：工具结果外置 + 观察掩码
机制 B：70% 预算触发 Compaction
预算：ContextWindow - OutputReserve - SafetyMargin
```

### 7.2 预算示例（32k 小模型）

| 层 | 预算 |
|---|---|
| 总窗口 | 32k |
| 输出预留 | 4k |
| 安全余量 10% | 2.8k |
| **可用输入** | **≈ 25k** |
| System + 工具规则 | 2k |
| 会话状态 | 1.5k |
| 当前问题 + 附件 | 6k |
| 最近 K 轮原文 | 8k |
| 缓冲 | 7.5k |

128k 模型也不要全填满：每层仍设上限（例如附件最多 16k），避免 context rot。

### 7.3 工具输出分档

SSH Agent 里 **80% 的 token 消耗来自工具输出，不是聊天历史**，所以优先治理工具输出。

| 输出大小 | 处理 |
|---|---|
| ≤ 4KB | 原样进上下文 |
| 4–64KB | 头 + 尾 + 错误行，生成摘要 |
| > 64KB | 只给句柄 + 预览，完整内容存外部，模型按需读 |

```go
const (
    inlineLimit    = 4 << 10
    summarizeLimit = 64 << 10
)

func presentToolOutput(tool string, out []byte) string {
    switch {
    case len(out) <= inlineLimit:
        return string(out)
    case len(out) <= summarizeLimit:
        return headTail(string(out), 2<<10, 6<<10) // 日志保留尾部
    default:
        id := storeToolResult(tool, out)
        return fmt.Sprintf("[tool output stored id=%s tool=%s size=%d; call read_tool_result]", id, tool, len(out))
    }
}
```

### 7.4 观察掩码

只保留最近 2–3 个工具结果全文，更早的替换成一行占位符；错误不要完全抹掉，保留 exit code 和末行错误。

```go
func maskOldToolResults(msgs []Message, keep int) {
    seen := 0
    for i := len(msgs) - 1; i >= 0; i-- {
        if msgs[i].Role != "tool" {
            continue
        }
        seen++
        if seen > keep {
            msgs[i].Content = fmt.Sprintf(
                "[tool result elided: tool=%s size=%d id=%s; call read_tool_result to view]",
                msgs[i].Name, msgs[i].Size, msgs[i].ToolCallID,
            )
        }
    }
}
```

### 7.5 工具结果外置与按需读取

内存里有界 store：

```go
type ToolResultStore struct {
    mu         sync.Mutex
    entries    map[string]ToolResult
    order      []string
    maxEntries int
    maxBytes   int64
}
```

配套两个工具：`read_tool_result(id, offset, limit)`、`search_tool_result(id, pattern)`。锁屏/退出时清空；大输出必要时写加密临时文件。

### 7.6 结构化会话状态

不用自然语言摘要，用固定 schema：

```json
{
  "goal": "排查 prod-01 nginx 502",
  "hosts": ["prod-01"],
  "symptoms": ["502 since 10:00", "upstream timeout"],
  "evidence": ["nginx error.log: connect() failed", "disk 92%"],
  "commands": [
    {"cmd": "systemctl status nginx", "exit": 3, "key": "failed"},
    {"cmd": "df -h", "exit": 0, "key": "/ 92%"}
  ],
  "decisions": ["先备份再重启 nginx"],
  "open_questions": ["后端 8080 是否存活"],
  "next_steps": ["curl localhost:8080/health"]
}
```

好处：小模型也能稳定消费；不会因“写得简洁”丢掉命令、路径、错误码；可校验、可 fallback、可展示给用户编辑。

### 7.7 Compaction

- 输入估算超过可用输入的 70% 时触发。
- **从原始消息生成摘要，不对摘要再摘要**。
- 保留最近 4 轮原文。
- 摘要失败走确定性 fallback：抽取最后 N 条命令及退出码、含 `error/fail/exception` 的行、主机名、首个用户目标。
- 摘要标注“AI 生成，可能有遗漏”，原文加密留存可回溯。
- 摘要本身也要脱敏，不把密钥写进去。

### 7.8 附件与安全截断

- 终端选区 ≤ 8KB，保留尾部；最近 N 行默认 50 行 ≤ 8KB；文件/日志 ≤ 16KB，头 + 尾。
- 云端 Profile 发送前展示预览并确认；Ollama 本地可简化。
- 附件用不可信标记包裹：

```
<untrusted-context source="terminal" host="prod-01">
...
</untrusted-context>
```

```go
func truncateHead(s string, max int) string {
    if len(s) <= max { return s }
    end := max
    for end > 0 && !utf8.RuneStart(s[end]) { end-- }
    return s[:end]
}

func truncateTail(s string, max int) string {
    if len(s) <= max { return s }
    start := len(s) - max
    for start < len(s) && !utf8.RuneStart(s[start]) { start++ }
    return s[start:]
}

func headTail(s string, head, tail int) string {
    if len(s) <= head+tail { return s }
    return truncateHead(s, head) +
        fmt.Sprintf("\n...[truncated %d bytes]...\n", len(s)-head-tail) +
        truncateTail(s, tail)
}
```

### 7.9 Token 估算

v1 不引入 tokenizer，保守估算 + 安全余量，后续按 Provider 接 tiktoken / count_tokens / Ollama tokenize。

```go
func EstimateTokens(s string) int {
    var ascii, cjk int
    for _, r := range s {
        if r < 128 { ascii++ } else { cjk++ }
    }
    return ascii/3 + cjk + 1 // 偏保守
}
```

### 7.10 Prompt caching 兼容

System Prompt 保持稳定、消息 append-only、工具顺序确定、System 里不放时间戳。这样未来接 Anthropic/OpenAI caching 时无需改上下文结构。

---

## 8. 安全与隐私红线

1. **默认不执行模型生成的命令**，只插入终端；`ai.allow_command_execution` 开关（默认关闭）开启后，执行仍必须逐次审批。
2. **默认只读**；云端 Profile 需显式开启并发送前预览；本地端点（含 Ollama 兼容端点）可简化预览。
3. **绝不自动发送完整 scrollback、密码、私钥、OTP、API Key**；只发用户显式选择的内容。
4. 终端输出、远端文件、日志一律视为不可信数据；工具结果加不可信标记，防 prompt injection。
5. 每次工具调用与审批写审计；审计只存参数哈希和结果摘要，不存终端全文。
6. 所有输入输出有硬上限：上下文、工具结果、历史、并发、超时、取消。
7. 危险命令规则 + 只读模式 + 审批模式三层兜底。

### 8.1 命令执行与危险检测

设置项 `ai.allow_command_execution`（默认 `false`）：

- **关闭**：Orchestrator 不注册 `exec_command` / `send_keys` 等执行类工具，模型只给建议并插入终端。
- **开启**：执行类工具可用，但仍受审批模式、危险规则、全局只读模式约束，逐次审批。

危险检测采用两层，不可互相替代：

1. **AI 语义自检**：System Prompt 要求模型在执行前判断命令是否危险，并在工具卡片中给出理由与风险等级（删除、更新、移动目录/文件、改权限、包管理变更、服务停止、磁盘格式化、关机等）。AI 判断只用于提示和吸引用户注意。
2. **本地硬兜底**：`internal/policy` 用正则规则做不可绕过的判定（confirm/deny）。模型说“我觉得安全”不能覆盖本地规则。

需扩展 `defaultDangerousRules`，当前仅 4 条（rm -rf /、dd、mkfs、关机）。新增类别：

- 删除/清空：`rm -r`、`rm -rf`、带通配符的 `rm`、`find ... -delete`、`truncate`、`shred`；
- 移动/覆盖：`mv`、`cp` 覆盖、`> file` 重定向到系统路径；
- 更新/安装：包管理器 `update/upgrade/install/remove/purge`（apt/yum/dnf/apk 等）；
- 权限/属主：`chmod -R`、`chown -R`、`setfacl`；
- 服务/进程：`systemctl stop/disable/mask`、`kill -9`、`pkill`；
- 磁盘/启动：`fdisk`、`parted`、`mount/umount`、`mkfs`、`dd`、`reboot/shutdown`；
- 其他：`git reset --hard`、`docker prune/rm -f`、`iptables -F`、`userdel`、`crontab -r`。

审批卡片必须显示：完整命令、风险等级、AI 给出的理由、命中的本地规则、目标主机。风险等级为“高”时默认不选中“允许”，要求用户显式点击确认。

> 正则规则需逐类写测试并避免误伤只读命令；AI 自检结果只作为展示信息，不作为放行依据。

---

## 9. 分阶段落地

> 状态：M6a～M6d 全部实现；`make verify` 与 `make build` 通过（覆盖率 80.4%，接近 80% 下限，后续新增代码需同步补测试）。

| 阶段 | 内容 | 价值 |
|---|---|---|
| **M6a** | Provider（OpenAI 兼容 + Anthropic）+ 配置 + App API/事件 + 流式聊天 + 命令建议（只插入不执行） | 最小可用，风险最低 |
| **M6b** | ContextBuilder + ToolResultStore + 观察掩码 + 只读工具 + 审批桥 + 审计 + Compaction + 命令执行开关 + AI 危险自检 + 扩展 policy 危险规则 | AI 真正“看”终端 |
| **M6c** | 写工具 + 批量操作 + SFTP + 附件不落盘的历史 + 摘要可编辑 + 终端侧边栏 | 完整运维助手 |
| **M6d** | MCP 外部 agent + 主机笔记 + 体验优化 | 生态集成 |

上下文相关任务优先级：

- M6a：分层预算、System 永不截断、UTF-8 安全截断、日志保留尾部、发送预览。
- M6b：工具输出三档、观察掩码、结果外置、结构化会话状态、70% Compaction + 确定性 fallback。
- M6c：加密历史、摘要可编辑/删除、超大日志摘要工具、关键词历史检索。

---

## 10. 明确不做

- 不一上来就做 RAG + 向量库：主要上下文是实时终端输出，不是静态文档。
- 不做 LLMLingua 等学习式压缩：对命令、路径、错误码不友好且不可解释。
- 不做多 Agent 共享上下文：容易丢隐式决策，收益低。
- 不自动发送完整 scrollback：隐私和 token 双输。
- 不只保留摘要不留原文：无法回溯、无法审计。
- 不把所有工具一次性暴露给模型：工具描述本身占 token，按场景分组暴露。

---

## 11. 验收指标

记录元数据（不记内容）：

- 每轮输入/输出 token、上下文占用率；
- 触发 Compaction 次数、掩码次数；
- 工具调用次数、平均输出大小；
- 任务成功率、用户重试率；
- 首 token 延迟、总耗时；
- 上下文溢出/截断错误数；
- 摘要保真度（人工抽检关键命令/错误码是否保留）；
- 危险命令被本地规则拦截次数、AI 自检命中/漏报人工抽检结果。

---

## 12. 实施注意事项

第 1.1 节的决策已全部确认（含后续追加的 3 项）。以下是在实现前必须留意的事项，不再需要重新拍板。

1. **隐私承诺与对话历史（已确认）**：历史只存用户问题与 AI 回答；终端选区、日志片段等附件只留内存，锁屏即清，不写入 `history.bin`。README 的“不记录终端完整输出”承诺不变，无需修改。
2. **脱敏规则覆盖不足**：`audit.Redact()` 只处理 `password/token/api_key/otp/私钥`，不处理 IP、主机名、用户名、路径、端口号。云端 Profile 需扩展规则，且发送前预览由用户最终负责。
3. **锁屏生命周期必须补**：`runtime.close()` 需取消进行中的 AI turn、清空 `ToolResultStore`、销毁 Orchestrator/Provider 连接，否则锁屏后内存仍残留终端输出。
4. **Token 估算误差**：启发式估算可能撑爆小窗口本地模型。Provider Profile 应可配 `context_window` / `output_reserve`，v1 保留 20% 安全余量；若本地模型窗口过小，再评估引入 tokenizer。
5. **命令执行与危险检测（已确认）**：由 `ai.allow_command_execution` 控制（默认关闭）；开启后 AI 自检危险并给出理由，本地 `policy` 正则做硬兜底。注意不能只依赖模型判断；`defaultDangerousRules` 需扩展并按命令类别逐条写测试，避免误伤只读命令。详见 8.1 节。
6. **记住审批（已确认）**：粒度为工具类型，仅本次解锁会话有效，锁屏即清除；`ApprovalAlways` 也只按工具类型且可随时撤销。`policy` 需补一个会话级记忆表（工具 → 决策），随 `runtime.close()` 清空。
7. **Wails 事件流**：delta 需合并（30–50ms 刷一次）并带 `turnID` 防串流；事件是 fire-and-forget，审批/完成/错误等关键状态不能只靠事件，需有可查询的绑定状态。
8. **前端契约需先改**：`stores/ai.ts` 的 `AiApi.run(prompt, ...)` 目前只接受单字符串，没有历史、附件、hostID、paneID。接入真实 API 前先扩展，成本最低。
9. **工作树状态**：仓库已有大量未提交改动（RDP、图标、前端等）。`docs/ai-plan.md`、3 个 ADR 与 README 链接建议单独提交，避免混入。
10. **质量门禁**：按 `docs/coding-standards.md`，主要流程必须有测试、覆盖率 ≥80%、含 goroutine 的包过 goleak。Provider 的 SSE 解析、取消、超时、上下文压缩都要用 `httptest`/fake 测试，不依赖真实模型。

---

## 13. 参考资料（业界公开实践）

- Anthropic：《Effective context engineering for AI agents》——上下文工程、compaction、just-in-time context。
- LangChain：《Context Engineering for AI Agents》——Write / Select / Compress / Isolate 四操作。
- Manus：《Context Engineering for AI Agents: Lessons from Building Manus》——KV-cache、mask 而非删除、filesystem memory、todo .recitation。
- Chroma：《Context Rot》——长上下文导致性能退化。
- Cognition：《Don't Build Multi-Agents》——上下文共享与隐式决策丢失。
- Claude Code 实践：auto-compact、CLAUDE.md 记忆层级、工具输出截断、子 Agent 隔离。
- MemGPT / Letta、ACE（Agentic Context Engineering）——分层记忆与防 context collapse 的研究方向。

---

## 14. M6a 任务分解（实施清单）

> 状态：M6a-01～23、M6b（工具/审批/外置结果/压缩/危险规则）、M6c（SFTP 写工具/批量命令+dry-run/加密历史/摘要编辑）、M6d（MCP socket/token/CLI 桥接/主机笔记）已实现；`make verify` 与 `make build` 均通过。Provider 工厂因避免 import cycle 放在 `internal/ai/provider` 子包。

### 14.1 范围与完成标准

M6a 只交付“纯对话 + 命令建议”。**不含**工具注册、审批桥、Compaction、MCP、历史持久化。

完成标准：

- 能新建/编辑/删除 Provider Profile（OpenAI 兼容 / Anthropic）；API Key 加密存 vault，列表只回显掩码；
- 独立 AI 页**只做配置**（Provider CRUD、默认 Profile、云端与预览开关）；
- 流式对话在每个 SSH 连接右侧栏的“AI 助手”Tab 中，按 `paneId` 隔离，支持取消与切换 Profile；
- 模型给出的命令可“插入终端”（写到**该右侧栏对应的 pane**，**不自动执行、不自动回车**）；
- 云端 Profile 发送前弹出预览并经用户确认；
- 上下文满足：System 永不截断、UTF-8 安全、日志保留尾部、附件仅显式选择；
- 全部测试通过 `make verify` 与 `make frontend`，`internal/...` 覆盖率 ≥80%，无真实网络调用。

### 14.2 任务列表

> 按 `docs/coding-standards.md`，**每个任务先写测试再写实现**。依赖顺序见 14.3。

| ID | 任务 | 主要文件 | 验收点 |
|---|---|---|---|
| M6a-01 | 配置类型与校验 | `internal/ai/config.go`、`config_test.go` | `Profile` / `Prefs` 字段完整；BaseURL 仅 https 或 localhost；Key 长度、超时、MaxTokens、ContextWindow、OutputReserve 边界校验 |
| M6a-02 | settings 增加 AI 段 | `internal/settings/settings.go`、`store_test.go` | 默认值 `allow_command_execution=false`、`cloud=false`；老 settings 文件加载后补齐 AI 默认值；`Validate()` 拦截非法值；`CurrentVersion` 保持 1，靠 `Default()` 合并 + `migrate()` 拷贝兼容 |
| M6a-03 | vault Profile CRUD | `internal/app/ai_config.go`、`ai_config_test.go` | bucket `ai/profiles`；列表返回掩码 Key（`HasKey` + 后四位）；新增/更新/删除原子；锁屏报错；日志与返回值不含明文 Key |
| M6a-04 | 上下文基础工具 | `internal/ai/context.go`、`context_test.go` | `EstimateTokens`、`truncateHead/Tail`、`headTail` 的 UTF-8 边界、空串、恰好等于上限、超长 |
| M6a-05 | ContextBuilder | `internal/ai/context.go`、`builder_test.go` | 3 层顺序正确；预算耗尽时 System 仍保留；附件硬上限；云端预览文本；附件与消息均脱敏 |
| M6a-06 | Orchestrator 去二次截断 | `internal/ai/orchestrator.go`、`orchestrator_test.go` | `Run()` 信任 builder 输出，不再调用会丢 System 的旧截断；原测试迁移到 builder 驱动；delta 合并策略移交 app 层 |
| M6a-07 | Provider 接口升级 | `internal/ai/provider.go` | `Request`/`Result`/`ToolSpec` 定义；fake provider 驱动 Orchestrator 测试 |
| M6a-08 | OpenAI 兼容适配器 | `internal/ai/openai/client.go` | `httptest` SSE 流、取消、超时、429 重试、非法 JSON、tool_calls 解析（M6a 不用但先支持） |
| M6a-09 | Anthropic 适配器 | `internal/ai/anthropic/client.go` | `messages` stream、`system` 字段、`content_block_delta`、`message_stop`、usage 解析 |
| M6a-10 | Provider 工厂 | `internal/ai/provider/factory.go` | 按 `Profile.Kind` 构造；未知类型报错；放在子包避免与 `ai` 包循环依赖 |
| M6a-11 | App AI Service API | `internal/app/ai.go`、`ai_test.go` | `AIChat(turnID,paneID,prompt,attachments,consent)` / `AICancel` / `AIConfigList/Save/Delete`；turn registry 可取消；`ai:event` 同时带 `turn_id` 与 `pane_id` 以便按连接路由；delta 按 40ms 合并；锁屏返回明确错误 |
| M6a-12 | runtime 装配与清理 | `internal/app/runtime.go` | `bind()` 加载 profiles 并构造 Orchestrator；`close()` 取消全部 turn、清空 provider/上下文；`goleak` 通过 |
| M6a-13 | 云端预览同意 | `internal/app/ai.go` | 云端未同意返回 `ErrConsentRequired` + preview 文本；同意后继续；同一 turn 只询问一次 |
| M6a-14 | 生成 bindings | `build/Taskfile.yml` 的 `generate:bindings` | `frontend/bindings/.../internal/app` 出现新方法与模型类型 |
| M6a-15 | 前端 ai store（按 paneId 隔离） | `frontend/src/stores/ai.ts`、`ai.test.ts` | 会话状态按 `paneId` 分 key；事件按 `pane_id` + `turn_id` 路由；`run/cancel/profile CRUD`；错误与 busy 状态 |
| M6a-16 | 前端全局装配 | `frontend/src/App.vue` | `onMounted` 调用 `setApi`；锁屏后 AI 状态清空；切换视图不影响右侧栏流 |
| M6a-17 | 右侧栏 Tab 容器 | `frontend/src/components/RightPanel.vue`、`WorkspaceView.vue` | “命令历史 / AI 助手”两个 Tab；宽度/折叠逻辑从 `CommandHistoryPanel` 迁入并沿用原 localStorage key；活动 Tab 持久化；拖动/折叠仍冻结终端布局 |
| M6a-18 | 命令历史内容化 | `frontend/src/components/CommandHistoryPanel.vue` | 去掉 aside/宽度/折叠；保留列表、清空、点击写回；由 `RightPanel` 传入 `paneId` / `hostId` |
| M6a-19 | AI 配置页 | `frontend/src/components/AiPanel.vue` | 只做 Provider CRUD、默认 Profile、云端开关、预览开关、`allow_command_execution` 占位（禁用并标注“M6b 生效”）；不再承载对话 |
| M6a-20 | 右侧栏 AI 对话 | `frontend/src/components/AiConversation.vue` | 按 `paneId` / `hostId` 隔离；流式、取消、错误、Profile 选择、附件控件 |
| M6a-21 | 命令插入本窗格 | `frontend/src/lib/terminalInput.ts`、`AiConversation.vue` | base64 编码复用 `TerminalPane` 逻辑；写入**当前右侧栏对应 pane**（不依赖全局 `focusedPaneId`）；不自动回车 |
| M6a-22 | 附件控制 | `frontend/src/stores/ai.ts`、`internal/app/api.go` | 显式“附加终端选区/最近 N 行”；后端复用 `TerminalScrollback`；长度与行数上限；请求里标注来源 |
| M6a-23 | 质量门禁 | `make verify`、`make frontend` | 覆盖率 ≥80%、`goleak`、无真实网络、前端 lint/test/build 全绿 |

### 14.3 依赖关系

```
M6a-01/02/03（配置与存储）
        │
        ▼
M6a-04/05/06（上下文） ──▶ M6a-07/08/09/10（Provider）
                                   │
                                   ▼
                    M6a-11/12/13（App API 与事件）
                                   │
                                   ▼
                    M6a-14（bindings） ──▶ M6a-15..22（前端）
                                   │
                                   ▼
                              M6a-23（门禁）
```

### 14.4 每个任务的测试要求

- Provider：`httptest` 模拟 SSE，不连真实模型；覆盖取消、超时、限流、畸形响应。
- 上下文：覆盖 UTF-8 多字节截断、预算边界、System 保留、附件上限、脱敏。
- App Service：用 fake provider + capture `Emit`，覆盖锁屏、并发 turn、取消、同意流程。
- 前端：Vitest 覆盖 store 状态机（含按 `paneId` 隔离与事件路由）；组件至少覆盖发送/取消/插入按钮的调用参数。
- 右侧栏：测试 Tab 切换、活动 Tab 持久化、拖动/折叠后 xterm 只收到一次最终 resize；AI 对话切换 pane 后不串流。
- 所有 goroutine 相关包过 `goleak`；无界输入与缓冲必须有硬上限。
- 工具结果外置的句柄必须写进消息（`result_id`）：观察掩码占位符用该句柄，不能用 `tool_call_id`；句柄不存在时 `read_tool_result` / `search_tool_result` 返回可恢复的 JSON 错误结果，不能让整轮对话失败。可用 `list_tool_results` 列出有效句柄。

---

## 15. 前端依赖（Markdown 渲染）

按 `docs/coding-standards.md`，新增依赖说明如下：

| 依赖 | 版本 | 用途 | 许可证 | 维护状态 |
|---|---|---|---|---|
| `marked` | 18.3.0 | 把模型输出的 Markdown 解析为 HTML | MIT | 活跃维护 |
| `dompurify` | 3.5.0 | 对解析后的 HTML 做净化，防止模型输出中的 XSS | Apache-2.0 / MPL-2.0 | 活跃维护 |

模型输出视为不可信数据：先 `marked.parse`，再 `DOMPurify.sanitize`，最后才通过 `v-html` 渲染；用户消息始终按纯文本渲染。对话界面采用气泡式布局，助手消息渲染 Markdown，用户消息右对齐，工具/审批/同意以独立卡片展示。
