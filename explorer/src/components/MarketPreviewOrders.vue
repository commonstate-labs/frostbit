<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Pending } from '../useMarketPreview'
import { fmtAmt, fmtPairPrice } from '../utils'

const props = defineProps<{
  orders: Pending[]
  base: string
  quote: string
  baseLabel: string
  quoteLabel: string
}>()
const { locale } = useI18n()
const ui = (zh: string, en: string) => locale.value === 'en' ? en : zh
function amount(raw: string, token = props.base) {
  const unit = token === props.base ? props.baseLabel : token === props.quote ? props.quoteLabel : token
  return `${fmtAmt(raw, token)} ${unit}`
}
function status(p: Pending) {
  if (p.state === 'confirmed') return ui('已链上确认', 'Confirmed on chain')
  if (p.state === 'failed') return ui('链上执行失败', 'Failed on chain')
  if (p.state === 'unknown') return ui('暂无回执，请查询交易', 'Receipt unavailable; check transaction')
  if (!p.order) return p.state === 'absent' ? ui('预览已撤回 · 等待回执', 'Preview withdrawn · awaiting receipt') : ui('已提交 · 等待确认', 'Submitted · pending')
  if (p.order.cancel) return ui('预计撤单 · 待确认', 'Cancel pending')
  if (p.order.filled === '0') return p.order.market ? ui('预计未成交 · 待确认', 'No fill expected · pending') : ui('预计挂单 · 待确认', 'Resting · pending')
  if (p.order.remaining && p.order.remaining !== '0') return ui('预计部分成交 · 待确认', 'Partial fill · pending')
  return p.order.reduce_only ? ui('预计减仓 · 待确认', 'Reduction · pending') : ui('预成交 · 待确认', 'Expected fill · pending')
}
</script>

<template>
  <div v-if="orders.length" class="preview-orders">
    <div v-for="p in orders" :key="p.txId" class="preview-ticket" :class="{ pending: !!p.ticket }">
      <strong>{{ status(p) }}</strong>
      <span v-if="p.order?.session">{{ ui('快捷账户', 'Session') }}</span>
      <button type="button" @click="$emit('selectTx', p.txId)">{{ p.txId.slice(0, 10) }}</button>
      <template v-if="p.order">
        <div v-if="p.order.average">{{ amount(p.order.filled) }} @ {{ fmtPairPrice(p.order.average, base, quote) }}</div>
        <div v-if="p.order.remaining && p.order.remaining !== '0'">{{ ui('预计未成交量', 'Est. unfilled') }} {{ amount(p.order.remaining) }}</div>
        <div v-if="p.order.fee && p.order.fee_token">{{ ui('预计交易费', 'Est. trading fee') }} {{ amount(p.order.fee, p.order.fee_token) }}</div>
        <div v-if="p.order.rebate && p.order.rebate_token">{{ ui('预计返佣', 'Est. rebate') }} {{ amount(p.order.rebate, p.order.rebate_token) }}</div>
        <div v-for="(pos, i) in p.order.positions" :key="i">
          {{ pos.side === 1 ? ui('预计多仓', 'Est. long') : ui('预计空仓', 'Est. short') }} {{ amount(pos.quantity) }}
          @ {{ fmtPairPrice(pos.entry_price, base, quote) }} · {{ ui('保证金', 'Margin') }} {{ amount(pos.margin, quote) }}
        </div>
        <div v-for="(value, token) in p.order.available" :key="token">{{ ui('预计余额', 'Est. balance') }} {{ amount(value, String(token)) }}</div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.preview-orders { max-height: 9rem; overflow: auto; margin-top: 6px; }
.preview-ticket { font-size: .72rem; line-height: 1.6; font-variant-numeric: tabular-nums; padding: 4px 8px; border-inline-start: 2px solid #64748b; color: #94a3b8; overflow-wrap: anywhere; }
.preview-ticket.pending { border-color: #edb24c; background: #edb24c0d; }
.pending strong { color: #edb24c; }
button { color: inherit; border: 0; margin-inline-start: 6px; padding: 0; background: none; cursor: pointer; text-decoration: underline; }
</style>
