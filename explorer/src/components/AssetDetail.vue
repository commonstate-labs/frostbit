<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Users, History } from 'lucide-vue-next'
const TokenHoldersPanel = defineAsyncComponent(() => import('./TokenHoldersPanel.vue'))
const AssetTransactionsPanel = defineAsyncComponent(() => import('./AssetTransactionsPanel.vue'))
const props = defineProps<{ node: string; assetId: string }>()
const { locale } = useI18n()
const tab = ref<'holders' | 'transactions'>('holders')
watch(() => [props.node, props.assetId], () => { tab.value = 'holders' })
function moveTab(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  tab.value = event.key === 'Home' ? 'holders' : event.key === 'End' ? 'transactions' : tab.value === 'holders' ? 'transactions' : 'holders'
  const target = event.currentTarget as HTMLElement
  target.querySelector<HTMLButtonElement>(`#asset-${tab.value}-tab`)?.focus()
}
</script>
<template>
  <section data-testid="asset-detail">
    <div class="asset-detail-tabs" role="tablist" :aria-label="locale === 'en' ? 'Asset details' : '资产详情'" @keydown="moveTab">
      <button id="asset-holders-tab" role="tab" :aria-selected="tab === 'holders'" aria-controls="asset-holders-panel" :tabindex="tab === 'holders' ? 0 : -1" @click="tab = 'holders'"><Users :size="18" />{{ locale === 'en' ? 'Holders' : '持有者' }}</button>
      <button id="asset-transactions-tab" role="tab" :aria-selected="tab === 'transactions'" aria-controls="asset-transactions-panel" :tabindex="tab === 'transactions' ? 0 : -1" @click="tab = 'transactions'"><History :size="18" />{{ locale === 'en' ? 'Recent transactions' : '最近交易' }}</button>
    </div>
    <div v-if="tab === 'holders'" id="asset-holders-panel" role="tabpanel" aria-labelledby="asset-holders-tab"><TokenHoldersPanel :node="node" :asset-id="assetId" /></div>
    <div v-else id="asset-transactions-panel" role="tabpanel" aria-labelledby="asset-transactions-tab"><AssetTransactionsPanel :node="node" :asset-id="assetId" /></div>
  </section>
</template>
<style scoped>
.asset-detail-tabs{display:flex;gap:8px;margin-bottom:18px;border-bottom:1px solid var(--border-color,#26324a);padding-bottom:12px}.asset-detail-tabs button{display:flex;align-items:center;gap:8px;padding:11px 18px;border-radius:12px;border:1px solid transparent;background:transparent;color:var(--text-secondary,#94a3b8);font:inherit;cursor:pointer}.asset-detail-tabs button[aria-selected=true]{background:rgba(99,102,241,.14);color:var(--text-primary,#e2e8f0);border-color:rgba(129,140,248,.4)}.asset-detail-tabs button:focus-visible{outline:2px solid #818cf8;outline-offset:3px}
</style>
