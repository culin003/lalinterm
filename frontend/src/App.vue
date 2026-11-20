<script setup lang="ts">
import { onMounted, ref } from 'vue'

import AiPanel from './components/AiPanel.vue'
import HostsView from './components/HostsView.vue'
import SettingsPanel from './components/SettingsPanel.vue'
import SftpPanel from './components/SftpPanel.vue'
import WorkspaceView from './components/WorkspaceView.vue'
import VaultGate from './components/VaultGate.vue'
import { useAppStore } from './stores/app'
import { useSessionStore } from './stores/session'
import { useWorkspaceStore } from './stores/workspace'

const app = useAppStore()
const session = useSessionStore()
const view = ref<'terminal' | 'hosts' | 'sftp' | 'ai' | 'settings'>('terminal')

const answers = ref<Record<string, string>>({})

onMounted(async () => {
  session.startEvents()
  await app.loadInfo()
  await session.loadState()
  await loadWorkspace()
})

async function loadWorkspace(): Promise<void> {
  await useWorkspaceStore().load()
}

function confirmPrompt(accepted: boolean): void {
  const current = session.prompt
  if (!current) return
  const values = current.prompts.map((item) => answers.value[current.id + ':' + item.text] ?? '')
  void session.respondPrompt(accepted, values)
  answers.value = {}
}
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
          :class="{ 'nav__item--active': view === 'hosts' }"
          type="button"
          @click="view = 'hosts'"
        >
          主机
        </button>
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
        <button
          class="nav__item"
          :class="{ 'nav__item--active': view === 'settings' }"
          type="button"
          @click="view = 'settings'"
        >
          设置
        </button>
      </nav>

      <div class="sidebar__footer">
        <span>v{{ app.displayVersion }}</span>
        <span>{{ app.info?.platform ?? '...' }}</span>
      </div>
    </aside>

    <main class="workspace">
      <VaultGate v-if="!session.state?.unlocked" />
      <template v-else>
        <HostsView v-if="view === 'hosts'" @connected="view = 'terminal'" />
        <WorkspaceView v-else-if="view === 'terminal'" />
        <SftpPanel v-else-if="view === 'sftp'" />
        <AiPanel v-else-if="view === 'ai'" />
        <SettingsPanel v-else />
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
