<script setup lang="ts">
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

import type { Pane } from '../workspace/layout'

const props = defineProps<{
  pane: Pane
  tabId: string
}>()

const emit = defineEmits<{
  split: [direction: 'horizontal' | 'vertical']
  close: []
  reconnect: []
}>()

const host = ref<HTMLDivElement | null>(null)
const query = ref('')

let terminal: Terminal | null = null
let fitAddon: FitAddon | null = null
let searchAddon: SearchAddon | null = null

onMounted(() => {
  terminal = new Terminal({
    fontFamily: "'JetBrains Mono', 'Noto Sans Mono', monospace",
    fontSize: 13,
    lineHeight: 1.35,
    scrollback: 1000,
    cursorBlink: true,
    disableStdin: props.pane.disconnected === true,
    theme: {
      background: '#0f1117',
      foreground: '#e7eaf3',
      cursor: '#5b8cff',
      selectionBackground: '#5b8cff55',
    },
  })

  fitAddon = new FitAddon()
  searchAddon = new SearchAddon()
  terminal.loadAddon(fitAddon)
  terminal.loadAddon(searchAddon)
  terminal.loadAddon(
    new WebLinksAddon((event, uri) => {
      if (!/^https?:\/\//i.test(uri)) return
      event.preventDefault()
      if (window.confirm(`打开链接？\n${uri}`)) {
        window.open(uri, '_blank', 'noopener,noreferrer')
      }
    }),
  )

  if (host.value) {
    terminal.open(host.value)
    fitAddon.fit()
  }
  terminal.writeln(
    props.pane.disconnected === true
      ? '[已断开] 点击“重新连接”恢复会话。'
      : `[终端 ${props.pane.title || props.pane.id}] 尚未连接 SSH 会话。`,
  )
})

watch(
  () => props.pane.disconnected,
  (disconnected) => {
    if (!terminal) return
    terminal.options.disableStdin = disconnected === true
    terminal.writeln(disconnected === true ? '\r\n[已断开]' : '\r\n[已重新连接]')
  },
)

onBeforeUnmount(() => {
  terminal?.dispose()
  terminal = null
  fitAddon = null
  searchAddon = null
})

function findNext(): void {
  if (query.value && searchAddon) searchAddon.findNext(query.value)
}

function findPrevious(): void {
  if (query.value && searchAddon) searchAddon.findPrevious(query.value)
}
</script>

<template>
  <section class="terminal-pane" :aria-label="pane.title || '终端'">
    <header class="pane-toolbar">
      <span class="pane-title">{{ pane.title || '终端' }}</span>
      <span v-if="pane.disconnected" class="pane-status pane-status--offline">已断开</span>
      <div class="pane-actions">
        <button type="button" title="水平分屏" @click="emit('split', 'horizontal')">⇔</button>
        <button type="button" title="垂直分屏" @click="emit('split', 'vertical')">⇕</button>
        <button
          v-if="pane.disconnected"
          type="button"
          class="pane-reconnect"
          @click="emit('reconnect')"
        >
          重新连接
        </button>
        <button type="button" title="关闭窗格" @click="emit('close')">×</button>
      </div>
    </header>

    <div class="pane-search">
      <input v-model="query" type="search" placeholder="搜索终端输出" @keydown.enter="findNext" />
      <button type="button" @click="findPrevious">上一个</button>
      <button type="button" @click="findNext">下一个</button>
    </div>

    <div ref="host" class="terminal-host"></div>
  </section>
</template>
