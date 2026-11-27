<script setup lang="ts">
import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'
import type { AIAttachment } from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import { Scope } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import DOMPurify from 'dompurify'
import { marked } from 'marked'
import { computed, nextTick, ref, watch } from 'vue'

import { insertCommand } from '../lib/terminalInput'
import { foldAiEvents, type ChatMessage } from '../lib/aiMessages'
import { renderTemplate } from '../lib/snippetTemplate'
import { useAiStore, type AiConversation } from '../stores/ai'
import { useCommandHistoryStore } from '../stores/commandHistory'
import { useSessionStore } from '../stores/session'
import { useSettingsStore } from '../stores/settings'
import { useSnippetsStore } from '../stores/snippets'
import { useTerminalStore } from '../stores/terminal'
import ConfirmDialog from './ConfirmDialog.vue'
import InputDialog from './InputDialog.vue'

const props = defineProps<{
  paneId: string
  hostId: string
}>()

const ai = useAiStore()
const history = useCommandHistoryStore()
const session = useSessionStore()
const settings = useSettingsStore()
const snippets = useSnippetsStore()
const terminal = useTerminalStore()
const prompt = ref('')
const selectedText = ref('')
const attachments = ref<AIAttachment[]>([])
const insertError = ref('')
const noteDraft = ref('')
const streamEl = ref<HTMLElement | null>(null)
const saveCommand = ref('')

const empty: AiConversation = { events: [], busy: false, error: '', turnID: '' }
const conversation = computed(() => ai.conversations[props.paneId] ?? empty)

const hostName = computed(
  () => session.hosts.find((host) => host.id === props.hostId)?.name ?? props.hostId,
)
const activeProfileName = computed(() => {
  const defaultID = settings.settings?.ai?.default_profile_id
  return (
    ai.profiles.find((profile) => profile.id === defaultID)?.name ??
    ai.profiles[0]?.name ??
    '未配置模型'
  )
})

const messages = computed<ChatMessage[]>(() => foldAiEvents(conversation.value.events))

watch(
  () => [messages.value.length, messages.value[messages.value.length - 1]?.text],
  async () => {
    await nextTick()
    streamEl.value?.scrollTo({ top: streamEl.value.scrollHeight })
  },
)

watch(
  () => props.hostId,
  async (hostID) => {
    if (!hostID) return
    await ai.loadNote(hostID)
    noteDraft.value = ai.notes[hostID] ?? ''
  },
  { immediate: true },
)

const recentCount = computed(() => settings.settings?.ai?.context_lines || 50)
const consentVisible = computed(
  () => ai.pendingConsent !== null && ai.pendingConsent.paneID === props.paneId,
)
const approvals = computed(() => ai.approvals[props.paneId] ?? [])
const connected = computed(() => terminal.panes[props.paneId]?.status === 'connected')

interface SnippetHint {
  type: 'snippet'
  snippet_id: string
  name: string
  body: string
  variables: Record<string, string>
}

interface SnippetSuggestion {
  key: number
  snippetID: string
  name: string
  rendered: string
  missing: string[]
}

const pendingSnippetInsert = ref<{ rendered: string; name: string; snippetID: string } | null>(null)

// 模型通过 resolve_snippet 只返回片段 ID、正文与变量；这里在本地重新渲染，
// 插入前仍走与片段面板完全相同的策略检查，绝不因为来自 AI 就跳过确认。
const snippetSuggestions = computed<SnippetSuggestion[]>(() => {
  const ctx = terminal.context(props.paneId)
  const out: SnippetSuggestion[] = []
  for (const event of conversation.value.events) {
    if (event.type !== 'tool_ui') continue
    const hint = event.data as SnippetHint | undefined
    if (!hint || hint.type !== 'snippet') continue
    const merged: Record<string, string> = { ...hint.variables }
    if (!merged.cwd && ctx.cwd) merged.cwd = ctx.cwd
    if (!merged.selection && ctx.selection) merged.selection = ctx.selection
    const result = renderTemplate(hint.body, merged)
    out.push({
      key: event.id,
      snippetID: hint.snippet_id,
      name: hint.name,
      rendered: result.text,
      missing: result.missing,
    })
  }
  return out
})

async function insertSnippet(suggestion: SnippetSuggestion): Promise<void> {
  insertError.value = ''
  if (suggestion.missing.length > 0) {
    insertError.value = `片段还缺变量：${suggestion.missing.join('、')}`
    return
  }
  if (!connected.value) {
    insertError.value = '当前终端未连接，无法写入命令。'
    return
  }
  const decision = await snippets.checkCommand(suggestion.rendered)
  if (decision === 'allow') {
    writeSnippet(suggestion)
    return
  }
  if (decision === 'confirm') {
    pendingSnippetInsert.value = {
      rendered: suggestion.rendered,
      name: suggestion.name,
      snippetID: suggestion.snippetID,
    }
    return
  }
  insertError.value = '该命令被策略引擎判定为禁止执行，已阻止插入。'
}

function writeSnippet(item: { rendered: string; name: string; snippetID: string }): void {
  history.send(props.paneId, item.rendered)
  void snippets.recordUse(item.snippetID)
}

function confirmSnippetInsert(): void {
  const pending = pendingSnippetInsert.value
  pendingSnippetInsert.value = null
  if (pending) writeSnippet(pending)
}

function renderMarkdown(text: string): string {
  const html = marked.parse(text, { async: false, gfm: true, breaks: true }) as string
  return DOMPurify.sanitize(html)
}

function extractCommand(text: string): string {
  const fenced = text.match(/```[a-zA-Z]*\n([\s\S]*?)```/)
  if (fenced?.[1]) return fenced[1].trim()
  const dollar = text.split('\n').find((line) => line.trimStart().startsWith('$ '))
  return dollar ? dollar.trimStart().slice(2).trim() : ''
}

function formatTime(at: number): string {
  return new Date(at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
}

async function submit(): Promise<void> {
  const value = prompt.value.trim()
  if (!value || conversation.value.busy) return
  prompt.value = ''
  const pending = attachments.value
  attachments.value = []
  selectedText.value = ''
  await ai.send(props.paneId, value, pending)
}

async function attachSelection(): Promise<void> {
  const text = selectedText.value.trim()
  if (!text) return
  attachments.value = [
    ...attachments.value,
    { kind: 'terminal_selection', source: props.paneId, text },
  ]
  selectedText.value = ''
}

async function attachRecent(): Promise<void> {
  try {
    const lines = (await AppService.TerminalScrollback(props.paneId)) ?? []
    const selected = lines.slice(-recentCount.value)
    if (selected.length === 0) return
    attachments.value = [
      ...attachments.value,
      {
        kind: 'recent_lines',
        source: props.paneId,
        text: selected.join('\n'),
        lines: selected.length,
      },
    ]
  } catch (cause) {
    insertError.value = cause instanceof Error ? cause.message : String(cause)
  }
}

function removeAttachment(index: number): void {
  attachments.value = attachments.value.filter((_, position) => position !== index)
}

async function insertSuggestion(command: string): Promise<void> {
  insertError.value = ''
  try {
    await insertCommand(props.paneId, command)
  } catch (cause) {
    insertError.value = cause instanceof Error ? cause.message : String(cause)
  }
}

function startSave(command: string): void {
  saveCommand.value = command
}

async function confirmSave(name: string): Promise<void> {
  const body = saveCommand.value
  saveCommand.value = ''
  if (!body) return
  insertError.value = ''
  const saved = await snippets.create({
    id: '',
    name,
    body,
    scope: Scope.ScopeGlobal,
    order: 0,
    created_at: 0,
    updated_at: 0,
    use_count: 0,
  })
  if (!saved) insertError.value = snippets.error || '保存片段失败'
}

function defaultName(command: string): string {
  const trimmed = command.trim().split('\n')[0] ?? ''
  return trimmed.length > 60 ? `${trimmed.slice(0, 57)}…` : trimmed
}

async function cancel(): Promise<void> {
  await ai.cancel(props.paneId)
}
</script>

<template>
  <section class="ai-chat">
    <header class="ai-chat__header">
      <div>
        <h2>AI 助手</h2>
        <span class="ai-chat__subtitle">{{ hostName || '当前连接' }}</span>
      </div>
      <span class="ai-chat__model">{{ activeProfileName }}</span>
    </header>

    <div ref="streamEl" class="ai-chat__stream">
      <div v-if="messages.length === 0" class="ai-chat__empty">
        <span class="ai-chat__empty-mark">✦</span>
        <p>开始一段对话</p>
        <span>可附加终端选区或最近输出；建议命令只写回本窗格，不会自动执行。</span>
      </div>

      <template v-for="message in messages" :key="message.id">
        <div class="ai-chat__row" :class="`ai-chat__row--${message.role}`">
          <span class="ai-chat__avatar">{{
            message.role === 'user' ? '你' : message.role === 'error' ? '!' : 'AI'
          }}</span>
          <div class="ai-chat__bubble">
            <div class="ai-chat__meta">
              <span>{{
                message.role === 'user' ? '你' : message.role === 'error' ? '系统错误' : '助手'
              }}</span>
              <span>{{ formatTime(message.at) }}</span>
            </div>
            <!-- Markdown 经 DOMPurify 净化后再渲染 -->
            <!-- eslint-disable vue/no-v-html -->
            <div
              v-if="message.role === 'assistant'"
              class="ai-chat__markdown"
              v-html="renderMarkdown(message.text)"
            ></div>
            <!-- eslint-enable vue/no-v-html -->
            <div v-else class="ai-chat__plain">{{ message.text }}</div>
            <div
              v-if="message.role === 'assistant' && extractCommand(message.text)"
              class="ai-chat__suggestion"
            >
              <code>{{ extractCommand(message.text) }}</code>
              <button type="button" @click="insertSuggestion(extractCommand(message.text))">
                插入终端
              </button>
              <button
                type="button"
                class="ai-chat__suggestion-save"
                @click="startSave(extractCommand(message.text))"
              >
                存为片段
              </button>
            </div>
          </div>
        </div>
      </template>

      <div v-for="suggestion in snippetSuggestions" :key="suggestion.key" class="ai-chat__snippet">
        <div class="ai-chat__snippet-head">
          <span class="ai-chat__snippet-label">复用片段</span>
          <span class="ai-chat__snippet-name">{{ suggestion.name }}</span>
        </div>
        <code class="ai-chat__snippet-cmd">{{ suggestion.rendered }}</code>
        <p v-if="suggestion.missing.length" class="ai-chat__snippet-missing">
          缺少变量：{{ suggestion.missing.join('、') }}
        </p>
        <div class="ai-chat__snippet-actions">
          <button
            type="button"
            :disabled="suggestion.missing.length > 0 || !connected"
            @click="insertSnippet(suggestion)"
          >
            插入终端
          </button>
        </div>
      </div>

      <div v-if="conversation.busy" class="ai-chat__row ai-chat__row--assistant">
        <span class="ai-chat__avatar">AI</span>
        <div class="ai-chat__bubble ai-chat__typing"><i></i><i></i><i></i></div>
      </div>
      <p v-if="insertError" class="ai-chat__error" role="alert">{{ insertError }}</p>
    </div>

    <div v-if="consentVisible" class="ai-chat__panel ai-chat__panel--consent" role="dialog">
      <strong>即将把以下内容发送到云端模型，确认继续？</strong>
      <pre>{{ ai.pendingConsent?.preview }}</pre>
      <div class="ai-chat__panel-actions">
        <button type="button" @click="ai.confirmConsent(false)">取消</button>
        <button type="button" class="primary-button" @click="ai.confirmConsent(true)">确认</button>
      </div>
    </div>

    <div v-if="approvals.length" class="ai-chat__panel ai-chat__panel--approval">
      <div v-for="(approval, index) in approvals" :key="approval.id" class="ai-approval">
        <div class="ai-approval__info">
          <strong>{{ approval.call.name }}</strong>
          <code>{{ approval.call.input }}</code>
          <span v-if="approval.call.risk">风险：{{ approval.call.risk }}</span>
          <span v-if="approval.call.reason">{{ approval.call.reason }}</span>
        </div>
        <div class="ai-approval__actions">
          <button type="button" @click="ai.decideApproval(paneId, index, true, false)">
            允许一次
          </button>
          <button type="button" @click="ai.decideApproval(paneId, index, true, true)">
            允许并记住
          </button>
          <button type="button" @click="ai.decideApproval(paneId, index, false, false)">
            拒绝
          </button>
        </div>
      </div>
    </div>

    <details v-if="attachments.length" class="ai-chat__details" open>
      <summary>本次附加的上下文</summary>
      <div class="ai-chat__attachments">
        <span v-for="(attachment, index) in attachments" :key="index" class="ai-attachment">
          {{ attachment.kind }}
          <button type="button" title="移除" @click="removeAttachment(index)">×</button>
        </span>
      </div>
    </details>

    <form class="ai-chat__compose" @submit.prevent="submit">
      <textarea
        v-model="prompt"
        rows="2"
        placeholder="输入问题…（Enter 发送，Shift+Enter 换行）"
        :disabled="conversation.busy"
        @keydown.enter.exact.prevent="submit"
      ></textarea>
      <div class="ai-chat__compose-actions">
        <button v-if="conversation.busy" type="button" @click="cancel">取消</button>
        <button type="button" @click="ai.clear(paneId)">清空</button>
        <button
          type="submit"
          class="primary-button"
          :disabled="conversation.busy || prompt.trim() === ''"
        >
          发送
        </button>
      </div>
    </form>

    <details class="ai-chat__details">
      <summary>上下文与主机笔记</summary>
      <div class="ai-chat__tools">
        <textarea
          v-model="selectedText"
          rows="2"
          placeholder="粘贴终端选中内容"
          :disabled="conversation.busy"
        ></textarea>
        <div class="ai-chat__compose-actions">
          <button type="button" :disabled="!selectedText.trim()" @click="attachSelection">
            附加选区
          </button>
          <button type="button" @click="attachRecent">附加最近 {{ recentCount }} 行</button>
        </div>
      </div>
      <div v-if="hostId" class="ai-chat__tools ai-chat__note">
        <textarea v-model="noteDraft" rows="2" placeholder="这台机器的备注"></textarea>
        <div class="ai-chat__compose-actions">
          <button type="button" @click="ai.saveNote(hostId, noteDraft)">保存笔记</button>
        </div>
      </div>
    </details>

    <InputDialog
      v-if="saveCommand"
      title="存为命令片段"
      label="片段名称"
      :value="defaultName(saveCommand)"
      placeholder="例如：查看磁盘占用"
      confirm-label="保存"
      @confirm="confirmSave"
      @cancel="saveCommand = ''"
    />

    <ConfirmDialog
      v-if="pendingSnippetInsert"
      title="危险命令确认"
      :message="`策略判定该片段需要确认，确认后仅写入输入行：${pendingSnippetInsert.rendered}`"
      confirm-label="仍要插入"
      danger
      @confirm="confirmSnippetInsert"
      @cancel="pendingSnippetInsert = null"
    />
  </section>
</template>
