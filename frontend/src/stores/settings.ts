import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Settings } from '@bindings/github.com/cooper/lalinterm/internal/settings'
import { defineStore } from 'pinia'
import { ref } from 'vue'

export interface SettingsApi {
  load(): Promise<Settings>
  save(settings: Settings): Promise<void>
  themes(): Promise<string[]>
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
}

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<Settings | null>(null)
  const themes = ref<string[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')

  let api: SettingsApi = wailsSettingsApi

  function setApi(next: SettingsApi): void {
    api = next
  }

  function applyTheme(current: Settings): void {
    if (typeof document === 'undefined' || !current.ui) return
    const root = document.documentElement
    root.dataset['theme'] = current.ui.theme || 'system'
    root.dataset['scheme'] = current.ui.color_scheme || 'system'
    root.style.setProperty('--font-size', String(current.terminal?.font_size ?? 14))
    root.style.setProperty('--line-height', String(current.terminal?.line_height ?? 1.35))
    root.style.setProperty('--letter-spacing', `${current.terminal?.letter_spacing ?? 0}px`)
    root.style.setProperty('--density', current.ui.density || 'comfortable')
  }

  async function load(): Promise<void> {
    loading.value = true
    error.value = ''
    try {
      settings.value = await api.load()
      themes.value = await api.themes()
      applyTheme(settings.value)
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

  return { settings, themes, loading, saving, error, setApi, load, save, applyTheme }
})
