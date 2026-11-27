<script setup lang="ts">
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Entry } from '@bindings/github.com/cooper/lalinterm/internal/sftp'
import { computed, onMounted, ref } from 'vue'

import type { FileRow } from '../sftp/virtual'
import { useSessionStore } from '../stores/session'
import VirtualFileList from './VirtualFileList.vue'

const session = useSessionStore()
const hostID = ref('')
const path = ref('')
const entries = ref<FileRow[]>([])
const error = ref('')
// 快速切换主机/目录时丢弃过期响应。
let seq = 0

const hosts = computed(() => session.hosts)

onMounted(() => {
  if (!hostID.value && hosts.value.length) hostID.value = hosts.value[0]?.id ?? ''
  void refresh()
})

async function refresh(): Promise<void> {
  error.value = ''
  const current = ++seq
  if (!hostID.value) {
    entries.value = []
    return
  }
  try {
    const result = (await AppService.SftpList(hostID.value, path.value)) ?? []
    if (current !== seq) return
    entries.value = result.map((entry: Entry) => ({
      name: entry.name,
      size: entry.size,
      is_dir: entry.is_dir,
      mode: '',
    }))
    if (!path.value && result.length) {
      const first = result[0]
      if (first?.path) path.value = first.path.split('/').slice(0, -1).join('/') || '/'
    }
  } catch (cause) {
    if (current !== seq) return
    error.value = cause instanceof Error ? cause.message : String(cause)
  }
}

function openRow(row: FileRow): void {
  if (!row.is_dir) return
  const base = path.value.replace(/\/$/, '')
  path.value = `${base}/${row.name}`
  void refresh()
}

function up(): void {
  const parts = path.value.split('/').filter(Boolean)
  parts.pop()
  path.value = '/' + parts.join('/')
  void refresh()
}
</script>

<template>
  <section class="sftp-panel">
    <header class="workspace__header">
      <h1>SFTP 文件管理</h1>
      <span class="badge">{{ entries.length }} 项</span>
    </header>

    <div class="sftp-toolbar">
      <select v-model="hostID" @change="refresh">
        <option value="">选择主机</option>
        <option v-for="host in hosts" :key="host.id" :value="host.id">{{ host.name }}</option>
      </select>
      <input v-model="path" placeholder="远端目录（留空为主目录）" @keydown.enter="refresh" />
      <button type="button" @click="refresh">刷新</button>
      <button type="button" @click="up">上一级</button>
    </div>

    <p v-if="error" class="workspace-message error" role="alert">{{ error }}</p>

    <div class="sftp-panes">
      <section class="sftp-pane">
        <header>远端目录</header>
        <VirtualFileList :entries="entries" @open="openRow" />
      </section>
      <section class="sftp-pane">
        <header>详情</header>
        <p class="muted">双击目录进入；传输队列可在下方查看。</p>
      </section>
    </div>

    <div class="transfer-actions">
      <button type="button" @click="refresh">重新载入</button>
    </div>
  </section>
</template>
