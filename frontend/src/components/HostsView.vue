<script setup lang="ts">
import { ref } from 'vue'

import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { useSessionStore } from '../stores/session'
import { useWorkspaceStore } from '../stores/workspace'

const session = useSessionStore()
const workspace = useWorkspaceStore()

const emit = defineEmits<{ connected: [] }>()

const form = ref({ name: '', addr: '', port: 22, user: '', password: '' })
const connecting = ref('')

async function add(): Promise<void> {
  const host = await session.addHost({ ...form.value })
  if (!host) return
  form.value = { name: '', addr: '', port: 22, user: '', password: '' }
}

async function connect(id: string): Promise<void> {
  const host = session.hosts.find((item) => item.id === id)
  if (!host) return
  connecting.value = id
  try {
    const tab = workspace.createTab(host.name, host.id)
    const paneID = tab?.layout.pane?.id
    if (!paneID) throw new Error('无法创建终端窗格')
    await AppService.TerminalConnect(paneID, host.id, 24, 80)
    emit('connected')
  } catch (cause) {
    session.error = cause instanceof Error ? cause.message : String(cause)
  } finally {
    connecting.value = ''
  }
}

async function remove(id: string): Promise<void> {
  await session.removeHost(id)
}
</script>

<template>
  <section class="hosts-view">
    <header class="workspace__header">
      <h1>主机</h1>
      <span class="badge">{{ session.hosts.length }} 台</span>
      <button type="button" class="primary-button" @click="session.lock()">锁定</button>
    </header>

    <p v-if="session.error" class="workspace-message error" role="alert">{{ session.error }}</p>

    <form class="host-form" @submit.prevent="add">
      <input v-model="form.name" placeholder="名称" required />
      <input v-model="form.addr" placeholder="地址" required />
      <input v-model.number="form.port" type="number" min="1" max="65535" />
      <input v-model="form.user" placeholder="用户名" required />
      <input v-model="form.password" type="password" placeholder="密码" required />
      <button type="submit" :disabled="session.busy">添加主机</button>
    </form>

    <div class="host-list">
      <p v-if="session.hosts.length === 0" class="muted">还没有保存的主机。</p>
      <div v-for="host in session.hosts" :key="host.id" class="host-item">
        <div class="host-item__info">
          <strong>{{ host.name }}</strong>
          <span>{{ host.user }}@{{ host.addr }}:{{ host.port }}</span>
        </div>
        <button type="button" :disabled="connecting === host.id" @click="connect(host.id)">
          {{ connecting === host.id ? '连接中…' : '连接' }}
        </button>
        <button type="button" @click="remove(host.id)">删除</button>
      </div>
    </div>
  </section>
</template>
