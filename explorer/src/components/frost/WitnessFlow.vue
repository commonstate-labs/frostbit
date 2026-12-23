<script setup lang="ts">
import { FB_ASSET_ID } from '../../../../shared/assetMetadata.mjs'
import { ref, onMounted, onUnmounted, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight, ArrowUpRight, ListChecks } from 'lucide-vue-next'
import type { WitnessRequest } from '../../types'
import { arbitrationBallotRound, isFinalCourt, isChallengeFunding } from '../../witnessArbitration'
import { buildWitnessTrace, type WitnessTraceStep } from '../../witnessTrace'
import { formatRechargeStageProgress } from '../../rechargeStageProgress'
import { fetchWitnessRequests } from '../../api'
import { detailRouteHref } from '../../detailRoutes'
import { openTxModal } from '../../txModal'
import { sendWalletTransaction, wallet, walletAvailable } from '../../walletStore'
import { subscribe, unsubscribe } from '../../useWebSocket'
import { baseHttp } from '../../explorerStore'
import { fmtAmt } from '../../utils'
import { assetDisplayLabel, formatAssetAmount, resolveAssetAddress } from '../../assetMetadata'
import { readChallengeStakeQuote, type ChallengeStakeAmounts } from '../../witnessChallenge'
import WitnessPassEvidenceCard from '../WitnessPassEvidenceCard.vue'

const props = defineProps<{
  node: string
  requestId?: string
}>()

const { t, te, locale } = useI18n()
const standalone = computed(() => !!props.requestId?.trim())
const arbitrationPeriodBlocks = ref(10000)
const arbitrationTimingProfile = ref('')
const arbitrationPeriodText = computed(() => new Intl.NumberFormat(locale.value).format(arbitrationPeriodBlocks.value))
let timingConfigAbort: AbortController | undefined

async function loadTimingConfig() {
  timingConfigAbort?.abort()
  arbitrationPeriodBlocks.value = 10000
  arbitrationTimingProfile.value = ''
  const node = props.node
  const origin = baseHttp()
  if (!node) return
  const controller = new AbortController()
  timingConfigAbort = controller
  try {
    const res = await fetch(`${origin}/api/witness/config?node=${encodeURIComponent(node)}`, { signal: controller.signal })
    if (!res.ok) return
    const config = await res.json()
    if (controller.signal.aborted || node !== props.node || origin !== baseHttp()) return
    const blocks = config?.arbitration_period_blocks
    if (typeof blocks !== 'number' || !Number.isSafeInteger(blocks) || blocks <= 0) return
    arbitrationPeriodBlocks.value = blocks
    if (typeof config.arbitration_timing_profile === 'string') arbitrationTimingProfile.value = config.arbitration_timing_profile.trim()
  } catch {
                                                                              
  }
}

                     
const challengingId = ref('')
const challengeResult = ref<Record<string, string>>({})
type ChallengeStakeState = ChallengeStakeAmounts & { loading: boolean; error: string }
const emptyChallengeStake = (): ChallengeStakeState => ({ raw: '', required: '', remaining: '', minimum: '', loading: false, error: '' })
const challengeStakeMap = ref<Record<string, ChallengeStakeState>>({})
const challengeStakeLoads = new Map<string, Promise<string>>()

async function loadChallengeStakeAmount(requestId: string) {
  const res = await fetch(`${baseHttp()}/api/witness/challenge_quote?node=${encodeURIComponent(props.node)}&request_id=${encodeURIComponent(requestId)}`)
  if (!res.ok) throw new Error(await res.text())
  const data = await res.json()
  return readChallengeStakeQuote(data)
}

function challengeStakeState(requestId?: string) {
  if (!requestId) return emptyChallengeStake()
  return challengeStakeMap.value[requestId] || emptyChallengeStake()
}

function setChallengeStakeState(requestId: string, patch: Partial<ChallengeStakeState>) {
  challengeStakeMap.value[requestId] = { ...challengeStakeState(requestId), ...patch }
}

async function ensureChallengeStakeAmount(requestId: string, force = false) {
  if (!requestId || !props.node) return ''
  const prev = challengeStakeState(requestId)
  if (!force && prev.raw) return prev.raw
  if (!force && challengeStakeLoads.has(requestId)) return challengeStakeLoads.get(requestId)!
  setChallengeStakeState(requestId, { loading: true, error: '' })
  const node = props.node
  const pending = loadChallengeStakeAmount(requestId)
    .then(amounts => {
      if (node === props.node) setChallengeStakeState(requestId, { ...amounts, loading: false, error: '' })
      return amounts.raw
    })
    .catch((e: any) => {
      if (node === props.node) setChallengeStakeState(requestId, { raw: '', loading: false, error: e?.message || String(e) })
      throw e
    })
    .finally(() => challengeStakeLoads.delete(requestId))
  challengeStakeLoads.set(requestId, pending)
  return pending
}

function challengeStakeText(requestId?: string) {
  const info = challengeStakeState(requestId)
  if (info.raw) return `${fmtAmt(info.raw, FB_ASSET_ID)} FB`
  if (info.loading) return t('witness.challengeStakeLoading')
  if (info.error) return t('witness.challengeStakeUnavailable')
  return '--'
}

function challengeStakeDetails(requestId?: string) {
  const info = challengeStakeState(requestId)
  if (!info.raw) return ''
  return t('witness.challengeStakeDetails', {
    minimum: fmtAmt(info.minimum, FB_ASSET_ID), required: fmtAmt(info.required, FB_ASSET_ID), remaining: fmtAmt(info.remaining, FB_ASSET_ID),
  })
}

async function refreshChallengeStakeQuotes(list: WitnessRequest[]) {
  const activeIds = new Set(
    list.filter(req => req.request_id && getStatusStr(req.status).includes('CHALLENGE_PERIOD')).map(req => req.request_id as string)
  )
  for (const key of Object.keys(challengeStakeMap.value)) {
    if (!activeIds.has(key)) delete challengeStakeMap.value[key]
  }
  await Promise.allSettled(Array.from(activeIds, id => ensureChallengeStakeAmount(id)))
}

async function submitChallenge(req: WitnessRequest) {
  if (!walletAvailable()) return alert(t('witness.connectFirst'))
  if (!wallet.connected) return alert(t('witness.connectFirst'))
  const rid = req.request_id || ''
  if (!rid || challengingId.value) return
  const owner = wallet.address
  const node = props.node
  const backend = baseHttp()
  const detailID = props.requestId
  const current = () => !disposed && wallet.address === owner && props.node === node && baseHttp() === backend && props.requestId === detailID
  challengingId.value = rid
  challengeResult.value[rid] = ''
  try {
    const stakeAmount = await ensureChallengeStakeAmount(rid, true)
    if (!current()) return
    if (!stakeAmount || stakeAmount === '0') throw new Error('invalid challenge stake quote')
    await sendWalletTransaction(node, {
      type: 'witness_challenge',
      requestId: rid,
      stakeAmount,
      reason: t('witness.challengeReason'),
    })
    if (!current()) return
                                                                                              
    challengeResult.value[rid] = t('witness.challengeBroadcast')
    setTimeout(() => { if (current()) void loadRequests() }, 2000)
  } catch (e: any) {
    if (current()) challengeResult.value[rid] = t('witness.errorPrefix') + ': ' + (e.message || e)
  } finally {
    challengingId.value = ''
  }
}

const requests = ref<WitnessRequest[]>([])
const loading = ref(false)
const error = ref('')
const STATUS_FILTERS = ['ALL', 'PENDING_SELECTION', 'PENDING', 'VOTING', 'CONSENSUS_PASS', 'CHALLENGE_PERIOD', 'CHALLENGED', 'FINALIZED', 'REJECTED', 'SHELVED'] as const

type StatusFilter = typeof STATUS_FILTERS[number]
const statusFilter = ref<StatusFilter>('ALL')
const chainFilter = ref('ALL')

function statusGroup(status: string) {
  const phase = getStatusStr(status)
  if (phase.includes('ARBITRATION')) return 'CHALLENGED'
  if (phase.includes('CONSENSUS_FAIL')) return 'REJECTED'
                                                            
  return STATUS_FILTERS.find(key => key !== 'ALL' && phase.includes(key))
}

const chainOptions = computed(() => {
  const set = new Set<string>()
  requests.value.forEach(r => { if (r.native_chain) set.add(r.native_chain) })
  return Array.from(set).sort()
})

function onPush(data: any) {
  if (standalone.value) return
  if (Array.isArray(data)) {
    requests.value = data as WitnessRequest[]
    void refreshChallengeStakeQuotes(requests.value)
  }
  loading.value = false
  error.value = ''
}

let requestAbort: AbortController | undefined
let requestSequence = 0
let disposed = false
async function loadRequests() {
  if (disposed) return
  const sequence = ++requestSequence
  requestAbort?.abort()
  if (!props.node) { loading.value = false; return }
  loading.value = true
  error.value = ''
  if (!standalone.value) {
    subscribe('witness_flow', { node: props.node }, onPush)
    return
  }
  const controller = new AbortController()
  requestAbort = controller
  const requestID = props.requestId!.trim()
  try {
    const data = await fetchWitnessRequests(props.node, requestID, controller.signal)
    if (controller.signal.aborted || sequence !== requestSequence) return
    requests.value = data.filter(req => req.request_id === requestID)
    expandedRequests.value = new Set([requestID])
    void refreshChallengeStakeQuotes(requests.value)
  } catch (cause: any) {
    if (controller.signal.aborted || sequence !== requestSequence) return
    error.value = cause?.message || String(cause)
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

watch(() => [props.node, props.requestId, baseHttp()], () => {
  unsubscribe('witness_flow', onPush)
  requests.value = []
  challengeStakeMap.value = {}
  challengeStakeLoads.clear()
  if (!standalone.value) void loadTimingConfig()
  else timingConfigAbort?.abort()
  void loadRequests()
})
onMounted(() => { if (!standalone.value) void loadTimingConfig(); void loadRequests() })
onUnmounted(() => { disposed = true; requestSequence++; requestAbort?.abort(); timingConfigAbort?.abort(); unsubscribe('witness_flow', onPush) })

const filteredRequests = computed(() => {
  if (standalone.value) return requests.value
  const key = statusFilter.value
  const chain = chainFilter.value
  return requests.value.filter(r => {
    if (chain !== 'ALL' && r.native_chain !== chain) return false
    return key === 'ALL' || statusGroup(r.status) === key
  })
})

function requestAsset(req: WitnessRequest): string {
  return resolveAssetAddress({
    address: req.token_address,
    native_chain: req.native_chain,
    native_contract: req.native_contract,
  })
}

function requestAssetLabel(req: WitnessRequest): string {
  return assetDisplayLabel(requestAsset(req))
}

function formatRequestAmount(req: WitnessRequest): string {
  return formatAssetAmount(req.amount || '0', requestAsset(req))
}

function getStatusStr(status: any): string {
  if (!status) return 'UNKNOWN'
  return String(status).toUpperCase()
}

function isShelved(req: WitnessRequest) {
  return getStatusStr(req.status).includes('SHELVED')
}

function consensusRoundText(req: WitnessRequest) {
  if (isShelved(req)) return t('witness.noActiveRound', { round: req.round ?? 0 })
  return String(Number(req.round ?? 0) + 1)
}

function shelveReasonText(req: WitnessRequest) {
  if (req.shelve_reason === 'NO_ELIGIBLE_REPLACEMENT_WITNESSES' || isShelved(req)) {
    return t('witness.shelveReasonNoReplacement')
  }
  return t('witness.shelveReasonUnknown')
}

function formatTime(ts: number | undefined) {
  if (!ts) return 'N/A'
  return new Date(ts * 1000).toLocaleString()
}

function truncate(str: string | undefined, start = 8, end = 8) {
  if (!str) return 'N/A'
  if (str.length <= start + end) return str
  return `${str.substring(0, start)}...${str.slice(-end)}`
}

function statusLabel(status: string) {
  const key = getStatusStr(status).replace(/^RECHARGE_/, '')
  if (te(`witness.phase.${key}`)) return t(`witness.phase.${key}`)
  return te(`witness.filter.${key}`) ? t(`witness.filter.${key}`) : key.replace(/_/g, ' ')
}

function getProgress(status: any) {
  const s = getStatusStr(status)
  if (s.includes('FINALIZED')) return { percent: 100, color: 'linear-gradient(90deg, #10b981, #34d399)' }
  if (s.includes('FAILED') || s.includes('REJECTED')) return { percent: 100, color: 'linear-gradient(90deg, #ef4444, #f87171)' }
  if (s.includes('SHELVED')) return { percent: 60, color: 'linear-gradient(90deg, #d97706, #fbbf24)' }
  if (s.includes('CHALLENGED') || s.includes('ARBITRATION')) return { percent: 95, color: 'linear-gradient(90deg, #f59e0b, #fbbf24)' }
  if (s.includes('CHALLENGE_PERIOD')) return { percent: 90, color: 'linear-gradient(90deg, #3b82f6, #60a5fa)' }
  if (s.includes('VOTING')) return { percent: 60, color: 'linear-gradient(90deg, #6366f1, #818cf8)' }
                                                                                   
  if (s.includes('PENDING_SELECTION')) return { percent: 10, color: 'linear-gradient(90deg, #a855f7, #c084fc)' }
  if (s.includes('PENDING')) return { percent: 20, color: 'linear-gradient(90deg, #f59e0b, #fbbf24)' }
  return { percent: 0, color: '#334155' }
}

const arbitrationRuleSteps = computed(() => [
  { title: t('witness.arbitrationRules.timeoutTitle'), body: t('witness.arbitrationRules.timeoutBody'), detail: t('witness.arbitrationRules.timeoutDetail') },
  { title: t('witness.arbitrationRules.expandTitle'), body: t('witness.arbitrationRules.expandBody'), detail: t('witness.arbitrationRules.expandDetail') },
  { title: t('witness.arbitrationRules.finalTitle'), body: t('witness.arbitrationRules.finalBody'), detail: t('witness.arbitrationRules.finalDetail') },
  { title: t('witness.arbitrationRules.assetTitle'), body: t('witness.arbitrationRules.assetBody'), detail: t('witness.arbitrationRules.assetDetail') },
])

function hasArbitrationContext(req: WitnessRequest) {
  const s = getStatusStr(req.status)
  return !!req.challenge_id || !!req.challenge_status || s.includes('CHALLENGE_PERIOD') || s.includes('CHALLENGED') || s.includes('ARBITRATION')
}

function selectionReadyHeight(req: WitnessRequest) {
  return req.selection_ready_height || req.selection_height || 0
}

function challengeSelectionReadyHeight(req: WitnessRequest) {
  return req.challenge_selection_ready_height || req.challenge_selection_height || 0
}

function stageProgressText(req: WitnessRequest) {
  return formatRechargeStageProgress(req, undefined, t)
}

function arbitrationDeadline(req: WitnessRequest) {
  if (req.challenge_status === 'CHALLENGE_PENDING_SELECTION') return 0
  return isChallengeFunding(req) ? (req.challenge_publicity_deadline_height || req.deadline_height || 0) : (req.challenge_deadline_height || 0)
}

function arbitrationRoundDisplay(req: WitnessRequest) {
  if (!arbitrationBallotRound(req)) return t('witness.none')
  if (req.challenge_status === 'CHALLENGE_PENDING_SELECTION') return traceText('waitingSelection')
  if (isFinalCourt(req)) return t('witness.arbitrationStatus.courtRoundValue', { n: arbitrationBallotRound(req) || '--' })
  const round = Number(req.arbitration_round || 0)
  return round >= 1 && round <= 3 ? t('witness.arbitrationStatus.roundValue', { n: round }) : t('witness.none')
}

function getArbitrationState(req: WitnessRequest) {
  const s = getStatusStr(req.status)
  const cs = getStatusStr(req.challenge_status)
  const deadline = arbitrationDeadline(req)
  const meta = [
    { label: t('witness.arbitrationStatus.challengeId'), value: req.challenge_id || t('witness.none') },
    { label: t('witness.arbitrationStatus.round'), value: req.challenge_id ? arbitrationRoundDisplay(req) : t('witness.none') },
    { label: t('witness.arbitrationStatus.deadline'), value: deadline ? `H:${deadline}` : t('witness.none') },
    { label: req.challenge_finalized ? traceText('finalVotes') : traceText('currentVotes'), value: voteCountsText(req) },
  ]
  if (req.challenge_status === 'CHALLENGE_PENDING_SELECTION' && challengeSelectionReadyHeight(req)) {
    meta.push({ label: t('witness.arbitratorSelectionReadyHeight'), value: `H:${challengeSelectionReadyHeight(req)}` })
  }
  if (req.arbitration_required_votes) {
    meta.push({ label: t('witness.arbitrationStatus.threshold'), value: t('witness.arbitrationStatus.thresholdValue', { n: req.arbitration_required_votes }) })
  }
  if (req.final_court?.length) {
    meta.push({ label: t('witness.arbitrationStatus.courtSnapshot'), value: req.court_snapshot_height ? `H:${req.court_snapshot_height}` : t('witness.none') })
  }
  if (traceFor(req).fundingClosed) {
    return { tone: 'closed', title: traceText('fundingClosed'), body: traceText('scope'), meta }
  }
  if (cs.includes('FINALIZED') || req.challenge_finalized || s.includes('FINALIZED') || s.includes('REJECTED')) {
    return { tone: s.includes('REJECTED') ? 'closed-warn' : 'closed', title: traceFor(req).arbitrationOccurred ? t('witness.arbitrationStatus.closedTitle') : traceText('closedRecord'), body: traceFor(req).quorumReached ? traceText('quorum') : traceText('noQuorumEvidence'), meta }
  }
  if (isChallengeFunding(req)) {
    return { tone: 'watch', title: t('witness.arbitrationStatus.fundingTitle'), body: t('witness.arbitrationStatus.fundingBody'), meta }
  }
  if (!req.challenge_id && s.includes('CHALLENGE_PERIOD')) {
    return { tone: 'watch', title: t('witness.arbitrationStatus.challengeWindowTitle'), body: t('witness.arbitrationStatus.challengeWindowBody'), meta }
  }
  if (cs.includes('PENDING_SELECTION') || (req.challenge_id && !req.arbitrators?.length)) {
    return { tone: 'draw', title: t('witness.arbitrationStatus.drawTitle'), body: t('witness.arbitrationStatus.drawBody'), meta }
  }
  if (cs.includes('ACTIVE')) {
    const court = isFinalCourt(req)
    return {
      tone: court ? 'final-round' : 'active',
      title: court ? t('witness.arbitrationStatus.courtTitle') : t('witness.arbitrationStatus.activeTitle', { n: req.arbitration_round || '--' }),
      body: court ? t('witness.arbitrationStatus.courtBody') : t('witness.arbitrationStatus.activeBody'), meta,
    }
  }
  return { tone: 'watch', title: t('witness.arbitrationStatus.unknownTitle'), body: t('witness.arbitrationStatus.unknownBody'), meta }
}

const statusCounts = computed(() => {
  const counts = new Map<StatusFilter, number>()
  for (const request of requests.value) {
    const key = statusGroup(request.status)
    if (key) counts.set(key, (counts.get(key) || 0) + 1)
  }
  return STATUS_FILTERS.filter(key => counts.has(key)).map(key => ({ key, count: counts.get(key)! }))
})

const getVoteLabel = (vote: any) => {
                                  
  const status = vote.status || ''
  if (status.startsWith('VOTE_')) return status.substring(5)
  if (status) return status

  const vt = vote.vote_type ?? vote.voteType
  if (vt === undefined) return 'VOTE'
  if (typeof vt === 'number') {
    const labels: Record<number, string> = { 0: 'PASS', 1: 'FAIL', 2: 'ABSTAIN' }
    return labels[vt] || 'VOTE'
  }
  if (typeof vt === 'string') {
    if (vt.startsWith('VOTE_')) return vt.substring(5)
    return vt
  }
  return 'VOTE'
}

const getParticipantVoteClass = (req: WitnessRequest, addr: string) => {
  const vote = traceFor(req).originalVoteByAddress.get(addr)
  if (!vote) return ''
  const vt = vote.vote_type ?? -1
  if (vt === 0) return 'voted-pass'
  if (vt === 1) return 'voted-fail'
  return ''
}

const getArbitratorVoteClass = (req: WitnessRequest, addr: string) => {
  const vote = traceFor(req).currentVoteByAddress.get(addr)
  if (!vote) return ''
  const cls = getVoteClass(vote)
  if (cls === 'pass') return 'voted-pass'
  if (cls === 'fail') return 'voted-fail'
  return cls === 'abstain' ? 'voted-abstain' : ''
}

const getVoteClass = (vote: any) => {
  const status = (vote.status || '').toLowerCase()
  if (status.includes('pass')) return 'pass'
  if (status.includes('fail')) return 'fail'
  if (status.includes('abstain')) return 'abstain'

  const vt = vote.vote_type ?? vote.voteType
  if (vt === undefined) return ''
  if (typeof vt === 'number') {
    const classes: Record<number, string> = { 0: 'pass', 1: 'fail', 2: 'abstain' }
    return classes[vt] || ''
  }
  if (typeof vt === 'string') {
    const s = vt.toLowerCase()
    return s.startsWith('vote_') ? s.substring(5) : s
  }
  return ''
}

const expandedRequests = ref<Set<string>>(new Set())

const toggleTrace = (requestId: string) => {
  if (expandedRequests.value.has(requestId)) {
    expandedRequests.value.delete(requestId)
  } else {
    expandedRequests.value.add(requestId)
  }
}

const traces = computed(() => new Map(requests.value.map(req => [req.request_id, buildWitnessTrace(req)])))
const traceFor = (req: WitnessRequest) => traces.value.get(req.request_id) || buildWitnessTrace(req)
const traceDefaults: Record<string, string> = {
  title: '链上证据轨迹', submitted: '请求已提交', witness: '原见证投票', publicity: '公示期', challenge: '挑战已提交',
  automaticReview: '系统自动复核', fundingClosed: '挑战募资结束，未进入仲裁', arbitration: '普通仲裁', finalCourt: '固定终审',
  finalized: '充值已入账', rejected: '充值已拒绝', scope: '仅展示已保留的链上里程碑；不补画未保留的历轮过程。',
  incomplete: '部分历史明细未保留，以下为当前节点可恢复的证据。', quorum: '本轮真实票已达到本案门槛',
  noQuorumEvidence: '未取得完整门槛票据，结案结果以链上记录为准', deadline: '截止高度', ballot: '投票轮次',
  threshold: '本案门槛', pass: '通过', fail: '拒绝', loading: '正在加载本案…', notFound: '当前节点未找到该充值请求',
  unavailable: '本案暂时无法加载', detail: '查看本案详情', finalVotes: '结案轮票据', currentVotes: '本轮票据',
  ordinaryPositions: '普通仲裁保留立场（每人最后方向，非完整历轮记录）',
  waitingSelection: '等待重新选任，下一轮尚未开始',
  closedRecord: '链上记录已结案',
}
const traceText = (key: string) => t(`witness.trace.${key}`, traceDefaults[key] || key)
function traceStepTitle(step: WitnessTraceStep) {
  const title = traceText(step.kind)
  return step.kind === 'arbitration' && step.round ? `${title} · ${step.round}` : title
}
function voteCountsText(req: WitnessRequest) {
  const counts = traceFor(req).arbitrationCounts
  return `${traceText('pass')} ${counts.pass} / ${traceText('fail')} ${counts.fail}`
}
const copiedKey = ref('')
const copyText = async (text: string, key: string) => {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    setTimeout(() => { if (copiedKey.value === key) copiedKey.value = '' }, 1200)
  } catch (e) { console.error('copy failed', e) }
}

const handleSelectTx = (txId: string) => {
  if (txId) openTxModal(txId, props.node)
}
</script>

<template>
  <div class="witness-dashboard" :class="{ 'standalone-request': standalone }">
    <header v-if="!standalone" class="header-section">
      <h2 class="request-list-title"><ListChecks :size="18" aria-hidden="true" />{{ t('witness.title') }}</h2>
      <dl v-if="requests.length" class="inline-stats">
        <div><dt>{{ t('witness.total') }}</dt><dd>{{ requests.length }}</dd></div>
        <div v-for="item in statusCounts" :key="item.key"><dt>{{ t(`witness.filter.${item.key}`) }}</dt><dd>{{ item.count }}</dd></div>
      </dl>
      <div class="filter-group">
        <label>{{ t('witness.chainLabel') }}
          <select v-model="chainFilter" class="filter-select">
            <option value="ALL">{{ t('witness.filter.ALL') }}</option>
            <option v-for="c in chainOptions" :key="c" :value="c">{{ c }}</option>
          </select>
        </label>
        <label>{{ t('witness.filterLabel') }}
          <select v-model="statusFilter" class="filter-select">
            <option v-for="k in STATUS_FILTERS" :key="k" :value="k">{{ t(`witness.filter.${k}`) }}</option>
          </select>
        </label>
      </div>
    </header>

    <details v-if="!standalone" class="arbitration-rule-strip">
      <summary><ChevronRight :size="14" aria-hidden="true" /><strong>{{ t('witness.arbitrationRules.kicker') }}</strong><span>{{ t('witness.arbitrationRules.title') }}</span></summary>
      <div class="rule-content">
        <p>{{ t('witness.arbitrationRules.summary', { blocks: arbitrationPeriodText }) }}
          <span v-if="arbitrationTimingProfile">{{ t('witness.arbitrationRules.timingProfile', { profile: arbitrationTimingProfile }) }}</span>
        </p>
        <ol class="rule-steps">
          <li v-for="step in arbitrationRuleSteps" :key="step.title">
            <b>{{ step.title }}</b>
            <p>{{ step.body }}</p>
            <small>{{ step.detail }}</small>
          </li>
        </ol>
      </div>
    </details>

    <table v-if="filteredRequests.length" class="requests-list" :aria-label="t('witness.title')">
      <colgroup>
        <col class="col-id" /><col class="col-amount" /><col class="col-receiver" />
        <col class="col-status" /><col class="col-votes" /><col v-if="!standalone" class="col-actions" />
      </colgroup>
      <thead v-if="!standalone">
        <tr>
          <th scope="col">{{ t('witness.requestId') }}</th>
          <th scope="col">{{ t('witness.assetAmount') }}</th>
          <th scope="col">{{ t('witness.targetReceiver') }}</th>
          <th scope="col">{{ t('witness.filterLabel') }}</th>
          <th scope="col">{{ t('witness.witnessVotes') }}</th>
          <th scope="col" class="action-heading">{{ t('witness.actions') }}</th>
        </tr>
      </thead>
      <tbody v-for="req in filteredRequests" :key="req.request_id" :class="['request-card', { expanded: standalone || expandedRequests.has(req.request_id) }]">
        <tr class="card-main-content" @click="!standalone && toggleTrace(req.request_id)">
          <td class="id-cell">
            <a v-if="!standalone" class="req-id-short" :href="detailRouteHref('recharge', req.request_id, node)" :title="req.request_id" @click.stop>#{{ truncate(req.request_id, 9, 7) }}</a>
            <span v-else class="req-id-short">#{{ req.request_id }}</span>
            <div class="row-meta">
              <span v-if="req.create_height">H:{{ req.create_height }}</span>
              <span v-if="req.vault_id !== undefined">{{ t('witness.vault', { id: req.vault_id }) }}</span>
            </div>
          </td>
          <td class="amount-cell">
            <span class="cell-caption">{{ t('witness.assetAmount') }}</span>
            <b class="amount-val">{{ formatRequestAmount(req) }}</b>
            <div class="row-meta asset-meta" :title="requestAsset(req) || req.native_contract">
              <span>{{ req.native_chain || t('witness.protocol') }}</span>
              <span v-if="requestAssetLabel(req) && requestAssetLabel(req).toUpperCase() !== req.native_chain?.toUpperCase()">{{ requestAssetLabel(req) }}</span>
            </div>
          </td>
          <td class="receiver-cell">
            <span class="cell-caption">{{ t('witness.targetReceiver') }}</span>
            <span class="recipient-addr" :title="req.receiver_address">{{ truncate(req.receiver_address, 7, 6) }}</span>
          </td>
          <td class="status-cell" :title="req.status">
            <span class="cell-caption">{{ t('witness.filterLabel') }}</span>
            <span class="progress-status">{{ statusLabel(req.status) }}</span>
            <div v-if="getProgress(req.status).percent" class="progress-line">
              <div class="progress-track"><i :style="{ width: getProgress(req.status).percent + '%', background: getProgress(req.status).color }"></i></div>
              <small>{{ getProgress(req.status).percent }}%</small>
            </div>
            <div v-if="stageProgressText(req)" class="status-stage-hint">{{ stageProgressText(req) }}</div>
          </td>
          <td class="votes-cell">
            <span class="cell-caption">{{ t('witness.witnessVotes') }}</span>
            <div class="vote-summary">
              <span class="pass">{{ t('witness.pass', { n: req.pass_count || 0 }) }}</span>
              <span class="fail">{{ t('witness.fail', { n: req.fail_count || 0 }) }}</span>
              <span v-if="req.abstain_count">{{ t('witness.abstain', { n: req.abstain_count }) }}</span>
            </div>
          </td>
          <td v-if="!standalone" class="actions-cell">
            <div class="row-actions">
              <a class="flow-entry-link" :href="detailRouteHref('recharge', req.request_id, node)" :title="traceText('detail')" :aria-label="traceText('detail') + ' ' + req.request_id" @click.stop><ArrowUpRight :size="16" aria-hidden="true" /></a>
              <button type="button" class="details-toggle" :aria-expanded="expandedRequests.has(req.request_id)" :aria-controls="'trace-' + req.request_id" :aria-label="t('witness.traceBreakdown') + ' ' + req.request_id" :title="t('witness.traceBreakdown')" @click.stop="toggleTrace(req.request_id)"><ChevronRight :size="16" aria-hidden="true" /></button>
            </div>
          </td>
        </tr>

        <tr v-if="isShelved(req) || hasArbitrationContext(req) || challengeResult[req.request_id]" class="context-row">
          <td :colspan="standalone ? 5 : 6">
            <div v-if="isShelved(req)" class="shelved-current">
              <strong>{{ t('witness.shelvedTitle') }}</strong>
              <span>{{ t('witness.previousDeadlineHeight') }} <b>H:{{ req.last_voting_deadline_height || req.deadline_height || '—' }}</b></span>
              <span>{{ t('witness.shelveHeight') }} <b>H:{{ req.shelve_height || '—' }}</b></span>
              <p>{{ shelveReasonText(req) }}</p>
            </div>
            <div v-if="hasArbitrationContext(req)" :class="['arbitration-current', getArbitrationState(req).tone]">
              <strong>{{ getArbitrationState(req).title }}</strong>
              <span v-if="req.challenge_id">{{ t('witness.arbitrationStatus.round') }} <b>{{ arbitrationRoundDisplay(req) }}</b></span>
              <span v-if="arbitrationDeadline(req)">{{ t('witness.arbitrationStatus.deadline') }} <b>H:{{ arbitrationDeadline(req) }}</b></span>
              <span v-else-if="req.challenge_status === 'CHALLENGE_PENDING_SELECTION' && challengeSelectionReadyHeight(req)">{{ t('witness.arbitratorSelectionReadyHeight') }} <b>H:{{ challengeSelectionReadyHeight(req) }}</b></span>
              <span v-if="req.challenge_id">{{ req.challenge_finalized ? traceText('finalVotes') : traceText('currentVotes') }} <b>{{ voteCountsText(req) }}</b></span>
              <span v-if="req.arbitration_required_votes">{{ traceText('threshold') }} <b>{{ req.arbitration_required_votes }}</b></span>
            </div>
            <div v-if="req.status?.includes('CHALLENGE_PERIOD')" class="challenge-actions">
              <div class="challenge-stake-chip" :class="{ loading: challengeStakeState(req.request_id).loading, error: !!challengeStakeState(req.request_id).error }" :title="challengeStakeDetails(req.request_id) || challengeStakeState(req.request_id).error">
                {{ t('witness.challengeStake') }} <b>{{ challengeStakeText(req.request_id) }}</b>
              </div>
              <span v-if="challengeStakeState(req.request_id).raw" class="challenge-stake-details">{{ challengeStakeDetails(req.request_id) }}</span>
              <button type="button" class="challenge-btn" :disabled="!!challengingId" @click.stop="submitChallenge(req)">
                {{ challengingId === req.request_id ? t('witness.challenging') : t('witness.challenge') }}
              </button>
            </div>
            <div v-if="challengeResult[req.request_id]" role="status" class="challenge-result" :class="{ error: challengeResult[req.request_id]?.startsWith(t('witness.errorPrefix')) }">{{ challengeResult[req.request_id] }}</div>
          </td>
        </tr>

        <tr v-if="standalone || expandedRequests.has(req.request_id)" :id="'trace-' + req.request_id" class="expanded-row">
          <td :colspan="standalone ? 5 : 6" class="details-pane">
                                                                                          
            <div class="embedded-flow-section">
              <div class="timeline-header">{{ traceText('title') }}</div>
              <ol class="evidence-trace" :aria-label="traceText('title')">
                <li v-for="(step, index) in traceFor(req).steps" :key="step.kind" :class="['evidence-step', step.kind, { active: step.active }]">
                  <span class="evidence-marker">{{ index + 1 }}</span>
                  <div class="evidence-body">
                    <strong>{{ traceStepTitle(step) }}</strong>
                    <span v-if="step.height" class="mono">H:{{ step.height }}</span>
                    <span v-if="step.deadline">{{ traceText('deadline') }} H:{{ step.deadline }}</span>
                    <span v-if="step.ballot">{{ traceText('ballot') }} {{ step.ballot }}</span>
                    <span v-if="step.waitingSelection">{{ traceText('waitingSelection') }}</span>
                    <span v-if="step.kind === 'witness'">{{ traceText('pass') }} {{ traceFor(req).originalCounts.pass }} / {{ traceText('fail') }} {{ traceFor(req).originalCounts.fail }}</span>
                    <span v-if="step.kind === 'arbitration' || step.kind === 'finalCourt'">{{ voteCountsText(req) }}<template v-if="req.arbitration_required_votes"> · {{ traceText('threshold') }} {{ req.arbitration_required_votes }}</template></span>
                  </div>
                </li>
              </ol>
              <p class="trace-scope">{{ traceText('scope') }}</p>
              <p v-if="traceFor(req).incomplete" class="trace-incomplete">{{ traceText('incomplete') }}</p>
            </div>

                                       
            <div class="meta-explorer">
              <div class="meta-item full">
                <span class="m-label">{{ t('witness.requestId') }}</span>
                <span class="hash-cell">
                  <span class="m-value mono highlight clickable" @click.stop="handleSelectTx(req.request_id)" :title="req.request_id">{{ req.request_id }}</span>
                  <button class="copy-btn" @click.stop="copyText(req.request_id, 'rid-' + req.request_id)" :title="t('witness.copy')">
                    <span v-if="copiedKey === 'rid-' + req.request_id" class="copied">✓</span>
                    <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                  </button>
                </span>
              </div>
              <div class="meta-item full">
                <span class="m-label">{{ t('witness.nativeTxHash') }}</span>
                <span class="hash-cell">
                  <span class="m-value mono clickable" @click.stop="handleSelectTx(req.request_id)" :title="req.native_tx_hash">{{ req.native_tx_hash || t('witness.none') }}</span>
                  <button v-if="req.native_tx_hash" class="copy-btn" @click.stop="copyText(req.native_tx_hash, 'nth-' + req.request_id)" :title="t('witness.copy')">
                    <span v-if="copiedKey === 'nth-' + req.request_id" class="copied">✓</span>
                    <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                  </button>
                </span>
              </div>
              <div class="meta-item">
                <span class="m-label">{{ t('witness.requester') }}</span>
                <span class="m-value mono">{{ req.requester_address || 'N/A' }}</span>
              </div>
              <div class="meta-item">
                <span class="m-label">{{ t('witness.tokenContract') }}</span>
                <span class="m-value mono">{{ req.native_contract || t('witness.native') }}</span>
              </div>
              <div class="meta-item">
                <span class="m-label">{{ t('witness.targetReceiver') }}</span>
                <span class="m-value mono">{{ req.receiver_address }}</span>
              </div>
              <div class="meta-item">
                <span class="m-label">{{ t('witness.consensusRound') }}</span>
                <span class="m-value bold">{{ consensusRoundText(req) }}</span>
              </div>
              <div v-if="selectionReadyHeight(req)" class="meta-item">
                <span class="m-label">{{ t('witness.selectionReadyHeight') }}</span>
                <span class="m-value bold highlight">H:{{ selectionReadyHeight(req) }}</span>
              </div>
              <div class="meta-item">
                <span class="m-label">{{ isShelved(req) ? t('witness.previousDeadlineHeight') : t('witness.deadlineHeight') }}</span>
                <span class="m-value bold highlight">{{ (isShelved(req) ? (req.last_voting_deadline_height || req.deadline_height) : req.deadline_height) || 'N/A' }}</span>
              </div>
              <div v-if="isShelved(req)" class="meta-item">
                <span class="m-label">{{ t('witness.shelveHeight') }}</span>
                <span class="m-value bold highlight">{{ req.shelve_height || 'N/A' }}</span>
              </div>
            </div>

            <div v-if="hasArbitrationContext(req)" :class="['arbitration-detail-panel', getArbitrationState(req).tone]">
              <div class="timeline-header arbitration">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 3v18"/><path d="M5 7h14"/><path d="m6 7 3 7H3l3-7Z"/><path d="m18 7 3 7h-6l3-7Z"/></svg>
                {{ t('witness.arbitrationStatus.title') }}
              </div>
              <div class="arb-detail-body">
                <div>
                  <h4>{{ getArbitrationState(req).title }}</h4>
                  <p>{{ getArbitrationState(req).body }}</p>
                </div>
                <div class="arb-detail-grid">
                  <div v-for="m in getArbitrationState(req).meta" :key="m.label" class="arb-detail-item">
                    <span>{{ m.label }}</span>
                    <b>{{ m.value }}</b>
                  </div>
                </div>
              </div>
            </div>

            <WitnessPassEvidenceCard :request="req" />

                                            
            <div v-if="req.selected_witnesses?.length" class="participants-section">
              <div class="timeline-header">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg>
                {{ t('witness.selectedWitnesses') }} <span class="count-badge">{{ req.selected_witnesses.length }}</span>
              </div>
              <div class="participant-list">
                <div v-for="addr in req.selected_witnesses" :key="addr" class="participant-item witness">
                  <div :class="['p-marker', getParticipantVoteClass(req, addr) || 'default']"></div>
                  <span class="mono">{{ truncate(addr, 12, 10) }}</span>
                </div>
              </div>
            </div>

                                      
            <div v-if="req.arbitrators?.length" class="participants-section arbitration">
              <div class="timeline-header arbitration">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>
                {{ t('witness.arbitrationPanel') }} <span class="count-badge arb">{{ req.arbitrators.length }}</span>
              </div>
              <div class="participant-list">
                <div v-for="addr in req.arbitrators" :key="addr" class="participant-item arbitrator">
                  <div :class="['p-marker', getArbitratorVoteClass(req, addr) || 'default']"></div>
                  <span class="mono">{{ truncate(addr, 12, 10) }}</span>
                </div>
              </div>
            </div>

            <div v-if="req.final_court?.length" class="participants-section arbitration">
              <div class="timeline-header arbitration">{{ t('witness.arbitrationStatus.courtTitle') }} · {{ t('witness.arbitrationStatus.courtSnapshot') }} H:{{ req.court_snapshot_height || '--' }}</div>
              <div class="participants-grid">
                <div v-for="address in req.final_court" :key="'court-' + address" class="participant-item" :title="address"><span class="mono">{{ truncate(address) }}</span></div>
              </div>
            </div>

                                                                             
            <div v-else-if="req.challenge_id && getStatusStr(req.status).includes('CHALLENGED')" class="participants-section pending-draw">
              <div class="timeline-header pending-draw">{{ t('witness.arbitratorDrawing') }}</div>
            </div>

                                           
            <div class="vote-timeline">
              <div class="timeline-header">{{ t('witness.auditTrail') }}</div>
              <div class="vote-entries">
                                        
                <div class="vote-entry-item intent" @click="handleSelectTx(req.request_id)">
                  <div class="v-marker intent"></div>
                  <div class="v-body">
                    <div class="v-header">
                      <span class="v-type">{{ t('witness.depositIntent') }}</span>
                      <span class="v-time">Block H:{{ req.create_height }}</span>
                    </div>
                    <div class="v-footer">{{ t('witness.triggeredBy', { chain: req.native_chain }) }}</div>
                  </div>
                </div>

                                                 
                <div v-for="vote in traceFor(req).originalVotes" :key="vote.tx_id || vote.witness_address"
                     class="vote-entry-item"
                     @click="handleSelectTx(vote.tx_id || '')">
                  <div :class="['v-marker', getVoteClass(vote)]"></div>
                  <div class="v-body">
                    <div class="v-header">
                      <span class="v-type">{{ getVoteLabel(vote) }}</span>
                      <span class="v-time">{{ formatTime(vote.timestamp) }}</span>
                    </div>
                    <div class="v-footer">
                      {{ t('witness.witnessLabel') }} <span class="mono">{{ truncate(vote.witness_address, 6, 6) }}</span>
                    </div>
                    <div class="v-tx-line">
                      {{ t('witness.txLabel') }} <span class="mono">{{ truncate(vote.tx_id, 10, 10) }}</span>
                    </div>
                  </div>
                </div>

                                          
                <template v-if="isFinalCourt(req) && traceFor(req).ordinaryVotes.length">
                  <p class="trace-scope">{{ traceText('ordinaryPositions') }}</p>
                  <div v-for="vote in traceFor(req).ordinaryVotes" :key="'ordinary-' + vote.witness_address" class="vote-entry-item arbitration" @click="handleSelectTx(vote.tx_id || '')">
                    <div :class="['v-marker', getVoteClass(vote)]"></div>
                    <div class="v-body">
                      <div class="v-header"><span class="v-type">{{ getVoteLabel(vote) }}</span><span class="v-time">{{ traceText('ballot') }} {{ vote.ballot_round || '--' }}</span></div>
                      <div class="v-footer mono">{{ truncate(vote.witness_address, 10, 10) }}</div>
                      <div v-if="vote.tx_id" class="v-tx-line mono">{{ truncate(vote.tx_id, 10, 10) }}</div>
                    </div>
                  </div>
                </template>
                <div v-for="vote in traceFor(req).currentVotes" :key="'arb-' + (vote.tx_id || vote.witness_address)"
                     class="vote-entry-item arbitration"
                     @click="handleSelectTx(vote.tx_id || '')">
                  <div :class="['v-marker', getVoteClass(vote)]"></div>
                  <div class="v-body">
                    <div class="v-header">
                      <span class="v-type">⚖️ {{ t('witness.arbitrationVoteLabel') }}: {{ getVoteLabel(vote) }}</span>
                      <span class="v-time">{{ formatTime(vote.timestamp) }}</span>
                    </div>
                    <div class="v-footer">
                      {{ t('witness.arbitratorLabel') }} <span class="mono">{{ truncate(vote.witness_address, 6, 6) }}</span>
                    </div>
                    <div v-if="vote.tx_id" class="v-tx-line">
                      {{ t('witness.txLabel') }} <span class="mono">{{ truncate(vote.tx_id, 10, 10) }}</span>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </td>
        </tr>
      </tbody>
    </table>

                        
    <div v-else-if="!loading" class="empty-state">
      <h3>{{ standalone ? traceText(error ? 'unavailable' : 'notFound') : t(requests.length ? 'witness.noMatch' : 'witness.noFlows') }}</h3>
      <p v-if="standalone || !requests.length">{{ error || (standalone ? requestId : t('witness.noFlowsDesc')) }}</p>
    </div>
    <div v-else class="request-loading" role="status">{{ standalone ? traceText('loading') : t('witness.syncing') }}</div>
  </div>
</template>

<style scoped>
.witness-dashboard {
  container-type: inline-size;
  min-width: 0;
  color: #d6dfeb;
  background: #101720;
  border: 1px solid #29323f;
  border-radius: 10px;
  font-variant-numeric: tabular-nums;
}
.request-loading, .empty-state { padding: 26px 14px; text-align: center; color: #96a4b8; font-size: 0.82rem; }
.empty-state h3 { margin: 0; color: #d6dfeb; font-size: 0.9rem; }
.empty-state p { margin: 4px 0 0; overflow-wrap: anywhere; }
.evidence-trace {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
  gap: 8px;
  padding: 0;
  margin: 6px 0 8px;
  list-style: none;
}
.evidence-step { display: flex; gap: 8px; padding: 9px; border: 1px solid #244238; border-radius: 6px; background: #0d201d; }
.evidence-marker { display: grid; place-items: center; width: 24px; height: 24px; flex-shrink: 0; color: #6ee7b7; border: 1px solid #27614d; border-radius: 50%; font-size: 12px; }
.evidence-body { display: flex; flex-direction: column; gap: 7px; min-width: 0; }
.evidence-body strong { font-size: 13px; color: #c7f4e5; }
.evidence-body > span { font-size: 11px; color: #94a3b8; overflow-wrap: anywhere; }
.evidence-step.active { border-color: #3b82f6; background: #101e35; }
.evidence-step.active .evidence-marker, .evidence-step.active strong { color: #93c5fd; }
.evidence-step.rejected { border-color: #7f343b; background: #28171f; }
.evidence-step.rejected .evidence-marker, .evidence-step.rejected strong { color: #fda4af; }
.trace-scope, .trace-incomplete { margin: 8px 0 0; line-height: 1.65; font-size: 12px; color: #94a3b8; }
.trace-incomplete { color: #c4aa71; }
@media (max-width: 600px) { .evidence-trace { grid-template-columns: 1fr; } }

.header-section {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 20px;
  padding: 12px 16px;
}
.request-list-title { display: flex; align-items: center; gap: 9px; margin: 0; font-size: 1rem; font-weight: 650; color: #f1f5f9; }
.request-list-title svg { color: #5eead4; }
.inline-stats, .inline-stats div, .filter-group, .filter-group label { display: flex; align-items: center; }
.inline-stats { flex-wrap: wrap; gap: 4px 12px; margin: 0; font-size: 0.76rem; }
.inline-stats div { gap: 5px; }
.inline-stats dt, .filter-group label { color: #a1afc0; }
.inline-stats dd { margin: 0; font-weight: 650; color: #eef2f8; }
.filter-group { margin-left: auto; flex-wrap: wrap; gap: 6px 12px; }
.filter-group label { gap: 5px; font-size: 0.75rem; }
.filter-select { min-width: 72px; max-width: 100%; height: 30px; padding: 2px 6px; border: 1px solid #354255; border-radius: 5px; background: #17202c; color: #e2e8f0; font: inherit; cursor: pointer; }
.witness-dashboard :is(button, a, select, summary):focus-visible { outline: 2px solid #67e8f9; outline-offset: 2px; }

.arbitration-rule-strip { padding: 0 16px; border-top: 1px solid #29323f; font-size: 0.75rem; }
.arbitration-rule-strip summary { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; min-height: 30px; color: #a8b5c5; cursor: pointer; list-style: none; }
.arbitration-rule-strip summary::-webkit-details-marker { display: none; }
.arbitration-rule-strip summary strong { color: #d1dbe8; font-weight: 600; }
.arbitration-rule-strip[open] summary svg { transform: rotate(90deg); }
.rule-content { padding: 0 0 12px; line-height: 1.5; }
.rule-content > p { margin: 2px 0 10px; color: #c4cfdd; }
.rule-content > p span { color: #9caec3; }
.rule-steps { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin: 0; padding: 0; list-style: none; }
.rule-steps li { border-left: 2px solid #335548; padding-left: 9px; }
.rule-steps b { color: #dce5f1; }
.rule-steps p, .rule-steps small { display: block; margin: 3px 0 0; color: #9dabbe; font-size: inherit; }

.requests-list { width: 100%; table-layout: fixed; border-collapse: collapse; text-align: left; }
.col-id { width: 22%; }
.col-amount { width: 17%; }
.col-receiver { width: 17%; }
.col-status { width: 16%; }
.col-votes { width: 17%; }
.col-actions { width: 11%; }
.requests-list th { background: #18212d; color: #a5b5c9; font-weight: 550; font-size: 0.72rem; }
.requests-list th, .card-main-content td { padding: 6px 9px; }
.requests-list th:first-child, .card-main-content td:first-child { padding-left: 16px; }
.requests-list th:last-child, .card-main-content td:last-child { padding-right: 16px; }
.action-heading { text-align: right; }
.card-main-content { height: 51px; border-top: 1px solid #28313e; cursor: pointer; }
.card-main-content:hover, .request-card.expanded { background: #151e2a; }
.card-main-content td { vertical-align: middle; line-height: 1.35; }
.standalone-request .card-main-content { cursor: default; }
.req-id-short, .recipient-addr, .amount-val { font-family: var(--font-mono, monospace); font-size: 0.78rem; }
.req-id-short, .recipient-addr, .amount-val, .asset-meta { display: block; overflow-wrap: anywhere; }
.req-id-short { text-decoration: none; color: #a8b9ff; }
a.req-id-short:hover { color: #c8d3ff; text-decoration: underline; }
.amount-val { font-weight: 650; color: #eff4fa; }
.row-meta { display: flex; flex-wrap: wrap; gap: 0 7px; margin-top: 3px; color: #a0afc2; font-size: 0.68rem; }
.asset-meta { text-transform: uppercase; }
.recipient-addr { color: #c0ccda; }
.cell-caption { display: none; }
.progress-status { display: block; font-size: 0.75rem; color: #e1e9f2; }
.progress-line { display: flex; gap: 5px; align-items: center; max-width: 108px; margin-top: 3px; }
.progress-line small { font-size: 0.65rem; color: #a6b4c7; }
.progress-track { flex: 1; height: 3px; background: #334054; border-radius: 1em; overflow: hidden; }
.progress-track i { display: block; height: 100%; }
.vote-summary { display: flex; flex-wrap: wrap; gap: 3px 9px; font-size: 0.72rem; color: #a2b1c4; }
.vote-summary span { white-space: nowrap; }
.vote-summary .pass { color: #79d8b6; }
.vote-summary .fail { color: #efabb0; }
.row-actions { display: flex; justify-content: flex-end; gap: 3px; }
.row-actions :is(a, button) { display: inline-grid; place-items: center; flex-shrink: 0; width: 29px; height: 29px; padding: 0; color: #bdcadd; background: transparent; border: 1px solid transparent; border-radius: 5px; cursor: pointer; }
.row-actions :is(a, button):hover, .details-toggle[aria-expanded="true"] { color: #c9d5ff; background: #202e41; border-color: #374861; }
.details-toggle[aria-expanded="true"] svg { transform: rotate(90deg); }

.context-row td { padding: 0 16px 7px; }
.shelved-current, .arbitration-current, .challenge-actions { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 15px; padding: 4px 10px; border-left: 2px solid #648abd; color: #a6b6ca; background: #172331; font-size: 0.75rem; }
.shelved-current, .arbitration-current.final-round, .challenge-actions { border-left-color: #be954b; background: #242119; }
.shelved-current strong, .arbitration-current.final-round strong { color: #efd29c; }
.arbitration-current.closed { border-left-color: #4d9b7c; }
.arbitration-current.closed-warn { border-left-color: #ca7f86; }
.shelved-current p { flex-basis: 100%; margin: 0; }
.arbitration-current b, .shelved-current b { color: #d7e1ee; font-weight: 550; }
.arbitration-current strong { color: #c9d9ec; }
.challenge-actions { align-items: center; gap: 4px 10px; }

                      
.details-pane {
  background: rgba(0, 0, 0, 0.25);
  border-top: 1px solid rgba(255, 255, 255, 0.03);
  padding: 12px 16px;
}

.meta-explorer {
  display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 16px;
  margin-bottom: 14px;
}

.meta-item { display: flex; flex-direction: column; gap: 4px; }
.meta-item.full { grid-column: span 2; }
.m-label { font-size: 0.6rem; font-weight: 700; color: #475569; text-transform: uppercase; letter-spacing: 0.05em; }
.m-value { overflow-wrap: anywhere; font-size: 0.75rem; font-weight: 500; color: #94a3b8; }
.m-value.mono { font-family: 'JetBrains Mono', monospace; }
.m-value.highlight { color: #818cf8; }
.m-value.clickable { cursor: pointer; color: #38bdf8; text-decoration: underline; text-underline-offset: 4px; word-break: break-all; }
.m-value.clickable:hover { color: #7dd3fc; }
.hash-cell { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; }
.hash-cell .m-value { flex: 1; min-width: 0; word-break: break-all; }
.copy-btn {
  flex-shrink: 0; width: 22px; height: 22px; display: inline-flex; align-items: center; justify-content: center;
  background: rgba(255,255,255,0.04); border: 1px solid rgba(255,255,255,0.08); border-radius: 6px;
  color: #94a3b8; cursor: pointer; padding: 0; transition: all 0.15s;
}
.copy-btn:hover { background: rgba(56,189,248,0.12); border-color: rgba(56,189,248,0.4); color: #7dd3fc; }
.copy-btn .copied { color: #34d399; font-size: 0.85rem; font-weight: 800; }

.arbitration-detail-panel {
  margin-bottom: 24px;
  padding: 16px 20px;
  border-radius: 12px;
  border: 1px solid rgba(148, 163, 184, 0.12);
  background: rgba(15, 23, 42, 0.28);
}
.arbitration-detail-panel.final-round {
  border-color: rgba(245, 158, 11, 0.2);
  background: rgba(245, 158, 11, 0.045);
}
.arbitration-detail-panel.closed {
  border-color: rgba(34, 197, 94, 0.18);
  background: rgba(34, 197, 94, 0.04);
}
.arbitration-detail-panel.closed-warn {
  border-color: rgba(239, 68, 68, 0.18);
  background: rgba(239, 68, 68, 0.04);
}
.arb-detail-body {
  display: grid;
  grid-template-columns: minmax(180px, 0.9fr) minmax(0, 1.8fr);
  gap: 16px;
  align-items: start;
}
.arb-detail-body h4 { margin: 0; color: #f8fafc; font-size: 0.9rem; }
.arb-detail-body p { margin: 6px 0 0; color: #94a3b8; font-size: 0.76rem; line-height: 1.45; }
.arb-detail-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}
.arb-detail-item {
  min-width: 0;
  padding: 8px 10px;
  border-radius: 8px;
  background: rgba(2, 6, 23, 0.28);
  border: 1px solid rgba(255, 255, 255, 0.04);
}
.arb-detail-item span {
  display: block;
  color: #64748b;
  font-size: 0.6rem;
  font-weight: 800;
  text-transform: uppercase;
  letter-spacing: 0.04em;
}
.arb-detail-item b {
  display: block;
  margin-top: 4px;
  color: #e2e8f0;
  font-size: 0.72rem;
  font-family: 'JetBrains Mono', monospace;
  word-break: break-word;
}

                   
.vote-timeline { margin-top: 24px; }
.timeline-header { font-size: 0.7rem; font-weight: 800; color: #a3b2c6; text-transform: uppercase; margin-bottom: 8px; }

.vote-entries { display: flex; flex-direction: column; gap: 12px; }

.vote-entry-item {
  display: flex; gap: 16px; padding: 12px;
  background: rgba(255, 255, 255, 0.02);
  border: 1px solid rgba(255, 255, 255, 0.03);
  border-radius: 10px;
  cursor: pointer; transition: all 0.2s;
}
.vote-entry-item:hover {
  background: rgba(255, 255, 255, 0.04);
  transform: translateX(4px);
  border-color: rgba(255,255,255,0.08);
}
.vote-entry-item.arbitration { background: rgba(245, 158, 11, 0.05); border-color: rgba(245, 158, 11, 0.15); }
.vote-entry-item.arbitration:hover { background: rgba(245, 158, 11, 0.09); border-color: rgba(245, 158, 11, 0.3); }
.vote-entry-item.arbitration .v-type { color: #fbbf24; }

.v-marker { width: 4px; border-radius: 2px; flex-shrink: 0; }
.v-marker.intent { background: #818cf8; }
.v-marker.pass { background: #10b981; }
.v-marker.fail { background: #ef4444; }
.v-marker.abstain { background: #64748b; }

.v-body { flex: 1; display: flex; flex-direction: column; gap: 4px; }
.v-header { display: flex; justify-content: space-between; align-items: center; }
.v-type { font-size: 0.7rem; font-weight: 800; color: #fff; }
.v-time { font-size: 0.65rem; color: #475569; font-weight: 600; }
.v-footer { font-size: 0.7rem; color: #94a3b8; }
.v-tx-line { font-size: 0.65rem; color: #475569; font-style: italic; }

.embedded-flow-section {
  margin: 0 0 14px;
  background: rgba(0, 0, 0, 0.2);
  border-radius: 12px;
  padding: 12px;
  border: 1px solid rgba(255, 255, 255, 0.02);
}

.mono { font-family: var(--font-mono, monospace); }

.challenge-btn {
  display: flex; align-items: center; gap: 6px;
  font-size: 0.7rem; font-weight: 800; color: #fbbf24;
  background: rgba(245,158,11,0.1); border: 1px solid rgba(245,158,11,0.25);
  padding: 4px 12px; border-radius: 8px; cursor: pointer; transition: all 0.2s;
  white-space: nowrap;
}
.challenge-btn:hover:not(:disabled) { background: #f59e0b; color: #111; }
.challenge-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.challenge-stake-chip {
  display: flex; align-items: center; gap: 6px;
  font-size: 0.72rem; font-weight: 700; color: #fbbf24;
  background: rgba(245,158,11,0.08); border: 1px solid rgba(245,158,11,0.18);
  padding: 4px 10px; border-radius: 8px; white-space: nowrap;
}
.challenge-stake-chip.loading { color: #93c5fd; border-color: rgba(96,165,250,0.24); background: rgba(59,130,246,0.08); }
.challenge-stake-chip.error { color: #f87171; border-color: rgba(248,113,113,0.22); background: rgba(239,68,68,0.08); }
.challenge-stake-details { font-size: 0.68rem; color: var(--text-secondary, #94a3b8); }
.challenge-result { font-size: 0.75rem; color: #34d399; padding: 6px 12px; background: rgba(16,185,129,0.08); border-radius: 8px; margin-top: 8px; }
.challenge-result.error { color: #f87171; background: rgba(239,68,68,0.08); }


                                                             
.participants-section {
  margin-top: 20px;
  background: rgba(0, 0, 0, 0.15);
  border-radius: 12px;
  padding: 16px 20px;
  border: 1px solid rgba(255, 255, 255, 0.03);
}
.participants-section.arbitration {
  border-color: rgba(245, 158, 11, 0.15);
  background: rgba(245, 158, 11, 0.04);
}

.timeline-header { display: flex; align-items: center; gap: 8px; }
.timeline-header.arbitration { color: #fbbf24; }

.participants-section.pending-draw {
  border-color: rgba(168, 85, 247, 0.2);
  background: rgba(168, 85, 247, 0.04);
  padding: 10px 12px;
  font-size: 0.8rem;
}
.timeline-header.pending-draw { color: #c084fc; font-style: italic; }

.count-badge {
  font-size: 0.6rem; font-weight: 800;
  background: rgba(99, 102, 241, 0.15); color: #818cf8;
  padding: 2px 8px; border-radius: 99px;
}
.count-badge.arb { background: rgba(245, 158, 11, 0.15); color: #fbbf24; }

.participant-list {
  display: flex; flex-wrap: wrap; gap: 8px;
  margin-top: 12px;
}

.participant-item {
  display: flex; align-items: center; gap: 8px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.04);
  padding: 6px 12px; border-radius: 8px;
  font-size: 0.75rem; color: #94a3b8;
  transition: all 0.2s;
}
.participant-item:hover { background: rgba(255, 255, 255, 0.06); border-color: rgba(255, 255, 255, 0.08); }

.participant-item.arbitrator { border-color: rgba(245, 158, 11, 0.1); }
.participant-item.arbitrator:hover { border-color: rgba(245, 158, 11, 0.25); }

.p-marker { width: 6px; height: 6px; border-radius: 50%; flex-shrink: 0; }
.p-marker.default { background: #fbbf24; box-shadow: 0 0 6px #fbbf2466; }
.p-marker.voted-pass { background: #10b981; box-shadow: 0 0 6px #10b98166; }
.p-marker.voted-fail { background: #ef4444; box-shadow: 0 0 6px #ef444466; }
.p-marker.voted-abstain { background: #64748b; box-shadow: 0 0 6px #64748b66; }

@container (max-width: 780px) {
  .header-section { gap: 8px 14px; }
  .filter-group { margin-left: 0; }
  .rule-steps { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .arb-detail-body { grid-template-columns: 1fr; }
}
@container (max-width: 690px) {
  .header-section { padding: 8px 10px; gap: 6px 10px; }
  .request-list-title { font-size: 0.92rem; gap: 6px; }
  .inline-stats { gap: 3px 10px; font-size: 0.72rem; }
  .filter-group { width: 100%; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 5px 8px; }
  .filter-group label { flex-direction: column; align-items: stretch; gap: 2px; font-size: 0.66rem; }
  .filter-select { width: 100%; height: 34px; font-size: 16px; }
  .arbitration-rule-strip { padding-inline: 10px; font-size: 0.72rem; }
  .requests-list, .request-card, .expanded-row, .context-row, .expanded-row > td, .context-row > td { display: block; }
  .requests-list thead, .requests-list colgroup { display: none; }
  .card-main-content {
    display: grid; grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-areas: "id amount" "receiver status" "votes actions";
    align-items: center; gap: 3px 8px; height: auto; padding: 6px 10px;
  }
  .card-main-content td, .card-main-content td:first-child, .card-main-content td:last-child { min-width: 0; padding: 0; }
  .id-cell { grid-area: id; }
  .amount-cell { grid-area: amount; }
  .receiver-cell { grid-area: receiver; }
  .status-cell { grid-area: status; }
  .votes-cell { grid-area: votes; }
  .actions-cell { grid-area: actions; align-self: end; }
  .row-actions { justify-content: flex-end; }
  .row-actions :is(a, button) { width: 32px; height: 32px; background: #1b2634; }
  .cell-caption { display: block; font-size: 0.64rem; color: #a1b0c2; margin-bottom: 1px; }
  .amount-cell .cell-caption, .status-cell .cell-caption { display: none; }
  .receiver-cell, .votes-cell { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 5px; }
  .receiver-cell .cell-caption, .votes-cell .cell-caption { margin: 0; }
  .status-cell .progress-line { margin-top: 1px; }
  .context-row > td { padding: 0 10px 6px; }
  .details-pane { padding: 9px 10px; }
  .embedded-flow-section { padding: 9px; margin-bottom: 8px; }
  .evidence-step { padding: 7px; gap: 6px; }
  .evidence-body { gap: 3px; }
  .rule-steps { grid-template-columns: minmax(0, 1fr); gap: 7px; }
  .meta-explorer { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 10px; margin-bottom: 10px; }
  .meta-item { gap: 2px; }
  .meta-item.full { grid-column: 1 / -1; }
  .arbitration-detail-panel { margin-bottom: 10px; padding: 10px; }
  .arb-detail-body { gap: 8px; }
  .arb-detail-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
  .arb-detail-item { padding: 6px 8px; }
  .participants-section { margin-top: 10px; padding: 10px; border-radius: 9px; }
  .participant-list { gap: 5px; margin-top: 8px; }
  .participant-item { padding: 4px 8px; font-size: 0.7rem; }
  .vote-timeline { margin-top: 10px; }
  .vote-entries { gap: 6px; }
  .vote-entry-item { padding: 8px 10px; gap: 10px; }
  .standalone-request .card-main-content { grid-template-areas: "id id" "amount receiver" "status votes"; }
}
.standalone-request .cell-caption { display: block; font-size: 0.68rem; color: #a1b0c2; margin-bottom: 3px; }
.status-stage-hint { margin-top: 3px; font-size: 0.7rem; color: #fbbf24; line-height: 1.35; }
</style>
