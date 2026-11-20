<script setup lang="ts">
import { computed, ref } from 'vue'

import type { Tab } from '../workspace/layout'

const props = defineProps<{
  tabs: Tab[]
  activeId: string
}>()

const emit = defineEmits<{
  select: [tabId: string]
  new: []
  close: [tabId: string]
  rename: [tabId: string, title: string]
}>()

const MAX_VISIBLE = 8
const editingId = ref('')
const draft = ref('')
const showOverflow = ref(false)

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
</script>

<template>
  <div class="tab-bar">
    <div class="tab-bar__list" role="tablist" aria-label="终端标签">
      <div
        v-for="tab in visible"
        :key="tab.id"
        class="tab"
        :class="{ 'tab--active': tab.id === activeId }"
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
          >
            {{ tab.title }}
          </button>
        </div>
      </div>
    </div>

    <button type="button" class="tab-bar__add" title="新建终端" @click="emit('new')">+</button>
  </div>
</template>
