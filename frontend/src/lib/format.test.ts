import { describe, expect, it } from 'vitest'

import { formatVersion } from './format'

describe('formatVersion', () => {
  it.each([
    { name: 'tagged version', input: 'v1.2.3', want: '1.2.3' },
    { name: 'plain version', input: '1.2.3', want: '1.2.3' },
    { name: 'commit version', input: 'a1b2c3d-dirty', want: 'a1b2c3d-dirty' },
    { name: 'padded version', input: '  v0.1.0  ', want: '0.1.0' },
    { name: 'empty string', input: '', want: 'dev' },
    { name: 'blank string', input: '   ', want: 'dev' },
    { name: 'undefined', input: undefined, want: 'dev' },
    { name: 'null', input: null, want: 'dev' },
  ])('$name', ({ input, want }) => {
    expect(formatVersion(input)).toBe(want)
  })
})
