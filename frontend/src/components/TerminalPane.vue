<script setup lang="ts">
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import { Events } from '@wailsio/runtime'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { eventData } from '../lib/wailsEvent'
import {
  appendOutputTail,
  commandFromRenderedLine,
  detectPasswordPrompt,
  isRecordableCommand,
} from '../terminal/history'
import { applyInputLine, initialInputLine, type InputLineState } from '../terminal/inputLine'
import { formatPastePreview, isMultiline } from '../terminal/paste'
import { stripMouseReports } from '../terminal/mouse'
import {
  isSudoOnlyInput,
  moveSuggestionIndex,
  stripSudo,
  suggestCommands,
  type CommandSuggestion,
} from '../terminal/suggestions'
import ConfirmDialog from './ConfirmDialog.vue'
import { useCommandHistoryStore } from '../stores/commandHistory'
import { useSettingsStore } from '../stores/settings'
import { useTerminalStore } from '../stores/terminal'
import type { Pane } from '../workspace/layout'

const props = defineProps<{
  pane: Pane
  tabId: string
}>()

// 分屏/关闭/重连事件保留在组件接口中，工具栏已从界面移除。
const emit = defineEmits<{
  split: [direction: 'horizontal' | 'vertical']
  close: []
  reconnect: []
  sftp: []
}>()

const terminalStore = useTerminalStore()
const settingsStore = useSettingsStore()
const commandHistory = useCommandHistoryStore()
const textDecoder = new TextDecoder()

const host = ref<HTMLDivElement | null>(null)
const query = ref('')
const searchVisible = ref(false)
const searchInput = ref<HTMLInputElement | null>(null)
const status = ref<'idle' | 'connecting' | 'connected' | 'disconnected'>(
  props.pane.disconnected ? 'disconnected' : 'idle',
)
const error = ref('')
const contextMenu = ref<{ x: number; y: number } | null>(null)
const linkDialog = ref<string | null>(null)
// 多行粘贴/片段注入前的确认：确认后再执行 send，避免一次回车连续执行多条命令。
const pasteConfirm = ref<{ preview: string; send: () => void } | null>(null)

function pasteConfirmEnabled(): boolean {
  return settingsStore.settings?.terminal.paste_confirm ?? true
}

// 需要确认时挂起 send，用户在对话框里确认后由 runPasteConfirm 触发。
function guardMultiline(text: string, send: () => void): void {
  if (pasteConfirmEnabled() && isMultiline(text)) {
    pasteConfirm.value = { preview: text, send }
    return
  }
  send()
}

function runPasteConfirm(): void {
  const pending = pasteConfirm.value
  pasteConfirm.value = null
  pending?.send()
}

const pastePreview = computed(() =>
  pasteConfirm.value ? formatPastePreview(pasteConfirm.value.preview) : '',
)

// 常用命令提示：只跟踪当前输入前缀，按 Linux 常用命令过滤。
const inputLine = ref<InputLineState>({ ...initialInputLine })
const suggestions = ref<CommandSuggestion[]>([])
const suggestionIndex = ref(0)
const maxSuggestions = 7
let suggestionSuppressed = false

function confirmOpenLink(): void {
  const uri = linkDialog.value
  linkDialog.value = null
  if (uri) window.open(uri, '_blank', 'noopener,noreferrer')
}

let terminal: Terminal | null = null
let fitAddon: FitAddon | null = null
let searchAddon: SearchAddon | null = null
let dataDisposable: { dispose(): void } | null = null
let writeParsedDisposable: { dispose(): void } | null = null
let selectionDisposable: { dispose(): void } | null = null
let unsubscribe: (() => void) | null = null
let observer: ResizeObserver | null = null
let resizeTimer: ReturnType<typeof setTimeout> | null = null
let fitRaf = 0
let fitDebounce: ReturnType<typeof setTimeout> | null = null
// 记录上次真正 fit 时 host 的尺寸；RO 回调即使因为 fit 引发的布局抖动再次触发，
// 只要 host 尺寸没变就跳过 reflow，切断「fit → 尺寸微变 → 再 fit」的循环。
let lastFitWidth = -1
let lastFitHeight = -1
let suppressResize = false
let suppressTimer: ReturnType<typeof setTimeout> | null = null
let statsTimer: ReturnType<typeof setTimeout> | null = null
let outputTail = ''
let awaitingPassword = false
// 自动重连：意外断开后按指数退避重试，手动断开后不再打扰。
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let reconnectAttempts = 0
let manualDisconnect = false
let disposed = false
const maxReconnectAttempts = 5
// 一旦在命令名后输入空格，本行都不再提示；回车/Ctrl+C 后才重置。
// 独立于输入行跟踪，即使跟踪中途失效也不会误弹提示。
let argumentStage = false

// 把当前 buffer 行数与连接状态上报给状态栏；输出高频时做节流。
function reportStats(): void {
  if (!terminal) return
  terminalStore.report(props.pane.id, terminal.buffer.active.length, status.value)
}

function scheduleReport(): void {
  if (statsTimer !== null) return
  statsTimer = setTimeout(() => {
    statsTimer = null
    reportStats()
  }, 200)
}

function sendInput(data: string): void {
  void AppService.TerminalInput(props.pane.id, encodeInput(data)).catch((cause: unknown) => {
    error.value = cause instanceof Error ? cause.message : String(cause)
  })
}

function hasPrintableInput(data: string): boolean {
  return Array.from(data).some((char) => {
    const code = char.codePointAt(0) ?? 0
    return code >= 0x20 && code !== 0x7f
  })
}

function refreshSuggestions(): void {
  if (
    argumentStage ||
    awaitingPassword ||
    suggestionSuppressed ||
    status.value !== 'connected' ||
    !inputLine.value.tracking
  ) {
    suggestions.value = []
    return
  }
  // 键入空格即进入参数阶段（sudo 之后的参数除外），立即关闭提示。
  const commandText = stripSudo(inputLine.value.text).command.trimStart()
  if (/\s/.test(commandText)) {
    suggestions.value = []
    return
  }
  suggestions.value = suggestCommands(inputLine.value.text, maxSuggestions)
  suggestionIndex.value = 0
}

// 插入提示项：远端 Shell 维护命令行，先退格清掉已输入的前缀再写入完整命令。
function acceptSuggestion(item: CommandSuggestion): void {
  if (status.value !== 'connected') return
  // sudo 前缀（含 -u user 等参数）要保留，只退掉真正的命令部分。
  const { prefix, command } = stripSudo(inputLine.value.text)
  const length = Array.from(command).length
  suggestionSuppressed = true
  argumentStage = true
  suggestions.value = []
  inputLine.value = { text: prefix + item.command, tracking: true }
  terminal?.focus()
  sendInput('\x7f'.repeat(length) + item.command)
}

// 提交时取出真正的命令：优先用跟踪到的输入行；
// 跟踪因 Tab 补全/方向键失效时，从终端当前行去掉 shell 提示符兜底。
function submittedCommand(): string {
  if (inputLine.value.tracking) return inputLine.value.text
  if (!terminal) return ''
  const buffer = terminal.buffer.active
  const lines: string[] = []
  for (let row = buffer.cursorY; row >= 0 && lines.length < 4; row -= 1) {
    const text = buffer.getLine(row)?.translateToString(true) ?? ''
    lines.unshift(text)
    if (/[$#>%]\s/.test(text)) break
  }
  return commandFromRenderedLine(lines.join(''))
}

// 终端键盘输入统一在这里分发；连接断开时按回车即可重连。
// 键盘粘贴（Ctrl+Shift+V）由 xterm 的 paste 逻辑经 onData 发送，同样要过
// 多行确认，否则一段多行内容会被远端 Shell 逐条执行。
function handleData(data: string): void {
  if (status.value === 'disconnected' && props.pane.host_id && data === '\r') {
    void connect()
    return
  }
  terminalStore.focusPane(props.pane.id)
  if (status.value !== 'connected') return

  // 密码输入期间不弹确认，避免密码出现在对话框预览里。
  if (!awaitingPassword && isMultiline(data)) {
    guardMultiline(data, () => sendTerminalData(data))
    return
  }
  sendTerminalData(data)
}

function sendTerminalData(raw: string): void {
  const data =
    (settingsStore.settings?.terminal.mouse_reporting ?? true) ? raw : stripMouseReports(raw)
  if (!data) return
  // 回车表示命令提交：记录前先取出当前输入行，随后 inputLine 会被重置。
  const submitted = data.includes('\r') || data.includes('\n')
  if (submitted && !awaitingPassword) {
    const command = submittedCommand()
    if (isRecordableCommand(command)) commandHistory.add(props.pane.host_id ?? '', command)
  }
  if (submitted || data.includes('\x03')) {
    awaitingPassword = false
    outputTail = ''
    argumentStage = false
  }

  // 密码输入期间只转发按键，不更新输入行也不弹提示，避免密码进入本地状态。
  if (awaitingPassword) {
    sendInput(data)
    return
  }

  if (hasPrintableInput(data)) suggestionSuppressed = false
  inputLine.value = applyInputLine(inputLine.value, data)
  refreshSuggestions()
  sendInput(data)
}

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

function cursorStyle(value: string | undefined): 'block' | 'bar' | 'underline' {
  return value === 'bar' || value === 'underline' ? value : 'block'
}

// 提示框跟随终端光标；光标接近底部时改为显示在光标上方。
const suggestionStyle = computed<Record<string, string>>(() => {
  const term = terminal
  const hostEl = host.value
  if (!term || !hostEl || suggestions.value.length === 0) return {} as Record<string, string>

  const cellWidth = (term.element?.clientWidth ?? hostEl.clientWidth) / Math.max(term.cols, 1)
  const cellHeight = (term.element?.clientHeight ?? hostEl.clientHeight) / Math.max(term.rows, 1)
  const paneEl = hostEl.parentElement
  const paneWidth = paneEl?.clientWidth ?? hostEl.clientWidth
  const paneHeight = paneEl?.clientHeight ?? hostEl.clientHeight
  const cursor = term.buffer.active
  const boxHeight = 26 + Math.min(suggestions.value.length, maxSuggestions) * 30

  let top = hostEl.offsetTop + (cursor.cursorY + 1) * cellHeight + 4
  if (top + boxHeight > paneHeight - 8) {
    top = hostEl.offsetTop + Math.max(0, cursor.cursorY * cellHeight - boxHeight)
  }
  const left = Math.min(
    hostEl.offsetLeft + cursor.cursorX * cellWidth + 4,
    Math.max(0, paneWidth - 300),
  )
  return { top: `${Math.round(top)}px`, left: `${Math.round(left)}px` }
})

// 终端外观完全来自设置：主题色板与字体参数在设置变更时即时更新。
function applyTerminalOptions(): void {
  if (!terminal) return
  terminal.options.theme = settingsStore.terminalColors
  const config = settingsStore.settings?.terminal
  if (config) {
    terminal.options.fontFamily = config.font_family || "'JetBrains Mono', monospace"
    terminal.options.fontSize = config.font_size || 14
    terminal.options.lineHeight = config.line_height || 1.35
    terminal.options.letterSpacing = config.letter_spacing ?? 0
    terminal.options.cursorStyle = cursorStyle(config.cursor)
    terminal.options.scrollback = config.scrollback || 1000
    host.value?.classList.toggle('terminal-host--ligatures', Boolean(config.ligatures))
  }
  // 视图被 v-show 隐藏时不要 fit，避免发送 0×0 尺寸。
  // 字号/行高变化必须强制 fit，同时刷新尺寸基准，避免 fitToHost 误判为「没变」。
  if (host.value && host.value.clientWidth > 0 && host.value.clientHeight > 0) {
    lastFitWidth = host.value.clientWidth
    lastFitHeight = host.value.clientHeight
    fitAddon?.fit()
  }
}

// 松手后的 fit 会改变 xterm 自身尺寸，反过来触发 ResizeObserver，形成
// 「fit → 尺寸变化 → 再 fit」的连锁更新，表现为布局缓慢恢复。短暂屏蔽
// 这段抖动，让最终尺寸只 reflow 一次。
function holdResizeUpdates(): void {
  suppressResize = true
  if (suppressTimer) clearTimeout(suppressTimer)
  suppressTimer = setTimeout(() => {
    suppressResize = false
    suppressTimer = null
  }, 250)
}

// 窗口缩放（最大化/还原/拖动边框）与分屏拖动会逐帧触发 ResizeObserver，
// 每帧 fit 都要 clear 整个渲染服务并对 scrollback 做 reflow，是卡顿的主要来源。
// 这里把 RO 驱动的 fit 收敛成尾随防抖：尺寸稳定 100ms 后才补一次 fit。
function scheduleFit(): void {
  if (fitDebounce) clearTimeout(fitDebounce)
  fitDebounce = setTimeout(() => {
    fitDebounce = null
    requestFit()
  }, 100)
}

// 仅当 host 尺寸与上次 fit 时不同才 reflow。窗口恢复/最大化时，fit 会改变 xterm
// 内部尺寸，反过来再触发 ResizeObserver；若 host 尺寸其实没变，这次 reflow 就是
// 多余的，直接跳过可切断连锁刷新。返回是否真正执行了 fit。
function fitToHost(): boolean {
  if (!terminal || !fitAddon || !host.value) return false
  const width = host.value.clientWidth
  const height = host.value.clientHeight
  // 视图被 v-show 隐藏时尺寸为 0，跳过 fit。
  if (width === 0 || height === 0) return false
  if (width === lastFitWidth && height === lastFitHeight) return false
  lastFitWidth = width
  lastFitHeight = height
  fitAddon.fit()
  return true
}

// 合并同一帧内的多次尺寸变化：每帧最多 fit 一次。
function requestFit(): void {
  if (fitRaf) return
  fitRaf = requestAnimationFrame(() => {
    fitRaf = 0
    if (!fitToHost()) return
    queueTerminalResize()
  })
}

// fit 完成后把新的行/列同步给远端，延迟 120ms 合并连续的 resize。
function queueTerminalResize(): void {
  if (resizeTimer) clearTimeout(resizeTimer)
  resizeTimer = setTimeout(() => {
    if (status.value === 'connected' && terminal) {
      void AppService.TerminalResize(props.pane.id, terminal.rows, terminal.cols)
    }
  }, 120)
}

// 布局/窗口尺寸变化结束后调用。必须在 DOM 应用新尺寸之后、浏览器渲染当前帧
// 之前同步 fit：rAF 会晚一帧，那一帧里容器已变窄而 xterm canvas 仍是旧尺寸，
// 表现为右侧栏拖动/折叠结束后界面闪一下（Windows WebView2 尤甚）。
function fitAfterLayoutChange(): void {
  if (fitDebounce) {
    clearTimeout(fitDebounce)
    fitDebounce = null
  }
  if (!fitToHost()) return
  holdResizeUpdates()
  queueTerminalResize()
}

onMounted(() => {
  terminal = new Terminal({
    cursorBlink: true,
    theme: settingsStore.terminalColors,
  })
  applyTerminalOptions()

  // Ctrl+F 查找；Ctrl+Shift+C 复制；Esc 关闭搜索。
  // 注意：Ctrl+Shift+V 不在这里处理——浏览器会触发 paste 事件，
  // 由 xterm 自身的 Clipboard 逻辑经 onData 发送，手动处理会导致粘贴两次。
  terminal.attachCustomKeyEventHandler((event: KeyboardEvent) => {
    // xterm 在 keydown 和 keyup 都会调用此处理器，只处理 keydown 避免操作执行两次。
    if (event.type !== 'keydown') return true
    const ctrl = event.ctrlKey || event.metaKey
    const key = event.key.toLowerCase()
    if (ctrl && key === 'f') {
      event.preventDefault()
      openSearch()
      return false
    }
    if (ctrl && event.shiftKey && key === 'c') {
      event.preventDefault()
      void copySelection()
      return false
    }
    if (event.key === 'Escape' && searchVisible.value) {
      event.preventDefault()
      closeSearch()
      return false
    }
    // 空格表示开始输入参数：整行后续都不再提示；sudo 自身的参数除外。
    // 不拦按键，空格仍交给远端 Shell。
    if (event.key === ' ') {
      if (!isSudoOnlyInput(inputLine.value.text)) argumentStage = true
      suggestions.value = []
    }
    // 有提示时：Tab 采用高亮项（默认第一个），↑/↓ 切换，Esc 关闭。
    if (event.key === 'Escape' && suggestions.value.length > 0) {
      event.preventDefault()
      suggestions.value = []
      return false
    }
    if (event.key === 'Tab' && !ctrl && !event.altKey && suggestions.value.length > 0) {
      event.preventDefault()
      const item = suggestions.value[suggestionIndex.value] ?? suggestions.value[0]
      if (item) acceptSuggestion(item)
      return false
    }
    if (event.key === 'ArrowDown' && suggestions.value.length > 0) {
      event.preventDefault()
      suggestionIndex.value = moveSuggestionIndex(
        suggestionIndex.value,
        1,
        suggestions.value.length,
      )
      return false
    }
    if (event.key === 'ArrowUp' && suggestions.value.length > 0) {
      event.preventDefault()
      suggestionIndex.value = moveSuggestionIndex(
        suggestionIndex.value,
        -1,
        suggestions.value.length,
      )
      return false
    }
    return true
  })

  fitAddon = new FitAddon()
  searchAddon = new SearchAddon()
  terminal.loadAddon(fitAddon)
  terminal.loadAddon(searchAddon)
  terminal.loadAddon(
    new WebLinksAddon((event, uri) => {
      if (!/^https?:\/\//i.test(uri)) return
      event.preventDefault()
      linkDialog.value = uri
    }),
  )

  if (host.value) {
    terminal.open(host.value)
    lastFitWidth = host.value.clientWidth
    lastFitHeight = host.value.clientHeight
    fitAddon.fit()
  }

  observer = new ResizeObserver((entries) => {
    if (!terminal || !fitAddon) return
    // 命令历史栏拖动或窗口缩放（最大化/还原/拖动边框）期间暂停 fit：
    // 容器每帧都变宽/变窄，fit 会对整段 scrollback 做 reflow，是卡顿的主要
    // 来源。结束后统一补一次。
    if (terminalStore.layoutResizing || terminalStore.windowResizing || suppressResize) return
    // 视图被 v-show 隐藏时尺寸为 0，跳过 fit，避免给远端发送 0×0。
    const rect = entries[0]?.contentRect
    if (!rect || rect.width === 0 || rect.height === 0) return
    // 连续尺寸变化期间只做最后一次 fit，避免每一帧都 reflow 整段 scrollback。
    scheduleFit()
  })
  if (host.value) observer.observe(host.value)
  dataDisposable = terminal.onData(handleData)
  // 本地回显、换行等不经过后端 chunk 的终端变化也在这里上报 buffer 行数。
  writeParsedDisposable = terminal.onWriteParsed(() => scheduleReport())
  // 记录当前选中文本，供片段内置变量 `${selection}` 使用。
  selectionDisposable = terminal.onSelectionChange(() => {
    const selection = terminal?.getSelection() ?? ''
    terminalStore.updateContext(props.pane.id, { selection })
    if (selection && (settingsStore.settings?.terminal.copy_on_select ?? false)) {
      void navigator.clipboard?.writeText(selection).catch(() => undefined)
    }
  })

  if (props.pane.host_id && !props.pane.disconnected) {
    void connect()
  } else {
    writeLine(props.pane.disconnected ? '[已断开] 按回车键重新连接。' : '[尚未连接主机]')
  }
  reportStats()
})

function autoReconnectEnabled(): boolean {
  return (
    Boolean(props.pane.host_id) &&
    !manualDisconnect &&
    (settingsStore.settings?.behavior.reconnect ?? true)
  )
}

function clearReconnectTimer(): void {
  if (reconnectTimer) clearTimeout(reconnectTimer)
  reconnectTimer = null
}

function scheduleReconnect(): void {
  if (disposed || !autoReconnectEnabled() || reconnectTimer) return
  if (reconnectAttempts >= maxReconnectAttempts) {
    writeLine('[自动重连已停止] 请按回车键手动重连。')
    return
  }
  reconnectAttempts += 1
  const delay = Math.min(1000 * 2 ** (reconnectAttempts - 1), 15000)
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null
    if (status.value !== 'connected' && terminal) void connect()
  }, delay)
}

async function connect(): Promise<void> {
  if (!terminal || !props.pane.host_id || status.value === 'connecting') return
  clearReconnectTimer()
  manualDisconnect = false
  status.value = 'connecting'
  error.value = ''
  // 重新连接后旧的目录/选中文本已失效，先清掉，等远端或用户重新提供。
  terminalStore.updateContext(props.pane.id, { cwd: '', selection: '' })
  try {
    await AppService.TerminalConnect(
      props.pane.id,
      props.pane.host_id,
      terminal.rows,
      terminal.cols,
    )
    // 组件在连接握手期间被卸载：释放后端会话，避免事件监听泄漏。
    if (disposed || !terminal) {
      void AppService.TerminalDisconnect(props.pane.id)
      return
    }
    status.value = 'connected'
    reconnectAttempts = 0
    outputTail = ''
    awaitingPassword = false
    argumentStage = false
    inputLine.value = { ...initialInputLine }
    suggestionSuppressed = false
    suggestions.value = []
    suggestionIndex.value = 0
    reportStats()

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
        const bytes = decodeOutput(data.chunk.data)
        terminal.write(bytes)
        outputTail = appendOutputTail(outputTail, textDecoder.decode(bytes))
        if (detectPasswordPrompt(outputTail) && !awaitingPassword) {
          awaitingPassword = true
          suggestions.value = []
          inputLine.value = { ...initialInputLine }
        }
        scheduleReport()
        void AppService.TerminalAck(props.pane.id, data.chunk.seq)
      } else if (data.type === 'terminal.title' && data.text) {
        document.title = data.text
      } else if (data.type === 'terminal.dir' && data.text) {
        terminalStore.updateContext(props.pane.id, { cwd: data.text })
        writeLine(`[当前目录] ${data.text}`)
      } else if (data.type === 'terminal.error' && data.err) {
        error.value = data.err
      } else if (data.type === 'terminal.disconnected') {
        status.value = 'disconnected'
        writeLine('\r\n[已断开] 按回车键重新连接。')
        reportStats()
        scheduleReconnect()
      }
    })
  } catch (cause) {
    if (disposed) return
    status.value = 'disconnected'
    error.value = cause instanceof Error ? cause.message : String(cause)
    writeLine(`[连接失败] ${error.value}`)
    reportStats()
    scheduleReconnect()
  }
}

function disconnect(): void {
  manualDisconnect = true
  clearReconnectTimer()
  reconnectAttempts = 0
  unsubscribe?.()
  unsubscribe = null
  void AppService.TerminalDisconnect(props.pane.id)
  terminalStore.updateContext(props.pane.id, { cwd: '', selection: '' })
  status.value = 'disconnected'
  outputTail = ''
  awaitingPassword = false
  argumentStage = false
  suggestions.value = []
  suggestionIndex.value = 0
  inputLine.value = { ...initialInputLine }
  suggestionSuppressed = false
  reportStats()
}

onBeforeUnmount(() => {
  disposed = true
  if (status.value === 'connected' || status.value === 'connecting') disconnect()
  observer?.disconnect()
  dataDisposable?.dispose()
  dataDisposable = null
  writeParsedDisposable?.dispose()
  writeParsedDisposable = null
  selectionDisposable?.dispose()
  selectionDisposable = null
  if (fitRaf) cancelAnimationFrame(fitRaf)
  if (fitDebounce) clearTimeout(fitDebounce)
  if (suppressTimer) clearTimeout(suppressTimer)
  if (resizeTimer) clearTimeout(resizeTimer)
  if (statsTimer) clearTimeout(statsTimer)
  clearReconnectTimer()
  terminalStore.remove(props.pane.id)
  terminal?.dispose()
  terminal = null
})

watch(
  () => props.pane.disconnected,
  (value) => {
    if (value && status.value === 'connected') disconnect()
  },
)

watch(
  [() => settingsStore.settings?.terminal, () => settingsStore.terminalColors],
  () => applyTerminalOptions(),
  { deep: true },
)

// 命令历史栏拖动结束后，按最终尺寸 fit 一次，并把结果同步给远端。
// flush: 'post' 保证在 DOM 应用新宽度之后、渲染之前同步 fit，避免容器已变窄
// 而 canvas 仍是旧尺寸的中间帧造成闪烁。
watch(
  () => terminalStore.layoutResizeVersion,
  () => {
    if (terminalStore.layoutResizing) return
    fitAfterLayoutChange()
  },
  { flush: 'post' },
)

// 窗口缩放/最大化/还原稳定后，按最终尺寸只 fit 一次，同样屏蔽 fit 引发的
// 后续抖动，切断「fit → 尺寸微变 → 再 fit」的连锁刷新。
watch(
  () => terminalStore.windowResizeVersion,
  () => {
    if (terminalStore.windowResizing) return
    fitAfterLayoutChange()
  },
  { flush: 'post' },
)

// 把命令写回本窗格但不发送回车，由用户自己决定何时执行。
// 历史回放与片段插入共用这条路径，多行片段在这里复用多行粘贴确认。
function injectCommand(command: string): void {
  suggestionSuppressed = true
  argumentStage = true
  suggestions.value = []
  const typed = Array.from(inputLine.value.text).length
  inputLine.value = { text: command, tracking: true }
  terminal?.focus()
  sendInput('\x7f'.repeat(typed) + command)
}

// 右侧命令历史/片段点击后，把命令写回本窗格但不发送回车。
watch(
  () => commandHistory.pending,
  (pending) => {
    if (!pending || pending.paneId !== props.pane.id || status.value !== 'connected') return
    const command = pending.command
    guardMultiline(command, () => injectCommand(command))
  },
)

function openSearch(): void {
  searchVisible.value = true
  void nextTick(() => searchInput.value?.focus())
}

function closeSearch(): void {
  searchVisible.value = false
  query.value = ''
  searchAddon?.clearDecorations()
  terminal?.focus()
}

function findNext(): void {
  if (query.value && searchAddon) searchAddon.findNext(query.value)
}

function findPrevious(): void {
  if (query.value && searchAddon) searchAddon.findPrevious(query.value)
}

async function copySelection(): Promise<void> {
  const text = terminal?.getSelection() ?? ''
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    // 复制后清空选中并归还焦点，避免焦点停在消失的菜单按钮上。
    terminal?.clearSelection()
    terminal?.focus()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  }
}

async function pasteText(): Promise<void> {
  if (status.value !== 'connected') return
  try {
    const text = await navigator.clipboard.readText()
    // 右键菜单会移除菜单按钮，先把焦点还给终端，再粘贴。
    terminal?.focus()
    if (!text) return
    // 交给 xterm 的 paste，复用它的换行转换与括号粘贴处理；
    // 多行确认统一由 paste 触发的 onData（handleData）完成。
    terminal?.paste(text)
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  }
}

function openContextMenu(event: MouseEvent): void {
  contextMenu.value = {
    x: Math.min(event.clientX, window.innerWidth - 140),
    y: Math.min(event.clientY, window.innerHeight - 130),
  }
}

function menuFind(): void {
  contextMenu.value = null
  openSearch()
}

function menuCopy(): void {
  contextMenu.value = null
  void copySelection()
}

function menuPaste(): void {
  contextMenu.value = null
  void pasteText()
}

function menuSftp(): void {
  contextMenu.value = null
  emit('sftp')
}
</script>

<template>
  <section class="terminal-pane" :aria-label="pane.title || '终端'">
    <div v-if="searchVisible" class="pane-search">
      <input
        ref="searchInput"
        v-model="query"
        type="search"
        placeholder="搜索终端输出 (Esc 关闭)"
        @keydown.enter.prevent="findNext"
        @keydown.esc.prevent="closeSearch"
      />
      <button type="button" @click="findPrevious">上一个</button>
      <button type="button" @click="findNext">下一个</button>
      <button type="button" title="关闭搜索" @click="closeSearch">×</button>
    </div>

    <p v-if="error" class="pane-error" role="alert">{{ error }}</p>
    <div ref="host" class="terminal-host" @contextmenu.prevent="openContextMenu"></div>

    <div
      v-if="suggestions.length > 0"
      class="command-suggest"
      :style="suggestionStyle"
      role="listbox"
      aria-label="常用命令提示"
    >
      <div class="command-suggest__hint">常用命令 · TAB 采用 · ↑↓ 选择 · Esc 关闭</div>
      <button
        v-for="(item, index) in suggestions"
        :key="item.command"
        type="button"
        role="option"
        :aria-selected="index === suggestionIndex"
        class="command-suggest__item"
        :class="{ 'command-suggest__item--active': index === suggestionIndex }"
        @mousedown.prevent="acceptSuggestion(item)"
      >
        <span class="command-suggest__command">{{ item.command }}</span>
        <span class="command-suggest__desc">{{ item.description }}</span>
      </button>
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
        <button type="button" @click="menuFind">
          查找 <span class="context-menu__key">Ctrl+F</span>
        </button>
        <button type="button" @click="menuCopy">
          复制 <span class="context-menu__key">Ctrl+Shift+C</span>
        </button>
        <button type="button" @click="menuPaste">
          粘贴 <span class="context-menu__key">Ctrl+Shift+V</span>
        </button>
        <button type="button" @click="menuSftp">SFTP</button>
      </div>
    </div>

    <ConfirmDialog
      v-if="linkDialog"
      title="打开链接"
      :message="`在浏览器中打开以下链接？\n${linkDialog}`"
      confirm-label="打开"
      @confirm="confirmOpenLink"
      @cancel="linkDialog = null"
    />

    <ConfirmDialog
      v-if="pasteConfirm"
      title="确认插入多行内容"
      :message="`以下内容包含多个换行，写入后可能一次执行多条命令：\n${pastePreview}`"
      confirm-label="写入"
      danger
      @confirm="runPasteConfirm"
      @cancel="pasteConfirm = null"
    />
  </section>
</template>
