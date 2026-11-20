<script setup lang="ts">
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { Events } from '@wailsio/runtime'
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { eventData } from '../lib/wailsEvent'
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
const status = ref<'idle' | 'connecting' | 'connected' | 'disconnected'>(
  props.pane.disconnected ? 'disconnected' : 'idle',
)
const error = ref('')

let terminal: Terminal | null = null
let fitAddon: FitAddon | null = null
let searchAddon: SearchAddon | null = null
let dataDisposable: { dispose(): void } | null = null
let unsubscribe: (() => void) | null = null
let observer: ResizeObserver | null = null
let resizeTimer: ReturnType<typeof setTimeout> | null = null

function encodeInput(value: string): string {
  const bytes = new TextEncoder().encode(value)
  let binary = ''
  for (const byte of bytes) binary += String.fromCharCode(byte)
  return btoa(binary)
}

function decodeOutput(value: string): Uint8Array {
  const binary = atob(value)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return bytes
}

function writeLine(text: string): void {
  terminal?.writeln(text)
}

onMounted(() => {
  terminal = new Terminal({
    fontFamily: "'JetBrains Mono', 'Noto Sans Mono', monospace",
    fontSize: 13,
    lineHeight: 1.35,
    scrollback: 1000,
    cursorBlink: true,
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
      if (window.confirm(`打开链接？\n${uri}`)) window.open(uri, '_blank', 'noopener,noreferrer')
    }),
  )

  if (host.value) {
    terminal.open(host.value)
    fitAddon.fit()
  }

  observer = new ResizeObserver(() => {
    if (!terminal || !fitAddon) return
    fitAddon.fit()
    if (resizeTimer) clearTimeout(resizeTimer)
    resizeTimer = setTimeout(() => {
      if (status.value === 'connected') {
        void AppService.TerminalResize(props.pane.id, terminal!.rows, terminal!.cols)
      }
    }, 120)
  })
  if (host.value) observer.observe(host.value)

  if (props.pane.host_id && !props.pane.disconnected) {
    void connect()
  } else {
    writeLine(props.pane.disconnected ? '[已断开] 点击“重新连接”恢复会话。' : '[尚未连接主机]')
  }
})

async function connect(): Promise<void> {
  if (!terminal || !props.pane.host_id || status.value === 'connecting') return
  status.value = 'connecting'
  error.value = ''
  try {
    await AppService.TerminalConnect(
      props.pane.id,
      props.pane.host_id,
      terminal.rows,
      terminal.cols,
    )
    status.value = 'connected'

    unsubscribe?.()
    unsubscribe = Events.On('terminal:event', (wailsEvent: unknown) => {
      const data = eventData<{
        pane_id: string
        type: string
        chunk?: { seq: number; data: string }
        text?: string
        err?: string
      }>(wailsEvent)
      if (!data || data.pane_id !== props.pane.id || !terminal) return
      if (data.type === 'terminal.output' && data.chunk) {
        terminal.write(decodeOutput(data.chunk.data))
        void AppService.TerminalAck(props.pane.id, data.chunk.seq)
      } else if (data.type === 'terminal.title' && data.text) {
        document.title = data.text
      } else if (data.type === 'terminal.dir' && data.text) {
        writeLine(`[当前目录] ${data.text}`)
      } else if (data.type === 'terminal.error' && data.err) {
        error.value = data.err
      } else if (data.type === 'terminal.disconnected') {
        status.value = 'disconnected'
        writeLine('\r\n[已断开]')
      }
    })

    dataDisposable?.dispose()
    dataDisposable = terminal.onData((data) => {
      void AppService.TerminalInput(props.pane.id, encodeInput(data)).catch((cause: unknown) => {
        error.value = cause instanceof Error ? cause.message : String(cause)
      })
    })
  } catch (cause) {
    status.value = 'disconnected'
    error.value = cause instanceof Error ? cause.message : String(cause)
    writeLine(`[连接失败] ${error.value}`)
  }
}

function disconnect(): void {
  unsubscribe?.()
  unsubscribe = null
  dataDisposable?.dispose()
  dataDisposable = null
  void AppService.TerminalDisconnect(props.pane.id)
  status.value = 'disconnected'
}

onBeforeUnmount(() => {
  if (status.value === 'connected') disconnect()
  observer?.disconnect()
  if (resizeTimer) clearTimeout(resizeTimer)
  terminal?.dispose()
  terminal = null
})

watch(
  () => props.pane.disconnected,
  (value) => {
    if (value && status.value === 'connected') disconnect()
  },
)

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
      <span class="pane-status" :class="`pane-status--${status}`">{{ status }}</span>
      <div class="pane-actions">
        <button type="button" title="水平分屏" @click="emit('split', 'horizontal')">⇔</button>
        <button type="button" title="垂直分屏" @click="emit('split', 'vertical')">⇕</button>
        <button
          v-if="pane.host_id && status !== 'connected'"
          type="button"
          class="pane-reconnect"
          @click="connect"
        >
          连接
        </button>
        <button v-if="status === 'connected'" type="button" @click="disconnect">断开</button>
        <button type="button" title="关闭窗格" @click="emit('close')">×</button>
      </div>
    </header>

    <div class="pane-search">
      <input v-model="query" type="search" placeholder="搜索终端输出" @keydown.enter="findNext" />
      <button type="button" @click="findPrevious">上一个</button>
      <button type="button" @click="findNext">下一个</button>
    </div>

    <p v-if="error" class="pane-error" role="alert">{{ error }}</p>
    <div ref="host" class="terminal-host"></div>
  </section>
</template>
