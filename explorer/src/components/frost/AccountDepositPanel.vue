<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { fetchAddress, fetchFBExchangeConfig, fetchWalletTransactionReceipt, fetchWitnessRequests, type DepositAddressResponse, type FBExchangeConfig } from '../../api'
import { baseHttp } from '../../explorerStore'
import { wallet } from '../../walletStore'
import { externalWalletErrorMessage, externalWalletGateway, ExternalWalletConnectionError, type ExternalWalletConnection, type ExternalWalletID, type ExternalWalletKind } from '../../externalWalletGateway'
import { buildDepositIntent, canonicalDepositHash, DepositReceiptPendingError, DepositReceiptUnavailableError, depositCall, type DepositProof, type DepositTokenMetadata, type PendingDeposit } from '../../deposit'
import { classifyAvailableFB, fbPendingStorageKey, formatScaledDecimal, parsePendingFBExchange, resolveSameChainFBPlan, type PendingFBExchange } from '../../fbExchange'
import { normalizeDexAccountAddress } from '../../dexAccountAddress'
import { normalizeClaimAddress, unsignedInteger } from '../../withdrawClaim'
import { toRawAmt } from '../../utils'
import { assetMetadata, saveAssetMetadata } from '../../assetMetadata'
import type { WitnessRequest } from '../../types'
import { formatRechargeStageProgress } from '../../rechargeStageProgress'
import { bridgeDepositStatusHref } from '../../bridgeRechargeRoute'
import { setLiveDepositSession } from '../../depositStatus'
import { upsertBridgeTask } from '../../bridgeTaskStore'
import ExternalWalletSelector from './ExternalWalletSelector.vue'

export interface DepositTrackingState {
  requestID?: string
  status?: string
  credited: boolean
}

const props = defineProps<{ info: DepositAddressResponse; chain: string; receiver: string; token: string; amount: string; node: string; submittedId: string; currentHeight?: number; compactPending?: boolean }>()
const emit = defineEmits<{
  (event: 'proof', proof: DepositProof | null): void
  (event: 'tracked', state: DepositTrackingState): void
  (event: 'open-status', href: string): void
}>()
const { t } = useI18n()
const busy = ref(false)
const error = ref('')
const isEVM = computed(() => props.chain.toUpperCase() !== 'TRX')
const externalWalletKind = computed<ExternalWalletKind>(() => isEVM.value ? 'evm' : 'tron')
const externalWalletID = ref<ExternalWalletID>(externalWalletGateway.wallets.preferred(externalWalletKind.value))
const pending = ref<PendingDeposit | null>(null)
const proofReady = ref(false)
const recoveryBlocked = ref(false)
const retryAllowed = ref(false)
const credited = ref(false)
const dexStatus = ref('')
const trackedRequestID = ref('')
const trackedRequest = ref<WitnessRequest | null>(null)
const dexPolling = ref(false)
const dexTrackState = ref<'idle' | 'waiting' | 'processing' | 'credited' | 'rejected' | 'paused' | 'mismatch'>('idle')
const trackedStageHint = computed(() => formatRechargeStageProgress(trackedRequest.value, props.currentHeight, t))
const archived = ref<{ hash: string; raw: string } | null>(null)
const detectedMetadata = ref<DepositTokenMetadata | null>(null)
const inspectedConnection = shallowRef<ExternalWalletConnection | null>(null)
const fbConfig = ref<FBExchangeConfig | null>(null)
const buyFB = ref(false)
const fbUserToggled = ref(false)
const fbStep = ref<'idle' | 'preflight' | 'step1' | 'step2'>('idle')
const pendingFB = ref<PendingFBExchange | null>(null)
const pendingFBCorrupt = ref(false)
type ExternalTransactionState = 'idle' | 'checking' | 'pending' | 'unavailable' | 'complete' | 'failed' | 'timeout'
const externalTransactionState = ref<ExternalTransactionState>('idle')
const monitoringExternalTransaction = ref(false)

let disposed = false
let externalMonitorGeneration = 0
let externalMonitorTimer: ReturnType<typeof setTimeout> | undefined
let externalPollCount = 0
const EXTERNAL_POLL_MAX = 200
const externalReceiptPollMilliseconds = 3_000
const externalReceiptRetryMilliseconds = 5_000

let dexTrackGeneration = 0
let dexTrackTimer: ReturnType<typeof setTimeout> | undefined
let dexTrackAbort: AbortController | undefined
let dexPollCount = 0
let dexErrorCount = 0
let fbCheckSeq = 0
let lastFBCheckedReceiver = ''
const DEX_POLL_MAX = 36
const DEX_ERROR_MAX = 3
const DEX_INITIAL_DELAY_MS = 5_000

const identity = computed(() => JSON.stringify([baseHttp(), props.node, wallet.address, props.chain]))
                                                                              
                                                             
const storageKey = computed(() => `dex-pending-deposit-v1:${identity.value}`)
const fbKey = computed(() => fbPendingStorageKey(identity.value))
const selection = computed(() => JSON.stringify([identity.value, props.info, props.receiver, props.token, props.amount, externalWalletID.value, buyFB.value]))
const tokenIdentity = computed(() => JSON.stringify([props.chain, props.info.evm_chain_id, props.token, externalWalletID.value]))
const canonicalReceiver = computed(() => normalizeDexAccountAddress(props.receiver))
const fbDecimals = computed<number | null>(() => {
  if (props.token) return detectedMetadata.value?.decimals ?? null
  const decimals = assetMetadata({ address: '', native_chain: props.chain, native_contract: '' })?.decimals
  return Number.isInteger(decimals) && decimals! >= 0 && decimals! <= 255 ? decimals! : null
})
const fbPlan = computed(() => resolveSameChainFBPlan(fbConfig.value, props.chain, props.token, canonicalReceiver.value || props.receiver, props.amount, fbDecimals.value))
const normalizedTargetToken = computed(() => {
  try { return props.token ? normalizeClaimAddress(props.token, !isEVM.value) : normalizeClaimAddress('0x0000000000000000000000000000000000000000', !isEVM.value) } catch { return '' }
})
const normalizedTargetVault = computed(() => {
  try { return props.info.vault_address ? normalizeClaimAddress(props.info.vault_address, !isEVM.value) : '' } catch { return '' }
})
const pendingFBMatchesCurrent = computed(() => {
  const saved = pendingFB.value
  if (!saved) return false
  return saved.chain === props.chain.toUpperCase()
    && saved.chainID === String(props.info.evm_chain_id)
    && saved.receiver.toLowerCase() === (canonicalReceiver.value || props.receiver).toLowerCase()
    && saved.token === normalizedTargetToken.value
    && saved.vault === normalizedTargetVault.value
    && saved.vaultID === props.info.vault_id
})
const pendingFBAmountDiffers = computed(() => {
  const saved = pendingFB.value, plan = fbPlan.value
  if (!saved || !pendingFBMatchesCurrent.value || !plan || plan.inputRaw === null) return false
  const expected = plan.isToken ? plan.inputRaw : plan.inputRaw - plan.fbCostRaw
  return expected !== BigInt(saved.depositAmountRaw)
})
const pendingFBDepositDisplay = computed(() => {
  if (!pendingFB.value || fbDecimals.value === null) return ''
  try { return formatScaledDecimal(BigInt(pendingFB.value.depositAmountRaw), fbDecimals.value) } catch { return '' }
})
const buyFBMode = computed(() => Boolean(buyFB.value && fbPlan.value))
const fbSummaryText = computed(() => {
  const plan = fbPlan.value
  if (pendingFBCorrupt.value) return t('depositFlow.buyFBCorrupt')
  if (pendingFB.value && !pendingFBMatchesCurrent.value) return t('depositFlow.buyFBPendingMismatch', { hash: shortTxHash(pendingFB.value.hash) })
  if (pendingFB.value && pendingFBMatchesCurrent.value) {
    const base = t('depositFlow.buyFBPending', { fb: plan?.minFBDisplay || '1', hash: shortTxHash(pendingFB.value.hash) })
    if (pendingFBAmountDiffers.value && pendingFBDepositDisplay.value) {
      return `${base} ${t('depositFlow.buyFBPendingAmountChanged', { deposit: pendingFBDepositDisplay.value, symbol: plan?.asset.symbol || props.chain.toUpperCase() })}`
    }
    return base
  }
  if (!plan) return ''
  if (!plan.isToken) {
    return plan.enough
      ? t('depositFlow.buyFBSummaryNative', { cost: plan.fbCostDisplay, symbol: plan.asset.symbol, fb: plan.minFBDisplay, deposit: plan.depositDisplay })
      : t('depositFlow.buyFBInsufficient', { cost: plan.fbCostDisplay, symbol: plan.asset.symbol })
  }
  return plan.enough
    ? t('depositFlow.buyFBSummaryToken', { symbol: plan.asset.symbol, cost: plan.fbCostDisplay, fb: plan.minFBDisplay, amount: props.amount.trim(), tokenSymbol: detectedMetadata.value?.symbol || '' })
    : ''
})
const canStartDeposit = computed(() => {
  if (!props.receiver || !wallet.connected || recoveryBlocked.value) return false
  if (!buyFBMode.value) return true
  if (pendingFBCorrupt.value) return false
  if (pendingFB.value) return pendingFBMatchesCurrent.value
  if (props.token && !detectedMetadata.value) return true
  return Boolean(fbPlan.value?.enough && (fbPlan.value.evmTx || fbPlan.value.tronIntent))
})
const primaryButtonLabel = computed(() => {
  if (busy.value) {
    if (fbStep.value === 'step1') return t('depositFlow.buyFBStep1')
    if (fbStep.value === 'step2') return t('depositFlow.buyFBStep2')
    return t('depositFlow.walletPrompt')
  }
  if (buyFBMode.value && pendingFBMatchesCurrent.value) return t('depositFlow.buyFBContinue')
  if (buyFBMode.value) return t('depositFlow.buyFBSend')
  return t('depositFlow.send')
})
const canCheckDexStatus = computed(() => Boolean(pending.value?.dexRequestID || (!recoveryBlocked.value && (pending.value?.eventIndex !== undefined || proofReady.value))))
const activeDexRequestID = computed(() => pending.value?.dexRequestID || trackedRequestID.value)
const statusPageHref = computed(() => pending.value ? bridgeDepositStatusHref({
  requestId: activeDexRequestID.value || undefined,
  chain: activeDexRequestID.value ? undefined : props.chain,
  nativeTxHash: activeDexRequestID.value ? undefined : pending.value.hash,
  depositEventIndex: activeDexRequestID.value ? undefined : pending.value.eventIndex,
  node: props.node,
}) : bridgeDepositStatusHref({ chain: props.chain, node: props.node }))
const detectedRawAmount = computed(() => {
  if (!detectedMetadata.value) return ''
  try { return toRawAmt(props.amount, detectedMetadata.value.decimals) } catch { return '' }
})
const detectedAssetLabel = computed(() => detectedMetadata.value?.symbol || (props.token ? `${props.token.slice(0, 8)}…${props.token.slice(-6)}` : props.chain.toUpperCase()))

function isValidEventIndex(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 && value <= 0xffffffff
}
function dexBackoffDelayMs(attempt: number): number {
  if (attempt < 6) return 5_000
  if (attempt < 14) return 15_000
  if (attempt < 24) return 45_000
  return 60_000
}
const finalityEtaHint = computed(() => {
  const key: Record<string, string> = {
    ETH: 'depositFlow.finalityEtaEth',
    ARB: 'depositFlow.finalityEtaArb',
    BNB: 'depositFlow.finalityEtaBnb',
    TRX: 'depositFlow.finalityEtaTrx',
    BASE: 'depositFlow.finalityEtaBase',
  }
  const msgKey = key[props.chain.toUpperCase()]
  return msgKey ? t(msgKey) : ''
})
function dexStageLabel(status: string): string {
  const map: Record<string, string> = {
    RECHARGE_PENDING: 'bridge.status.rechargePending',
    RECHARGE_PENDING_SELECTION: 'bridge.status.rechargePendingSelection',
    RECHARGE_VOTING: 'bridge.status.rechargeVoting',
    RECHARGE_CONSENSUS_PASS: 'bridge.status.rechargeConsensusPass',
    RECHARGE_CONSENSUS_FAIL: 'bridge.status.rechargeConsensusFail',
    RECHARGE_CHALLENGE_PERIOD: 'bridge.status.rechargeChallengePeriod',
    RECHARGE_CHALLENGED: 'bridge.status.rechargeArbitration',
    RECHARGE_ARBITRATION: 'bridge.status.rechargeArbitration',
    RECHARGE_SHELVED: 'bridge.status.rechargeShelved',
  }
  const key = map[(status || '').toUpperCase()]
  return key ? t(key) : status
}
function shortTxHash(value: string): string {
  return value.length > 18 ? `${value.slice(0, 10)}…${value.slice(-6)}` : value
}
function errorMessage(cause: unknown): string {
  if (cause instanceof Error && cause.message === 'INSUFFICIENT_NATIVE_BALANCE') {
    return t('depositFlow.buyFBLowNative', { symbol: fbPlan.value?.asset.symbol || props.chain.toUpperCase() })
  }
  if (cause instanceof Error && cause.message === 'INSUFFICIENT_TOKEN_BALANCE') {
    return t('depositFlow.buyFBLowToken')
  }
  if (cause instanceof ExternalWalletConnectionError) return t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
  return externalWalletErrorMessage(cause)
}
function onToggleBuyFB(event: Event) {
  buyFB.value = (event.target as HTMLInputElement).checked
  fbUserToggled.value = true
}
function clearPendingFB() {
  if (busy.value) return
  try { localStorage.removeItem(fbKey.value) } catch {              }
  pendingFB.value = null
  pendingFBCorrupt.value = false
  error.value = ''
}
function restorePendingFB() {
  pendingFB.value = null
  pendingFBCorrupt.value = false
  try {
    const raw = localStorage.getItem(fbKey.value)
    if (!raw) return
    pendingFB.value = parsePendingFBExchange(raw, props.chain)
    if (!fbUserToggled.value) buyFB.value = true
  } catch {
    pendingFBCorrupt.value = true
  }
}
function save(key = storageKey.value) {
  if (pending.value) localStorage.setItem(key, JSON.stringify(pending.value))
  else localStorage.removeItem(key)
}
function stopExternalMonitor() {
  externalMonitorGeneration++
  if (externalMonitorTimer !== undefined) clearTimeout(externalMonitorTimer)
  externalMonitorTimer = undefined
  externalPollCount = 0
  monitoringExternalTransaction.value = false
}
function stopDexTracker() {
  dexTrackGeneration++
  if (dexTrackTimer !== undefined) clearTimeout(dexTrackTimer)
  dexTrackTimer = undefined
  dexTrackAbort?.abort()
  dexTrackAbort = undefined
  dexPolling.value = false
}
function externalMonitorCurrent(generation: number, saved: PendingDeposit, context: string): boolean {
  return !disposed && generation === externalMonitorGeneration && context === identity.value && pending.value === saved
}
function dexTrackCurrent(generation: number, saved: PendingDeposit, context: string): boolean {
  return !disposed && generation === dexTrackGeneration && context === identity.value && pending.value === saved && !saved.dexRequestID && !recoveryBlocked.value
}
function matchesPendingEvent(req: WitnessRequest, saved: PendingDeposit, eventIndex: number): boolean {
  if (!req || typeof req.request_id !== 'string' || !req.request_id.trim()) return false
  if ((req.native_chain || '').trim().toUpperCase() !== saved.intent.chain.toUpperCase()) return false
  if (req.native_tx_hash !== saved.hash) return false
  if ((req.receiver_address || '').trim().toLowerCase() !== saved.intent.receiver.toLowerCase()) return false
  if (req.deposit_event_index !== undefined && req.deposit_event_index !== eventIndex) return false
  return true
}

function scheduleNextDexPoll(saved: PendingDeposit, eventIndex: number, context: string, generation: number, delayMs: number) {
  if (!dexTrackCurrent(generation, saved, context)) return
  if (dexPollCount >= DEX_POLL_MAX) {
    dexPolling.value = false
    dexTrackState.value = 'paused'
    dexStatus.value = t('depositFlow.autoPaused')
    return
  }
  dexPolling.value = true
  dexTrackTimer = setTimeout(() => {
    dexTrackTimer = undefined
    void pollDexByEvent(saved, eventIndex, context, generation)
  }, delayMs)
}

async function pollDexByEvent(saved: PendingDeposit, eventIndex: number, context: string, generation: number) {
  if (!dexTrackCurrent(generation, saved, context)) return
  dexPolling.value = true
  dexPollCount++
  const controller = new AbortController()
  dexTrackAbort = controller
  try {
    const requests = await fetchWitnessRequests(
      props.node,
      { chain: saved.intent.chain, nativeTxHash: saved.hash, depositEventIndex: eventIndex },
      controller.signal,
    )
    if (!dexTrackCurrent(generation, saved, context)) return
    dexErrorCount = 0
    if (!Array.isArray(requests) || requests.length > 1 || (requests.length === 1 && !matchesPendingEvent(requests[0]!, saved, eventIndex))) {
      stopDexTracker()
      trackedRequest.value = null
      dexTrackState.value = 'mismatch'
      error.value = t('depositFlow.autoMismatch')
      emit('tracked', { credited: false })
      return
    }
    if (requests.length === 0) {
      trackedRequest.value = null
      dexTrackState.value = 'waiting'
      dexStatus.value = t('depositFlow.autoWaiting')
      emit('tracked', { credited: false })
      scheduleNextDexPoll(saved, eventIndex, context, generation, dexBackoffDelayMs(dexPollCount))
      return
    }
    const req = requests[0]!
    trackedRequestID.value = req.request_id
    trackedRequest.value = req
    if (req.status === 'RECHARGE_FINALIZED') {
      stopDexTracker()
      credited.value = true
      retryAllowed.value = false
      dexTrackState.value = 'credited'
      dexStatus.value = t('depositFlow.dexCredited')
      upsertBridgeTask({
        id: `dep-${props.chain}-${saved.hash}-${eventIndex}`,
        kind: 'deposit', chain: props.chain, witnessRequestId: req.request_id, nativeTxHash: saved.hash, depositEventIndex: eventIndex,
        phase: 'completed',
      }, { expectedOwner: wallet.address })
      emit('tracked', { requestID: req.request_id, status: req.status, credited: true })
      return
    }
    if (req.status === 'RECHARGE_REJECTED') {
      stopDexTracker()
      retryAllowed.value = !recoveryBlocked.value
      dexTrackState.value = 'rejected'
      dexStatus.value = recoveryBlocked.value ? '' : t('depositFlow.dexFailed')
      upsertBridgeTask({
        id: `dep-${props.chain}-${saved.hash}-${eventIndex}`,
        kind: 'deposit', chain: props.chain, witnessRequestId: req.request_id, nativeTxHash: saved.hash, depositEventIndex: eventIndex,
        phase: 'failed',
      }, { expectedOwner: wallet.address })
      emit('tracked', { requestID: req.request_id, status: req.status, credited: false })
      return
    }
    dexTrackState.value = 'processing'
    dexStatus.value = t('depositFlow.autoProcessing', { status: dexStageLabel(req.status) })
    upsertBridgeTask({
      id: `dep-${props.chain}-${saved.hash}-${eventIndex}`,
      kind: 'deposit', chain: props.chain, witnessRequestId: req.request_id, nativeTxHash: saved.hash, depositEventIndex: eventIndex,
      phase: 'witnessing', stageText: req.status,
    }, { expectedOwner: wallet.address })
    emit('tracked', { requestID: req.request_id, status: req.status, credited: false })
    scheduleNextDexPoll(saved, eventIndex, context, generation, dexBackoffDelayMs(dexPollCount))
  } catch (cause) {
    if (!dexTrackCurrent(generation, saved, context) || controller.signal.aborted) return
    dexErrorCount++
    if (dexErrorCount >= DEX_ERROR_MAX) {
      stopDexTracker()
      dexTrackState.value = 'paused'
      dexStatus.value = t('depositFlow.autoPaused')
      error.value = errorMessage(cause)
      return
    }
    scheduleNextDexPoll(saved, eventIndex, context, generation, dexBackoffDelayMs(dexPollCount))
  } finally {
    if (dexTrackAbort === controller) dexTrackAbort = undefined
  }
}

function startDexTracker(saved: PendingDeposit, eventIndex: number, context: string, initialDelayMs: number) {
  stopDexTracker()
  if (saved.dexRequestID || recoveryBlocked.value) return
  const generation = dexTrackGeneration
  dexPollCount = 0
  dexErrorCount = 0
  if (initialDelayMs <= 0) {
    void pollDexByEvent(saved, eventIndex, context, generation)
  } else {
    dexTrackState.value = 'waiting'
    scheduleNextDexPoll(saved, eventIndex, context, generation, initialDelayMs)
  }
}

async function pollExternalTransaction(connection: ExternalWalletConnection, saved: PendingDeposit, context: string, generation: number) {
  if (!externalMonitorCurrent(generation, saved, context)) return
  try {
    const proof = await externalWalletGateway.deposit.readProof(connection, saved)
    if (!externalMonitorCurrent(generation, saved, context)) return
    saved.eventIndex = proof.eventIndex
    if (proof.blockNumber !== undefined) saved.blockNumber = proof.blockNumber
    try { save() } catch {                                                             }
    proofReady.value = true
    externalTransactionState.value = 'complete'
    monitoringExternalTransaction.value = false
    emit('proof', proof)
    startDexTracker(saved, proof.eventIndex, context, DEX_INITIAL_DELAY_MS)
  } catch (cause) {
    if (!externalMonitorCurrent(generation, saved, context)) return
    if (cause instanceof DepositReceiptPendingError || cause instanceof DepositReceiptUnavailableError) {
      externalPollCount++
      if (externalPollCount >= EXTERNAL_POLL_MAX) {
        externalTransactionState.value = 'timeout'
        monitoringExternalTransaction.value = false
        return
      }
      const isPending = cause instanceof DepositReceiptPendingError
      externalTransactionState.value = isPending ? 'pending' : 'unavailable'
      externalMonitorTimer = setTimeout(() => {
        externalMonitorTimer = undefined
        void pollExternalTransaction(connection, saved, context, generation)
      }, isPending ? externalReceiptPollMilliseconds : externalReceiptRetryMilliseconds)
      return
    }
    externalTransactionState.value = 'failed'
    monitoringExternalTransaction.value = false
    error.value = errorMessage(cause)
  }
}
function startExternalMonitor(connection: ExternalWalletConnection, saved: PendingDeposit, context: string) {
  stopExternalMonitor()
  const generation = externalMonitorGeneration
  monitoringExternalTransaction.value = true
  externalTransactionState.value = 'checking'
  error.value = ''
  void pollExternalTransaction(connection, saved, context, generation)
}

watch([identity, () => props.info], () => {
  stopExternalMonitor()
  stopDexTracker()
  pending.value = null; proofReady.value = false; recoveryBlocked.value = false; error.value = ''
  emit('proof', null); emit('tracked', { credited: false })
  externalTransactionState.value = 'idle'
  retryAllowed.value = false; credited.value = false; dexStatus.value = ''
  trackedRequestID.value = ''; trackedRequest.value = null; dexTrackState.value = 'idle'
  restorePendingFB()
  try {
    const raw = localStorage.getItem(storageKey.value)
    if (!raw) return
    if (raw.length > 4096) throw new Error(t('depositFlow.invalidSaved'))
    const saved = JSON.parse(raw) as PendingDeposit
    if (!saved?.intent || saved.intent.chain !== props.chain.toUpperCase()) throw new Error(t('depositFlow.invalidSaved'))
    if (saved.eventIndex !== undefined && !isValidEventIndex(saved.eventIndex)) throw new Error(t('depositFlow.invalidSaved'))
    canonicalDepositHash(saved.hash, props.chain.toUpperCase() === 'TRX')
    pending.value = { intent: saved.intent, hash: saved.hash, eventIndex: saved.eventIndex, dexRequestID: saved.dexRequestID }
    if (saved.intent.protocol !== 2 || 'router' in saved.intent) throw new Error(t('depositFlow.legacyPending'))
                                                                                  
    const intent = buildDepositIntent(props.info, props.chain, saved.intent.receiver, saved.intent.token, saved.intent.amount)
    if (JSON.stringify(intent) !== JSON.stringify(saved.intent)) throw new Error(t('depositFlow.configChanged'))
    const restored: PendingDeposit = { intent, hash: saved.hash, eventIndex: saved.eventIndex, dexRequestID: saved.dexRequestID }
    pending.value = restored
    const active = pending.value
    if (saved.dexRequestID) {
      externalTransactionState.value = 'complete'
    } else if (saved.eventIndex !== undefined && active) {
      externalTransactionState.value = 'complete'
      proofReady.value = true
      emit('proof', { intent, hash: saved.hash, eventIndex: saved.eventIndex, amount: intent.amount, ...(saved.blockNumber !== undefined ? { blockNumber: saved.blockNumber } : {}) })
      if (!props.compactPending) startDexTracker(active, saved.eventIndex, identity.value, 0)
    } else {
      externalTransactionState.value = 'pending'
    }
  } catch (cause) { recoveryBlocked.value = true; error.value = errorMessage(cause) }
}, { immediate: true })
watch(baseHttp, async (_base, _prev, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  fbConfig.value = null
  try {
    const loaded = await fetchFBExchangeConfig(controller.signal)
    if (!controller.signal.aborted && !disposed) fbConfig.value = loaded?.enabled ? loaded : null
  } catch {
    if (!controller.signal.aborted && !disposed) fbConfig.value = null
  }
}, { immediate: true })
watch([() => Boolean(fbPlan.value), canonicalReceiver, () => props.node, baseHttp], ([enabled, addr, node], _prev, onCleanup) => {
  const seq = ++fbCheckSeq
  if (!enabled || !addr || pendingFB.value || pending.value) return
  if (addr !== lastFBCheckedReceiver) {
    lastFBCheckedReceiver = addr
    fbUserToggled.value = false
  }
  if (fbUserToggled.value) return
  const controller = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const resp = await fetchAddress({ node, address: addr }, controller.signal)
      if (disposed || controller.signal.aborted || seq !== fbCheckSeq || addr !== canonicalReceiver.value || fbUserToggled.value) return
      const result = classifyAvailableFB(resp, addr, fbConfig.value?.fb_asset_id)
      if (result === 'zero') buyFB.value = true
      else if (result === 'positive') buyFB.value = false
    } catch {                                                }
  }, 200)
  onCleanup(() => { clearTimeout(timer); controller.abort() })
}, { immediate: true })
watch(tokenIdentity, () => { detectedMetadata.value = null; inspectedConnection.value = null })
watch(identity, () => { archived.value = null })
watch(externalWalletKind, kind => { externalWalletID.value = externalWalletGateway.wallets.preferred(kind) })
watch(() => props.submittedId, id => {
  if (id && pending.value) {
    stopExternalMonitor()
    stopDexTracker()
    externalTransactionState.value = 'complete'
    pending.value.dexRequestID = id
    trackedRequestID.value = ''; trackedRequest.value = null; dexTrackState.value = 'idle'
    retryAllowed.value = false; credited.value = false; dexStatus.value = t('depositFlow.dexPending')
    try { save() } catch {                                                             }
  }
})
onUnmounted(() => { disposed = true; stopExternalMonitor(); stopDexTracker() })

function cacheDetectedMetadata(metadata: DepositTokenMetadata) {
  detectedMetadata.value = metadata
  saveAssetMetadata({ address: '', native_chain: props.chain, native_contract: props.token }, {
    decimals: metadata.decimals, symbol: metadata.symbol, name: metadata.name,
  })
}

async function inspectToken() {
  if (busy.value || pending.value || recoveryBlocked.value || !props.token || !props.receiver) return
  busy.value = true; error.value = ''
  const current = selection.value
  try {
    const connection = await externalWalletGateway.wallets.connect({ kind: props.chain.toUpperCase() === 'TRX' ? 'tron' : 'evm' }, externalWalletID.value)
    const metadata = await externalWalletGateway.deposit.readTokenMetadata(connection, String(props.info.evm_chain_id), props.token)
    if (current !== selection.value) throw new Error('Deposit selection changed')
    inspectedConnection.value = connection
    cacheDetectedMetadata(metadata)
  } catch (cause) { if (!disposed) { inspectedConnection.value = null; error.value = errorMessage(cause) } }
  finally { busy.value = false }
}

async function send() {
  if (busy.value || pending.value || recoveryBlocked.value || !props.receiver || (props.token && !detectedMetadata.value)) return
  const useBuyFB = buyFBMode.value
  const activePlan = useBuyFB ? fbPlan.value : null
  const resumingFB = useBuyFB && pendingFBMatchesCurrent.value ? pendingFB.value : null
  if (useBuyFB) {
    if (pendingFBCorrupt.value) { error.value = t('depositFlow.buyFBCorrupt'); return }
    if (pendingFB.value && !resumingFB) { error.value = t('depositFlow.buyFBPendingMismatch', { hash: shortTxHash(pendingFB.value.hash) }); return }
    if (!resumingFB && (!activePlan || !activePlan.enough || (!activePlan.evmTx && !activePlan.tronIntent))) return
  }
  busy.value = true; fbStep.value = useBuyFB ? 'preflight' : 'idle'; error.value = ''; emit('proof', null); emit('tracked', { credited: false })
  const current = selection.value
  const context = identity.value
  const key = storageKey.value
  const savedFBKey = fbKey.value
  const stillCurrent = () => !disposed && current === selection.value
  try {
    const chainID = String(props.info.evm_chain_id)
    let metadata: DepositTokenMetadata
    if (props.token) {
      metadata = detectedMetadata.value!
    } else {
      const builtin = assetMetadata({ address: '', native_chain: props.chain, native_contract: '' })
      const decimals = builtin?.decimals
      if (!Number.isInteger(decimals) || decimals! < 0 || decimals! > 255) throw new Error(t('bridge.alertContractDecimals'))
      metadata = { decimals: decimals!, symbol: builtin?.symbol, name: builtin?.name }
    }
    const depositAmountRaw = useBuyFB
      ? (resumingFB ? resumingFB.depositAmountRaw : activePlan!.depositAmountRaw!.toString())
      : toRawAmt(props.amount, metadata.decimals)
    const intent = buildDepositIntent(props.info, props.chain, props.receiver, props.token, depositAmountRaw)
                                                                              
    localStorage.setItem(key, 'null'); localStorage.removeItem(key)
    if (useBuyFB && !resumingFB) { localStorage.setItem(savedFBKey, 'null'); localStorage.removeItem(savedFBKey) }
    const connection = inspectedConnection.value || await externalWalletGateway.wallets.connect({ kind: props.chain.toUpperCase() === 'TRX' ? 'tron' : 'evm' }, externalWalletID.value)
    if (!stillCurrent()) throw new Error('Deposit selection changed')
    if (props.token) detectedMetadata.value = metadata
    await externalWalletGateway.deposit.verifyVault(connection, intent)
    if (props.token) {
      const freshDecimals = await externalWalletGateway.deposit.readTokenDecimals(connection, chainID, props.token)
      if (freshDecimals !== metadata.decimals) throw new Error(t('depositFlow.metadataChanged'))
      metadata = { ...metadata, decimals: freshDecimals }
      cacheDetectedMetadata(metadata)
    }
    if (useBuyFB) {
      const depositBig = BigInt(intent.amount)
      const nativeRequiredRaw = resumingFB
        ? (props.token ? 0n : depositBig)
        : (props.token ? activePlan!.fbCostRaw : activePlan!.fbCostRaw + depositBig)
      await externalWalletGateway.deposit.checkBalances(connection, {
        chainID: intent.chainID,
        nativeRequiredRaw,
        token: props.token || undefined,
        tokenRequiredRaw: props.token ? depositBig : undefined,
      })
    }
    await externalWalletGateway.deposit.approveToken(connection, intent, stillCurrent)
    if (useBuyFB && !resumingFB) {
      if (!stillCurrent()) throw new Error('Deposit selection changed')
      fbStep.value = 'step1'
      const rawFBHash = isEVM.value && activePlan!.evmTx
        ? await externalWalletGateway.exchange.sendEVM(connection, {
            chainID: activePlan!.evmTx.chainID,
            to: activePlan!.evmTx.to,
            valueRaw: activePlan!.evmTx.value,
            dataHex: activePlan!.evmTx.data,
          })
        : await externalWalletGateway.exchange.sendTRON(connection, {
            to: activePlan!.tronIntent!.to,
            amountRaw: activePlan!.tronIntent!.amountRaw,
            memoText: activePlan!.tronIntent!.memoText,
            chainID: activePlan!.tronIntent!.chainID,
          })
      const savedFB: PendingFBExchange = {
        version: 1,
        chain: intent.chain,
        chainID: intent.chainID,
        receiver: intent.receiver,
        token: intent.token,
        fbTo: isEVM.value ? activePlan!.evmTx!.to : normalizeClaimAddress(activePlan!.tronIntent!.to, true),
        fbCostRaw: activePlan!.fbCostRaw.toString(),
        minFBRaw: activePlan!.minFBRaw.toString(),
        depositAmountRaw: intent.amount,
        vault: intent.vault,
        vaultID: intent.vaultID,
        hash: canonicalDepositHash(rawFBHash, intent.chain === 'TRX'),
      }
                                                                                        
      localStorage.setItem(savedFBKey, JSON.stringify(savedFB))
      if (!disposed && context === identity.value) pendingFB.value = savedFB
      if (!stillCurrent()) return
    }
    fbStep.value = useBuyFB ? 'step2' : 'idle'
    const hash = await externalWalletGateway.contract.submit(connection, depositCall(intent), 100_000_000, stillCurrent)
    const saved = { intent, hash: canonicalDepositHash(hash, intent.chain === 'TRX') }
                                                                     
    if (!disposed && context === identity.value) pending.value = saved
    localStorage.setItem(key, JSON.stringify(saved))
    if (useBuyFB) {
      try { localStorage.removeItem(savedFBKey) } catch {                                    }
      if (!disposed && context === identity.value) pendingFB.value = null
    }
    if (disposed || context !== identity.value) return
    const active = pending.value
    if (active) {
      if (wallet.address) {
        upsertBridgeTask({
          id: `dep-${intent.chain}-${saved.hash}`,
          kind: 'deposit',
          chain: intent.chain,
          nativeTxHash: saved.hash,
          amountText: props.amount.trim() ? `${props.amount.trim()} ${metadata.symbol || intent.chain}` : undefined,
          phase: 'ext_pending',
        }, { expectedOwner: wallet.address })
      }
      setLiveDepositSession({
        chain: intent.chain,
        txHash: saved.hash,
        connection,
        pending: saved,
        assetLabel: metadata.symbol || intent.chain,
        amountDisplay: props.amount.trim() || undefined,
        startedAtMs: Date.now(),
      })
      emit('open-status', bridgeDepositStatusHref({ chain: intent.chain, nativeTxHash: saved.hash, node: props.node }))
      if (!props.compactPending) startExternalMonitor(connection, active, context)
    }
  } catch (cause) { if (!disposed) error.value = errorMessage(cause) }
  finally { busy.value = false; fbStep.value = 'idle' }
}
async function refresh() {
  if (busy.value || monitoringExternalTransaction.value || !pending.value || recoveryBlocked.value) return
  busy.value = true; error.value = ''; proofReady.value = false; emit('proof', null)
  const saved = pending.value
  const current = identity.value
  try {
    const connection = await externalWalletGateway.wallets.connect({ kind: saved.intent.chain === 'TRX' ? 'tron' : 'evm' }, externalWalletID.value)
    if (!disposed && current === identity.value && pending.value === saved) startExternalMonitor(connection, saved, current)
  } catch (cause) { if (!disposed) error.value = errorMessage(cause) }
  finally { busy.value = false }
}
function startNew() {
  if (!pending.value || busy.value) return
  try {
    const key = storageKey.value, raw = localStorage.getItem(key)
    if (!raw || raw.length > 4096) throw new Error(t('depositFlow.invalidSaved'))
    const record = JSON.parse(raw) as PendingDeposit
    const tron = props.chain.toUpperCase() === 'TRX'
    const hash = canonicalDepositHash(record.hash, tron)
                                                                             
                                                                              
    if (hash !== canonicalDepositHash(pending.value.hash, tron) || !record.intent || record.intent.chain !== props.chain.toUpperCase()
      || typeof record.intent.receiver !== 'string' || !record.intent.receiver || record.intent.receiver.length > 256
      || !Number.isSafeInteger(record.intent.vaultID) || record.intent.vaultID < 0
      || record.intent.vaultID > 0xffffffff
      || (record.eventIndex !== undefined && !isValidEventIndex(record.eventIndex))
      || (record.dexRequestID !== undefined && typeof record.dexRequestID !== 'string')) throw new Error(t('depositFlow.invalidSaved'))
    unsignedInteger(record.intent.amount, 'deposit amount', true)
    unsignedInteger(record.intent.chainID, 'external chain ID', true)
    unsignedInteger(record.intent.dexChainID, 'DEX chain ID', true)
    normalizeClaimAddress(record.intent.vault, tron); normalizeClaimAddress(record.intent.token, tron)
    const archiveKey = `${key}:archive:${hash}`
    const previous = localStorage.getItem(archiveKey)
    if (previous !== null && previous !== raw) throw new Error(t('depositFlow.archiveConflict'))
    if (previous === null) localStorage.setItem(archiveKey, raw)
    if (localStorage.getItem(archiveKey) !== raw || localStorage.getItem(key) !== raw) throw new Error(t('depositFlow.archiveFailed'))
    localStorage.removeItem(key)
    if (localStorage.getItem(key) !== null) throw new Error(t('depositFlow.archiveFailed'))
    stopExternalMonitor()
    stopDexTracker()
    archived.value = { hash, raw }
    pending.value = null; proofReady.value = false; recoveryBlocked.value = false; error.value = ''
    emit('proof', null); emit('tracked', { credited: false })
    externalTransactionState.value = 'idle'
    credited.value = false; retryAllowed.value = false; dexStatus.value = ''
    trackedRequestID.value = ''; trackedRequest.value = null; dexTrackState.value = 'idle'
  } catch (cause) { error.value = errorMessage(cause) }
}

async function checkDexStatus() {
  const saved = pending.value
  if (busy.value || !saved) return
  if (!saved.dexRequestID) {
    if (recoveryBlocked.value || saved.eventIndex === undefined) return
    error.value = ''
    startDexTracker(saved, saved.eventIndex, identity.value, 0)
    return
  }
  const current = identity.value
  busy.value = true; if (!recoveryBlocked.value) error.value = ''
  retryAllowed.value = false; credited.value = false
  dexStatus.value = t('depositFlow.dexPending')
  try {
    const receipt = await fetchWalletTransactionReceipt(props.node, saved.dexRequestID)
    if (disposed || current !== identity.value || pending.value !== saved) return
    if (receipt.tx_id !== saved.dexRequestID) throw new Error('DEX transaction receipt mismatch')
    if (receipt.status === 'FAILED') {
      retryAllowed.value = !recoveryBlocked.value; dexStatus.value = recoveryBlocked.value ? '' : t('depositFlow.dexFailed')
      return
    }
    if (!['SUCCESS', 'SUCCEED', 'OK'].includes(receipt.status || '')) return
    const requests = await fetchWitnessRequests(props.node, saved.dexRequestID)
    if (disposed || current !== identity.value || pending.value !== saved) return
    const request = Array.isArray(requests) ? requests.find(item => item.request_id === saved.dexRequestID) : undefined
    trackedRequest.value = request ?? null
    if (request?.status === 'RECHARGE_REJECTED') {
      retryAllowed.value = !recoveryBlocked.value; dexStatus.value = recoveryBlocked.value ? '' : t('depositFlow.dexFailed')
    } else if (request?.status === 'RECHARGE_FINALIZED') {
      credited.value = true; dexStatus.value = t('depositFlow.dexCredited')
      emit('tracked', { requestID: saved.dexRequestID, status: request.status, credited: true })
    }
  } catch (cause) { if (!disposed && current === identity.value) error.value = errorMessage(cause) }
  finally { busy.value = false }
}
async function retryDexRequest() {
  const saved = pending.value
  if (busy.value || !saved || !retryAllowed.value || recoveryBlocked.value) return
  const current = identity.value
  busy.value = true; error.value = ''
  try {
    const connection = await externalWalletGateway.wallets.connect({ kind: saved.intent.chain === 'TRX' ? 'tron' : 'evm' }, externalWalletID.value)
    const proof = await externalWalletGateway.deposit.readProof(connection, saved)
    if (disposed || current !== identity.value || pending.value !== saved) return
    saved.dexRequestID = undefined
    saved.eventIndex = proof.eventIndex
    save(); retryAllowed.value = false; proofReady.value = true; dexStatus.value = ''
    trackedRequestID.value = ''; trackedRequest.value = null; dexTrackState.value = 'idle'
    emit('proof', null); emit('proof', proof); emit('tracked', { credited: false })
  } catch (cause) { if (!disposed && current === identity.value) error.value = errorMessage(cause) }
  finally { busy.value = false }
}
</script>

<template>
  <section class="account-deposit" :class="{ 'is-pending': Boolean(pending) }" :aria-busy="busy || monitoringExternalTransaction">
    <dl v-if="token && detectedMetadata" class="detected-token" data-testid="detected-token-metadata">
      <dt>{{ t('depositFlow.detectedAsset') }}</dt><dd>{{ detectedAssetLabel }}</dd>
      <dt>{{ t('bridge.precision') }}</dt><dd>{{ detectedMetadata.decimals }}</dd>
      <dt>{{ t('depositFlow.rawAmount') }}</dt><dd>{{ detectedRawAmount || '-' }}</dd>
    </dl>
    <template v-if="!pending">
      <div v-if="fbPlan || pendingFB || pendingFBCorrupt" class="fb-inline" data-testid="fb-inline">
        <label v-if="fbPlan" class="fb-inline-toggle">
          <input :checked="buyFB" type="checkbox" :disabled="busy" data-testid="fb-inline-toggle" @change="onToggleBuyFB" />
          <span>{{ t('depositFlow.buyFBToggle', { fb: fbPlan.minFBDisplay, cost: fbPlan.fbCostDisplay, symbol: fbPlan.asset.symbol }) }}</span>
        </label>
        <p v-if="(buyFB || pendingFB || pendingFBCorrupt) && fbSummaryText" class="fb-inline-summary" :class="{ warn: pendingFBCorrupt || (pendingFB && !pendingFBMatchesCurrent) || (fbPlan && !fbPlan.isToken && !fbPlan.enough && !pendingFB) }" data-testid="fb-inline-summary">
          <span>{{ fbSummaryText }}</span>
          <button v-if="pendingFB || pendingFBCorrupt" type="button" class="fb-inline-clear" :disabled="busy" data-testid="fb-inline-clear" @click="clearPendingFB">{{ t('depositFlow.buyFBClear') }}</button>
        </p>
      </div>
      <p v-if="token && detectedMetadata" class="metadata-review">{{ t('depositFlow.reviewToken') }}</p>
      <div class="deposit-action-row">
        <ExternalWalletSelector v-model="externalWalletID" :kind="externalWalletKind" :disabled="busy || monitoringExternalTransaction" />
        <button v-if="token && !detectedMetadata" type="button" class="primary-deposit-btn" :disabled="busy || !canStartDeposit" @click="inspectToken">{{ busy ? t('depositFlow.detectingToken') : t('depositFlow.detectToken') }}</button>
        <button v-if="!token || detectedMetadata" type="button" class="primary-deposit-btn" :disabled="busy || !canStartDeposit" @click="send">{{ primaryButtonLabel }}</button>
      </div>
      <p class="deposit-hint">{{ t('depositFlow.hint') }}</p>
    </template>
    <template v-else-if="compactPending">
      <div class="compact-pending-bar" data-testid="compact-pending-deposit">
        <p class="sent-notice">
          {{ credited
            ? t('depositFlow.compactPendingCredited', { chain: chain.toUpperCase(), hash: shortTxHash(pending.hash) })
            : (externalTransactionState === 'failed' || dexTrackState === 'rejected')
              ? t('depositFlow.compactPendingFailed', { chain: chain.toUpperCase(), hash: shortTxHash(pending.hash) })
              : t('depositFlow.compactPending', { chain: chain.toUpperCase(), hash: shortTxHash(pending.hash) }) }}
        </p>
        <a :href="statusPageHref" class="status-page-link" data-testid="deposit-status-page-link">{{ t('depositStatus.openStatusPage') }} →</a>
      </div>
      <details class="compact-archive-details">
        <summary>{{ t('depositFlow.compactMoreActions') }}</summary>
        <div class="new-payment-box compact">
          <p class="subtle-note">{{ t('depositFlow.anotherPayment') }}</p>
          <button type="button" class="secondary-btn" :disabled="busy" @click="startNew">{{ t('depositFlow.archiveAndNew') }}</button>
        </div>
      </details>
    </template>
    <template v-else>
      <ExternalWalletSelector v-model="externalWalletID" :kind="externalWalletKind" :disabled="busy || monitoringExternalTransaction" />
      <p class="sent-notice">{{ t('depositFlow.sent') }}</p>
      <dl class="pending-summary">
        <dt>{{ t('bridge.receiver') }}</dt><dd>{{ pending.intent.receiver }}</dd>
        <dt>{{ t('bridge.amount') }}</dt><dd>{{ pending.intent.amount }} {{ t('withdrawClaim.rawUnits') }}</dd>
        <dt>{{ t('bridge.nativeTxHash') }}</dt><dd>{{ pending.hash }}</dd>
        <template v-if="activeDexRequestID"><dt>{{ t('depositFlow.dexRequest') }}</dt><dd>{{ activeDexRequestID }}</dd></template>
      </dl>
      <p v-if="externalTransactionState !== 'idle'" class="external-transaction-status" :class="externalTransactionState" data-testid="external-transaction-status" role="status" aria-live="polite">
        <span v-if="monitoringExternalTransaction && ['checking', 'pending', 'unavailable'].includes(externalTransactionState)" class="status-spinner" aria-hidden="true"></span>
        <span v-if="externalTransactionState === 'checking'">{{ t('depositFlow.externalChecking') }}</span>
        <span v-else-if="externalTransactionState === 'pending'">{{ t('depositFlow.externalPending') }}</span>
        <span v-else-if="externalTransactionState === 'unavailable'">{{ t('depositFlow.externalUnavailable') }}</span>
        <span v-else-if="externalTransactionState === 'complete'">{{ t('depositFlow.externalComplete') }}</span>
        <span v-else-if="externalTransactionState === 'timeout'">{{ t('depositFlow.externalTimeout') }}</span>
        <span v-else>{{ t('depositFlow.externalFailed') }}</span>
      </p>
      <p v-if="proofReady && !pending.dexRequestID && !dexStatus" class="dex-track-note" data-testid="dex-proof-ready">{{ t('depositFlow.proofReady') }}</p>
      <p v-if="dexStatus || pending.dexRequestID" class="dex-track-status" :class="dexTrackState" data-testid="dex-track-status" role="status" aria-live="polite">
        <span v-if="dexPolling" class="status-spinner" aria-hidden="true"></span>
        <span>{{ dexStatus || t('depositFlow.dexPending') }}</span>
      </p>
      <p v-if="finalityEtaHint && proofReady && !pending.dexRequestID && (dexTrackState === 'waiting' || dexTrackState === 'paused' || !dexStatus)" class="dex-track-note" data-testid="dex-finality-eta">{{ finalityEtaHint }}</p>
      <p v-if="trackedStageHint" class="dex-stage-hint" data-testid="dex-stage-hint">{{ trackedStageHint }}</p>
      <div class="pending-actions">
        <a :href="statusPageHref" class="status-page-link" data-testid="deposit-status-page-link">{{ t('depositStatus.openStatusPage') }}</a>
        <button v-if="!pending.dexRequestID && !proofReady" type="button" :disabled="busy || monitoringExternalTransaction || recoveryBlocked" @click="refresh">{{ busy ? t('bridge.fetching') : t('depositFlow.refresh') }}</button>
        <button v-if="canCheckDexStatus" type="button" :disabled="busy" @click="checkDexStatus">{{ t('depositFlow.checkDex') }}</button>
        <button v-if="retryAllowed" type="button" :disabled="busy || recoveryBlocked" @click="retryDexRequest">{{ t('depositFlow.retryDex') }}</button>
      </div>
      <div class="new-payment-box">
        <p class="subtle-note">{{ t('depositFlow.anotherPayment') }}</p>
        <button type="button" class="secondary-btn" :disabled="busy" @click="startNew">{{ t('depositFlow.archiveAndNew') }}</button>
      </div>
    </template>
    <p v-if="archived" class="archived-deposit">
      {{ t('depositFlow.archivedHash') }} {{ archived.hash }}
      <a :href="`data:application/json;charset=utf-8,${encodeURIComponent(archived.raw)}`" :download="`deposit-${archived.hash}.json`">{{ t('depositFlow.downloadRecord') }}</a>
    </p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.account-deposit { display: grid; gap: 8px; margin: 2px 0 0; font-size: 13px; }
.account-deposit.is-pending { gap: 10px; padding: 14px; border: 1px solid rgba(16, 185, 129, 0.28); border-radius: 14px; background: rgba(16, 185, 129, 0.05); }
.account-deposit p { margin: 0; line-height: 1.5; }
.deposit-action-row { display: flex; align-items: stretch; gap: 10px; flex-wrap: wrap; }
.deposit-action-row :deep(.external-wallet-choice) { margin-bottom: 0; flex: 0 0 auto; gap: 6px; font-size: 12px; color: #94a3b8; }
.deposit-action-row :deep(.external-wallet-choice select) { min-height: 48px; padding: 0 12px; border-radius: 12px; border-color: rgba(148, 163, 184, 0.24); background: rgba(2, 6, 23, 0.56); font-size: 13px; }
.deposit-hint { color: #64748b; font-size: 12px; text-align: center; }
.fb-inline { display: grid; gap: 4px; padding: 2px 2px 4px; }
.fb-inline-toggle { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: #cbd5e1; cursor: pointer; user-select: none; }
.fb-inline-toggle input { width: 15px; height: 15px; accent-color: #10b981; cursor: pointer; }
.fb-inline-summary { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; font-size: 12px; color: #94a3b8; padding-left: 23px; }
.fb-inline-summary.warn { color: #fbbf24; }
.account-deposit button.fb-inline-clear { padding: 2px 8px; font-size: 11.5px; font-weight: 500; border-color: rgba(148, 163, 184, 0.3); background: rgba(148, 163, 184, 0.08); color: #cbd5e1; border-radius: 6px; }
.sent-notice { color: #e2e8f0; font-weight: 500; }
.account-deposit dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 12px; margin: 0; }
.account-deposit dt { color: #94a3b8; font-size: 12px; }
.account-deposit dd { margin: 0; overflow-wrap: anywhere; font-family: monospace; font-size: 12px; }
.pending-summary { padding: 10px 12px; border-radius: 8px; background: rgba(0, 0, 0, 0.24); }
.detected-token { padding: 10px 12px; border-radius: 8px; background: rgba(16, 185, 129, 0.08); }
.metadata-review { color: #fbbf24; font-size: 12.5px; }
.account-deposit button { padding: 9px 14px; border: 1px solid rgba(16, 185, 129, 0.45); border-radius: 9px; background: rgba(16, 185, 129, 0.14); color: inherit; cursor: pointer; font-weight: 600; }
.account-deposit button.primary-deposit-btn { flex: 1 1 220px; min-height: 48px; padding: 12px 20px; border: none; border-radius: 12px; background: linear-gradient(135deg, #10b981, #34d399); color: #052e16; font-size: 0.94rem; font-weight: 700; box-shadow: 0 2px 12px rgba(16, 185, 129, 0.2); transition: opacity 0.15s, transform 0.15s; }
.account-deposit button.primary-deposit-btn:hover:not(:disabled) { opacity: 0.92; transform: translateY(-1px); }
.account-deposit button.secondary-btn { background: rgba(148, 163, 184, 0.1); border-color: rgba(148, 163, 184, 0.28); color: #cbd5e1; font-size: 12px; font-weight: 500; padding: 7px 12px; }
.account-deposit button:disabled { opacity: 0.45; cursor: not-allowed; }
.pending-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.status-page-link { display: inline-flex; align-items: center; padding: 9px 14px; border: 1px solid rgba(56, 189, 248, 0.45); border-radius: 9px; background: rgba(56, 189, 248, 0.14); color: #7dd3fc; font-weight: 600; text-decoration: none; font-size: 13px; }
.status-page-link:hover { background: rgba(56, 189, 248, 0.22); }
.compact-pending-bar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 14px; }
.compact-pending-bar .sent-notice { flex: 1 1 220px; font-size: 13px; }
.compact-archive-details { margin-top: 2px; font-size: 12px; color: #94a3b8; }
.compact-archive-details > summary { cursor: pointer; user-select: none; }
.compact-archive-details > summary:hover { color: #cbd5e1; }
.new-payment-box.compact { margin-top: 8px; border-top: 0; padding-top: 0; }
.new-payment-box { display: grid; gap: 6px; padding-top: 8px; border-top: 1px solid rgba(148, 163, 184, 0.14); }
.subtle-note { font-size: 11.5px; color: #94a3b8; }
.account-deposit .error { color: #f87171; }
.external-transaction-status, .dex-track-status { display: flex; align-items: center; gap: 8px; font-size: 12.5px; color: #7dd3fc; }
.external-transaction-status.unavailable, .external-transaction-status.timeout, .dex-track-status.paused { color: #fbbf24; }
.external-transaction-status.complete, .dex-track-status.credited { color: #34d399; }
.external-transaction-status.failed, .dex-track-status.rejected, .dex-track-status.mismatch { color: #f87171; }
.dex-track-note { font-size: 12.5px; color: #94a3b8; }
.dex-stage-hint { font-size: 12px; color: #fbbf24; font-weight: 500; }
.status-spinner { width: 13px; height: 13px; flex: 0 0 auto; border: 2px solid currentColor; border-right-color: transparent; border-radius: 999px; animation: deposit-spin .8s linear infinite; }
@keyframes deposit-spin { to { transform: rotate(360deg); } }
.archived-deposit { overflow-wrap: anywhere; font-size: 12px; color: #cbd5e1; }
</style>
