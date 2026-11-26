<script setup lang="ts">
import { onMounted } from 'vue'

import { useSettingsStore } from '../stores/settings'

const store = useSettingsStore()

onMounted(() => {
  // App.vue 在启动时已加载设置；这里只在首次加载失败后提供重试机会。
  if (!store.settings && !store.loading) void store.load()
})
</script>

<template>
  <section class="settings-panel">
    <header class="workspace__header">
      <h1>设置</h1>
      <span class="badge">M7 · 即时生效 / 重启保留</span>
      <button type="button" class="primary-button" :disabled="store.saving" @click="store.save()">
        保存
      </button>
    </header>

    <p v-if="store.loading" class="workspace-message muted" role="status">正在读取设置…</p>
    <p v-else-if="store.error" class="workspace-message error" role="alert">{{ store.error }}</p>

    <form v-if="store.settings" class="settings-form" @submit.prevent="store.save()">
      <section class="section-card">
        <header class="section-card__head">
          <h2>外观</h2>
        </header>
        <div class="section-card__body">
          <label
            >主题
            <select v-model="store.settings.ui.theme">
              <option value="system">跟随系统</option>
              <option v-for="theme in store.themes" :key="theme" :value="theme">{{ theme }}</option>
            </select>
          </label>
          <label
            >配色模式
            <select v-model="store.settings.ui.color_scheme">
              <option value="system">跟随系统</option>
              <option value="dark">深色</option>
              <option value="light">浅色</option>
            </select>
          </label>
          <label>强调色 <input v-model="store.settings.ui.accent" type="text" /></label>
          <label
            >密度
            <select v-model="store.settings.ui.density">
              <option value="compact">紧凑</option>
              <option value="comfortable">舒适</option>
            </select>
          </label>
        </div>
      </section>

      <section class="section-card">
        <header class="section-card__head">
          <h2>终端</h2>
        </header>
        <div class="section-card__body">
          <label>字体 <input v-model="store.settings.terminal.font_family" type="text" /></label>
          <label
            >字号
            <input
              v-model.number="store.settings.terminal.font_size"
              type="number"
              min="8"
              max="72"
          /></label>
          <label
            >行高
            <input
              v-model.number="store.settings.terminal.line_height"
              type="number"
              step="0.05"
              min="1"
              max="3"
          /></label>
          <label
            >字间距
            <input v-model.number="store.settings.terminal.letter_spacing" type="number" step="0.1"
          /></label>
          <label
            >光标
            <select v-model="store.settings.terminal.cursor">
              <option value="block">方块</option>
              <option value="bar">竖线</option>
              <option value="underline">下划线</option>
            </select>
          </label>
          <label
            >滚动缓冲 <input v-model.number="store.settings.terminal.scrollback" type="number"
          /></label>
          <label
            >历史命令上限
            <input
              v-model.number="store.settings.terminal.history_max_records"
              type="number"
              min="1"
              max="10000"
            />
          </label>
          <label><input v-model="store.settings.terminal.ligatures" type="checkbox" /> 连字</label>
          <label
            ><input v-model="store.settings.terminal.paste_confirm" type="checkbox" />
            粘贴确认</label
          >
          <label
            ><input v-model="store.settings.terminal.mouse_reporting" type="checkbox" />
            鼠标上报</label
          >
        </div>
      </section>

      <section class="section-card">
        <header class="section-card__head">
          <h2>行为</h2>
        </header>
        <div class="section-card__body">
          <label
            >自动锁定（分钟）<input
              v-model.number="store.settings.behavior.auto_lock_minutes"
              type="number"
              min="0"
          /></label>
          <label
            >SFTP 并发
            <input
              v-model.number="store.settings.behavior.sftp_concurrency"
              type="number"
              min="1"
              max="32"
          /></label>
          <label
            >广播并发
            <input
              v-model.number="store.settings.behavior.broadcast_concurrency"
              type="number"
              min="1"
              max="32"
          /></label>
          <label
            >命令超时（秒）<input
              v-model.number="store.settings.behavior.command_timeout_sec"
              type="number"
              min="1"
          /></label>
          <label
            ><input v-model="store.settings.behavior.reconnect" type="checkbox" /> 自动重连</label
          >
          <label
            ><input v-model="store.settings.behavior.restore_layout" type="checkbox" />
            恢复布局</label
          >
          <label
            ><input v-model="store.settings.behavior.close_confirm" type="checkbox" />
            关闭确认</label
          >
        </div>
      </section>
    </form>
  </section>
</template>
