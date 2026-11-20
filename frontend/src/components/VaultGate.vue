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
      <h1>{{ session.state?.initialized ? '解锁 Lalinterm' : '创建主密码' }}</h1>
      <p class="muted">
        {{
          session.state?.initialized
            ? '输入主密码解锁本地加密仓库。'
            : '主密码用于加密主机与凭据。忘记主密码将无法恢复数据。'
        }}
      </p>

      <form @submit.prevent="submit">
        <label
          >主密码 <input v-model="password" type="password" autocomplete="current-password"
        /></label>
        <label v-if="!session.state?.initialized">
          确认密码 <input v-model="confirm" type="password" autocomplete="new-password" />
        </label>
        <button type="submit" class="primary-button" :disabled="session.busy || !password">
          {{ session.busy ? '处理中…' : session.state?.initialized ? '解锁' : '创建' }}
        </button>
      </form>

      <p v-if="session.error" class="error" role="alert">{{ session.error }}</p>
    </div>
  </section>
</template>
