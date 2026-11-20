<script setup lang="ts">
import { computed, ref } from 'vue'

import { useTransferStore } from '../stores/transfers'
import type { FileRow } from '../sftp/virtual'
import VirtualFileList from './VirtualFileList.vue'

const transfers = useTransferStore()
const localEntries = ref<FileRow[]>([])
const remoteEntries = ref<FileRow[]>([])
const notice = ref('')

const busy = computed(() =>
  transfers.items.some((item) => item.status === 'queued' || item.status === 'running'),
)

function simulate(): void {
  notice.value = '尚未连接 SSH 主机；当前展示传输队列与虚拟列表界面。'
}

function enqueueDemo(): void {
  notice.value = '需要先连接主机才能开始传输。'
}
</script>

<template>
  <section class="sftp-panel">
    <header class="workspace__header">
      <h1>SFTP 文件管理</h1>
      <span class="badge">M3 · 双栏 / 虚拟列表 / 传输队列</span>
      <button type="button" class="primary-button" @click="simulate">连接状态</button>
    </header>

    <p v-if="notice" class="workspace-message muted" role="status">{{ notice }}</p>

    <div class="sftp-panes">
      <section class="sftp-pane">
        <header>本地</header>
        <VirtualFileList :entries="localEntries" />
      </section>
      <section class="sftp-pane">
        <header>远端</header>
        <VirtualFileList :entries="remoteEntries" />
      </section>
    </div>

    <div class="transfer-actions">
      <button type="button" :disabled="busy" @click="enqueueDemo()">下载选中项</button>
      <button type="button" :disabled="busy" @click="enqueueDemo()">上传选中项</button>
      <button type="button" @click="transfers.clearCompleted()">清除已完成</button>
    </div>

    <div class="transfer-queue">
      <p v-if="transfers.items.length === 0" class="muted">传输队列为空（并发上限 3）。</p>
      <div v-for="item in transfers.items" :key="item.id" class="transfer-item">
        <span>{{ item.name }}</span>
        <span class="transfer-item__status">{{ item.status }}</span>
        <div class="transfer-item__bar">
          <div
            :style="{ width: `${item.total ? Math.round((item.bytes / item.total) * 100) : 0}%` }"
          ></div>
        </div>
        <button type="button" @click="transfers.cancel(item.id)">取消</button>
      </div>
    </div>
  </section>
</template>
