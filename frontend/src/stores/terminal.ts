import { Events } from '@wailsio/runtime'
import { defineStore } from 'pinia'
import { ref } from 'vue'

export interface PaneStats {
  lines: number
  status: string
}

// 终端上下文（不持久化）：供片段内置变量 `${cwd}`（OSC 7）、`${selection}`
// 使用。选中文本可能很长，落库前先按上限截断。
export interface PaneContext {
  cwd: string
  selection: string
}

const emptyContext: PaneContext = { cwd: '', selection: '' }
const maxSelectionLength = 4096

// 终端运行时统计（不持久化）：由 TerminalPane 上报，状态栏读取。
export const useTerminalStore = defineStore('terminal', () => {
  const panes = ref<Record<string, PaneStats>>({})
  const contexts = ref<Record<string, PaneContext>>({})
  // 最近获得输入的窗格，右侧命令历史面板据此显示对应连接的记录。
  const focusedPaneId = ref('')

  // 右侧命令历史栏拖动期间，终端容器宽度会持续变化。此时暂停 xterm fit，
  // 避免每一帧都对整段 scrollback 做 reflow；拖动结束后用 version 通知
  // 各窗格补一次 fit + TerminalResize。
  const layoutResizing = ref(false)
  const layoutResizeVersion = ref(0)
  // 拖动命令历史栏时冻结当前终端容器宽度，由 Vue 统一写到 workspace-layout 上，
  // 避免手动 DOM 操作与响应式 patch 互相覆盖。
  const frozenLayoutWidth = ref<number | null>(null)

  function beginLayoutResize(width: number | null): void {
    frozenLayoutWidth.value = width
    layoutResizing.value = true
  }

  // finalWidth 为拖动结束后终端容器的最终宽度。直接冻结到该值，避免
  // 先清成 null 导致容器瞬间撑满、xterm 收到两次尺寸变化的中间态。
  function endLayoutResize(finalWidth: number | null = null): void {
    if (!layoutResizing.value) return
    layoutResizing.value = false
    frozenLayoutWidth.value = finalWidth
    layoutResizeVersion.value++
  }

  function clearLayoutFreeze(): void {
    if (layoutResizing.value) return
    frozenLayoutWidth.value = null
  }

  // 窗口级缩放/最大化/还原期间暂停 xterm fit：容器尺寸逐帧变化时 fit 会对整段
  // scrollback 做 reflow，是 Windows 下卡顿、右侧栏被挤的主要来源。尺寸稳定后
  // endWindowResize 递增版本号，各窗格据此统一补一次 fit。
  const windowResizing = ref(false)
  const windowResizeVersion = ref(0)
  let windowSettleTimer: ReturnType<typeof setTimeout> | null = null
  const windowSettleMs = 250

  // 开始（或持续）一次窗口缩放。WindowDidResize 会在拖动/最大化/还原动画期间
  // 连续触发，每次触发都重置静默计时器，只有尺寸真正稳定后才结束。
  function beginWindowResize(): void {
    windowResizing.value = true
    if (windowSettleTimer) clearTimeout(windowSettleTimer)
    windowSettleTimer = setTimeout(() => {
      windowSettleTimer = null
      endWindowResize()
    }, windowSettleMs)
  }

  function endWindowResize(): void {
    if (windowSettleTimer) {
      clearTimeout(windowSettleTimer)
      windowSettleTimer = null
    }
    if (!windowResizing.value) return
    windowResizing.value = false
    windowResizeVersion.value++
  }

  // 订阅系统窗口事件（应用生命周期内有效）。WindowMaximise/WindowRestore/
  // WindowUnMaximise 覆盖各平台的最大化与还原；Windows 原生拖动由
  // WindowStartResize/WindowEndResize 给出确定起止，其余平台由 WindowDidResize
  // 去抖兜底。beginWindowResize 自带静默计时器，即使某平台漏发结束事件也不会
  // 永久卡在「缩放中」。
  Events.On('common:WindowMaximise', () => beginWindowResize())
  Events.On('common:WindowRestore', () => beginWindowResize())
  Events.On('common:WindowUnMaximise', () => beginWindowResize())
  Events.On('common:WindowDidResize', () => beginWindowResize())
  Events.On('windows:WindowStartResize', () => beginWindowResize())
  Events.On('windows:WindowEndResize', () => endWindowResize())

  function report(paneId: string, lines: number, status: string): void {
    const current = panes.value[paneId]
    if (current && current.lines === lines && current.status === status) return
    panes.value = { ...panes.value, [paneId]: { lines, status } }
  }

  function remove(paneId: string): void {
    if (focusedPaneId.value === paneId) focusedPaneId.value = ''
    if (contexts.value[paneId]) {
      const nextContexts = { ...contexts.value }
      delete nextContexts[paneId]
      contexts.value = nextContexts
    }
    if (!panes.value[paneId]) return
    const next = { ...panes.value }
    delete next[paneId]
    panes.value = next
  }

  function updateContext(paneId: string, patch: Partial<PaneContext>): void {
    const current = contexts.value[paneId] ?? emptyContext
    const next: PaneContext = {
      cwd: patch.cwd ?? current.cwd,
      selection:
        patch.selection === undefined
          ? current.selection
          : Array.from(patch.selection).slice(0, maxSelectionLength).join(''),
    }
    if (next.cwd === current.cwd && next.selection === current.selection) return
    contexts.value = { ...contexts.value, [paneId]: next }
  }

  function context(paneId: string): PaneContext {
    return contexts.value[paneId] ?? emptyContext
  }

  function focusPane(paneId: string): void {
    if (focusedPaneId.value === paneId) return
    focusedPaneId.value = paneId
  }

  return {
    panes,
    contexts,
    focusedPaneId,
    layoutResizing,
    layoutResizeVersion,
    frozenLayoutWidth,
    beginLayoutResize,
    endLayoutResize,
    clearLayoutFreeze,
    windowResizing,
    windowResizeVersion,
    beginWindowResize,
    endWindowResize,
    report,
    remove,
    focusPane,
    updateContext,
    context,
  }
})
