<script setup lang="ts">
import { computed, ref } from 'vue'

import { virtualRange, type FileRow } from '../sftp/virtual'

const props = defineProps<{
  entries: FileRow[]
}>()

const emit = defineEmits<{ open: [entry: FileRow] }>()

const ROW_HEIGHT = 24
const scrollTop = ref(0)
const viewport = ref(480)

const range = computed(() =>
  virtualRange(props.entries.length, scrollTop.value, viewport.value, ROW_HEIGHT),
)
const visible = computed(() =>
  props.entries.slice(range.value.start, range.value.end).map((entry, index) => ({
    entry,
    top: (range.value.start + index) * ROW_HEIGHT,
  })),
)

function onScroll(event: Event): void {
  const element = event.target as HTMLElement
  scrollTop.value = element.scrollTop
  viewport.value = element.clientHeight
}
</script>

<template>
  <div class="file-list" @scroll="onScroll">
    <div :style="{ height: `${entries.length * ROW_HEIGHT}px`, position: 'relative' }">
      <div
        v-for="row in visible"
        :key="row.entry.name"
        class="file-row"
        :style="{ position: 'absolute', top: `${row.top}px`, height: `${ROW_HEIGHT}px` }"
        @dblclick="emit('open', row.entry)"
      >
        <span class="file-row__name"
          >{{ row.entry.is_dir ? '📁' : '📄' }} {{ row.entry.name }}</span
        >
        <span class="file-row__size">{{ row.entry.size }}</span>
      </div>
      <p v-if="entries.length === 0" class="file-list__empty">连接主机后可浏览目录</p>
    </div>
  </div>
</template>
