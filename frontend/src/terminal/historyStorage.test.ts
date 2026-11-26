import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  clampHistoryMax,
  defaultHistoryMax,
  loadHistory,
  maxHistoryMax,
  saveHistory,
  trimHistory,
  type CommandHistoryEntry,
} from './historyStorage'

function entry(id: number, command: string): CommandHistoryEntry {
  return { id, command, at: id }
}

describe('clampHistoryMax', () => {
  it('uses the default for missing or invalid values', () => {
    expect(clampHistoryMax(undefined)).toBe(defaultHistoryMax)
    expect(clampHistoryMax(Number.NaN)).toBe(defaultHistoryMax)
  })

  it('clamps to the supported range', () => {
    expect(clampHistoryMax(0)).toBe(1)
    expect(clampHistoryMax(1)).toBe(1)
    expect(clampHistoryMax(10_000)).toBe(maxHistoryMax)
    expect(clampHistoryMax(10_001)).toBe(maxHistoryMax)
    expect(clampHistoryMax(42.9)).toBe(42)
  })
})

describe('trimHistory', () => {
  it('keeps only the newest records and drops invalid ones', () => {
    const result = trimHistory(
      [
        entry(1, 'ls'),
        { command: 'bad' } as unknown as CommandHistoryEntry,
        entry(2, 'pwd'),
        entry(3, 'tail -f'),
      ],
      2,
    )
    expect(result.map((item) => item.command)).toEqual(['pwd', 'tail -f'])
  })

  it('drops overlong command strings', () => {
    expect(trimHistory([entry(1, 'x'.repeat(5000)), entry(2, 'ok')], 100)).toEqual([entry(2, 'ok')])
  })

  it('bounds the total stored size', () => {
    const big = 'a'.repeat(4000)
    const many = Array.from({ length: 300 }, (_, index) => entry(index + 1, big))
    const result = trimHistory(many, maxHistoryMax)

    expect(result.length).toBeLessThan(300)
    expect(new TextEncoder().encode(JSON.stringify(result)).length).toBeLessThanOrEqual(1 << 20)
  })
})

describe('localStorage persistence', () => {
  let store: Map<string, string>

  beforeEach(() => {
    store = new Map()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => void store.set(key, value),
      removeItem: (key: string) => void store.delete(key),
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('saves and loads entries for a host', () => {
    saveHistory('host-1', [entry(1, 'ls'), entry(2, 'systemctl status')], 1000)

    expect(loadHistory('host-1', 1000).map((item) => item.command)).toEqual([
      'ls',
      'systemctl status',
    ])
    expect(loadHistory('host-2', 1000)).toEqual([])
  })

  it('honors a smaller configured limit when loading', () => {
    saveHistory('host-1', [entry(1, 'ls'), entry(2, 'pwd'), entry(3, 'tail -f')], 1000)

    expect(loadHistory('host-1', 2).map((item) => item.command)).toEqual(['pwd', 'tail -f'])
  })

  it('ignores corrupt stored data', () => {
    store.set('lalinterm.commandHistory.host-1', '{not json')

    expect(loadHistory('host-1', 1000)).toEqual([])
  })
})
