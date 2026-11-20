import { describe, expect, it } from 'vitest'

import { virtualRange } from './virtual'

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
