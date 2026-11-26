<script setup lang="ts">
import { ref } from 'vue'

const props = defineProps<{
  title: string
  label: string
  value?: string
  placeholder?: string
  confirmLabel?: string
}>()

const emit = defineEmits<{ confirm: [value: string]; cancel: [] }>()

const input = ref(props.value ?? '')

function submit(): void {
  const value = input.value.trim()
  if (!value) return
  emit('confirm', value)
}
</script>

<template>
  <div class="modal-overlay" @click.self="emit('cancel')">
    <div class="modal-card modal-card--dialog" role="dialog" aria-modal="true" :aria-label="title">
      <header class="modal__header">
        <div>
          <span class="modal__eyebrow">Input</span>
          <h2>{{ title }}</h2>
        </div>
        <button type="button" class="modal__close" aria-label="关闭" @click="emit('cancel')">
          ×
        </button>
      </header>
      <form class="modal__body" @submit.prevent="submit">
        <label class="dialog-field">
          {{ label }}
          <input v-model="input" :placeholder="placeholder ?? ''" autofocus />
        </label>
        <footer class="modal__footer">
          <button type="button" @click="emit('cancel')">取消</button>
          <button type="submit" class="primary-button" :disabled="!input.trim()">
            {{ confirmLabel ?? '确认' }}
          </button>
        </footer>
      </form>
    </div>
  </div>
</template>
