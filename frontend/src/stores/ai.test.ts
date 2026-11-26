import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useAiStore, type AiApi, type AiRunInput } from './ai'

function fakeApi(run?: (input: AiRunInput) => { required: boolean; preview?: string }) {
  const calls: AiRunInput[] = []
  const cancelled: string[] = []
  const cleared: string[] = []
  const approvals: Array<{ id: string; approved: boolean; remember: boolean }> = []
  const api: AiApi = {
    async clearConversation(paneID) {
      cleared.push(paneID)
    },
    async run(input) {
      calls.push(input)
      return run?.(input) ?? { required: false }
    },
    async cancel(turnID) {
      cancelled.push(turnID)
    },
    async respondApproval(id, approved, remember) {
      approvals.push({ id, approved, remember })
    },
    async listProfiles() {
      return []
    },
    async saveProfile(input) {
      return {
        id: 'p1',
        name: input.name,
        kind: input.kind,
        base_url: input.base_url,
        model: input.model,
        timeout_sec: input.timeout_sec,
        max_tokens: input.max_tokens,
        context_window: input.context_window,
        output_reserve: input.output_reserve,
        cloud: input.cloud,
        has_key: Boolean(input.api_key),
      }
    },
    async deleteProfile() {},
    async listHistory() {
      return []
    },
    async deleteHistory() {},
    async clearHistory() {},
    async updateHistorySummary() {},
    async getNote() {
      return ''
    },
    async setNote() {},
  }
  return { api, calls, cancelled, cleared, approvals }
}

describe('ai store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('routes events by pane and turn', async () => {
    const store = useAiStore()
    const { api, calls } = fakeApi()
    store.setApi(api)

    await store.send('pane-1', 'hello', [
      { kind: 'terminal_selection', source: 'pane-1', text: 'selected' },
    ])
    const turn = calls[0]?.turnID ?? ''
    expect(turn).not.toBe('')
    expect(calls[0]?.attachments[0]?.text).toBe('selected')

    store.receiveEvent({ turn_id: turn, pane_id: 'pane-1', type: 'delta', text: 'reply' })
    store.receiveEvent({ turn_id: 'other-turn', pane_id: 'pane-1', type: 'delta', text: 'ignored' })
    store.receiveEvent({ turn_id: turn, pane_id: 'pane-1', type: 'done' })

    const conversation = store.conversations['pane-1']
    expect(conversation?.events.map((event) => event.type)).toEqual(['user', 'delta', 'done'])
    expect(conversation?.events[1]?.text).toBe('reply')
    expect(conversation?.busy).toBe(false)
    expect(store.conversations['pane-2']).toBeUndefined()
  })

  it('requests cloud consent before starting', async () => {
    const store = useAiStore()
    const { api, calls } = fakeApi(() => ({ required: true, preview: 'will send to cloud' }))
    store.setApi(api)

    await store.send('pane-1', 'question')
    expect(store.pendingConsent?.preview).toBe('will send to cloud')
    expect(store.conversations['pane-1']?.busy).toBe(false)

    calls.length = 0
    api.run = vi.fn(async (input: AiRunInput) => {
      calls.push(input)
      return { required: false }
    }) as AiApi['run']

    await store.confirmConsent(true)
    expect(calls[0]?.consent).toBe(true)
    expect(store.pendingConsent).toBeNull()
  })

  it('cancels the active turn', async () => {
    const store = useAiStore()
    const { api, calls, cancelled } = fakeApi()
    store.setApi(api)

    await store.send('pane-1', 'question')
    await store.cancel('pane-1')
    expect(cancelled).toEqual([calls[0]?.turnID])
  })

  it('routes and answers tool approvals', async () => {
    const store = useAiStore()
    const { api, approvals } = fakeApi()
    store.setApi(api)

    store.receiveApproval({
      id: 'ap-1',
      turn_id: 'turn-1',
      pane_id: 'pane-1',
      call: { name: 'exec_command', input: '{"command":"uptime"}', risk: 'low', reason: 'safe' },
    })
    expect(store.approvals['pane-1']).toHaveLength(1)
    expect(store.approvals['pane-1']?.[0]?.call.risk).toBe('low')

    await store.decideApproval('pane-1', 0, true, true)
    expect(approvals).toEqual([{ id: 'ap-1', approved: true, remember: true }])
    expect(store.approvals['pane-1']).toHaveLength(0)
  })

  it('ignores empty prompts and clears one conversation', async () => {
    const store = useAiStore()
    const { api, cleared } = fakeApi()
    store.setApi(api)

    await store.send('pane-1', '  ')
    expect(store.conversations['pane-1']?.events ?? []).toHaveLength(0)

    await store.send('pane-1', 'ok')
    await store.clear('pane-1')
    expect(store.conversations['pane-1']?.events).toHaveLength(0)
    expect(cleared).toEqual(['pane-1'])
  })
})
