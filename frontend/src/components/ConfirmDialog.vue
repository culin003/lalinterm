<script setup lang="ts">
defineProps<{
  title: string
  message: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
}>()

const emit = defineEmits<{ confirm: []; cancel: [] }>()
</script>

<template>
  <div class="modal-overlay" @click.self="emit('cancel')">
    <div
      class="modal-card modal-card--dialog"
      role="alertdialog"
      aria-modal="true"
      :aria-label="title"
    >
      <header class="modal__header">
        <div>
          <span class="modal__eyebrow">{{ danger ? 'Destructive Action' : 'Confirm' }}</span>
          <h2>{{ title }}</h2>
        </div>
        <button type="button" class="modal__close" aria-label="关闭" @click="emit('cancel')">
          ×
        </button>
      </header>
      <div class="modal__body">
        <p class="dialog-message" :class="{ 'dialog-message--danger': danger }">{{ message }}</p>
        <footer class="modal__footer">
          <button type="button" @click="emit('cancel')">{{ cancelLabel ?? '取消' }}</button>
          <button
            type="button"
            :class="danger ? 'danger-button' : 'primary-button'"
            @click="emit('confirm')"
          >
            {{ confirmLabel ?? '确认' }}
          </button>
        </footer>
      </div>
    </div>
  </div>
</template>
