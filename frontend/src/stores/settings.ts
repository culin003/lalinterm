import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Settings, Theme } from '@bindings/github.com/cooper/lalinterm/internal/settings'
import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'

import {
  buildThemeVariables,
  resolveTheme,
  terminalTheme,
  type ResolvedTheme,
  type Scheme,
  type TerminalColors,
} from '../theme'

export interface SettingsApi {
  load(): Promise<Settings>
  save(settings: Settings): Promise<void>
  themes(): Promise<string[]>
  themeDetails(): Promise<Theme[]>
}

export const wailsSettingsApi: SettingsApi = {
  async load() {
    return await AppService.SettingsLoad()
  },
  async save(settings) {
    await AppService.SettingsSave(settings)
  },
  async themes() {
    return (await AppService.SettingsThemes()) ?? []
  },
  async themeDetails() {
    return (await AppService.SettingsThemeDetails()) ?? []
  },
}

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<Settings | null>(null)
  const themes = ref<string[]>([])
  const themeDefinitions = ref<Theme[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')
  const systemDark = ref(false)

  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark.value = media.matches
    media.addEventListener('change', (event) => {
      systemDark.value = event.matches
    })
  }

  const resolvedTheme = computed(() =>
    resolveTheme(settings.value, themeDefinitions.value, systemDark.value),
  )
  const scheme = computed<Scheme>(() => resolvedTheme.value.scheme)
  const terminalColors = computed<TerminalColors>(() => terminalTheme(resolvedTheme.value))

  let api: SettingsApi = wailsSettingsApi

  function setApi(next: SettingsApi): void {
    api = next
  }

  function applyTheme(current: Settings | null = settings.value): void {
    const resolved = resolveTheme(current, themeDefinitions.value, systemDark.value)
    if (typeof document === 'undefined') return

    const root = document.documentElement
    for (const [name, value] of Object.entries(buildThemeVariables(resolved))) {
      root.style.setProperty(name, value)
    }
    root.dataset['theme'] = resolved.name
    root.dataset['scheme'] = resolved.scheme
    root.dataset['density'] = current?.ui?.density || 'comfortable'
    root.style.setProperty('color-scheme', resolved.scheme)
    root.style.setProperty('--font-size', String(current?.terminal?.font_size ?? 14))
    root.style.setProperty('--line-height', String(current?.terminal?.line_height ?? 1.35))
    root.style.setProperty('--letter-spacing', `${current?.terminal?.letter_spacing ?? 0}px`)
  }

  // 外观设置改动即时生效，持久化仍由“保存”触发。
  watch(
    () => settings.value,
    () => applyTheme(),
    { deep: true },
  )
  watch(systemDark, () => applyTheme())
  watch(themeDefinitions, () => applyTheme(), { deep: true })

  async function load(): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      settings.value = await api.load()
      const [names, definitions] = await Promise.all([api.themes(), api.themeDetails()])
      themes.value = names
      themeDefinitions.value = definitions
      applyTheme()
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      loading.value = false
    }
  }

  async function save(): Promise<void> {
    if (!settings.value) return
    saving.value = true
    error.value = ''
    try {
      await api.save(settings.value)
      applyTheme(settings.value)
    } catch (cause) {
      error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      saving.value = false
    }
  }

  return {
    settings,
    themes,
    themeDefinitions,
    scheme,
    resolvedTheme,
    terminalColors,
    loading,
    saving,
    error,
    setApi,
    load,
    save,
    applyTheme,
  }
})

export type { ResolvedTheme }
