export interface FileRow {
  name: string
  size: number
  is_dir: boolean
  mode?: string
  path?: string
}

// Pure virtual-scrolling math so 10,000+ entry directories never render all
// rows at once. The owning component supplies scroll position and viewport.
export interface VirtualRange {
  start: number
  end: number
  offset: number
}

/** State of an incremental "type to jump" search in a file list. */
export interface TypeAheadState {
  prefix: string
  index: number
  at: number
}

export interface TypeAheadResult {
  index: number
  state: TypeAheadState
}

const DEFAULT_TYPE_AHEAD_TIMEOUT = 1200

/**
 * Finds the row that matches the typed prefix. Typing again within the timeout
 * extends the prefix; repeating the last key cycles through its matches (like
 * traditional file managers do).
 */
export function typeAheadMatch(
  entries: readonly FileRow[],
  current: TypeAheadState | null,
  key: string,
  now: number,
  timeout = DEFAULT_TYPE_AHEAD_TIMEOUT,
): TypeAheadResult | null {
  const code = key.charCodeAt(0)
  if (entries.length === 0 || key.length !== 1 || code < 0x20 || code === 0x7f) return null
  const char = key.toLocaleLowerCase()
  const active =
    current && current.index < entries.length && now - current.at <= timeout ? current : null

  const firstMatch = (prefix: string, from: number): number => {
    for (let offset = 0; offset < entries.length; offset += 1) {
      const index = (from + offset) % entries.length
      if (entries[index]!.name.toLocaleLowerCase().startsWith(prefix)) return index
    }
    return -1
  }

  if (active && active.prefix.endsWith(char)) {
    // Repeated key: move to the next entry that still matches the prefix.
    const index = firstMatch(active.prefix, active.index + 1)
    if (index >= 0 && index !== active.index) {
      return { index, state: { prefix: active.prefix, index, at: now } }
    }
    return { index: active.index, state: { ...active, at: now } }
  }

  const extended = active ? active.prefix + char : char
  let prefix = extended
  let index = firstMatch(prefix, 0)
  if (index < 0 && active) {
    // Extended prefix has no match; start a fresh search with this key.
    prefix = char
    index = firstMatch(prefix, 0)
  }
  if (index < 0) return null
  return { index, state: { prefix, index, at: now } }
}

export function virtualRange(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight = 24,
  overscan = 8,
): VirtualRange {
  if (total <= 0 || rowHeight <= 0) {
    return { start: 0, end: 0, offset: 0 }
  }

  const first = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan)
  const visible = Math.ceil(Math.max(viewportHeight, 0) / rowHeight) + overscan * 2
  const start = Math.min(first, Math.max(0, total - 1))
  const end = Math.min(total, start + Math.max(1, visible))

  return { start, end, offset: start * rowHeight }
}
