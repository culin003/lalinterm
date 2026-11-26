<script setup lang="ts">
import { computed, ref } from 'vue'

import type { Tab } from '../workspace/layout'

const props = defineProps<{
  tabs: Tab[]
  activeId: string
}>()

const emit = defineEmits<{
  select: [tabId: string]
  close: [tabId: string]
  rename: [tabId: string, title: string]
  duplicate: [tabId: string]
  sftp: [tabId: string]
}>()

const MAX_VISIBLE = 8
const editingId = ref('')
const draft = ref('')
const showOverflow = ref(false)
const contextMenu = ref<{ tabId: string; x: number; y: number } | null>(null)

const visible = computed(() => props.tabs.slice(0, MAX_VISIBLE))
const overflow = computed(() => props.tabs.slice(MAX_VISIBLE))

function startRename(tab: Tab): void {
  editingId.value = tab.id
  draft.value = tab.title
}

function commitRename(): void {
  if (editingId.value && draft.value.trim()) {
    emit('rename', editingId.value, draft.value.trim())
  }
  editingId.value = ''
  draft.value = ''
}

function selectFromOverflow(tabId: string): void {
  emit('select', tabId)
  showOverflow.value = false
}

function openContextMenu(event: MouseEvent, tabId: string): void {
  contextMenu.value = {
    tabId,
    x: Math.min(event.clientX, window.innerWidth - 140),
    y: Math.min(event.clientY, window.innerHeight - 80),
  }
}

function closeFromMenu(): void {
  const id = contextMenu.value?.tabId
  contextMenu.value = null
  if (id) emit('close', id)
}

function duplicateFromMenu(): void {
  const id = contextMenu.value?.tabId
  contextMenu.value = null
  if (id) emit('duplicate', id)
}

function sftpFromMenu(): void {
  const id = contextMenu.value?.tabId
  contextMenu.value = null
  if (id) emit('sftp', id)
}
</script>

<template>
  <div class="tab-bar">
    <div class="tab-bar__list" role="tablist" aria-label="终端标签">
      <div
        v-for="tab in visible"
        :key="tab.id"
        class="tab"
        :class="{ 'tab--active': tab.id === activeId }"
        @contextmenu.prevent="openContextMenu($event, tab.id)"
      >
        <input
          v-if="editingId === tab.id"
          v-model="draft"
          class="tab__input"
          autofocus
          @blur="commitRename"
          @keydown.enter="commitRename"
          @keydown.esc="editingId = ''"
        />
        <button
          v-else
          type="button"
          role="tab"
          :aria-selected="tab.id === activeId"
          @click="emit('select', tab.id)"
          @dblclick="startRename(tab)"
        >
          {{ tab.title }}
        </button>
        <button
          v-if="editingId !== tab.id"
          type="button"
          class="tab__close"
          title="关闭标签"
          @click="emit('close', tab.id)"
        >
          ×
        </button>
      </div>

      <div v-if="overflow.length" class="tab-overflow">
        <button type="button" @click="showOverflow = !showOverflow">
          更多 ({{ overflow.length }})
        </button>
        <div v-if="showOverflow" class="tab-overflow__menu">
          <button
            v-for="tab in overflow"
            :key="tab.id"
            type="button"
            :class="{ 'tab--active': tab.id === activeId }"
            @click="selectFromOverflow(tab.id)"
            @contextmenu.prevent="openContextMenu($event, tab.id)"
          >
            {{ tab.title }}
          </button>
        </div>
      </div>
    </div>
  </div>

  <div
    v-if="contextMenu"
    class="context-menu-overlay"
    @click="contextMenu = null"
    @contextmenu.prevent="contextMenu = null"
  >
    <div
      class="context-menu"
      :style="{ left: `${contextMenu.x}px`, top: `${contextMenu.y}px` }"
      @click.stop
      @contextmenu.prevent
    >
      <button type="button" @click="closeFromMenu">关闭</button>
      <button type="button" @click="sftpFromMenu">SFTP</button>
      <button type="button" @click="duplicateFromMenu">复制</button>
    </div>
  </div>
</template>
