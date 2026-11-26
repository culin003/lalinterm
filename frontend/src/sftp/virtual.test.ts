import { describe, expect, it } from 'vitest'

import { typeAheadMatch, virtualRange, type FileRow, type TypeAheadState } from './virtual'

function rows(...names: string[]): FileRow[] {
  return names.map((name) => ({ name, size: 0, is_dir: false, path: `/${name}` }))
}

describe('virtualRange', () => {
  it('returns an empty range for no rows', () => {
    expect(virtualRange(0, 0, 600)).toEqual({ start: 0, end: 0, offset: 0 })
    expect(virtualRange(10, 0, 600, 0)).toEqual({ start: 0, end: 0, offset: 0 })
  })

  it('renders only the visible window with overscan', () => {
    const range = virtualRange(10_000, 24_000, 480, 24, 8)
    expect(range.start).toBe(992)
    expect(range.end).toBe(1028)
    expect(range.offset).toBe(992 * 24)
  })

  it('clamps to the end of the list', () => {
    const range = virtualRange(100, 10_000, 240, 24, 8)
    expect(range.end).toBe(100)
    expect(range.start).toBeLessThan(100)
  })
})

describe('typeAheadMatch', () => {
  const entries = rows('alpha.txt', 'docs', 'document.md', 'download', 'notes.txt')

  it('jumps to the first case-insensitive match', () => {
    const result = typeAheadMatch(entries, null, 'D', 1000)
    expect(result?.index).toBe(1)
    expect(result?.state.prefix).toBe('d')
  })

  it('extends the prefix when typing quickly', () => {
    const first = typeAheadMatch(entries, null, 'd', 1000)
    const second = typeAheadMatch(entries, first?.state ?? null, 'o', 1100)
    const third = typeAheadMatch(entries, second?.state ?? null, 'c', 1200)
    const fourth = typeAheadMatch(entries, third?.state ?? null, 'u', 1300)
    expect(fourth?.index).toBe(2)
    expect(fourth?.state.prefix).toBe('docu')
  })

  it('cycles through matches when the last key is repeated', () => {
    const first = typeAheadMatch(entries, null, 'd', 1000)
    const second = typeAheadMatch(entries, first?.state ?? null, 'd', 1100)
    const third = typeAheadMatch(entries, second?.state ?? null, 'd', 1200)
    expect(first?.index).toBe(1)
    expect(second?.index).toBe(2)
    expect(third?.index).toBe(3)
  })

  it('restarts the search after the timeout', () => {
    const stale: TypeAheadState = { prefix: 'do', index: 2, at: 1000 }
    expect(typeAheadMatch(entries, stale, 'n', 5000)?.index).toBe(4)
  })

  it('falls back to a fresh search when the extended prefix has no match', () => {
    const first = typeAheadMatch(entries, null, 'd', 1000)
    expect(typeAheadMatch(entries, first?.state ?? null, 'z', 1100)).toBeNull()
    expect(typeAheadMatch(entries, first?.state ?? null, 'n', 1100)?.index).toBe(4)
  })

  it('ignores control keys and empty lists', () => {
    expect(typeAheadMatch(entries, null, 'Enter', 1000)).toBeNull()
    expect(typeAheadMatch([], null, 'a', 1000)).toBeNull()
  })
})
