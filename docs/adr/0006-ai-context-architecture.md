# ADR 0006: AI 上下文采用 3 层 + 2 机制 + 1 预算

- 状态：已接受
- 日期：2026-11-24
- 相关：[AI 接入与上下文工程方案](../ai-plan.md)、[设计文档 6.9](../design.md)、[ADR 0003](0003-resource-bounds.md)

## 背景

`internal/ai/orchestrator.go` 当前唯一的上下文逻辑是 `SanitizeMessages()`：按字节、从最新往最旧截断，总预算 32KB、单条 8KB。它存在四个硬问题：System Prompt 会被第一个丢掉；字节切片会切坏 UTF-8；截断保留头部而终端日志的错误在尾部；没有 token 概念也没有输出预留。

同时，SSH Agent 的上下文压力主要来自工具输出（一次 `journalctl` 可达数百 KB），而不是聊天历史。设计文档 6.9 要求“只附加用户显式选择的内容、不自动发送完整 scrollback、超限截断或摘要、发送前脱敏”。

## 决策

采用 **3 层 + 2 机制 + 1 预算**：

- **3 层**：
  1. 不可变核心（System Prompt + 安全规则 + 工具规则）——永不截断；
  2. 结构化会话状态（goal / hosts / symptoms / evidence / commands / decisions / open_questions / next_steps）；
  3. 近期原文（最近 K 轮消息与工具结果）+ 用户显式附件。
- **2 机制**：
  - 机制 A：工具输出分档（≤4KB 原样，4–64KB 头尾+错误行，>64KB 外置并给句柄），配合 `read_tool_result` / `search_tool_result` 按需读取；观察掩码只保留最近 2–3 个工具结果全文，更早的替换为一行占位符。
  - 机制 B：输入估算超过可用预算 70% 时触发 Compaction；从**原始消息**生成结构化摘要，保留最近 4 轮原文；摘要失败时走确定性 fallback（抽取最后 N 条命令及退出码、错误行、主机名、首个用户目标）。
- **1 预算**：`ContextWindow - OutputReserve - SafetyMargin(10%)`，按层设上限（如附件最多 16k），128k 模型也不填满。

其他约束：

- 附件只来自用户显式选择（终端选区、最近 N 行、文件片段），不自动读取完整 scrollback；用不可信标记包裹。
- 截断必须 UTF-8 安全；日志保留尾部，命令输出保留头尾。
- v1 用启发式 token 估算（`ascii/3 + cjk`）+ 20% 安全余量，不引入 tokenizer 依赖；Profile 可配 `context_window` / `output_reserve`。
- System Prompt 保持稳定，消息 append-only，兼容 Prompt caching。
- **不做**：RAG / 向量库、LLMLingua 等学习式压缩、多 Agent 共享上下文、KV cache 压缩。超大日志分析用独立“摘要工具”而非完整子 Agent。

## 理由

- SSH 场景的主要矛盾是工具输出体积，优先治理工具输出比压缩聊天记录收益高得多。
- 观察掩码保留“发生过什么”的证据，且维持稳定前缀；外置存储让模型按需取细节，兼顾 token 与可回溯性。
- 结构化摘要对本地小模型更友好，也能防止“写得简洁”丢掉命令、路径、错误码。
- 从原始消息重新摘要可避免 context collapse；原文留存满足审计与可回溯要求。
- 不引入学习式压缩是因为它会误删命令、路径、错误码，不可解释，违反安全默认。

## 后果

### 正面

- System Prompt 永不丢失，解决当前实现最危险的问题。
- 工具输出不再无界挤占上下文，本地小模型也能稳定工作。
- 摘要可校验、可 fallback、可展示给用户编辑。

### 负面 / 需要接受

- 需要额外实现 `ToolResultStore`、掩码、Compaction 与附件预览，M6b 范围变大。
- 启发式估算在小窗口模型上仍有溢出风险，必要时需引入 tokenizer。
- 结构化状态是一套自定义 schema，与 Provider 无关，需自行维护。

## 验收

- 单元测试覆盖：UTF-8 边界截断、日志头尾保留、System 在预算耗尽时仍保留、观察掩码只保留最近 N 个。
- Compaction 测试：从原始消息摘要、确定性 fallback、摘要脱敏、摘要长度上限。
- 上下文占用率与 Compaction 次数纳入验收指标（只记元数据，不记内容）。
