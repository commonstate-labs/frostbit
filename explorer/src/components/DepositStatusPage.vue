<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertTriangle, ArrowLeft, Check, Clock, Copy, ExternalLink, Pause, RefreshCw, Search, ShieldCheck, X } from 'lucide-vue-next'
import {
  fetchFrostWithdrawAvailability, fetchWitnessConfig, fetchWitnessRequests,
  type WitnessConfig,
} from '../api'
import {
  SUPPORTED_BRIDGE_CHAINS, bridgeDepositStatusHref,
  type DepositStatusQuery, type SupportedBridgeChain,
} from '../bridgeRechargeRoute'
import { bridgeTaskState, upsertBridgeTask } from '../bridgeTaskStore'
import {
  DepositReceiptPendingError, DepositReceiptUnavailableError,
  type ExternalFinalityProgress, type PendingDeposit,
} from '../deposit'
import {
  CHAIN_FINALITY_SPECS, buildDepositStatusModel, clearLiveDepositSession, formatEtaRange,
  getLiveDepositSession, readLocalPendingDeposits,
  type DepositExternalState, type DepositStepItem,
} from '../depositStatus'
import { detailRouteHref } from '../detailRoutes'
import { baseHttp } from '../explorerStore'
import {
  externalWalletErrorMessage, externalWalletGateway, ExternalWalletConnectionError,
  type ExternalWalletConnection, type ExternalWalletID, type ExternalWalletKind,
} from '../externalWalletGateway'
import { assetDisplayLabel, formatAssetAmount, resolveAssetAddress } from '../assetMetadata'
import { navigateTo } from '../route'
import { openTxModal } from '../txModal'
import type { WitnessRequest } from '../types'
import { wallet } from '../walletStore'
import { externalTxExplorerURL } from '../withdrawClaim'
import AssetIcon from './AssetIcon.vue'
import ExternalWalletSelector from './frost/ExternalWalletSelector.vue'

const props = defineProps<{ query: DepositStatusQuery; node: string }>()
const { t, locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))

const witnessConfig = ref<WitnessConfig | null>(null)
const currentHeight = ref(0)
const blockSeconds = ref(5)
const lastHeightFetchAt = ref(0)
const request = ref<WitnessRequest | null>(null)
const pendingLocal = ref<PendingDeposit | null>(null)
const externalState = ref<DepositExternalState>('idle')
const externalFinality = ref<ExternalFinalityProgress | null>(null)
const finalityBusy = ref(false)
const lastFinalityFetchAt = ref(0)
const externalWalletID = ref<ExternalWalletID>(externalWalletGateway.wallets.preferred('evm'))
const liveConn = shallowRef<ExternalWalletConnection | null>(null)
const eventIndexOverride = ref<number | undefined>(undefined)
const loading = ref(false)
const receiptBusy = ref(false)
const error = ref('')
const mismatch = ref(false)
const copied = ref(false)
const pollPaused = ref(false)
const pollIntervalSec = ref(10)
const nowMs = ref(Date.now())

                    
const lookupMode = ref<'request' | 'tx'>('request')
const lookupRequestId = ref('')
const lookupChain = ref<SupportedBridgeChain>('ETH')
const lookupTxHash = ref('')
const lookupIdx = ref('0')
const lookupError = ref('')

let disposed = false
let gen = 0
let dexTimer: ReturnType<typeof setTimeout> | undefined
let extTimer: ReturnType<typeof setTimeout> | undefined
let clockTimer: ReturnType<typeof setInterval> | undefined
let abort: AbortController | undefined
let dexPolls = 0
let dexErrors = 0
let extPolls = 0
let configNode = ''

const DEX_WAIT_MAX_POLLS = 36
const DEX_MAX_ERRORS = 3
const EXT_MAX_POLLS = 200

const activeChain = computed(() => {
  if (request.value?.native_chain) return request.value.native_chain.toUpperCase()
  if (pendingLocal.value?.intent?.chain) return pendingLocal.value.intent.chain.toUpperCase()
  if (props.query.mode === 'tx' || props.query.mode === 'chain') return props.query.chain
  return ''
})
const activeTxHash = computed(() => {
  if (request.value?.native_tx_hash) return request.value.native_tx_hash
  if (pendingLocal.value?.hash) return pendingLocal.value.hash
  return props.query.mode === 'tx' ? props.query.txHash : ''
})
const activeRequestId = computed(() => {
  if (request.value?.request_id) return request.value.request_id
  if (pendingLocal.value?.dexRequestID) return pendingLocal.value.dexRequestID
  return props.query.mode === 'request' ? props.query.requestId : ''
})
const activeEventIndex = computed(() => {
  if (request.value?.deposit_event_index !== undefined) return request.value.deposit_event_index
  if (eventIndexOverride.value !== undefined) return eventIndexOverride.value
  if (pendingLocal.value?.eventIndex !== undefined) return pendingLocal.value.eventIndex
  return props.query.mode === 'tx' ? props.query.eventIndex : undefined
})
const activeVout = computed(() => {
  if (request.value?.native_vout !== undefined) return request.value.native_vout
  return props.query.mode === 'tx' ? props.query.vout : undefined
})
const isBTC = computed(() => activeChain.value === 'BTC')
const hasActiveTracking = computed(() => props.query.mode === 'request' || props.query.mode === 'tx')
const externalWalletKind = computed<ExternalWalletKind>(() => activeChain.value === 'TRX' ? 'tron' : 'evm')
const eventLocated = computed(() => Boolean(isBTC.value ? activeVout.value !== undefined : activeEventIndex.value !== undefined))
const matchedTask = computed(() => bridgeTaskState.tasks.find(item =>
  item.kind === 'deposit' && (
    (activeRequestId.value && item.witnessRequestId === activeRequestId.value) ||
    (activeTxHash.value && item.nativeTxHash && item.nativeTxHash.replace(/^0x/i, '').toLowerCase() === activeTxHash.value.replace(/^0x/i, '').toLowerCase())
  ),
))
const startedAtMs = computed(() => {
  const live = activeChain.value && activeTxHash.value ? getLiveDepositSession(activeChain.value, activeTxHash.value) : null
  return live?.startedAtMs ?? matchedTask.value?.createdAt
})

const model = computed(() => buildDepositStatusModel({
  chain: activeChain.value,
  hasTxHash: Boolean(activeTxHash.value),
  externalState: externalState.value,
  eventLocated: eventLocated.value,
  request: request.value,
  externalFinality: externalFinality.value,
  currentHeight: currentHeight.value || undefined,
  blockSeconds: blockSeconds.value,
  witnessConfig: witnessConfig.value,
  startedAtMs: startedAtMs.value,
  nowMs: nowMs.value,
}))

const chainSpec = computed(() => CHAIN_FINALITY_SPECS[activeChain.value])
const assetId = computed(() => {
  if (request.value) {
    return resolveAssetAddress({
      address: request.value.token_address,
      native_chain: request.value.native_chain,
      native_contract: request.value.native_contract,
    })
  }
  if (pendingLocal.value?.intent) {
    const token = pendingLocal.value.intent.token
    const native = !token || /^0x0{40}$/i.test(token)
    return resolveAssetAddress({
      address: '',
      native_chain: pendingLocal.value.intent.chain,
      native_contract: native ? '' : token,
    })
  }
  return matchedTask.value?.asset || activeChain.value
})
const amountDisplay = computed(() => {
  if (request.value?.amount) {
    const label = assetDisplayLabel(assetId.value)
    return `${formatAssetAmount(request.value.amount, assetId.value)} ${label}`.trim()
  }
  const live = activeChain.value && activeTxHash.value ? getLiveDepositSession(activeChain.value, activeTxHash.value) : null
  if (live?.amountDisplay) return `${live.amountDisplay} ${live.assetLabel || ''}`.trim()
  if (matchedTask.value?.amountText) return matchedTask.value.amountText
  if (pendingLocal.value?.intent?.amount) return `${pendingLocal.value.intent.amount} raw`
  return ''
})
const receiverDisplay = computed(() => request.value?.receiver_address || pendingLocal.value?.intent?.receiver || '')
const externalExplorerUrl = computed(() => {
  if (!activeChain.value || !activeTxHash.value) return ''
  return externalTxExplorerURL(activeChain.value, activeTxHash.value, {
    chainId: pendingLocal.value?.intent?.chainID,
  })
})
const supportsFinalityProbe = computed(() => ['ETH', 'ARB', 'BNB', 'BASE'].includes(activeChain.value))
const finalityTag = computed<'finalized' | 'safe'>(() => activeChain.value === 'BASE' ? 'safe' : 'finalized')
const probeChainID = computed(() => pendingLocal.value?.intent?.chainID || '')
const needsFinalityProbeButton = computed(() => (
  hasActiveTracking.value
  && !request.value
  && supportsFinalityProbe.value
  && Boolean(activeTxHash.value)
  && Boolean(probeChainID.value)
  && !liveConn.value
  && !needsReceiptButton.value
  && externalState.value !== 'failed'
))
const frontierItems = computed(() => {
  const fin = externalFinality.value
  if (!fin || request.value) return []
  const items: { key: string; label: string; value: string; tone?: string }[] = []
  if (fin.txBlock !== undefined) items.push({ key: 'tx', label: t('depositStatus.finalityTxBlock'), value: `#${fin.txBlock}` })
  if (fin.frontierBlock !== undefined) items.push({ key: 'frontier', label: t('depositStatus.finalityFrontier', { tag: fin.tag }), value: `#${fin.frontierBlock}` })
  if (fin.latestBlock !== undefined) items.push({ key: 'latest', label: t('depositStatus.finalityLatest'), value: `#${fin.latestBlock}` })
  if (fin.confirmations !== undefined) items.push({ key: 'conf', label: t('depositStatus.finalityConfirmations', { n: fin.confirmations }), value: '', tone: 'muted' })
  if (fin.remainingToFrontier !== undefined) {
    items.push(fin.remainingToFrontier > 0
      ? { key: 'gap', label: t('depositStatus.finalityBlocksGap', { tag: fin.tag, n: fin.remainingToFrontier }), value: '', tone: 'warn' }
      : { key: 'gap', label: t('depositStatus.finalityReached', { tag: fin.tag }), value: '', tone: 'ok' })
  }
  return items
})
const needsReceiptButton = computed(() => (
  props.query.mode === 'tx'
  && !isBTC.value
  && !request.value
  && !activeRequestId.value
  && activeEventIndex.value === undefined
  && Boolean(pendingLocal.value)
  && externalState.value !== 'failed'
))

const etaHeadline = computed(() => {
  const eta = model.value.eta
  if (eta.kind === 'done') return t('depositStatus.etaDone')
  if (eta.kind === 'failed') return t('depositStatus.etaFailed')
  if (eta.kind === 'overdue') return t('depositStatus.etaOverdue')
  if (eta.kind === 'uncertain') return t('depositStatus.etaUncertain')
  if (eta.kind === 'range') {
    if (eta.dueReached) return t('depositStatus.etaDueReached', { height: eta.targetHeight || '?' })
    return formatEtaRange({ minSec: eta.minSec!, maxSec: eta.maxSec! }, zh.value)
  }
  if (eta.dueReached) return t('depositStatus.etaDueReached', { height: eta.targetHeight || '?' })
  if (eta.remainingBlocks !== undefined) return t('depositStatus.etaStageOnly', { blocks: eta.remainingBlocks })
  return t('depositStatus.etaUncertain')
})

const etaSubline = computed(() => {
  const eta = model.value.eta
  if (eta.kind === 'done') return t('depositStatus.etaDoneSub')
  if (eta.kind === 'failed') return t('depositStatus.etaFailedSub')
  if (eta.kind === 'overdue') return t('depositStatus.etaOverdueSub')
  if (eta.kind === 'uncertain') {
    return model.value.overallPhase === 'shelved'
      ? t('depositStatus.etaUncertainShelved')
      : model.value.overallPhase === 'arbitration'
        ? t('depositStatus.etaUncertainArb')
        : (chainSpec.value ? t(chainSpec.value.confirmKey) : '')
  }
  if (eta.targetHeight && currentHeight.value > 0 && eta.remainingBlocks !== undefined && eta.remainingBlocks > 0) {
    return t('depositStatus.etaBlockCountdown', { height: eta.targetHeight, current: currentHeight.value, remaining: eta.remainingBlocks })
  }
  const fin = externalFinality.value
  if (!request.value && fin?.remainingToFrontier !== undefined) {
    return fin.remainingToFrontier > 0
      ? t('depositStatus.finalityBlocksGap', { tag: fin.tag, n: fin.remainingToFrontier })
      : t('depositStatus.finalityReached', { tag: fin.tag })
  }
  if (chainSpec.value && !request.value) return t(chainSpec.value.confirmKey)
  return ''
})

const etaBreakdownItems = computed(() => {
  const b = model.value.eta.breakdown
  const items: { key: string; label: string; value: string }[] = []
  if (b.external) items.push({ key: 'ext', label: t('depositStatus.etaBreakdownExternal'), value: formatEtaRange(b.external, zh.value) })
  if (b.witness) items.push({ key: 'wit', label: t('depositStatus.etaBreakdownWitness'), value: formatEtaRange(b.witness, zh.value) })
  if (b.challenge) items.push({ key: 'chg', label: t('depositStatus.etaBreakdownChallenge'), value: formatEtaRange(b.challenge, zh.value) })
  return items
})

function stepDesc(step: DepositStepItem): string {
  switch (step.id) {
    case 'ext_tx':
      if (step.state === 'done') return `${t('depositStatus.stepDesc.ext_txDone')}${externalFinality.value?.txBlock ? ` (#${externalFinality.value.txBlock})` : (pendingLocal.value?.blockNumber ? ` (#${pendingLocal.value.blockNumber})` : '')}`
      if (step.state === 'failed') return t('depositStatus.stepDesc.ext_txFailed')
      if (step.state === 'active') return t('depositStatus.stepDesc.ext_txActive')
      return t('depositStatus.stepDesc.ext_txIdle')
    case 'ext_finality':
      if (step.state === 'done') {
        const fin = externalFinality.value
        return fin?.reachedFrontier && fin.txBlock !== undefined
          ? t('depositStatus.finalityReached', { tag: fin.tag })
          : t('depositStatus.stepDesc.ext_finalityDone')
      }
      if (step.state === 'active') {
        const fin = externalFinality.value
        if (fin?.remainingToFrontier !== undefined && fin.remainingToFrontier > 0) {
          return `${t('depositStatus.finalityBlocksGap', { tag: fin.tag, n: fin.remainingToFrontier })}${fin.confirmations !== undefined ? ` · ${t('depositStatus.finalityConfirmations', { n: fin.confirmations })}` : ''}`
        }
        return `${t('depositStatus.stepDesc.ext_finalityActive')}${chainSpec.value ? ` · ${t(chainSpec.value.confirmKey)}` : ''}`
      }
      return `${t('depositStatus.stepDesc.ext_finalityPending')}${chainSpec.value ? ` · ${t(chainSpec.value.confirmKey)}` : ''}`
    case 'dex_submit':
      if (step.state === 'done') return t('depositStatus.stepDesc.dex_submitDone')
      if (step.state === 'active') return t('depositStatus.stepDesc.dex_submitActive')
      return t('depositStatus.stepDesc.dex_submitPending')
    case 'witness_vote':
      if (step.state === 'done') return t('depositStatus.stepDesc.witness_done')
      if (step.state === 'failed') return t('depositStatus.stepDesc.witness_failed')
      if (step.state === 'paused') return t('depositStatus.stepDesc.witness_paused', { height: step.targetHeight || '?' })
      if (step.state === 'active') {
        if (model.value.overallPhase === 'witness_selection') return t('depositStatus.stepDesc.witness_selection', { height: step.targetHeight || '?' })
        if (model.value.overallPhase === 'witness_grace') return t('depositStatus.stepDesc.witness_grace', { height: step.targetHeight || '?' })
        if (step.selectedCount) return t('depositStatus.stepDesc.witness_voting', { voted: step.votedCount ?? 0, total: step.selectedCount, height: step.targetHeight || '?' })
        return t('depositStatus.stepDesc.witness_votingPlain', { height: step.targetHeight || '?' })
      }
      return t('depositStatus.stepDesc.witness_pending')
    case 'challenge_window':
      if (step.state === 'done') return t('depositStatus.stepDesc.challenge_done')
      if (step.state === 'failed') return t('depositStatus.stepDesc.challenge_failed')
      if (step.state === 'skipped') return t('depositStatus.stepDesc.challenge_skipped')
      if (step.state === 'paused') {
        return step.targetHeight
          ? t('depositStatus.stepDesc.challenge_arb', { height: step.targetHeight })
          : t('depositStatus.stepDesc.challenge_arbPlain')
      }
      if (step.state === 'active') return t('depositStatus.stepDesc.challenge_active', { height: step.targetHeight || '?' })
      return t('depositStatus.stepDesc.challenge_pending')
    case 'credited':
      if (step.state === 'done') {
        return step.targetHeight
          ? t('depositStatus.stepDesc.credited_done', { height: step.targetHeight })
          : t('depositStatus.stepDesc.credited_donePlain')
      }
      if (step.state === 'failed') return t('depositStatus.stepDesc.credited_failed')
      return t('depositStatus.stepDesc.credited_pending')
  }
}

const recentDeposits = computed(() => {
  const seen = new Set<string>()
  const rows: { key: string; chain: string; label: string; amount?: string; phase: string; href: string }[] = []
  for (const task of bridgeTaskState.tasks) {
    if (task.kind !== 'deposit') continue
    const dedupe = (task.witnessRequestId || task.nativeTxHash || task.id).toLowerCase()
    if (seen.has(dedupe)) continue
    seen.add(dedupe)
    rows.push({
      key: task.id,
      chain: task.chain.toUpperCase(),
      label: task.witnessRequestId || task.nativeTxHash || task.id,
      amount: task.amountText,
      phase: task.phase === 'completed' ? t('depositStatus.phase.credited') : task.phase === 'failed' ? t('depositStatus.phase.rejected') : task.phase === 'ext_pending' ? t('depositStatus.phase.ext_pending') : t('depositStatus.phase.witness_voting'),
      href: bridgeDepositStatusHref({
        requestId: task.witnessRequestId,
        chain: task.chain,
        nativeTxHash: task.nativeTxHash,
        depositEventIndex: task.depositEventIndex,
        nativeVout: task.nativeVout,
        node: props.node,
      }),
    })
  }
  for (const entry of readLocalPendingDeposits()) {
    const rec = entry.record
    const dedupe = (rec.dexRequestID || rec.hash).toLowerCase()
    if (seen.has(dedupe)) continue
    seen.add(dedupe)
    rows.push({
      key: entry.storageKey,
      chain: rec.intent.chain.toUpperCase(),
      label: rec.dexRequestID || rec.hash,
      phase: rec.dexRequestID ? t('depositStatus.phase.witness_voting') : rec.eventIndex !== undefined ? t('depositStatus.phase.awaiting_dex') : t('depositStatus.phase.ext_pending'),
      href: bridgeDepositStatusHref({
        requestId: rec.dexRequestID,
        chain: rec.intent.chain,
        nativeTxHash: rec.hash,
        depositEventIndex: rec.eventIndex,
        node: props.node,
      }),
    })
  }
  return rows.slice(0, 10)
})

const currentShareHref = computed(() => bridgeDepositStatusHref({
  requestId: activeRequestId.value || undefined,
  chain: activeRequestId.value ? undefined : activeChain.value || undefined,
  nativeTxHash: activeRequestId.value ? undefined : activeTxHash.value || undefined,
  depositEventIndex: activeRequestId.value ? undefined : activeEventIndex.value,
  nativeVout: activeRequestId.value ? undefined : activeVout.value,
  node: props.node,
}))

function shortHash(value: string, head = 10, tail = 8): string {
  return value.length > head + tail + 3 ? `${value.slice(0, head)}…${value.slice(-tail)}` : value
}

function stopTimers() {
  if (dexTimer !== undefined) { clearTimeout(dexTimer); dexTimer = undefined }
  if (extTimer !== undefined) { clearTimeout(extTimer); extTimer = undefined }
  abort?.abort()
  abort = undefined
}

function dexWaitBackoffMs(attempt: number): number {
  if (attempt < 6) return 5_000
  if (attempt < 14) return 15_000
  if (attempt < 24) return 45_000
  return 60_000
}

function canPoll(): boolean {
  if (disposed || !props.node || mismatch.value) return false
  if (typeof document !== 'undefined' && document.hidden) return false
  const st = (request.value?.status || '').toUpperCase()
  if (st === 'RECHARGE_FINALIZED' || st === 'RECHARGE_REJECTED' || externalState.value === 'failed') return false
  return Boolean(activeRequestId.value || (activeChain.value && activeTxHash.value && eventLocated.value))
}

function matchesLookup(req: WitnessRequest): boolean {
  if (!req?.request_id) return false
  if (props.query.mode === 'request') return req.request_id === props.query.requestId
  if (props.query.mode === 'tx') {
    if ((req.native_chain || '').trim().toUpperCase() !== props.query.chain) return false
    if ((req.native_tx_hash || '').replace(/^0x/i, '').toLowerCase() !== props.query.txHash.replace(/^0x/i, '').toLowerCase()) return false
    if (props.query.chain === 'BTC' && activeVout.value !== undefined && req.native_vout !== undefined && req.native_vout !== activeVout.value) return false
    if (props.query.chain !== 'BTC' && activeEventIndex.value !== undefined && req.deposit_event_index !== undefined && req.deposit_event_index !== activeEventIndex.value) return false
    return true
  }
  return false
}

async function ensureConfigAndHeight(signal: AbortSignal, forceHeight = false) {
  const node = props.node
  if (!node) return
  const tasks: Promise<unknown>[] = []
  if (configNode !== node) {
    tasks.push(fetchWitnessConfig(node, signal).then(cfg => {
      if (!signal.aborted && props.node === node) {
        witnessConfig.value = cfg
        configNode = node
      }
    }).catch(() => {}))
  }
  if (forceHeight || Date.now() - lastHeightFetchAt.value > 15_000) {
    tasks.push(fetchFrostWithdrawAvailability(node).then(res => {
      if (!signal.aborted && props.node === node) {
        currentHeight.value = Number(res.current_height || 0)
        if (res.estimated_block_seconds && res.estimated_block_seconds > 0) blockSeconds.value = res.estimated_block_seconds
        lastHeightFetchAt.value = Date.now()
      }
    }).catch(() => {}))
  }
  if (tasks.length) await Promise.allSettled(tasks)
}

function scheduleDexPoll(delayMs: number, expectedGen: number) {
  if (dexTimer !== undefined) { clearTimeout(dexTimer); dexTimer = undefined }
  if (expectedGen !== gen || !canPoll()) { pollPaused.value = true; return }
  pollPaused.value = false
  pollIntervalSec.value = Math.max(1, Math.round(delayMs / 1000))
  dexTimer = setTimeout(() => {
    dexTimer = undefined
    void pollOnce(expectedGen, false)
  }, delayMs)
}

async function refreshExternalFinality(expectedGen: number, force = false) {
  if (expectedGen !== gen || disposed || request.value || !liveConn.value || !supportsFinalityProbe.value || !probeChainID.value) return
  if (!force && Date.now() - lastFinalityFetchAt.value < 12_000) return
  try {
    const snap = await externalWalletGateway.deposit.readFinalityProgress(
      liveConn.value,
      activeChain.value,
      probeChainID.value,
      activeTxHash.value,
      pendingLocal.value?.blockNumber ?? externalFinality.value?.txBlock,
    )
    if (expectedGen !== gen || disposed || !snap) return
    externalFinality.value = snap
    lastFinalityFetchAt.value = Date.now()
    if (snap.txBlock !== undefined && pendingLocal.value && pendingLocal.value.blockNumber === undefined) {
      pendingLocal.value = { ...pendingLocal.value, blockNumber: snap.txBlock }
      try {
        const hit = readLocalPendingDeposits({ chain: pendingLocal.value.intent.chain, txHash: pendingLocal.value.hash })[0]
        if (hit) localStorage.setItem(hit.storageKey, JSON.stringify({ ...hit.record, blockNumber: snap.txBlock }))
      } catch {                    }
    }
  } catch {                                                             }
}

async function probeExternalFinalityManually() {
  if (finalityBusy.value || !supportsFinalityProbe.value || !probeChainID.value) return
  finalityBusy.value = true
  error.value = ''
  const expectedGen = gen
  try {
    const conn = liveConn.value || await externalWalletGateway.wallets.connect({ kind: externalWalletKind.value }, externalWalletID.value)
    if (expectedGen !== gen || disposed) return
    liveConn.value = conn
    await refreshExternalFinality(expectedGen, true)
  } catch (cause) {
    if (expectedGen !== gen || disposed) return
    error.value = cause instanceof ExternalWalletConnectionError
      ? t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
      : externalWalletErrorMessage(cause)
  } finally {
    if (expectedGen === gen) finalityBusy.value = false
  }
}

async function pollOnce(expectedGen: number, manual: boolean) {
  if (expectedGen !== gen || disposed || !props.node) return
  if (!hasActiveTracking.value) return
  const controller = new AbortController()
  abort?.abort()
  abort = controller
  if (manual) {
    dexPolls = 0
    dexErrors = 0
    error.value = ''
    mismatch.value = false
    pollPaused.value = false
    loading.value = true
  }
  nowMs.value = Date.now()
  try {
    await Promise.allSettled([
      ensureConfigAndHeight(controller.signal, manual),
      !request.value && liveConn.value ? refreshExternalFinality(expectedGen, manual) : Promise.resolve(),
    ])
    if (expectedGen !== gen || controller.signal.aborted) return

    let lookup: string | { chain: string; nativeTxHash: string; depositEventIndex?: number; nativeVout?: number } | null = null
    if (activeRequestId.value) lookup = activeRequestId.value
    else if (activeChain.value && activeTxHash.value && eventLocated.value) {
      lookup = isBTC.value
        ? { chain: 'BTC', nativeTxHash: activeTxHash.value, nativeVout: activeVout.value }
        : { chain: activeChain.value, nativeTxHash: activeTxHash.value, depositEventIndex: activeEventIndex.value }
    }
    if (!lookup) {
      pollPaused.value = true
      return
    }
    dexPolls++
    const list = await fetchWitnessRequests(props.node, lookup, controller.signal)
    if (expectedGen !== gen || controller.signal.aborted) return
    dexErrors = 0
    error.value = ''
    if (!Array.isArray(list) || list.length > 1 || (list.length === 1 && !matchesLookup(list[0]!))) {
      mismatch.value = true
      pollPaused.value = true
      error.value = t('depositStatus.mismatchError')
      return
    }
    if (list.length === 1) {
      const req = list[0]!
      request.value = req
      externalState.value = 'complete'
      clearLiveDepositSession(req.native_chain, req.native_tx_hash)
      const st = (req.status || '').toUpperCase()
      const taskPhase = st === 'RECHARGE_FINALIZED' ? 'completed' : st === 'RECHARGE_REJECTED' ? 'failed' : 'witnessing'
      if (wallet.address && (!req.receiver_address || req.receiver_address.toLowerCase() === wallet.address.toLowerCase())) {
        upsertBridgeTask({
          id: `dep-${req.native_chain.toUpperCase()}-${req.native_tx_hash}-${req.native_vout ?? req.deposit_event_index ?? 0}`,
          kind: 'deposit',
          chain: req.native_chain.toUpperCase(),
          asset: assetId.value,
          witnessRequestId: req.request_id,
          nativeTxHash: req.native_tx_hash,
          depositEventIndex: req.deposit_event_index,
          nativeVout: req.native_vout,
          phase: taskPhase,
          stageText: req.status,
        }, { expectedOwner: wallet.address, updateOnly: true })
      }
      if (st === 'RECHARGE_FINALIZED' || st === 'RECHARGE_REJECTED') {
        pollPaused.value = true
        return
      }
      scheduleDexPoll(10_000, expectedGen)
      return
    }
    request.value = null
    if (dexPolls >= DEX_WAIT_MAX_POLLS) {
      pollPaused.value = true
      return
    }
    scheduleDexPoll(dexWaitBackoffMs(dexPolls), expectedGen)
  } catch (cause) {
    if (expectedGen !== gen || controller.signal.aborted) return
    dexErrors++
    error.value = cause instanceof Error ? cause.message : String(cause)
    if (dexErrors >= DEX_MAX_ERRORS) {
      pollPaused.value = true
      return
    }
    scheduleDexPoll(dexWaitBackoffMs(dexPolls), expectedGen)
  } finally {
    if (expectedGen === gen) loading.value = false
    if (abort === controller) abort = undefined
  }
}

async function pollExternalReceipt(connection: ExternalWalletConnection, saved: PendingDeposit, expectedGen: number) {
  if (expectedGen !== gen || disposed) return
  try {
    const proof = await externalWalletGateway.deposit.readProof(connection, saved)
    if (expectedGen !== gen || disposed) return
    saved.eventIndex = proof.eventIndex
    if (proof.blockNumber !== undefined) saved.blockNumber = proof.blockNumber
    eventIndexOverride.value = proof.eventIndex
    externalState.value = 'complete'
    receiptBusy.value = false
    try {
      const hit = readLocalPendingDeposits({ chain: saved.intent.chain, txHash: saved.hash })[0]
      if (hit) localStorage.setItem(hit.storageKey, JSON.stringify({ ...hit.record, eventIndex: proof.eventIndex, ...(proof.blockNumber !== undefined ? { blockNumber: proof.blockNumber } : {}) }))
    } catch {                    }
    if (wallet.address) {
      upsertBridgeTask({
        id: `dep-${saved.intent.chain}-${saved.hash}-${proof.eventIndex}`,
        kind: 'deposit',
        chain: saved.intent.chain,
        nativeTxHash: saved.hash,
        depositEventIndex: proof.eventIndex,
        phase: 'ext_pending',
      }, { expectedOwner: wallet.address, updateOnly: true })
    }
    void pollOnce(expectedGen, true)
  } catch (cause) {
    if (expectedGen !== gen || disposed) return
    if (cause instanceof DepositReceiptPendingError || cause instanceof DepositReceiptUnavailableError) {
      extPolls++
      if (extPolls >= EXT_MAX_POLLS) {
        externalState.value = 'timeout'
        receiptBusy.value = false
        return
      }
      const isPending = cause instanceof DepositReceiptPendingError
      externalState.value = isPending ? 'pending' : 'unavailable'
      extTimer = setTimeout(() => {
        extTimer = undefined
        void pollExternalReceipt(connection, saved, expectedGen)
      }, isPending ? 3_000 : 5_000)
      return
    }
    externalState.value = 'failed'
    receiptBusy.value = false
    clearLiveDepositSession(saved.intent.chain, saved.hash)
    error.value = cause instanceof ExternalWalletConnectionError
      ? t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
      : externalWalletErrorMessage(cause)
  }
}

async function readExternalReceiptManually() {
  if (receiptBusy.value || !pendingLocal.value) return
  receiptBusy.value = true
  error.value = ''
  extPolls = 0
  const expectedGen = gen
  try {
    const conn = liveConn.value || await externalWalletGateway.wallets.connect({ kind: externalWalletKind.value }, externalWalletID.value)
    if (expectedGen !== gen || disposed) return
    liveConn.value = conn
    externalState.value = 'checking'
    await pollExternalReceipt(conn, pendingLocal.value, expectedGen)
  } catch (cause) {
    if (expectedGen !== gen || disposed) return
    receiptBusy.value = false
    error.value = cause instanceof ExternalWalletConnectionError
      ? t(`externalWallet.${cause.reason}`, { wallet: cause.walletName })
      : externalWalletErrorMessage(cause)
  }
}

function initForQuery() {
  stopTimers()
  const expectedGen = ++gen
  request.value = null
  pendingLocal.value = null
  liveConn.value = null
  eventIndexOverride.value = undefined
  externalState.value = 'idle'
  externalFinality.value = null
  finalityBusy.value = false
  lastFinalityFetchAt.value = 0
  error.value = ''
  mismatch.value = false
  pollPaused.value = false
  receiptBusy.value = false
  dexPolls = 0
  dexErrors = 0
  extPolls = 0
  nowMs.value = Date.now()

  if (props.query.mode === 'chain') {
    lookupMode.value = 'tx'
    lookupChain.value = props.query.chain
    lookupIdx.value = '0'
    void ensureConfigAndHeight(new AbortController().signal, true)
    return
  }
  if (props.query.mode === 'tx') {
    lookupMode.value = 'tx'
    lookupChain.value = props.query.chain
    lookupTxHash.value = props.query.txHash
    lookupIdx.value = String(props.query.chain === 'BTC' ? (props.query.vout ?? 0) : (props.query.eventIndex ?? 0))
    const localHit = readLocalPendingDeposits({ chain: props.query.chain, txHash: props.query.txHash })[0]
    if (localHit) pendingLocal.value = localHit.record
    const live = getLiveDepositSession(props.query.chain, props.query.txHash)
    if (live) {
      if (!pendingLocal.value && live.pending) pendingLocal.value = live.pending
      liveConn.value = live.connection
    }
    if (props.query.chain !== 'BTC' && activeEventIndex.value === undefined) {
      externalState.value = liveConn.value ? 'checking' : 'pending'
      void ensureConfigAndHeight(new AbortController().signal, true)
      if (liveConn.value && pendingLocal.value) {
        receiptBusy.value = true
        void pollExternalReceipt(liveConn.value, pendingLocal.value, expectedGen)
      }
      return
    }
    externalState.value = 'complete'
    void pollOnce(expectedGen, true)
    return
  }
  if (props.query.mode === 'request') {
    lookupMode.value = 'request'
    lookupRequestId.value = props.query.requestId
    externalState.value = 'complete'
    void pollOnce(expectedGen, true)
    return
  }
  void ensureConfigAndHeight(new AbortController().signal, true)
}

function submitLookup() {
  lookupError.value = ''
  if (lookupMode.value === 'request') {
    const id = lookupRequestId.value.trim()
    if (!id || id.length > 256 || /[\s<>'"]/.test(id)) {
      lookupError.value = t('depositStatus.lookupInvalid')
      return
    }
    navigateTo(bridgeDepositStatusHref({ requestId: id, node: props.node }))
    return
  }
  const hash = lookupTxHash.value.trim()
  if (!/^(?:0x)?[0-9a-fA-F]{64}$/.test(hash)) {
    lookupError.value = t('depositStatus.lookupInvalid')
    return
  }
  const rawIdx = lookupIdx.value.trim() || '0'
  if (!/^(?:0|[1-9]\d*)$/.test(rawIdx)) {
    lookupError.value = t('depositStatus.lookupInvalid')
    return
  }
  const idxNum = Number(rawIdx)
  if (!Number.isSafeInteger(idxNum) || idxNum < 0 || idxNum > 0xffffffff) {
    lookupError.value = t('depositStatus.lookupInvalid')
    return
  }
  navigateTo(bridgeDepositStatusHref({
    chain: lookupChain.value,
    nativeTxHash: hash,
    ...(lookupChain.value === 'BTC' ? { nativeVout: idxNum } : { depositEventIndex: idxNum }),
    node: props.node,
  }))
}

function manualRefresh() {
  if (loading.value) return
  void pollOnce(gen, true)
}

async function copyShareLink() {
  const url = typeof window !== 'undefined' ? `${window.location.origin}${currentShareHref.value}` : currentShareHref.value
  try {
    await navigator.clipboard.writeText(url)
    copied.value = true
    setTimeout(() => { copied.value = false }, 1500)
  } catch {              }
}

async function copyText(val: string) {
  try { await navigator.clipboard.writeText(val) } catch {              }
}

function onVisibilityChange() {
  if (typeof document === 'undefined') return
  if (document.hidden) {
    if (dexTimer !== undefined) { clearTimeout(dexTimer); dexTimer = undefined }
    pollPaused.value = true
  } else if (hasActiveTracking.value && canPoll() && dexTimer === undefined && !loading.value) {
    scheduleDexPoll(1_000, gen)
  }
}

watch(externalWalletKind, kind => { externalWalletID.value = externalWalletGateway.wallets.preferred(kind) }, { immediate: true })
watch(() => [props.query, props.node, baseHttp()] as const, () => {
  if (configNode !== props.node) configNode = ''
  initForQuery()
}, { immediate: true, deep: true })

if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisibilityChange)
clockTimer = setInterval(() => {
  if (!hasActiveTracking.value || ['credited', 'rejected', 'ext_failed'].includes(model.value.overallPhase)) return
  nowMs.value = Date.now()
}, 10_000)

onUnmounted(() => {
  disposed = true
  gen++
  stopTimers()
  if (clockTimer !== undefined) clearInterval(clockTimer)
  if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibilityChange)
})
</script>

<template>
  <section class="deposit-status-page" data-testid="deposit-status-page">
    <header class="ds-toolbar">
      <a href="/bridge" class="ds-back">
        <ArrowLeft :size="15" aria-hidden="true" />
        <span>{{ t('depositStatus.backToBridge') }}</span>
      </a>
      <div class="ds-head-title">
        <h2>{{ t('depositStatus.title') }}</h2>
        <p>{{ t('depositStatus.subtitle') }}</p>
      </div>
      <div class="ds-head-actions">
        <button v-if="hasActiveTracking" type="button" class="ds-btn" :disabled="loading" data-testid="ds-refresh" @click="manualRefresh">
          <RefreshCw :size="14" :class="{ spin: loading }" aria-hidden="true" />
          <span>{{ loading ? t('depositStatus.refreshing') : t('depositStatus.refresh') }}</span>
        </button>
        <button v-if="hasActiveTracking" type="button" class="ds-btn" data-testid="ds-copy-link" @click="copyShareLink">
          <Check v-if="copied" :size="14" aria-hidden="true" />
          <Copy v-else :size="14" aria-hidden="true" />
          <span>{{ copied ? t('depositStatus.copied') : t('depositStatus.copyLink') }}</span>
        </button>
        <a href="/bridge" class="ds-btn ds-btn-primary">{{ t('depositStatus.newDeposit') }}</a>
      </div>
    </header>

    <p v-if="query.mode === 'invalid'" class="ds-alert error" role="alert">{{ t('depositStatus.invalidUrl') }}</p>

    <template v-if="hasActiveTracking">
      <article class="ds-eta-card" :class="'phase-' + model.overallPhase" data-testid="ds-eta-card">
        <div class="ds-eta-top">
          <span class="ds-phase-pill" :class="'phase-' + model.overallPhase">{{ t(`depositStatus.phase.${model.overallPhase}`) }}</span>
          <span v-if="hasActiveTracking && !['credited', 'rejected', 'ext_failed'].includes(model.overallPhase)" class="ds-poll-badge">
            {{ pollPaused ? t('depositStatus.pollingPaused') : t('depositStatus.pollingActive', { sec: pollIntervalSec }) }}
          </span>
        </div>

        <div class="ds-eta-main">
          <div class="ds-eta-copy">
            <span class="ds-eta-label">{{ t('depositStatus.etaHeading') }}</span>
            <strong class="ds-eta-value" data-testid="ds-eta-value">{{ etaHeadline }}</strong>
            <p v-if="etaSubline" class="ds-eta-sub">{{ etaSubline }}</p>
          </div>
          <div v-if="amountDisplay" class="ds-amount-chip">
            <AssetIcon :asset="assetId" :size="24" />
            <div>
              <b>{{ amountDisplay }}</b>
              <small>{{ activeChain }}</small>
            </div>
          </div>
        </div>

        <div class="ds-progress-track" role="progressbar" :aria-valuenow="model.percent" aria-valuemin="0" aria-valuemax="100">
          <span class="ds-progress-fill" :style="{ width: model.percent + '%' }" />
        </div>

        <div v-if="frontierItems.length" class="ds-frontier-row" data-testid="ds-external-frontier">
          <span v-for="item in frontierItems" :key="item.key" class="ds-frontier-chip" :class="item.tone ? 'tone-' + item.tone : ''">
            <span>{{ item.label }}</span>
            <b v-if="item.value">{{ item.value }}</b>
          </span>
        </div>

        <div v-if="etaBreakdownItems.length" class="ds-breakdown" data-testid="ds-eta-breakdown">
          <div v-for="item in etaBreakdownItems" :key="item.key" class="ds-breakdown-chip">
            <span>{{ item.label }}</span>
            <b>{{ item.value }}</b>
          </div>
        </div>

        <p v-if="model.eta.kind !== 'done' && model.eta.kind !== 'failed'" class="ds-disclaimer">
          {{ t('depositStatus.etaDisclaimer', { seconds: model.eta.blockSeconds }) }}
          <span v-if="witnessConfig?.arbitration_timing_profile"> · {{ t('depositStatus.etaProfileNote', { profile: witnessConfig.arbitration_timing_profile }) }}</span>
        </p>
      </article>

      <div v-if="error" class="ds-alert error" role="alert">{{ error }}</div>

      <div v-if="needsReceiptButton" class="ds-receipt-box" data-testid="ds-receipt-box">
        <p>{{ t('depositStatus.needEventIndexNote') }}</p>
        <div class="ds-receipt-actions">
          <ExternalWalletSelector v-model="externalWalletID" :kind="externalWalletKind" :disabled="receiptBusy" />
          <button type="button" class="ds-btn ds-btn-primary" :disabled="receiptBusy" @click="readExternalReceiptManually">
            <RefreshCw v-if="receiptBusy" :size="14" class="spin" aria-hidden="true" />
            <span>{{ receiptBusy ? t('depositStatus.readingReceipt') : t('depositStatus.readReceipt') }}</span>
          </button>
        </div>
      </div>

      <div v-else-if="needsFinalityProbeButton" class="ds-receipt-box is-soft" data-testid="ds-finality-probe">
        <p>{{ t('depositStatus.finalityProbeHint', { tag: finalityTag }) }}</p>
        <div class="ds-receipt-actions">
          <ExternalWalletSelector v-model="externalWalletID" :kind="externalWalletKind" :disabled="finalityBusy" />
          <button type="button" class="ds-btn" :disabled="finalityBusy" @click="probeExternalFinalityManually">
            <RefreshCw v-if="finalityBusy" :size="14" class="spin" aria-hidden="true" />
            <span>{{ t('depositStatus.finalityProbeBtn') }}</span>
          </button>
        </div>
      </div>

      <div class="ds-grid">
        <section class="ds-card">
          <h3>{{ t('depositStatus.title') }}</h3>
          <ol class="ds-timeline" data-testid="ds-timeline">
            <li v-for="step in model.steps" :key="step.id" class="ds-step" :class="'state-' + step.state">
              <div class="ds-step-dot" aria-hidden="true">
                <Check v-if="step.state === 'done'" :size="13" />
                <X v-else-if="step.state === 'failed'" :size="13" />
                <Pause v-else-if="step.state === 'paused'" :size="12" />
                <RefreshCw v-else-if="step.state === 'active'" :size="12" class="spin" />
                <Clock v-else :size="12" />
              </div>
              <div class="ds-step-body">
                <div class="ds-step-head">
                  <strong>{{ t(`depositStatus.step.${step.id}`) }}</strong>
                  <span v-if="step.etaRange && step.state !== 'done' && step.state !== 'failed' && step.state !== 'skipped'" class="ds-step-eta">
                    {{ formatEtaRange(step.etaRange, zh) }}
                  </span>
                </div>
                <p>{{ stepDesc(step) }}</p>
              </div>
            </li>
          </ol>

          <div v-if="activeRequestId" class="ds-footer-links">
            <a :href="detailRouteHref('recharge', activeRequestId, node)" class="ds-btn">
              <ShieldCheck :size="14" aria-hidden="true" />
              <span>{{ t('depositStatus.openEvidence') }}</span>
            </a>
            <button type="button" class="ds-btn" @click="openTxModal(activeRequestId, node)">
              <ExternalLink :size="14" aria-hidden="true" />
              <span>{{ t('depositStatus.openTx') }}</span>
            </button>
          </div>
        </section>

        <section class="ds-card">
          <h3>{{ t('depositStatus.summaryTitle') }}</h3>
          <dl class="ds-meta">
            <div v-if="activeChain"><dt>{{ t('depositStatus.fieldChain') }}</dt><dd>{{ activeChain }}</dd></div>
            <div v-if="amountDisplay"><dt>{{ t('depositStatus.fieldAsset') }}</dt><dd>{{ amountDisplay }}</dd></div>
            <div v-if="request?.vault_id !== undefined || pendingLocal?.intent?.vaultID !== undefined">
              <dt>{{ t('depositStatus.fieldVault') }}</dt>
              <dd>#{{ request?.vault_id ?? pendingLocal?.intent?.vaultID }}</dd>
            </div>
            <div v-if="receiverDisplay">
              <dt>{{ t('depositStatus.fieldReceiver') }}</dt>
              <dd><a :href="detailRouteHref('address', receiverDisplay, node)" class="mono ds-link">{{ shortHash(receiverDisplay) }}</a></dd>
            </div>
            <div v-if="activeTxHash">
              <dt>{{ t('depositStatus.fieldExternalTx') }}</dt>
              <dd class="ds-val-row">
                <code class="mono" :title="activeTxHash">{{ shortHash(activeTxHash) }}</code>
                <button type="button" class="ds-icon-btn" :aria-label="t('bridge.copy')" @click="copyText(activeTxHash)"><Copy :size="12" aria-hidden="true" /></button>
                <a v-if="externalExplorerUrl" :href="externalExplorerUrl" target="_blank" rel="noopener noreferrer" class="ds-link" :title="t('depositStatus.openExternalTx')"><ExternalLink :size="12" aria-hidden="true" /></a>
              </dd>
            </div>
            <div v-if="isBTC && activeVout !== undefined"><dt>{{ t('depositStatus.fieldVout') }}</dt><dd class="mono">{{ activeVout }}</dd></div>
            <div v-if="!isBTC && activeEventIndex !== undefined"><dt>{{ t('depositStatus.fieldEventIndex') }}</dt><dd class="mono">{{ activeEventIndex }}</dd></div>
            <div v-if="activeRequestId">
              <dt>{{ t('depositStatus.fieldRequestId') }}</dt>
              <dd class="ds-val-row">
                <code class="mono" :title="activeRequestId">{{ shortHash(activeRequestId) }}</code>
                <button type="button" class="ds-icon-btn" :aria-label="t('bridge.copy')" @click="copyText(activeRequestId)"><Copy :size="12" aria-hidden="true" /></button>
              </dd>
            </div>
            <div v-if="request?.gross_amount"><dt>{{ t('depositStatus.fieldGross') }}</dt><dd class="mono">{{ formatAssetAmount(request.gross_amount, assetId) }} {{ assetDisplayLabel(assetId) }}</dd></div>
            <div v-if="request?.receiver_net_amount"><dt>{{ t('depositStatus.fieldNet') }}</dt><dd class="mono">{{ formatAssetAmount(request.receiver_net_amount, assetId) }} {{ assetDisplayLabel(assetId) }}</dd></div>
            <div v-if="request?.requester_reward_amount"><dt>{{ t('depositStatus.fieldRequesterReward') }}</dt><dd class="mono">{{ formatAssetAmount(request.requester_reward_amount, assetId) }} {{ assetDisplayLabel(assetId) }}</dd></div>
            <div v-if="request?.witness_reward_amount"><dt>{{ t('depositStatus.fieldWitnessReward') }}</dt><dd class="mono">{{ formatAssetAmount(request.witness_reward_amount, assetId) }} {{ assetDisplayLabel(assetId) }}</dd></div>
          </dl>
        </section>
      </div>
    </template>

    <template v-else>
      <article v-if="query.mode === 'chain'" class="ds-eta-card phase-awaiting_tx" data-testid="ds-chain-eta-preview">
        <div class="ds-eta-main">
          <div class="ds-eta-copy">
            <span class="ds-eta-label">{{ query.chain }} · {{ t('depositStatus.etaHeading') }}</span>
            <strong class="ds-eta-value">{{ etaHeadline }}</strong>
            <p v-if="query.chain === 'BTC'" class="ds-eta-sub">{{ t('depositStatus.btcWaitingHint') }}</p>
            <p v-else-if="etaSubline" class="ds-eta-sub">{{ etaSubline }}</p>
          </div>
        </div>
        <div v-if="etaBreakdownItems.length" class="ds-breakdown">
          <div v-for="item in etaBreakdownItems" :key="item.key" class="ds-breakdown-chip">
            <span>{{ item.label }}</span>
            <b>{{ item.value }}</b>
          </div>
        </div>
      </article>

      <section class="ds-card ds-lookup-card" data-testid="ds-lookup-form">
        <h3>{{ t('depositStatus.lookupTitle') }}</h3>
        <p class="ds-muted">{{ t('depositStatus.lookupDesc') }}</p>
        <div class="ds-mode-tabs">
          <button type="button" :class="{ active: lookupMode === 'request' }" @click="lookupMode = 'request'">{{ t('depositStatus.lookupModeRequest') }}</button>
          <button type="button" :class="{ active: lookupMode === 'tx' }" @click="lookupMode = 'tx'">{{ t('depositStatus.lookupModeTx') }}</button>
        </div>
        <form class="ds-form" @submit.prevent="submitLookup">
          <template v-if="lookupMode === 'request'">
            <input v-model="lookupRequestId" class="ds-input mono" :placeholder="t('depositStatus.lookupRequestPh')" />
          </template>
          <template v-else>
            <div class="ds-form-row">
              <select v-model="lookupChain" class="ds-input ds-chain-select">
                <option v-for="c in SUPPORTED_BRIDGE_CHAINS" :key="c" :value="c">{{ c }}</option>
              </select>
              <input v-model="lookupTxHash" class="ds-input mono" :placeholder="t('depositStatus.lookupTxPh')" />
              <input v-model="lookupIdx" class="ds-input mono ds-idx-input" :placeholder="lookupChain === 'BTC' ? t('depositStatus.lookupVoutLabel') : t('depositStatus.lookupIdxLabel')" :aria-label="lookupChain === 'BTC' ? t('depositStatus.lookupVoutLabel') : t('depositStatus.lookupIdxLabel')" />
            </div>
          </template>
          <p v-if="lookupError" class="ds-alert error" role="alert"><AlertTriangle :size="14" aria-hidden="true" /> {{ lookupError }}</p>
          <button type="submit" class="ds-btn ds-btn-primary ds-submit">
            <Search :size="14" aria-hidden="true" />
            <span>{{ t('depositStatus.lookupSubmit') }}</span>
          </button>
        </form>
      </section>

      <section class="ds-card">
        <h3>{{ t('depositStatus.recentTitle') }}</h3>
        <p v-if="!recentDeposits.length" class="ds-muted">{{ t('depositStatus.recentEmpty') }}</p>
        <ul v-else class="ds-recent-list" data-testid="ds-recent-list">
          <li v-for="item in recentDeposits" :key="item.key">
            <a :href="item.href" class="ds-recent-row">
              <span class="ds-chain-badge">{{ item.chain }}</span>
              <code class="mono">{{ shortHash(item.label) }}</code>
              <span v-if="item.amount" class="ds-recent-amt">{{ item.amount }}</span>
              <span class="ds-recent-phase">{{ item.phase }}</span>
              <ExternalLink :size="13" aria-hidden="true" />
            </a>
          </li>
        </ul>
      </section>
    </template>
  </section>
</template>

<style scoped>
.deposit-status-page { display: grid; gap: 18px; width: 100%; max-width: 960px; margin: 0 auto; color: #e2e8f0; min-width: 0; }
.ds-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 12px 16px; }
.ds-back { display: inline-flex; align-items: center; gap: 6px; color: #94a3b8; text-decoration: none; font-size: 0.84rem; font-weight: 600; }
.ds-back:hover { color: #e2e8f0; }
.ds-head-title { flex: 1 1 220px; min-width: 0; }
.ds-head-title h2 { margin: 0; font-size: 1.25rem; font-weight: 700; color: #f8fafc; }
.ds-head-title p { margin: 2px 0 0; font-size: 0.8rem; color: #64748b; }
.ds-head-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.ds-btn { display: inline-flex; align-items: center; gap: 6px; padding: 8px 13px; border-radius: 9px; border: 1px solid rgba(148,163,184,.24); background: rgba(15,23,42,.7); color: #e2e8f0; font-size: 0.8rem; font-weight: 600; cursor: pointer; text-decoration: none; transition: border-color .15s, background .15s; }
.ds-btn:hover:not(:disabled) { border-color: rgba(129,140,248,.5); background: rgba(30,41,59,.9); }
.ds-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.ds-btn-primary { background: linear-gradient(135deg,#10b981,#34d399); border-color: transparent; color: #052e16; }
.ds-btn-primary:hover:not(:disabled) { opacity: 0.92; background: linear-gradient(135deg,#10b981,#34d399); }
.ds-eta-card { display: grid; gap: 14px; padding: 24px; border-radius: 18px; border: 1px solid rgba(56,189,248,.28); background: linear-gradient(145deg, rgba(15,23,42,.92), rgba(2,6,23,.88)); }
.ds-eta-card.phase-credited { border-color: rgba(16,185,129,.42); }
.ds-eta-card.phase-rejected, .ds-eta-card.phase-ext_failed { border-color: rgba(239,68,68,.42); }
.ds-eta-card.phase-arbitration, .ds-eta-card.phase-shelved { border-color: rgba(245,158,11,.42); }
.ds-eta-top { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.ds-phase-pill { display: inline-flex; padding: 4px 10px; border-radius: 999px; font-size: 0.74rem; font-weight: 700; background: rgba(56,189,248,.14); color: #7dd3fc; border: 1px solid rgba(56,189,248,.32); }
.ds-phase-pill.phase-credited { background: rgba(16,185,129,.16); color: #34d399; border-color: rgba(16,185,129,.4); }
.ds-phase-pill.phase-rejected, .ds-phase-pill.phase-ext_failed { background: rgba(239,68,68,.16); color: #f87171; border-color: rgba(239,68,68,.4); }
.ds-phase-pill.phase-arbitration, .ds-phase-pill.phase-shelved { background: rgba(245,158,11,.16); color: #fbbf24; border-color: rgba(245,158,11,.4); }
.ds-poll-badge { font-size: 0.72rem; color: #94a3b8; }
.ds-eta-main { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 14px; }
.ds-eta-copy { display: grid; gap: 4px; min-width: 0; }
.ds-eta-label { font-size: 0.74rem; font-weight: 600; color: #94a3b8; text-transform: uppercase; letter-spacing: 0.04em; }
.ds-eta-value { font-size: 1.7rem; font-weight: 800; color: #f8fafc; font-variant-numeric: tabular-nums; }
.ds-eta-sub { margin: 0; font-size: 0.84rem; color: #cbd5e1; line-height: 1.5; }
.ds-amount-chip { display: inline-flex; align-items: center; gap: 10px; padding: 10px 14px; border-radius: 12px; background: rgba(30,41,59,.72); border: 1px solid rgba(148,163,184,.18); }
.ds-amount-chip b { display: block; font-size: 0.95rem; color: #f8fafc; font-variant-numeric: tabular-nums; }
.ds-amount-chip small { font-size: 0.72rem; color: #94a3b8; }
.ds-progress-track { height: 6px; border-radius: 999px; background: rgba(148,163,184,.18); overflow: hidden; }
.ds-progress-fill { display: block; height: 100%; border-radius: inherit; background: linear-gradient(90deg,#38bdf8,#10b981); transition: width .35s ease; }
.phase-rejected .ds-progress-fill, .phase-ext_failed .ds-progress-fill { background: #ef4444; }
.phase-arbitration .ds-progress-fill, .phase-shelved .ds-progress-fill { background: #f59e0b; }
.ds-breakdown { display: flex; flex-wrap: wrap; gap: 8px; }
.ds-frontier-row { display: flex; flex-wrap: wrap; gap: 8px; }
.ds-frontier-chip { display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; border-radius: 999px; background: rgba(30,41,59,.72); border: 1px solid rgba(148,163,184,.2); font-size: 0.74rem; color: #cbd5e1; font-variant-numeric: tabular-nums; }
.ds-frontier-chip b { color: #f8fafc; font-family: var(--font-mono, monospace); font-weight: 600; }
.ds-frontier-chip.tone-warn { border-color: rgba(245,158,11,.45); background: rgba(245,158,11,.12); color: #fde68a; }
.ds-frontier-chip.tone-ok { border-color: rgba(16,185,129,.45); background: rgba(16,185,129,.12); color: #6ee7b7; }
.ds-receipt-box.is-soft { border-color: rgba(56,189,248,.28); background: rgba(56,189,248,.06); color: #cbd5e1; }
.ds-breakdown-chip { display: inline-flex; align-items: center; gap: 8px; padding: 6px 11px; border-radius: 8px; background: rgba(15,23,42,.65); border: 1px solid rgba(148,163,184,.16); font-size: 0.76rem; }
.ds-breakdown-chip span { color: #94a3b8; }
.ds-breakdown-chip b { color: #e2e8f0; font-variant-numeric: tabular-nums; }
.ds-disclaimer { margin: 0; font-size: 0.74rem; color: #64748b; }
.ds-alert { display: flex; align-items: center; gap: 8px; margin: 0; padding: 12px 14px; border-radius: 10px; font-size: 0.82rem; }
.ds-alert.error { background: rgba(239,68,68,.1); border: 1px solid rgba(239,68,68,.3); color: #fca5a5; }
.ds-receipt-box { display: grid; gap: 10px; padding: 14px 16px; border-radius: 12px; border: 1px solid rgba(245,158,11,.35); background: rgba(245,158,11,.08); font-size: 0.82rem; color: #fde68a; }
.ds-receipt-box p { margin: 0; line-height: 1.5; }
.ds-receipt-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.ds-grid { display: grid; grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr); gap: 18px; }
.ds-card { display: grid; gap: 14px; align-content: start; padding: 20px 22px; border-radius: 16px; background: rgba(15,23,42,.55); border: 1px solid rgba(255,255,255,.07); min-width: 0; }
.ds-card h3 { margin: 0; font-size: 0.94rem; font-weight: 700; color: #f1f5f9; }
.ds-muted { margin: 0; font-size: 0.82rem; color: #94a3b8; line-height: 1.5; }
.ds-timeline { list-style: none; margin: 0; padding: 0; display: grid; gap: 0; }
.ds-step { display: grid; grid-template-columns: 28px minmax(0, 1fr); gap: 12px; position: relative; padding-bottom: 18px; }
.ds-step:last-child { padding-bottom: 0; }
.ds-step:not(:last-child)::before { content: ''; position: absolute; left: 13px; top: 28px; bottom: 0; width: 2px; background: rgba(148,163,184,.18); }
.ds-step.state-done:not(:last-child)::before { background: rgba(16,185,129,.45); }
.ds-step-dot { width: 28px; height: 28px; border-radius: 50%; display: flex; align-items: center; justify-content: center; background: rgba(30,41,59,.9); border: 1px solid rgba(148,163,184,.3); color: #94a3b8; }
.ds-step.state-done .ds-step-dot { background: rgba(16,185,129,.16); border-color: rgba(16,185,129,.55); color: #34d399; }
.ds-step.state-active .ds-step-dot { background: rgba(56,189,248,.16); border-color: rgba(56,189,248,.65); color: #38bdf8; }
.ds-step.state-paused .ds-step-dot { background: rgba(245,158,11,.16); border-color: rgba(245,158,11,.55); color: #fbbf24; }
.ds-step.state-failed .ds-step-dot { background: rgba(239,68,68,.16); border-color: rgba(239,68,68,.55); color: #f87171; }
.ds-step-body { min-width: 0; padding-top: 2px; }
.ds-step-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; }
.ds-step-head strong { font-size: 0.88rem; color: #f1f5f9; }
.ds-step.state-pending .ds-step-head strong, .ds-step.state-skipped .ds-step-head strong { color: #94a3b8; }
.ds-step-eta { font-size: 0.72rem; font-weight: 600; color: #7dd3fc; background: rgba(56,189,248,.1); padding: 2px 7px; border-radius: 999px; }
.ds-step-body p { margin: 4px 0 0; font-size: 0.78rem; color: #94a3b8; line-height: 1.45; }
.ds-step.state-active .ds-step-body p { color: #cbd5e1; }
.ds-footer-links { display: flex; flex-wrap: wrap; gap: 8px; padding-top: 6px; border-top: 1px solid rgba(148,163,184,.12); }
.ds-meta { display: grid; gap: 10px; margin: 0; }
.ds-meta > div { display: grid; grid-template-columns: 112px minmax(0, 1fr); gap: 8px; align-items: start; font-size: 0.8rem; }
.ds-meta dt { color: #64748b; }
.ds-meta dd { margin: 0; color: #e2e8f0; overflow-wrap: anywhere; }
.ds-val-row { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.ds-icon-btn { border: 0; background: transparent; color: #94a3b8; cursor: pointer; padding: 2px; display: inline-flex; }
.ds-icon-btn:hover { color: #e2e8f0; }
.ds-link { color: #818cf8; text-decoration: none; }
.ds-link:hover { text-decoration: underline; }
.ds-mode-tabs { display: inline-flex; gap: 4px; padding: 3px; border-radius: 10px; background: rgba(0,0,0,.28); width: fit-content; }
.ds-mode-tabs button { border: 0; background: transparent; color: #94a3b8; padding: 7px 12px; border-radius: 7px; font-size: 0.8rem; font-weight: 600; cursor: pointer; }
.ds-mode-tabs button.active { background: rgba(99,102,241,.22); color: #a5b4fc; }
.ds-form { display: grid; gap: 10px; }
.ds-form-row { display: grid; grid-template-columns: 104px minmax(0, 1fr) 120px; gap: 8px; }
.ds-input { width: 100%; box-sizing: border-box; padding: 10px 12px; border-radius: 9px; border: 1px solid rgba(148,163,184,.2); background: rgba(2,6,23,.6); color: #f8fafc; font-size: 0.84rem; outline: none; }
.ds-input:focus { border-color: rgba(99,102,241,.55); }
.ds-submit { justify-self: start; }
.ds-recent-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; }
.ds-recent-row { display: flex; align-items: center; gap: 10px; padding: 10px 12px; border-radius: 10px; border: 1px solid rgba(148,163,184,.14); background: rgba(2,6,23,.4); color: #e2e8f0; text-decoration: none; font-size: 0.8rem; }
.ds-recent-row:hover { border-color: rgba(99,102,241,.4); background: rgba(99,102,241,.08); }
.ds-chain-badge { font-size: 0.7rem; font-weight: 800; padding: 2px 7px; border-radius: 6px; background: rgba(56,189,248,.14); color: #7dd3fc; }
.ds-recent-row code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ds-recent-amt { color: #cbd5e1; font-variant-numeric: tabular-nums; }
.ds-recent-phase { color: #94a3b8; font-size: 0.74rem; white-space: nowrap; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
.spin { animation: spin 1s linear infinite; }
@media (max-width: 768px) {
  .ds-eta-card, .ds-card { padding: 16px; }
  .ds-eta-value { font-size: 1.35rem; }
  .ds-grid { grid-template-columns: 1fr; }
  .ds-meta > div { grid-template-columns: 1fr; gap: 2px; }
  .ds-form-row { grid-template-columns: 1fr; }
}
</style>
