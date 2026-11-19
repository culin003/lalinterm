import type { Info } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { defineStore } from 'pinia'

import { formatVersion } from '../lib/format'

interface AppState {
  info: Info | null
  loading: boolean
  error: string
}

export const useAppStore = defineStore('app', {
  state: (): AppState => ({
    info: null,
    loading: false,
    error: '',
  }),
  getters: {
    displayVersion: (state) => formatVersion(state.info?.version),
  },
  actions: {
    async loadInfo(): Promise<void> {
      this.loading = true
      this.error = ''
      try {
        this.info = await AppService.Info()
      } catch (error) {
        this.error = error instanceof Error ? error.message : String(error)
      } finally {
        this.loading = false
      }
    },
  },
})
