<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { fetchWalletTransactionReceipt, fetchWitnessRequests, type DepositAddressResponse } from '../../api'
import { baseHttp } from '../../explorerStore'
import { wallet } from '../../walletStore'
import { externalWalletErrorMessage, externalWalletGateway, ExternalWalletConnectionError, type ExternalWalletConnection, type ExternalWalletID, type ExternalWalletKind } from '../../externalWalletGateway'
import { buildDepositIntent, canonicalDepositHash, DepositReceiptPendingError, DepositReceiptUnavailableError, depositCall, type DepositProof, type DepositTokenMetadata, type PendingDeposit } from '../../deposit'
import { normalizeClaimAddress, unsignedInteger } from '../../withdrawClaim'
import { toRawAmt } from '../../utils'
import { assetMetadata, saveAssetMetadata } from '../../assetMetadata'
import type { WitnessRequest } from '../../types'
import { formatRechargeStageProgress } from '../../rechargeStageProgress'
import { upsertBridgeTask } from '../../bridgeTaskStore'
import ExternalWalletSelector from './ExternalWalletSelector.vue'

export interface DepositTrackingState {
  requestID?: string
  status?: string
  credited: boolean
}

const props = defineProps<{ info: DepositAddressResponse; chain: string; receiver: string; token: string; amount: string; node: string; submittedId: string; currentHeight?: number }>()
const emit = defineEmits<{
  (event: 'proof', proof: DepositProof | null): void
  (event: 'tracked', state: DepositTrackingState): void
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
const DEX_POLL_MAX = 36
const DEX_ERROR_MAX = 3
const DEX_INITIAL_DELAY_MS = 5_000

const identity = computed(() => JSON.stringify([baseHttp(), props.node, wallet.address, props.chain]))
                                                                              
                                                             
const storageKey = computed(() => `dex-pending-deposit-v1:${identity.value}`)
const selection = computed(() => JSON.stringify([identity.value, props.info, props.receiver, props.token, props.amount, externalWalletID.value]))
const tokenIdentity = computed(() => JSON.stringify([props.chain, props.info.evm_chain_id, props.token, externalWalletID.value]))
const canStartDeposit = computed(() => Boolean(props.receiver && wallet.connected && !recoveryBlocked.value))
const canCheckDexStatus = computed(() => Boolean(pending.value?.dexRequestID || (!recoveryBlocked.value && (pending.value?.eventIndex !== undefined || proofReady.value))))
const activeDexRequestID = computed(() => pending.value?.dexRequestID || trackedRequestID.value)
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
function errorMessage(cause: unknown): string {
  if (cause instanceof ExternalWalletConnectionError) return t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
  return externalWalletErrorMessage(cause)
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
      })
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
      })
      emit('tracked', { requestID: req.request_id, status: req.status, credited: false })
      return
    }
    dexTrackState.value = 'processing'
    dexStatus.value = t('depositFlow.autoProcessing', { status: dexStageLabel(req.status) })
    upsertBridgeTask({
      id: `dep-${props.chain}-${saved.hash}-${eventIndex}`,
      kind: 'deposit', chain: props.chain, witnessRequestId: req.request_id, nativeTxHash: saved.hash, depositEventIndex: eventIndex,
      phase: 'witnessing', stageText: req.status,
    })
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
      emit('proof', { intent, hash: saved.hash, eventIndex: saved.eventIndex, amount: intent.amount })
      startDexTracker(active, saved.eventIndex, identity.value, 0)
    } else {
      externalTransactionState.value = 'pending'
    }
  } catch (cause) { recoveryBlocked.value = true; error.value = errorMessage(cause) }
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
  busy.value = true; error.value = ''; emit('proof', null); emit('tracked', { credited: false })
  const current = selection.value
  const context = identity.value
  const key = storageKey.value
  try {
    const connection = inspectedConnection.value || await externalWalletGateway.wallets.connect({ kind: props.chain.toUpperCase() === 'TRX' ? 'tron' : 'evm' }, externalWalletID.value)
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
    if (current !== selection.value) throw new Error('Deposit selection changed')
    if (props.token) detectedMetadata.value = metadata
    const intent = buildDepositIntent(props.info, props.chain, props.receiver, props.token, toRawAmt(props.amount, metadata.decimals))
                                                                         
    localStorage.setItem(key, 'null'); localStorage.removeItem(key)
    const stillCurrent = () => !disposed && current === selection.value
    await externalWalletGateway.deposit.verifyVault(connection, intent)
    if (props.token) {
      const freshDecimals = await externalWalletGateway.deposit.readTokenDecimals(connection, chainID, props.token)
      if (freshDecimals !== metadata.decimals) throw new Error(t('depositFlow.metadataChanged'))
      metadata = { ...metadata, decimals: freshDecimals }
      cacheDetectedMetadata(metadata)
    }
    await externalWalletGateway.deposit.approveToken(connection, intent, stillCurrent)
    const hash = await externalWalletGateway.contract.submit(connection, depositCall(intent), 100_000_000, stillCurrent)
    const saved = { intent, hash: canonicalDepositHash(hash, intent.chain === 'TRX') }
                                                                                 
    if (!disposed && context === identity.value) pending.value = saved
    localStorage.setItem(key, JSON.stringify(saved))
    if (disposed || context !== identity.value) return
                                                                               
                                                                           
    const active = pending.value
    if (active) startExternalMonitor(connection, active, context)
  } catch (cause) { if (!disposed) error.value = errorMessage(cause) }
  finally { busy.value = false }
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
  <section class="account-deposit" :aria-busy="busy || monitoringExternalTransaction">
    <p class="deposit-hint">{{ t('depositFlow.hint') }}</p>
    <ExternalWalletSelector v-model="externalWalletID" :kind="externalWalletKind" :disabled="busy || monitoringExternalTransaction" />
    <dl v-if="token && detectedMetadata" class="detected-token" data-testid="detected-token-metadata">
      <dt>{{ t('depositFlow.detectedAsset') }}</dt><dd>{{ detectedAssetLabel }}</dd>
      <dt>{{ t('bridge.precision') }}</dt><dd>{{ detectedMetadata.decimals }}</dd>
      <dt>{{ t('depositFlow.rawAmount') }}</dt><dd>{{ detectedRawAmount || '-' }}</dd>
    </dl>
    <template v-if="!pending">
      <button v-if="token && !detectedMetadata" type="button" class="primary-deposit-btn" :disabled="busy || !canStartDeposit" @click="inspectToken">{{ busy ? t('depositFlow.detectingToken') : t('depositFlow.detectToken') }}</button>
      <p v-if="token && detectedMetadata" class="metadata-review">{{ t('depositFlow.reviewToken') }}</p>
      <button v-if="!token || detectedMetadata" type="button" class="primary-deposit-btn" :disabled="busy || !canStartDeposit" @click="send">{{ busy ? t('depositFlow.walletPrompt') : t('depositFlow.send') }}</button>
    </template>
    <template v-else>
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
.account-deposit { display: grid; gap: 10px; padding: 14px; margin: 12px 0; border: 1px solid rgba(16, 185, 129, 0.28); border-radius: 12px; background: rgba(16, 185, 129, 0.04); font-size: 13px; }
.account-deposit p { margin: 0; line-height: 1.55; }
.deposit-hint { color: #cbd5e1; font-size: 12.5px; }
.sent-notice { color: #e2e8f0; font-weight: 500; }
.account-deposit dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 12px; margin: 0; }
.account-deposit dt { color: #94a3b8; font-size: 12px; }
.account-deposit dd { margin: 0; overflow-wrap: anywhere; font-family: monospace; font-size: 12px; }
.pending-summary { padding: 10px 12px; border-radius: 8px; background: rgba(0, 0, 0, 0.24); }
.detected-token { padding: 10px 12px; border-radius: 8px; background: rgba(16, 185, 129, 0.08); }
.metadata-review { color: #fbbf24; font-size: 12.5px; }
.account-deposit button { padding: 9px 14px; border: 1px solid rgba(16, 185, 129, 0.45); border-radius: 9px; background: rgba(16, 185, 129, 0.14); color: inherit; cursor: pointer; font-weight: 600; }
.account-deposit button.primary-deposit-btn { width: 100%; padding: 12px 16px; border: none; border-radius: 11px; background: linear-gradient(135deg, #10b981, #34d399); color: #052e16; font-size: 0.92rem; font-weight: 700; box-shadow: 0 4px 18px rgba(16, 185, 129, 0.28); }
.account-deposit button.secondary-btn { background: rgba(148, 163, 184, 0.1); border-color: rgba(148, 163, 184, 0.28); color: #cbd5e1; font-size: 12px; font-weight: 500; padding: 7px 12px; }
.account-deposit button:disabled { opacity: 0.45; cursor: not-allowed; }
.pending-actions { display: flex; flex-wrap: wrap; gap: 8px; }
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
