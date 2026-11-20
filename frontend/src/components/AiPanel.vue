<script setup lang="ts">
import { ref } from 'vue'

import { useAiStore } from '../stores/ai'

const ai = useAiStore()
const prompt = ref('')

async function submit(): Promise<void> {
  const value = prompt.value.trim()
  if (!value) return
  prompt.value = ''
  await ai.send(value)
}
</script>

<template>
  <section class="ai-panel">
    <header class="workspace__header">
      <h1>AI 助手</h1>
      <span class="badge">M6 · 流式 / 工具审批</span>
    </header>

    <div class="ai-stream">
      <p v-if="ai.events.length === 0" class="muted">
        尚未连接模型服务；可配置 Provider 后流式对话。
      </p>
      <div
        v-for="event in ai.events"
        :key="event.id"
        class="ai-event"
        :class="`ai-event--${event.type}`"
      >
        <span class="ai-event__type">{{ event.type }}</span>
        <span class="ai-event__text">{{ event.text }}</span>
      </div>
      <p v-if="ai.error" class="error" role="alert">{{ ai.error }}</p>
    </div>

    <div v-if="ai.pending.length" class="ai-approvals">
      <div v-for="(request, index) in ai.pending" :key="request.id" class="ai-approval">
        <span>允许工具 {{ request.call.name }}？</span>
        <button type="button" @click="ai.decide(index, true)">允许一次</button>
        <button type="button" @click="ai.decide(index, false)">拒绝</button>
      </div>
    </div>

    <form class="ai-compose" @submit.prevent="submit">
      <input v-model="prompt" type="text" placeholder="输入任务…" :disabled="ai.busy" />
      <button type="submit" :disabled="ai.busy || prompt.trim() === ''">发送</button>
      <button type="button" @click="ai.clear()">清空</button>
    </form>
  </section>
</template>
