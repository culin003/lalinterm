import type { ProxyInfo } from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { Status } from '@bindings/github.com/cooper/lalinterm/internal/tunnel/models'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useProxyStore, type ProxyApi } from './proxy'

function sample(): ProxyInfo {
  return {
    id: 'proxy-1',
    host_id: 'host-1',
    host_name: '生产服务器',
    status: Status.StatusRunning,
    bind_addr: '127.0.0.1:45678',
    socks_url: 'socks5://127.0.0.1:45678',
    connections: 2,
    bytes_in: 1024,
    bytes_out: 512,
  }
}

function memoryApi() {
  const items: ProxyInfo[] = []
  let fail = false
  const api: ProxyApi = {
    async list() {
      if (fail) throw new Error('list failed')
      return [...items]
    },
    async start() {
      if (fail) throw new Error('start failed')
      const info = sample()
      items.push(info)
      return info
    },
    async stop(id) {
      if (fail) throw new Error('stop failed')
      const index = items.findIndex((item) => item.id === id)
      if (index >= 0) items.splice(index, 1)
    },
  }
  return { api, items, setFail: (value: boolean) => (fail = value) }
}

describe('proxy store', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('starts a proxy and refreshes the list', async () => {
    const store = useProxyStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    const info = await store.start('host-1')

    expect(info?.socks_url).toBe('socks5://127.0.0.1:45678')
    expect(store.proxies).toHaveLength(1)
    expect(store.error).toBe('')
  })

  it('stops a proxy', async () => {
    const store = useProxyStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    await store.start('host-1')
    await store.stop('proxy-1')

    expect(store.proxies).toHaveLength(0)
    expect(store.busy).toBe(false)
  })

  it('reports failures without throwing', async () => {
    const store = useProxyStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    expect(await store.start('host-1')).toBeNull()
    expect(store.error).toBe('start failed')
  })

  it('refreshes live connection and traffic stats while polling', async () => {
    const store = useProxyStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    vi.useFakeTimers()
    try {
      store.startPolling(1000)
      await store.start('host-1')
      expect(store.proxies[0]!.connections).toBe(2)

      memory.items[0] = { ...sample(), connections: 5, bytes_in: 4096, bytes_out: 2048 }
      await vi.advanceTimersByTimeAsync(1000)

      expect(store.proxies[0]!.connections).toBe(5)
      expect(store.proxies[0]!.bytes_in).toBe(4096)
      expect(store.proxies[0]!.bytes_out).toBe(2048)

      store.stopPolling()
      memory.items[0] = { ...sample(), connections: 9 }
      await vi.advanceTimersByTimeAsync(2000)
      expect(store.proxies[0]!.connections).toBe(5)
    } finally {
      store.stopPolling()
      vi.useRealTimers()
    }
  })
})
