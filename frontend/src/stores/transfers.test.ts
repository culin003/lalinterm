import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import { useTransferStore, type TransferApi } from './transfers'

function fakeApi() {
  let active = 0
  let maxActive = 0
  const cancelled = new Set<string>()

  const api: TransferApi = {
    async run(item, onProgress, signal) {
      active += 1
      maxActive = Math.max(maxActive, active)
      onProgress(Math.floor(item.total / 2))
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(() => {
          active -= 1
          resolve()
        }, 5)
        signal.addEventListener('abort', () => {
          clearTimeout(timer)
          active -= 1
          reject(new Error('aborted'))
        })
      })
    },
    async cancel(id) {
      cancelled.add(id)
    },
  }

  return {
    api,
    get maxActive() {
      return maxActive
    },
    cancelled,
  }
}

describe('transfer store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('runs at most three transfers concurrently', async () => {
    const store = useTransferStore()
    const fake = fakeApi()
    store.setApi(fake.api)

    for (let i = 0; i < 8; i += 1) {
      store.enqueue(`file-${i}`, 'download', 100)
    }
    await new Promise((resolve) => setTimeout(resolve, 80))

    expect(fake.maxActive).toBeLessThanOrEqual(3)
    expect(store.items).toHaveLength(8)
    expect(store.items.every((item) => item.status === 'done')).toBe(true)
    expect(store.items.every((item) => item.bytes === 100)).toBe(true)
  })

  it('cancels a running transfer', async () => {
    const store = useTransferStore()
    const fake = fakeApi()
    store.setApi(fake.api)

    const id = store.enqueue('big.iso', 'upload', 1000)
    await store.cancel(id)
    await new Promise((resolve) => setTimeout(resolve, 20))

    expect(fake.cancelled.has(id)).toBe(true)
    expect(store.items[0]?.status).toBe('cancelled')
  })

  it('clears completed transfers', async () => {
    const store = useTransferStore()
    store.setApi(fakeApi().api)
    store.enqueue('done.txt', 'download', 10)
    await new Promise((resolve) => setTimeout(resolve, 30))

    store.clearCompleted()
    expect(store.items).toHaveLength(0)
  })
})
