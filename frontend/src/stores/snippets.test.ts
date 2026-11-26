import { Scope } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import type { Snippet } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import { useSnippetsStore, type SnippetApi } from './snippets'

function snippet(overrides: Partial<Snippet> = {}): Snippet {
  return {
    id: 's1',
    name: '重启服务',
    body: 'systemctl restart ${service}',
    scope: Scope.ScopeGlobal,
    order: 0,
    created_at: 0,
    updated_at: 0,
    use_count: 0,
    ...overrides,
  }
}

function memoryApi() {
  const items: Snippet[] = []
  let fail = false
  let decision = 'allow'
  const reorderCalls: string[][] = []
  const exportCalls: string[] = []
  const api: SnippetApi = {
    async list() {
      if (fail) throw new Error('list failed')
      return [...items]
    },
    async create(input) {
      if (fail) throw new Error('create failed')
      const saved = { ...input, id: input.id || `s${items.length + 1}` }
      items.push(saved)
      return saved
    },
    async update(input) {
      if (fail) throw new Error('update failed')
      return input
    },
    async remove(id) {
      if (fail) throw new Error('remove failed')
      const index = items.findIndex((item) => item.id === id)
      if (index >= 0) items.splice(index, 1)
    },
    async recordUse() {
      if (fail) throw new Error('record failed')
    },
    async reorder(ids) {
      if (fail) throw new Error('reorder failed')
      reorderCalls.push([...ids])
    },
    async checkCommand() {
      if (fail) throw new Error('check failed')
      return decision
    },
    async exportToFile(path) {
      if (fail) throw new Error('export failed')
      exportCalls.push(path)
    },
    async importFromFile() {
      if (fail) throw new Error('import failed')
      items.push(snippet({ id: `s${items.length + 1}` }))
      return { added: 1, replaced: 0 }
    },
  }
  return {
    api,
    items,
    reorderCalls,
    exportCalls,
    setFail: (value: boolean) => (fail = value),
    setDecision: (value: string) => (decision = value),
  }
}

describe('snippets store', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('loads snippets and only fetches once', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.items.push(snippet())

    await store.ensureLoaded()
    await store.ensureLoaded()

    expect(store.snippets).toHaveLength(1)
    expect(store.loading).toBe(false)
  })

  it('creates and refreshes the list', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    const saved = await store.create(snippet({ id: '' }))

    expect(saved?.id).toBe('s1')
    expect(store.snippets).toHaveLength(1)
    expect(store.error).toBe('')
  })

  it('reports load failures without throwing', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    expect(await store.create(snippet())).toBeNull()
    expect(store.error).toBe('create failed')
  })

  it('defaults to deny when the policy check fails', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    expect(await store.checkCommand('rm -rf /')).toBe('deny')
    expect(store.error).toBe('check failed')
  })

  it('passes through a confirm decision', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setDecision('confirm')

    expect(await store.checkCommand('systemctl restart nginx')).toBe('confirm')
  })

  it('forwards a reorder request and refreshes', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    await store.reorder(['b', 'a'])

    expect(memory.reorderCalls).toEqual([['b', 'a']])
    expect(store.error).toBe('')
  })

  it('forwards an export request to the chosen path', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    expect(await store.exportToFile('/tmp/snippets.json')).toBe(true)
    expect(memory.exportCalls).toEqual(['/tmp/snippets.json'])
    expect(store.error).toBe('')
  })

  it('imports from a file and refreshes the list', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    const result = await store.importFromFile('/tmp/snippets.json')

    expect(result).toEqual({ added: 1, replaced: 0 })
    expect(store.snippets).toHaveLength(1)
    expect(store.error).toBe('')
  })

  it('reports import failures without throwing', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    expect(await store.importFromFile('/tmp/snippets.json')).toBeNull()
    expect(store.error).toBe('import failed')
  })

  it('filters snippets by scope', async () => {
    const store = useSnippetsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.items.push(
      snippet({ id: 'g', scope: Scope.ScopeGlobal }),
      snippet({ id: 'h', scope: Scope.ScopeHost, scope_ref: 'host-1' }),
      snippet({ id: 't', scope: Scope.ScopeTag, scope_ref: 'prod' }),
      snippet({ id: 'other', scope: Scope.ScopeHost, scope_ref: 'host-2' }),
    )
    await store.load()

    const ids = store.forHost('host-1', ['Prod', 'web']).map((item) => item.id)
    expect(ids).toEqual(['g', 'h', 't'])
  })
})
