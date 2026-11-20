import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import { useAiStore, type AiApi, type AiToolCall } from './ai'

describe('ai store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('streams events and reports errors', async () => {
    const store = useAiStore()
    const api: AiApi = {
      async run(prompt, onEvent) {
        onEvent({ type: 'delta', text: `reply:${prompt}` })
        onEvent({ type: 'done', text: '' })
      },
    }
    store.setApi(api)

    await store.send('hello')

    expect(store.events.map((event) => event.type)).toEqual(['tool_call', 'delta', 'done'])
    expect(store.busy).toBe(false)
    expect(store.error).toBe('')

    store.setApi({
      async run() {
        throw new Error('model failed')
      },
    })
    await store.send('again')
    expect(store.error).toBe('model failed')
  })

  it('waits for tool approval', async () => {
    const store = useAiStore()
    let approved = false
    store.setApi({
      async run(_prompt, _onEvent, askApproval) {
        const call: AiToolCall = { name: 'shell', input: '{}' }
        approved = await askApproval(call)
      },
    })

    const running = store.send('run tool')
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(store.pending).toHaveLength(1)
    expect(store.pending[0]?.call.name).toBe('shell')

    store.decide(0, true)
    await running
    expect(approved).toBe(true)
    expect(store.pending).toHaveLength(0)
  })

  it('ignores empty prompts and clear resets state', async () => {
    const store = useAiStore()
    store.setApi({
      async run(_prompt, onEvent) {
        onEvent({ type: 'delta', text: 'x' })
      },
    })
    await store.send('  ')
    expect(store.events).toHaveLength(0)

    await store.send('ok')
    expect(store.events.length).toBeGreaterThan(0)
    store.clear()
    expect(store.events).toHaveLength(0)
    expect(store.error).toBe('')
  })
})
