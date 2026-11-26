// 命令历史的持久化与上限处理。
// 只保存用户提交过的命令文本；密码相关输入在写入前已被过滤。

export interface CommandHistoryEntry {
  id: number
  command: string
  at: number
}

export const defaultHistoryMax = 1000
export const maxHistoryMax = 10000

const storagePrefix = 'lalinterm.commandHistory.'
const maxCommandLength = 4096
const maxStoredBytes = 1 << 20 // 每个主机最多 1 MiB，避免 localStorage 无界增长。

export function clampHistoryMax(value: number | null | undefined): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return defaultHistoryMax
  return Math.min(maxHistoryMax, Math.max(1, Math.trunc(value)))
}

function isValidEntry(value: unknown): value is CommandHistoryEntry {
  if (!value || typeof value !== 'object') return false
  const entry = value as Partial<CommandHistoryEntry>
  return (
    typeof entry.id === 'number' &&
    Number.isFinite(entry.id) &&
    typeof entry.at === 'number' &&
    Number.isFinite(entry.at) &&
    typeof entry.command === 'string' &&
    entry.command.length > 0 &&
    entry.command.length <= maxCommandLength
  )
}

function encodedSize(entries: readonly CommandHistoryEntry[]): number {
  return new TextEncoder().encode(JSON.stringify(entries)).length
}

// 同时限制条数与总字节数，超限后丢弃最旧的记录。
export function trimHistory(
  entries: readonly CommandHistoryEntry[],
  max: number,
): CommandHistoryEntry[] {
  let result = entries.filter(isValidEntry).slice(-clampHistoryMax(max))
  while (result.length > 0 && encodedSize(result) > maxStoredBytes) {
    result = result.slice(1)
  }
  return result
}

export function loadHistory(hostId: string, max: number): CommandHistoryEntry[] {
  if (!hostId || typeof localStorage === 'undefined') return []
  try {
    const raw = localStorage.getItem(storagePrefix + hostId)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return trimHistory(parsed, max)
  } catch {
    return []
  }
}

export function saveHistory(
  hostId: string,
  entries: readonly CommandHistoryEntry[],
  max: number,
): void {
  if (!hostId || typeof localStorage === 'undefined') return
  try {
    localStorage.setItem(storagePrefix + hostId, JSON.stringify(trimHistory(entries, max)))
  } catch {
    // 存储不可用或超限时不阻断终端使用，仅保留内存中的记录。
  }
}
