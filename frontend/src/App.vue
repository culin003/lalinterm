<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

import AiPanel from './components/AiPanel.vue'
import HostsView from './components/HostsView.vue'
import ProxyPanel from './components/ProxyPanel.vue'
import SettingsPanel from './components/SettingsPanel.vue'
import WorkspaceView from './components/WorkspaceView.vue'
import VaultGate from './components/VaultGate.vue'
import { createAiApi } from './lib/aiApi'
import { useAiStore } from './stores/ai'
import { useAppStore } from './stores/app'
import { useProxyStore } from './stores/proxy'
import { useSettingsStore } from './stores/settings'
import { promptAnswers, useSessionStore } from './stores/session'
import { useWorkspaceStore } from './stores/workspace'

const app = useAppStore()
const ai = useAiStore()
const session = useSessionStore()
const settings = useSettingsStore()
const view = ref<'terminal' | 'proxy' | 'hosts' | 'ai' | 'settings'>('hosts')
const sidebarCollapsed = ref(localStorage.getItem('lalinterm.sidebar-collapsed') === '1')

watch(sidebarCollapsed, (value) => {
  localStorage.setItem('lalinterm.sidebar-collapsed', value ? '1' : '0')
})

const answers = ref<Record<string, string>>({})

watch(
  () => session.state?.unlocked,
  (unlocked) => {
    if (!unlocked) ai.resetForLock()
  },
)

onMounted(async () => {
  session.startEvents()
  useProxyStore().startEvents()
  ai.setApi(createAiApi())
  ai.startEvents()
  // 主题在锁屏界面之前就要生效，因此启动时独立加载设置。
  await settings.load()
  await app.loadInfo()
  await session.loadState()
  await loadWorkspace()
  window.addEventListener('pointerdown', scheduleAutoLock, { passive: true })
  window.addEventListener('keydown', scheduleAutoLock)
  window.addEventListener('wheel', scheduleAutoLock, { passive: true })
  scheduleAutoLock()
})

onBeforeUnmount(() => {
  window.removeEventListener('pointerdown', scheduleAutoLock)
  window.removeEventListener('keydown', scheduleAutoLock)
  window.removeEventListener('wheel', scheduleAutoLock)
  if (autoLockTimer) clearTimeout(autoLockTimer)
})

async function loadWorkspace(): Promise<void> {
  // 关闭「恢复布局」时从空工作区启动，但仍继续把当前布局写回存储。
  if (settings.settings?.behavior.restore_layout === false) return
  await useWorkspaceStore().load()
}

let autoLockTimer: ReturnType<typeof setTimeout> | null = null

// 无操作达到设定分钟数后锁定保险库；0 表示关闭自动锁定。
function scheduleAutoLock(): void {
  if (autoLockTimer) clearTimeout(autoLockTimer)
  autoLockTimer = null
  const minutes = settings.settings?.behavior.auto_lock_minutes ?? 0
  if (!session.state?.unlocked || minutes <= 0) return
  autoLockTimer = setTimeout(() => {
    autoLockTimer = null
    void session.lock()
  }, minutes * 60_000)
}

watch(
  [() => settings.settings?.behavior.auto_lock_minutes, () => session.state?.unlocked],
  scheduleAutoLock,
)

function confirmPrompt(accepted: boolean): void {
  const current = session.prompt
  if (!current) return
  const values = promptAnswers(current, answers.value)
  void session.respondPrompt(accepted, values)
  answers.value = {}
}
</script>

<template>
  <div class="app-shell" :class="{ 'app-shell--collapsed': sidebarCollapsed }">
    <aside class="sidebar" aria-label="主导航">
      <div class="brand">
        <span class="brand__mark" aria-hidden="true">L</span>
        <span class="brand__name">Lalinterm</span>
      </div>

      <nav class="nav" aria-label="功能">
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'hosts' }"
          type="button"
          :title="sidebarCollapsed ? '主机' : ''"
          @click="view = 'hosts'"
        >
          <span class="nav__icon" aria-hidden="true">▣</span>
          <span class="nav__label">主机</span>
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'terminal' }"
          type="button"
          :title="sidebarCollapsed ? '终端' : ''"
          @click="view = 'terminal'"
        >
          <span class="nav__icon" aria-hidden="true">›_</span>
          <span class="nav__label">终端</span>
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'proxy' }"
          type="button"
          :title="sidebarCollapsed ? '代理' : ''"
          @click="view = 'proxy'"
        >
          <span class="nav__icon" aria-hidden="true">⇄</span>
          <span class="nav__label">代理</span>
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'ai' }"
          type="button"
          :title="sidebarCollapsed ? 'AI' : ''"
          @click="view = 'ai'"
        >
          <span class="nav__icon" aria-hidden="true">✦</span>
          <span class="nav__label">AI</span>
        </button>
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'settings' }"
          type="button"
          :title="sidebarCollapsed ? '设置' : ''"
          @click="view = 'settings'"
        >
          <span class="nav__icon" aria-hidden="true">⚙</span>
          <span class="nav__label">设置</span>
        </button>
      </nav>

      <div class="sidebar__footer">
        <span class="sidebar__meta">v{{ app.displayVersion }}</span>
        <span class="sidebar__meta">{{ app.info?.platform ?? '...' }}</span>
        <button
          type="button"
          class="sidebar__toggle"
          :title="sidebarCollapsed ? '展开侧栏' : '收缩侧栏'"
          :aria-label="sidebarCollapsed ? '展开侧栏' : '收缩侧栏'"
          @click="sidebarCollapsed = !sidebarCollapsed"
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path
              :d="sidebarCollapsed ? 'M5.5 3 L10.5 8 L5.5 13' : 'M10.5 3 L5.5 8 L10.5 13'"
              fill="none"
              stroke="currentColor"
              stroke-width="1.8"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </svg>
        </button>
      </div>
    </aside>

    <main class="workspace">
      <div v-if="session.notice" class="app-notice" role="status">
        <span>{{ session.notice }}</span>
        <button
          type="button"
          class="app-notice__close"
          aria-label="关闭提示"
          @click="session.clearNotice()"
        >
          ×
        </button>
      </div>
      <VaultGate v-if="!session.state?.unlocked" />
      <template v-else>
        <!-- 用 v-show 保持视图挂载：切换导航时终端窗格不会被卸载，
             否则会触发 onBeforeUnmount 断开 SSH 会话。 -->
        <HostsView
          v-show="view === 'hosts'"
          @connected="view = 'terminal'"
          @proxy="view = 'proxy'"
        />
        <WorkspaceView v-show="view === 'terminal'" />
        <ProxyPanel v-show="view === 'proxy'" />
        <AiPanel v-show="view === 'ai'" />
        <SettingsPanel v-show="view === 'settings'" />
      </template>
    </main>

    <div v-if="session.prompt" class="prompt-overlay" role="dialog" aria-modal="true">
      <div class="prompt-card">
        <h2>{{ session.prompt.title || '确认操作' }}</h2>
        <p>{{ session.prompt.message }}</p>
        <label v-for="item in session.prompt.prompts" :key="item.text">
          {{ item.text }}
          <input
            v-model="answers[session.prompt.id + ':' + item.text]"
            :type="item.echo ? 'text' : 'password'"
          />
        </label>
        <div class="prompt-actions">
          <button type="button" @click="confirmPrompt(false)">拒绝</button>
          <button type="button" class="primary-button" @click="confirmPrompt(true)">确认</button>
        </div>
      </div>
    </div>
  </div>
</template>
