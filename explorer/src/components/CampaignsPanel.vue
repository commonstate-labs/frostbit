<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { wallet } from '../walletStore'
import { assetDisplayLabel, assetPairDisplayLabelForKey, assetPairIdentityForKey, formatAssetAmount } from '../assetMetadata'
import { detailRouteHref } from '../detailRoutes'
import { currentRoutePath, navigateTo } from '../route'
import { fetchReferralHistory, type ReferralHistoryRecord } from '../api'
import {
  buildCampaignHash,
  fetchCampaignAddress,
  fetchCampaignLeaderboard,
  fetchCampaigns,
  fetchMakerRebateActivities,
  formatBpsShare,
  formatRawTokenAmount,
  normalizeCampaignAddress,
  shortDexAddress,
  type CampaignAddressResponse,
  type CampaignLeaderboardResponse,
  type CampaignsDataSource,
  type CampaignStatus,
  type CampaignSummary,
  type MakerRebateActivityItem,
} from '../campaigns'

const props = defineProps<{
  node: string
  initialCampaignId?: string
}>()
const emit = defineEmits<{
  (e: 'navigate-tab', tab: string): void
}>()

const { t, locale } = useI18n()
const isEn = computed(() => locale.value === 'en')

                                   
const loadingList = ref(false)
const listError = ref('')
const dataSource = ref<CampaignsDataSource>('builtin_default')
const campaigns = ref<CampaignSummary[]>([])
const statusFilter = ref<'all' | CampaignStatus>('all')
const selectedCampaignId = ref(props.initialCampaignId || '')

                                 
const glossaryOpen = ref(false)
const glossaryKeys = ['makerTaker', 'bps', 'bilateral', 'snapshot', 'validator'] as const

                                                                           
const activeAddress = computed(() => (wallet.connected && wallet.address ? normalizeCampaignAddress(wallet.address) : ''))

                                                                
const loadingBoard = ref(false)
const boardError = ref('')
const board = ref<CampaignLeaderboardResponse | null>(null)
const selectedEpochId = ref('')
const PAGE_SIZE = 20
const pageIndex = ref(0)
const cursors = ref<string[]>([''])
const showMarketsTable = ref(false)
const addrSummary = ref<CampaignAddressResponse | null>(null)

                                                 
type NativeFeedTab = 'spot' | 'future' | 'fees'
const nativeFeedTab = ref<NativeFeedTab>('spot')
const nativeLoading = ref(false)
const nativeError = ref('')
const nativeActivities = ref<MakerRebateActivityItem[]>([])
const nativeFeeRecords = ref<ReferralHistoryRecord[]>([])
const nativeHasMore = ref(false)
const nativeNextCursor = ref('')
const nativeCursorStack = ref<string[]>([''])
const nativePageIdx = ref(0)

let listCtrl: AbortController | null = null
let boardCtrl: AbortController | null = null
let addrCtrl: AbortController | null = null
let nativeCtrl: AbortController | null = null

const filteredCampaigns = computed(() => {
  if (statusFilter.value === 'all') return campaigns.value
  return campaigns.value.filter(c => c.status === statusFilter.value)
})

const selectedCampaign = computed<CampaignSummary | null>(() => {
  return campaigns.value.find(c => c.id === selectedCampaignId.value) || filteredCampaigns.value[0] || campaigns.value[0] || null
})

function campTitle(c: CampaignSummary): string { return isEn.value ? (c.title_en || c.title_zh) : (c.title_zh || c.title_en) }
function campSummary(c: CampaignSummary): string { return isEn.value ? (c.summary_en || c.summary_zh) : (c.summary_zh || c.summary_en) }
function campRules(c: CampaignSummary): string[] { return (isEn.value ? c.rules_en : c.rules_zh) || c.rules_zh || c.rules_en || [] }

function statusLabel(s: string): string { return t(`campaigns.status.${s}`) }
function typeLabel(tp: string): string { return t(`campaigns.type.${tp}`) }
function epochStatusLabel(s: string): string { return t(`campaigns.epochStatus.${s}`) }

function formatEpochAmount(raw: string | undefined, camp?: CampaignSummary | null): string {
  const token = camp?.reward_token || 'FB'
  const dec = camp?.reward_decimals ?? 8
  return `${formatRawTokenAmount(raw, dec)} ${assetDisplayLabel(token)}`
}

function formatPairQuote(record: ReferralHistoryRecord, raw: string | undefined): string {
  const pairId = assetPairIdentityForKey(record.pair)
  const quote = pairId?.quote || (record.pair.includes('_') ? record.pair.split('_')[1] : '')
  return `${formatAssetAmount(raw || '0', quote)} ${assetDisplayLabel(quote)}`.trim()
}

function formatTimestamp(ts?: string): string {
  if (!ts) return '—'
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString(isEn.value ? 'en-US' : 'zh-CN', { hour12: false })
}

function syncHash(id: string) {
  if (typeof window === 'undefined') return
  const next = buildCampaignHash(id)
  if (currentRoutePath() !== next) navigateTo(next, { replace: true, notify: false })
}

function selectCampaign(id: string) {
  if (selectedCampaignId.value === id) return
  selectedCampaignId.value = id
  selectedEpochId.value = ''
  pageIndex.value = 0
  cursors.value = ['']
  syncHash(id)
}

function handleCta(route?: string) {
  if (!route) return
  const tab = route.replace(/^[#/]+/, '').split('/')[0]
  if (tab) {
    glossaryOpen.value = false
    emit('navigate-tab', tab)
  }
}

function onDocClick(e: MouseEvent) {
  if (glossaryOpen.value && !(e.target as HTMLElement | null)?.closest?.('.glossary-wrap')) {
    glossaryOpen.value = false
  }
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && glossaryOpen.value) glossaryOpen.value = false
}

async function loadCampaignsList() {
  listCtrl?.abort()
  const ctrl = new AbortController()
  listCtrl = ctrl
  loadingList.value = true
  listError.value = ''
  try {
    const res = await fetchCampaigns(undefined, ctrl.signal)
    if (ctrl.signal.aborted) return
    dataSource.value = res.data_source
    campaigns.value = res.campaigns || []
    if (!selectedCampaignId.value || !campaigns.value.some(c => c.id === selectedCampaignId.value)) {
      selectedCampaignId.value = campaigns.value[0]?.id || ''
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    listError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (!ctrl.signal.aborted) loadingList.value = false
  }
}

async function loadLeaderboard() {
  const camp = selectedCampaign.value
  boardCtrl?.abort()
  if (!camp || camp.type === 'protocol_rebate') {
    board.value = null
    boardError.value = ''
    loadingBoard.value = false
    return
  }
  const ctrl = new AbortController()
  boardCtrl = ctrl
  loadingBoard.value = true
  boardError.value = ''
  try {
    const cur = cursors.value[pageIndex.value] || ''
    const res = await fetchCampaignLeaderboard({
      campaignId: camp.id,
      epochId: selectedEpochId.value || undefined,
      limit: PAGE_SIZE,
      cursor: cur || undefined,
      address: activeAddress.value || undefined,
    }, ctrl.signal)
    if (ctrl.signal.aborted) return
    board.value = res
    if (!selectedEpochId.value && res.epoch?.epoch_id) selectedEpochId.value = res.epoch.epoch_id
    if (res.has_more && res.next_cursor) {
      cursors.value[pageIndex.value + 1] = res.next_cursor
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    boardError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (!ctrl.signal.aborted) loadingBoard.value = false
  }
}

async function loadAddressOverview() {
  addrCtrl?.abort()
  if (!activeAddress.value) {
    addrSummary.value = null
    return
  }
  const ctrl = new AbortController()
  addrCtrl = ctrl
  try {
    const res = await fetchCampaignAddress(activeAddress.value, undefined, ctrl.signal)
    if (!ctrl.signal.aborted) addrSummary.value = res
  } catch {
    if (!ctrl.signal.aborted) addrSummary.value = null
  }
}

async function loadNativeRebateFeed() {
  nativeCtrl?.abort()
  const camp = selectedCampaign.value
  if (!camp || camp.type !== 'protocol_rebate' || !activeAddress.value) {
    nativeActivities.value = []
    nativeFeeRecords.value = []
    nativeError.value = ''
    nativeLoading.value = false
    return
  }
  const ctrl = new AbortController()
  nativeCtrl = ctrl
  nativeLoading.value = true
  nativeError.value = ''
  try {
    const cursor = nativeCursorStack.value[nativePageIdx.value] || ''
    if (nativeFeedTab.value === 'fees') {
      if (!props.node) {
        nativeFeeRecords.value = []
        nativeHasMore.value = false
        return
      }
      const res = await fetchReferralHistory(props.node, activeAddress.value, 'discount', 25, cursor)
      if (ctrl.signal.aborted) return
      nativeFeeRecords.value = res.records || []
      nativeHasMore.value = !!res.has_more
      nativeNextCursor.value = res.next_cursor || ''
    } else {
      const kind = nativeFeedTab.value === 'spot' ? 'spot_trade_maker_rebate' : 'future_maker_rebate'
      const res = await fetchMakerRebateActivities(activeAddress.value, kind, 25, cursor, ctrl.signal)
      if (ctrl.signal.aborted) return
      nativeActivities.value = res.items || []
      nativeHasMore.value = !!res.has_more
      nativeNextCursor.value = res.next_cursor || ''
    }
    if (nativeHasMore.value && nativeNextCursor.value) {
      nativeCursorStack.value[nativePageIdx.value + 1] = nativeNextCursor.value
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    nativeError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (!ctrl.signal.aborted) nativeLoading.value = false
  }
}

function selectEpoch(epId: string) {
  if (selectedEpochId.value === epId) return
  selectedEpochId.value = epId
  pageIndex.value = 0
  cursors.value = ['']
}

function nextBoardPage() { if (board.value?.has_more) pageIndex.value += 1 }
function prevBoardPage() { if (pageIndex.value > 0) pageIndex.value -= 1 }

function switchNativeTab(tab: NativeFeedTab) {
  if (nativeFeedTab.value === tab) return
  nativeFeedTab.value = tab
  nativePageIdx.value = 0
  nativeCursorStack.value = ['']
}

function nextNativePage() { if (nativeHasMore.value) nativePageIdx.value += 1 }
function prevNativePage() { if (nativePageIdx.value > 0) nativePageIdx.value -= 1 }

watch(() => props.initialCampaignId, id => {
  if (id && id !== selectedCampaignId.value && campaigns.value.some(c => c.id === id)) {
    selectedCampaignId.value = id
    selectedEpochId.value = ''
    pageIndex.value = 0
    cursors.value = ['']
  }
})

watch([selectedCampaign, selectedEpochId, pageIndex, activeAddress], () => { void loadLeaderboard() })
watch(activeAddress, () => {
  nativePageIdx.value = 0
  nativeCursorStack.value = ['']
  void loadAddressOverview()
  void loadNativeRebateFeed()
})
watch([selectedCampaign, nativeFeedTab, nativePageIdx, () => props.node], () => { void loadNativeRebateFeed() })

onMounted(() => {
  document.addEventListener('click', onDocClick)
  document.addEventListener('keydown', onKeyDown)
  void loadCampaignsList()
  if (activeAddress.value) void loadAddressOverview()
})
onUnmounted(() => {
  document.removeEventListener('click', onDocClick)
  document.removeEventListener('keydown', onKeyDown)
  listCtrl?.abort()
  boardCtrl?.abort()
  addrCtrl?.abort()
  nativeCtrl?.abort()
})
</script>

<template>
  <section class="campaigns-root">
                                           
    <div class="campaigns-hero">
      <div class="hero-top">
        <div class="hero-copy">
          <div class="hero-title-row">
            <h2>{{ t('campaigns.title') }}</h2>
            <span v-if="dataSource !== 'builtin_default'" :class="['source-pill', dataSource]">
              {{ t(`campaigns.source.${dataSource}`) }}
            </span>
          </div>
          <p class="hero-sub">{{ t('campaigns.subtitle') }}</p>
        </div>

        <div class="hero-tools">
          <span v-if="activeAddress" class="active-addr-pill mono">
            {{ t('campaigns.walletConnected') }}: {{ shortDexAddress(activeAddress) }}
          </span>
          <div class="glossary-wrap">
            <button
              type="button"
              class="btn-ghost btn-sm glossary-btn"
              :aria-expanded="glossaryOpen"
              @click.stop="glossaryOpen = !glossaryOpen"
            >
              <span class="q-badge">?</span>
              <span>{{ t('campaigns.glossaryBtn') }}</span>
            </button>
            <div v-if="glossaryOpen" class="glossary-pop" role="dialog" :aria-label="t('campaigns.glossaryTitle')">
              <div class="glossary-head">
                <strong>{{ t('campaigns.glossaryTitle') }}</strong>
                <button type="button" class="close-x" @click="glossaryOpen = false">×</button>
              </div>
              <dl class="glossary-list">
                <div v-for="k in glossaryKeys" :key="k" class="glossary-item">
                  <dt>{{ t(`campaigns.glossary.${k}.term`) }}</dt>
                  <dd>{{ t(`campaigns.glossary.${k}.desc`) }}</dd>
                </div>
              </dl>
              <button type="button" class="btn-primary btn-sm glossary-docs-btn" @click="handleCta('/docs_center')">
                {{ t('campaigns.openDocsCenter') }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

                                                     
    <div class="directory-bar">
      <div class="filter-pills">
        <button
          v-for="st in (['all', 'permanent', 'active', 'upcoming', 'ended'] as const)"
          :key="st"
          :class="['filter-pill', { active: statusFilter === st }]"
          @click="statusFilter = st"
        >{{ t(`campaigns.filter.${st}`) }}</button>
      </div>
      <button class="btn-ghost btn-sm" :disabled="loadingList" @click="loadCampaignsList">
        {{ loadingList ? t('campaigns.loading') : t('campaigns.refresh') }}
      </button>
    </div>

    <div v-if="listError" class="panel-alert error">{{ listError }}</div>

    <div v-if="filteredCampaigns.length" class="campaign-cards">
      <button
        v-for="c in filteredCampaigns"
        :key="c.id"
        type="button"
        :class="['camp-card', { selected: selectedCampaign?.id === c.id }]"
        @click="selectCampaign(c.id)"
      >
        <div class="camp-card-top">
          <span class="type-tag">{{ typeLabel(c.type) }}</span>
          <span :class="['status-badge', c.status]">{{ statusLabel(c.status) }}</span>
        </div>
        <div class="camp-card-title">{{ campTitle(c) }}</div>
        <div class="camp-card-foot">
          <span v-if="c.current_epoch" class="mono">
            {{ c.current_epoch.epoch_id }} · {{ formatEpochAmount(c.current_epoch.total_pool_raw, c) }}
          </span>
          <span v-else class="muted">{{ c.type === 'protocol_rebate' ? t('campaigns.alwaysOn') : t('campaigns.noActiveEpoch') }}</span>
          <span v-if="c.epoch_count > 0" class="muted">{{ t('campaigns.epochCount', { n: c.epoch_count }) }}</span>
        </div>
      </button>
    </div>

                                          
    <div v-if="selectedCampaign" class="detail-shell">
      <div class="detail-head">
        <div class="detail-head-copy">
          <div class="detail-badges">
            <span class="type-tag">{{ typeLabel(selectedCampaign.type) }}</span>
            <span :class="['status-badge', selectedCampaign.status]">{{ statusLabel(selectedCampaign.status) }}</span>
          </div>
          <h3>{{ campTitle(selectedCampaign) }}</h3>
          <p class="detail-summary">{{ campSummary(selectedCampaign) }}</p>
        </div>
        <div class="detail-actions">
          <button v-if="selectedCampaign.cta_route" type="button" class="btn-primary" @click="handleCta(selectedCampaign.cta_route)">
            {{ t('campaigns.goParticipate') }}
          </button>
          <button
            v-if="selectedCampaign.type === 'protocol_rebate'"
            type="button"
            class="btn-ghost"
            @click="handleCta('/referral')"
          >{{ t('campaigns.goReferral') }}</button>
        </div>
      </div>

                               
      <div v-if="selectedCampaign.highlights?.length" class="highlights-grid">
        <div v-for="(h, idx) in selectedCampaign.highlights" :key="idx" class="highlight-box">
          <span class="hl-label">{{ isEn ? h.label_en : h.label_zh }}</span>
          <strong class="hl-val">{{ isEn ? h.value_en : h.value_zh }}</strong>
        </div>
      </div>

                         
      <div v-if="campRules(selectedCampaign).length" class="rules-box">
        <div class="section-label">{{ t('campaigns.rulesTitle') }}</div>
        <ul>
          <li v-for="(rule, i) in campRules(selectedCampaign)" :key="i">{{ rule }}</li>
        </ul>
      </div>

                                                    
      <template v-if="selectedCampaign.type === 'protocol_rebate'">
        <div class="rebate-matrix">
          <div class="matrix-card">
            <div class="matrix-head">
              <h4>{{ t('campaigns.spotRebateTitle') }}</h4>
              <span class="status-badge permanent">{{ t('campaigns.instantArrival') }}</span>
            </div>
            <div class="matrix-rows">
              <div><span>{{ t('campaigns.makerFee') }}</span><strong class="positive">{{ t('campaigns.spotMakerValue') }}</strong></div>
              <div><span>{{ t('campaigns.takerFee') }}</span><strong>{{ t('campaigns.spotTakerValue') }}</strong></div>
              <div><span>{{ t('campaigns.splitLabel') }}</span><span>{{ t('campaigns.spotSplitDesc') }}</span></div>
            </div>
          </div>
          <div class="matrix-card">
            <div class="matrix-head">
              <h4>{{ t('campaigns.perpRebateTitle') }}</h4>
              <span class="status-badge permanent">{{ t('campaigns.instantArrival') }}</span>
            </div>
            <div class="matrix-rows">
              <div><span>{{ t('campaigns.makerFee') }}</span><strong class="positive">{{ t('campaigns.perpMakerValue') }}</strong></div>
              <div><span>{{ t('campaigns.takerFee') }}</span><strong>{{ t('campaigns.perpTakerValue') }}</strong></div>
              <div><span>{{ t('campaigns.splitLabel') }}</span><span>{{ t('campaigns.perpSplitDesc') }}</span></div>
            </div>
          </div>
        </div>

                                                         
        <div class="feed-panel">
          <div class="feed-head">
            <h4>{{ t('campaigns.liveRebateFeed') }}</h4>
            <div class="subtabs">
              <button :class="['subtab', { active: nativeFeedTab === 'spot' }]" @click="switchNativeTab('spot')">
                {{ t('campaigns.tabSpotRebates') }}
              </button>
              <button :class="['subtab', { active: nativeFeedTab === 'future' }]" @click="switchNativeTab('future')">
                {{ t('campaigns.tabFutureRebates') }}
              </button>
              <button :class="['subtab', { active: nativeFeedTab === 'fees' }]" @click="switchNativeTab('fees')">
                {{ t('campaigns.tabPerpFeeRecords') }}
              </button>
            </div>
          </div>

          <div v-if="!activeAddress" class="empty-box">{{ t('campaigns.connectWalletForRebates') }}</div>
          <div v-else-if="nativeLoading" class="empty-box">{{ t('campaigns.loading') }}</div>
          <div v-else-if="nativeError" class="panel-alert error">{{ nativeError }}</div>

          <template v-else-if="nativeFeedTab !== 'fees'">
            <div v-if="!nativeActivities.length" class="empty-box">{{ t('campaigns.noRebateRecords') }}</div>
            <div v-else class="table-wrap">
              <table class="data-table">
                <thead>
                  <tr>
                    <th>{{ t('campaigns.colHeight') }}</th>
                    <th>{{ t('campaigns.colAsset') }}</th>
                    <th>{{ t('campaigns.colRebateAmount') }}</th>
                    <th>{{ t('campaigns.colTx') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="item in nativeActivities" :key="item.key">
                    <td class="mono" :data-label="t('campaigns.colHeight')">#{{ item.record.height }}</td>
                    <td :data-label="t('campaigns.colAsset')">{{ assetDisplayLabel(item.record.token || '') }}</td>
                    <td class="positive mono" :data-label="t('campaigns.colRebateAmount')">+{{ formatAssetAmount(item.record.amount || '0', item.record.token || '') }}</td>
                    <td class="mono" :data-label="t('campaigns.colTx')">
                      <a
                        v-if="item.record.tx_id"
                        class="tx-link"
                        :href="detailRouteHref('tx', item.record.tx_id, props.node)"
                      >{{ shortDexAddress(item.record.tx_id) }}</a>
                      <span v-else>—</span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>

          <template v-else>
            <div v-if="!nativeFeeRecords.length" class="empty-box">{{ t('campaigns.noRebateRecords') }}</div>
            <div v-else class="table-wrap">
              <table class="data-table">
                <thead>
                  <tr>
                    <th>{{ t('campaigns.colHeight') }}</th>
                    <th>{{ t('campaigns.colPair') }}</th>
                    <th>{{ t('campaigns.colTakerFee') }}</th>
                    <th>{{ t('campaigns.colMaker') }}</th>
                    <th>{{ t('campaigns.colMakerRebate') }}</th>
                    <th>{{ t('campaigns.colTx') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="r in nativeFeeRecords" :key="`${r.height}-${r.tx_id}-${r.maker}`">
                    <td class="mono" :data-label="t('campaigns.colHeight')">#{{ r.height }}</td>
                    <td :data-label="t('campaigns.colPair')">{{ assetPairDisplayLabelForKey(r.pair) }}</td>
                    <td class="mono" :data-label="t('campaigns.colTakerFee')">{{ formatPairQuote(r, r.actual_fee) }}</td>
                    <td class="mono" :data-label="t('campaigns.colMaker')">{{ r.maker ? shortDexAddress(r.maker) : '—' }}</td>
                    <td class="positive mono" :data-label="t('campaigns.colMakerRebate')">{{ r.maker_rebate ? `+${formatPairQuote(r, r.maker_rebate)}` : '0' }}</td>
                    <td class="mono" :data-label="t('campaigns.colTx')">
                      <a
                        class="tx-link"
                        :href="detailRouteHref('tx', r.tx_id, props.node)"
                      >{{ shortDexAddress(r.tx_id) }}</a>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>

          <div v-if="activeAddress && (nativePageIdx > 0 || nativeHasMore)" class="pager-row">
            <button class="btn-ghost btn-sm" :disabled="nativePageIdx <= 0 || nativeLoading" @click="prevNativePage">
              {{ t('campaigns.prevPage') }}
            </button>
            <span class="muted">{{ t('campaigns.pageNum', { n: nativePageIdx + 1 }) }}</span>
            <button class="btn-ghost btn-sm" :disabled="!nativeHasMore || nativeLoading" @click="nextNativePage">
              {{ t('campaigns.nextPage') }}
            </button>
          </div>
        </div>
      </template>

                                                              
      <template v-else>
        <div v-if="boardError" class="panel-alert error">{{ boardError }}</div>
        <div v-if="loadingBoard && !board" class="empty-box">{{ t('campaigns.loading') }}</div>

        <template v-else-if="board?.epoch">
          <div class="epoch-bar">
            <div class="epoch-select-wrap">
              <label for="campaign-epoch-select">{{ t('campaigns.epochLabel') }}</label>
              <select
                id="campaign-epoch-select"
                class="epoch-select mono"
                :value="selectedEpochId || board.epoch.epoch_id"
                @change="selectEpoch(($event.target as HTMLSelectElement).value)"
              >
                <option v-for="ep in board.epochs" :key="ep.epoch_id" :value="ep.epoch_id">
                  {{ ep.epoch_id }} ({{ epochStatusLabel(ep.status) }})
                </option>
              </select>
              <span :class="['status-badge', board.epoch.status === 'live' ? 'active' : board.epoch.status === 'settled' ? 'ended' : 'upcoming']">
                {{ epochStatusLabel(board.epoch.status) }}
              </span>
            </div>
            <div class="epoch-time muted mono">
              {{ formatTimestamp(board.epoch.start_time) }} → {{ formatTimestamp(board.epoch.end_time) }}
            </div>
          </div>

          <div class="stats-grid">
            <div class="stat-box">
              <span>{{ t('campaigns.statTotalPool') }}</span>
              <strong class="mono">{{ formatEpochAmount(board.epoch.total_pool_raw, selectedCampaign) }}</strong>
            </div>
            <div class="stat-box">
              <span>{{ t('campaigns.statDistributed') }}</span>
              <strong class="positive mono">{{ formatEpochAmount(board.epoch.distributed_raw, selectedCampaign) }}</strong>
            </div>
            <div class="stat-box">
              <span>{{ t('campaigns.statParticipants') }}</span>
              <strong class="mono">{{ board.epoch.participant_count }}</strong>
            </div>
            <div class="stat-box">
              <span>{{ t('campaigns.statSnapshots') }}</span>
              <strong class="mono">{{ board.epoch.snapshot_count }}</strong>
            </div>
            <div v-if="board.epoch.status === 'settled'" class="stat-box">
              <span>{{ t('campaigns.statUnallocatedDust') }}</span>
              <strong class="mono">
                {{ formatRawTokenAmount(board.epoch.unallocated_raw, selectedCampaign.reward_decimals) }} /
                {{ formatRawTokenAmount(board.epoch.dust_remainder_raw, selectedCampaign.reward_decimals) }}
              </strong>
            </div>
          </div>

          <div v-if="board.epoch.markets?.length" class="markets-accordion">
            <button type="button" class="accordion-toggle" @click="showMarketsTable = !showMarketsTable">
              <span>{{ t('campaigns.marketsTitle', { n: board.epoch.markets.length }) }}</span>
              <span>{{ showMarketsTable ? '▲' : '▼' }}</span>
            </button>
            <div v-if="showMarketsTable" class="table-wrap">
              <table class="data-table markets-table">
                <thead>
                  <tr>
                    <th>{{ t('campaigns.colPair') }}</th>
                    <th>{{ t('campaigns.colMarketType') }}</th>
                    <th>{{ t('campaigns.colMaxSpread') }}</th>
                    <th>{{ t('campaigns.colDecay') }}</th>
                    <th>{{ t('campaigns.colMinNotional') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="m in board.epoch.markets" :key="`${m.pair}-${m.market_type}`">
                    <td class="mono" :data-label="t('campaigns.colPair')">{{ assetPairDisplayLabelForKey(m.pair) }}</td>
                    <td :data-label="t('campaigns.colMarketType')">{{ m.market_type }}</td>
                    <td class="mono" :data-label="t('campaigns.colMaxSpread')">{{ m.max_spread || '—' }}</td>
                    <td class="mono" :data-label="t('campaigns.colDecay')">{{ m.decay_exponent ?? '—' }}</td>
                    <td class="mono" :data-label="t('campaigns.colMinNotional')">{{ m.min_order_notional || '—' }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>

                                                 
          <div v-if="activeAddress && board.lookup" class="lookup-highlight">
            <div class="lookup-hl-head">
              <strong>{{ t('campaigns.yourPosition') }}</strong>
              <span class="mono muted">{{ shortDexAddress(board.lookup.address) }}</span>
            </div>
            <div v-if="board.lookup.found && board.lookup.row" class="stats-grid compact">
              <div class="stat-box">
                <span>{{ t('campaigns.colRank') }}</span>
                <strong class="mono">#{{ board.lookup.row.rank }}</strong>
              </div>
              <div class="stat-box">
                <span>{{ t('campaigns.colShare') }}</span>
                <strong class="mono">{{ formatBpsShare(board.lookup.row.score_share_bps) }}</strong>
              </div>
              <div class="stat-box">
                <span>{{ t('campaigns.colPayout') }}</span>
                <strong class="positive mono">{{ formatEpochAmount(board.lookup.row.total_payout_raw, selectedCampaign) }}</strong>
              </div>
              <div class="stat-box">
                <span>{{ t('campaigns.colGasRebate') }}</span>
                <strong class="mono">{{ formatEpochAmount(board.lookup.row.gas_rebate_raw, selectedCampaign) }}</strong>
              </div>
            </div>
            <div v-else class="muted">{{ t('campaigns.addressNotInEpoch') }}</div>
            <div v-if="addrSummary?.settled_totals?.length" class="settled-totals-row">
              <span>{{ t('campaigns.historicalSettledTotal') }}:</span>
              <span v-for="st in addrSummary.settled_totals" :key="st.reward_token" class="mono positive">
                {{ formatRawTokenAmount(st.total_payout_raw, st.reward_decimals) }} {{ assetDisplayLabel(st.reward_token) }}
                ({{ t('campaigns.epochCount', { n: st.epochs_count }) }})
              </span>
            </div>
          </div>
          <div v-else-if="!activeAddress" class="wallet-tip">{{ t('campaigns.connectWalletForRank') }}</div>

          <div class="table-wrap">
            <table class="data-table leaderboard-table">
              <thead>
                <tr>
                  <th>{{ t('campaigns.colRank') }}</th>
                  <th>{{ t('campaigns.colAddress') }}</th>
                  <th>{{ t('campaigns.colBookScore') }}</th>
                  <th>{{ t('campaigns.colShare') }}</th>
                  <th>{{ t('campaigns.colMakerVol') }}</th>
                  <th>{{ t('campaigns.colPayout') }}</th>
                  <th>{{ t('campaigns.colGasRebate') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in board.items"
                  :key="row.owner"
                  :class="{ 'row-highlight': activeAddress === row.owner }"
                >
                  <td class="mono" :data-label="t('campaigns.colRank')">#{{ row.rank }}</td>
                  <td class="mono" :data-label="t('campaigns.colAddress')">
                    <a class="tx-link" :href="detailRouteHref('address', row.owner, props.node)">{{ shortDexAddress(row.owner) }}</a>
                  </td>
                  <td class="mono" :data-label="t('campaigns.colBookScore')">{{ row.book_score }}</td>
                  <td class="mono" :data-label="t('campaigns.colShare')">{{ formatBpsShare(row.score_share_bps) }}</td>
                  <td class="mono" :data-label="t('campaigns.colMakerVol')">{{ row.maker_volume }}</td>
                  <td class="positive mono" :data-label="t('campaigns.colPayout')">{{ formatEpochAmount(row.total_payout_raw, selectedCampaign) }}</td>
                  <td class="mono" :data-label="t('campaigns.colGasRebate')">{{ formatEpochAmount(row.gas_rebate_raw, selectedCampaign) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div class="pager-row">
            <button class="btn-ghost btn-sm" :disabled="pageIndex <= 0 || loadingBoard" @click="prevBoardPage">
              {{ t('campaigns.prevPage') }}
            </button>
            <span class="muted">
              {{ t('campaigns.pageInfo', { page: pageIndex + 1, total: board.total }) }}
            </span>
            <button class="btn-ghost btn-sm" :disabled="!board.has_more || loadingBoard" @click="nextBoardPage">
              {{ t('campaigns.nextPage') }}
            </button>
          </div>
        </template>

        <div v-else class="empty-box upcoming-box">
          <strong>{{ t('campaigns.awaitingEpochTitle') }}</strong>
          <p>{{ t('campaigns.awaitingEpochHint') }}</p>
        </div>
      </template>
    </div>
  </section>
</template>

<style scoped>
.campaigns-root { width: 100%; max-width: 100%; min-width: 0; box-sizing: border-box; display: flex; flex-direction: column; gap: 16px; color: var(--text-primary, #e2e8f0); }
.campaigns-hero { width: 100%; box-sizing: border-box; background: rgba(15, 23, 42, 0.72); border: 1px solid rgba(148, 163, 184, 0.16); border-radius: 14px; padding: 18px 20px; }
.hero-top { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.hero-copy { flex: 1 1 360px; min-width: 0; }
.hero-title-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.hero-title-row h2 { margin: 0; font-size: 1.25rem; font-weight: 700; }
.hero-sub { margin: 6px 0 0; color: #94a3b8; font-size: 0.9rem; line-height: 1.5; }
.hero-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; flex-shrink: 0; }
.source-pill { font-size: 0.72rem; padding: 2px 8px; border-radius: 999px; border: 1px solid rgba(148, 163, 184, 0.28); color: #cbd5e1; }
.source-pill.file { border-color: rgba(34, 197, 94, 0.45); color: #86efac; background: rgba(34, 197, 94, 0.1); }
.source-pill.degraded_stale { border-color: rgba(245, 158, 11, 0.5); color: #fcd34d; background: rgba(245, 158, 11, 0.12); }
.active-addr-pill { background: rgba(56, 189, 248, 0.12); color: #7dd3fc; border: 1px solid rgba(56, 189, 248, 0.3); padding: 4px 10px; border-radius: 999px; font-size: 0.78rem; }

.glossary-wrap { position: relative; }
.glossary-btn { display: inline-flex; align-items: center; gap: 6px; }
.q-badge { display: inline-flex; align-items: center; justify-content: center; width: 16px; height: 16px; border-radius: 999px; background: rgba(56, 189, 248, 0.2); color: #7dd3fc; font-size: 0.72rem; font-weight: 700; }
.glossary-pop { position: absolute; top: calc(100% + 8px); right: 0; z-index: 60; width: min(380px, calc(100vw - 32px)); background: #0b1220; border: 1px solid rgba(148, 163, 184, 0.26); border-radius: 12px; padding: 14px 16px; box-shadow: 0 16px 36px rgba(0, 0, 0, 0.55); display: flex; flex-direction: column; gap: 10px; }
.glossary-head { display: flex; justify-content: space-between; align-items: center; font-size: 0.9rem; color: #f8fafc; }
.close-x { background: none; border: 0; color: #94a3b8; font-size: 1.15rem; cursor: pointer; line-height: 1; padding: 0 4px; }
.close-x:hover { color: #fff; }
.glossary-list { margin: 0; display: flex; flex-direction: column; gap: 8px; }
.glossary-item dt { font-size: 0.8rem; font-weight: 700; color: #7dd3fc; }
.glossary-item dd { margin: 2px 0 0; font-size: 0.78rem; color: #cbd5e1; line-height: 1.45; }
.glossary-docs-btn { width: 100%; margin-top: 2px; }

.directory-bar { width: 100%; display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.filter-pills { display: flex; gap: 6px; flex-wrap: wrap; }
.filter-pill, .subtab { background: rgba(30, 41, 59, 0.7); border: 1px solid rgba(148, 163, 184, 0.2); color: #cbd5e1; border-radius: 999px; padding: 5px 12px; font-size: 0.8rem; cursor: pointer; }
.filter-pill.active, .subtab.active { background: rgba(56, 189, 248, 0.18); border-color: #38bdf8; color: #e0f2fe; }

.campaign-cards { width: 100%; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
@media (max-width: 960px) { .campaign-cards { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 640px) { .campaign-cards { grid-template-columns: minmax(0, 1fr); } }
.camp-card { min-width: 0; text-align: left; background: rgba(15, 23, 42, 0.68); border: 1px solid rgba(148, 163, 184, 0.16); border-radius: 12px; padding: 14px 16px; cursor: pointer; display: flex; flex-direction: column; gap: 8px; color: inherit; transition: border-color 0.15s, background 0.15s; }
.camp-card:hover { border-color: rgba(56, 189, 248, 0.45); }
.camp-card.selected { border-color: #38bdf8; background: rgba(14, 116, 144, 0.16); }
.camp-card-top, .detail-badges { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.camp-card-title { font-weight: 700; font-size: 0.98rem; color: #f8fafc; }
.camp-card-foot { margin-top: auto; display: flex; justify-content: space-between; align-items: center; font-size: 0.76rem; color: #cbd5e1; gap: 8px; }

.type-tag { font-size: 0.72rem; padding: 2px 8px; border-radius: 6px; background: rgba(99, 102, 241, 0.18); color: #c7d2fe; border: 1px solid rgba(129, 140, 248, 0.3); }
.status-badge { font-size: 0.72rem; padding: 2px 8px; border-radius: 999px; font-weight: 600; }
.status-badge.permanent { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; border: 1px solid rgba(16, 185, 129, 0.35); }
.status-badge.active { background: rgba(56, 189, 248, 0.16); color: #7dd3fc; border: 1px solid rgba(56, 189, 248, 0.35); }
.status-badge.upcoming { background: rgba(245, 158, 11, 0.15); color: #fcd34d; border: 1px solid rgba(245, 158, 11, 0.35); }
.status-badge.ended { background: rgba(148, 163, 184, 0.15); color: #cbd5e1; border: 1px solid rgba(148, 163, 184, 0.3); }

.detail-shell { width: 100%; min-width: 0; box-sizing: border-box; background: rgba(15, 23, 42, 0.72); border: 1px solid rgba(148, 163, 184, 0.16); border-radius: 14px; padding: 20px; display: flex; flex-direction: column; gap: 16px; }
.detail-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.detail-head-copy { flex: 1 1 360px; min-width: 0; }
.detail-head h3 { margin: 8px 0 4px; font-size: 1.15rem; }
.detail-summary { margin: 0; color: #94a3b8; font-size: 0.88rem; line-height: 1.55; }
.detail-actions { display: flex; gap: 8px; flex-wrap: wrap; flex-shrink: 0; }

.highlights-grid, .stats-grid { width: 100%; display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
.highlight-box, .stat-box { background: rgba(2, 6, 23, 0.5); border: 1px solid rgba(148, 163, 184, 0.14); border-radius: 10px; padding: 10px 12px; display: flex; flex-direction: column; gap: 4px; }
.hl-label, .stat-box span { font-size: 0.75rem; color: #94a3b8; }
.hl-val, .stat-box strong { font-size: 0.94rem; color: #f8fafc; }

.rules-box { background: rgba(2, 6, 23, 0.38); border: 1px solid rgba(148, 163, 184, 0.12); border-radius: 10px; padding: 12px 14px; }
.section-label { font-size: 0.8rem; font-weight: 600; color: #cbd5e1; margin-bottom: 6px; }
.rules-box ul { margin: 0; padding-left: 18px; display: flex; flex-direction: column; gap: 6px; font-size: 0.84rem; color: #cbd5e1; line-height: 1.55; }

.rebate-matrix { width: 100%; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
@media (max-width: 760px) { .rebate-matrix { grid-template-columns: minmax(0, 1fr); } }
.matrix-card { background: rgba(2, 6, 23, 0.52); border: 1px solid rgba(148, 163, 184, 0.16); border-radius: 12px; padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; }
.matrix-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.matrix-head h4 { margin: 0; font-size: 0.96rem; }
.matrix-rows { display: flex; flex-direction: column; gap: 6px; font-size: 0.83rem; }
.matrix-rows > div { display: flex; justify-content: space-between; gap: 12px; color: #cbd5e1; }
.matrix-rows > div > span:first-child { color: #94a3b8; white-space: nowrap; }

.feed-panel { display: flex; flex-direction: column; gap: 12px; border-top: 1px solid rgba(148, 163, 184, 0.14); padding-top: 14px; }
.feed-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.feed-head h4 { margin: 0; font-size: 0.96rem; }
.subtabs { display: flex; gap: 6px; flex-wrap: wrap; }

.epoch-bar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.epoch-select-wrap { display: flex; align-items: center; gap: 8px; font-size: 0.84rem; }
.epoch-select { background: rgba(2, 6, 23, 0.75); border: 1px solid rgba(148, 163, 184, 0.25); color: #f8fafc; border-radius: 8px; padding: 5px 10px; font-size: 0.82rem; }
.epoch-time { font-size: 0.78rem; }

.markets-accordion { border: 1px solid rgba(148, 163, 184, 0.14); border-radius: 10px; overflow: hidden; }
.accordion-toggle { width: 100%; background: rgba(2, 6, 23, 0.45); border: 0; color: #cbd5e1; padding: 10px 14px; display: flex; justify-content: space-between; cursor: pointer; font-size: 0.84rem; font-weight: 600; }

.lookup-highlight { background: rgba(14, 116, 144, 0.15); border: 1px solid rgba(56, 189, 248, 0.35); border-radius: 10px; padding: 12px 14px; display: flex; flex-direction: column; gap: 10px; }
.lookup-hl-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 0.85rem; }
.settled-totals-row { display: flex; gap: 10px; flex-wrap: wrap; font-size: 0.82rem; color: #cbd5e1; }
.wallet-tip { font-size: 0.82rem; color: #94a3b8; background: rgba(2, 6, 23, 0.35); border: 1px dashed rgba(148, 163, 184, 0.22); border-radius: 8px; padding: 10px 12px; }

.table-wrap { width: 100%; overflow-x: auto; }
.data-table { width: 100%; border-collapse: collapse; font-size: 0.82rem; }
.data-table th, .data-table td { text-align: left; padding: 9px 10px; border-bottom: 1px solid rgba(148, 163, 184, 0.12); white-space: nowrap; }
.data-table th { color: #94a3b8; font-weight: 600; font-size: 0.76rem; }
.row-highlight { background: rgba(56, 189, 248, 0.12); }

.pager-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding-top: 6px; }
.empty-box { text-align: center; padding: 24px 16px; color: #94a3b8; font-size: 0.86rem; background: rgba(2, 6, 23, 0.35); border-radius: 10px; }
.upcoming-box p { margin: 6px 0 0; }
.panel-alert.error { padding: 10px 12px; border-radius: 8px; background: rgba(239, 68, 68, 0.14); border: 1px solid rgba(239, 68, 68, 0.35); color: #fca5a5; font-size: 0.84rem; }

.btn-primary { background: linear-gradient(135deg, #0284c7, #2563eb); color: #fff; border: 0; border-radius: 8px; padding: 7px 14px; font-size: 0.82rem; font-weight: 600; cursor: pointer; }
.btn-ghost { background: rgba(30, 41, 59, 0.7); color: #e2e8f0; border: 1px solid rgba(148, 163, 184, 0.25); border-radius: 8px; padding: 7px 12px; font-size: 0.82rem; cursor: pointer; }
.btn-ghost:disabled { opacity: 0.45; cursor: not-allowed; }
.btn-sm { padding: 5px 10px; font-size: 0.78rem; }
.tx-link { color: #7dd3fc; text-decoration: none; }
.tx-link:hover { text-decoration: underline; }
.positive { color: #4ade80; }
.muted { color: #94a3b8; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }

@media (max-width: 768px) {
  .campaigns-root { gap: 8px; }
  .campaigns-hero { padding: 9px 11px; border-radius: 10px; }
  .hero-top { gap: 8px; }
  .hero-title-row h2 { font-size: 1.02rem; }
  .hero-sub { display: none; }
  .hero-copy, .detail-head-copy { flex: 1 1 100%; }
  .hero-tools { gap: 6px; }
  .glossary-pop {
    position: fixed;
    left: 12px;
    right: 12px;
    top: calc(64px + env(safe-area-inset-top));
    width: auto;
    max-height: calc(100dvh - 140px);
    overflow-y: auto;
    z-index: 150;
  }
  .directory-bar { gap: 6px; }
  .filter-pills { flex-wrap: nowrap; overflow-x: auto; scrollbar-width: none; width: 100%; padding-bottom: 2px; }
  .filter-pills::-webkit-scrollbar { display: none; }
  .filter-pill, .subtab { flex-shrink: 0; min-height: 30px; padding: 4px 10px; font-size: 0.74rem; }
  .campaign-cards { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
  .camp-card { padding: 8px 10px; gap: 5px; border-radius: 10px; }
  .camp-card-title { font-size: 0.84rem; line-height: 1.25; }
  .camp-card-foot { font-size: 0.68rem; gap: 4px; flex-wrap: wrap; }
  .type-tag, .status-badge { font-size: 0.64rem; padding: 1px 6px; }
  .detail-shell { padding: 10px; gap: 10px; border-radius: 10px; }
  .detail-head { gap: 8px; }
  .detail-head h3 { margin: 4px 0 2px; font-size: 0.98rem; }
  .detail-summary { font-size: 0.78rem; line-height: 1.4; }
  .highlights-grid, .stats-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    background: rgba(148, 163, 184, 0.16);
    border: 1px solid rgba(148, 163, 184, 0.16);
    border-radius: 10px;
    overflow: hidden;
  }
  .highlight-box, .stat-box {
    border: 0;
    border-radius: 0;
    background: rgba(2, 6, 23, 0.72);
    padding: 6px 9px;
    gap: 2px;
  }
  .highlights-grid > :last-child:nth-child(odd),
  .stats-grid > :last-child:nth-child(odd) { grid-column: 1 / -1; }
  .hl-label, .stat-box span { font-size: 0.66rem; }
  .hl-val, .stat-box strong { font-size: 0.84rem; }
  .rules-box, .matrix-card, .lookup-highlight { padding: 9px 10px; border-radius: 9px; }
  .rules-box ul { font-size: 0.76rem; gap: 4px; }
  .feed-panel { gap: 8px; padding-top: 10px; }
  .epoch-select-wrap, .matrix-rows > div { flex-wrap: wrap; }
  .epoch-select { font-size: 16px; min-height: 34px; max-width: 100%; padding: 4px 8px; }
  .btn-primary, .btn-ghost { min-height: 32px; padding: 5px 10px; font-size: 0.76rem; }
  .table-wrap { overflow-x: visible; }
  .data-table, .data-table tbody { display: block; width: 100%; }
  .data-table thead {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }
  .data-table tbody { display: flex; flex-direction: column; gap: 6px; }
  .data-table tr {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 5px 8px;
    padding: 8px 10px;
    border-radius: 10px;
    background: rgba(2, 6, 23, 0.56);
    border: 1px solid rgba(148, 163, 184, 0.14);
    font-size: 0.78rem;
  }
  .data-table tr.row-highlight {
    background: rgba(56, 189, 248, 0.14);
    border-color: rgba(56, 189, 248, 0.45);
  }
  .data-table td {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 0;
    border: 0;
    white-space: normal;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .data-table td[data-label]::before {
    content: attr(data-label);
    color: #64748b;
    font-family: 'Outfit', sans-serif;
    font-size: 0.62rem;
    font-weight: 700;
    line-height: 1.2;
  }
  .markets-table td:first-child {
    grid-column: 1 / -1;
    padding-bottom: 4px;
    border-bottom: 1px solid rgba(148, 163, 184, 0.1);
    font-weight: 700;
  }
  .leaderboard-table td:nth-child(6) {
    grid-column: 1 / -1;
    padding-top: 4px;
    border-top: 1px solid rgba(148, 163, 184, 0.1);
    font-size: 0.86rem;
    font-weight: 700;
  }
  .empty-box { padding: 14px 10px; font-size: 0.78rem; }
}
</style>
