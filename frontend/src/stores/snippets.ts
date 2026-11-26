import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { Scope } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import type { ImportResult, Snippet } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import { defineStore } from 'pinia'
import { ref } from 'vue'

/** Decision returned by the shared dangerous-command policy engine. */
export type CommandDecision = 'allow' | 'confirm' | 'deny'

export interface SnippetApi {
  list(): Promise<Snippet[]>
  create(input: Snippet): Promise<Snippet>
  update(input: Snippet): Promise<Snippet>
  remove(id: string): Promise<void>
  recordUse(id: string): Promise<void>
  reorder(ids: string[]): Promise<void>
  checkCommand(body: string): Promise<string>
  exportToFile(path: string): Promise<void>
  importFromFile(path: string): Promise<ImportResult>
}

export const wailsSnippetApi: SnippetApi = {
  async list() {
    return (await AppService.SnippetList()) ?? []
  },
  async create(input) {
    return await AppService.SnippetCreate(input)
  },
  async update(input) {
    return await AppService.SnippetUpdate(input)
  },
  async remove(id) {
    await AppService.SnippetDelete(id)
  },
  async recordUse(id) {
    await AppService.SnippetRecordUse(id)
  },
  async reorder(ids) {
    await AppService.SnippetReorder(ids)
  },
  async checkCommand(body) {
    return await AppService.SnippetCheckCommand(body)
  },
  async exportToFile(path) {
    await AppService.SnippetExportToFile(path)
  },
  async importFromFile(path) {
    return await AppService.SnippetImportFromFile(path)
  },
}

// Snippet templates are stored in a plain JSON file, so no vault unlock is
// required to browse them; only the insertion policy check needs the vault.
export const useSnippetsStore = defineStore('snippets', () => {
  const snippets = ref<Snippet[]>([])
  const loading = ref(false)
  const error = ref('')

  let api: SnippetApi = wailsSnippetApi
  let loaded = false

  function setApi(next: SnippetApi): void {
    api = next
    loaded = false
  }

  function describe(cause: unknown): string {
    return cause instanceof Error ? cause.message : String(cause)
  }

  async function load(): Promise<void> {
    loading.value = true
    try {
      snippets.value = await api.list()
      error.value = ''
      loaded = true
    } catch (cause) {
      error.value = describe(cause)
    } finally {
      loading.value = false
    }
  }

  async function ensureLoaded(): Promise<void> {
    if (loaded) return
    await load()
  }

  async function create(input: Snippet): Promise<Snippet | null> {
    error.value = ''
    try {
      const saved = await api.create(input)
      await load()
      return saved
    } catch (cause) {
      error.value = describe(cause)
      return null
    }
  }

  async function update(input: Snippet): Promise<Snippet | null> {
    error.value = ''
    try {
      const saved = await api.update(input)
      await load()
      return saved
    } catch (cause) {
      error.value = describe(cause)
      return null
    }
  }

  async function remove(id: string): Promise<boolean> {
    error.value = ''
    try {
      await api.remove(id)
      await load()
      return true
    } catch (cause) {
      error.value = describe(cause)
      return false
    }
  }

  async function recordUse(id: string): Promise<void> {
    try {
      await api.recordUse(id)
    } catch {
      // Use counts are advisory; a failure must not block insertion.
    }
  }

  async function reorder(ids: string[]): Promise<void> {
    error.value = ''
    try {
      await api.reorder(ids)
      await load()
    } catch (cause) {
      error.value = describe(cause)
    }
  }

  async function exportToFile(path: string): Promise<boolean> {
    error.value = ''
    try {
      await api.exportToFile(path)
      return true
    } catch (cause) {
      error.value = describe(cause)
      return false
    }
  }

  async function importFromFile(path: string): Promise<ImportResult | null> {
    error.value = ''
    try {
      const result = await api.importFromFile(path)
      await load()
      return result
    } catch (cause) {
      error.value = describe(cause)
      return null
    }
  }

  /**
   * Classifies a rendered body with the same policy engine AI tool calls use.
   * Any unexpected answer or failure resolves to "deny" so the caller never
   * inserts unverified commands.
   */
  async function checkCommand(body: string): Promise<CommandDecision> {
    try {
      const decision = await api.checkCommand(body)
      if (decision === 'allow' || decision === 'confirm' || decision === 'deny') {
        return decision
      }
      error.value = '无法识别的策略判定，已阻止插入'
      return 'deny'
    } catch (cause) {
      error.value = describe(cause)
      return 'deny'
    }
  }

  function forHost(hostId: string, tags: readonly string[]): Snippet[] {
    const lowered = new Set(tags.map((tag) => tag.toLowerCase()))
    return snippets.value.filter((item) => {
      switch (item.scope) {
        case Scope.ScopeHost:
          return item.scope_ref === hostId
        case Scope.ScopeTag:
          return item.scope_ref ? lowered.has(item.scope_ref.toLowerCase()) : false
        default:
          return true
      }
    })
  }

  return {
    snippets,
    loading,
    error,
    setApi,
    load,
    ensureLoaded,
    create,
    update,
    remove,
    recordUse,
    reorder,
    checkCommand,
    exportToFile,
    importFromFile,
    forHost,
  }
})
