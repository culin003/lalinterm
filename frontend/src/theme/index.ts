import type { Settings, Theme } from '@bindings/github.com/cooper/lalinterm/internal/settings'

export type Scheme = 'dark' | 'light'

export interface ResolvedTheme {
  name: string
  /** Effective UI color scheme, after resolving "system" and overrides. */
  scheme: Scheme
  /** Native mode of the selected theme definition. */
  mode: Scheme
  tokens: Record<string, string>
  ansi: string[]
  cursor: string
  selection: string
}

/** xterm color slots, in ANSI order (0-7 normal, 8-15 bright). */
export interface TerminalColors {
  background: string
  foreground: string
  cursor: string
  selectionBackground: string
  black: string
  red: string
  green: string
  yellow: string
  blue: string
  magenta: string
  cyan: string
  white: string
  brightBlack: string
  brightRed: string
  brightGreen: string
  brightYellow: string
  brightBlue: string
  brightMagenta: string
  brightCyan: string
  brightWhite: string
}

const HEX = /^#(?:[0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i

const FALLBACK_ANSI = [
  '#282c34',
  '#e06c75',
  '#98c379',
  '#e5c07b',
  '#61afef',
  '#c678dd',
  '#56b6c2',
  '#abb2bf',
  '#5c6370',
  '#e06c75',
  '#98c379',
  '#e5c07b',
  '#61afef',
  '#c678dd',
  '#56b6c2',
  '#ffffff',
]

const DARK_TOKENS: Record<string, string> = {
  bg: '#0e141c',
  fg: '#d9e2ed',
  accent: '#5687b3',
  border: '#263442',
}

const LIGHT_TOKENS: Record<string, string> = {
  bg: '#ffffff',
  fg: '#1f2328',
  accent: '#0969da',
  border: '#d0d7de',
}

const DARK_FALLBACK: ResolvedTheme = {
  name: 'one-dark',
  scheme: 'dark',
  mode: 'dark',
  tokens: DARK_TOKENS,
  ansi: FALLBACK_ANSI,
  cursor: '#5687b3',
  selection: '#5687b355',
}

const LIGHT_FALLBACK: ResolvedTheme = {
  name: 'github-light',
  scheme: 'light',
  mode: 'light',
  tokens: LIGHT_TOKENS,
  ansi: FALLBACK_ANSI,
  cursor: '#0969da',
  selection: '#0969da44',
}

/** Returns a normalized #rrggbb / #rrggbbaa color, or '' when invalid. */
export function normalizeColor(value: string | undefined | null): string {
  if (!value || !HEX.test(value)) return ''
  const hex = value.slice(1)
  if (hex.length === 3 || hex.length === 4) {
    return `#${hex
      .split('')
      .map((char) => char + char)
      .join('')}`
  }
  return `#${hex.toLowerCase()}`
}

function channels(value: string): [number, number, number] | null {
  const color = normalizeColor(value)
  if (!color) return null
  return [
    Number.parseInt(color.slice(1, 3), 16),
    Number.parseInt(color.slice(3, 5), 16),
    Number.parseInt(color.slice(5, 7), 16),
  ]
}

/** Mixes two colors; weight 0 returns `from`, weight 1 returns `to`. */
export function mixColors(from: string, to: string, weight: number): string {
  const a = channels(from)
  const b = channels(to)
  if (!a || !b) return normalizeColor(from) || normalizeColor(to) || '#000000'
  const ratio = Math.min(1, Math.max(0, weight))
  const parts = a.map((value, index) =>
    Math.round(value + (b[index]! - value) * ratio)
      .toString(16)
      .padStart(2, '0'),
  )
  return `#${parts.join('')}`
}

/** Adds an alpha channel to a color for soft backgrounds. */
export function withAlpha(value: string, alpha: number): string {
  const color = normalizeColor(value)
  if (!color) return '#00000000'
  const clamped = Math.min(255, Math.max(0, Math.round(alpha * 255)))
  return `${color.slice(0, 7)}${clamped.toString(16).padStart(2, '0')}`
}

/**
 * Resolves the effective scheme. An explicit color_scheme always wins;
 * otherwise an explicitly selected theme defines light/dark, and finally the
 * OS preference is used for "system".
 */
export function resolveScheme(
  settings: Settings | null,
  systemDark: boolean,
  themeMode?: Scheme,
): Scheme {
  const configured = settings?.ui?.color_scheme
  if (configured === 'dark' || configured === 'light') return configured
  if (themeMode === 'dark' || themeMode === 'light') return themeMode
  return systemDark ? 'dark' : 'light'
}

/** Resolves a full theme from settings and the built-in definitions. */
export function resolveTheme(
  settings: Settings | null,
  definitions: readonly Theme[],
  systemDark = false,
): ResolvedTheme {
  const requested = settings?.ui?.theme?.trim() || 'system'
  const explicit =
    requested === 'system' ? undefined : definitions.find((item) => item.name === requested)
  const scheme = resolveScheme(
    settings,
    systemDark,
    explicit?.mode === 'light' ? 'light' : explicit?.mode === 'dark' ? 'dark' : undefined,
  )

  let definition: Theme | undefined = explicit
  if (!definition) {
    const fallbackName = scheme === 'light' ? 'github-light' : 'one-dark'
    definition = definitions.find((item) => item.name === fallbackName) ?? definitions[0]
  }

  const base = scheme === 'light' ? LIGHT_FALLBACK : DARK_FALLBACK
  if (!definition) return { ...base, tokens: { ...base.tokens } }

  const tokens: Record<string, string> = { ...base.tokens }
  for (const [key, value] of Object.entries(definition.tokens ?? {})) {
    const color = normalizeColor(value)
    if (key && color) tokens[key] = color
  }
  const accent = normalizeColor(settings?.ui?.accent)
  if (accent) tokens.accent = accent

  const ansi = definition.ansi?.length === 16 ? definition.ansi : base.ansi
  return {
    name: definition.name || base.name,
    scheme,
    mode: definition.mode === 'light' ? 'light' : 'dark',
    tokens,
    ansi: [...ansi],
    cursor: normalizeColor(definition.cursor) || base.cursor,
    selection: normalizeColor(definition.selection) || base.selection,
  }
}

/** Maps a resolved theme onto the CSS custom properties used by style.css. */
export function buildThemeVariables(resolved: ResolvedTheme): Record<string, string> {
  const tokens = resolved.tokens
  const bg = normalizeColor(tokens.bg) || '#000000'
  const fg = normalizeColor(tokens.fg) || '#ffffff'
  const border = normalizeColor(tokens.border) || bg
  const accent = normalizeColor(tokens.accent) || fg
  const light = resolved.scheme === 'light'

  const semantic = light
    ? { success: '#1f7a4d', warning: '#9a6700', danger: '#cf222e' }
    : { success: '#5da17c', warning: '#c6a15d', danger: '#c4695d' }

  return {
    '--bg': bg,
    '--text': fg,
    '--panel': mixColors(bg, fg, light ? 0.035 : 0.06),
    '--panel-raised': mixColors(bg, fg, light ? 0.075 : 0.12),
    '--border': border,
    '--border-strong': mixColors(border, fg, light ? 0.2 : 0.18),
    '--muted': mixColors(fg, bg, 0.42),
    '--accent': accent,
    '--accent-hover': mixColors(accent, light ? bg : fg, 0.2),
    '--accent-soft': withAlpha(accent, 0.2),
    '--success': semantic.success,
    '--warning': semantic.warning,
    '--danger': semantic.danger,
    // 遮罩与阴影随主题变化，浅色主题不再使用纯黑遮罩/重阴影。
    '--overlay': light ? withAlpha('#0f172a', 0.42) : withAlpha(bg, 0.72),
    '--shadow-color': light ? 'rgba(15, 23, 42, 0.18)' : 'rgba(0, 0, 0, 0.5)',
  }
}

/** Maps a resolved theme onto xterm.js colors. */
export function terminalTheme(resolved: ResolvedTheme): TerminalColors {
  const ansi = resolved.ansi
  const fallback = FALLBACK_ANSI
  const color = (index: number): string => normalizeColor(ansi[index]) || fallback[index]!
  return {
    background: normalizeColor(resolved.tokens.bg) || '#000000',
    foreground: normalizeColor(resolved.tokens.fg) || '#ffffff',
    cursor: normalizeColor(resolved.cursor) || '#5687b3',
    selectionBackground: normalizeColor(resolved.selection) || '#5687b355',
    black: color(0),
    red: color(1),
    green: color(2),
    yellow: color(3),
    blue: color(4),
    magenta: color(5),
    cyan: color(6),
    white: color(7),
    brightBlack: color(8),
    brightRed: color(9),
    brightGreen: color(10),
    brightYellow: color(11),
    brightBlue: color(12),
    brightMagenta: color(13),
    brightCyan: color(14),
    brightWhite: color(15),
  }
}
