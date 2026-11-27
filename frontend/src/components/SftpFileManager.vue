<script setup lang="ts">
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { Entry } from '@bindings/github.com/cooper/lalinterm/internal/sftp'
import { Events } from '@wailsio/runtime'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'

import { eventData } from '../lib/wailsEvent'
import type { FileRow } from '../sftp/virtual'
import type { Pane } from '../workspace/layout'
import ConfirmDialog from './ConfirmDialog.vue'
import InputDialog from './InputDialog.vue'
import VirtualFileList from './VirtualFileList.vue'

const props = defineProps<{
  pane: Pane
  tabId: string
}>()

defineOptions({ name: 'SftpFileManager' })

interface TransferItem {
  id: string
  name: string
  direction: 'download' | 'upload'
  bytes: number
  total: number
  speed: number
  done: boolean
  error: string
}

const hostID = props.pane.host_id ?? ''
const localPath = ref('')
const remotePath = ref('')
const localEntries = ref<FileRow[]>([])
const remoteEntries = ref<FileRow[]>([])
const localError = ref('')
const remoteError = ref('')
const notice = ref('')
const selectedLocal = ref<FileRow | null>(null)
const selectedRemote = ref<FileRow | null>(null)
const currentTransfer = ref<TransferItem | null>(null)
const localMenu = ref<{ entry: FileRow; x: number; y: number } | null>(null)
const remoteMenu = ref<{ entry: FileRow; x: number; y: number } | null>(null)

let unsubscribe: (() => void) | null = null
// 快速切换目录时丢弃较早请求的返回，避免旧目录覆盖新目录。
let localSeq = 0
let remoteSeq = 0

function toRow(entry: Entry): FileRow {
  return {
    name: entry.name,
    size: entry.size,
    is_dir: entry.is_dir,
    mode: String(entry.mode ?? ''),
    path: entry.path,
  }
}

function parentOf(value: string): string {
  const parts = value.split('/').filter(Boolean)
  parts.pop()
  return '/' + parts.join('/')
}

function joinRemote(base: string, name: string): string {
  return `${base.replace(/\/$/, '')}/${name.replace(/^\//, '')}`
}

function errorMessage(cause: unknown): string {
  return cause instanceof Error ? cause.message : String(cause)
}

function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`
  return `${(value / (1024 * 1024)).toFixed(1)} MB`
}

function formatSpeed(value: number): string {
  return `${formatBytes(value)}/s`
}

function progressPercent(item: TransferItem): number {
  if (item.total <= 0) return item.done ? 100 : 0
  return Math.min(100, Math.round((item.bytes / item.total) * 100))
}

async function refreshLocal(): Promise<void> {
  localError.value = ''
  const seq = ++localSeq
  try {
    const result = (await AppService.SftpLocalList(localPath.value)) ?? []
    if (seq !== localSeq) return
    localEntries.value = result.map(toRow)
    if (!localPath.value && result.length && result[0]?.path) {
      localPath.value = parentOf(result[0].path)
    }
    if (
      selectedLocal.value &&
      !localEntries.value.some((row) => row.path === selectedLocal.value?.path)
    ) {
      selectedLocal.value = null
    }
  } catch (cause) {
    if (seq !== localSeq) return
    localError.value = cause instanceof Error ? cause.message : String(cause)
  }
}

async function refreshRemote(): Promise<void> {
  remoteError.value = ''
  if (!hostID) {
    remoteError.value = '该窗格没有关联的主机'
    return
  }
  const seq = ++remoteSeq
  try {
    const result = (await AppService.SftpList(hostID, remotePath.value)) ?? []
    if (seq !== remoteSeq) return
    remoteEntries.value = result.map(toRow)
    if (
      selectedRemote.value &&
      !remoteEntries.value.some((row) => row.path === selectedRemote.value?.path)
    ) {
      selectedRemote.value = null
    }
    if (!remotePath.value && result.length && result[0]?.path) {
      remotePath.value = parentOf(result[0].path)
    }
  } catch (cause) {
    if (seq !== remoteSeq) return
    remoteError.value = cause instanceof Error ? cause.message : String(cause)
  }
}

onMounted(() => {
  unsubscribe = Events.On('sftp:progress', (wailsEvent: unknown) => {
    const data = eventData<{
      id: string
      bytes: number
      total: number
      speed: number
      done: boolean
    }>(wailsEvent)
    if (!data?.id) return
    const item = currentTransfer.value
    if (!item || item.id !== data.id) return
    item.bytes = data.bytes
    if (data.total > 0) item.total = data.total
    item.speed = data.speed
  })
  void refreshLocal()
  void refreshRemote()
})

onBeforeUnmount(() => {
  unsubscribe?.()
  unsubscribe = null
})

function selectLocal(row: FileRow): void {
  selectedLocal.value = row
}

function selectRemote(row: FileRow): void {
  selectedRemote.value = row
}

function openLocal(row: FileRow): void {
  if (!row.is_dir || !row.path) return
  localPath.value = row.path
  selectedLocal.value = null
  void refreshLocal()
}

function localUp(): void {
  localPath.value = parentOf(localPath.value)
  selectedLocal.value = null
  void refreshLocal()
}

function openRemote(row: FileRow): void {
  if (!row.is_dir || !row.path) return
  remotePath.value = row.path
  selectedRemote.value = null
  void refreshRemote()
}

function remoteUp(): void {
  remotePath.value = parentOf(remotePath.value)
  selectedRemote.value = null
  void refreshRemote()
}

function newTransfer(
  name: string,
  size: number,
  direction: TransferItem['direction'],
): TransferItem {
  return {
    id: `${props.pane.id}-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
    name,
    direction,
    bytes: 0,
    total: size,
    speed: 0,
    done: false,
    error: '',
  }
}

async function download(row: FileRow): Promise<void> {
  // 文件和文件夹都走这里：文件夹由后端递归下载。
  if (!row.path) return
  const item = newTransfer(row.name, row.size, 'download')
  currentTransfer.value = item
  notice.value = ''

  try {
    // 下载到左侧当前所在目录，不要求先选中某个文件夹。
    const target = await AppService.SftpDownload(item.id, hostID, row.path, localPath.value)
    item.done = true
    item.bytes = item.total
    notice.value = `已下载到 ${target}`
    await refreshLocal()
  } catch (cause) {
    item.error = errorMessage(cause)
    notice.value = item.error
  }
}

async function upload(row: FileRow): Promise<void> {
  // 文件和文件夹都走这里：文件夹由后端递归上传。
  if (!row.path) return
  const item = newTransfer(row.name, row.size, 'upload')
  currentTransfer.value = item
  notice.value = ''

  try {
    // 上传到右侧当前所在目录。
    const target = await AppService.SftpUpload(item.id, hostID, row.path, remotePath.value)
    item.done = true
    item.bytes = item.total
    notice.value = `已上传到 ${target}`
    await refreshRemote()
  } catch (cause) {
    item.error = errorMessage(cause)
    notice.value = item.error
  }
}

function openRow(row: FileRow): void {
  if (row.is_dir) openRemote(row)
  else void download(row)
}

function openLocalRow(row: FileRow): void {
  if (row.is_dir) openLocal(row)
  else void upload(row)
}

function openLocalMenu(entry: FileRow, event: MouseEvent): void {
  localMenu.value = {
    entry,
    x: Math.min(event.clientX, window.innerWidth - 150),
    y: Math.min(event.clientY, window.innerHeight - 200),
  }
}

function closeLocalMenu(): void {
  localMenu.value = null
}

async function menuLocalRefresh(): Promise<void> {
  closeLocalMenu()
  await refreshLocal()
}

async function menuUpload(): Promise<void> {
  const entry = localMenu.value?.entry
  closeLocalMenu()
  if (entry) await upload(entry)
}

function menuLocalMkdir(): void {
  closeLocalMenu()
  dialog.value = { action: 'local-mkdir' }
}

function menuLocalRename(): void {
  const entry = localMenu.value?.entry
  closeLocalMenu()
  if (entry?.path) dialog.value = { action: 'local-rename', entry }
}

function menuLocalRemove(): void {
  const entry = localMenu.value?.entry
  closeLocalMenu()
  if (entry?.path) dialog.value = { action: 'local-remove', entry }
}

function menuLocalUp(): void {
  closeLocalMenu()
  localUp()
}

function openRemoteMenu(entry: FileRow, event: MouseEvent): void {
  remoteMenu.value = {
    entry,
    x: Math.min(event.clientX, window.innerWidth - 150),
    y: Math.min(event.clientY, window.innerHeight - 200),
  }
}

function closeRemoteMenu(): void {
  remoteMenu.value = null
}

async function menuRefresh(): Promise<void> {
  closeRemoteMenu()
  await refreshRemote()
}

async function menuDownload(): Promise<void> {
  const entry = remoteMenu.value?.entry
  closeRemoteMenu()
  if (entry) await download(entry)
}

function menuMkdir(): void {
  closeRemoteMenu()
  dialog.value = { action: 'remote-mkdir' }
}

function menuRename(): void {
  const entry = remoteMenu.value?.entry
  closeRemoteMenu()
  if (entry?.path) dialog.value = { action: 'remote-rename', entry }
}

function menuRemove(): void {
  const entry = remoteMenu.value?.entry
  closeRemoteMenu()
  if (entry?.path) dialog.value = { action: 'remote-remove', entry }
}

function menuUp(): void {
  closeRemoteMenu()
  remoteUp()
}

// 统一的确认/输入弹窗，替代浏览器原生 prompt/confirm，保证与主题一致。
type DialogAction =
  | 'local-mkdir'
  | 'local-rename'
  | 'local-remove'
  | 'remote-mkdir'
  | 'remote-rename'
  | 'remote-remove'

const dialog = ref<{ action: DialogAction; entry?: FileRow } | null>(null)

const dialogIsRemove = computed(
  () => dialog.value?.action === 'local-remove' || dialog.value?.action === 'remote-remove',
)

function dialogTitle(): string {
  return dialog.value?.action.endsWith('rename') ? '重命名' : '新建文件夹'
}

function dialogLabel(): string {
  return dialog.value?.action.endsWith('rename') ? '新名称' : '文件夹名称'
}

function dialogValue(): string {
  return dialog.value?.action.endsWith('rename') ? (dialog.value.entry?.name ?? '') : ''
}

async function submitDialog(name: string): Promise<void> {
  const current = dialog.value
  dialog.value = null
  if (!current) return
  try {
    switch (current.action) {
      case 'local-mkdir':
        await AppService.SftpLocalMkdir(joinRemote(localPath.value, name))
        notice.value = `已创建文件夹 ${name}`
        await refreshLocal()
        break
      case 'local-rename':
        if (current.entry?.path) {
          await AppService.SftpLocalRename(
            current.entry.path,
            joinRemote(parentOf(current.entry.path), name),
          )
          notice.value = `已重命名为 ${name}`
          await refreshLocal()
        }
        break
      case 'remote-mkdir':
        if (hostID) {
          await AppService.SftpMkdir(hostID, joinRemote(remotePath.value, name))
          notice.value = `已创建文件夹 ${name}`
          await refreshRemote()
        }
        break
      case 'remote-rename':
        if (hostID && current.entry?.path) {
          await AppService.SftpRename(
            hostID,
            current.entry.path,
            joinRemote(parentOf(current.entry.path), name),
          )
          notice.value = `已重命名为 ${name}`
          await refreshRemote()
        }
        break
    }
  } catch (cause) {
    notice.value = errorMessage(cause)
  }
}

async function confirmDialogRemove(): Promise<void> {
  const current = dialog.value
  dialog.value = null
  const entry = current?.entry
  const action = current?.action
  if (!entry?.path || !action) return
  try {
    if (action === 'local-remove') {
      await AppService.SftpLocalRemove(entry.path)
      notice.value = `已删除 ${entry.name}`
      await refreshLocal()
    } else if (hostID) {
      await AppService.SftpRemove(hostID, entry.path)
      notice.value = `已删除 ${entry.name}`
      await refreshRemote()
    }
  } catch (cause) {
    notice.value = errorMessage(cause)
  }
}
</script>

<template>
  <section class="sftp-manager">
    <div class="sftp-manager__panes">
      <section class="sftp-pane">
        <header class="sftp-pane__header">
          <span>本地文件</span>
          <div class="sftp-pane__tools">
            <input v-model="localPath" placeholder="本地目录" @keydown.enter="refreshLocal" />
            <button type="button" @click="localUp">上一级</button>
            <button type="button" @click="refreshLocal">刷新</button>
          </div>
        </header>
        <p class="sftp-pane__path">{{ localPath || '主目录' }}</p>
        <p v-if="localError" class="pane-error" role="alert">{{ localError }}</p>
        <VirtualFileList
          :entries="localEntries"
          :selected="selectedLocal?.path"
          @select="selectLocal"
          @open="openLocalRow"
          @contextmenu="openLocalMenu"
        />
      </section>

      <section class="sftp-pane">
        <header class="sftp-pane__header">
          <span>远程文件</span>
          <div class="sftp-pane__tools">
            <input
              v-model="remotePath"
              placeholder="远端目录（留空为主目录）"
              @keydown.enter="refreshRemote"
            />
            <button type="button" @click="remoteUp">上一级</button>
            <button type="button" @click="refreshRemote">刷新</button>
          </div>
        </header>
        <p class="sftp-pane__path">{{ remotePath || '主目录' }}</p>
        <p v-if="remoteError" class="pane-error" role="alert">{{ remoteError }}</p>
        <VirtualFileList
          :entries="remoteEntries"
          :selected="selectedRemote?.path"
          @select="selectRemote"
          @open="openRow"
          @contextmenu="openRemoteMenu"
        />
      </section>
    </div>

    <div v-if="currentTransfer" class="sftp-downloads">
      <div class="sftp-download">
        <span class="sftp-download__name"
          >{{ currentTransfer.direction === 'upload' ? '↑' : '↓' }} {{ currentTransfer.name }}</span
        >
        <div class="sftp-download__bar">
          <div
            class="sftp-download__fill"
            :class="{ 'sftp-download__fill--error': currentTransfer.error }"
            :style="{ width: `${progressPercent(currentTransfer)}%` }"
          ></div>
        </div>
        <span class="sftp-download__size">
          {{ progressPercent(currentTransfer) }}% · {{ formatBytes(currentTransfer.bytes) }} /
          {{ formatBytes(currentTransfer.total) }} · {{ formatSpeed(currentTransfer.speed) }}
        </span>
        <span v-if="currentTransfer.error" class="sftp-download__error">{{
          currentTransfer.error
        }}</span>
      </div>
    </div>

    <p v-if="notice" class="sftp-manager__notice" role="status">{{ notice }}</p>

    <div
      v-if="localMenu"
      class="context-menu-overlay"
      @click="localMenu = null"
      @contextmenu.prevent="localMenu = null"
    >
      <div
        class="context-menu"
        :style="{ left: `${localMenu.x}px`, top: `${localMenu.y}px` }"
        @click.stop
        @contextmenu.prevent
      >
        <button type="button" @click="menuLocalRefresh">刷新</button>
        <button type="button" @click="menuUpload">上传</button>
        <button type="button" @click="menuLocalMkdir">新建文件夹</button>
        <button type="button" @click="menuLocalRename">重命名</button>
        <button type="button" @click="menuLocalRemove">删除</button>
        <button type="button" @click="menuLocalUp">上一级</button>
      </div>
    </div>

    <div
      v-if="remoteMenu"
      class="context-menu-overlay"
      @click="remoteMenu = null"
      @contextmenu.prevent="remoteMenu = null"
    >
      <div
        class="context-menu"
        :style="{ left: `${remoteMenu.x}px`, top: `${remoteMenu.y}px` }"
        @click.stop
        @contextmenu.prevent
      >
        <button type="button" @click="menuRefresh">刷新</button>
        <button type="button" @click="menuDownload">下载</button>
        <button type="button" @click="menuMkdir">新建文件夹</button>
        <button type="button" @click="menuRename">重命名</button>
        <button type="button" @click="menuRemove">删除</button>
        <button type="button" @click="menuUp">上一级</button>
      </div>
    </div>

    <InputDialog
      v-if="dialog && !dialogIsRemove"
      :key="`${dialog.action}:${dialog.entry?.path ?? ''}`"
      :title="dialogTitle()"
      :label="dialogLabel()"
      :value="dialogValue()"
      @confirm="submitDialog"
      @cancel="dialog = null"
    />
    <ConfirmDialog
      v-if="dialog && dialogIsRemove"
      title="删除"
      :message="`确定删除「${dialog.entry?.name}」？此操作不可撤销。`"
      danger
      confirm-label="删除"
      @confirm="confirmDialogRemove"
      @cancel="dialog = null"
    />
  </section>
</template>
