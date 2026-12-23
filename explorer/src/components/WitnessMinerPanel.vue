<script setup lang="ts">
import { ref, watch, onUnmounted, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { sendWalletTransaction, wallet, walletAvailable } from '../walletStore'
import { baseHttp } from '../explorerStore'
import { local20Wallet, local20WalletErrorMessage, registerLocal20Witness } from '../local20Wallet'
import { activeWalletChainHex, getLocal20Network, isLocal20Node } from '../local20Network'
import { pollLocal20WitnessReceipt } from '../local20WitnessRegistration'
import { detailRouteHref } from '../detailRoutes'
import type { WitnessRequest, WitnessInfo, WitnessConfig, RechargeRewardAttribution } from '../types'
import { fetchRechargeRewards, fetchWitnessRequests } from '../api'
import WitnessTaskTable from './WitnessTaskTable.vue'
import RechargeRewardSummary from './RechargeRewardSummary.vue'
import { fmtAmt, toRawAmt } from '../utils'
import { createSubscriptionTimeout, refreshSubscription, subscribe, unsubscribe } from '../useWebSocket'
import { arbitrationBallotRound, canVoteInArbitration, currentArbitrationVotes, witnessDutiesCleared } from '../witnessArbitration'
import {
  emptyWitnessEvidenceDraft,
  evidenceChainSpec,
  validateWitnessPassEvidence,
  type WitnessEvidenceDraft,
  type WitnessEvidenceValidation,
} from '../witnessEvidence'

const { t, locale } = useI18n()

const props = defineProps<{ node: string }>()
let disposed = false
const walletAddress = computed(() => wallet.connected ? wallet.address : '')
const walletNotice = computed(() => {
  if (!walletAddress.value) return 'witnessMiner.connectFirst'
  if (local20Wallet.chainId !== activeWalletChainHex()) return 'witnessMiner.switchLocalNetwork'
  const backend = baseHttp()
  if ((backend && backend !== window.location.origin) || !isLocal20Node(props.node)) {
    return 'witnessMiner.selectLocalNode'
  }
  return ''
})
const readOwner = computed(() => walletNotice.value ? '' : walletAddress.value)
const canSignWitness = computed(() => !!readOwner.value && !!local20Wallet.walletId)
const walletBusy = computed(() => local20Wallet.busy)

const historyRefresh = ref(0)
const manageStake = ref(false)
const loading = ref(false)
const error = ref('')
const statusReady = ref(false)
const requestTimeout = createSubscriptionTimeout(() => {
  loading.value = false
  error.value = t('witnessMiner.loadTimeout')
})
const submitting = ref<Record<string, boolean>>({})
const txResult = ref<Record<string, string>>({})
const evidenceDrafts = ref<Record<string, WitnessEvidenceDraft>>({})
const creditRewards = ref<RechargeRewardAttribution[]>([])
const creditRewardsAfter = ref('')
const rewardCursors = ref([''])
const rewardPage = ref(0)
const creditRewardsLoading = ref(false)
const creditRewardsError = ref('')
let creditRewardsSeq = 0

async function loadCreditRewards(after = '', index = 0) {
  const address = readOwner.value
  const node = props.node
  const seq = ++creditRewardsSeq
  if (!after) { creditRewards.value = []; creditRewardsAfter.value = '' }
  if (!address || !node) return
  creditRewardsLoading.value = true
  creditRewardsError.value = ''
  try {
    const page = await fetchRechargeRewards(node, address, { after, limit: 20 })
    if (seq !== creditRewardsSeq || readOwner.value !== address || props.node !== node) return
    creditRewards.value = page.items
    rewardPage.value = index
    rewardCursors.value[index] = after
    rewardCursors.value = rewardCursors.value.slice(0, index + 1)
    creditRewardsAfter.value = page.next_after || ''
  } catch (cause) {
    if (seq === creditRewardsSeq) creditRewardsError.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    if (seq === creditRewardsSeq) creditRewardsLoading.value = false
  }
}

                        
const myWitnessInfo = ref<WitnessInfo | null>(null)
const witnessConfig = ref<WitnessConfig | null>(null)
const minimumStakeAmount = computed(() => {
  const raw = witnessConfig.value?.min_stake_amount
  return typeof raw === 'string' && /^[1-9]\d{0,77}$/.test(raw) ? raw : ''
})
const additionalStakePlaceholder = computed(() => minimumStakeAmount.value
  ? t('witnessMiner.minStakeAmount', { amount: formatFBAmount(minimumStakeAmount.value) })
  : t('witnessMiner.stakeAmount'))
const currentHeight = ref<number>(0)
const stakeAmount = ref('32')
const additionalStakeAmount = ref('')
const stakeSubmitting = ref(false)
const stakeResult = ref('')
const localStakePhase = ref<'' | 'stakePreparing' | 'stakeSigning' | 'stakeSending' | 'stakeAdmitted' | 'stakeUnconfirmed' | 'stakeConfirmed' | 'stakeFailed'>('')
const localStakeError = ref('')
const localStakeTxID = ref('')
const localStakeExpiry = ref(0n)
let localStakeController: AbortController | undefined

const canRegisterWitness = computed(() => {
  const pending = localStakePhase.value === 'stakeAdmitted' || localStakePhase.value === 'stakeUnconfirmed'
  const height = Number.isSafeInteger(currentHeight.value) ? BigInt(currentHeight.value) : 0n
  return !!readOwner.value && statusReady.value && !myWitnessInfo.value && !!local20Wallet.walletId &&
    !local20Wallet.busy && localStakePhase.value !== 'stakeConfirmed' &&
    !(pending && height < localStakeExpiry.value)
})

const isUnstaking = computed(() => {
  if (!myWitnessInfo.value) return false
  return String(myWitnessInfo.value.status || '').toUpperCase().includes('UNSTAKING')
})

const availableStake = computed(() => {
  const stake = myWitnessInfo.value?.stake_amount, reserved = myWitnessInfo.value?.reserved_stake_amount
  if (stake == null || reserved == null || !/^\d+$/.test(stake) || !/^\d+$/.test(reserved)) return null
  return BigInt(stake) > BigInt(reserved) ? BigInt(stake) - BigInt(reserved) : 0n
})

const isRegistered = computed(() => {
  if (!myWitnessInfo.value) return false
  const s = String(myWitnessInfo.value.status || '').toUpperCase()
  return s.includes('ACTIVE') || s.includes('UNSTAKING')
})

const statusLabel = computed(() => {
  if (!myWitnessInfo.value) return ''
  return String(myWitnessInfo.value.status || '').replace('WITNESS_', '').replace(/_/g, ' ')
})

                                                                                           
const unlockHeight = computed(() => {
  const info = myWitnessInfo.value
  const lock = witnessConfig.value?.unstake_lock_blocks
  if (!info || !isUnstaking.value || !lock) return 0
  return Number(info.unstake_height || 0) + Number(lock)
})

const remainingBlocks = computed(() => {
  if (!unlockHeight.value || !currentHeight.value) return null
  return Math.max(0, unlockHeight.value - currentHeight.value)
})

                                                               
const remainingHuman = computed(() => {
  if (remainingBlocks.value == null) return ''
  const secs = remainingBlocks.value * 3
  if (secs <= 0) return witnessDutiesCleared(myWitnessInfo.value) ? t('witnessMiner.claimable') : t('witnessMiner.waitForCases')
  if (secs < 60) return t('witnessMiner.etaSeconds', { n: secs })
  if (secs < 3600) return t('witnessMiner.etaMinutes', { n: Math.ceil(secs / 60) })
  if (secs < 86400) return t('witnessMiner.etaHours', { n: (secs / 3600).toFixed(1) })
  return t('witnessMiner.etaDays', { n: (secs / 86400).toFixed(1) })
})

const canClaimStake = computed(() => isUnstaking.value && remainingBlocks.value === 0 && witnessDutiesCleared(myWitnessInfo.value))

function onPush(data: any) {
  const owner = readOwner.value
  if (!data || !owner || !props.node) return
  if (data.address !== owner || data.node !== props.node ||
      !Array.isArray(data.witnesses) || !Array.isArray(data.my_requests)) return
  if (Array.isArray(data.witnesses)) {
    myWitnessInfo.value = data.witnesses.find((w: WitnessInfo) => w.address === owner) || null
    statusReady.value = true
  }
  if (data.witness_config) witnessConfig.value = data.witness_config as WitnessConfig
  if (typeof data.current_height === 'number') currentHeight.value = data.current_height
  requestTimeout.clear()
  loading.value = false
  error.value = ''
}

function loadAll(forceRefresh = false) {
  if (!readOwner.value || !props.node) return
  loading.value = true
  error.value = ''
  requestTimeout.restart()
  const send = forceRefresh ? refreshSubscription : subscribe
  send('witness_my', { node: props.node, address: readOwner.value, summary_only: '1' }, onPush)
  if (forceRefresh) historyRefresh.value++
  void loadCreditRewards()
}

watch([readOwner, () => props.node, baseHttp], () => {
  requestTimeout.clear()
  loading.value = false
  error.value = ''
  statusReady.value = false
  myWitnessInfo.value = null
  witnessConfig.value = null
  currentHeight.value = 0
  stakeResult.value = ''
  additionalStakeAmount.value = ''
  stakeSubmitting.value = false
  submitting.value = {}
  txResult.value = {}
  evidenceDrafts.value = {}
  creditRewards.value = []
  creditRewardsAfter.value = ''
  rewardCursors.value = ['']
  rewardPage.value = 0
  creditRewardsLoading.value = false
  creditRewardsError.value = ''
  creditRewardsSeq++
  if (!readOwner.value || !props.node) unsubscribe('witness_my', onPush)
  else loadAll()
}, { immediate: true })
watch([readOwner, () => props.node, baseHttp, () => local20Wallet.walletId], () => {
  localStakeController?.abort()
  localStakeController = undefined
  localStakePhase.value = ''
  localStakeError.value = ''
  localStakeTxID.value = ''
  localStakeExpiry.value = 0n
  stakeSubmitting.value = false
  stakeResult.value = ''
}, { flush: 'sync' })
onUnmounted(() => {
  disposed = true
  requestTimeout.clear()
  localStakeController?.abort()
  creditRewardsSeq++
  unsubscribe('witness_my', onPush)
})

function formatFBAmount(v: string) {
  return `${fmtAmt(v, 8)} FB`
}

function txIdSuffix(txId?: string) {
  return txId ? t('witnessMiner.withTxId', { id: txId }) : ''
}

function rawStakeAmount(value: string) {
  const display = value.trim()
                                                                          
  if (display.length > 88 || (display.split('.')[1]?.length ?? 0) > 8) throw new Error()
  const raw = toRawAmt(display, 8)
  if (BigInt(raw) <= 0n) throw new Error()
  return raw
}

async function stakeFromLocal20Wallet() {
  if (!canRegisterWitness.value || stakeSubmitting.value) return
  let raw: string
  try {
    raw = rawStakeAmount(stakeAmount.value)
  } catch {
    localStakePhase.value = 'stakeFailed'
    localStakeError.value = t('witnessMiner.invalidStake')
    localStakeTxID.value = ''
    return
  }

  const node = props.node
  const address = readOwner.value
  const controller = new AbortController()
  localStakeController = controller
  stakeSubmitting.value = true
  localStakePhase.value = 'stakePreparing'
  localStakeError.value = ''
  localStakeTxID.value = ''
  try {
    const { txID, validUntilHeight } = await registerLocal20Witness(node, address, raw, {
      signal: controller.signal,
      onSigning: () => { localStakePhase.value = 'stakeSigning' },
      onSubmitting: () => { localStakePhase.value = 'stakeSending' },
    })
    controller.signal.throwIfAborted()
    localStakeExpiry.value = validUntilHeight
    localStakeTxID.value = txID
    localStakePhase.value = 'stakeAdmitted'
    const receipt = await pollLocal20WitnessReceipt(node, txID, controller.signal)
    controller.signal.throwIfAborted()
    if (!receipt) {
      localStakePhase.value = 'stakeUnconfirmed'
      return
    }
    if (receipt.status !== 'SUCCEED') throw new Error(receipt.error || t('witnessMiner.stakeFailed'))
    localStakePhase.value = 'stakeConfirmed'
    loadAll(true)
  } catch (cause) {
    if (controller.signal.aborted) return
    localStakePhase.value = 'stakeFailed'
    localStakeError.value = local20WalletErrorMessage(cause, locale.value !== 'zh')
  } finally {
    if (localStakeController === controller) {
      localStakeController = undefined
      stakeSubmitting.value = false
    }
  }
}

async function stake() {
  return stakeFromLocal20Wallet()
}

async function addStake(value: string) {
  let raw: string
  try {
    raw = rawStakeAmount(value)
  } catch {
    return alert(t('witnessMiner.invalidStake'))
  }
  const minimum = minimumStakeAmount.value
  if (minimum && BigInt(raw) < BigInt(minimum)) {
    stakeResult.value = t('witnessMiner.errorPrefix') + t('witnessMiner.minStakeAmount', { amount: formatFBAmount(minimum) })
    return
  }
  return sendStakeOperation({ type: 'witness_stake', op: 'ADD', amount: raw })
}

async function unstake() {
  if (!isRegistered.value || isUnstaking.value) return
  return sendStakeOperation({
    type: 'witness_stake',
    op: 'REMOVE',
    amount: myWitnessInfo.value?.stake_amount || '0',
  })
}

async function claimStake() {
  if (!canClaimStake.value) return alert(t('witnessMiner.lockNotExpired'))
  return sendStakeOperation({ type: 'witness_claim_stake' })
}

function signingAllowed() {
  if (!walletAvailable()) {
    alert(t('witnessMiner.walletNotConnected'))
    return false
  }
  return canSignWitness.value && !walletBusy.value
}

async function sendStakeOperation(payload: { type: string; [key: string]: unknown }) {
  if (stakeSubmitting.value || !signingAllowed()) return
  const owner = readOwner.value
  const node = props.node
  const backend = baseHttp()
  const controller = new AbortController()
  localStakeController = controller
  const current = () => !disposed && !controller.signal.aborted && readOwner.value === owner && props.node === node && baseHttp() === backend
  stakeSubmitting.value = true
  stakeResult.value = ''
  try {
    const res = await sendWalletTransaction(node, payload)
    if (!current()) return
    const txID = res?.txId || res?.tx_id
    stakeResult.value = t('witnessMiner.stakeAdmitted') + txIdSuffix(txID)
    const receipt = txID ? await pollLocal20WitnessReceipt(node, txID, controller.signal) : null
    if (!current()) return
    if (!receipt) {
      stakeResult.value = t('witnessMiner.stakeUnconfirmed') + txIdSuffix(txID)
    } else if (receipt.status === 'FAILED') {
      stakeResult.value = t('witnessMiner.errorPrefix') + (receipt.error || t('witnessMiner.stakeFailed')) + txIdSuffix(txID)
    } else {
      stakeResult.value = t('witnessMiner.stakeOperationConfirmed') + txIdSuffix(txID)
      loadAll(true)
    }
  } catch (cause) {
    if (current()) stakeResult.value = t('witnessMiner.errorPrefix') + (cause instanceof Error ? cause.message : String(cause))
  } finally {
    if (current()) stakeSubmitting.value = false
    if (localStakeController === controller) localStakeController = undefined
  }
}


function isArbitrationStage(req: WitnessRequest) {
  const s = String(req.status || '').toUpperCase()
  return s.includes('CHALLENGED') || s.includes('ARBITRATION')
}

function hasVoted(req: WitnessRequest) {
  const addr = readOwner.value.toLowerCase()
  if (!addr) return false
  const list = isArbitrationStage(req) ? currentArbitrationVotes(req) : req.votes?.filter(v => v.round === req.round)
  return !!list?.some(v => v.witness_address?.toLowerCase() === addr)
}

function includesAddress(list?: string[]) {
  const addr = readOwner.value.toLowerCase()
  return !!addr && !!list?.some(item => item.toLowerCase() === addr)
}

function isActionable(req: WitnessRequest) {
  const status = String(req.status || '').toUpperCase()
  if (isArbitrationStage(req)) {
    return canVoteInArbitration(req, readOwner.value, currentHeight.value)
  }
  const deadline = req.vote_accept_until_height || req.deadline_height || 0
  return ['RECHARGE_PENDING', 'RECHARGE_VOTING', 'RECHARGE_CONSENSUS_PASS', 'RECHARGE_CONSENSUS_FAIL'].includes(status) &&
    currentHeight.value > 0 && deadline >= currentHeight.value && includesAddress(req.selected_witnesses) && !hasVoted(req)
}

function evidenceDraft(rid: string): WitnessEvidenceDraft {
  return evidenceDrafts.value[rid] ?? emptyWitnessEvidenceDraft()
}

function updateEvidence(rid: string, field: keyof WitnessEvidenceDraft, value: string) {
  evidenceDrafts.value[rid] = { ...evidenceDraft(rid), [field]: value }
  if (txResult.value[rid]) txResult.value[rid] = ''
}

function evidenceHashFormat(prefixed: boolean) {
  return t(prefixed ? 'witnessMiner.evidenceFormatPrefixed' : 'witnessMiner.evidenceFormatRaw')
}

const evidenceContext = computed(() => { const net = getLocal20Network(); return net ? { chainId: net.chainId, height: currentHeight.value } : undefined })

function chainEvidenceSpec(chain?: string) {
  return evidenceChainSpec(chain, evidenceContext.value)
}

function evidenceValidation(req: WitnessRequest) {
  return validateWitnessPassEvidence(req.native_chain, evidenceDraft(req.request_id || ''), evidenceContext.value)
}

function evidenceErrorText(result: WitnessEvidenceValidation, rawChain?: string) {
  const chain = (result.chain || rawChain || '—').toUpperCase()
  const spec = chainEvidenceSpec(result.chain || rawChain)
  const format = spec ? evidenceHashFormat(spec.hashPrefixed) : ''
  switch (result.errorCode) {
    case 'unsupported_chain': return t('witnessMiner.evidenceErrUnsupported', { chain })
    case 'missing_fields': return t('witnessMiner.evidenceErrMissing')
    case 'invalid_recharge_height': return t('witnessMiner.evidenceErrRechargeHeight')
    case 'invalid_reference_height': return t('witnessMiner.evidenceErrReferenceHeight')
    case 'reference_before_recharge': return t('witnessMiner.evidenceErrOrder')
    case 'depth_insufficient': return t('witnessMiner.evidenceErrDepth', { depth: result.depth?.toString() ?? '0', chain, k: result.minDepthK })
    case 'invalid_recharge_hash': return t('witnessMiner.evidenceErrRechargeHash', { chain, format })
    case 'invalid_reference_hash': return t('witnessMiner.evidenceErrReferenceHash', { chain, format })
    default: return t('witnessMiner.evidenceErrMissing')
  }
}

async function vote(req: WitnessRequest, voteType: 'PASS' | 'FAIL') {
  if (!isActionable(req) || !signingAllowed()) return
  const rid = req.request_id || ''
  const origArb = isArbitrationStage(req)
  let passEvidence: WitnessEvidenceDraft | undefined
  if (voteType === 'PASS' && !origArb) {
    const checked = validateWitnessPassEvidence(req.native_chain, evidenceDraft(rid), evidenceContext.value)
    if (!checked.ok) {
      txResult.value[rid] = t('witnessMiner.errorPrefix') + evidenceErrorText(checked, req.native_chain)
      return
    }
    passEvidence = checked.normalized
  }
  const owner = readOwner.value
  const node = props.node
  const backend = baseHttp()
  const current = () => !disposed && readOwner.value === owner && props.node === node && baseHttp() === backend
  if (submitting.value[rid + 'PASS'] || submitting.value[rid + 'FAIL']) return
  submitting.value[rid + voteType] = true
  txResult.value[rid] = ''
  try {
    const fresh = (await fetchWitnessRequests(node, rid)).find(r => r.request_id === rid)
    if (!current()) return
    if (!fresh || !isActionable(fresh) || isArbitrationStage(fresh) !== origArb || (origArb ? arbitrationBallotRound(fresh) !== arbitrationBallotRound(req) : fresh.round !== req.round)) {
      throw new Error(locale.value === 'zh' ? '任务或轮次已变化，请重新打开详情后投票。' : 'Case or ballot changed. Reopen details before voting.')
    }
    req = fresh
    const isArb = isArbitrationStage(req)
    if (voteType === 'PASS' && !isArb) {
      const rechecked = validateWitnessPassEvidence(req.native_chain, evidenceDraft(rid), evidenceContext.value)
      if (!rechecked.ok) throw new Error(evidenceErrorText(rechecked, req.native_chain))
      passEvidence = rechecked.normalized
    }
    if (!signingAllowed()) return
    const ballotRound = isArb ? arbitrationBallotRound(req) : ''
    if (isArb && !ballotRound) throw new Error(t('witnessMiner.missingBallotRound'))
    if (isArb && !req.challenge_id) throw new Error(t('witnessMiner.missingChallengeId'))
    const payload = isArb
      ? { type: 'arbitration_vote', challengeId: req.challenge_id, requestId: rid, ballotRound, vote: voteType }
      : voteType === 'PASS' && passEvidence
        ? { type: 'witness_vote', requestId: rid, round: req.round || 0, vote: 'PASS', ...passEvidence }
        : { type: 'witness_vote', requestId: rid, round: req.round || 0, vote: voteType }
    const res = await sendWalletTransaction(node, payload)
    if (!current()) return
    if (voteType === 'PASS' && !isArb) delete evidenceDrafts.value[rid]
    txResult.value[rid] = (isArb ? t('witnessMiner.arbVoteBroadcast') : t('witnessMiner.voteBroadcast')) + txIdSuffix(res?.txId)
    setTimeout(() => { if (current()) loadAll(true) }, 2000)
  } catch (cause) {
    if (current()) txResult.value[rid] = t('witnessMiner.errorPrefix') + (cause instanceof Error ? cause.message : String(cause))
  } finally {
    if (current()) submitting.value[rid + voteType] = false
  }
}
</script>

<template>
  <div class="miner-panel">
    <header class="mp-header">
      <div class="mp-title-group">
        <div class="icon-orb amber">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2L2 7l10 5 10-5-10-5z"/><path d="M2 17l10 5 10-5"/><path d="M2 12l10 5 10-5"/></svg>
        </div>
        <div>
          <h3 class="mp-title">{{ locale === 'zh' ? '见证挖矿' : t('witnessMiner.title') }}</h3>
          <p class="mp-sub mono" :title="readOwner">{{ readOwner ? `${readOwner.slice(0,10)}…${readOwner.slice(-8)}` : t('witnessMiner.subtitle') }} · #{{ currentHeight || '—' }}</p>
        </div>
      </div>
      <button class="glass-btn" @click="loadAll(true)" :disabled="loading || !!walletNotice">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" :class="{ spin: loading }"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M3 21v-5h5"/></svg>
        {{ t('witnessMiner.refresh') }}
      </button>
    </header>

                      
    <div v-if="walletNotice" class="notice amber">
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>
      {{ t(walletNotice) }}
    </div>

    <div v-else-if="error" class="notice red">{{ error }}</div>
    <div v-else-if="!statusReady" class="notice" role="status">{{ t('witnessMiner.loadingStatus') }}</div>

                                         
    <template v-else>
                                             
      <div v-if="isRegistered || myWitnessInfo" class="stake-card registered">
        <div class="stake-header">
          <span class="stake-label">{{ t('witnessMiner.status') }}</span>
          <span :class="['status-pill', statusLabel.toLowerCase().includes('active') ? 'active' : 'unstaking']">{{ statusLabel }}</span>
          <button class="glass-btn manage" :aria-expanded="manageStake" @click="manageStake = !manageStake">{{ locale === 'zh' ? '管理质押' : 'Manage stake' }}</button>
        </div>
        <div class="stake-stats">
          <div class="info-item"><span class="lbl">{{ t('witnessMiner.stakeAmount') }}</span><span class="amber-val">{{ formatFBAmount(myWitnessInfo?.stake_amount || '0') }}</span></div>
          <div class="info-item"><span class="lbl">{{ t('witnessMiner.activeCases') }}</span><span class="mono">{{ myWitnessInfo?.active_case_count ?? '--' }}</span></div>
          <div class="info-item"><span class="lbl">{{ t('witnessMiner.reservedStake') }}</span><span class="amber-val">{{ myWitnessInfo?.reserved_stake_amount == null ? '--' : formatFBAmount(myWitnessInfo.reserved_stake_amount || '0') }}</span></div>
          <div class="info-item"><span class="lbl">{{ t('witnessMiner.witnessCount') }}</span><span class="mono">{{ myWitnessInfo?.total_witness_count || 0 }}</span></div>
          <div class="info-item"><span class="lbl">{{ locale === 'zh' ? '可用质押' : 'Available stake' }}</span><span class="amber-val">{{ availableStake == null ? '—' : formatFBAmount(availableStake.toString()) }}</span></div>
          <div v-if="Number(myWitnessInfo?.slashed_count || 0) > 0" class="info-item slash-warn">
            <span class="lbl">{{ t('witnessMiner.slashedLabel') }}</span><span>{{ t('witnessMiner.slashedDetail', { count: myWitnessInfo?.slashed_count }) }}</span>
          </div>
        </div>

        <div v-if="availableStake != null && availableStake < 1000000000n && !isUnstaking" class="capacity-note">{{ locale === 'zh' ? '可用质押不足 10 FB，可能无法接收新的见证分配。' : 'Available stake is below 10 FB; new assignments may be unavailable.' }}</div>
        <div v-show="manageStake || isUnstaking">
                                                                
        <div v-if="isUnstaking" class="unstake-progress" :class="{ ready: canClaimStake }">
          <div class="up-row">
            <span class="up-label">{{ canClaimStake ? t('witnessMiner.claimableNow') : t('witnessMiner.lockActive') }}</span>
            <span class="up-eta">{{ remainingHuman }}</span>
          </div>
          <div class="up-row sub">
            <span>{{ t('witnessMiner.currentHeight') }} <span class="mono">{{ currentHeight || '—' }}</span></span>
            <span>{{ t('witnessMiner.unlockHeight') }} <span class="mono">{{ unlockHeight || '—' }}</span></span>
            <span v-if="remainingBlocks != null">{{ t('witnessMiner.remainingBlocks', { n: remainingBlocks }) }}</span>
          </div>
        </div>

        <p class="stake-desc">{{ t('witnessMiner.autoRewards') }}</p>
        <p v-if="isUnstaking && !witnessDutiesCleared(myWitnessInfo)" class="stake-desc">{{ t('witnessMiner.waitForCases') }}</p>
        <div v-if="canSignWitness && !isUnstaking" class="stake-form">
          <input v-model="additionalStakeAmount" type="text" inputmode="decimal" class="stake-input"
            :aria-label="t('witnessMiner.stakeAmount')" :placeholder="additionalStakePlaceholder"
            :disabled="stakeSubmitting || walletBusy" />
          <button class="vote-btn pass" type="button" @click="addStake(additionalStakeAmount)"
            :disabled="stakeSubmitting || walletBusy || !additionalStakeAmount.trim()">{{ t('witnessMiner.addStake') }}</button>
        </div>
        <div v-if="canSignWitness" class="stake-actions">
          <button v-if="isRegistered && !isUnstaking" class="vote-btn fail" @click="unstake" :disabled="stakeSubmitting || walletBusy">{{ t('witnessMiner.unstake') }}</button>
          <button v-if="isUnstaking" class="vote-btn pass" @click="claimStake" :disabled="stakeSubmitting || walletBusy || !canClaimStake">{{ t('witnessMiner.claimStake') }}</button>
        </div>
        <div v-if="stakeResult" class="tx-result" :class="{ error: stakeResult.startsWith(t('witnessMiner.errorPrefix')) }">{{ stakeResult }}</div>
        </div>
      </div>

                                             
      <div v-else class="stake-card">
        <div class="stake-header">
          <span class="stake-label">{{ t('witnessMiner.registerTitle') }}</span>
        </div>
        <p class="stake-desc">{{ t('witnessMiner.notRegistered') }}</p>
        <p class="stake-desc">{{ t('witnessMiner.registerDesc') }}</p>
        <div class="stake-form">
          <input v-model="stakeAmount" type="text" inputmode="decimal" class="stake-input" :placeholder="t('witnessMiner.amountPlaceholder')" :disabled="!canRegisterWitness || stakeSubmitting" />
          <button class="vote-btn pass" type="button" @click="stake" :disabled="!canRegisterWitness || stakeSubmitting"
            aria-describedby="witness-stake-signing-note">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="20 6 9 17 4 12"/></svg>
            {{ t('witnessMiner.stakeRegister') }}
          </button>
        </div>
        <p id="witness-stake-signing-note" class="stake-desc stake-signing-note">{{ t('witnessMiner.localRegisterNote') }}</p>
        <div v-if="stakeResult" class="tx-result" :class="{ error: stakeResult.startsWith(t('witnessMiner.errorPrefix')) }">{{ stakeResult }}</div>
      </div>

    </template>
    <div v-if="readOwner && localStakePhase" class="tx-result" role="status" :class="{ error: localStakePhase === 'stakeFailed' }">
      {{ localStakeError || t(`witnessMiner.${localStakePhase}`) }}
      <a v-if="localStakeTxID" class="stake-tx-link" :href="detailRouteHref('tx', localStakeTxID, props.node)">{{ t('witnessMiner.viewStakeTransaction') }}</a>
    </div>
    <WitnessTaskTable v-if="readOwner" :node="props.node" :owner="readOwner" :height="currentHeight" :refresh="historyRefresh">
      <template #vote="{ request }">
        <template v-if="canSignWitness && isActionable(request)">
          <p v-if="isArbitrationStage(request)" class="arb-hint">{{ t('witnessMiner.arbHint') }} {{ t('witnessMiner.arbHintPassDetail') }} / {{ t('witnessMiner.arbHintFailDetail') }}</p>
          <section v-else class="evidence-box" :aria-label="t('witnessMiner.evidenceTitle')">
            <div class="evidence-head">
              <span class="evidence-title">{{ t('witnessMiner.evidenceTitle') }}</span>
              <span v-if="chainEvidenceSpec(request.native_chain)" class="evidence-badge mono">
                {{ t('witnessMiner.evidenceBadge', { chain: chainEvidenceSpec(request.native_chain)!.chain.toUpperCase(), k: chainEvidenceSpec(request.native_chain)!.minDepthK }) }}
              </span>
            </div>
            <p v-if="!chainEvidenceSpec(request.native_chain)" class="evidence-unsupported" role="alert">
              {{ t('witnessMiner.evidenceUnsupported', { chain: (request.native_chain || '—').toUpperCase() }) }}
            </p>
            <template v-else>
              <p class="evidence-rule">
                {{ t('witnessMiner.evidenceRuleSummary', { k: chainEvidenceSpec(request.native_chain)!.minDepthK, format: evidenceHashFormat(chainEvidenceSpec(request.native_chain)!.hashPrefixed) }) }}
                {{ t(`witnessMiner.evidenceRefHint_${chainEvidenceSpec(request.native_chain)!.referenceHintKey}`) }}
              </p>
              <div class="evidence-grid">
                <label class="evidence-field">
                  <span class="lbl">{{ t('witnessMiner.evidenceRechargeHeight') }}</span>
                  <input type="text" inputmode="numeric" autocomplete="off" spellcheck="false" class="stake-input evidence-input"
                    data-evidence-field="rechargeBlockHeight"
                    :placeholder="t('witnessMiner.evidenceHeightPlaceholder')"
                    :value="evidenceDraft(request.request_id).rechargeBlockHeight"
                    :disabled="walletBusy || submitting[request.request_id + 'PASS'] || submitting[request.request_id + 'FAIL']"
                    @input="updateEvidence(request.request_id, 'rechargeBlockHeight', ($event.target as HTMLInputElement).value)" />
                </label>
                <label class="evidence-field">
                  <span class="lbl">{{ t('witnessMiner.evidenceRechargeHash') }}</span>
                  <input type="text" autocomplete="off" spellcheck="false" class="stake-input evidence-input mono"
                    data-evidence-field="rechargeBlockHash"
                    :placeholder="evidenceHashFormat(chainEvidenceSpec(request.native_chain)!.hashPrefixed)"
                    :value="evidenceDraft(request.request_id).rechargeBlockHash"
                    :disabled="walletBusy || submitting[request.request_id + 'PASS'] || submitting[request.request_id + 'FAIL']"
                    @input="updateEvidence(request.request_id, 'rechargeBlockHash', ($event.target as HTMLInputElement).value)" />
                </label>
                <label class="evidence-field">
                  <span class="lbl">{{ t('witnessMiner.evidenceReferenceHeight') }}</span>
                  <input type="text" inputmode="numeric" autocomplete="off" spellcheck="false" class="stake-input evidence-input"
                    data-evidence-field="referenceBlockHeight"
                    :placeholder="t('witnessMiner.evidenceHeightPlaceholder')"
                    :value="evidenceDraft(request.request_id).referenceBlockHeight"
                    :disabled="walletBusy || submitting[request.request_id + 'PASS'] || submitting[request.request_id + 'FAIL']"
                    @input="updateEvidence(request.request_id, 'referenceBlockHeight', ($event.target as HTMLInputElement).value)" />
                </label>
                <label class="evidence-field">
                  <span class="lbl">{{ t('witnessMiner.evidenceReferenceHash') }}</span>
                  <input type="text" autocomplete="off" spellcheck="false" class="stake-input evidence-input mono"
                    data-evidence-field="referenceBlockHash"
                    :placeholder="evidenceHashFormat(chainEvidenceSpec(request.native_chain)!.hashPrefixed)"
                    :value="evidenceDraft(request.request_id).referenceBlockHash"
                    :disabled="walletBusy || submitting[request.request_id + 'PASS'] || submitting[request.request_id + 'FAIL']"
                    @input="updateEvidence(request.request_id, 'referenceBlockHash', ($event.target as HTMLInputElement).value)" />
                </label>
              </div>
              <p v-if="evidenceValidation(request).heightsInverted" class="evidence-depth warn">
                {{ t('witnessMiner.evidenceDepthInverted') }}
              </p>
              <p v-else-if="evidenceValidation(request).depth !== null" class="evidence-depth"
                :class="evidenceValidation(request).depth! >= BigInt(evidenceValidation(request).minDepthK) ? 'ok' : 'warn'">
                {{ t(evidenceValidation(request).depth! >= BigInt(evidenceValidation(request).minDepthK) ? 'witnessMiner.evidenceDepthMet' : 'witnessMiner.evidenceDepthShort', {
                  depth: evidenceValidation(request).depth!.toString(),
                  k: evidenceValidation(request).minDepthK,
                }) }}
              </p>
              <p class="evidence-risk">{{ t('witnessMiner.evidenceRisk') }}</p>
            </template>
          </section>
          <div class="vote-actions">
            <button v-for="direction in (['PASS','FAIL'] as const)" :key="direction" :class="['vote-btn',direction === 'PASS' ? 'pass' : 'fail']" :disabled="walletBusy || submitting[request.request_id + 'PASS'] || submitting[request.request_id + 'FAIL'] || (direction === 'PASS' && !isArbitrationStage(request) && !chainEvidenceSpec(request.native_chain))" @click="vote(request,direction)">{{ isArbitrationStage(request) ? t(direction === 'PASS' ? 'witnessMiner.arbApprove' : 'witnessMiner.arbReject') : t(direction === 'PASS' ? 'witnessMiner.approve' : 'witnessMiner.reject') }}</button>
          </div>
        </template>
        <div v-if="txResult[request.request_id]" class="tx-result" :class="{ error: txResult[request.request_id].startsWith(t('witnessMiner.errorPrefix')) }" role="status">{{ txResult[request.request_id] }}</div>
      </template>
      <template #rewards>
    <section v-if="readOwner" class="credit-rewards">
      <h4 class="section-title history-title">{{ t('witnessMiner.creditRewardsTitle') }}</h4>
      <p class="history-desc">{{ t('witnessMiner.creditRewardsOrder') }}</p>
      <p v-if="creditRewardsError" class="notice red" role="alert">{{ t('bridge.rewardLookupFailed') }}: {{ creditRewardsError }}</p>
      <button v-if="creditRewardsError" type="button" class="glass-btn" :disabled="creditRewardsLoading" @click="loadCreditRewards()">{{ t('bridge.refresh') }}</button>
      <p v-else-if="!creditRewardsLoading && !creditRewards.length" class="history-desc">{{ t('witnessMiner.creditRewardsEmpty') }}</p>
      <div v-for="reward in creditRewards" :key="reward.request_id" class="req-card history">
        <div class="req-top"><span class="req-id mono">{{ reward.request_id }}</span><span class="mono">#{{ reward.finalize_height }}</span></div>
        <RechargeRewardSummary :reward="reward" />
      </div>
      <div class="reward-pagination">
        <button class="glass-btn" :disabled="creditRewardsLoading || rewardPage === 0" @click="loadCreditRewards(rewardCursors[rewardPage - 1], rewardPage - 1)">{{ locale === 'zh' ? '上一页' : 'Previous' }}</button>
        <span>{{ locale === 'zh' ? `第 ${rewardPage + 1} 页` : `Page ${rewardPage + 1}` }}</span>
        <button class="glass-btn" :disabled="creditRewardsLoading || !creditRewardsAfter" @click="loadCreditRewards(creditRewardsAfter, rewardPage + 1)">{{ locale === 'zh' ? '下一页' : 'Next' }}</button>
      </div>
    </section>
      </template>
    </WitnessTaskTable>
  </div>
</template>

<style scoped>
.miner-panel { font-family: 'Outfit', sans-serif; color: #e2e8f0; }
.mp-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 28px; }
.mp-title-group { display: flex; align-items: center; gap: 16px; }
.icon-orb { width: 48px; height: 48px; border-radius: 14px; display: flex; align-items: center; justify-content: center; }
.icon-orb.amber { background: rgba(245,158,11,0.12); border: 1px solid rgba(245,158,11,0.3); color: #fbbf24; }
.mp-title { font-size: 1.25rem; font-weight: 700; margin: 0; color: #fff; }
.mp-sub { font-size: 0.8rem; color: #64748b; margin: 2px 0 0; }
.glass-btn { background: rgba(255,255,255,0.05); border: 1px solid rgba(255,255,255,0.1); color: #fff; padding: 8px 16px; border-radius: 10px; display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 0.85rem; cursor: pointer; transition: all 0.2s; }
.glass-btn:hover:not(:disabled) { background: rgba(255,255,255,0.1); }
.glass-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.notice { display: flex; align-items: center; gap: 12px; padding: 16px 20px; border-radius: 14px; font-size: 0.9rem; }
.notice.amber { background: rgba(245,158,11,0.08); border: 1px solid rgba(245,158,11,0.2); color: #fbbf24; }
.notice.red { background: rgba(239,68,68,0.08); border: 1px solid rgba(239,68,68,0.2); color: #f87171; }
.empty-state { text-align: center; padding: 60px 20px; color: #475569; }
.empty-state svg { margin: 0 auto 16px; display: block; }
.empty-state p { font-size: 0.9rem; }
.req-list { display: flex; flex-direction: column; gap: 16px; }
.req-card { background: rgba(30,41,59,0.4); border: 1px solid rgba(255,255,255,0.06); border-radius: 16px; padding: 20px; transition: border-color 0.2s; }
.req-card.history { border-color: rgba(245,158,11,0.12); background: rgba(30,41,59,0.24); }
.req-card:hover { border-color: rgba(245,158,11,0.3); }
.req-top { display: flex; align-items: center; gap: 10px; margin-bottom: 16px; flex-wrap: wrap; }
.req-id { font-family: 'JetBrains Mono', monospace; font-size: 0.8rem; color: #818cf8; word-break: break-all; flex: 1; min-width: 0; }
.hash-row { display: flex; align-items: center; gap: 6px; }
.full-hash { font-size: 0.78rem; color: #94a3b8; word-break: break-all; flex: 1; min-width: 0; }
.copy-btn {
  flex-shrink: 0; width: 22px; height: 22px; display: inline-flex; align-items: center; justify-content: center;
  background: rgba(255,255,255,0.04); border: 1px solid rgba(255,255,255,0.08); border-radius: 6px;
  color: #94a3b8; cursor: pointer; padding: 0; transition: all 0.15s;
}
.copy-btn:hover { background: rgba(56,189,248,0.12); border-color: rgba(56,189,248,0.4); color: #7dd3fc; }
.copy-btn .copied { color: #34d399; font-size: 0.85rem; font-weight: 800; }
.info-item.full { grid-column: span 2; }
.status-pill { padding: 3px 10px; border-radius: 99px; font-size: 0.65rem; font-weight: 800; text-transform: uppercase; }
.status-pill.voting { background: rgba(99,102,241,0.1); color: #818cf8; border: 1px solid rgba(99,102,241,0.2); }
.status-pill.arbitrating { background: rgba(245,158,11,0.12); color: #fbbf24; border: 1px solid rgba(245,158,11,0.3); }
.status-pill.pending-selection { background: rgba(168,85,247,0.12); color: #c084fc; border: 1px solid rgba(168,85,247,0.3); }
.status-pill.shelved { background: rgba(245,158,11,0.12); color: #fbbf24; border: 1px solid rgba(245,158,11,0.3); }
.status-pill.history { background: rgba(100,116,139,0.14); color: #94a3b8; border: 1px solid rgba(100,116,139,0.3); }
.history-title { margin-top: 28px; }
.history-desc { margin: -8px 0 14px; color: #64748b; font-size: 0.78rem; }
.history-reason { margin: 10px 0 14px; padding: 9px 11px; border-radius: 9px; color: #fbbf24; background: rgba(245,158,11,0.07); border: 1px solid rgba(245,158,11,0.14); font-size: 0.78rem; }
.sel-hint { font-size: 0.75rem; color: #c084fc; margin: 4px 0 8px; line-height: 1.4; }
.info-item.slash-warn { grid-column: 1/-1; color: #f87171; font-weight: 600; }
.req-card.arbitration { border-color: rgba(245,158,11,0.3); }
.req-card.arbitration:hover { border-color: rgba(245,158,11,0.55); }
.arb-hint { font-size: 0.75rem; color: #94a3b8; margin: 0 0 12px; line-height: 1.5; }
.arb-hint .pass-hint { color: #34d399; font-weight: 700; }
.arb-hint .fail-hint { color: #f87171; font-weight: 700; }
.req-info { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-bottom: 18px; background: rgba(0,0,0,0.2); padding: 14px; border-radius: 10px; }
.info-item { display: flex; flex-direction: column; gap: 4px; }
.lbl { font-size: 0.6rem; font-weight: 700; color: #475569; text-transform: uppercase; }
.mono { font-family: 'JetBrains Mono', monospace; font-size: 0.8rem; color: #94a3b8; }
.amber-val { font-family: 'JetBrains Mono', monospace; font-size: 0.9rem; color: #fbbf24; font-weight: 700; }
.vote-actions { display: flex; gap: 12px; }
.vote-btn { flex: 1; padding: 10px; border: none; border-radius: 10px; font-size: 0.85rem; font-weight: 700; display: flex; align-items: center; justify-content: center; gap: 8px; cursor: pointer; transition: all 0.2s; }
.vote-btn:disabled { opacity: 0.4; cursor: not-allowed; }
.vote-btn.pass { background: rgba(16,185,129,0.12); color: #34d399; border: 1px solid rgba(16,185,129,0.25); }
.vote-btn.pass:hover:not(:disabled) { background: #10b981; color: #fff; }
.vote-btn.fail { background: rgba(239,68,68,0.1); color: #f87171; border: 1px solid rgba(239,68,68,0.2); }
.vote-btn.fail:hover:not(:disabled) { background: #ef4444; color: #fff; }
.tx-result { margin-top: 10px; font-size: 0.78rem; color: #34d399; padding: 8px 12px; background: rgba(16,185,129,0.08); border-radius: 8px; }
.tx-result.error { color: #f87171; background: rgba(239,68,68,0.08); }
.stake-card { background: rgba(30,41,59,0.4); border: 1px solid rgba(255,255,255,0.06); border-radius: 16px; padding: 20px; margin-bottom: 24px; }
.stake-card.registered { border-color: rgba(16,185,129,0.2); }
.stake-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 14px; }
.stake-label { font-size: 0.95rem; font-weight: 700; color: #fff; }
.stake-desc { font-size: 0.82rem; color: #64748b; margin: 0 0 16px; line-height: 1.5; }
.stake-signing-note { margin: 12px 0 0; color: #c4a46d; }
.stake-tx-link { margin-inline-start: 8px; color: #8dbbff; text-decoration: underline; }
.stake-stats { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-bottom: 16px; background: rgba(0,0,0,0.2); padding: 14px; border-radius: 10px; }
.stake-form { display: flex; gap: 12px; align-items: center; }
.stake-input { flex: 1; min-width: 0; background: rgba(0,0,0,0.3); border: 1px solid rgba(255,255,255,0.1); border-radius: 10px; padding: 10px 14px; color: #e2e8f0; font-family: 'JetBrains Mono', monospace; font-size: 0.85rem; outline: none; transition: border-color 0.2s; }
.stake-input:focus { border-color: rgba(245,158,11,0.5); }
.stake-input:disabled { opacity: 0.5; }
.stake-actions { display: flex; gap: 12px; }
.stake-form + .stake-actions { margin-top: 12px; }
.status-pill.active { background: rgba(16,185,129,0.1); color: #34d399; border: 1px solid rgba(16,185,129,0.25); }
.status-pill.unstaking { background: rgba(99,102,241,0.1); color: #818cf8; border: 1px solid rgba(99,102,241,0.2); }
.unstake-progress { margin: 14px 0; padding: 12px 14px; border-radius: 10px; background: rgba(99,102,241,0.08); border: 1px solid rgba(99,102,241,0.25); }
.unstake-progress.ready { background: rgba(16,185,129,0.08); border-color: rgba(16,185,129,0.3); }
.unstake-progress .up-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.unstake-progress .up-row.sub { margin-top: 6px; font-size: 0.72rem; color: #94a3b8; gap: 16px; }
.unstake-progress .up-label { font-size: 0.8rem; font-weight: 700; color: #cbd5e1; }
.unstake-progress.ready .up-label { color: #34d399; }
.unstake-progress .up-eta { font-family: 'JetBrains Mono', monospace; font-size: 0.85rem; color: #818cf8; font-weight: 700; }
.unstake-progress.ready .up-eta { color: #34d399; }
.section-title { font-size: 0.95rem; font-weight: 700; color: #94a3b8; margin: 24px 0 16px; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
.spin { animation: spin 1s linear infinite; }
.mp-header{margin-bottom:16px}.stake-card{padding:16px;margin-bottom:16px}.stake-header{justify-content:flex-start;gap:12px}.manage{margin-left:auto}.stake-stats{grid-template-columns:repeat(5,minmax(0,1fr));padding:12px 0;margin:0;background:transparent}.stake-stats .info-item{display:flex;flex-direction:column;align-items:flex-start;gap:8px}.capacity-note{font-size:12px;color:#e2bc6b;padding-top:10px}.reward-pagination{display:flex;justify-content:flex-end;align-items:center;gap:16px;margin-top:14px}.credit-rewards .req-card{padding:12px;margin-top:8px}@media(max-width:850px){.stake-stats{grid-template-columns:repeat(3,minmax(0,1fr))}}@media(max-width:520px){.stake-stats{grid-template-columns:repeat(2,minmax(0,1fr))}.mp-sub{font-size:11px}}
.stake-stats .lbl{font-size:11px;color:#8fa3bf}.stake-stats .mono,.stake-stats .amber-val{font-size:16px;font-family:ui-monospace,monospace}.stake-header{margin-bottom:8px}.stake-stats{padding:8px 0}.miner-panel{font-family:system-ui,sans-serif}
.evidence-box{margin-top:16px;padding:14px;border-radius:12px;background:rgba(0,0,0,0.22);border:1px solid rgba(255,255,255,0.08);display:flex;flex-direction:column;gap:10px}
.evidence-head{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}
.evidence-title{font-size:0.85rem;font-weight:700;color:#fff}
.evidence-badge{font-size:0.72rem;padding:2px 8px;border-radius:99px;background:rgba(245,158,11,0.12);border:1px solid rgba(245,158,11,0.28);color:#fbbf24}
.evidence-rule{margin:0;font-size:0.76rem;line-height:1.5;color:#94a3b8}
.evidence-grid{display:flex;flex-direction:column;gap:8px}
.evidence-field{display:flex;flex-direction:column;gap:4px}
.evidence-field .lbl{font-size:0.72rem;color:#94a3b8;text-transform:none}
.evidence-input{width:100%;box-sizing:border-box;padding:8px 10px;font-size:0.78rem}
.evidence-depth{margin:0;font-size:0.76rem;font-family:ui-monospace,monospace}
.evidence-depth.ok{color:#34d399}
.evidence-depth.warn{color:#fbbf24}
.evidence-risk{margin:0;padding:8px 10px;border-radius:8px;font-size:0.74rem;line-height:1.5;background:rgba(245,158,11,0.08);border:1px solid rgba(245,158,11,0.22);color:#fbbf24}
.evidence-unsupported{margin:0;padding:8px 10px;border-radius:8px;font-size:0.76rem;line-height:1.5;background:rgba(239,68,68,0.08);border:1px solid rgba(239,68,68,0.22);color:#f87171}
@media (max-width: 768px) {
  .mp-header { margin-bottom: 10px; gap: 8px; }
  .mp-title-group { gap: 9px; min-width: 0; }
  .icon-orb { width: 32px; height: 32px; border-radius: 9px; flex-shrink: 0; }
  .icon-orb svg { width: 17px; height: 17px; }
  .mp-title { font-size: 1rem; }
  .mp-sub { font-size: 11px; }
  .glass-btn { padding: 6px 10px; font-size: 0.76rem; gap: 5px; border-radius: 8px; }
  .notice { padding: 10px 12px; font-size: 0.8rem; border-radius: 10px; }
  .stake-card { padding: 10px; margin-bottom: 10px; border-radius: 12px; }
  .stake-header { gap: 8px; margin-bottom: 8px; flex-wrap: wrap; }
  .stake-label { font-size: 0.86rem; }
  .stake-desc { font-size: 0.76rem; margin-bottom: 10px; }
  .stake-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    padding: 0;
    background: rgba(255, 255, 255, 0.08);
    border: 1px solid rgba(255, 255, 255, 0.08);
    border-radius: 9px;
    overflow: hidden;
  }
  .stake-stats .info-item { padding: 6px 8px; gap: 2px; background: rgba(15, 23, 42, 0.78); }
  .stake-stats .info-item:first-child { grid-column: 1 / -1; flex-direction: row; align-items: baseline; justify-content: space-between; }
  .stake-stats .lbl { font-size: 10px; }
  .stake-stats .mono, .stake-stats .amber-val { font-size: 13px; }
  .stake-form { flex-wrap: wrap; gap: 8px; }
  .stake-input { font-size: 16px; min-height: 36px; padding: 6px 10px; }
  .vote-actions { gap: 8px; }
  .vote-btn { padding: 8px 10px; font-size: 0.78rem; }
  .unstake-progress { margin: 10px 0; padding: 9px 10px; }
  .evidence-box { margin-top: 10px; padding: 10px; gap: 7px; }
  .credit-rewards .req-card { padding: 9px 10px; border-radius: 10px; }
  .reward-pagination { gap: 8px; margin-top: 10px; }
}
</style>
