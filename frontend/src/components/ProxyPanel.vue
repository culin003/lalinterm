<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'

import { useProxyStore } from '../stores/proxy'

const store = useProxyStore()

onMounted(() => {
  store.startEvents()
  void store.load()
  store.startPolling()
})

onUnmounted(() => {
  store.stopPolling()
})

function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`
  return `${(value / (1024 * 1024)).toFixed(1)} MB`
}
</script>

<template>
  <section class="proxy-panel">
    <header class="workspace__header">
      <h1>代理</h1>
      <span class="badge">{{ store.proxies.length }} 个</span>
      <button type="button" @click="store.load()">刷新</button>
    </header>

    <p v-if="store.error" class="workspace-message error" role="alert">{{ store.error }}</p>

    <div class="proxy-list">
      <p v-if="store.proxies.length === 0" class="empty-state">
        尚未开启代理。在「主机」页点击某台主机的「代理」按钮，即可通过该主机（含跳板链）开启 SOCKS5
        代理。
      </p>

      <article v-for="proxy in store.proxies" :key="proxy.id" class="proxy-card">
        <header class="proxy-card__header">
          <div class="proxy-card__title">
            <strong>{{ proxy.host_name || proxy.host_id }}</strong>
            <span class="proxy-card__status">{{ proxy.status }}</span>
          </div>
          <button type="button" @click="store.stop(proxy.id)">关闭代理</button>
        </header>

        <dl class="proxy-card__grid">
          <div>
            <dt>通道来源主机</dt>
            <dd>{{ proxy.host_name || proxy.host_id }}</dd>
          </div>
          <div>
            <dt>监听地址</dt>
            <dd class="proxy-card__mono">{{ proxy.bind_addr }}</dd>
          </div>
          <div class="proxy-card__wide">
            <dt>SOCKS5 代理</dt>
            <dd class="proxy-card__mono proxy-card__url">{{ proxy.socks_url }}</dd>
          </div>
          <div>
            <dt>活动连接</dt>
            <dd>{{ proxy.connections }}</dd>
          </div>
          <div>
            <dt>流量</dt>
            <dd>↑ {{ formatBytes(proxy.bytes_out) }} / ↓ {{ formatBytes(proxy.bytes_in) }}</dd>
          </div>
        </dl>

        <p v-if="proxy.last_error" class="pane-error" role="alert">{{ proxy.last_error }}</p>
      </article>
    </div>
  </section>
</template>
