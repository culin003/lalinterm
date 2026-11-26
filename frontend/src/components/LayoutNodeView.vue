<script setup lang="ts">
import { computed } from 'vue'

import type { LayoutNode, SplitDirection } from '../workspace/layout'
import SftpFileManager from './SftpFileManager.vue'
import TerminalPane from './TerminalPane.vue'

defineOptions({ name: 'LayoutNodeView' })

const props = defineProps<{
  node: LayoutNode
  tabId: string
}>()

const emit = defineEmits<{
  split: [paneId: string, direction: SplitDirection]
  close: [paneId: string]
  ratio: [splitId: string, ratio: number]
  reconnect: [paneId: string]
  sftp: []
}>()

const pane = computed(() => props.node.pane)
const isSplit = computed(() => props.node.kind === 'split')
const children = computed(() => props.node.children ?? [])
const ratio = computed(() => props.node.ratio ?? 0.5)

function childStyle(index: number): Record<string, string> {
  const size = `${((index === 0 ? ratio.value : 1 - ratio.value) * 100).toFixed(2)}%`
  return props.node.direction === 'vertical' ? { height: size } : { width: size }
}

function onDividerDown(event: PointerEvent): void {
  const container = (event.currentTarget as HTMLElement).parentElement
  if (!container) return
  const bounds = container.getBoundingClientRect()

  const move = (pointer: PointerEvent): void => {
    const raw =
      props.node.direction === 'vertical'
        ? (pointer.clientY - bounds.top) / Math.max(bounds.height, 1)
        : (pointer.clientX - bounds.left) / Math.max(bounds.width, 1)
    emit('ratio', props.node.id, Math.min(0.9, Math.max(0.1, raw)))
  }
  const up = (): void => {
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', up)
  }

  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', up)
}
</script>

<template>
  <div v-if="pane" class="layout-pane">
    <SftpFileManager v-if="pane.kind === 'sftp'" :pane="pane" :tab-id="tabId" />
    <TerminalPane
      v-else
      :pane="pane"
      :tab-id="tabId"
      @split="(direction) => emit('split', pane?.id ?? '', direction)"
      @close="emit('close', pane?.id ?? '')"
      @reconnect="emit('reconnect', pane?.id ?? '')"
      @sftp="emit('sftp')"
    />
  </div>
  <div v-else-if="isSplit" class="layout-split" :class="`layout-split--${node.direction}`">
    <div :style="childStyle(0)" class="layout-split__child">
      <LayoutNodeView
        v-if="children[0]"
        :node="children[0]"
        :tab-id="tabId"
        @split="(id, direction) => emit('split', id, direction)"
        @close="(id) => emit('close', id)"
        @ratio="(id, value) => emit('ratio', id, value)"
        @reconnect="(id) => emit('reconnect', id)"
        @sftp="emit('sftp')"
      />
    </div>
    <div class="layout-split__divider" role="separator" @pointerdown="onDividerDown"></div>
    <div :style="childStyle(1)" class="layout-split__child">
      <LayoutNodeView
        v-if="children[1]"
        :node="children[1]"
        :tab-id="tabId"
        @split="(id, direction) => emit('split', id, direction)"
        @close="(id) => emit('close', id)"
        @ratio="(id, value) => emit('ratio', id, value)"
        @reconnect="(id) => emit('reconnect', id)"
        @sftp="emit('sftp')"
      />
    </div>
  </div>
</template>
