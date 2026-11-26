<script setup lang="ts">
import type {
  AIProfileInput,
  AIProfileView,
} from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { onMounted, reactive, ref } from 'vue'

import { useAiStore } from '../stores/ai'
import { useSettingsStore } from '../stores/settings'

const ai = useAiStore()
const settings = useSettingsStore()
const editingId = ref('')

const form = reactive<AIProfileInput>({
  name: '',
  kind: 'openai_compatible',
  base_url: 'http://127.0.0.1:11434/v1',
  api_key: '',
  model: '',
  timeout_sec: 30,
  max_tokens: 4096,
  context_window: 32768,
  output_reserve: 4096,
  cloud: false,
})

const summaryDrafts = reactive<Record<string, string>>({})

onMounted(() => {
  void ai.loadProfiles()
  void ai.loadHistory()
})

function edit(profile: AIProfileView): void {
  editingId.value = profile.id
  form.name = profile.name
  form.kind = profile.kind
  form.base_url = profile.base_url
  form.api_key = ''
  form.model = profile.model
  form.timeout_sec = profile.timeout_sec
  form.max_tokens = profile.max_tokens
  form.context_window = profile.context_window
  form.output_reserve = profile.output_reserve
  form.proxy = profile.proxy ?? ''
  form.cloud = profile.cloud
}

function reset(): void {
  editingId.value = ''
  Object.assign(form, {
    name: '',
    kind: 'openai_compatible',
    base_url: 'http://127.0.0.1:11434/v1',
    api_key: '',
    model: '',
    timeout_sec: 30,
    max_tokens: 4096,
    context_window: 32768,
    output_reserve: 4096,
    proxy: '',
    cloud: false,
  })
}

async function save(): Promise<void> {
  const ok = await ai.saveProfile({ ...form, id: editingId.value || undefined })
  if (ok) reset()
}

async function setDefault(id: string): Promise<void> {
  if (!settings.settings) return
  settings.settings.ai.default_profile_id = id
  await settings.save()
}

function isDefault(id: string): boolean {
  return settings.settings?.ai?.default_profile_id === id
}

async function toggleExec(event: Event): Promise<void> {
  if (!settings.settings) return
  settings.settings.ai.allow_command_execution = (event.target as HTMLInputElement).checked
  await settings.save()
}

async function remove(id: string): Promise<void> {
  if (editingId.value === id) reset()
  await ai.deleteProfile(id)
}
</script>

<template>
  <section class="ai-panel ai-settings">
    <header class="workspace__header">
      <h1>AI 配置</h1>
      <span class="badge">对话在每个 SSH 连接的右侧栏中</span>
    </header>

    <div class="ai-settings__body">
      <section class="section-card">
        <header class="section-card__head">
          <h2>Provider Profile</h2>
        </header>
        <div class="section-card__body">
          <p v-if="ai.profiles.length === 0" class="muted">还没有配置模型服务。</p>
          <div v-for="profile in ai.profiles" :key="profile.id" class="ai-profile-row">
            <div>
              <strong>{{ profile.name }}</strong>
              <span v-if="isDefault(profile.id)" class="badge">默认</span>
              <span class="muted">{{ profile.kind }} · {{ profile.model }}</span>
              <span class="muted">{{ profile.base_url }}</span>
              <span v-if="profile.has_key" class="muted">Key: {{ profile.masked_key }}</span>
            </div>
            <div class="ai-profile-row__actions">
              <button
                type="button"
                :disabled="isDefault(profile.id)"
                @click="setDefault(profile.id)"
              >
                设为默认
              </button>
              <button type="button" @click="edit(profile)">编辑</button>
              <button type="button" @click="remove(profile.id)">删除</button>
            </div>
          </div>
          <p v-if="ai.error" class="error" role="alert">{{ ai.error }}</p>
        </div>
      </section>

      <section class="section-card">
        <header class="section-card__head">
          <h2>对话历史</h2>
          <div class="section-card__actions">
            <button type="button" @click="ai.loadHistory()">刷新</button>
            <button type="button" @click="ai.wipeHistory()">清空</button>
          </div>
        </header>
        <div class="section-card__body">
          <p class="muted">只保存问题与回答；终端选区、日志片段等附件不会落盘。</p>
          <p v-if="ai.history.length === 0" class="muted">暂无历史。</p>
          <div v-for="entry in ai.history" :key="entry.id" class="ai-history-row">
            <strong>{{ entry.question }}</strong>
            <span class="muted">{{ entry.answer }}</span>
            <div class="ai-history-row__summary">
              <input
                v-model="summaryDrafts[entry.id]"
                type="text"
                :placeholder="entry.summary || '编辑摘要'"
              />
              <button
                type="button"
                @click="ai.editHistorySummary(entry.id, summaryDrafts[entry.id] ?? '')"
              >
                保存摘要
              </button>
              <button type="button" @click="ai.removeHistory(entry.id)">删除</button>
            </div>
          </div>
        </div>
      </section>

      <form class="section-card ai-settings__form" @submit.prevent="save">
        <header class="section-card__head">
          <h2>{{ editingId ? '编辑 Profile' : '新建 Profile' }}</h2>
        </header>
        <div class="section-card__body">
          <label>名称<input v-model="form.name" type="text" required /></label>
          <label>
            协议
            <select v-model="form.kind">
              <option value="openai_compatible">OpenAI 兼容（Chat Completions）</option>
              <option value="openai_responses">OpenAI Responses</option>
              <option value="anthropic">Anthropic Messages</option>
            </select>
          </label>
          <label>Base URL<input v-model="form.base_url" type="text" required /></label>
          <label
            >API Key<input v-model="form.api_key" type="password" placeholder="留空表示保持原值"
          /></label>
          <label>模型<input v-model="form.model" type="text" required /></label>
          <label
            >超时（秒）<input v-model.number="form.timeout_sec" type="number" min="1" max="300"
          /></label>
          <label>最大 token<input v-model.number="form.max_tokens" type="number" min="1" /></label>
          <label
            >上下文窗口<input v-model.number="form.context_window" type="number" min="1024"
          /></label>
          <label
            >输出预留<input v-model.number="form.output_reserve" type="number" min="0"
          /></label>
          <label>代理（可选）<input v-model="form.proxy" type="text" /></label>
          <label>
            <input v-model="form.cloud" type="checkbox" />
            云端端点（发送前需要确认）
          </label>
          <label>
            <input
              type="checkbox"
              :checked="settings.settings?.ai?.allow_command_execution ?? false"
              @change="toggleExec"
            />
            允许 AI 执行命令（默认关闭；开启后仍逐次审批）
          </label>
          <div class="ai-settings__actions">
            <button type="submit" class="primary-button" :disabled="ai.profilesLoading">
              保存
            </button>
            <button type="button" @click="reset">重置</button>
          </div>
        </div>
      </form>
    </div>
  </section>
</template>
