<script setup lang="ts">
import { computed, onMounted } from 'vue'

import { useWorkspaceStore } from '../stores/workspace'
import type { SplitDirection } from '../workspace/layout'
import LayoutNodeView from './LayoutNodeView.vue'
import TabBar from './TabBar.vue'

const store = useWorkspaceStore()
const activeTab = computed(() =>
  store.workspace.tabs.find((tab) => tab.id === store.workspace.active_tab_id),
)

onMounted(() => {
  void store.load()
})
</script>

<template>
  <section class="workspace-view">
    <header class="workspace__header">
      <h1>终端工作区</h1>
      <span class="badge">M2 · {{ store.workspace.tabs.length }} 个标签</span>
      <button type="button" class="primary-button" @click="store.createTab('新终端', '')">
        新建终端
      </button>
    </header>

    <TabBar
      :tabs="store.workspace.tabs"
      :active-id="store.workspace.active_tab_id ?? ''"
      @select="store.activate"
      @new="store.createTab('新终端', '')"
      @close="store.closeTab"
      @rename="store.rename"
    />

    <p v-if="store.loading" class="workspace-message muted" role="status">正在恢复工作区…</p>
    <p v-else-if="store.error" class="workspace-message error" role="alert">{{ store.error }}</p>

    <div v-if="activeTab" class="workspace-layout">
      <LayoutNodeView
        :node="activeTab.layout"
        :tab-id="activeTab.id"
        @split="
          (paneId, direction: SplitDirection) => store.split(activeTab?.id ?? '', paneId, direction)
        "
        @close="(paneId) => store.closeSplitPane(activeTab?.id ?? '', paneId)"
        @ratio="(splitId, ratio) => store.resizeSplit(activeTab?.id ?? '', splitId, ratio)"
        @reconnect="(paneId) => store.reconnect(activeTab?.id ?? '', paneId)"
      />
    </div>

    <div v-else class="empty-state">
      <p class="empty-state__eyebrow">Lalinterm</p>
      <h2>还没有终端</h2>
      <p>点击“新建终端”创建第一个标签，支持分屏与搜索。</p>
    </div>
  </section>
</template>
