<script setup lang="ts">
import { onMounted } from 'vue'

import WorkspaceView from './components/WorkspaceView.vue'
import { useAppStore } from './stores/app'

const app = useAppStore()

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
        <button class="nav__item nav__item--active" type="button" aria-current="page">终端</button>
        <button class="nav__item" type="button" disabled>主机</button>
        <button class="nav__item" type="button" disabled>SFTP</button>
        <button class="nav__item" type="button" disabled>隧道</button>
      </nav>

      <div class="sidebar__footer">
        <span>v{{ app.displayVersion }}</span>
        <span>{{ app.info?.platform ?? '...' }}</span>
      </div>
    </aside>

    <main class="workspace">
      <WorkspaceView />
    </main>
  </div>
</template>
