<script setup lang="ts">
import { onMounted, ref } from 'vue'

import AiPanel from './components/AiPanel.vue'
import SftpPanel from './components/SftpPanel.vue'
import WorkspaceView from './components/WorkspaceView.vue'
import { useAppStore } from './stores/app'

const app = useAppStore()
const view = ref<'terminal' | 'sftp' | 'ai'>('terminal')

onMounted(() => {
  void app.loadInfo()
})
</script>

<template>
  <div class="app-shell">
    <aside class="sidebar" aria-label="主导航">
      <div class="brand">
        <span class="brand__mark" aria-hidden="true">L</span>
        <span class="brand__name">Lalinterm</span>
      </div>

      <nav class="nav" aria-label="功能">
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'terminal' }"
          type="button"
          @click="view = 'terminal'"
        >
          终端
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'sftp' }"
          type="button"
          @click="view = 'sftp'"
        >
          SFTP
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'ai' }"
          type="button"
          @click="view = 'ai'"
        >
          AI
        </button>
        <button class="nav__item" type="button" disabled>主机</button>
        <button class="nav__item" type="button" disabled>隧道</button>
      </nav>

      <div class="sidebar__footer">
        <span>v{{ app.displayVersion }}</span>
        <span>{{ app.info?.platform ?? '...' }}</span>
      </div>
    </aside>

    <main class="workspace">
      <WorkspaceView v-if="view === 'terminal'" />
      <SftpPanel v-else-if="view === 'sftp'" />
      <AiPanel v-else />
    </main>
  </div>
</template>
