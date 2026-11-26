<script setup lang="ts">
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Entry } from '@bindings/github.com/cooper/lalinterm/internal/sftp'
import { onMounted, ref } from 'vue'

import type { FileRow } from '../sftp/virtual'
import VirtualFileList from './VirtualFileList.vue'

const emit = defineEmits<{
  select: [path: string]
  cancel: []
}>()

const currentPath = ref('')
const entries = ref<FileRow[]>([])
const selectedPath = ref('')
const error = ref('')
const loading = ref(false)

function parentOf(value: string): string {
  const parts = value.split('/').filter(Boolean)
  parts.pop()
  return '/' + parts.join('/')
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    const result = (await AppService.SftpLocalList(currentPath.value)) ?? []
    entries.value = result.map((entry: Entry) => ({
      name: entry.name,
      size: entry.size,
      is_dir: entry.is_dir,
      mode: '',
      path: entry.path,
    }))
    if (!currentPath.value && result.length && result[0]?.path) {
      currentPath.value = parentOf(result[0].path)
    }
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
})

function selectRow(row: FileRow): void {
  // 只把文件作为可选目标，文件夹通过双击进入。
  selectedPath.value = row.is_dir ? '' : (row.path ?? '')
}

function openRow(row: FileRow): void {
  if (!row.is_dir || !row.path) return
  currentPath.value = row.path
  selectedPath.value = ''
  void load()
}

function up(): void {
  currentPath.value = parentOf(currentPath.value)
  selectedPath.value = ''
  void load()
}

function confirm(): void {
  if (selectedPath.value) emit('select', selectedPath.value)
}
</script>

<template>
  <div class="picker-overlay" @click.self="emit('cancel')">
    <section class="picker" role="dialog" aria-modal="true" aria-label="选择私钥文件">
      <header class="picker__header">
        <strong>选择私钥文件</strong>
        <button type="button" title="关闭" @click="emit('cancel')">×</button>
      </header>
      <div class="picker__toolbar">
        <input v-model="currentPath" placeholder="目录路径" @keydown.enter="load" />
        <button type="button" @click="up">上一级</button>
        <button type="button" @click="load">刷新</button>
      </div>
      <p class="picker__path">{{ currentPath || '主目录' }}</p>
      <p v-if="error" class="pane-error" role="alert">{{ error }}</p>
      <VirtualFileList
        :entries="entries"
        :selected="selectedPath"
        @select="selectRow"
        @open="openRow"
      />
      <footer class="picker__footer">
        <span class="picker__selection">{{ selectedPath || '未选择文件' }}</span>
        <button type="button" @click="emit('cancel')">取消</button>
        <button type="button" class="primary-button" :disabled="!selectedPath" @click="confirm">
          选择
        </button>
      </footer>
    </section>
  </div>
</template>
