<script setup lang="ts">
import { onMounted } from 'vue'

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
        <button class="nav__item nav__item--active" type="button" aria-current="page">主机</button>
        <button class="nav__item" type="button" disabled>终端</button>
        <button class="nav__item" type="button" disabled>SFTP</button>
        <button class="nav__item" type="button" disabled>隧道</button>
      </nav>

      <div class="sidebar__footer">
        <span>v{{ app.displayVersion }}</span>
        <span>{{ app.info?.platform ?? '...' }}</span>
      </div>
    </aside>

    <main class="workspace">
      <header class="workspace__header">
        <h1>主机</h1>
        <span class="badge">M1 骨架</span>
      </header>

      <section class="empty-state">
        <p class="empty-state__eyebrow">Lalinterm</p>
        <h2>SSH 工作区已就绪</h2>
        <p>主机管理、终端、SFTP 与隧道将在后续任务中逐步启用。</p>
        <p v-if="app.loading" class="muted" role="status">正在读取应用信息…</p>
        <p v-else-if="app.error" class="error" role="alert">{{ app.error }}</p>
        <p v-else-if="app.info" class="muted">{{ app.info.name }} · {{ app.info.platform }}</p>
      </section>
    </main>
  </div>
</template>
