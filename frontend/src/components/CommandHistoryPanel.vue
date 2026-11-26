<script setup lang="ts">
import { Scope } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import { computed, ref } from 'vue'

import { useCommandHistoryStore } from '../stores/commandHistory'
import { useSnippetsStore } from '../stores/snippets'
import InputDialog from './InputDialog.vue'

const props = defineProps<{
  paneId: string
  hostId: string
}>()

const history = useCommandHistoryStore()
const snippets = useSnippetsStore()
const entries = computed(() => [...history.forHost(props.hostId)].reverse())

const saveCommand = ref('')

function replay(command: string): void {
  history.send(props.paneId, command)
}

function startSave(command: string): void {
  saveCommand.value = command
}

async function confirmSave(name: string): Promise<void> {
  const body = saveCommand.value
  saveCommand.value = ''
  if (!body) return
  await snippets.create({
    id: '',
    name,
    body,
    scope: Scope.ScopeGlobal,
    order: 0,
    created_at: 0,
    updated_at: 0,
    use_count: 0,
  })
}

function defaultName(command: string): string {
  const trimmed = command.trim().split('\n')[0] ?? ''
  return trimmed.length > 60 ? `${trimmed.slice(0, 57)}…` : trimmed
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
        <div v-for="entry in entries" :key="entry.id" class="command-history__row">
          <button
            type="button"
            class="command-history__item"
            :title="`写回命令：${entry.command}`"
            @click="replay(entry.command)"
          >
            <span class="command-history__prompt">$</span>
            <span class="command-history__command">{{ entry.command }}</span>
          </button>
          <button
            type="button"
            class="command-history__save"
            title="保存为命令片段"
            @click="startSave(entry.command)"
          >
            存为片段
          </button>
        </div>
      </template>
    </div>
    <p class="command-history__hint">点击命令写回终端，按回车执行</p>

    <InputDialog
      v-if="saveCommand"
      title="保存为命令片段"
      label="片段名称"
      :value="defaultName(saveCommand)"
      confirm-label="保存"
      @confirm="confirmSave"
      @cancel="saveCommand = ''"
    />
  </div>
</template>
