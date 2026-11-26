// Pure layout model shared by the Pinia store and tests. It mirrors the Go
// workspace schema; the backend remains the authority for validation.
export type SplitDirection = 'horizontal' | 'vertical'

export type PaneKind = 'terminal' | 'sftp'

export interface Pane {
  id: string
  host_id?: string
  title?: string
  kind?: PaneKind
  disconnected?: boolean
}

export interface LayoutNode {
  id: string
  kind: string
  direction?: SplitDirection
  ratio?: number
  children?: LayoutNode[]
  pane?: Pane
}

export interface Tab {
  id: string
  title: string
  host_id?: string
  layout: LayoutNode
}

export interface Workspace {
  version: number
  active_tab_id?: string
  tabs: Tab[]
}

export type IdFactory = () => string

export const MAX_TABS = 16
export const MAX_PANES = 8

export function emptyWorkspace(): Workspace {
  return { version: 1, tabs: [], active_tab_id: '' }
}

function defaultId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID().replaceAll('-', '')
  }
  return `id-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

function clone(workspace: Workspace): Workspace {
  return JSON.parse(JSON.stringify(workspace)) as Workspace
}

function findTabIndex(workspace: Workspace, tabId: string): number {
  return workspace.tabs.findIndex((tab) => tab.id === tabId)
}

export interface FoundNode {
  node: LayoutNode
  path: number[]
}

export function findNode(root: LayoutNode, id: string): FoundNode | null {
  if (root.id === id || root.pane?.id === id) {
    return { node: root, path: [] }
  }
  for (let index = 0; index < (root.children?.length ?? 0); index += 1) {
    const child = root.children?.[index]
    if (!child) continue
    const found = findNode(child, id)
    if (found) return { node: found.node, path: [index, ...found.path] }
  }
  return null
}

function nodeAt(root: LayoutNode, path: number[]): LayoutNode | null {
  let node = root
  for (const index of path) {
    const child = node.children?.[index]
    if (!child) return null
    node = child
  }
  return node
}

function replaceNode(root: LayoutNode, path: number[], replacement: LayoutNode): void {
  if (path.length === 0) {
    for (const key of Object.keys(root)) {
      delete (root as unknown as Record<string, unknown>)[key]
    }
    Object.assign(root, replacement)
    return
  }
  const [head, ...tail] = path
  const child = head === undefined ? undefined : root.children?.[head]
  if (child) replaceNode(child, tail, replacement)
}

export function paneIds(root: LayoutNode): string[] {
  if (root.pane) return [root.pane.id]
  return (root.children ?? []).flatMap(paneIds)
}

export function countPanes(root: LayoutNode): number {
  return paneIds(root).length
}

export function addTab(
  workspace: Workspace,
  title: string,
  hostId: string,
  factory: IdFactory = defaultId,
  kind?: PaneKind,
): { workspace: Workspace; tab: Tab } {
  const next = clone(workspace)
  if (next.tabs.length >= MAX_TABS) {
    throw new Error('workspace: too many tabs')
  }

  const resolvedTitle = title.trim() || hostId.trim() || '新终端'
  const tab: Tab = {
    id: factory(),
    title: resolvedTitle,
    host_id: hostId,
    layout: {
      id: factory(),
      kind: 'pane',
      pane: {
        id: factory(),
        host_id: hostId,
        title: resolvedTitle,
        ...(kind ? { kind } : {}),
        disconnected: false,
      },
    },
  }

  next.tabs.push(tab)
  next.active_tab_id = tab.id
  return { workspace: next, tab }
}

// SFTP 文件管理 tab：复用同一套布局模型，仅标记 pane 类型。
export function addSftpTab(
  workspace: Workspace,
  title: string,
  hostId: string,
  factory: IdFactory = defaultId,
): { workspace: Workspace; tab: Tab } {
  return addTab(workspace, title, hostId, factory, 'sftp')
}

// 为同一主机的新 tab 生成标题：第一个用原名，后续追加「-序号」。
export function nextTabTitle(tabs: Tab[], hostId: string, hostName: string): string {
  const count = tabs.filter((tab) => tab.host_id === hostId).length
  return count === 0 ? hostName : `${hostName}-${count + 1}`
}

export function removeTab(workspace: Workspace, tabId: string): Workspace {
  const next = clone(workspace)
  const index = findTabIndex(next, tabId)
  if (index < 0) return next

  next.tabs.splice(index, 1)
  if (next.active_tab_id === tabId) {
    next.active_tab_id = next.tabs[Math.min(index, next.tabs.length - 1)]?.id ?? ''
  }
  return next
}

export function renameTab(workspace: Workspace, tabId: string, title: string): Workspace {
  const next = clone(workspace)
  const tab = next.tabs[findTabIndex(next, tabId)]
  if (!tab || title.trim() === '') return next
  tab.title = title
  return next
}

export function setActiveTab(workspace: Workspace, tabId: string): Workspace {
  if (findTabIndex(workspace, tabId) < 0) return workspace
  return { ...workspace, active_tab_id: tabId }
}

export function splitPane(
  workspace: Workspace,
  tabId: string,
  paneId: string,
  direction: SplitDirection,
  factory: IdFactory = defaultId,
): Workspace {
  const next = clone(workspace)
  const tab = next.tabs[findTabIndex(next, tabId)]
  if (!tab) throw new Error('workspace: tab not found')
  if (direction !== 'horizontal' && direction !== 'vertical') {
    throw new Error('workspace: invalid direction')
  }

  const found = findNode(tab.layout, paneId)
  if (!found || found.node.kind !== 'pane' || !found.node.pane) {
    throw new Error('workspace: pane not found')
  }
  if (countPanes(tab.layout) >= MAX_PANES) {
    throw new Error('workspace: too many panes')
  }

  const original = found.node
  const clonePane: Pane = { ...original.pane, id: factory() }
  const split: LayoutNode = {
    id: factory(),
    kind: 'split',
    direction,
    ratio: 0.5,
    children: [
      JSON.parse(JSON.stringify(original)) as LayoutNode,
      { id: clonePane.id, kind: 'pane', pane: clonePane },
    ],
  }

  replaceNode(tab.layout, found.path, split)
  return next
}

export function closePane(workspace: Workspace, tabId: string, paneId: string): Workspace {
  const next = clone(workspace)
  const index = findTabIndex(next, tabId)
  const tab = next.tabs[index]
  if (!tab) return next

  const found = findNode(tab.layout, paneId)
  if (!found) return next
  if (found.path.length === 0) return removeTab(next, tabId)

  const parentPath = found.path.slice(0, -1)
  const parent = nodeAt(tab.layout, parentPath)
  const childIndex = found.path.at(-1)
  if (
    !parent ||
    parent.kind !== 'split' ||
    childIndex === undefined ||
    parent.children?.length !== 2
  ) {
    return next
  }
  const sibling = parent.children[1 - childIndex]
  if (!sibling) return next

  replaceNode(tab.layout, parentPath, sibling)
  return next
}

export function setRatio(
  workspace: Workspace,
  tabId: string,
  splitId: string,
  ratio: number,
): Workspace {
  const next = clone(workspace)
  const tab = next.tabs[findTabIndex(next, tabId)]
  if (!tab) return next

  const found = findNode(tab.layout, splitId)
  if (!found || found.node.kind !== 'split') return next
  found.node.ratio = Math.min(0.9, Math.max(0.1, ratio))
  return next
}

export function markAllDisconnected(workspace: Workspace): Workspace {
  const next = clone(workspace)
  const walk = (node: LayoutNode): void => {
    if (node.pane) node.pane.disconnected = true
    node.children?.forEach(walk)
  }
  next.tabs.forEach((tab) => walk(tab.layout))
  return next
}

export function setPaneDisconnected(
  workspace: Workspace,
  tabId: string,
  paneId: string,
  disconnected: boolean,
): Workspace {
  const next = clone(workspace)
  const tab = next.tabs[findTabIndex(next, tabId)]
  if (!tab) return next
  const found = findNode(tab.layout, paneId)
  if (found?.node.pane) found.node.pane.disconnected = disconnected
  return next
}
