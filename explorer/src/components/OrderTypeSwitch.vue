<script setup lang="ts">
import { useI18n } from 'vue-i18n'

const orderType = defineModel<'limit' | 'market'>({ required: true })
defineProps<{ disabled?: boolean }>()
const { locale } = useI18n()
const types = [{ value: 'limit', zh: '限价', en: 'Limit' }, { value: 'market', zh: '市价', en: 'Market' }] as const
</script>

<template>
  <div class="order-type-switch" role="group" :aria-label="locale === 'zh' ? '委托类型' : 'Order type'">
    <button v-for="type in types" :key="type.value" type="button" :disabled="disabled"
      :aria-pressed="orderType === type.value" @click="orderType = type.value">
      {{ locale === 'zh' ? type.zh : type.en }}
    </button>
  </div>
</template>

<style scoped>
.order-type-switch {
  display: flex;
  gap: 4px;
  margin-bottom: 8px;
  border-bottom: 1px solid #273044;
}
.order-type-switch button {
  flex: 1;
  padding: 6px 8px;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: #94a3b8;
  font-family: inherit;
  font-size: .8rem;
  font-weight: 600;
  line-height: 1.4;
  cursor: pointer;
}
.order-type-switch button[aria-pressed="true"] { color: #e0e7ff; border-bottom-color: #818cf8; }
.order-type-switch button:focus-visible { outline: 2px solid #a5b4fc; outline-offset: -2px; }
.order-type-switch button:disabled { opacity: .6; cursor: default; }
</style>
