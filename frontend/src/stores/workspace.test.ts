import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import type { LayoutNode, Pane, Workspace } from '../workspace/layout'
import { paneIds } from '../workspace/layout'
import { useWorkspaceStore, type WorkspaceApi } from './workspace'

function memoryApi() {
  let saved: Workspace | null = null
  let fail = false
  const api: WorkspaceApi = {
    async load() {
      if (fail) throw new Error('load failed')
      return {
        version: 1,
        active_tab_id: '',
        tabs: [],
      }
    },
    async save(workspace) {
      if (fail) throw new Error('save failed')
      saved = JSON.parse(JSON.stringify(workspace)) as Workspace
    },
  }
  return {
    api,
    get saved() {
      return saved
    },
    setFail(value: boolean) {
      fail = value
    },
  }
}

describe('workspace store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('loads a workspace through the injected API', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    await store.load()

    expect(store.loading).toBe(false)
    expect(store.error).toBe('')
    expect(store.workspace.tabs).toHaveLength(0)
  })

  it('reports load failures and falls back to an empty workspace', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    memory.setFail(true)
    store.setApi(memory.api)

    await store.load()

    expect(store.error).toBe('load failed')
    expect(store.workspace.tabs).toHaveLength(0)
  })

  it('creates tabs and persists them', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    await store.load()

    store.createTab('Production', 'host-1')
    await store.saveNow()

    expect(store.workspace.tabs).toHaveLength(1)
    expect(store.workspace.active_tab_id).toBe(store.workspace.tabs[0]?.id)
    expect(memory.saved).toEqual(JSON.parse(JSON.stringify(store.workspace)))

    const tabId = store.workspace.tabs[0]?.id ?? ''
    store.rename(tabId, 'Renamed')
    store.activate(tabId)
    expect(store.workspace.tabs[0]?.title).toBe('Renamed')
    expect(store.workspace.active_tab_id).toBe(tabId)
  })

  it('splits panes and reconnects them', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    await store.load()
    store.createTab('main', 'host-1')

    const tab = store.workspace.tabs[0]
    const pane = tab?.layout.pane?.id ?? ''
    store.split(tab?.id ?? '', pane, 'horizontal')

    // The store replaces the tree, so read it from the store again.
    const current = store.workspace.tabs[0]?.layout
    const ids = current ? paneIds(current) : []
    expect(ids).toHaveLength(2)

    store.markRestarted()
    const restarted = store.workspace.tabs[0]?.layout
    expect(
      ids.every((id) => {
        const pane = restarted
        const found = findPane(pane, id)
        return found?.disconnected === true
      }),
    ).toBe(true)

    store.reconnect(tab?.id ?? '', ids[0] ?? '')
    const after = store.workspace.tabs[0]?.layout
    expect(findPane(after, ids[0] ?? '')?.disconnected).toBe(false)
    await store.saveNow()
    expect(memory.saved).toEqual(JSON.parse(JSON.stringify(store.workspace)))
  })

  it('closes panes and tabs', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    await store.load()
    store.createTab('main', '')

    const tabId = store.workspace.tabs[0]?.id ?? ''
    const paneId = store.workspace.tabs[0]?.layout.pane?.id ?? ''
    store.closeSplitPane(tabId, paneId)
    expect(store.workspace.tabs).toHaveLength(0)
  })

  it('reports save failures', async () => {
    const store = useWorkspaceStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    await expect(store.saveNow()).rejects.toThrow('save failed')
  })
})

function findPane(node: LayoutNode | undefined, id: string): Pane | undefined {
  if (!node) return undefined
  if (node.pane?.id === id) return node.pane
  for (const child of node.children ?? []) {
    const found: Pane | undefined = findPane(child, id)
    if (found) return found
  }
  return undefined
}
