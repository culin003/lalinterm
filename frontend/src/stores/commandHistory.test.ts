import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { useCommandHistoryStore } from './commandHistory'
import { useSettingsStore } from './settings'

function setMaxRecords(value: number): void {
  const settings = useSettingsStore()
  settings.settings = { terminal: { history_max_records: value } } as never
}

describe('useCommandHistoryStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('records commands per host and keeps them in order', () => {
    const store = useCommandHistoryStore()
    store.add('host-a', 'ls -la')
    store.add('host-a', 'systemctl status nginx')
    store.add('host-b', 'tail -f /var/log/syslog')

    expect(store.forHost('host-a').map((item) => item.command)).toEqual([
      'ls -la',
      'systemctl status nginx',
    ])
    expect(store.forHost('host-b').map((item) => item.command)).toEqual(['tail -f /var/log/syslog'])
  })

  it('moves a repeated command to the newest position without duplicating it', () => {
    const store = useCommandHistoryStore()
    store.add('host-a', 'ls')
    store.add('host-a', 'pwd')
    store.add('host-a', 'ls')

    expect(store.forHost('host-a').map((item) => item.command)).toEqual(['pwd', 'ls'])
  })

  it('uses the configured limit instead of a fixed one', () => {
    setMaxRecords(3)
    const store = useCommandHistoryStore()
    for (let index = 0; index < 5; index += 1) store.add('host-a', `cmd ${index}`)

    expect(store.forHost('host-a').map((item) => item.command)).toEqual(['cmd 2', 'cmd 3', 'cmd 4'])
  })

  it('clears one host without touching another', () => {
    const store = useCommandHistoryStore()
    store.add('host-a', 'ls')
    store.add('host-b', 'pwd')

    store.clear('host-a')

    expect(store.forHost('host-a')).toEqual([])
    expect(store.forHost('host-b')).toHaveLength(1)
  })

  it('queues a command to be written into a pane', () => {
    const store = useCommandHistoryStore()
    store.send('pane-a', 'tail -f /var/log/syslog')

    expect(store.pending?.paneId).toBe('pane-a')
    expect(store.pending?.command).toBe('tail -f /var/log/syslog')
  })

  it('persists entries across store instances', () => {
    const storage = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => void storage.set(key, value),
      removeItem: (key: string) => void storage.delete(key),
    })

    const store = useCommandHistoryStore()
    store.add('host-a', 'ls')
    store.add('host-a', 'systemctl status')

    setActivePinia(createPinia())
    const reloaded = useCommandHistoryStore()
    expect(reloaded.forHost('host-a').map((item) => item.command)).toEqual([
      'ls',
      'systemctl status',
    ])

    reloaded.clear('host-a')
    setActivePinia(createPinia())
    expect(useCommandHistoryStore().forHost('host-a')).toEqual([])
  })
})
