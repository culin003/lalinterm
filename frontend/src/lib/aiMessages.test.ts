import { describe, expect, it } from 'vitest'

import type { AiEvent } from '../stores/ai'
import { foldAiEvents } from './aiMessages'

function event(id: number, type: AiEvent['type'], text = ''): AiEvent {
  return { id, type, text, at: id }
}

describe('foldAiEvents', () => {
  it('merges streamed deltas into one assistant message', () => {
    const messages = foldAiEvents([
      event(1, 'user', 'question'),
      event(2, 'delta', 'hello '),
      event(3, 'delta', 'world'),
      event(4, 'done'),
    ])
    expect(messages).toEqual([
      { id: 1, role: 'user', text: 'question', at: 1 },
      { id: 2, role: 'assistant', text: 'hello world', at: 3 },
    ])
  })

  it('hides tool activity and keeps the answer as one message', () => {
    const messages = foldAiEvents([
      event(1, 'user', 'check disk'),
      event(2, 'delta', 'looking'),
      event(3, 'tool_call', 'exec_command'),
      event(4, 'tool_result', 'output'),
      event(5, 'tool_ui', ''),
      event(6, 'approval'),
      event(7, 'delta', ' done'),
    ])
    expect(messages).toEqual([
      { id: 1, role: 'user', text: 'check disk', at: 1 },
      { id: 2, role: 'assistant', text: 'looking done', at: 7 },
    ])
  })

  it('still shows errors and splits answers after them', () => {
    const messages = foldAiEvents([
      event(1, 'delta', 'first'),
      event(2, 'error', 'provider failed'),
      event(3, 'delta', 'second'),
    ])
    expect(messages.map((message) => message.role)).toEqual(['assistant', 'error', 'assistant'])
    expect(messages[1]?.text).toBe('provider failed')
  })
})
