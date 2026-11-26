<script setup lang="ts">
import { computed } from 'vue'

import { useCommandHistoryStore } from '../stores/commandHistory'

const props = defineProps<{
  paneId: string
  hostId: string
}>()

const history = useCommandHistoryStore()
const entries = computed(() => [...history.forHost(props.hostId)].reverse())

function replay(command: string): void {
  history.send(props.paneId, command)
}
</script>

<template>
  <div class="command-history__content">
    <header class="command-history__header">
      <span class="command-history__title"
        >命令历史 <span class="command-history__count">{{ entries.length }}</span></span
      >
      <button
        v-if="entries.length > 0"
        type="button"
        class="command-history__clear"
        title="清空当前连接的命令历史"
        @click="history.clear(hostId)"
      >
        清空
      </button>
    </header>
    <div v-memo="[entries]" class="command-history__list">
      <p v-if="entries.length === 0" class="command-history__empty">暂无命令记录</p>
      <template v-else>
        <button
          v-for="entry in entries"
          :key="entry.id"
          type="button"
          class="command-history__item"
          :title="`写回命令：${entry.command}`"
          @click="replay(entry.command)"
        >
          <span class="command-history__prompt">$</span>
          <span class="command-history__command">{{ entry.command }}</span>
        </button>
      </template>
    </div>
    <p class="command-history__hint">点击命令写回终端，按回车执行</p>
  </div>
</template>
