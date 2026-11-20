import { describe, expect, it } from 'vitest'

import { eventData } from './wailsEvent'

describe('eventData', () => {
  it('unwraps Wails event payloads', () => {
    const payload = { type: 'prompt.request', request: { id: 'r1' } }
    expect(eventData<typeof payload>({ name: 'auth:prompt', data: payload })).toEqual(payload)
  })

  it('returns null for missing or malformed events', () => {
    expect(eventData(null)).toBeNull()
    expect(eventData('raw')).toBeNull()
    expect(eventData({ name: 'x' })).toBeNull()
  })
})
