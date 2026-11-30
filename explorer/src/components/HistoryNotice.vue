<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{ notice: string }>()
const id = useId()
const { locale } = useI18n()
</script>

<template>
  <template v-if="notice">
    <button class="history-hint" type="button" :title="notice" :aria-label="notice" :popovertarget="id">{{ locale === 'zh' ? '部分记录' : 'Partial records' }}</button>
    <span :id="id" popover="auto" class="history-popover">{{ notice }}</span>
  </template>
</template>

<style scoped>
.history-hint {
  margin-inline: 0.3em;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--text-muted, #a2a9b6);
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.3;
  white-space: nowrap;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
  cursor: help;
}
.history-popover {
  max-width: min(26rem, 85vw);
  padding: 0.8rem 1rem;
  border: 1px solid #526178;
  border-radius: 6px;
  background: #18202d;
  color: #edf2f8;
  font: normal 0.875rem/1.5 system-ui, sans-serif;
}
</style>
