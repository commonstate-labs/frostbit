<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ZeroAddress } from 'ethers'
import { fetchAddress, fetchFBExchangeConfig, type FBExchangeAssetConfig, type FBExchangeConfig } from '../api'
import { baseHttp } from '../explorerStore'
import { normalizeDexAccountAddress } from '../dexAccountAddress'
import {
  buildBTCExchangeOrder,
  buildEVMNativeExchangeTx,
  buildTRONExchangeIntent,
  classifyAvailableFB,
  encodeFBExchangeMemo,
  estimateFBRawFromExternal,
  FB_EXCHANGE_DECIMALS,
  FB_EXCHANGE_DEFAULT_MEMO_PREFIX,
  formatScaledDecimal,
  isEVMExchangeChain,
  matchFBExchangeAsset,
  parseTargetFBRaw,
  quoteRequiredExternalAmount,
  resolveMinFBRaw,
} from '../fbExchange'
import {
  ExternalWalletConnectionError,
  externalWalletErrorMessage,
  externalWalletGateway,
  type ExternalWalletID,
  type ExternalWalletKind,
} from '../externalWalletGateway'
import ExternalWalletSelector from './frost/ExternalWalletSelector.vue'

const props = defineProps<{
  chain: string
  contract: string
  receiver: string
  node?: string
}>()

const { t } = useI18n()
const config = ref<FBExchangeConfig | null>(null)
const enabledOrder = ref(false)
const userToggled = ref(false)
const autoChecked = ref(false)
const fbAmountInput = ref('1')
const selectedAssetKey = ref('')
const receiverInput = ref('')
const receiverTouched = ref(false)
const busy = ref(false)
const payError = ref('')
const submittedTxHash = ref('')
const submittedReceiver = ref('')
const copiedKey = ref('')
let copyTimer: ReturnType<typeof setTimeout> | undefined
let lastTargetReceiver = ''
let checkSeq = 0
let disposed = false

onUnmounted(() => {
  disposed = true
  if (copyTimer !== undefined) clearTimeout(copyTimer)
})

watch(baseHttp, async (_base, _prev, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  config.value = null
  try {
    const loaded = await fetchFBExchangeConfig(controller.signal)
    if (!controller.signal.aborted) config.value = loaded.enabled ? loaded : null
  } catch {
    if (!controller.signal.aborted) config.value = null
  }
}, { immediate: true })

function assetOptionLabel(asset: FBExchangeAssetConfig): string {
  return `${asset.chain.toUpperCase()} · ${asset.symbol}`
}

const supportedAssets = computed(() => config.value?.enabled && Array.isArray(config.value.assets) ? config.value.assets : [])
const sameChainAsset = computed(() => matchFBExchangeAsset(supportedAssets.value, props.chain))
const showNativeCoinAutoHint = computed(() => Boolean(props.contract.trim() && sameChainAsset.value))
const showChainFallbackWarn = computed(() => Boolean(supportedAssets.value.length && !sameChainAsset.value))

watch([supportedAssets, sameChainAsset], () => {
  const assets = supportedAssets.value
  if (!assets.length) { selectedAssetKey.value = ''; return }
  selectedAssetKey.value = (sameChainAsset.value || assets[0]!).chain
}, { immediate: true })

watch(() => props.receiver, next => {
  if (!receiverTouched.value || !receiverInput.value.trim()) receiverInput.value = next || ''
}, { immediate: true })

const selectedAsset = computed(() => supportedAssets.value.find(item => item.chain === selectedAssetKey.value))
const selectedChainCfg = computed(() => selectedAsset.value ? config.value?.chains?.[selectedAsset.value.chain] : undefined)
const isEVM = computed(() => Boolean(selectedAsset.value && isEVMExchangeChain(selectedAsset.value.chain)))
const isTRON = computed(() => selectedAsset.value?.chain === 'trx')
const isBTC = computed(() => selectedAsset.value?.chain === 'btc')

const walletKind = computed<ExternalWalletKind>(() => isTRON.value ? 'tron' : 'evm')
const walletID = ref<ExternalWalletID>(externalWalletGateway.wallets.preferred('evm'))
watch(walletKind, kind => { walletID.value = externalWalletGateway.wallets.preferred(kind) })
watch(selectedAssetKey, () => { payError.value = ''; submittedTxHash.value = '' })

const minFBRaw = computed(() => {
  try { return resolveMinFBRaw(config.value?.min_fb) }
  catch { return resolveMinFBRaw() }
})
const minFBDisplay = computed(() => formatScaledDecimal(minFBRaw.value, FB_EXCHANGE_DECIMALS))

const isPQReceiver = computed(() => receiverInput.value.trim().toLowerCase().startsWith('pq1'))
const canonicalReceiver = computed(() => {
  const normalized = normalizeDexAccountAddress(receiverInput.value)
  return normalized && normalized !== ZeroAddress ? normalized : ''
})

const checkEnabled = computed(() => Boolean(config.value?.enabled && supportedAssets.value.length))
watch([checkEnabled, canonicalReceiver, () => props.node || '', baseHttp], ([enabled, addr, node], _prev, onCleanup) => {
  const seq = ++checkSeq
  if (!enabled || !addr) return
  if (addr !== lastTargetReceiver) {
    lastTargetReceiver = addr
    userToggled.value = false
  }
  if (userToggled.value) return
  const controller = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const resp = await fetchAddress({ node, address: addr }, controller.signal)
      if (disposed || controller.signal.aborted || seq !== checkSeq || addr !== canonicalReceiver.value || userToggled.value) return
      const result = classifyAvailableFB(resp, addr, config.value?.fb_asset_id)
      if (result === 'zero') {
        if (!enabledOrder.value) { enabledOrder.value = true; autoChecked.value = true }
      } else if (result === 'positive') {
        if (autoChecked.value && !receiverTouched.value) enabledOrder.value = false
        autoChecked.value = false
      }
    } catch {                                                }
  }, 200)
  onCleanup(() => { clearTimeout(timer); controller.abort() })
}, { immediate: true })

const memo = computed(() => {
  if (!canonicalReceiver.value) return null
  try { return encodeFBExchangeMemo(canonicalReceiver.value, config.value?.memo_prefix || FB_EXCHANGE_DEFAULT_MEMO_PREFIX) }
  catch { return null }
})

const quote = computed(() => {
  const asset = selectedAsset.value
  if (!asset) return null
  try {
    const targetFBRaw = parseTargetFBRaw(fbAmountInput.value, minFBRaw.value)
    const requiredRaw = quoteRequiredExternalAmount(targetFBRaw, asset)
    const estimatedFBRaw = estimateFBRawFromExternal(requiredRaw, asset)
    return {
      targetFBRaw,
      requiredRaw,
      requiredDisplay: formatScaledDecimal(requiredRaw, asset.decimals),
      estimatedFBRaw,
      estimatedFBDisplay: formatScaledDecimal(estimatedFBRaw, FB_EXCHANGE_DECIMALS),
    }
  } catch {
    return null
  }
})

const evmTx = computed(() => {
  if (!isEVM.value || !selectedChainCfg.value || !quote.value || !memo.value) return null
  try { return buildEVMNativeExchangeTx(selectedChainCfg.value, quote.value.requiredRaw, memo.value.memoHex) }
  catch { return null }
})

const tronIntent = computed(() => {
  if (!isTRON.value || !selectedAsset.value || !selectedChainCfg.value || !quote.value || !memo.value) return null
  try { return buildTRONExchangeIntent(selectedChainCfg.value, selectedAsset.value, quote.value.requiredRaw, memo.value.memoText) }
  catch { return null }
})

const btcOrder = computed(() => {
  if (!isBTC.value || !selectedAsset.value || !selectedChainCfg.value || !quote.value || !canonicalReceiver.value) return null
  try {
    return buildBTCExchangeOrder(
      selectedChainCfg.value,
      selectedAsset.value,
      quote.value.requiredRaw,
      canonicalReceiver.value,
      config.value?.memo_prefix || FB_EXCHANGE_DEFAULT_MEMO_PREFIX,
    )
  } catch {
    return null
  }
})

const hasValidChainConfig = computed(() => Boolean(selectedChainCfg.value?.receive_address?.trim() && (isBTC.value || isTRON.value || selectedChainCfg.value.evm_chain_id)))
const canPayWithWallet = computed(() => !busy.value && ((isEVM.value && Boolean(evmTx.value)) || (isTRON.value && Boolean(tronIntent.value))))

function onToggleOrder(event: Event) {
  enabledOrder.value = (event.target as HTMLInputElement).checked
  userToggled.value = true
  autoChecked.value = false
}

function onReceiverInput(event: Event) {
  receiverTouched.value = true
  receiverInput.value = (event.target as HTMLInputElement).value
}

async function copyField(key: string, value: string) {
  if (!value) return
  try {
    await navigator.clipboard.writeText(value)
    copiedKey.value = key
    if (copyTimer !== undefined) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => { if (!disposed) copiedKey.value = '' }, 1500)
  } catch {                             }
}

function formatWalletError(cause: unknown): string {
  if (cause instanceof ExternalWalletConnectionError) return t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
  return externalWalletErrorMessage(cause)
}

async function payWithWallet() {
  if (!canPayWithWallet.value) return
  busy.value = true
  payError.value = ''
  submittedTxHash.value = ''
  const targetReceiver = canonicalReceiver.value
  try {
    const connection = await externalWalletGateway.wallets.connect({ kind: walletKind.value }, walletID.value)
    const txHash = isEVM.value && evmTx.value
      ? await externalWalletGateway.exchange.sendEVM(connection, {
          chainID: evmTx.value.chainID,
          to: evmTx.value.to,
          valueRaw: evmTx.value.value,
          dataHex: evmTx.value.data,
        })
      : await externalWalletGateway.exchange.sendTRON(connection, {
          to: tronIntent.value!.to,
          amountRaw: tronIntent.value!.amountRaw,
          memoText: tronIntent.value!.memoText,
          chainID: tronIntent.value!.chainID,
        })
    if (!disposed) {
      submittedTxHash.value = txHash
      submittedReceiver.value = targetReceiver
    }
  } catch (cause) {
    if (!disposed) payError.value = formatWalletError(cause)
  } finally {
    if (!disposed) busy.value = false
  }
}
</script>

<template>
  <section v-if="config?.enabled && supportedAssets.length" class="fb-exchange-box" :class="{ 'is-open': enabledOrder }" data-testid="fb-exchange-box">
    <label class="fb-exchange-toggle">
      <input :checked="enabledOrder" type="checkbox" data-testid="fb-exchange-toggle" @change="onToggleOrder" />
      <span>{{ t('fbExchange.checkboxLabel') }}</span>
    </label>

    <div v-if="enabledOrder" class="fb-exchange-body" data-testid="fb-exchange-body">
      <p v-if="autoChecked" class="fb-info" data-testid="fb-exchange-auto-checked-hint">
        {{ t('fbExchange.autoCheckedNoFB') }}
      </p>
      <p class="fb-note">{{ t('fbExchange.separateNotice') }}</p>
      <p v-if="showNativeCoinAutoHint && sameChainAsset" class="fb-info" data-testid="fb-exchange-native-hint">
        {{ t('fbExchange.nativeCoinAutoHint', { symbol: sameChainAsset.symbol, chain: sameChainAsset.chain.toUpperCase() }) }}
      </p>
      <p v-else-if="showChainFallbackWarn" class="fb-warn" data-testid="fb-exchange-fallback">
        {{ t('fbExchange.assetUnsupportedFallback') }}
      </p>

      <div class="fb-grid">
        <div class="fb-field">
          <label for="fb-exchange-amount">{{ t('fbExchange.amountLabel') }}</label>
          <input
            id="fb-exchange-amount"
            v-model="fbAmountInput"
            type="text"
            inputmode="decimal"
            class="fb-input"
            data-testid="fb-exchange-amount"
            placeholder="1"
          />
          <span class="fb-hint">{{ t('fbExchange.amountHint', { min: minFBDisplay }) }}</span>
          <p v-if="!quote" class="fb-err" role="alert">{{ t('fbExchange.amountInvalid', { min: minFBDisplay }) }}</p>
        </div>

        <div class="fb-field">
          <label for="fb-exchange-asset">{{ t('fbExchange.assetLabel') }}</label>
          <select id="fb-exchange-asset" v-model="selectedAssetKey" class="fb-input" data-testid="fb-exchange-asset">
            <option v-for="asset in supportedAssets" :key="asset.chain" :value="asset.chain">
              {{ assetOptionLabel(asset) }}
            </option>
          </select>
          <span v-if="selectedAsset" class="fb-hint">
            {{ t('fbExchange.priceRate', { symbol: selectedAsset.symbol, price: selectedAsset.price_usd }) }}
          </span>
        </div>
      </div>

      <div class="fb-field">
        <label for="fb-exchange-receiver">{{ t('fbExchange.receiverLabel') }}</label>
        <input
          id="fb-exchange-receiver"
          :value="receiverInput"
          type="text"
          class="fb-input mono"
          data-testid="fb-exchange-receiver"
          placeholder="0x..."
          @input="onReceiverInput"
        />
        <p v-if="isPQReceiver" class="fb-err" role="alert" data-testid="fb-exchange-pq-unsupported">{{ t('fbExchange.receiverPQUnsupported') }}</p>
        <p v-else-if="!canonicalReceiver" class="fb-err" role="alert">{{ t('fbExchange.receiverInvalid') }}</p>
      </div>

      <p v-if="!hasValidChainConfig" class="fb-err" role="alert">{{ t('fbExchange.chainConfigMissing') }}</p>

      <div v-if="quote && selectedAsset" class="fb-quote-card" data-testid="fb-exchange-quote">
        <div class="fb-quote-row">
          <span>{{ t('fbExchange.requiredPay') }}</span>
          <strong class="mono" data-testid="fb-exchange-required">{{ quote.requiredDisplay }} {{ selectedAsset.symbol }}</strong>
        </div>
        <div class="fb-quote-row">
          <span>{{ t('fbExchange.estimatedReceive') }}</span>
          <strong class="mono" data-testid="fb-exchange-estimated">{{ quote.estimatedFBDisplay }} FB</strong>
        </div>
      </div>

      <div v-if="memo && hasValidChainConfig && selectedChainCfg" class="fb-details">
        <div class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.receiveAddress') }}</span>
          <code class="fb-v mono">{{ isTRON && tronIntent ? tronIntent.to : selectedChainCfg.receive_address }}</code>
          <button type="button" class="fb-copy" @click="copyField('addr', isTRON && tronIntent ? tronIntent.to : selectedChainCfg.receive_address)">
            {{ copiedKey === 'addr' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>

        <div v-if="quote" class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.requiredPay') }}</span>
          <code class="fb-v mono">{{ quote.requiredDisplay }} {{ selectedAsset?.symbol }}</code>
          <button type="button" class="fb-copy" @click="copyField('amt', quote.requiredDisplay)">
            {{ copiedKey === 'amt' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>

        <div class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.memoAscii') }}</span>
          <code class="fb-v mono" data-testid="fb-exchange-memo">{{ memo.memoText }}</code>
          <button type="button" class="fb-copy" @click="copyField('memo', memo.memoText)">
            {{ copiedKey === 'memo' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>

        <div v-if="isEVM || isBTC" class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.memoHex') }}</span>
          <code class="fb-v mono">{{ memo.memoHex }}</code>
          <button type="button" class="fb-copy" @click="copyField('memoHex', memo.memoHex)">
            {{ copiedKey === 'memoHex' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>

        <div v-if="isBTC && btcOrder" class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.opReturnHex') }}</span>
          <code class="fb-v mono" data-testid="fb-exchange-opreturn">{{ btcOrder.opReturnScriptHex }}</code>
          <button type="button" class="fb-copy" @click="copyField('opReturn', btcOrder.opReturnScriptHex)">
            {{ copiedKey === 'opReturn' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>
      </div>

      <template v-if="isEVM || isTRON">
        <p class="fb-hint">{{ isEVM ? t('fbExchange.evmNativeNote') : t('fbExchange.tronNote') }}</p>

        <div class="fb-pay-actions">
          <ExternalWalletSelector v-model="walletID" :kind="walletKind" :disabled="busy" />
          <button
            type="button"
            class="fb-pay-btn"
            data-testid="fb-exchange-pay-btn"
            :disabled="!canPayWithWallet"
            @click="payWithWallet"
          >
            {{ busy ? t('fbExchange.paying') : isEVM ? t('fbExchange.payEVM') : t('fbExchange.payTRON') }}
          </button>
        </div>
      </template>

      <div v-else-if="isBTC && btcOrder" class="fb-btc-guide" data-testid="fb-exchange-btc-guide">
        <strong>{{ t('fbExchange.btcGuideTitle') }}</strong>
        <p>{{ t('fbExchange.btcGuideNote') }}</p>
      </div>

      <p v-if="payError" class="fb-err" role="alert">{{ payError }}</p>

      <div v-if="submittedTxHash" class="fb-success" data-testid="fb-exchange-success" role="status">
        <p>{{ t('fbExchange.txSubmitted', { receiver: submittedReceiver }) }}</p>
        <div class="fb-kv">
          <span class="fb-k">{{ t('fbExchange.txHash') }}</span>
          <code class="fb-v mono">{{ submittedTxHash }}</code>
          <button type="button" class="fb-copy" @click="copyField('tx', submittedTxHash)">
            {{ copiedKey === 'tx' ? t('fbExchange.copied') : t('fbExchange.copy') }}
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.fb-exchange-box { margin: 0; padding: 6px 2px; border: 0; border-radius: 0; background: transparent; font-size: 0.82rem; color: #cbd5e1; }
.fb-exchange-box.is-open { margin: 6px 0 8px; padding: 14px 16px; border: 1px solid rgba(16, 185, 129, 0.24); border-radius: 12px; background: rgba(16, 185, 129, 0.05); color: #e2e8f0; }
.fb-exchange-toggle { display: flex; align-items: center; gap: 8px; font-weight: 500; cursor: pointer; user-select: none; color: #94a3b8; }
.fb-exchange-box.is-open .fb-exchange-toggle { color: #d1fae5; font-weight: 600; }
.fb-exchange-toggle input { width: 16px; height: 16px; accent-color: #10b981; cursor: pointer; }
.fb-exchange-body { display: grid; gap: 12px; margin-top: 14px; padding-top: 12px; border-top: 1px solid rgba(148, 163, 184, 0.16); }
.fb-note { margin: 0; font-size: 0.76rem; line-height: 1.5; color: #cbd5e1; }
.fb-info { margin: 0; padding: 9px 11px; border-radius: 8px; background: rgba(14, 165, 233, 0.1); border: 1px solid rgba(56, 189, 248, 0.28); color: #7dd3fc; font-size: 0.76rem; line-height: 1.5; }
.fb-warn { margin: 0; padding: 9px 11px; border-radius: 8px; background: rgba(245, 158, 11, 0.1); border: 1px solid rgba(245, 158, 11, 0.28); color: #fbbf24; font-size: 0.76rem; line-height: 1.5; }
.fb-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.fb-field { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.fb-field label { font-size: 0.7rem; font-weight: 700; color: #94a3b8; text-transform: uppercase; letter-spacing: 0.03em; }
.fb-input { width: 100%; box-sizing: border-box; padding: 9px 12px; border-radius: 9px; border: 1px solid rgba(255, 255, 255, 0.1); background: rgba(0, 0, 0, 0.32); color: #e2e8f0; font-size: 0.85rem; outline: none; }
.fb-input:focus { border-color: rgba(16, 185, 129, 0.55); }
.mono { font-family: 'JetBrains Mono', monospace; font-size: 0.78rem; }
.fb-hint { font-size: 0.72rem; color: #94a3b8; line-height: 1.45; margin: 0; }
.fb-err { margin: 0; font-size: 0.75rem; color: #f87171; }
.fb-quote-card { display: grid; gap: 6px; padding: 10px 12px; border-radius: 10px; background: rgba(15, 23, 42, 0.55); border: 1px solid rgba(16, 185, 129, 0.22); }
.fb-quote-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; font-size: 0.8rem; }
.fb-quote-row strong { color: #34d399; }
.fb-details { display: grid; gap: 8px; padding: 10px 12px; border-radius: 10px; background: rgba(0, 0, 0, 0.24); border: 1px solid rgba(255, 255, 255, 0.06); }
.fb-kv { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.fb-k { font-size: 0.7rem; font-weight: 700; color: #94a3b8; min-width: 118px; }
.fb-v { flex: 1; min-width: 0; overflow-wrap: anywhere; color: #e2e8f0; }
.fb-copy { font-size: 0.7rem; font-weight: 700; padding: 4px 9px; border-radius: 6px; border: 1px solid rgba(99, 102, 241, 0.35); background: rgba(99, 102, 241, 0.12); color: #a5b4fc; cursor: pointer; }
.fb-copy:hover { background: rgba(99, 102, 241, 0.24); }
.fb-pay-actions { display: grid; gap: 8px; }
.fb-pay-btn { width: 100%; padding: 11px 14px; border: 0; border-radius: 10px; background: linear-gradient(135deg, #10b981, #34d399); color: #052e16; font-weight: 700; font-size: 0.86rem; cursor: pointer; }
.fb-pay-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.fb-btc-guide { padding: 10px 12px; border-radius: 9px; background: rgba(99, 102, 241, 0.08); border: 1px solid rgba(99, 102, 241, 0.25); font-size: 0.76rem; line-height: 1.5; color: #cbd5e1; }
.fb-btc-guide strong { display: block; margin-bottom: 4px; color: #c7d2fe; }
.fb-btc-guide p { margin: 0; }
.fb-success { padding: 10px 12px; border-radius: 9px; background: rgba(16, 185, 129, 0.12); border: 1px solid rgba(16, 185, 129, 0.35); color: #6ee7b7; font-size: 0.78rem; display: grid; gap: 6px; }
.fb-success p { margin: 0; }
@media (max-width: 768px) {
  .fb-exchange-box { padding: 12px; }
  .fb-grid { grid-template-columns: 1fr; }
  .fb-input { font-size: 16px; min-height: 40px; }
  .fb-k { min-width: 0; flex-basis: 100%; }
  .fb-copy { min-height: 32px; }
}
</style>
