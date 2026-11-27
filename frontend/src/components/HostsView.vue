<script setup lang="ts">
import type {
  HostInput,
  HostTestResult,
} from '@bindings/github.com/cooper/lalinterm/internal/app/models'
import type { Host } from '@bindings/github.com/cooper/lalinterm/internal/host'
import { computed, ref, watch } from 'vue'

import { useProxyStore } from '../stores/proxy'
import { useSessionStore } from '../stores/session'
import { useWorkspaceStore } from '../stores/workspace'
import { nextTabTitle } from '../workspace/layout'
import ConfirmDialog from './ConfirmDialog.vue'
import FilePicker from './FilePicker.vue'

const session = useSessionStore()
const workspace = useWorkspaceStore()
const proxy = useProxyStore()

const emit = defineEmits<{ connected: []; proxy: [] }>()

type AuthType = 'password' | 'key'

interface JumpForm {
  // id 非空表示引用已保存的跳板主机（编辑时回填），保存时走 jump_ids。
  id?: string
  name: string
  addr: string
  port: number
  user: string
  authType: AuthType
  password: string
  keyPath: string
  passphrase: string
}

function newJumpForm(): JumpForm {
  return {
    name: '',
    addr: '',
    port: 22,
    user: '',
    authType: 'password',
    password: '',
    keyPath: '',
    passphrase: '',
  }
}

const authType = ref<AuthType>('password')
const showAdd = ref(false)
const pickerOpen = ref(false)
const pickerJumpIndex = ref<number | null>(null)
const useJump = ref(false)
const jumps = ref<JumpForm[]>([])
const removeTarget = ref<Host | null>(null)
const editingId = ref<string | null>(null)
// 编辑前主机已保存的认证类型：留空私钥只在原本就用私钥的主机上复用旧凭据。
const storedAuthType = ref<AuthType>('password')
const rowMenu = ref<{ host: Host; x: number; y: number } | null>(null)
const testing = ref(false)
const testResult = ref<HostTestResult | null>(null)
const testError = ref('')
const form = ref({
  name: '',
  addr: '',
  port: 22,
  user: '',
  password: '',
  keyPath: '',
  passphrase: '',
})

const query = ref('')

// 按名称或地址（IP/域名）模糊匹配，大小写不敏感。
const filteredHosts = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return session.hosts
  return session.hosts.filter(
    (host) => host.name.toLowerCase().includes(q) || host.addr.toLowerCase().includes(q),
  )
})

watch(useJump, (enabled) => {
  if (enabled && jumps.value.length === 0) jumps.value = [newJumpForm()]
  if (!enabled) jumps.value = []
})

function addJump(): void {
  jumps.value.push(newJumpForm())
}

function removeJump(index: number): void {
  jumps.value.splice(index, 1)
}

function resetForm(): void {
  authType.value = 'password'
  useJump.value = false
  jumps.value = []
  pickerOpen.value = false
  pickerJumpIndex.value = null
  testing.value = false
  testResult.value = null
  testError.value = ''
  editingId.value = null
  storedAuthType.value = 'password'
  form.value = {
    name: '',
    addr: '',
    port: 22,
    user: '',
    password: '',
    keyPath: '',
    passphrase: '',
  }
}

function openAdd(): void {
  resetForm()
  session.error = ''
  showAdd.value = true
}

// 编辑：回填基础字段与凭据类型；凭据留空表示保持不变；跳板链回填为引用形式。
async function openEdit(host: Host): Promise<void> {
  resetForm()
  editingId.value = host.id
  form.value.name = host.name
  form.value.addr = host.addr
  form.value.port = host.port
  form.value.user = host.user
  authType.value = (await session.hostAuthType(host.id)) === 'key' ? 'key' : 'password'
  storedAuthType.value = authType.value
  const ids = host.jump_ids ?? []
  useJump.value = ids.length > 0
  jumps.value = ids.map((id) => {
    const saved = session.hosts.find((item) => item.id === id)
    return {
      id,
      name: saved?.name ?? '',
      addr: saved?.addr ?? '',
      port: saved?.port ?? 22,
      user: saved?.user ?? '',
      authType: 'password' as AuthType,
      password: '',
      keyPath: '',
      passphrase: '',
    }
  })
  session.error = ''
  showAdd.value = true
}

function closeAdd(): void {
  showAdd.value = false
  pickerOpen.value = false
}

function openRowMenu(host: Host, event: MouseEvent): void {
  rowMenu.value = {
    host,
    x: Math.min(event.clientX, window.innerWidth - 150),
    y: Math.min(event.clientY, window.innerHeight - 180),
  }
}

function closeRowMenu(): void {
  rowMenu.value = null
}

function menuNewConnect(): void {
  const host = rowMenu.value?.host
  closeRowMenu()
  if (host) newConnect(host.id)
}

function menuProxy(): void {
  const host = rowMenu.value?.host
  closeRowMenu()
  if (host) void openProxy(host.id)
}

function menuEdit(): void {
  const host = rowMenu.value?.host
  closeRowMenu()
  if (host) void openEdit(host)
}

function menuRemove(): void {
  const host = rowMenu.value?.host
  closeRowMenu()
  if (host) askRemove(host.id)
}

function chooseKeyFile(jumpIndex: number | null): void {
  pickerJumpIndex.value = jumpIndex
  pickerOpen.value = true
}

function onKeySelected(path: string): void {
  if (pickerJumpIndex.value === null) {
    form.value.keyPath = path
  } else {
    const jump = jumps.value[pickerJumpIndex.value]
    if (jump) jump.keyPath = path
  }
  pickerOpen.value = false
  pickerJumpIndex.value = null
}

function credentialFields(current: {
  authType: AuthType
  password: string
  keyPath: string
  passphrase: string
}): { password: string; key_path?: string; passphrase?: string } {
  return current.authType === 'key'
    ? { password: '', key_path: current.keyPath.trim(), passphrase: current.passphrase }
    : { password: current.password }
}

// 校验并组装提交载荷；保存与连接测试共用，保证两者测试的是同一份配置。
function buildPayload(): HostInput | null {
  // 编辑原本用私钥的主机时，留空表示沿用已保存的私钥（后端同样按空值保留）。
  const keepsStoredKey =
    Boolean(editingId.value) && storedAuthType.value === 'key' && authType.value === 'key'
  if (authType.value === 'key' && !form.value.keyPath.trim() && !keepsStoredKey) {
    session.error = '请先选择目标主机的私钥文件'
    return null
  }
  if (useJump.value) {
    for (const [index, jump] of jumps.value.entries()) {
      // 引用的已保存跳板主机不需要重新填写连接信息。
      if (jump.id) continue
      if (!jump.addr.trim() || !jump.user.trim()) {
        session.error = `跳板机 ${index + 1} 的地址和用户名为必填`
        return null
      }
      if (jump.authType === 'key' && !jump.keyPath.trim()) {
        session.error = `跳板机 ${index + 1} 请先选择私钥文件`
        return null
      }
    }
  }
  const active = useJump.value ? jumps.value : []
  return {
    host_id: editingId.value ?? undefined,
    name: form.value.name.trim(),
    addr: form.value.addr.trim(),
    port: form.value.port,
    user: form.value.user.trim(),
    ...credentialFields({ ...form.value, authType: authType.value }),
    jump_ids: active.filter((jump) => jump.id).map((jump) => jump.id!),
    jumps: active
      .filter((jump) => !jump.id)
      .map((jump) => ({
        name: jump.name.trim(),
        addr: jump.addr.trim(),
        port: jump.port,
        user: jump.user.trim(),
        ...credentialFields(jump),
      })),
  }
}

async function add(): Promise<void> {
  const payload = buildPayload()
  if (!payload) return
  const host = editingId.value
    ? await session.updateHost({ ...payload, id: editingId.value })
    : await session.addHost(payload)
  if (!host) return
  closeAdd()
}

// 连接测试：走与真实连接相同的拨号/跳板/主机密钥校验路径，但不保存任何数据。
async function testConnection(): Promise<void> {
  const payload = buildPayload()
  if (!payload) return
  testing.value = true
  testResult.value = null
  testError.value = ''
  const result = await session.testHost(payload)
  testing.value = false
  if (result) testResult.value = result
  else testError.value = session.error || '连接测试失败'
}

// 新连接：总是为该主机创建一个新 tab（新的 SSH 会话）。
// 已有该主机的 tab 时，用「主机名称-序号」区分，避免重名。
// 只创建 tab 并切换到终端视图；实际的 SSH 连接由 TerminalPane 挂载时发起，
// 保证事件监听与连接生命周期由同一个组件管理，避免重复建立会话。
function newConnect(id: string): void {
  const host = session.hosts.find((item) => item.id === id)
  if (!host) return
  const title = nextTabTitle(workspace.workspace.tabs, host.id, host.name)
  if (workspace.createTab(title, host.id)) emit('connected')
}

// SFTP：在终端区域打开一个文件管理 tab，左本地、右远程。
function openSftp(id: string): void {
  const host = session.hosts.find((item) => item.id === id)
  if (!host) return
  if (workspace.createSftpTab(`SFTP: ${host.name}`, host.id)) emit('connected')
}

// 打开：若终端已有该主机的 tab 就定位过去，否则走新连接逻辑。
function open(id: string): void {
  const existing = workspace.workspace.tabs.find((tab) => tab.host_id === id)
  if (existing) {
    workspace.activate(existing.id)
    emit('connected')
    return
  }
  newConnect(id)
}

// 通过该主机（含跳板链）开启 SOCKS5 代理，并跳转到代理页查看连接信息。
async function openProxy(id: string): Promise<void> {
  await proxy.start(id)
  emit('proxy')
}

// 删除是破坏性操作：先弹窗确认，确认后才真正删除。
function askRemove(id: string): void {
  removeTarget.value = session.hosts.find((item) => item.id === id) ?? null
}

async function confirmRemove(): Promise<void> {
  const target = removeTarget.value
  removeTarget.value = null
  if (target) await session.removeHost(target.id)
}
</script>

<template>
  <section class="hosts-view">
    <header class="workspace__header">
      <h1>主机</h1>
      <span class="badge">{{ session.hosts.length }} 台</span>
      <button type="button" class="primary-button" @click="openAdd">添加主机</button>
      <button type="button" @click="session.lock()">锁定</button>
    </header>

    <div class="host-search">
      <input
        v-model="query"
        type="search"
        placeholder="搜索主机名称或 IP 地址"
        aria-label="搜索主机"
      />
      <button v-if="query" type="button" @click="query = ''">清除</button>
    </div>

    <p v-if="session.error && !showAdd" class="workspace-message error" role="alert">
      {{ session.error }}
    </p>

    <div class="host-list">
      <p v-if="session.hosts.length === 0" class="muted">还没有保存的主机。</p>
      <p v-else-if="filteredHosts.length === 0" class="muted">没有匹配「{{ query }}」的主机。</p>
      <div v-for="host in filteredHosts" :key="host.id" class="host-item">
        <div class="host-item__info">
          <strong>{{ host.name }}</strong>
          <span>{{ host.user }}@{{ host.addr }}:{{ host.port }}</span>
          <span v-if="host.jump_ids?.length" class="host-item__jump">
            经 {{ host.jump_ids.length }} 台跳板连接
          </span>
        </div>
        <div class="host-item__actions">
          <button type="button" @click="open(host.id)">打开</button>
          <button type="button" @click="openSftp(host.id)">SFTP</button>
          <button
            type="button"
            class="host-item__more"
            title="更多操作"
            aria-label="更多操作"
            @click="openRowMenu(host, $event)"
          >
            <span aria-hidden="true">⋮</span>
          </button>
        </div>
      </div>
    </div>

    <div
      v-if="rowMenu"
      class="context-menu-overlay"
      @click="closeRowMenu"
      @contextmenu.prevent="closeRowMenu"
    >
      <div
        class="context-menu"
        :style="{ left: `${rowMenu.x}px`, top: `${rowMenu.y}px` }"
        @click.stop
        @contextmenu.prevent
      >
        <button type="button" @click="menuNewConnect">新连接</button>
        <button type="button" :disabled="proxy.busy" @click="menuProxy">代理</button>
        <button type="button" @click="menuEdit">编辑</button>
        <button type="button" @click="menuRemove">删除</button>
      </div>
    </div>

    <div v-if="showAdd" class="modal-overlay" @click.self="closeAdd">
      <div
        class="modal-card"
        role="dialog"
        aria-modal="true"
        :aria-label="editingId ? '编辑主机' : '添加主机'"
      >
        <header class="modal__header">
          <div>
            <span class="modal__eyebrow">{{
              editingId ? 'Edit Connection' : 'New Connection'
            }}</span>
            <h2>{{ editingId ? '编辑主机' : '添加主机' }}</h2>
          </div>
          <button type="button" class="modal__close" aria-label="关闭" @click="closeAdd">×</button>
        </header>

        <form class="modal__body host-modal" @submit.prevent="add">
          <div class="host-modal__grid">
            <label>名称<input v-model="form.name" placeholder="例如：生产服务器" required /></label>
            <label>用户名<input v-model="form.user" placeholder="root" required /></label>
            <label class="host-modal__wide"
              >地址<input v-model="form.addr" placeholder="host.example.com" required
            /></label>
            <label
              >端口<input v-model.number="form.port" type="number" min="1" max="65535"
            /></label>
          </div>

          <fieldset class="host-modal__section">
            <legend>认证方式</legend>
            <label class="host-modal__auth">
              <select v-model="authType">
                <option value="password">密码认证</option>
                <option value="key">私钥认证</option>
              </select>
            </label>
            <p v-if="editingId" class="host-modal__hint">
              凭据留空即保持原配置不变；只有填写新密码或新私钥才会替换。
            </p>
            <template v-if="authType === 'password'">
              <label
                >密码<input
                  v-model="form.password"
                  type="password"
                  :placeholder="editingId ? '留空保持原密码' : '登录密码'"
                  :required="!editingId"
              /></label>
            </template>
            <template v-else>
              <label class="host-modal__wide">
                私钥文件
                <span class="host-modal__keyfile">
                  <input
                    v-model="form.keyPath"
                    :placeholder="editingId ? '留空保持原私钥' : '选择私钥文件'"
                    readonly
                    :required="!editingId"
                    @click="chooseKeyFile(null)"
                  />
                  <button type="button" @click="chooseKeyFile(null)">选择…</button>
                </span>
              </label>
              <label
                >私钥口令<input v-model="form.passphrase" type="password" placeholder="可选"
              /></label>
            </template>
          </fieldset>

          <fieldset class="host-modal__section">
            <legend>跳板机</legend>
            <label class="host-modal__check">
              <input v-model="useJump" type="checkbox" />
              <span>使用跳板机连接</span>
            </label>

            <template v-if="useJump">
              <p class="host-modal__hint">跳板机会保存为独立主机，并按卡片顺序逐级转发。</p>
              <div
                v-for="(jump, index) in jumps"
                :key="jump.id ?? `new-${index}`"
                class="jump-card"
              >
                <div class="jump-card__header">
                  <strong>
                    跳板机 {{ index + 1 }}
                    <span v-if="jump.id" class="jump-card__saved">已保存</span>
                  </strong>
                  <button type="button" @click="removeJump(index)">移除</button>
                </div>

                <!-- 已保存的跳板主机：只读展示，移除只会从跳转链中摘除，不删除该主机 -->
                <div v-if="jump.id" class="jump-card__saved-info">
                  {{ jump.name }} · {{ jump.user }}@{{ jump.addr }}:{{ jump.port }}
                </div>

                <!-- 新增跳板机：完整 SSH 配置 -->
                <div v-else class="jump-card__grid">
                  <label>名称（可选）<input v-model="jump.name" placeholder="自动生成" /></label>
                  <label>用户名<input v-model="jump.user" placeholder="jumpuser" required /></label>
                  <label class="host-modal__wide"
                    >地址<input v-model="jump.addr" placeholder="jump.example.com" required
                  /></label>
                  <label
                    >端口<input v-model.number="jump.port" type="number" min="1" max="65535"
                  /></label>
                  <label>
                    认证方式
                    <select v-model="jump.authType">
                      <option value="password">密码认证</option>
                      <option value="key">私钥认证</option>
                    </select>
                  </label>
                  <template v-if="jump.authType === 'password'">
                    <label class="host-modal__wide"
                      >密码<input
                        v-model="jump.password"
                        type="password"
                        placeholder="跳板机密码"
                        required
                    /></label>
                  </template>
                  <template v-else>
                    <label class="host-modal__wide">
                      私钥文件
                      <span class="host-modal__keyfile">
                        <input
                          v-model="jump.keyPath"
                          placeholder="选择私钥文件"
                          readonly
                          required
                          @click="chooseKeyFile(index)"
                        />
                        <button type="button" @click="chooseKeyFile(index)">选择…</button>
                      </span>
                    </label>
                    <label
                      >私钥口令<input v-model="jump.passphrase" type="password" placeholder="可选"
                    /></label>
                  </template>
                </div>
              </div>
              <button type="button" class="jump-card__add" @click="addJump">+ 添加下一跳</button>
            </template>
          </fieldset>

          <p v-if="session.error" class="workspace-message error" role="alert">
            {{ session.error }}
          </p>

          <p v-if="testResult" class="host-modal__test host-modal__test--ok" role="status">
            连接成功 · {{ testResult.server_version || 'SSH' }} · {{ testResult.latency_ms }} ms ·
            经过 {{ testResult.hops }} 跳
          </p>
          <p v-else-if="testError" class="host-modal__test host-modal__test--err" role="alert">
            {{ testError }}
          </p>

          <footer class="modal__footer">
            <button type="button" @click="closeAdd">取消</button>
            <button type="button" :disabled="testing || session.busy" @click="testConnection">
              {{ testing ? '测试中…' : '测试连接' }}
            </button>
            <button type="submit" class="primary-button" :disabled="session.busy">
              {{ session.busy ? '保存中…' : '保存主机' }}
            </button>
          </footer>
        </form>
      </div>
    </div>

    <FilePicker v-if="pickerOpen" @select="onKeySelected" @cancel="pickerOpen = false" />

    <ConfirmDialog
      v-if="removeTarget"
      title="删除主机"
      :message="`确定删除「${removeTarget.name}」？该主机及其保存的凭据将被移除，此操作不可撤销。`"
      danger
      confirm-label="删除"
      @confirm="confirmRemove"
      @cancel="removeTarget = null"
    />
  </section>
</template>
