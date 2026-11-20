export interface FileRow {
  name: string
  size: number
  is_dir: boolean
  mode?: string
}

// Pure virtual-scrolling math so 10,000+ entry directories never render all
// rows at once. The owning component supplies scroll position and viewport.
export interface VirtualRange {
  start: number
  end: number
  offset: number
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
