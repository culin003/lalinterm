<script setup lang="ts">
import { computed, ref, watch } from 'vue'

import { virtualRange, typeAheadMatch, type FileRow, type TypeAheadState } from '../sftp/virtual'

const props = defineProps<{
  entries: FileRow[]
  selected?: string
}>()

const emit = defineEmits<{
  open: [entry: FileRow]
  select: [entry: FileRow]
  contextmenu: [entry: FileRow, event: MouseEvent]
}>()

const ROW_HEIGHT = 24
const scrollTop = ref(0)
const viewport = ref(480)
const list = ref<HTMLElement | null>(null)
let typeAhead: TypeAheadState | null = null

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

// 滚动到指定行，保证键盘定位后选中的文件一定可见。
function reveal(index: number): void {
  const element = list.value
  if (!element) return
  const top = index * ROW_HEIGHT
  if (top < element.scrollTop) {
    element.scrollTop = top
  } else if (top + ROW_HEIGHT > element.scrollTop + element.clientHeight) {
    element.scrollTop = top + ROW_HEIGHT - element.clientHeight
  }
  scrollTop.value = element.scrollTop
  viewport.value = element.clientHeight
}

function select(index: number): void {
  const entry = props.entries[index]
  if (!entry) return
  emit('select', entry)
  reveal(index)
}

function onRowClick(entry: FileRow): void {
  list.value?.focus()
  emit('select', entry)
}

function onKeydown(event: KeyboardEvent): void {
  if (event.ctrlKey || event.metaKey || event.altKey) return
  if (event.key === 'Escape') {
    typeAhead = null
    return
  }
  if (event.key === 'Backspace') {
    if (!typeAhead) return
    event.preventDefault()
    const prefix = typeAhead.prefix.slice(0, -1)
    if (!prefix) {
      typeAhead = null
      return
    }
    const index = props.entries.findIndex((entry) =>
      entry.name.toLocaleLowerCase().startsWith(prefix.toLocaleLowerCase()),
    )
    if (index < 0) {
      typeAhead = null
      return
    }
    typeAhead = { prefix, index, at: Date.now() }
    select(index)
    return
  }
  const result = typeAheadMatch(props.entries, typeAhead, event.key, Date.now())
  if (!result) return
  event.preventDefault()
  typeAhead = result.state
  select(result.index)
}

// 目录切换后旧的前缀不再有意义。
watch(
  () => props.entries,
  () => {
    typeAhead = null
  },
)
</script>

<template>
  <div
    ref="list"
    class="file-list"
    tabindex="0"
    aria-label="文件列表，输入字母可快速定位文件"
    @scroll="onScroll"
    @keydown="onKeydown"
  >
    <div :style="{ height: `${entries.length * ROW_HEIGHT}px`, position: 'relative' }">
      <div
        v-for="row in visible"
        :key="row.entry.name"
        class="file-row"
        :class="{ 'file-row--selected': props.selected === row.entry.path }"
        :style="{ position: 'absolute', top: `${row.top}px`, height: `${ROW_HEIGHT}px` }"
        @click="onRowClick(row.entry)"
        @dblclick="emit('open', row.entry)"
        @contextmenu.prevent="emit('contextmenu', row.entry, $event)"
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
