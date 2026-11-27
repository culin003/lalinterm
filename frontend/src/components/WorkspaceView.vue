<script setup lang="ts">
import { computed, ref } from 'vue'

import { useSessionStore } from '../stores/session'
import { useSettingsStore } from '../stores/settings'
import { useTerminalStore } from '../stores/terminal'
import { useWorkspaceStore } from '../stores/workspace'
import { nextTabTitle, paneIds, type SplitDirection, type Tab } from '../workspace/layout'
import ConfirmDialog from './ConfirmDialog.vue'
import LayoutNodeView from './LayoutNodeView.vue'
import RightPanel from './RightPanel.vue'
import TabBar from './TabBar.vue'

const store = useWorkspaceStore()
const session = useSessionStore()
const terminal = useTerminalStore()
const settings = useSettingsStore()
const closeTarget = ref<Tab | null>(null)

// 关闭确认打开时先挂起，确认后再真正移除标签。
function requestClose(tabId: string): void {
  if (!(settings.settings?.behavior.close_confirm ?? true)) {
    store.closeTab(tabId)
    return
  }
  closeTarget.value = store.workspace.tabs.find((tab) => tab.id === tabId) ?? null
  if (!closeTarget.value) store.closeTab(tabId)
}

function confirmClose(): void {
  const tab = closeTarget.value
  closeTarget.value = null
  if (tab) store.closeTab(tab.id)
}

const activeTab = computed(() =>
  store.workspace.tabs.find((tab) => tab.id === store.workspace.active_tab_id),
)

const activeHostName = computed(() => {
  const tab = activeTab.value
  if (!tab) return ''
  if (!tab.host_id) return tab.title
  return session.hosts.find((host) => host.id === tab.host_id)?.name ?? tab.title
})

const bufferLines = computed(() => {
  const tab = activeTab.value
  if (!tab) return 0
  const paneId = paneIds(tab.layout)[0]
  return paneId ? (terminal.panes[paneId]?.lines ?? 0) : 0
})

// 命令历史面板跟随最近输入（或第一个）的窗格；分屏时也能对应到当前连接。
const activePaneId = computed(() => {
  const tab = activeTab.value
  if (!tab) return ''
  const ids = paneIds(tab.layout)
  const focused = terminal.focusedPaneId
  return focused && ids.includes(focused) ? focused : (ids[0] ?? '')
})

const activeStatus = computed(() => {
  const tab = activeTab.value
  if (!tab) return 'idle'
  const paneId = paneIds(tab.layout)[0]
  return paneId ? (terminal.panes[paneId]?.status ?? 'idle') : 'idle'
})

const statusLabel = computed(() => {
  const labels: Record<string, string> = {
    idle: '未连接',
    connecting: '连接中',
    connected: '已连接',
    disconnected: '已断开',
  }
  return labels[activeStatus.value] ?? activeStatus.value
})

// 与主机页「新连接」一致：为同一主机再开一个 tab，并自动生成不重复的标题。
function duplicateTab(tabId: string): void {
  const tab = store.workspace.tabs.find((item) => item.id === tabId)
  if (!tab?.host_id) return
  const host = session.hosts.find((item) => item.id === tab.host_id)
  const title = nextTabTitle(store.workspace.tabs, tab.host_id, host?.name ?? tab.title)
  store.createTab(title, tab.host_id)
}

// 从 SSH tab 的右键菜单打开该主机的 SFTP 文件管理 tab。
function openSftpTab(tabId: string): void {
  const tab = store.workspace.tabs.find((item) => item.id === tabId)
  if (!tab?.host_id) return
  const host = session.hosts.find((item) => item.id === tab.host_id)
  store.createSftpTab(`SFTP: ${host?.name ?? tab.title}`, tab.host_id)
}
</script>

<template>
  <section class="workspace-view">
    <TabBar
      :tabs="store.workspace.tabs"
      :active-id="store.workspace.active_tab_id ?? ''"
      @select="store.activate"
      @close="requestClose"
      @rename="store.rename"
      @duplicate="duplicateTab"
      @sftp="openSftpTab"
    />

    <p v-if="store.loading" class="workspace-message muted" role="status">正在恢复工作区…</p>
    <p v-else-if="store.error" class="workspace-message error" role="alert">{{ store.error }}</p>

    <div class="workspace-content">
      <!-- 所有 tab 的窗格保持挂载，仅按激活状态切换显示；
           这样切换 tab 不会卸载 TerminalPane、断开 SSH 会话。 -->
      <template v-for="tab in store.workspace.tabs" :key="tab.id">
        <div
          v-show="tab.id === store.workspace.active_tab_id"
          class="workspace-layout"
          :style="
            terminal.frozenLayoutWidth !== null
              ? { width: `${terminal.frozenLayoutWidth}px`, flex: 'none' }
              : undefined
          "
        >
          <LayoutNodeView
            :node="tab.layout"
            :tab-id="tab.id"
            @split="(paneId, direction: SplitDirection) => store.split(tab.id, paneId, direction)"
            @close="(paneId) => store.closeSplitPane(tab.id, paneId)"
            @ratio="(splitId, ratio) => store.resizeSplit(tab.id, splitId, ratio)"
            @reconnect="(paneId) => store.reconnect(tab.id, paneId)"
            @sftp="openSftpTab(tab.id)"
          />
        </div>
      </template>
      <RightPanel v-if="activePaneId" :pane-id="activePaneId" :host-id="activeTab?.host_id ?? ''" />
    </div>

    <div v-if="!activeTab" class="empty-state">
      <p class="empty-state__eyebrow">Lalinterm</p>
      <h2>还没有终端</h2>
      <p>在“主机”页连接一台主机即可创建终端标签，支持分屏与搜索。</p>
    </div>

    <footer class="status-bar">
      <span class="status-bar__item">{{ store.workspace.tabs.length }} 个标签</span>
      <span v-if="activeHostName" class="status-bar__item status-bar__item--accent">
        <span class="status-bar__label">SSH</span> {{ activeHostName }}
      </span>
      <span
        v-if="activeTab"
        class="status-bar__item"
        :class="`status-bar__status--${activeStatus}`"
      >
        <span class="status-bar__label">状态</span>{{ statusLabel }}
      </span>
      <span v-if="activeTab" class="status-bar__item status-bar__item--right">
        <span class="status-bar__label">BUFFER</span> {{ bufferLines }} 行
      </span>
    </footer>

    <ConfirmDialog
      v-if="closeTarget"
      title="关闭标签"
      :message="`确定关闭「${closeTarget.title}」吗？该标签内的挂载元素与连接会被释放。`"
      confirm-label="关闭"
      danger
      @confirm="confirmClose"
      @cancel="closeTarget = null"
    />
  </section>
</template>
