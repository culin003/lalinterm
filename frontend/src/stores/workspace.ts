import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Workspace as GeneratedWorkspace } from '@bindings/github.com/cooper/lalinterm/internal/workspace'
import { defineStore } from 'pinia'
import { ref } from 'vue'

import {
  addSftpTab,
  addTab,
  closePane,
  emptyWorkspace,
  markAllDisconnected,
  removeTab,
  renameTab,
  setActiveTab,
  setPaneDisconnected,
  setRatio,
  splitPane,
  type SplitDirection,
  type Tab,
  type Workspace,
} from '../workspace/layout'

export interface WorkspaceApi {
  load(): Promise<Workspace>
  save(workspace: Workspace): Promise<void>
}

function normalizeWorkspace(value: unknown): Workspace {
  const source = (value ?? {}) as Partial<Workspace>
  const tabs = Array.isArray(source.tabs) ? source.tabs : []
  return {
    version: source.version ?? 1,
    active_tab_id: source.active_tab_id,
    tabs: JSON.parse(JSON.stringify(tabs)) as Tab[],
  }
}

export const wailsWorkspaceApi: WorkspaceApi = {
  async load() {
    return normalizeWorkspace(await AppService.WorkspaceLoad())
  },
  async save(workspace) {
    await AppService.WorkspaceSave(workspace as unknown as GeneratedWorkspace)
  },
}

export const useWorkspaceStore = defineStore('workspace', () => {
  const workspace = ref<Workspace>(emptyWorkspace())
  const loading = ref(false)
  const error = ref('')

  let api: WorkspaceApi = wailsWorkspaceApi
  let saveTimer: ReturnType<typeof setTimeout> | null = null

  function setApi(next: WorkspaceApi): void {
    api = next
  }

  function handleError(cause: unknown): void {
    error.value = cause instanceof Error ? cause.message : String(cause)
  }

  async function load(): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      workspace.value = normalizeWorkspace(await api.load())
    } catch (cause) {
      handleError(cause)
      workspace.value = emptyWorkspace()
    } finally {
      loading.value = false
    }
  }

  async function saveNow(): Promise<void> {
    await api.save(workspace.value)
  }

  function scheduleSave(): void {
    if (saveTimer !== null) clearTimeout(saveTimer)
    saveTimer = setTimeout(() => {
      saveTimer = null
      void saveNow().catch(handleError)
    }, 250)
  }

  function apply(next: Workspace): void {
    workspace.value = next
    error.value = ''
    scheduleSave()
  }

  function createTab(title: string, hostId: string): Tab | null {
    try {
      const next = addTab(workspace.value, title, hostId)
      apply(next.workspace)
      return next.tab
    } catch (cause) {
      handleError(cause)
      return null
    }
  }

  function createSftpTab(title: string, hostId: string): Tab | null {
    try {
      const next = addSftpTab(workspace.value, title, hostId)
      apply(next.workspace)
      return next.tab
    } catch (cause) {
      handleError(cause)
      return null
    }
  }

  function closeTab(tabId: string): void {
    apply(removeTab(workspace.value, tabId))
  }

  function rename(tabId: string, title: string): void {
    apply(renameTab(workspace.value, tabId, title))
  }

  function activate(tabId: string): void {
    workspace.value = setActiveTab(workspace.value, tabId)
    scheduleSave()
  }

  function split(tabId: string, paneId: string, direction: SplitDirection): void {
    try {
      apply(splitPane(workspace.value, tabId, paneId, direction))
    } catch (cause) {
      handleError(cause)
    }
  }

  function closeSplitPane(tabId: string, paneId: string): void {
    apply(closePane(workspace.value, tabId, paneId))
  }

  function resizeSplit(tabId: string, splitId: string, ratio: number): void {
    apply(setRatio(workspace.value, tabId, splitId, ratio))
  }

  function markRestarted(): void {
    workspace.value = markAllDisconnected(workspace.value)
  }

  function reconnect(tabId: string, paneId: string): void {
    workspace.value = setPaneDisconnected(workspace.value, tabId, paneId, false)
    scheduleSave()
  }

  return {
    workspace,
    loading,
    error,
    setApi,
    load,
    saveNow,
    createTab,
    createSftpTab,
    closeTab,
    rename,
    activate,
    split,
    closeSplitPane,
    resizeSplit,
    markRestarted,
    reconnect,
  }
})
