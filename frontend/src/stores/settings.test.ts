import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'

import type { Settings, Theme } from '@bindings/github.com/cooper/lalinterm/internal/settings'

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
    ai: {
      preview_before_send: true,
      context_lines: 50,
      approval_mode: 'once',
      allow_command_execution: false,
    },
    keybindings: {},
  }
}

function theme(name: string, bg: string, accent: string): Theme {
  return {
    name,
    mode: 'dark',
    tokens: { bg, fg: '#d8dee9', border: '#4c566a', accent },
    ansi: [
      '#000000',
      '#bf616a',
      '#a3be8c',
      '#ebcb8b',
      '#81a1c1',
      '#b48ead',
      '#88c0d0',
      '#eceff4',
      '#4c566a',
      '#bf616a',
      '#a3be8c',
      '#ebcb8b',
      '#81a1c1',
      '#b48ead',
      '#8fbcbb',
      '#ffffff',
    ],
    cursor: '#88c0d0',
    selection: '#88c0d055',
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
    async themeDetails() {
      return [theme('nord', '#2e3440', '#88c0d0'), theme('dracula', '#282a36', '#bd93f9')]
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

  it('resolves the selected theme and derived terminal colors', async () => {
    const store = useSettingsStore()
    store.setApi(memoryApi().api)
    await store.load()

    expect(store.resolvedTheme.name).toBe('nord')
    expect(store.scheme).toBe('dark')
    expect(store.terminalColors.background).toBe('#2e3440')
    expect(store.terminalColors.red).toBe('#bf616a')
  })

  it('applies theme variables without a DOM', () => {
    const store = useSettingsStore()
    store.applyTheme(sample())
    expect(store.error).toBe('')
  })

  it('writes theme tokens to the document root when a DOM is available', async () => {
    const properties = new Map<string, string>()
    const dataset: Record<string, string> = {}
    const fakeDocument = {
      documentElement: {
        dataset,
        style: { setProperty: (name: string, value: string) => properties.set(name, value) },
      },
    }
    const original = globalThis.document
    // @ts-expect-error -- minimal DOM stub for the theme applier
    globalThis.document = fakeDocument
    try {
      const store = useSettingsStore()
      store.setApi(memoryApi().api)
      await store.load()

      expect(properties.get('--bg')).toBe('#2e3440')
      expect(properties.get('--text')).toBe('#d8dee9')
      expect(dataset['theme']).toBe('nord')
      expect(dataset['scheme']).toBe('dark')
    } finally {
      globalThis.document = original
    }
  })
})
