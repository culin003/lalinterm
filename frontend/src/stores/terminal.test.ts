import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useTerminalStore } from './terminal'

describe('terminal store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('reports and updates pane stats', () => {
    const store = useTerminalStore()

    store.report('pane-1', 10, 'connecting')
    expect(store.panes['pane-1']).toEqual({ lines: 10, status: 'connecting' })

    store.report('pane-1', 42, 'connected')
    expect(store.panes['pane-1']).toEqual({ lines: 42, status: 'connected' })
  })

  it('removes pane stats on unmount', () => {
    const store = useTerminalStore()

    store.report('pane-1', 20, 'connected')
    store.remove('pane-1')
    expect(store.panes['pane-1']).toBeUndefined()
  })

  it('tracks pane context for built-in snippet variables', () => {
    const store = useTerminalStore()

    expect(store.context('pane-1')).toEqual({ cwd: '', selection: '' })

    store.updateContext('pane-1', { cwd: '/srv/app' })
    expect(store.context('pane-1')).toEqual({ cwd: '/srv/app', selection: '' })

    store.updateContext('pane-1', { selection: 'hello' })
    expect(store.context('pane-1')).toEqual({ cwd: '/srv/app', selection: 'hello' })

    // 重新连接时清空旧上下文。
    store.updateContext('pane-1', { cwd: '', selection: '' })
    expect(store.context('pane-1')).toEqual({ cwd: '', selection: '' })
  })

  it('bounds the stored selection length', () => {
    const store = useTerminalStore()

    store.updateContext('pane-1', { selection: 'x'.repeat(5000) })
    expect(store.context('pane-1').selection).toHaveLength(4096)
  })

  it('drops pane context on unmount', () => {
    const store = useTerminalStore()

    store.updateContext('pane-1', { cwd: '/tmp' })
    store.remove('pane-1')
    expect(store.context('pane-1')).toEqual({ cwd: '', selection: '' })
  })

  it('tracks the pane that last received input', () => {
    const store = useTerminalStore()

    store.focusPane('pane-1')
    expect(store.focusedPaneId).toBe('pane-1')

    store.focusPane('pane-2')
    expect(store.focusedPaneId).toBe('pane-2')

    store.remove('pane-2')
    expect(store.focusedPaneId).toBe('')
  })

  it('tracks command history resize and notifies panes once per drag', () => {
    const store = useTerminalStore()

    expect(store.layoutResizing).toBe(false)
    expect(store.layoutResizeVersion).toBe(0)

    store.beginLayoutResize(800)
    expect(store.layoutResizing).toBe(true)
    expect(store.frozenLayoutWidth).toBe(800)

    // 松手时直接冻结到最终宽度，避免终端容器先撑满全宽的中间态。
    store.endLayoutResize(700)
    expect(store.layoutResizing).toBe(false)
    expect(store.frozenLayoutWidth).toBe(700)
    expect(store.layoutResizeVersion).toBe(1)

    // 重复结束（如 pointerup + pointercancel）不应多通知一次。
    store.endLayoutResize(700)
    expect(store.layoutResizeVersion).toBe(1)

    // 布局稳定后解除冻结，尺寸不再变化。
    store.clearLayoutFreeze()
    expect(store.frozenLayoutWidth).toBeNull()
  })

  it('tracks window resize and notifies panes once after the window settles', () => {
    vi.useFakeTimers()
    try {
      const store = useTerminalStore()

      expect(store.windowResizing).toBe(false)
      expect(store.windowResizeVersion).toBe(0)

      store.beginWindowResize()
      expect(store.windowResizing).toBe(true)

      // 拖动/最大化动画期间持续触发，不断重置静默计时器，保持「缩放中」。
      store.beginWindowResize()
      store.beginWindowResize()
      expect(store.windowResizing).toBe(true)

      // 尺寸稳定 250ms 后才结束，只通知一次。
      vi.advanceTimersByTime(250)
      expect(store.windowResizing).toBe(false)
      expect(store.windowResizeVersion).toBe(1)

      // 重复结束不重复通知。
      store.endWindowResize()
      expect(store.windowResizeVersion).toBe(1)
    } finally {
      vi.useRealTimers()
    }
  })
})
