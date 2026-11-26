import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { ProxyInfo } from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { Events } from '@wailsio/runtime'
import { defineStore } from 'pinia'
import { ref } from 'vue'

import { eventData } from '../lib/wailsEvent'

export interface ProxyApi {
  list(): Promise<ProxyInfo[]>
  start(hostID: string): Promise<ProxyInfo>
  stop(id: string): Promise<void>
}

export const wailsProxyApi: ProxyApi = {
  async list() {
    return (await AppService.ProxyList()) ?? []
  },
  async start(hostID) {
    return await AppService.ProxyStart(hostID)
  },
  async stop(id) {
    await AppService.ProxyStop(id)
  },
}

export const useProxyStore = defineStore('proxy', () => {
  const proxies = ref<ProxyInfo[]>([])
  const error = ref('')
  const busy = ref(false)

  let api: ProxyApi = wailsProxyApi
  let listening = false
  let pollTimer: ReturnType<typeof setInterval> | null = null
  let loadSeq = 0

  function setApi(next: ProxyApi): void {
    api = next
  }

  async function load(): Promise<void> {
    const seq = ++loadSeq
    try {
      const list = await api.list()
      if (seq !== loadSeq) return // Ignore stale responses from an earlier poll.
      proxies.value = list
      error.value = ''
    } catch (cause) {
      if (seq !== loadSeq) return
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  // Connection counts and byte counters change without emitting proxy:event,
  // so poll the live snapshot while the proxy panel is active.
  function startPolling(intervalMs = 1000): void {
    if (pollTimer !== null) return
    pollTimer = setInterval(() => {
      void load()
    }, intervalMs)
  }

  function stopPolling(): void {
    if (pollTimer === null) return
    clearInterval(pollTimer)
    pollTimer = null
  }

  async function start(hostID: string): Promise<ProxyInfo | null> {
    busy.value = true
    error.value = ''
    try {
      const info = await api.start(hostID)
      await load()
      return info
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return null
    } finally {
      busy.value = false
    }
  }

  async function stop(id: string): Promise<void> {
    error.value = ''
    try {
      await api.stop(id)
      await load()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  function startEvents(): void {
    if (listening) return
    listening = true
    Events.On('proxy:event', (wailsEvent: unknown) => {
      const data = eventData<{ id?: string; status?: string }>(wailsEvent)
      if (data?.id) void load()
    })
  }

  return {
    proxies,
    error,
    busy,
    setApi,
    load,
    start,
    stop,
    startEvents,
    startPolling,
    stopPolling,
  }
})
