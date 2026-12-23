<script setup lang="ts">
import { computed, nextTick, ref, onMounted, onUnmounted, watch } from 'vue'
import { ArrowUpFromLine, RefreshCw, Search, X } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import type {
  FrostWithdrawJobItem,
  FrostWithdrawJobPage,
  FrostWithdrawMonitorInvalidation,
  FrostWithdrawMonitorPageResponse,
  FrostWithdrawMonitorSection,
  FrostWithdrawQueueItem,
  FrostWithdrawQueuePage,
} from '../../types'
import { APIRequestError, fetchFrostWithdrawMonitorPage } from '../../api'
import { navigateToDetail, detailRouteHref } from '../../detailRoutes'
import { assetDisplayLabel, formatAssetAmount } from '../../assetMetadata'
import { subscribe, unsubscribe } from '../../useWebSocket'
import AssetIcon from '../AssetIcon.vue'

const { t, te } = useI18n()
const WITHDRAW_PAGE_LIMIT = 25
const INVALIDATION_DEBOUNCE_MS = 500
const WITHDRAW_MONITOR_TOPIC = 'withdraw_monitor_v2'
const FROST_CHAIN_OPTIONS = ['BTC', 'ETH', 'BNB', 'TRX', 'BASE', 'ARB'] as const

type PageSection = Exclude<FrostWithdrawMonitorSection, 'all'>
type PageDirection = 'next' | 'previous'

interface QueuePageView extends FrostWithdrawQueuePage {
  cursors: string[]
}

interface JobPageView extends FrostWithdrawJobPage {
  cursors: string[]
}

type LoadIntent =
  | { kind: 'all'; reason: 'initial' | 'filter' | 'manual' | 'invalidation'; expectedRevision?: string }
  | { kind: 'section'; section: PageSection; cursor: string; direction: PageDirection }

const emit = defineEmits(['select-tx'])

const props = defineProps<{
  node: string
}>()

function emptyQueuePage(): QueuePageView {
  return { items: [], has_more: false, total: 0, cursors: [''] }
}

function emptyJobPage(): JobPageView {
  return { items: [], has_more: false, total: 0, cursors: [''] }
}

function queuePageView(page?: FrostWithdrawQueuePage, cursors: string[] = ['']): QueuePageView {
  return {
    items: page?.items || [],
    next_cursor: page?.next_cursor,
    has_more: !!page?.has_more,
    total: page?.total || 0,
    cursors,
  }
}

function jobPageView(page?: FrostWithdrawJobPage, cursors: string[] = ['']): JobPageView {
  return {
    items: page?.items || [],
    next_cursor: page?.next_cursor,
    has_more: !!page?.has_more,
    total: page?.total || 0,
    cursors,
  }
}

const pendingPage = ref<QueuePageView>(emptyQueuePage())
const jobsPage = ref<JobPageView>(emptyJobPage())
const completedPage = ref<QueuePageView>(emptyQueuePage())
const unassignedTaskWithdraws = ref<FrostWithdrawQueueItem[]>([])
const revision = ref('')
const loading = ref(false)
const error = ref('')
const selectedChain = ref('')

const pendingQueue = computed(() => pendingPage.value.items)
const activeJobs = computed(() => jobsPage.value.items)
const completedQueue = computed(() => completedPage.value.items)
const visibleQueue = computed(() => [
  ...pendingQueue.value,
  ...completedQueue.value,
  ...unassignedTaskWithdraws.value,
])

const availableChains = computed(() => {
  const set = new Set<string>(FROST_CHAIN_OPTIONS)
  visibleQueue.value.forEach(item => item.chain && set.add(item.chain.toUpperCase()))
  activeJobs.value.forEach(job => job.chain && set.add(job.chain.toUpperCase()))
  return Array.from(set).sort()
})

let isMounted = false
let selectionVersion = 0
let queuedIntent: LoadIntent | null = null
let activeDrain: Promise<void> | null = null
let activeController: AbortController | null = null
let invalidationTimer: number | null = null
let invalidationRevision = ''

function resetPages() {
  pendingPage.value = emptyQueuePage()
  jobsPage.value = emptyJobPage()
  completedPage.value = emptyQueuePage()
  unassignedTaskWithdraws.value = []
  revision.value = ''
}

function clearInvalidationTimer() {
  if (invalidationTimer !== null) window.clearTimeout(invalidationTimer)
  invalidationTimer = null
  invalidationRevision = ''
}

function applyAllResponse(response: FrostWithdrawMonitorPageResponse) {
  pendingPage.value = queuePageView(response.pending)
  jobsPage.value = jobPageView(response.jobs)
  completedPage.value = queuePageView(response.completed)
  unassignedTaskWithdraws.value = response.unassigned_tasks || []
  revision.value = response.revision || ''
}

function nextCursorStack(current: string[], cursor: string, direction: PageDirection): string[] {
  if (direction === 'next') return [...current, cursor]
  return current.length > 1 ? current.slice(0, -1) : ['']
}

function applySectionResponse(intent: Extract<LoadIntent, { kind: 'section' }>, response: FrostWithdrawMonitorPageResponse) {
  if (intent.section === 'pending' && response.pending) {
    pendingPage.value = queuePageView(response.pending, nextCursorStack(pendingPage.value.cursors, intent.cursor, intent.direction))
  } else if (intent.section === 'jobs' && response.jobs) {
    jobsPage.value = jobPageView(response.jobs, nextCursorStack(jobsPage.value.cursors, intent.cursor, intent.direction))
    if (response.unassigned_tasks) unassignedTaskWithdraws.value = response.unassigned_tasks
  } else if (intent.section === 'completed' && response.completed) {
    completedPage.value = queuePageView(response.completed, nextCursorStack(completedPage.value.cursors, intent.cursor, intent.direction))
  }
}

function enqueueLoad(intent: LoadIntent) {
  if (!isMounted || !props.node) return
  queuedIntent = intent
  if (activeDrain) return

  activeDrain = (async () => {
    loading.value = true
    try {
      while (isMounted && queuedIntent) {
        const current = queuedIntent
        queuedIntent = null
        if (current.kind === 'all' && current.reason === 'invalidation' && current.expectedRevision && current.expectedRevision === revision.value) {
          continue
        }
        await performLoad(current)
      }
    } finally {
      loading.value = false
      activeDrain = null
      if (isMounted && queuedIntent) enqueueLoad(queuedIntent)
    }
  })()
}

async function performLoad(intent: LoadIntent) {
  const requestVersion = selectionVersion
  const node = props.node
  const chain = selectedChain.value.toLowerCase()
  const section = intent.kind === 'all' ? 'all' : intent.section
  const cursor = intent.kind === 'section' ? intent.cursor : ''
  const controller = new AbortController()
  activeController = controller

  try {
    const response = await fetchFrostWithdrawMonitorPage(node, section, chain, cursor, WITHDRAW_PAGE_LIMIT, controller.signal)
    if (!isMounted || requestVersion !== selectionVersion || node !== props.node || chain !== selectedChain.value.toLowerCase()) return

    if (intent.kind === 'section' && revision.value && response.revision !== revision.value) {
      enqueueLoad({ kind: 'all', reason: 'invalidation', expectedRevision: response.revision })
      return
    }

    if (intent.kind === 'all') applyAllResponse(response)
    else applySectionResponse(intent, response)
    error.value = ''
  } catch (err: unknown) {
    if (controller.signal.aborted || !isMounted || requestVersion !== selectionVersion) return
    if (intent.kind === 'section' && err instanceof APIRequestError && err.status === 409) {
      enqueueLoad({ kind: 'all', reason: 'invalidation' })
      return
    }
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (activeController === controller) activeController = null
  }
}

function restartSelection(reason: 'initial' | 'filter') {
  selectionVersion++
  closeJobDetail()
  activeController?.abort()
  clearInvalidationTimer()
  resetPages()
  error.value = ''
  enqueueLoad({ kind: 'all', reason })
}

function onInvalidation(data: FrostWithdrawMonitorInvalidation | null) {
  if (!data?.invalidated) return
  const incomingRevision = String(data.revision || '')
  if (incomingRevision && incomingRevision === revision.value) return
  invalidationRevision = incomingRevision
  if (invalidationTimer !== null) return
  invalidationTimer = window.setTimeout(() => {
    invalidationTimer = null
    const expectedRevision = invalidationRevision
    invalidationRevision = ''
    if (expectedRevision && expectedRevision === revision.value) return
    enqueueLoad({ kind: 'all', reason: 'invalidation', expectedRevision })
  }, INVALIDATION_DEBOUNCE_MS)
}

function manualRefresh() {
  clearInvalidationTimer()
  enqueueLoad({ kind: 'all', reason: 'manual' })
}

function pageState(section: PageSection): QueuePageView | JobPageView {
  if (section === 'pending') return pendingPage.value
  if (section === 'jobs') return jobsPage.value
  return completedPage.value
}

function changePage(section: PageSection, direction: PageDirection) {
  if (loading.value) return
  const state = pageState(section)
  const cursor = direction === 'next'
    ? state.next_cursor || ''
    : state.cursors[state.cursors.length - 2] || ''
  if (direction === 'next' && (!state.has_more || !cursor)) return
  if (direction === 'previous' && state.cursors.length <= 1) return
  enqueueLoad({ kind: 'section', section, cursor, direction })
}

function totalPages(total: number): number {
  return Math.max(1, Math.ceil(total / WITHDRAW_PAGE_LIMIT))
}

onMounted(() => {
  isMounted = true
  if (props.node) subscribe(WITHDRAW_MONITOR_TOPIC, { node: props.node }, onInvalidation)
  restartSelection('initial')
})

watch(() => props.node, () => {
  if (!isMounted) return
  if (props.node) subscribe(WITHDRAW_MONITOR_TOPIC, { node: props.node }, onInvalidation)
  else unsubscribe(WITHDRAW_MONITOR_TOPIC, onInvalidation)
  restartSelection('filter')
})

watch(selectedChain, () => {
  if (isMounted) restartSelection('filter')
})

onUnmounted(() => {
  isMounted = false
  selectionVersion++
  queuedIntent = null
  activeController?.abort()
  clearInvalidationTimer()
  unsubscribe(WITHDRAW_MONITOR_TOPIC, onInvalidation)
})

function formatAmount(amount: string, asset?: string): string {
  return formatAssetAmount(amount, asset)
}

function getJobStatusClass(status: string): string {
  const s = (status || '').toUpperCase()
  if (s === 'CANCELLED') return 'cancelled'
  if (s === 'SIGNED' || s === 'SIGN_DONE' || s === 'WAIT_SUBMIT') return 'signed'
  if (s === 'CLAIMED' || s === 'SIGNING' || s === 'WAIT_START_SIGNING' || s === 'PLANNED') return 'signing'
  if (s === 'WAIT_GUARDIAN' || s === 'WAIT_UTXO' || s === 'WAIT_ACTIVE_VAULT' || s === 'WAIT_VAULT_BALANCE' || s === 'WAIT_SELECT_VAULT' || s === 'PLANNING_WAITING') return 'waiting'
  if (s === 'FAILED' || s === 'SIGN_FAILED' || s === 'PLAN_FAILED' || s === 'PLANNING_FAILED') return 'failed'
  return 'queued'
}

function shortID(value?: string) {
  if (!value) return '—'
  return value.length > 16 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value
}

function assetCaption(chain: string, asset: string) {
  const label = assetDisplayLabel(asset) || t('withdrawClaim.unrecognizedToken')
  const network = chain.toUpperCase()
  const qualified = label.toUpperCase()
  if (!network || qualified === network || qualified.startsWith(network + '.')) return label
  return `${network} · ${label}`
}

function getRuntimeStatus(item: FrostWithdrawQueueItem): string {
  const chainStatus = item.status?.toUpperCase()
  if (chainStatus === 'CANCELLED' || chainStatus === 'SIGNED') return chainStatus
  return (item.derived_status && item.derived_status.trim().toUpperCase()) || (chainStatus === 'SIGNING' ? 'SIGNING' : 'QUEUED')
}

function getRuntimeStatusLabel(status: string): string {
  const s = (status || '').toUpperCase()
  const key = `withdrawQueue.status.${s}`
  if (te(key)) return t(key)
  return status || t('withdrawQueue.status.UNKNOWN')
}

function getJobDisplayStatus(job: FrostWithdrawJobItem): string {
  return (job.derived_status || job.status || 'QUEUED').toUpperCase()
}

const sections = computed(() => [
  { key: 'pending', title: 'panelQueue', empty: 'emptyQueue', page: pendingPage.value },
  { key: 'jobs', title: 'panelJobs', empty: 'emptyJobs', page: jobsPage.value },
  { key: 'completed', title: 'panelCompleted', empty: 'emptyCompleted', page: completedPage.value },
] as const)

const selectedJob = ref<FrostWithdrawJobItem | null>(null)
const jobDialog = ref<HTMLDialogElement>()
const visibleByID = computed(() => new Map(visibleQueue.value.map(item => [item.withdraw_id, item])))
const jobWithdraws = computed(() => {
  const ids = selectedJob.value?.withdraw_ids || []
  return ids.map(id => ({ id, item: visibleByID.value.get(id) }))
})

function jobAmount(job: FrostWithdrawJobItem) {
  const ids = job.withdraw_ids || []
  const chain = job.chain.toUpperCase()
  if (chain === 'BTC' || Math.max(job.withdraw_count, ids.length) <= 1) {
    return { asset: job.asset, amount: job.total_amount }
  }
                                                                            
                                                                                
  const visible = visibleByID.value
  if (ids.length !== job.withdraw_count || ids.length > visible.size) return
  const seen = new Set<string>()
  let asset = ''
  let total = 0n
  for (const id of ids) {
    if (seen.has(id)) return
    seen.add(id)
    const item = visible.get(id)
    if (!item?.asset || item.chain.toUpperCase() !== chain || !/^\d+$/.test(item.amount)) return
    if (asset && item.asset !== asset) return
    asset = item.asset
    total += BigInt(item.amount)
  }
  return { asset, amount: total.toString() }
}

const jobRows = computed(() => activeJobs.value.map(job => ({ job, total: jobAmount(job) })))
const selectedTotal = computed(() => selectedJob.value && jobAmount(selectedJob.value))

async function openJobDetail(job: FrostWithdrawJobItem) {
  selectedJob.value = job
  await nextTick()
  jobDialog.value?.showModal()
}

function closeJobDetail() {
  jobDialog.value?.close()
  selectedJob.value = null
}

function normalizeTxLookupId(txId: string): string {
  const value = txId.trim()
  return /^[0-9a-fA-F]{64}$/.test(value) ? `0x${value}` : value
}

function getInspectableTxId(item: FrostWithdrawQueueItem): string {
  return normalizeTxLookupId(item.tx_id || item.request_tx_id || '')
}

function inspectTx(item: FrostWithdrawQueueItem) {
  const txId = getInspectableTxId(item)
  if (txId) emit('select-tx', txId)
}
</script>

<template>
  <div class="withdraw-dashboard">
    <header class="monitor-toolbar">
      <h2 class="monitor-title"><ArrowUpFromLine :size="18" aria-hidden="true" />{{ t('withdrawQueue.title') }}</h2>
      <span v-if="revision || (!loading && !error)" class="monitor-counts">{{ t('withdrawQueue.subtitle', { pending: pendingPage.total, jobs: jobsPage.total, completed: completedPage.total }) }}</span>
      <div class="monitor-controls">
        <label>{{ t('witness.chainLabel') }}
          <select v-model="selectedChain" class="chain-filter">
            <option value="">{{ t('withdrawQueue.chainAll') }}</option>
            <option v-for="chain in availableChains" :key="chain" :value="chain">{{ chain }}</option>
          </select>
        </label>
        <button type="button" class="refresh-btn" :disabled="loading" @click="manualRefresh">
          <RefreshCw :size="14" :class="{ spin: loading }" aria-hidden="true" />
          {{ t(loading ? 'withdrawQueue.updating' : 'withdrawQueue.refresh') }}
        </button>
      </div>
    </header>
    <p v-if="error" role="alert" class="error-alert">{{ error }}</p>

    <div class="queue-panels" :class="{
      split: pendingQueue.length && (activeJobs.length || unassignedTaskWithdraws.length),
      'history-split': pendingQueue.length && completedQueue.length && !activeJobs.length && !unassignedTaskWithdraws.length,
    }">
      <section v-for="section in sections" :key="section.key" class="panel" :data-section="section.key" :aria-labelledby="'withdraw-' + section.key">
        <header class="panel-head">
          <h3 :id="'withdraw-' + section.key">{{ t('withdrawQueue.' + section.title) }}</h3>
          <span class="panel-count">{{ revision || (!loading && !error) ? section.page.total : '—' }}</span>
          <span v-if="section.key === 'pending'" class="history-scope" data-testid="pending-batch-hint">{{ t('withdrawQueue.pendingBatchHint') }}</span>
          <span v-if="section.key === 'completed'" class="history-scope">{{ t('withdrawQueue.historyScope') }}</span>
          <span v-if="!loading && !error && !section.page.items.length && !(section.key === 'jobs' && unassignedTaskWithdraws.length)" class="section-empty">{{ t('withdrawQueue.' + section.empty) }}</span>
        </header>

        <table v-if="section.key !== 'jobs' && section.page.items.length" class="monitor-table requests" :aria-labelledby="'withdraw-' + section.key">
          <colgroup><col class="id-col" /><col class="asset-col" /><col class="receiver-col" /><col class="stage-col" /></colgroup>
          <thead><tr>
            <th scope="col">{{ t('withdrawQueue.colId') }}</th>
            <th scope="col">{{ t('withdrawQueue.colAsset') }} / {{ t('withdrawQueue.colAmount') }}</th>
            <th scope="col">{{ t('withdrawDetail.receiver') }}</th>
            <th scope="col">{{ t('withdrawQueue.colStage') }}</th>
          </tr></thead>
          <tbody>
            <tr v-for="item in section.page.items" :key="item.withdraw_id" class="table-row" @click="navigateToDetail('withdraw', item.withdraw_id, node)">
              <td class="id-cell">
                <div class="id-actions">
                  <a class="id-link mono" :href="detailRouteHref('withdraw', item.withdraw_id, node)" :title="item.withdraw_id" @click.stop>{{ shortID(item.withdraw_id) }}</a>
                  <button type="button" class="mini-inspect" :disabled="!getInspectableTxId(item)"
                    :title="t(getInspectableTxId(item) ? 'withdrawQueue.inspectTx' : 'withdrawQueue.inspectNone')" :aria-label="t('withdrawQueue.inspectTx') + ' ' + item.withdraw_id" @click.stop="inspectTx(item)">
                    <Search :size="14" aria-hidden="true" />
                  </button>
                </div>
              </td>
              <td class="asset-cell">
                <div class="amount-group">
                  <AssetIcon :asset="item.asset" :size="22" />
                  <div><strong class="amount mono">{{ formatAmount(item.amount, item.asset) }}</strong>
                    <span class="subline" :title="item.asset">{{ assetCaption(item.chain, item.asset) }}</span>
                  </div>
                </div>
              </td>
              <td class="receiver-cell">
                <span class="mobile-label">{{ t('withdrawDetail.receiver') }}</span>
                <span class="mono" :title="item.to">{{ shortID(item.to) }}</span>
              </td>
              <td class="stage-cell">
                <span :class="['queue-status', getJobStatusClass(getRuntimeStatus(item))]">{{ getRuntimeStatusLabel(getRuntimeStatus(item)) }}</span>
              </td>
            </tr>
          </tbody>
        </table>

        <template v-if="section.key === 'jobs'">
          <table v-if="activeJobs.length" class="monitor-table jobs" :aria-labelledby="'withdraw-' + section.key">
            <colgroup><col class="id-col" /><col class="asset-col" /><col class="vault-col" /><col class="stage-col" /></colgroup>
            <thead><tr>
              <th scope="col">{{ t('withdrawQueue.colJob') }}</th>
              <th scope="col">{{ t('withdrawQueue.colAsset') }} / {{ t('withdrawQueue.colTotal') }}</th>
              <th scope="col">{{ t('withdrawQueue.jobVaultId') }}</th>
              <th scope="col">{{ t('withdrawQueue.colStage') }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="{ job, total } in jobRows" :key="job.job_id" class="table-row" @click="openJobDetail(job)">
                <td class="id-cell">
                  <button type="button" class="id-link job-open mono" aria-haspopup="dialog" :title="job.job_id" @click.stop="openJobDetail(job)">{{ shortID(job.job_id) }}</button>
                  <span class="subline">{{ t(job.synthetic ? 'withdrawQueue.jobSynthetic' : 'withdrawQueue.jobSigning') }} · {{ t('withdrawQueue.jobCount', { n: job.withdraw_count }) }}</span>
                </td>
                <td class="asset-cell">
                  <div v-if="total" class="amount-group">
                    <AssetIcon :asset="total.asset" :size="22" />
                    <div><strong class="amount mono">{{ formatAmount(total.amount, total.asset) }}</strong>
                      <span class="subline" :title="total.asset">{{ assetCaption(job.chain, total.asset) }}</span>
                    </div>
                  </div>
                  <template v-else>
                    <button type="button" class="id-link per-request" aria-haspopup="dialog" @click.stop="openJobDetail(job)">{{ t('withdrawQueue.perRequest') }}</button>
                    <span class="subline">{{ job.chain.toUpperCase() }}</span>
                  </template>
                </td>
                <td class="vault-cell"><span class="mobile-label">{{ t('withdrawQueue.jobVaultId') }}</span><span class="mono">{{ job.vault_id }}</span></td>
                <td class="stage-cell">
                  <span :class="['queue-status', getJobStatusClass(getJobDisplayStatus(job))]">{{ getRuntimeStatusLabel(getJobDisplayStatus(job)) }}</span>
                </td>
              </tr>
            </tbody>
          </table>
          <div v-if="unassignedTaskWithdraws.length" class="blocker-list">
            <h4>{{ t('withdrawQueue.blockersLabel') }}</h4>
            <div v-for="item in unassignedTaskWithdraws" :key="item.withdraw_id" class="blocker-item">
              <a class="id-link mono" :href="detailRouteHref('withdraw', item.withdraw_id, node)" :title="item.withdraw_id">{{ shortID(item.withdraw_id) }}</a>
              <span :class="['queue-status', getJobStatusClass(getRuntimeStatus(item))]">{{ getRuntimeStatusLabel(getRuntimeStatus(item)) }}</span>
            </div>
          </div>
        </template>

        <nav v-if="section.page.total > WITHDRAW_PAGE_LIMIT" class="section-pager" :aria-label="t('withdrawQueue.' + section.title)">
          <button type="button" class="pager-btn" :disabled="loading || section.page.cursors.length <= 1" @click="changePage(section.key, 'previous')">{{ t('withdrawQueue.prevPage') }}</button>
          <span>{{ t('withdrawQueue.pageInfo', { page: section.page.cursors.length, pages: totalPages(section.page.total) }) }}</span>
          <button type="button" class="pager-btn" :disabled="loading || !section.page.has_more" @click="changePage(section.key, 'next')">{{ t('withdrawQueue.nextPage') }}</button>
        </nav>
      </section>
    </div>

    <Teleport to="body">
      <dialog v-if="selectedJob" ref="jobDialog" class="job-modal-container" aria-labelledby="withdraw-job-title" @click.self="closeJobDetail" @close="selectedJob = null">
        <div class="job-modal-content">
          <header class="job-modal-header">
            <div><h3 id="withdraw-job-title">{{ t('withdrawQueue.jobDetail') }}</h3><p class="mono">{{ selectedJob.job_id }}</p></div>
            <button type="button" class="job-close-btn" :aria-label="t('withdrawQueue.close')" @click="closeJobDetail"><X :size="18" aria-hidden="true" /></button>
          </header>
          <div class="job-modal-body">
            <dl class="job-facts">
              <div><dt>{{ t('withdrawQueue.jobChainAsset') }}</dt><dd :title="selectedTotal?.asset">{{ selectedTotal ? assetCaption(selectedJob.chain, selectedTotal.asset) : selectedJob.chain.toUpperCase() }}</dd></div>
              <div><dt>{{ t('withdrawQueue.jobVaultId') }}</dt><dd>{{ selectedJob.vault_id }}</dd></div>
              <div><dt>{{ t('withdrawQueue.jobStatus') }}</dt><dd :class="['queue-status', getJobStatusClass(getJobDisplayStatus(selectedJob))]">{{ getRuntimeStatusLabel(getJobDisplayStatus(selectedJob)) }}</dd></div>
              <div><dt>{{ t('withdrawQueue.jobTotal') }}</dt><dd :class="{ mono: selectedTotal }">{{ selectedTotal ? formatAmount(selectedTotal.amount, selectedTotal.asset) : t('withdrawQueue.perRequest') }}</dd></div>
            </dl>
            <h4>{{ t('withdrawQueue.jobWithdraws', { n: selectedJob.withdraw_count }) }}</h4>
            <div class="job-withdraw-list">
              <a v-for="row in jobWithdraws" :key="row.id" class="job-withdraw-row" :href="detailRouteHref('withdraw', row.id, node)" :title="row.id" @click="closeJobDetail">
                <span class="id-link mono">{{ shortID(row.id) }}</span>
                <template v-if="row.item">
                  <span class="mono" :title="row.item.to">{{ shortID(row.item.to) }}</span>
                  <span class="job-amount"><strong class="mono">{{ formatAmount(row.item.amount, row.item.asset) }}</strong> {{ assetCaption(row.item.chain, row.item.asset) }}</span>
                  <span :class="['queue-status', getJobStatusClass(getRuntimeStatus(row.item))]">{{ getRuntimeStatusLabel(getRuntimeStatus(row.item)) }}</span>
                </template>
              </a>
            </div>
          </div>
          <footer class="job-modal-footer"><button type="button" class="pager-btn" @click="closeJobDetail">{{ t('withdrawQueue.close') }}</button></footer>
        </div>
      </dialog>
    </Teleport>
  </div>
</template>

<style scoped>
.withdraw-dashboard, .job-modal-container {
  --border: #293442;
  --surface: #101720;
  --subtle: #9faec1;
  color: #dce5ef;
  font-variant-numeric: tabular-nums;
}
.withdraw-dashboard { container: withdrawals / inline-size; min-width: 0; }
.monitor-toolbar, .panel { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; }
.monitor-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 18px; padding: 9px 14px; }
.monitor-title { display: flex; align-items: center; gap: 8px; margin: 0; color: #f1f5f9; font-size: 1rem; font-weight: 650; }
.monitor-title svg { color: #82b5fa; }
.monitor-counts, .monitor-controls label, .history-scope, .section-empty { color: var(--subtle); font-size: 0.75rem; }
.monitor-controls, .monitor-controls label, .refresh-btn { display: flex; align-items: center; gap: 7px; }
.monitor-controls { flex-wrap: wrap; margin-left: auto; }
.chain-filter, .refresh-btn, .pager-btn, .job-close-btn {
  border: 1px solid #364354; border-radius: 5px; color: #dce5ef; background: #18222f;
  min-height: 30px; padding: 3px 9px; font-size: 0.75rem; cursor: pointer;
}
:is(.withdraw-dashboard, .job-modal-container) :is(button, a, select):focus-visible {
  outline: 2px solid #72b7ff; outline-offset: 2px;
}
button:disabled { opacity: 0.45; cursor: not-allowed; }
button:hover:not(:disabled), .chain-filter:hover { border-color: #627a9b; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.error-alert { margin: 8px 0; padding: 8px 12px; border: 1px solid #684046; border-radius: 6px; background: #271b23; color: #f2a5aa; overflow-wrap: anywhere; font-size: 0.8rem; }

.queue-panels { display: grid; gap: 9px; margin-top: 9px; align-items: start; }
.panel { min-width: 0; padding: 0; overflow: clip; box-shadow: none; backdrop-filter: none; container: withdrawpanel / inline-size; }
@container withdrawals (min-width: 1110px) {
  .queue-panels.split { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .queue-panels.split .panel[data-section="completed"] { grid-column: 1 / -1; }
}
@container withdrawals (min-width: 1210px) {
  .queue-panels.history-split {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-rows: max-content 1fr;
    grid-template-areas: "pending results" "jobs results";
  }
  .history-split [data-section="pending"] { grid-area: pending; }
  .history-split [data-section="jobs"] { grid-area: jobs; }
  .history-split [data-section="completed"] { grid-area: results; }
}
.panel-head { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; padding: 7px 13px; min-height: 36px; }
.panel-head h3 { color: #e2eaf4; margin: 0; font-size: 0.88rem; font-weight: 650; }
.panel-count { padding: 0 6px; line-height: 19px; border-radius: 4px; color: #c3d2e6; background: #253143; font-size: 0.75rem; }
[data-section="pending"] .panel-count { color: #f4d29c; background: #352d21; }
[data-section="jobs"] .panel-count { color: #cbbafa; background: #30293f; }
.history-scope { margin-left: 4px; }
.section-empty { margin-left: auto; }

.monitor-table { width: 100%; table-layout: fixed; border-collapse: collapse; color: #d4dfeb; text-align: left; }
.monitor-table .id-col { width: 25%; }
.monitor-table .asset-col { width: 25%; }
.monitor-table .receiver-col { width: 23%; }
.monitor-table .vault-col { width: 12%; }
.monitor-table th { color: #acbbce; background: #18222e; font-weight: 550; font-size: 0.72rem; }
.monitor-table :is(th, td) { padding: 5px 9px; }
.monitor-table :is(th, td):first-child { padding-left: 13px; }
.monitor-table :is(th, td):last-child { padding-right: 13px; }
.table-row { height: 43px; border-top: 1px solid #283240; cursor: pointer; }
.table-row:hover { background: #17212e; }
.table-row td { min-width: 0; vertical-align: middle; overflow-wrap: anywhere; font-size: 0.76rem; line-height: 1.3; }
.mono { font-family: var(--font-mono, ui-monospace, monospace); }
.id-actions, .amount-group { display: flex; align-items: center; gap: 7px; min-width: 0; }
.id-link { font-size: 0.75rem; font-weight: 550; color: #afc2ff; text-decoration: none; }
.id-link:hover, .job-withdraw-row:hover .id-link { color: #d5dfff; text-decoration: underline; }
.job-open, .per-request { background: transparent; border: 0; padding: 0; cursor: pointer; }
.mini-inspect { width: 26px; height: 26px; padding: 0; border: 1px solid transparent; border-radius: 5px; background: transparent; color: #a6b8cf; display: grid; place-items: center; flex: none; cursor: pointer; }
.mini-inspect:hover:not(:disabled) { color: #d0e0ff; background: #233143; }
.amount-group > div { min-width: 0; }
.amount { display: block; color: #f0f3f8; font-size: 0.79rem; font-weight: 620; overflow-wrap: anywhere; }
.subline { display: block; margin-top: 2px; font-size: 0.69rem; color: var(--subtle); }
.queue-status { display: inline-flex; align-items: baseline; gap: 5px; font-size: 0.75rem; font-weight: 550; color: #98c4ef; overflow-wrap: anywhere; }
.queue-status::before { content: ''; width: 5px; height: 5px; flex: none; align-self: center; border-radius: 50%; background: currentColor; }
.queue-status.signing { color: #ceb4f5; }
.queue-status.signed { color: #80dfbb; }
.queue-status.cancelled { color: #b0bdce; }
.queue-status.waiting { color: #ebbf73; }
.queue-status.failed { color: #f5a2a6; }
.mobile-label { display: none; }
.section-pager { display: flex; justify-content: flex-end; align-items: center; gap: 8px; padding: 6px 12px; border-top: 1px solid var(--border); font-size: 0.75rem; color: #aab8ca; }
.pager-btn { min-height: 27px; }
.blocker-list { padding: 6px 13px; border-top: 1px solid #4a3e2b; }
.blocker-list h4 { margin: 0; padding-bottom: 2px; color: #eac789; font-size: 0.78rem; }
.blocker-item { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 12px; padding: 5px 0; font-size: 0.72rem; }
.blocker-item + .blocker-item { border-top: 1px solid var(--border); }

@container withdrawpanel (min-width: 641px) and (max-width: 760px) {
  .requests .id-col { width: 28%; }
  .requests .asset-col { width: 23%; }
  .requests .receiver-col { width: 23%; }
  .monitor-table :is(th, td) { padding-inline: 5px; }
  .id-actions, .amount-group { gap: 3px; }
  .id-cell .mono, .receiver-cell .mono { font-size: 0.7rem; }
}
@container withdrawpanel (max-width: 640px) {
  .monitor-table, .monitor-table tbody { display: block; }
  .monitor-table thead, .monitor-table colgroup { display: none; }
  .table-row {
    display: grid; grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-areas: "id amount" "recipient stage";
    align-items: center; height: auto; gap: 3px 8px; padding: 6px 10px;
  }
  .table-row td, .table-row td:first-child, .table-row td:last-child { min-width: 0; padding: 0; font-size: 0.73rem; }
  .id-cell { grid-area: id; }
  .asset-cell { grid-area: amount; }
  .receiver-cell, .vault-cell { grid-area: recipient; }
  .stage-cell { grid-area: stage; }
  .mobile-label { display: block; color: var(--subtle); margin-bottom: 1px; font-size: 0.62rem; }
  .mini-inspect { width: 28px; height: 28px; background: #192535; }
  .id-actions, .amount-group { gap: 4px; }
  .panel-head { padding: 6px 10px; min-height: 30px; gap: 3px 6px; }
  .panel-head h3 { font-size: 0.82rem; }
  .history-scope { flex-basis: 100%; margin: 0; font-size: 0.68rem; }
  .section-empty { font-size: 0.7rem; }
  .section-pager { padding: 5px 10px; gap: 6px; }
  .blocker-list { padding: 5px 10px; }
}
@container withdrawals (max-width: 640px) {
  .monitor-toolbar { gap: 5px 8px; padding: 7px 10px; }
  .monitor-title { font-size: 0.9rem; }
  .monitor-controls { margin-left: 0; width: 100%; justify-content: space-between; }
  .chain-filter { font-size: 16px; min-height: 34px; }
  .refresh-btn { min-height: 32px; }
  .queue-panels { gap: 7px; margin-top: 7px; }
}

.job-modal-container { padding: 0; margin: auto; width: min(740px, calc(100% - 24px)); max-height: calc(100dvh - 32px); background: #101821; border: 1px solid #394658; border-radius: 10px; overflow: auto; }
.job-modal-container::backdrop { background: rgba(2, 7, 17, 0.78); }
.job-modal-header, .job-modal-footer { display: flex; align-items: flex-start; justify-content: space-between; padding: 12px 16px; gap: 8px; }
.job-modal-header { border-bottom: 1px solid var(--border); }
.job-modal-header h3, .job-modal-body h4 { font-weight: 650; margin: 0; }
.job-modal-header p { margin: 3px 0 0; color: #b2c1d3; overflow-wrap: anywhere; font-size: 0.76rem; }
.job-close-btn { display: grid; place-items: center; min-width: 32px; min-height: 32px; padding: 0; flex-shrink: 0; }
.job-modal-body { padding: 12px 16px; }
.job-facts { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; margin: 0 0 14px; }
.job-facts dt { color: var(--subtle); font-size: 0.72rem; }
.job-facts dd { margin: 3px 0 0; font-size: 0.82rem; overflow-wrap: anywhere; }
.job-modal-body h4 { font-size: 0.82rem; }
.job-withdraw-list { margin-top: 5px; }
.job-withdraw-row { display: grid; grid-template-columns: 1fr 1fr 1.4fr 1fr; align-items: center; gap: 5px 12px; padding: 8px 0; border-top: 1px solid var(--border); color: #c4d0df; font-size: 0.74rem; text-decoration: none; overflow-wrap: anywhere; }
.job-withdraw-row:hover { background: #1a2533; }
.job-amount strong { color: #eef2f8; }
.job-modal-footer { justify-content: flex-end; padding-top: 0; }
@media (max-width: 768px) {
  .job-modal-container { width: calc(100% - 16px); max-height: calc(100dvh - 20px); }
  .job-modal-header, .job-modal-footer, .job-modal-body { padding: 10px 12px; }
  .job-facts { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; margin-bottom: 10px; }
  .job-withdraw-row { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px 8px; padding: 6px 0; }
}
@media (prefers-reduced-motion: reduce) { .spin { animation: none; } }
</style>
