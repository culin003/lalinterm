<script setup lang="ts">
import { ref } from 'vue'

import { useSessionStore } from '../stores/session'

const session = useSessionStore()
const password = ref('')
const confirm = ref('')

async function submit(): Promise<void> {
  if (!password.value) return
  if (!session.state?.initialized) {
    if (password.value !== confirm.value) {
      session.error = '两次输入的密码不一致'
      return
    }
    await session.createVault(password.value)
  } else {
    await session.unlock(password.value)
  }
  password.value = ''
  confirm.value = ''
}
</script>

<template>
  <section class="vault-gate">
    <div class="vault-gate__card">
      <header class="vault-gate__header">
        <span class="vault-gate__mark" aria-hidden="true">L</span>
        <div class="vault-gate__heading">
          <span class="vault-gate__eyebrow">Secure Workspace</span>
          <h1>{{ session.state?.initialized ? '解锁 Lalinterm' : '创建主密码' }}</h1>
        </div>
      </header>

      <p class="vault-gate__description">
        {{
          session.state?.initialized
            ? '输入主密码以解锁本地加密仓库，继续管理你的主机与会话。'
            : '主密码用于加密本机的主机与凭据。忘记主密码将无法恢复数据，请务必妥善保管。'
        }}
      </p>

      <div class="vault-gate__rule" aria-hidden="true"></div>

      <form class="vault-gate__form" @submit.prevent="submit">
        <label class="vault-gate__field">
          <span>主密码</span>
          <input
            v-model="password"
            type="password"
            autocomplete="current-password"
            placeholder="请输入主密码"
            autofocus
          />
        </label>
        <label v-if="!session.state?.initialized" class="vault-gate__field">
          <span>确认密码</span>
          <input
            v-model="confirm"
            type="password"
            autocomplete="new-password"
            placeholder="请再次输入主密码"
          />
        </label>

        <p v-if="session.error" class="vault-gate__error" role="alert">
          <svg viewBox="0 0 24 24" width="15" height="15" aria-hidden="true">
            <circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="1.8" />
            <path d="M12 7.5v5.5" fill="none" stroke="currentColor" stroke-width="1.8" />
            <circle cx="12" cy="16.5" r="1" fill="currentColor" />
          </svg>
          <span>{{ session.error }}</span>
        </p>

        <button
          type="submit"
          class="primary-button vault-gate__submit"
          :disabled="session.busy || !password"
        >
          <svg viewBox="0 0 24 24" width="15" height="15" aria-hidden="true">
            <rect
              x="5"
              y="10.5"
              width="14"
              height="10"
              rx="2"
              fill="none"
              stroke="currentColor"
              stroke-width="1.8"
            />
            <path
              d="M8.5 10.5V7.5a3.5 3.5 0 0 1 7 0v3"
              fill="none"
              stroke="currentColor"
              stroke-width="1.8"
            />
          </svg>
          {{
            session.busy ? '正在验证…' : session.state?.initialized ? '解锁工作区' : '创建并进入'
          }}
        </button>
      </form>

      <footer class="vault-gate__footer">
        <svg viewBox="0 0 24 24" width="15" height="15" aria-hidden="true">
          <path
            d="M12 3l7 3v5.5c0 4.4-2.9 7.9-7 9.5-4.1-1.6-7-5.1-7-9.5V6l7-3z"
            fill="none"
            stroke="currentColor"
            stroke-width="1.8"
          />
          <path d="M9 12l2 2 4-4" fill="none" stroke="currentColor" stroke-width="1.8" />
        </svg>
        <span>数据仅保存在本机 · Argon2id + XChaCha20-Poly1305 加密 · 主密码不会上传</span>
      </footer>
    </div>
  </section>
</template>
