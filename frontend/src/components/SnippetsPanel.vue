<script setup lang="ts">
import { Scope } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import type { Snippet, Var } from '@bindings/github.com/cooper/lalinterm/internal/snippet'
import { Dialogs } from '@wailsio/runtime'
import { computed, onMounted, reactive, ref, watch } from 'vue'

import { analyzeVariables, isBuiltinVariable, renderTemplate } from '../lib/snippetTemplate'
import { useCommandHistoryStore } from '../stores/commandHistory'
import { useSessionStore } from '../stores/session'
import { useSnippetsStore } from '../stores/snippets'
import { useTerminalStore } from '../stores/terminal'
import ConfirmDialog from './ConfirmDialog.vue'

const props = defineProps<{
  paneId: string
  hostId: string
}>()

const snippets = useSnippetsStore()
const history = useCommandHistoryStore()
const session = useSessionStore()
const terminal = useTerminalStore()

const query = ref('')
const selectedId = ref('')
const values = reactive<Record<string, string>>({})
const notice = ref('')
const blocked = ref('')
const transferring = ref(false)
const confirmInsert = ref<{ body: string; name: string } | null>(null)
const deleteTarget = ref<Snippet | null>(null)

interface Draft {
  id: string
  name: string
  description: string
  body: string
  group: string
  tags: string
  scope: Scope
  scopeRef: string
}

const editorOpen = ref(false)
const editor = reactive<Draft>(emptyDraft())

function emptyDraft(): Draft {
  return {
    id: '',
    name: '',
    description: '',
    body: '',
    group: '',
    tags: '',
    scope: Scope.ScopeGlobal,
    scopeRef: '',
  }
}

const hostRecord = computed(() => session.hosts.find((item) => item.id === props.hostId))

const hostTags = computed(() => hostRecord.value?.tags ?? [])

// 内置变量由当前主机上下文自动填充，用户只在插入表单里填其余变量。
function todayStamp(): string {
  const now = new Date()
  const pad = (value: number): string => String(value).padStart(2, '0')
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`
}

const builtinValues = computed<Record<string, string>>(() => {
  const ctx = terminal.context(props.paneId)
  return {
    host: hostRecord.value?.name ?? '',
    user: hostRecord.value?.user ?? '',
    hostname: hostRecord.value?.addr ?? '',
    date: todayStamp(),
    cwd: ctx.cwd,
    selection: ctx.selection,
  }
})

// 已由上下文自动填充的内置变量；上下文缺失（尚未收到 OSC 7、终端无选中）时
// 回退为普通变量，由用户在插入表单里填写。
function isAutoFilled(name: string): boolean {
  return isBuiltinVariable(name) && (builtinValues.value[name] ?? '') !== ''
}

const connected = computed(() => terminal.panes[props.paneId]?.status === 'connected')

const visible = computed(() => {
  const term = query.value.trim().toLowerCase()
  return snippets.forHost(props.hostId, hostTags.value).filter((item) => {
    if (!term) return true
    return (
      item.name.toLowerCase().includes(term) ||
      item.body.toLowerCase().includes(term) ||
      (item.description ?? '').toLowerCase().includes(term) ||
      (item.group ?? '').toLowerCase().includes(term)
    )
  })
})

const selected = computed<Snippet | null>(
  () => snippets.snippets.find((item) => item.id === selectedId.value) ?? null,
)

// 变量行来自正文；若片段声明了同名变量，则沿用其默认值与候选项。
const selectedVars = computed<Var[]>(() => {
  if (!selected.value) return []
  const declared = new Map((selected.value.variables ?? []).map((item) => [item.name, item]))
  return analyzeVariables(selected.value.body)
    .filter((ref) => !isAutoFilled(ref.name))
    .map((ref) => {
      const declaredVar = declared.get(ref.name)
      return {
        name: ref.name,
        default: declaredVar?.default ?? ref.fallback ?? '',
        options: declaredVar?.options ?? [],
        required: declaredVar?.required ?? ref.fallback === null,
      }
    })
})

// 片段正文里用到的内置变量及其自动填充值，用于在表单里提示。
const usedBuiltins = computed<Array<{ name: string; value: string }>>(() => {
  if (!selected.value) return []
  return analyzeVariables(selected.value.body)
    .filter((ref) => isAutoFilled(ref.name))
    .map((ref) => ({ name: ref.name, value: builtinValues.value[ref.name] ?? '' }))
})

const rendered = computed(() => {
  if (!selected.value) return { text: '', missing: [] }
  // 自动填充的内置变量优先于表单值（表单里可能残留同名空值）。
  const merged: Record<string, string> = { ...values }
  for (const [name, value] of Object.entries(builtinValues.value)) {
    if (value) merged[name] = value
  }
  return renderTemplate(selected.value.body, merged)
})

const canInsert = computed(() => rendered.value.missing.length === 0)

onMounted(() => {
  void snippets.ensureLoaded()
})

watch(
  () => props.hostId,
  () => {
    selectedId.value = ''
    notice.value = ''
    blocked.value = ''
  },
)

watch(selected, (item) => {
  notice.value = ''
  blocked.value = ''
  for (const key of Object.keys(values)) delete values[key]
  if (!item) return
  for (const ref of analyzeVariables(item.body)) {
    if (isAutoFilled(ref.name)) continue
    const declared = (item.variables ?? []).find((entry) => entry.name === ref.name)
    values[ref.name] = declared?.default ?? ref.fallback ?? ''
  }
})

function openSnippet(item: Snippet): void {
  selectedId.value = selectedId.value === item.id ? '' : item.id
}

// 排序基于未过滤的完整列表，因此搜索状态下禁用上下移动，避免歧义。
const ordered = computed(() => snippets.forHost(props.hostId, hostTags.value))
const canReorder = computed(() => query.value.trim() === '')

function move(item: Snippet, delta: number): void {
  if (!canReorder.value) return
  const list = ordered.value
  const index = list.findIndex((entry) => entry.id === item.id)
  const target = index + delta
  if (index < 0 || target < 0 || target >= list.length) return
  const ids = list.map((entry) => entry.id)
  ;[ids[index], ids[target]] = [ids[target]!, ids[index]!]
  void snippets.reorder(ids)
}

async function requestInsert(): Promise<void> {
  if (!selected.value || !canInsert.value) return
  const body = rendered.value.text
  const decision = await snippets.checkCommand(body)
  if (decision === 'allow') {
    insert(body, selected.value)
    return
  }
  if (decision === 'confirm') {
    confirmInsert.value = { body, name: selected.value.name }
    return
  }
  blocked.value = '该命令被策略引擎判定为禁止执行，已阻止插入。'
}

function confirmDangerousInsert(): void {
  const pending = confirmInsert.value
  confirmInsert.value = null
  if (pending && selected.value) insert(pending.body, selected.value)
}

function insert(body: string, item: Snippet): void {
  if (!connected.value) {
    blocked.value = '当前终端未连接，无法写入命令。'
    return
  }
  history.send(props.paneId, body)
  void snippets.recordUse(item.id)
  blocked.value = ''
  notice.value = `已写入「${item.name}」到终端输入行，请按回车执行。`
}

function startCreate(): void {
  Object.assign(editor, emptyDraft())
  editorOpen.value = true
}

function startEdit(item: Snippet): void {
  Object.assign(editor, {
    id: item.id,
    name: item.name,
    description: item.description ?? '',
    body: item.body,
    group: item.group ?? '',
    tags: (item.tags ?? []).join(', '),
    scope: item.scope,
    scopeRef: item.scope_ref ?? '',
  })
  editorOpen.value = true
}

async function saveEditor(): Promise<void> {
  const name = editor.name.trim()
  const body = editor.body.trim()
  if (!name || !body) return
  // 当前主机范围没有可见输入框，scope_ref 取当前面板主机；编辑已有片段时沿用其原值。
  const scopeRef =
    editor.scope === Scope.ScopeGlobal
      ? ''
      : editor.scope === Scope.ScopeHost
        ? editor.scopeRef.trim() || props.hostId.trim()
        : editor.scopeRef.trim()
  if (editor.scope === Scope.ScopeHost && !scopeRef) {
    blocked.value = '请先选择主机再保存当前主机片段'
    return
  }
  if (editor.scope === Scope.ScopeTag && !scopeRef) {
    blocked.value = '请填写标签名'
    return
  }
  blocked.value = ''

  const variables: Var[] = analyzeVariables(body)
    .filter((ref) => !isBuiltinVariable(ref.name))
    .map((ref) => ({
      name: ref.name,
      default: ref.fallback ?? undefined,
      required: ref.fallback === null,
    }))

  const base = editor.id ? snippets.snippets.find((item) => item.id === editor.id) : undefined
  const payload: Snippet = {
    ...(base ?? {
      id: '',
      order: 0,
      created_at: 0,
      updated_at: 0,
      use_count: 0,
    }),
    name,
    description: editor.description.trim() || undefined,
    body,
    variables,
    group: editor.group.trim() || undefined,
    tags: editor.tags
      .split(',')
      .map((tag) => tag.trim())
      .filter(Boolean),
    scope: editor.scope,
    scope_ref: scopeRef || undefined,
  }

  const saved = editor.id ? await snippets.update(payload) : await snippets.create(payload)
  if (saved) {
    editorOpen.value = false
    selectedId.value = saved.id
  }
}

async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value
  deleteTarget.value = null
  if (!target) return
  const ok = await snippets.remove(target.id)
  if (ok && selectedId.value === target.id) selectedId.value = ''
}

async function exportSnippets(): Promise<void> {
  if (transferring.value) return
  notice.value = ''
  blocked.value = ''
  transferring.value = true
  try {
    const picked = await Dialogs.SaveFile({
      Title: '导出命令片段',
      Filename: `snippets-${todayStamp()}.json`,
      Filters: [{ DisplayName: 'JSON 文件', Pattern: '*.json' }],
    })
    const path = typeof picked === 'string' ? picked : ''
    if (!path) return
    if (await snippets.exportToFile(path)) {
      notice.value = `已导出 ${snippets.snippets.length} 个片段到 ${path}`
    }
  } catch (cause) {
    blocked.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    transferring.value = false
  }
}

async function importSnippets(): Promise<void> {
  if (transferring.value) return
  notice.value = ''
  blocked.value = ''
  transferring.value = true
  try {
    const picked = await Dialogs.OpenFile({
      Title: '导入命令片段',
      Filters: [{ DisplayName: 'JSON 文件', Pattern: '*.json' }],
    })
    const path = typeof picked === 'string' ? picked : ''
    if (!path) return
    const result = await snippets.importFromFile(path)
    if (result) {
      notice.value = `导入完成：新增 ${result.added} 个，覆盖 ${result.replaced} 个`
    }
  } catch (cause) {
    blocked.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    transferring.value = false
  }
}

function scopeLabel(scope: Scope): string {
  switch (scope) {
    case Scope.ScopeTag:
      return '按标签'
    case Scope.ScopeHost:
      return '当前主机'
    default:
      return '全局'
  }
}
</script>

<template>
  <div class="snippet-panel">
    <header class="snippet-panel__head">
      <span class="snippet-panel__title">
        命令片段 <span class="snippet-panel__count">{{ visible.length }}</span>
      </span>
      <div class="snippet-panel__head-actions">
        <button
          type="button"
          class="snippet-panel__io"
          title="从 JSON 文件导入片段（按 ID 覆盖或新增）"
          :disabled="transferring"
          @click="importSnippets"
        >
          导入
        </button>
        <button
          type="button"
          class="snippet-panel__io"
          title="导出全部片段为 JSON（明文，不含凭据）"
          :disabled="transferring"
          @click="exportSnippets"
        >
          导出
        </button>
        <button type="button" class="snippet-panel__new" title="新建片段" @click="startCreate">
          ＋
        </button>
      </div>
    </header>

    <div class="snippet-panel__search">
      <input v-model="query" type="text" placeholder="搜索名称 / 正文 / 分组" />
    </div>

    <p v-if="snippets.error" class="error" role="alert">{{ snippets.error }}</p>
    <p v-if="notice" class="snippet-panel__notice">{{ notice }}</p>
    <p v-if="blocked" class="snippet-panel__blocked" role="alert">{{ blocked }}</p>

    <div class="snippet-panel__list">
      <p v-if="visible.length === 0" class="snippet-panel__empty">
        {{ query ? '没有匹配的片段' : '暂无命令片段，点击右上角 ＋ 新建' }}
      </p>
      <div v-for="item in visible" :key="item.id" class="snippet-panel__card">
        <button
          type="button"
          class="snippet-panel__row"
          :class="{ 'snippet-panel__row--active': item.id === selectedId }"
          @click="openSnippet(item)"
        >
          <span class="snippet-panel__name">{{ item.name }}</span>
          <span v-if="item.group" class="snippet-panel__group">{{ item.group }}</span>
          <span class="snippet-panel__body">{{ item.body }}</span>
          <span class="snippet-panel__meta">
            <span class="snippet-panel__scope">{{ scopeLabel(item.scope) }}</span>
            <span v-if="item.use_count > 0">用过 {{ item.use_count }} 次</span>
          </span>
        </button>
        <div class="snippet-panel__actions">
          <button type="button" title="上移" :disabled="!canReorder" @click="move(item, -1)">
            ↑
          </button>
          <button type="button" title="下移" :disabled="!canReorder" @click="move(item, 1)">
            ↓
          </button>
          <button type="button" title="编辑" @click="startEdit(item)">编辑</button>
          <button type="button" title="删除" @click="deleteTarget = item">删除</button>
        </div>
      </div>
    </div>

    <form v-if="selected" class="snippet-panel__insert" @submit.prevent="requestInsert">
      <h3>{{ selected.name }}</h3>
      <p v-if="selected.description" class="muted">{{ selected.description }}</p>

      <p v-if="usedBuiltins.length" class="snippet-panel__builtins">
        自动填充：
        <span v-for="entry in usedBuiltins" :key="entry.name" class="snippet-panel__builtin">
          {{ entry.name }}={{ entry.value || '（空）' }}
        </span>
      </p>

      <label v-for="item in selectedVars" :key="item.name" class="snippet-panel__field">
        <span>{{ item.name }}<em v-if="item.required"> *</em></span>
        <input
          v-model="values[item.name]"
          type="text"
          :list="item.options && item.options.length ? `snippet-opt-${item.name}` : undefined"
          :placeholder="item.default || '请输入'"
        />
        <datalist v-if="item.options && item.options.length" :id="`snippet-opt-${item.name}`">
          <option v-for="option in item.options" :key="option" :value="option"></option>
        </datalist>
      </label>

      <div class="snippet-panel__preview">
        <span class="snippet-panel__preview-label">预览</span>
        <pre :class="{ 'snippet-panel__preview--missing': rendered.missing.length > 0 }">{{
          rendered.text
        }}</pre>
      </div>
      <p v-if="rendered.missing.length > 0" class="snippet-panel__missing">
        缺少必填变量：{{ rendered.missing.join('、') }}
      </p>

      <div class="snippet-panel__insert-actions">
        <button type="button" @click="selectedId = ''">取消</button>
        <button type="submit" class="primary-button" :disabled="!canInsert">插入到终端</button>
      </div>
      <p class="snippet-panel__hint">插入只写回输入行，不会自动执行。</p>
    </form>

    <div v-if="editorOpen" class="modal-overlay" @click.self="editorOpen = false">
      <form class="modal-card snippet-editor" @submit.prevent="saveEditor">
        <header class="modal__header">
          <div>
            <span class="modal__eyebrow">Snippet</span>
            <h2>{{ editor.id ? '编辑片段' : '新建片段' }}</h2>
          </div>
          <button type="button" class="modal__close" aria-label="关闭" @click="editorOpen = false">
            ×
          </button>
        </header>
        <div class="modal__body snippet-editor__body">
          <label class="dialog-field">
            名称
            <input v-model="editor.name" type="text" required placeholder="重启服务" />
          </label>
          <label class="dialog-field">
            说明
            <input v-model="editor.description" type="text" placeholder="可选" />
          </label>
          <label class="dialog-field">
            命令正文
            <textarea
              v-model="editor.body"
              rows="4"
              required
              placeholder="systemctl restart ${service:-nginx}"
            ></textarea>
          </label>
          <p class="muted snippet-editor__tip">
            用 <code>${变量}</code> 声明占位符，<code>${变量:-默认值}</code> 指定默认值。
          </p>
          <label class="dialog-field">
            分组
            <input v-model="editor.group" type="text" placeholder="可选" />
          </label>
          <label class="dialog-field">
            标签
            <input v-model="editor.tags" type="text" placeholder="逗号分隔，如：prod, web" />
          </label>
          <label class="dialog-field">
            适用范围
            <select v-model="editor.scope">
              <option :value="Scope.ScopeGlobal">全局</option>
              <option :value="Scope.ScopeTag">按标签</option>
              <option :value="Scope.ScopeHost">当前主机</option>
            </select>
          </label>
          <label v-if="editor.scope === Scope.ScopeTag" class="dialog-field">
            标签名
            <input v-model="editor.scopeRef" type="text" :list="'snippet-scope-tags'" />
            <datalist id="snippet-scope-tags">
              <option v-for="tag in hostTags" :key="tag" :value="tag"></option>
            </datalist>
          </label>
          <p v-else-if="editor.scope === Scope.ScopeHost" class="muted">
            将限定在当前主机：{{ hostId || '未选择主机' }}
          </p>
          <footer class="modal__footer">
            <button type="button" @click="editorOpen = false">取消</button>
            <button type="submit" class="primary-button">保存</button>
          </footer>
        </div>
      </form>
    </div>

    <ConfirmDialog
      v-if="confirmInsert"
      title="危险命令确认"
      :message="`策略判定该命令需要确认，确认后仅写入输入行：${confirmInsert.body}`"
      confirm-label="仍要插入"
      danger
      @confirm="confirmDangerousInsert"
      @cancel="confirmInsert = null"
    />
    <ConfirmDialog
      v-if="deleteTarget"
      title="删除片段"
      :message="`确定删除「${deleteTarget.name}」？该操作不可撤销。`"
      confirm-label="删除"
      danger
      @confirm="confirmDelete"
      @cancel="deleteTarget = null"
    />
  </div>
</template>

<style scoped>
.snippet-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  font-size: 12px;
}

.snippet-panel__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 10px;
  border-bottom: 1px solid var(--border);
}

.snippet-panel__title {
  font-weight: 600;
}

.snippet-panel__count {
  margin-left: 4px;
  color: var(--muted);
}

.snippet-panel__head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.snippet-panel__io {
  padding: 2px 6px;
  font-size: 11px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: transparent;
  color: var(--text);
  cursor: pointer;
}

.snippet-panel__io:disabled {
  opacity: 0.5;
  cursor: default;
}

.snippet-panel__new {
  width: 22px;
  height: 22px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: transparent;
  color: var(--text);
  cursor: pointer;
  line-height: 1;
}

.snippet-panel__search {
  padding: 6px 10px;
}

.snippet-panel__search input {
  width: 100%;
}

.snippet-panel__list {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 0 10px 8px;
}

.snippet-panel__empty {
  color: var(--muted);
  padding: 12px 0;
}

.snippet-panel__card {
  border: 1px solid var(--border);
  border-radius: var(--radius);
  margin-bottom: 6px;
  overflow: hidden;
}

.snippet-panel__row {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
  padding: 6px 8px;
  text-align: left;
  background: var(--panel-raised);
  border: none;
  color: var(--text);
  cursor: pointer;
}

.snippet-panel__row--active {
  background: var(--accent-soft);
}

.snippet-panel__name {
  font-weight: 600;
}

.snippet-panel__group {
  color: var(--muted);
}

.snippet-panel__body {
  font-family: var(--font-mono, monospace);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--muted);
}

.snippet-panel__meta {
  display: flex;
  gap: 8px;
  color: var(--muted);
  font-size: 11px;
}

.snippet-panel__actions {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
  padding: 4px 8px;
  border-top: 1px solid var(--border);
}

.snippet-panel__actions button {
  font-size: 11px;
}

.snippet-panel__insert {
  border-top: 1px solid var(--border-strong);
  padding: 8px 10px;
  overflow-y: auto;
  max-height: 55vh;
}

.snippet-panel__insert h3 {
  margin: 0 0 4px;
}

.snippet-panel__field {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-bottom: 6px;
}

.snippet-panel__field em {
  color: var(--warning);
  font-style: normal;
}

.snippet-panel__builtins {
  margin: 4px 0;
  color: var(--muted);
  font-size: 11px;
}

.snippet-panel__builtin {
  display: inline-block;
  margin-right: 6px;
  padding: 0 4px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  font-family: var(--font-mono, monospace);
}

.snippet-panel__preview {
  margin-top: 6px;
}

.snippet-panel__preview-label {
  color: var(--muted);
}

.snippet-panel__preview pre {
  margin: 4px 0 0;
  padding: 6px;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  white-space: pre-wrap;
  word-break: break-all;
  font-family: var(--font-mono, monospace);
}

.snippet-panel__preview--missing {
  border-color: var(--danger) !important;
}

.snippet-panel__missing {
  color: var(--danger);
  margin: 4px 0;
}

.snippet-panel__insert-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 8px;
}

.snippet-panel__hint,
.snippet-panel__notice,
.snippet-panel__blocked {
  margin: 6px 0 0;
  font-size: 11px;
}

.snippet-panel__notice {
  color: var(--success);
  padding: 0 10px;
}

.snippet-panel__blocked {
  color: var(--danger);
  padding: 0 10px;
}

.snippet-editor {
  width: min(520px, 92vw);
}

.snippet-editor__body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.snippet-editor__tip code {
  color: var(--accent);
}
</style>
