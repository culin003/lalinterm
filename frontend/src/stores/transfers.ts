import { defineStore } from 'pinia'
import { ref } from 'vue'

export type TransferStatus = 'queued' | 'running' | 'done' | 'cancelled' | 'error'
export type TransferDirection = 'upload' | 'download'

export interface TransferItem {
  id: string
  name: string
  direction: TransferDirection
  bytes: number
  total: number
  status: TransferStatus
  error: string
}

export interface TransferApi {
  run(item: TransferItem, onProgress: (bytes: number) => void, signal: AbortSignal): Promise<void>
  cancel(id: string): Promise<void>
}

const MAX_ACTIVE = 3
const PROGRESS_INTERVAL = 100

export const useTransferStore = defineStore('transfers', () => {
  const items = ref<TransferItem[]>([])
  const error = ref('')

  let api: TransferApi | null = null
  let active = 0
  let sequence = 0
  const queue: string[] = []
  const controllers = new Map<string, AbortController>()

  function setApi(next: TransferApi): void {
    api = next
  }

  function find(id: string): TransferItem | undefined {
    return items.value.find((item) => item.id === id)
  }

  function pump(): void {
    while (active < MAX_ACTIVE && queue.length > 0) {
      const id = queue.shift()
      if (!id) continue
      const item = find(id)
      if (!item || !api) continue

      item.status = 'running'
      active += 1
      const controller = new AbortController()
      controllers.set(id, controller)

      let lastSent = 0
      const onProgress = (bytes: number): void => {
        const now = Date.now()
        if (bytes >= item.total || now - lastSent >= PROGRESS_INTERVAL) {
          item.bytes = Math.min(bytes, item.total)
          lastSent = now
        }
      }

      void api
        .run(item, onProgress, controller.signal)
        .then(() => {
          item.status = 'done'
          item.bytes = item.total
        })
        .catch((cause: unknown) => {
          item.status = controller.signal.aborted ? 'cancelled' : 'error'
          item.error = cause instanceof Error ? cause.message : String(cause)
          error.value = item.error
        })
        .finally(() => {
          active -= 1
          controllers.delete(id)
          pump()
        })
    }
  }

  function enqueue(name: string, direction: TransferDirection, total: number): string {
    sequence += 1
    const id = `transfer-${sequence}`
    items.value.push({
      id,
      name,
      direction,
      bytes: 0,
      total: Math.max(0, total),
      status: 'queued',
      error: '',
    })
    queue.push(id)
    pump()
    return id
  }

  async function cancel(id: string): Promise<void> {
    const controller = controllers.get(id)
    controller?.abort()
    if (api) await api.cancel(id)
    const item = find(id)
    if (item && item.status === 'queued') {
      item.status = 'cancelled'
      const index = queue.indexOf(id)
      if (index >= 0) queue.splice(index, 1)
    }
  }

  function clearCompleted(): void {
    const keep = items.value.filter((item) => item.status === 'queued' || item.status === 'running')
    items.value = keep
  }

  return { items, error, setApi, enqueue, cancel, clearCompleted }
})
