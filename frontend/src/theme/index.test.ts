import type { Settings, Theme } from '@bindings/github.com/cooper/lalinterm/internal/settings'
import { describe, expect, it } from 'vitest'

import { buildThemeVariables, mixColors, resolveTheme, terminalTheme, withAlpha } from './index'

function settings(overrides: Partial<Settings['ui']> = {}): Settings {
  return {
    version: 1,
    ui: {
      theme: 'system',
      color_scheme: 'system',
      language: 'zh-CN',
      density: 'comfortable',
      ...overrides,
    },
    terminal: {
      font_family: 'monospace',
      font_size: 14,
      line_height: 1.35,
      letter_spacing: 0,
      font_weight: 'normal',
      ligatures: false,
      cursor: 'block',
      scrollback: 1000,
      paste_confirm: true,
      bell: false,
      copy_on_select: false,
      mouse_reporting: true,
    },
    behavior: {
      auto_lock_minutes: 0,
      reconnect: true,
      restore_layout: true,
      close_confirm: false,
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

function theme(name: string, mode: 'dark' | 'light', bg: string): Theme {
  return {
    name,
    mode,
    tokens: {
      bg,
      fg: mode === 'dark' ? '#ffffff' : '#000000',
      border: '#555555',
      accent: '#123456',
    },
    ansi: Array.from({ length: 16 }, (_, index) => `#${index.toString(16).padStart(6, '0')}`),
    cursor: '#abcdef',
    selection: '#abcdef55',
  }
}

const definitions = [
  theme('one-dark', 'dark', '#111111'),
  theme('github-light', 'light', '#ffffff'),
]

describe('theme resolution', () => {
  it('uses the OS preference for system mode', () => {
    expect(resolveTheme(settings(), definitions, true).name).toBe('one-dark')
    expect(resolveTheme(settings(), definitions, false).name).toBe('github-light')
    expect(resolveTheme(settings(), definitions, false).scheme).toBe('light')
  })

  it('lets an explicit theme pick the scheme and honors color_scheme overrides', () => {
    const selected = settings({ theme: 'github-light' })
    expect(resolveTheme(selected, definitions, true).scheme).toBe('light')

    const overridden = settings({ theme: 'github-light', color_scheme: 'dark' })
    expect(resolveTheme(overridden, definitions, false).scheme).toBe('dark')
  })

  it('applies a custom accent and ignores invalid colors', () => {
    const custom = resolveTheme(
      settings({ theme: 'one-dark', accent: '#ff0000' }),
      definitions,
      true,
    )
    expect(buildThemeVariables(custom)['--accent']).toBe('#ff0000')

    const invalid = resolveTheme(settings({ theme: 'one-dark', accent: 'red' }), definitions, true)
    expect(buildThemeVariables(invalid)['--accent']).toBe('#123456')
  })

  it('falls back to a usable palette when definitions are missing', () => {
    const fallback = resolveTheme(settings(), [], true)
    expect(fallback.name).toBe('one-dark')
    expect(fallback.ansi).toHaveLength(16)
    expect(buildThemeVariables(fallback)['--bg']).toBeTruthy()
  })

  it('adapts overlay and shadow to the color scheme', () => {
    const dark = buildThemeVariables(
      resolveTheme(settings({ theme: 'one-dark' }), definitions, true),
    )
    const light = buildThemeVariables(
      resolveTheme(settings({ theme: 'github-light' }), definitions, false),
    )
    expect(dark['--overlay']).toMatch(/^#[0-9a-f]{8}$/)
    expect(light['--overlay']).toMatch(/^#[0-9a-f]{8}$/)
    expect(dark['--overlay']).not.toBe(light['--overlay'])
    expect(dark['--shadow-color']).not.toBe(light['--shadow-color'])
  })

  it('maps all ANSI slots for xterm', () => {
    const colors = terminalTheme(resolveTheme(settings({ theme: 'one-dark' }), definitions, true))
    expect(colors.background).toBe('#111111')
    expect(colors.brightWhite).toBe('#00000f')
  })
})

describe('color helpers', () => {
  it('mixes colors and adds alpha channels', () => {
    expect(mixColors('#000000', '#ffffff', 0.5)).toBe('#808080')
    expect(withAlpha('#123456', 0.2)).toBe('#12345633')
  })
})
