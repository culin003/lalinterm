import { defineStore } from 'pinia'
import { ref } from 'vue'

import {
  clampHistoryMax,
  loadHistory,
  saveHistory,
  trimHistory,
  type CommandHistoryEntry,
} from '../terminal/historyStorage'
import { useSettingsStore } from './settings'

export type { CommandHistoryEntry }

export interface PendingCommand {
  paneId: string
  command: string
  seq: number
}

// 按主机持久化的命令历史；每条记录仍然限定在本次会话写入，内存态按主机缓存。
export const useCommandHistoryStore = defineStore('commandHistory', () => {
  const settingsStore = useSettingsStore()
  const entries = ref<Record<string, CommandHistoryEntry[]>>({})
  const pending = ref<PendingCommand | null>(null)
  let nextID = 1
  let nextSeq = 1

  function maxRecords(): number {
    return clampHistoryMax(settingsStore.settings?.terminal?.history_max_records)
  }

  function forHost(hostId: string): readonly CommandHistoryEntry[] {
    if (!hostId) return []
    if (!entries.value[hostId]) {
      entries.value = { ...entries.value, [hostId]: loadHistory(hostId, maxRecords()) }
    }
    return entries.value[hostId]?.slice(-maxRecords()) ?? []
  }

  function add(hostId: string, command: string): void {
    if (!hostId) return
    const current = (entries.value[hostId] ?? loadHistory(hostId, maxRecords())).filter(
      (item) => item.command !== command,
    )
    const entry: CommandHistoryEntry = { id: nextID++, command, at: Date.now() }
    const next = trimHistory([...current, entry], maxRecords())
    entries.value = { ...entries.value, [hostId]: next }
    saveHistory(hostId, next, maxRecords())
  }

  function clear(hostId: string): void {
    if (!entries.value[hostId]) return
    const next = { ...entries.value }
    delete next[hostId]
    entries.value = next
    saveHistory(hostId, [], maxRecords())
  }

  // 请求把某条历史命令写回对应窗格；TerminalPane 监听 pending 后发送输入。
  function send(paneId: string, command: string): void {
    pending.value = { paneId, command, seq: nextSeq++ }
  }

  return { entries, pending, forHost, add, clear, send }
})
