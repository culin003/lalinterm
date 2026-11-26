import { defineStore } from 'pinia'
import { ref } from 'vue'

export interface PaneStats {
  lines: number
  status: string
}

// 终端运行时统计（不持久化）：由 TerminalPane 上报，状态栏读取。
export const useTerminalStore = defineStore('terminal', () => {
  const panes = ref<Record<string, PaneStats>>({})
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

  function report(paneId: string, lines: number, status: string): void {
    const current = panes.value[paneId]
    if (current && current.lines === lines && current.status === status) return
    panes.value = { ...panes.value, [paneId]: { lines, status } }
  }

  function remove(paneId: string): void {
    if (focusedPaneId.value === paneId) focusedPaneId.value = ''
    if (!panes.value[paneId]) return
    const next = { ...panes.value }
    delete next[paneId]
    panes.value = next
  }

  function focusPane(paneId: string): void {
    if (focusedPaneId.value === paneId) return
    focusedPaneId.value = paneId
  }

  return {
    panes,
    focusedPaneId,
    layoutResizing,
    layoutResizeVersion,
    frozenLayoutWidth,
    beginLayoutResize,
    endLayoutResize,
    clearLayoutFreeze,
    report,
    remove,
    focusPane,
  }
})
