import type { AiEvent, AiEventType } from '../stores/ai'

export type ChatRole = 'user' | 'assistant' | 'error'

export interface ChatMessage {
  id: number
  role: ChatRole
  text: string
  at: number
}

// 工具调用、工具结果、客户端提示和审批事件不进入对话流：审批由审批卡片承载，
// 片段建议由建议卡片承载，其余只记审计日志。
const hiddenEvents: ReadonlySet<AiEventType> = new Set([
  'tool_call',
  'tool_result',
  'tool_ui',
  'approval',
])

export function foldAiEvents(events: AiEvent[]): ChatMessage[] {
  const out: ChatMessage[] = []
  let assistant: ChatMessage | null = null
  for (const event of events) {
    if (event.type === 'done' || hiddenEvents.has(event.type)) continue
    if (event.type === 'user') {
      assistant = null
      out.push({ id: event.id, role: 'user', text: event.text, at: event.at })
      continue
    }
    if (event.type === 'delta') {
      if (!assistant) {
        assistant = { id: event.id, role: 'assistant', text: '', at: event.at }
        out.push(assistant)
      }
      assistant.text += event.text
      assistant.at = event.at
      continue
    }
    assistant = null
    out.push({ id: event.id, role: 'error', text: event.text, at: event.at })
  }
  return out
}
