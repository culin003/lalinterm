import type {
  AIAttachment,
  AIConsent,
  AIHistoryView,
  AIProfileInput,
  AIProfileView,
} from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { Events } from '@wailsio/runtime'
import { defineStore } from 'pinia'
import { ref } from 'vue'

import { eventData } from '../lib/wailsEvent'

export type AiEventType =
  'user' | 'delta' | 'done' | 'error' | 'tool_call' | 'tool_result' | 'tool_ui' | 'approval'
export type AiToolCall = { name: string; input: string }

export interface AiEvent {
  id: number
  type: AiEventType
  text: string
  at: number
  /** Structured client hint from a tool result; only present on tool_ui events. */
  data?: unknown
}

export interface AiConversation {
  events: AiEvent[]
  busy: boolean
  error: string
  turnID: string
}

export interface AiRunInput {
  turnID: string
  paneID: string
  prompt: string
  attachments: AIAttachment[]
  consent: boolean
}

export interface AiApproval {
  id: string
  call: { name: string; input: string; risk?: string; reason?: string }
}

export interface AiApi {
  run(input: AiRunInput): Promise<AIConsent>
  cancel(turnID: string): Promise<void>
  clearConversation(paneID: string): Promise<void>
  respondApproval(id: string, approved: boolean, remember: boolean): Promise<void>
  listProfiles(): Promise<AIProfileView[]>
  saveProfile(input: AIProfileInput): Promise<AIProfileView>
  deleteProfile(id: string): Promise<void>
  listHistory(): Promise<AIHistoryView[]>
  deleteHistory(id: string): Promise<void>
  clearHistory(): Promise<void>
  updateHistorySummary(id: string, summary: string): Promise<void>
  getNote(hostID: string): Promise<string>
  setNote(hostID: string, note: string): Promise<void>
}

export interface AiConsentRequest extends AiRunInput {
  preview: string
}

const emptyConversation = (): AiConversation => ({ events: [], busy: false, error: '', turnID: '' })

export const useAiStore = defineStore('ai', () => {
  const conversations = ref<Record<string, AiConversation>>({})
  const approvals = ref<Record<string, AiApproval[]>>({})
  const profiles = ref<AIProfileView[]>([])
  const history = ref<AIHistoryView[]>([])
  const notes = ref<Record<string, string>>({})
  const pendingConsent = ref<AiConsentRequest | null>(null)
  const profilesLoading = ref(false)
  const error = ref('')

  let api: AiApi | null = null
  let eventsStarted = false
  let sequence = 0
  let turnSequence = 0

  function setApi(next: AiApi): void {
    api = next
  }

  function startEvents(): void {
    if (eventsStarted) return
    eventsStarted = true
    Events.On('ai:event', (event: unknown) => {
      const payload = eventData<{
        turn_id: string
        pane_id: string
        type: AiEventType
        text?: string
        error?: string
        data?: unknown
      }>(event)
      if (payload) receiveEvent(payload)
    })
    Events.On('ai:approval', (event: unknown) => {
      const payload = eventData<{
        id: string
        turn_id: string
        pane_id: string
        call: { name: string; input: string; risk?: string; reason?: string }
      }>(event)
      if (payload) receiveApproval(payload)
    })
  }

  function receiveApproval(payload: {
    id: string
    turn_id: string
    pane_id: string
    call: { name: string; input: string; risk?: string; reason?: string }
  }): void {
    const conversation = conversationFor(payload.pane_id)
    if (conversation.turnID && payload.turn_id !== conversation.turnID) return
    const list = approvals.value[payload.pane_id] ?? []
    approvals.value = {
      ...approvals.value,
      [payload.pane_id]: [...list, { id: payload.id, call: payload.call }],
    }
  }

  function receiveEvent(payload: {
    turn_id: string
    pane_id: string
    type: AiEventType
    text?: string
    error?: string
    data?: unknown
  }): void {
    const conversation = conversationFor(payload.pane_id)
    if (conversation.turnID && payload.turn_id !== conversation.turnID) return
    push(payload.pane_id, {
      type: payload.type,
      text: payload.type === 'error' ? (payload.error ?? '') : (payload.text ?? ''),
      data: payload.data,
    })
    if (payload.type === 'done' || payload.type === 'error') {
      conversation.busy = false
      conversation.turnID = ''
    }
  }

  function conversationFor(paneID: string): AiConversation {
    if (!conversations.value[paneID]) {
      conversations.value = { ...conversations.value, [paneID]: emptyConversation() }
    }
    return conversations.value[paneID] as AiConversation
  }

  function push(paneID: string, event: Omit<AiEvent, 'id' | 'at'>): void {
    const conversation = conversationFor(paneID)
    sequence += 1
    conversation.events.push({ ...event, id: sequence, at: Date.now() })
    if (conversation.events.length > 1000) {
      conversation.events.splice(0, conversation.events.length - 1000)
    }
  }

  async function send(
    paneID: string,
    prompt: string,
    attachments: AIAttachment[] = [],
  ): Promise<void> {
    if (!api || prompt.trim() === '') return
    const conversation = conversationFor(paneID)
    if (conversation.busy) return

    turnSequence += 1
    const input: AiRunInput = {
      turnID: `turn-${turnSequence}-${Date.now()}`,
      paneID,
      prompt,
      attachments,
      consent: false,
    }
    push(paneID, { type: 'user', text: prompt })
    conversation.busy = true
    conversation.error = ''
    conversation.turnID = input.turnID

    try {
      const consent = await api.run(input)
      if (consent.required) {
        pendingConsent.value = { ...input, preview: consent.preview ?? '' }
        conversation.busy = false
        conversation.turnID = ''
        return
      }
    } catch (cause) {
      conversation.busy = false
      conversation.turnID = ''
      conversation.error = cause instanceof Error ? cause.message : String(cause)
      push(paneID, { type: 'error', text: conversation.error })
    }
  }

  async function confirmConsent(approved: boolean): Promise<void> {
    const request = pendingConsent.value
    if (!request || !api) return
    pendingConsent.value = null
    if (!approved) return
    const conversation = conversationFor(request.paneID)
    conversation.busy = true
    conversation.turnID = request.turnID
    try {
      await api.run({ ...request, consent: true })
    } catch (cause) {
      conversation.busy = false
      conversation.turnID = ''
      conversation.error = cause instanceof Error ? cause.message : String(cause)
      push(request.paneID, { type: 'error', text: conversation.error })
    }
  }

  async function cancel(paneID: string): Promise<void> {
    const conversation = conversationFor(paneID)
    const turnID = conversation.turnID
    if (!api || !turnID) return
    await api.cancel(turnID)
  }

  async function decideApproval(
    paneID: string,
    index: number,
    approved: boolean,
    remember: boolean,
  ): Promise<void> {
    const list = approvals.value[paneID] ?? []
    const approval = list[index]
    if (!approval || !api) return
    approvals.value = { ...approvals.value, [paneID]: list.filter((_, i) => i !== index) }
    try {
      await api.respondApproval(approval.id, approved, remember)
    } catch (cause) {
      const conversation = conversationFor(paneID)
      conversation.error = cause instanceof Error ? cause.message : String(cause)
    }
  }

  // 后端为每个窗格保留供模型使用的上下文，清空时必须一并清除。
  async function clear(paneID: string): Promise<void> {
    conversations.value = { ...conversations.value, [paneID]: emptyConversation() }
    approvals.value = { ...approvals.value, [paneID]: [] }
    if (!api) return
    try {
      await api.clearConversation(paneID)
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function loadProfiles(): Promise<void> {
    if (!api) return
    profilesLoading.value = true
    error.value = ''
    try {
      profiles.value = await api.listProfiles()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      profilesLoading.value = false
    }
  }

  async function saveProfile(input: AIProfileInput): Promise<boolean> {
    if (!api) return false
    error.value = ''
    try {
      await api.saveProfile(input)
      await loadProfiles()
      return true
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
      return false
    }
  }

  async function deleteProfile(id: string): Promise<void> {
    if (!api) return
    try {
      await api.deleteProfile(id)
      await loadProfiles()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function loadHistory(): Promise<void> {
    if (!api) return
    try {
      history.value = await api.listHistory()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function removeHistory(id: string): Promise<void> {
    if (!api) return
    try {
      await api.deleteHistory(id)
      await loadHistory()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function wipeHistory(): Promise<void> {
    if (!api) return
    try {
      await api.clearHistory()
      await loadHistory()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function editHistorySummary(id: string, summary: string): Promise<void> {
    if (!api) return
    try {
      await api.updateHistorySummary(id, summary)
      await loadHistory()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function loadNote(hostID: string): Promise<void> {
    if (!api || !hostID) return
    try {
      notes.value = { ...notes.value, [hostID]: await api.getNote(hostID) }
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  async function saveNote(hostID: string, note: string): Promise<void> {
    if (!api || !hostID) return
    try {
      await api.setNote(hostID, note)
      notes.value = { ...notes.value, [hostID]: note }
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    }
  }

  function resetForLock(): void {
    conversations.value = {}
    approvals.value = {}
    profiles.value = []
    history.value = []
    notes.value = {}
    pendingConsent.value = null
    error.value = ''
  }

  return {
    conversations,
    approvals,
    profiles,
    history,
    notes,
    pendingConsent,
    profilesLoading,
    error,
    setApi,
    startEvents,
    receiveEvent,
    receiveApproval,
    send,
    confirmConsent,
    cancel,
    decideApproval,
    clear,
    loadProfiles,
    saveProfile,
    deleteProfile,
    loadHistory,
    removeHistory,
    wipeHistory,
    editHistorySummary,
    loadNote,
    saveNote,
    resetForLock,
  }
})
