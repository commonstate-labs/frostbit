<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LimitOrderSide, PriceReferenceSource } from '../limitPriceGuard'

const props = defineProps<{
  show: boolean
  pairDisplay: string
  side: LimitOrderSide
  limitPriceText: string
  referencePriceText: string
  referenceSource: PriceReferenceSource
  quoteSymbol: string
  amountText: string
  baseSymbol: string
  leverage?: string
  deviationText: string
}>()

const emit = defineEmits<{ confirm: []; cancel: [] }>()
const { t } = useI18n()
const cancelBtn = ref<HTMLButtonElement | null>(null)

const isSell = computed(() => props.side === 'SELL')
const sourceLabel = computed(() => t(`trading.priceGuard.source.${props.referenceSource}`))
const sideText = computed(() => isSell.value ? t('trading.sellOrder') : t('trading.buyOrder'))
const signedDeviation = computed(() => `${isSell.value ? '-' : '+'}${props.deviationText}`)

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    emit('cancel')
  }
}

watch(() => props.show, (visible) => {
  if (visible) {
    window.addEventListener('keydown', onKeydown)
    void nextTick(() => cancelBtn.value?.focus())
  } else {
    window.removeEventListener('keydown', onKeydown)
  }
}, { immediate: true })

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport to="body">
    <div v-if="show" class="price-guard-overlay" @click.self="emit('cancel')">
      <div class="price-guard-dialog" role="alertdialog" aria-modal="true" aria-labelledby="price-guard-title">
        <div class="price-guard-head">
          <span class="price-guard-badge" :class="side.toLowerCase()">{{ signedDeviation }}</span>
          <h4 id="price-guard-title">
            {{ isSell ? t('trading.priceGuard.modalTitleSell') : t('trading.priceGuard.modalTitleBuy') }}
          </h4>
        </div>

        <p class="price-guard-desc">
          {{ t(isSell ? 'trading.priceGuard.modalDescSell' : 'trading.priceGuard.modalDescBuy', { source: sourceLabel, deviation: deviationText }) }}
        </p>

        <div class="price-guard-summary">
          <div class="pg-row">
            <span>{{ t('trading.priceGuard.orderLabel') }}</span>
            <b :class="['pg-side', side.toLowerCase()]">
              {{ sideText }} {{ pairDisplay }}<template v-if="leverage"> · {{ leverage }}x</template>
            </b>
          </div>
          <div class="pg-row">
            <span>{{ t('trading.priceGuard.limitPriceLabel') }}</span>
            <b>{{ limitPriceText }} {{ quoteSymbol }}</b>
          </div>
          <div class="pg-row">
            <span>{{ t('trading.priceGuard.referenceLabel', { source: sourceLabel }) }}</span>
            <b>{{ referencePriceText }} {{ quoteSymbol }}</b>
          </div>
          <div class="pg-row">
            <span>{{ t('trading.priceGuard.deviationLabel') }}</span>
            <b class="pg-danger">{{ signedDeviation }}</b>
          </div>
          <div class="pg-row">
            <span>{{ t('trading.priceGuard.amountLabel') }}</span>
            <b>{{ amountText }} {{ baseSymbol }}</b>
          </div>
        </div>

        <div class="price-guard-actions">
          <button ref="cancelBtn" type="button" class="pg-btn cancel" @click="emit('cancel')">
            {{ t('trading.priceGuard.editOrder') }}
          </button>
          <button type="button" class="pg-btn confirm" @click="emit('confirm')">
            {{ t('trading.priceGuard.submitAnyway') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style>
.price-guard-overlay {
  position: fixed;
  inset: 0;
  background: rgba(2, 6, 23, 0.72);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 16px;
  z-index: 10000;
}
.price-guard-dialog {
  width: min(420px, 100%);
  background: #0f172a;
  border: 1px solid rgba(248, 113, 113, 0.35);
  border-radius: 14px;
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 14px;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.55);
  font-family: 'Outfit', sans-serif;
}
.price-guard-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.price-guard-head h4 {
  margin: 0;
  color: #f8fafc;
  font-size: 0.98rem;
  font-weight: 800;
  line-height: 1.3;
}
.price-guard-badge {
  flex: none;
  padding: 3px 8px;
  border-radius: 6px;
  background: rgba(239, 68, 68, 0.16);
  border: 1px solid rgba(248, 113, 113, 0.4);
  color: #fca5a5;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.76rem;
  font-weight: 800;
  font-variant-numeric: tabular-nums;
}
.price-guard-desc {
  margin: 0;
  color: #cbd5e1;
  font-size: 0.8rem;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.price-guard-summary {
  background: rgba(15, 23, 42, 0.75);
  border: 1px solid rgba(148, 163, 184, 0.16);
  border-radius: 10px;
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.price-guard-summary .pg-row {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 12px;
  font-size: 0.78rem;
}
.price-guard-summary .pg-row span {
  color: #94a3b8;
  flex: none;
}
.price-guard-summary .pg-row b {
  color: #f1f5f9;
  font-family: 'JetBrains Mono', monospace;
  font-variant-numeric: tabular-nums;
  text-align: right;
  overflow-wrap: anywhere;
}
.price-guard-summary .pg-side.buy { color: #34d399; }
.price-guard-summary .pg-side.sell { color: #f87171; }
.price-guard-summary .pg-danger { color: #fca5a5; }
.price-guard-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
.price-guard-actions .pg-btn {
  padding: 10px 12px;
  border-radius: 9px;
  font-size: 0.84rem;
  font-weight: 800;
  font-family: inherit;
  cursor: pointer;
  transition: background 0.18s, border-color 0.18s;
}
.price-guard-actions .pg-btn.cancel {
  background: rgba(99, 102, 241, 0.18);
  border: 1px solid rgba(129, 140, 248, 0.45);
  color: #e0e7ff;
}
.price-guard-actions .pg-btn.cancel:hover { background: rgba(99, 102, 241, 0.3); }
.price-guard-actions .pg-btn.confirm {
  background: rgba(239, 68, 68, 0.18);
  border: 1px solid rgba(248, 113, 113, 0.45);
  color: #fecaca;
}
.price-guard-actions .pg-btn.confirm:hover { background: rgba(239, 68, 68, 0.3); }
.price-guard-actions .pg-btn:focus-visible { outline: 2px solid #818cf8; outline-offset: 2px; }
</style>
