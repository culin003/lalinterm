import { defineStore } from 'pinia'
import { ref } from 'vue'

export type AiEventType = 'delta' | 'tool_call' | 'tool_result' | 'approval' | 'done' | 'error'

export interface AiEvent {
  id: number
  type: AiEventType
  text: string
}

export interface AiToolCall {
  name: string
  input: string
}

export interface AiApi {
  run(
    prompt: string,
    onEvent: (event: Omit<AiEvent, 'id'>) => void,
    askApproval: (call: AiToolCall) => Promise<boolean>,
  ): Promise<void>
}

export const useAiStore = defineStore('ai', () => {
  const events = ref<AiEvent[]>([])
  const pending = ref<Array<{ id: number; call: AiToolCall }>>([])
  const busy = ref(false)
  const error = ref('')

  let api: AiApi | null = null
  let sequence = 0
  let approvalSequence = 0
  const approvals = new Map<number, (approved: boolean) => void>()

  function setApi(next: AiApi): void {
    api = next
  }

  function push(event: Omit<AiEvent, 'id'>): void {
    sequence += 1
    events.value.push({ ...event, id: sequence })
    if (events.value.length > 1000) events.value.splice(0, events.value.length - 1000)
  }

  async function send(prompt: string): Promise<void> {
    if (busy.value || !api || prompt.trim() === '') return
    busy.value = true
    error.value = ''
    push({ type: 'tool_call', text: prompt })

    try {
      await api.run(
        prompt,
        (event) => push(event),
        async (call) => {
          const id = ++approvalSequence
          pending.value.push({ id, call })
          push({ type: 'approval', text: `等待确认：${call.name}` })
          return new Promise<boolean>((resolve) => approvals.set(id, resolve))
        },
      )
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      push({ type: 'error', text: error.value })
    } finally {
      busy.value = false
    }
  }

  function decide(index: number, approved: boolean): void {
    const request = pending.value[index]
    if (!request) return
    pending.value.splice(index, 1)
    const resolve = approvals.get(request.id)
    approvals.delete(request.id)
    if (resolve) resolve(approved)
  }

  function clear(): void {
    events.value = []
    pending.value = []
    error.value = ''
  }

  return { events, pending, busy, error, setApi, send, decide, clear }
})
