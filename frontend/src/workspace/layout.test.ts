import { describe, expect, it } from 'vitest'

import type { SplitDirection } from './layout'
import {
  addTab,
  closePane,
  countPanes,
  emptyWorkspace,
  findNode,
  markAllDisconnected,
  paneIds,
  removeTab,
  renameTab,
  setActiveTab,
  setPaneDisconnected,
  setRatio,
  splitPane,
} from './layout'

function ids(): () => string {
  let counter = 0
  return () => `id-${++counter}`
}

describe('workspace layout', () => {
  it('adds and activates tabs', () => {
    const factory = ids()
    const first = addTab(emptyWorkspace(), 'prod', 'host-1', factory)
    expect(first.tab.title).toBe('prod')
    expect(first.workspace.active_tab_id).toBe(first.tab.id)
    expect(paneIds(first.tab.layout)).toHaveLength(1)

    const second = addTab(first.workspace, '  ', 'host-2', factory)
    expect(second.tab.title).toBe('host-2')
    expect(second.workspace.tabs).toHaveLength(2)
    expect(second.workspace.active_tab_id).toBe(second.tab.id)
  })

  it('renames, activates, and removes tabs', () => {
    const factory = ids()
    const a = addTab(emptyWorkspace(), 'a', '', factory)
    const b = addTab(a.workspace, 'b', '', factory)

    let ws = setActiveTab(b.workspace, a.tab.id)
    expect(ws.active_tab_id).toBe(a.tab.id)
    ws = renameTab(ws, b.tab.id, 'renamed')
    expect(ws.tabs[1]?.title).toBe('renamed')
    expect(renameTab(ws, b.tab.id, '  ').tabs[1]?.title).toBe('renamed')

    ws = removeTab(ws, a.tab.id)
    expect(ws.tabs).toHaveLength(1)
    expect(ws.active_tab_id).toBe(b.tab.id)
    expect(removeTab(ws, 'missing').tabs).toHaveLength(1)
  })

  it('splits and closes panes', () => {
    const factory = ids()
    const added = addTab(emptyWorkspace(), 'main', '', factory)
    const original = added.tab.layout.pane?.id ?? ''

    let ws = splitPane(added.workspace, added.tab.id, original, 'vertical', factory)
    const split = ws.tabs[0]?.layout
    expect(split?.kind).toBe('split')
    expect(split?.direction).toBe('vertical')
    expect(split?.ratio).toBe(0.5)
    const panes = paneIds(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' })
    expect(panes).toHaveLength(2)

    ws = setRatio(ws, added.tab.id, split?.id ?? '', 2)
    expect(ws.tabs[0]?.layout.ratio).toBe(0.9)
    ws = setRatio(ws, added.tab.id, split?.id ?? '', -1)
    expect(ws.tabs[0]?.layout.ratio).toBe(0.1)

    const newPane = panes[1] ?? ''
    ws = closePane(ws, added.tab.id, newPane)
    expect(countPanes(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' })).toBe(1)
    expect(ws.tabs[0]?.layout.pane?.id).toBe(original)

    const closed = closePane(ws, added.tab.id, original)
    expect(closed.tabs).toHaveLength(0)
    expect(closed.active_tab_id).toBe('')
  })

  it('handles nested splits', () => {
    const factory = ids()
    const added = addTab(emptyWorkspace(), 'nested', '', factory)
    const first = added.tab.layout.pane?.id ?? ''

    let ws = splitPane(added.workspace, added.tab.id, first, 'horizontal', factory)
    const second = paneIds(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' })[1] ?? ''
    ws = splitPane(ws, added.tab.id, second, 'vertical', factory)

    expect(countPanes(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' })).toBe(3)
    const found = findNode(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' }, second)
    expect(found?.path).toHaveLength(2)

    ws = closePane(ws, added.tab.id, second)
    expect(countPanes(ws.tabs[0]?.layout ?? { id: '', kind: 'pane' })).toBe(2)
  })

  it('tracks disconnected state after restart', () => {
    const factory = ids()
    const added = addTab(emptyWorkspace(), 'main', '', factory)
    const split = splitPane(
      added.workspace,
      added.tab.id,
      added.tab.layout.pane?.id ?? '',
      'horizontal',
      factory,
    )
    const restored = markAllDisconnected(split)
    const panes = paneIds(restored.tabs[0]?.layout ?? { id: '', kind: 'pane' })

    expect(
      panes.every(
        (id) =>
          findNode(restored.tabs[0]?.layout ?? { id: '', kind: 'pane' }, id)?.node.pane
            ?.disconnected,
      ),
    ).toBe(true)

    const reconnected = setPaneDisconnected(restored, added.tab.id, panes[0] ?? '', false)
    expect(
      findNode(reconnected.tabs[0]?.layout ?? { id: '', kind: 'pane' }, panes[0] ?? '')?.node.pane
        ?.disconnected,
    ).toBe(false)
  })

  it('ignores invalid operations', () => {
    const factory = ids()
    const added = addTab(emptyWorkspace(), 'main', '', factory)
    const tabId = added.tab.id
    const paneId = added.tab.layout.pane?.id ?? ''

    expect(() => splitPane(added.workspace, 'missing', paneId, 'horizontal', factory)).toThrow()
    expect(() => splitPane(added.workspace, tabId, 'missing', 'horizontal', factory)).toThrow()
    expect(() =>
      splitPane(added.workspace, tabId, paneId, 'diagonal' as SplitDirection, factory),
    ).toThrow()
    expect(closePane(added.workspace, 'missing', paneId).tabs).toHaveLength(1)
    expect(setActiveTab(added.workspace, 'missing').active_tab_id).toBe(tabId)
    expect(setRatio(added.workspace, tabId, 'missing', 0.5).tabs[0]?.layout.ratio).toBeUndefined()
  })
})
