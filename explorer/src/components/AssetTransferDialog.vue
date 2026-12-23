<script setup lang="ts">
import { FB_ASSET_ID } from '../../../shared/assetMetadata.mjs'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { normalizeDexAccountAddress } from '../dexAccountAddress'
import { detailRouteHref } from '../detailRoutes'
import { local20WalletErrorMessage } from '../local20Wallet'
import { local20WalletActionFeeRaw } from '../local20WalletActions'
import { evaluateTransferRentImpact } from '../rentWarning'
import type { AccountInfo } from '../types'
import { fmtAmt, toRawAmt } from '../utils'
import { sendWalletTransaction } from '../walletStore'
import AssetIcon from './AssetIcon.vue'

const props = defineProps<{
  node: string; assetId: string; title: string; decimals?: number; balance: string; fbBalance: string; signal: AbortSignal; account?: AccountInfo | null
}>()
const emit = defineEmits<{ close: []; submitted: [] }>()
const { locale } = useI18n()
const text = (chinese: string, english: string) => locale.value.startsWith('zh') ? chinese : english
const fee = BigInt(local20WalletActionFeeRaw)
const feeDisplay = `${fmtAmt(fee, 8)} FB`
const dialog = ref<HTMLDialogElement>()
const recipient = ref('')
const amount = ref('')
const phase = ref<'editing' | 'signing' | 'submitting' | 'submitted' | 'unconfirmed'>('editing')
const error = ref('')
const txID = ref('')

const rentWarning = computed(() => {
  if (!props.account) return null
  const display = amount.value.trim()
  let sendRaw = 0n
  if (/^(?:\d+(?:\.\d*)?|\.\d+)$/.test(display)) {
    const scale = props.decimals ?? 0
    if ((display.split('.')[1]?.length ?? 0) <= scale) {
      try { sendRaw = BigInt(toRawAmt(display, scale)) } catch { sendRaw = 0n }
    }
  }
  if (sendRaw <= 0n) return null
  return evaluateTransferRentImpact({
    account: props.account,
    tokenAddress: props.assetId,
    sendAmountRaw: sendRaw,
    runtimeFeeRaw: fee,
  })
})

onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())

function transferAmount(): string {
  const display = amount.value.trim()
  const scale = props.decimals ?? 0
  if (display.length > 334 || !/^(?:\d+(?:\.\d*)?|\.\d+)$/.test(display)) {
    throw new Error(text('请输入有效的转账数量。', 'Enter a valid amount.'))
  }
  if (props.decimals === undefined && !/^\d+$/.test(display)) {
    throw new Error(text('请用最小单位输入正整数。', 'Enter a positive whole number of smallest units.'))
  }
  if ((display.split('.')[1]?.length ?? 0) > scale) {
    throw new Error(text(`该资产最多支持 ${scale} 位小数。`, `This asset supports up to ${scale} decimal places.`))
  }
  const raw = toRawAmt(display, scale)
  const value = BigInt(raw)
  if (value === 0n) throw new Error(text('转账数量必须大于零。', 'The amount must be greater than zero.'))
  if (value >= (1n << 256n)) throw new Error(text('转账数量超出协议范围。', 'This amount exceeds the protocol limit.'))
  if (!/^\d+$/.test(props.balance) || !/^\d+$/.test(props.fbBalance)) {
    throw new Error(text('无法确认可用余额，请刷新后重试。', 'Refresh your balances and try again.'))
  }
  if (value > BigInt(props.balance)) throw new Error(text('可用余额不足。', 'Insufficient available balance.'))
  if (BigInt(props.fbBalance) < fee + (props.assetId === FB_ASSET_ID ? value : 0n)) {
    throw new Error(text(`请预留 ${feeDisplay} 支付手续费。`, `Leave ${feeDisplay} available for the network fee.`))
  }
  return raw
}

async function submit() {
  if (phase.value !== 'editing' || props.signal.aborted) return
  error.value = ''
  let dispatched = false
  try {
    const to = normalizeDexAccountAddress(recipient.value)
    if (!to) throw new Error(text('请输入有效的 FrostBit 收款地址。', 'Enter a valid FrostBit recipient address.'))
    const raw = transferAmount()
    phase.value = 'signing'
    const result = await sendWalletTransaction(props.node, { type: 'transfer', to, asset: props.assetId, amount: raw }, {
      signal: props.signal,
      onSubmitting: () => {
        dispatched = true
        phase.value = 'submitting'
      },
    })
    if (props.signal.aborted) return
    txID.value = result.txId
    phase.value = 'submitted'
    emit('submitted')
  } catch (cause) {
    if (props.signal.aborted) return
    error.value = local20WalletErrorMessage(cause, !locale.value.startsWith('zh'))
    phase.value = dispatched ? 'unconfirmed' : 'editing'
  }
}

function close() {
  if (phase.value !== 'submitting') emit('close')
}
</script>

<template>
  <dialog ref="dialog" class="transfer-dialog" aria-labelledby="transfer-title" @cancel.prevent="close">
    <header>
      <AssetIcon :asset="assetId" :size="32" />
      <h3 id="transfer-title">{{ text(`链内转账 · ${title}`, `Transfer ${title} on FrostBit`) }}</h3>
    </header>
    <code v-if="assetId !== FB_ASSET_ID" class="asset-id">{{ assetId }}</code>
    <template v-if="phase === 'submitted'">
      <p role="status">{{ text('节点已接收转账。', 'The node accepted your transfer.') }}</p>
      <a class="transaction-id" :href="detailRouteHref('tx', txID, node)">{{ txID }}</a>
      <footer><button type="button" @click="close">{{ text('完成', 'Done') }}</button></footer>
    </template>
    <template v-else-if="phase === 'unconfirmed'">
      <p role="alert">{{ text('尚未确认提交结果。再次转账前，请先核对账户活动。', 'Submission could not be confirmed. Check your account activity before sending again.') }}</p>
      <p class="transfer-error">{{ error }}</p>
      <a class="transaction-id" href="/activity">{{ text('查看账户活动', 'View account activity') }}</a>
      <footer><button type="button" @click="close">{{ text('关闭', 'Close') }}</button></footer>
    </template>
    <form v-else novalidate @submit.prevent="submit" @input="error = ''">
      <label for="transfer-recipient">{{ text('FrostBit 收款地址', 'FrostBit recipient address') }}</label>
      <input id="transfer-recipient" v-model="recipient" type="text" placeholder="0x… / pq1…" autocomplete="off" spellcheck="false"
        autofocus :disabled="phase !== 'editing'" />
      <label for="transfer-amount">{{ decimals === undefined ? text('数量（最小单位）', 'Amount (smallest units)') : text('数量', 'Amount') }}</label>
      <input id="transfer-amount" v-model="amount" type="text" :inputmode="decimals ? 'decimal' : 'numeric'"
        placeholder="0" maxlength="334" autocomplete="off" :disabled="phase !== 'editing'" aria-describedby="transfer-available" />
      <p id="transfer-available" class="transfer-detail">
        {{ text('可用余额', 'Available') }} · {{ /^\d+$/.test(balance) ? fmtAmt(balance, decimals ?? 0) : '—' }}
        {{ decimals === undefined ? text('最小单位', 'smallest units') : title }}
      </p>
      <p class="transfer-detail">{{ text('网络手续费', 'Network fee') }} · {{ feeDisplay }}</p>
      <p v-if="assetId !== FB_ASSET_ID" class="transfer-detail">{{ text('若收款账户的名义 FB 为零，你的账户还会向其转入 0.01 FB 作为租金激活余额。', 'If the recipient has zero nominal FB, your account also sends them 0.01 FB to activate their rent balance.') }}</p>
      <div v-if="rentWarning" class="transfer-rent-warning" :class="'is-' + rentWarning.severity" role="status">
        <template v-if="rentWarning.reason === 'lose_exempt_asset'">
          {{ text(
            `提示：本次转出后将低于创世免租资产门槛，且名义 FB 约为 ${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB（< 10 FB），账户将进入按块收租状态。建议保留 ≥ 10 FB 免租。`,
            `Notice: this transfer drops below the genesis rent-exempt asset threshold with ~${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB (< 10 FB), activating per-block State Rent. Keep ≥ 10 FB to stay exempt.`,
          ) }}
        </template>
        <template v-else-if="rentWarning.reason === 'drop_below_exempt'">
          {{ text(
            `租金提示：本次转出后名义 FB 预计降至 ${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB（低于 10 FB 免租门槛），将开始按块扣除状态租金${rentWarning.approxHours ? `（约可维持 ${rentWarning.approxHours} 小时）` : ''}。建议留足 10 FB 免租。`,
            `State Rent notice: nominal FB will drop to ~${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB (below the 10 FB exempt floor) and accrue per-block rent${rentWarning.approxHours ? ` (~${rentWarning.approxHours}h runway)` : ''}. Keep ≥ 10 FB to stay rent-free.`,
          ) }}
        </template>
        <template v-else>
          {{ text(
            `低 FB 提醒：账户当前低于 10 FB 免租线，转出后剩余约 ${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB${rentWarning.approxHours ? `（约可维持 ${rentWarning.approxHours} 小时，耗尽后将触发清户回收）` : ''}。`,
            `Low FB warning: account is below the 10 FB rent-free floor. Remaining ~${fmtAmt(rentWarning.projectedNominalFbRaw, 8)} FB${rentWarning.approxHours ? ` (~${rentWarning.approxHours}h before sweep)` : ''}.`,
          ) }}
        </template>
      </div>
      <p v-if="error" role="alert" class="transfer-error">{{ error }}</p>
      <p v-if="phase === 'signing'" role="status">{{ text('请在钱包中确认转账。', 'Confirm the transfer in your wallet.') }}</p>
      <p v-if="phase === 'submitting'" role="status">{{ text('正在提交转账…', 'Submitting transfer…') }}</p>
      <footer>
        <button type="button" :disabled="phase === 'submitting'" @click="close">{{ text('取消', 'Cancel') }}</button>
        <button type="submit" class="primary-action" :disabled="phase !== 'editing'">{{ text('钱包签名', 'Sign in wallet') }}</button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
.transfer-dialog { width: min(440px, calc(100% - 28px)); max-height: calc(100% - 28px); margin: auto; overflow-y: auto; border: 1px solid #334762; border-radius: 14px; background: #0f172a; color: #e2e8f0; padding: 22px; }
.transfer-dialog::backdrop { background: rgb(2 6 23 / 74%); }
header, footer { display: flex; align-items: center; gap: 10px; }
h3 { font-size: 1.15rem; font-weight: 650; }
.asset-id, .transaction-id { display: block; overflow-wrap: anywhere; font-size: .8rem; margin-top: 6px; }
.asset-id, .transfer-detail { color: #a9b9cd; }
.transaction-id { color: #93c5fd; text-decoration: underline; }
label { display: block; font-weight: 550; margin: 14px 0 5px; }
input { width: 100%; min-width: 0; border: 1px solid #334762; border-radius: 7px; padding: 9px 10px; color: inherit; background: #0b1221; }
p { font-size: .88rem; margin-top: 10px; }
.transfer-error { color: #fda4af; }
.transfer-rent-warning { margin-top: 10px; padding: 8px 10px; border-radius: 8px; font-size: .82rem; line-height: 1.45; }
.transfer-rent-warning.is-warn { background: rgba(245, 158, 11, 0.12); border: 1px solid rgba(245, 158, 11, 0.4); color: #fcd34d; }
.transfer-rent-warning.is-danger { background: rgba(239, 68, 68, 0.14); border: 1px solid rgba(239, 68, 68, 0.45); color: #fca5a5; }
footer { justify-content: flex-end; margin-top: 20px; }
button { border: 1px solid #334762; border-radius: 7px; padding: 8px 14px; color: inherit; cursor: pointer; }
.primary-action { background: #1e4978; border-color: #477bb1; }
button:disabled { opacity: .55; cursor: default; }
:is(button, input, a):focus-visible { outline: 2px solid #93c5fd; outline-offset: 2px; }
</style>
