import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Host } from '@bindings/github.com/cooper/lalinterm/internal/host'
import type {
  HostInput,
  HostTestResult,
  HostUpdateInput,
  VaultState,
} from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { Events } from '@wailsio/runtime'
import { defineStore } from 'pinia'
import { ref } from 'vue'

import { eventData } from '../lib/wailsEvent'

export interface AuthPromptView {
  id: string
  kind: string
  title: string
  message: string
  host: string
  prompts?: Array<{ text: string; echo: boolean }>
}

export function promptAnswers(prompt: AuthPromptView, values: Record<string, string>): string[] {
  return (prompt.prompts ?? []).map((item) => values[prompt.id + ':' + item.text] ?? '')
}

export const useSessionStore = defineStore('session', () => {
  const state = ref<VaultState | null>(null)
  const hosts = ref<Host[]>([])
  const prompt = ref<AuthPromptView | null>(null)
  const busy = ref(false)
  const error = ref('')
  const connected = ref(false)
  const notice = ref('')

  let eventsStarted = false

  function startEvents(): void {
    if (eventsStarted) return
    eventsStarted = true

    Events.On('auth:prompt', (event: unknown) => {
      const payload = eventData<{ type: string; request?: AuthPromptView }>(event)
      if (!payload) return
      if (payload.type === 'prompt.request' && payload.request) {
        prompt.value = payload.request
      } else if (payload.type === 'prompt.resolved' || payload.type === 'prompt.cancelled') {
        if (prompt.value?.id === payload.request?.id) prompt.value = null
      }
    })

    Events.On('connection:event', (event: unknown) => {
      const payload = eventData<{ status?: string }>(event)
      if (!payload) return
      if (payload.status === 'connected') connected.value = true
      if (payload.status === 'disconnected') connected.value = false
    })
  }

  async function loadState(): Promise<void> {
    busy.value = true
    error.value = ''
    try {
      state.value = await AppService.VaultState()
      if (state.value.unlocked) await loadHosts()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      busy.value = false
    }
  }

  async function createVault(password: string): Promise<void> {
    busy.value = true
    error.value = ''
    try {
      await AppService.VaultCreate(password)
      await loadState()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      busy.value = false
    }
  }

  async function unlock(password: string): Promise<void> {
    busy.value = true
    error.value = ''
    try {
      await AppService.VaultUnlock(password)
      await loadState()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      busy.value = false
    }
  }

  // 忘记主密码时丢弃旧仓库：后端先写审计日志，再把旧文件移入带时间戳的
  // 备份目录，最后用新密码创建空仓库。
  async function resetVault(newPassword: string): Promise<boolean> {
    busy.value = true
    error.value = ''
    try {
      const backup = await AppService.VaultReset(newPassword)
      await loadState()
      notice.value = backup
        ? `仓库已重置，请使用新的主密码。旧数据已备份到配置目录下的 ${backup} 文件夹。`
        : '仓库已重置，请使用新的主密码。'
      return true
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return false
    } finally {
      busy.value = false
    }
  }

  function clearNotice(): void {
    notice.value = ''
  }

  async function lock(): Promise<void> {
    await AppService.VaultLock()
    hosts.value = []
    state.value = { initialized: true, unlocked: false }
  }

  async function loadHosts(): Promise<void> {
    hosts.value = (await AppService.HostList()) ?? []
  }

  async function addHost(input: HostInput): Promise<Host | null> {
    error.value = ''
    try {
      const host = await AppService.HostCreate(input)
      await loadHosts()
      return host
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return null
    }
  }

  // 只返回凭据类型，不回传密码/私钥内容。
  async function hostAuthType(id: string): Promise<string> {
    try {
      return await AppService.HostAuthType(id)
    } catch {
      return 'password'
    }
  }

  async function updateHost(input: HostUpdateInput): Promise<Host | null> {
    error.value = ''
    try {
      const host = await AppService.HostUpdate(input)
      await loadHosts()
      return host
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return null
    }
  }

  // 连接测试不保存主机/凭据；失败时把原因写入 error 供界面展示。
  async function testHost(input: HostInput): Promise<HostTestResult | null> {
    error.value = ''
    try {
      return await AppService.HostTest(input)
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return null
    }
  }

  async function removeHost(id: string): Promise<void> {
    try {
      await AppService.HostDelete(id)
      await loadHosts()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function respondPrompt(accepted: boolean, answers: string[]): Promise<void> {
    const current = prompt.value
    if (!current) return
    prompt.value = null
    try {
      await AppService.PromptRespond(current.id, accepted, answers)
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  return {
    state,
    hosts,
    prompt,
    busy,
    error,
    connected,
    notice,
    startEvents,
    loadState,
    createVault,
    unlock,
    resetVault,
    clearNotice,
    lock,
    loadHosts,
    addHost,
    hostAuthType,
    updateHost,
    testHost,
    removeHost,
    respondPrompt,
  }
})
