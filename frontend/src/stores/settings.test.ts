import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import type { Settings } from '@bindings/github.com/cooper/lalinterm/internal/settings'

import { useSettingsStore, type SettingsApi } from './settings'

function sample(): Settings {
  return {
    version: 1,
    ui: {
      theme: 'nord',
      color_scheme: 'dark',
      language: 'zh-CN',
      density: 'comfortable',
      terminal_theme: 'nord',
      accent: '#88c0d0',
    },
    terminal: {
      font_family: 'monospace',
      font_size: 14,
      line_height: 1.35,
      letter_spacing: 0,
      font_weight: 'normal',
      ligatures: false,
      cursor: 'block',
      scrollback: 10000,
      paste_confirm: true,
      bell: false,
      copy_on_select: false,
      mouse_reporting: true,
    },
    behavior: {
      auto_lock_minutes: 15,
      reconnect: true,
      restore_layout: true,
      close_confirm: true,
      sftp_concurrency: 3,
      broadcast_concurrency: 5,
      command_timeout_sec: 30,
    },
    advanced: { log_level: 'warn' },
    keybindings: {},
  }
}

function memoryApi() {
  let saved: Settings | null = null
  let fail = false
  const api: SettingsApi = {
    async load() {
      if (fail) throw new Error('load failed')
      return sample()
    },
    async save(settings) {
      if (fail) throw new Error('save failed')
      saved = settings
    },
    async themes() {
      return ['nord', 'dracula']
    },
  }
  return {
    api,
    get saved() {
      return saved
    },
    setFail(value: boolean) {
      fail = value
    },
  }
}

describe('settings store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('loads settings and themes', async () => {
    const store = useSettingsStore()
    const memory = memoryApi()
    store.setApi(memory.api)

    await store.load()

    expect(store.error).toBe('')
    expect(store.settings?.ui.theme).toBe('nord')
    expect(store.themes).toEqual(['nord', 'dracula'])
    expect(store.loading).toBe(false)
  })

  it('persists changes through the injected API', async () => {
    const store = useSettingsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    await store.load()

    if (store.settings) store.settings.terminal.font_size = 18
    await store.save()

    expect(memory.saved?.terminal.font_size).toBe(18)
    expect(store.saving).toBe(false)
  })

  it('reports load and save errors', async () => {
    const store = useSettingsStore()
    const memory = memoryApi()
    store.setApi(memory.api)
    memory.setFail(true)

    await store.load()
    expect(store.error).toBe('load failed')

    store.settings = sample()
    await store.save()
    expect(store.error).toBe('save failed')
  })

  it('applies theme variables without a DOM', () => {
    const store = useSettingsStore()
    store.applyTheme(sample())
    expect(store.error).toBe('')
  })
})
