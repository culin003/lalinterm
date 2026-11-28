<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'

import { useTerminalStore } from '../stores/terminal'
import AiConversation from './AiConversation.vue'
import CommandHistoryPanel from './CommandHistoryPanel.vue'
import SnippetsPanel from './SnippetsPanel.vue'

type RightTab = 'history' | 'snippet' | 'ai'

const props = defineProps<{
  paneId: string
  hostId: string
}>()

const terminalStore = useTerminalStore()
const widthKey = 'lalinterm.commandHistory.width'
const collapsedKey = 'lalinterm.commandHistory.collapsed'
const tabKey = 'lalinterm.rightPanel.tab'
const minWidth = 180
const maxWidth = 600
const collapsedWidth = 32
const storedWidth = Number(localStorage.getItem(widthKey))
const width = ref(
  Number.isFinite(storedWidth) && storedWidth >= minWidth && storedWidth <= maxWidth
    ? storedWidth
    : 280,
)
const collapsed = ref(localStorage.getItem(collapsedKey) === '1')
const storedTab = localStorage.getItem(tabKey)
const initialTab: RightTab = storedTab === 'ai' || storedTab === 'snippet' ? storedTab : 'history'
const activeTab = ref<RightTab>(initialTab)
const resizing = ref(false)
const animating = ref(false)
const aside = ref<HTMLElement | null>(null)
let cleanupResize: (() => void) | null = null
let unfreezeTimer: ReturnType<typeof setTimeout> | null = null
let animTimer: ReturnType<typeof setTimeout> | null = null

watch(activeTab, (value) => {
  localStorage.setItem(tabKey, value)
})

const ariaLabel = computed(() => {
  if (activeTab.value === 'ai') return 'AI 助手'
  if (activeTab.value === 'snippet') return '命令片段'
  return '命令历史'
})

// 拖动/折叠动画期间右侧栏为 overlay 脱离文档流，workspace-layout 撑满整个
// workspace-content，因此其 clientWidth 就是「终端显示区总宽度」，且是整数像素。
// 用它减去右侧栏宽度得到精确的 xterm 容器宽度，与解冻后 flex 自动分配的宽度
// 完全一致，避免浮点误差在解冻瞬间触发一次多余的 fit（Windows 下闪一下的来源）。
function workspaceContentWidth(): number | null {
  const container = aside.value?.closest('.workspace-content')
  return container instanceof HTMLElement && container.clientWidth > 0
    ? container.clientWidth
    : null
}

function stopResize(): void {
  if (!cleanupResize) return
  cleanupResize()
  cleanupResize = null
  resizing.value = false
  document.body.classList.remove('is-resizing')
  localStorage.setItem(widthKey, String(width.value))

  const baseWidth = workspaceContentWidth()
  const panelWidth = width.value
  const finalWidth = baseWidth === null || panelWidth >= baseWidth ? null : baseWidth - panelWidth
  terminalStore.endLayoutResize(finalWidth)

  if (unfreezeTimer) clearTimeout(unfreezeTimer)
  unfreezeTimer = setTimeout(() => {
    unfreezeTimer = null
    terminalStore.clearLayoutFreeze()
  }, 150)
}

function finishToggle(): void {
  if (animTimer) {
    clearTimeout(animTimer)
    animTimer = null
  }
  if (!animating.value) return
  animating.value = false
  const baseWidth = workspaceContentWidth()
  const panelWidth = collapsed.value ? collapsedWidth : width.value
  const finalWidth = baseWidth === null || panelWidth >= baseWidth ? null : baseWidth - panelWidth
  resizing.value = false
  terminalStore.endLayoutResize(finalWidth)
  if (unfreezeTimer) clearTimeout(unfreezeTimer)
  unfreezeTimer = setTimeout(() => {
    unfreezeTimer = null
    terminalStore.clearLayoutFreeze()
  }, 150)
}

function toggleCollapsed(): void {
  if (cleanupResize) stopResize()
  finishToggle()
  resizing.value = true
  animating.value = true
  // 折叠/展开动画期间右侧栏浮在上方（overlay）脱离文档流，终端容器保持满宽稳定，
  // 无需再冻结 workspace-layout 宽度，避免与 flex 布局冲突导致 WebView2 闪烁。
  terminalStore.beginLayoutResize(null)
  collapsed.value = !collapsed.value
  localStorage.setItem(collapsedKey, collapsed.value ? '1' : '0')
  animTimer = setTimeout(() => {
    animTimer = null
    finishToggle()
  }, 200)
}

function startResize(event: PointerEvent): void {
  if (cleanupResize) stopResize()
  finishToggle()
  if (unfreezeTimer) {
    clearTimeout(unfreezeTimer)
    unfreezeTimer = null
  }
  const startX = event.clientX
  const startWidth = width.value
  const target = event.currentTarget as HTMLElement | null

  try {
    target?.setPointerCapture(event.pointerId)
  } catch {
    // Some environments do not support pointer capture.
  }
  document.body.classList.add('is-resizing')
  resizing.value = true
  // 拖动期间右侧栏为 overlay 脱离文档流，终端容器保持稳定，无需冻结其宽度。
  terminalStore.beginLayoutResize(null)

  const move = (next: PointerEvent) => {
    width.value = Math.min(maxWidth, Math.max(minWidth, startWidth + startX - next.clientX))
    localStorage.setItem(widthKey, String(width.value))
  }
  const up = () => stopResize()

  cleanupResize = () => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
    window.removeEventListener('pointercancel', up)
    try {
      target?.releasePointerCapture(event.pointerId)
    } catch {
      // Browsers auto-release on pointerup.
    }
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
  window.addEventListener('pointercancel', up)
}

onBeforeUnmount(() => {
  stopResize()
  finishToggle()
  if (animTimer) clearTimeout(animTimer)
  if (unfreezeTimer) clearTimeout(unfreezeTimer)
})
</script>

<template>
  <aside
    ref="aside"
    class="command-history right-panel"
    :class="{
      'command-history--overlay': resizing,
      'command-history--collapsed': collapsed,
      'command-history--animating': animating,
    }"
    :style="{ width: collapsed ? `${collapsedWidth}px` : `${width}px` }"
    :aria-label="ariaLabel"
  >
    <div
      class="command-history__resizer"
      title="拖动调整宽度"
      @pointerdown.prevent="startResize"
    ></div>
    <header class="command-history__header right-panel__header">
      <div class="right-panel__tabs" role="tablist">
        <button
          type="button"
          role="tab"
          class="right-panel__tab"
          :class="{ 'right-panel__tab--active': activeTab === 'history' }"
          :aria-selected="activeTab === 'history'"
          @click="activeTab = 'history'"
        >
          命令历史
        </button>
        <button
          type="button"
          role="tab"
          class="right-panel__tab"
          :class="{ 'right-panel__tab--active': activeTab === 'snippet' }"
          :aria-selected="activeTab === 'snippet'"
          @click="activeTab = 'snippet'"
        >
          命令片段
        </button>
        <button
          type="button"
          role="tab"
          class="right-panel__tab"
          :class="{ 'right-panel__tab--active': activeTab === 'ai' }"
          :aria-selected="activeTab === 'ai'"
          @click="activeTab = 'ai'"
        >
          AI 助手
        </button>
      </div>
      <button
        type="button"
        class="command-history__toggle"
        :title="collapsed ? '展开侧栏' : '收缩侧栏'"
        :aria-label="collapsed ? '展开侧栏' : '收缩侧栏'"
        @click="toggleCollapsed"
      >
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path
            :d="collapsed ? 'M10.5 3 L5.5 8 L10.5 13' : 'M5.5 3 L10.5 8 L5.5 13'"
            fill="none"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </button>
    </header>
    <div class="right-panel__body">
      <CommandHistoryPanel
        v-if="activeTab === 'history'"
        :pane-id="props.paneId"
        :host-id="props.hostId"
      />
      <SnippetsPanel
        v-else-if="activeTab === 'snippet'"
        :pane-id="props.paneId"
        :host-id="props.hostId"
      />
      <AiConversation v-else :pane-id="props.paneId" :host-id="props.hostId" />
    </div>
  </aside>
</template>
