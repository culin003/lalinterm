# ADR 0005: AI Provider 采用 OpenAI 兼容 + Anthropic 双适配器

- 状态：已接受
- 日期：2026-11-24
- 相关：[AI 接入与上下文工程方案](../ai-plan.md)、[设计文档 6.9](../design.md)、[ADR 0003](0003-resource-bounds.md)

## 背景

Lalinterm 的内置 AI 需要连接模型服务。`internal/ai` 已有 `Provider` 接口，但只有文本流式方法 `Stream(ctx, messages, emit)`，无法表达工具调用，也没有任何实现。设计文档 6.9 原计划支持 OpenAI 兼容、Ollama 原生、Anthropic 三类；M6a 需要确定 v1 实际交付哪些适配器，以及密钥、云端数据、依赖策略。

候选方案：

1. 只做 OpenAI 兼容：覆盖最广，但 Anthropic 无法接入。
2. 引入各家官方 SDK：功能完整，但依赖多、体积大，与“优先标准库”的规约冲突。
3. 自研多个适配器：OpenAI 兼容 + Anthropic 两个，用 `net/http` + 手写 SSE；Ollama 通过 OpenAI 兼容端点接入，不做原生适配器。
4. 原生 Ollama 适配器：可访问 `/api/chat` 等专有字段，但维护成本与收益不匹配。

## 决策

- v1 实现 **两个 Provider 适配器**：`internal/ai/openai`（OpenAI 兼容 Chat Completions）与 `internal/ai/anthropic`（Anthropic Messages API）。
- 后续补充：增加 `internal/ai/openairesponses`（OpenAI Responses `/responses` 协议），用于只提供 Responses 端点的模型服务；原有两个适配器不变。
- **不实现原生 Ollama 适配器**；Ollama 的 `/v1/chat/completions` 兼容端点由 OpenAI 适配器覆盖。
- Provider 使用标准库 `net/http` + 手写 SSE 解析，不引入官方 SDK；必须支持 context 取消、超时、重试与速率限制错误。
- `Provider` 接口扩展为接收 `Request`（Model / System / Messages / Tools / MaxTokens / Temperature）并返回 `Result`（Text / ToolCalls / Finish），以支持多轮工具调用。
- Provider Profile：名称、Base URL、API Key、模型、超时、最大 token、自定义 header、代理。**API Key 加密存 vault**，不进日志、不进对话记录。
- **云端 Profile 需显式开启**，发送前展示将要发送的内容并让用户确认；本地端点（含 Ollama 兼容端点）可简化预览。
- System Prompt 保持稳定、消息 append-only、工具顺序确定，为后续 Prompt caching 留出兼容空间。
- MCP 不在 v1，放 M6d（见 ADR 0007）。

## 理由

- OpenAI 兼容协议事实上已成为行业通用面：OpenAI、DeepSeek、vLLM、Ollama `/v1` 都可用一个适配器覆盖。
- Anthropic Messages API 语义不同，单独适配器成本可控，且能覆盖设计文档承诺。
- 标准库实现符合 `docs/coding-standards.md` 的“优先标准库、新增依赖需说明用途/许可证”要求，也避免把 SDK 的传输行为带进有严格资源上限的桌面应用。
- 不默认开启云端是对 README 隐私承诺的延续：用户必须知道内容发往何处。

## 后果

### 正面

- 两个适配器覆盖绝大多数目标模型，依赖面最小。
- Provider 与业务解耦，未来新增适配器不影响 Orchestrator / 工具层。
- 稳定前缀设计为未来降本（Prompt caching）留出空间，不需重构上下文。

### 负面 / 需要接受

- 需要维护两套 SSE / 错误格式解析。
- Ollama 原生字段（如 `think`、keep_alive）无法通过兼容端点使用，需接受功能缺失。
- 无官方 SDK 意味着协议变更需要自行跟进。

## 验收

- `httptest` 覆盖：SSE 流式 delta、`tool_calls` 解析、取消、超时、429 重试、非法 JSON。
- 测试中不得出现真实 API Key；日志与审计不得记录密钥。
- Provider 接口变更须有 fake 实现驱动 Orchestrator 测试（不依赖真实模型）。
