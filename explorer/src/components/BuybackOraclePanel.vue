<script setup lang="ts">
import { computed, nextTick, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronRight, Copy, Download, ExternalLink, Flame, Pin, Radio, RefreshCw, Scale, X } from 'lucide-vue-next'
import { detailRouteHref } from '../detailRoutes'
import {
  computePopoverPosition,
  decodeBase64Bytes,
  formatHexPreview,
  inspectWasmBytecode,
  safeOracleHttpsUrl,
  splitParseSpec,
} from '../oracleInspect'
import { fmtRawFixed } from '../utils'
import {
  fetchBuybackHistory,
  fetchBuybackSummary,
  fetchGovParams,
  fetchGovProposal,
  fetchGovProposals,
  fetchOracleFeeds,
  fetchOracleMarkets,
  fetchOracleModule,
  type BuybackRecordView,
  type BuybackSummaryResponse,
  type GovOracleActionView,
  type GovParamsResponse,
  type GovProposalView,
  type GovVoteRecordView,
  type OracleFeedView,
  type OracleMarketView,
  type OracleModuleDetailView,
  type OracleModuleSummary,
} from '../v11Api'

type ProtocolSection = 'buyback' | 'oracle' | 'governance'

const props = defineProps<{
  node: string
  section?: ProtocolSection
  initialSection?: ProtocolSection
}>()
const emit = defineEmits<{ 'update:section': [value: ProtocolSection] }>()

const { locale } = useI18n()
const text = (zh: string, en: string) => (locale.value.startsWith('zh') ? zh : en)

const internalSection = ref<ProtocolSection>(props.section || props.initialSection || 'buyback')
const section = computed<ProtocolSection>({
  get: () => props.section ?? internalSection.value,
  set: value => {
    internalSection.value = value
    emit('update:section', value)
  },
})
const loading = ref(false)
const loadError = ref('')
const loadedSections = new Set<ProtocolSection>()

const buyback = ref<BuybackSummaryResponse | null>(null)
const buybackRecords = ref<BuybackRecordView[]>([])
const feeds = ref<OracleFeedView[]>([])
const oracleModules = ref<Record<string, OracleModuleSummary>>({})
const markets = ref<OracleMarketView[]>([])
const govParams = ref<GovParamsResponse | null>(null)
const proposals = ref<GovProposalView[]>([])

let controller: AbortController | undefined

                                                                    
interface ModuleCacheEntry {
  detail?: OracleModuleDetailView
  loading?: boolean
  error?: string
}

const moduleCache = reactive<Record<string, ModuleCacheEntry>>({})
const moduleControllers = new Map<string, AbortController>()

const popoverFeedId = ref<string | null>(null)
const popoverPinned = ref(false)
const popoverAnchorEl = ref<HTMLElement | null>(null)
const popoverEl = ref<HTMLElement | null>(null)
const popoverPos = ref({ left: 8, top: 8 })
const selectedModuleId = ref('')
const expandedHex = ref(false)
const copiedKey = ref('')
let hoverCloseTimer: ReturnType<typeof setTimeout> | undefined
let copiedTimer: ReturnType<typeof setTimeout> | undefined

const activePopoverFeed = computed(() =>
  popoverFeedId.value ? feeds.value.find(f => f.feed_id === popoverFeedId.value) ?? null : null,
)

const activeFeedModuleIds = computed<string[]>(() => {
  const srcList = activePopoverFeed.value?.sources || []
  const ids: string[] = []
  const seen = new Set<string>()
  for (const s of srcList) {
    if (s.module_id && !seen.has(s.module_id)) {
      seen.add(s.module_id)
      ids.push(s.module_id)
    }
  }
  return ids
})

const activeModuleKey = computed(() =>
  props.node && selectedModuleId.value ? `${props.node}|${selectedModuleId.value}` : '',
)
const activeModuleSummary = computed<OracleModuleSummary | undefined>(() =>
  selectedModuleId.value ? oracleModules.value[selectedModuleId.value] : undefined,
)
const activeModuleState = computed<ModuleCacheEntry | undefined>(() =>
  activeModuleKey.value ? moduleCache[activeModuleKey.value] : undefined,
)
const activeModuleMeta = computed<OracleModuleSummary | undefined>(() =>
  activeModuleState.value?.detail ?? activeModuleSummary.value,
)
const activeModuleBytes = computed<Uint8Array>(() => {
  const b64 = activeModuleState.value?.detail?.wasm_base64
  return b64 ? decodeBase64Bytes(b64) : new Uint8Array(0)
})
const activeWasmInfo = computed(() =>
  activeModuleBytes.value.length ? inspectWasmBytecode(activeModuleBytes.value) : null,
)
const activeHexPreview = computed(() => {
  const bytes = activeModuleBytes.value
  if (!bytes.length) return { text: '', truncated: false }
  return formatHexPreview(bytes, expandedHex.value ? bytes.length : 512)
})

function clearHoverCloseTimer() {
  if (hoverCloseTimer !== undefined) {
    clearTimeout(hoverCloseTimer)
    hoverCloseTimer = undefined
  }
}

function clearModuleCache() {
  for (const ctrl of moduleControllers.values()) ctrl.abort()
  moduleControllers.clear()
  for (const k of Object.keys(moduleCache)) delete moduleCache[k]
  expandedHex.value = false
}

function closePopover() {
  clearHoverCloseTimer()
  popoverFeedId.value = null
  popoverPinned.value = false
  popoverAnchorEl.value = null
  selectedModuleId.value = ''
  expandedHex.value = false
}

function scheduleHoverClose() {
  clearHoverCloseTimer()
  if (popoverPinned.value) return
  hoverCloseTimer = setTimeout(() => {
    hoverCloseTimer = undefined
    if (!popoverPinned.value) closePopover()
  }, 180)
}

function repositionPopover() {
  const anchor = popoverAnchorEl.value
  if (!anchor || !popoverFeedId.value || typeof window === 'undefined') return
  if (!document.contains(anchor)) {
    closePopover()
    return
  }
  const rect = anchor.getBoundingClientRect()
  const popRect = popoverEl.value?.getBoundingClientRect()
  const popW = popRect?.width || Math.min(620, window.innerWidth - 16)
  const popH = popRect?.height || Math.min(window.innerHeight * 0.72, 420)
  const pos = computePopoverPosition(
    { left: rect.left, top: rect.top, bottom: rect.bottom, width: rect.width },
    popW,
    popH,
    window.innerWidth,
    window.innerHeight,
  )
  popoverPos.value = { left: pos.left, top: pos.top }
}

async function ensureModuleLoaded(moduleId: string, force = false) {
  const node = props.node
  if (!node || !moduleId) return
  const key = `${node}|${moduleId}`
  const cur = moduleCache[key]
  if (!force && cur && (cur.detail || cur.loading)) return
  moduleControllers.get(key)?.abort()
  const ctrl = new AbortController()
  moduleControllers.set(key, ctrl)
  moduleCache[key] = { loading: true }
  try {
    const resp = await fetchOracleModule(node, moduleId, ctrl.signal)
    if (ctrl.signal.aborted || node !== props.node) return
    if (resp?.module) {
      moduleCache[key] = { detail: resp.module, loading: false }
    } else {
      moduleCache[key] = { loading: false, error: text('未返回模块字节码', 'Empty module response') }
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    moduleCache[key] = { loading: false, error: err instanceof Error ? err.message : String(err) }
  } finally {
    if (moduleControllers.get(key) === ctrl) moduleControllers.delete(key)
    if (popoverFeedId.value) void nextTick(repositionPopover)
  }
}

function selectModule(moduleId: string) {
  if (!moduleId) return
  selectedModuleId.value = moduleId
  expandedHex.value = false
  void ensureModuleLoaded(moduleId)
  void nextTick(repositionPopover)
}

function openPopoverForFeed(feed: OracleFeedView, anchor: HTMLElement, pin: boolean) {
  clearHoverCloseTimer()
  const switching = popoverFeedId.value !== feed.feed_id
  popoverFeedId.value = feed.feed_id
  popoverAnchorEl.value = anchor
  if (pin) popoverPinned.value = true
  if (switching) {
    expandedHex.value = false
    const firstMod = (feed.sources || []).find(s => s.module_id)?.module_id || ''
    selectedModuleId.value = firstMod
    if (firstMod) void ensureModuleLoaded(firstMod)
  } else if (selectedModuleId.value) {
    void ensureModuleLoaded(selectedModuleId.value)
  }
  void nextTick(repositionPopover)
}

function onFeedTriggerEnter(feed: OracleFeedView, e: Event) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  if (popoverPinned.value && popoverFeedId.value && popoverFeedId.value !== feed.feed_id) return
  openPopoverForFeed(feed, el, false)
}

function onFeedTriggerLeave() {
  scheduleHoverClose()
}

function onFeedTriggerClick(feed: OracleFeedView, e: Event) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  if (popoverPinned.value && popoverFeedId.value === feed.feed_id) {
    closePopover()
    return
  }
  openPopoverForFeed(feed, el, true)
}

function copyText(key: string, value: string) {
  if (!value || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return
  void navigator.clipboard.writeText(value).then(() => {
    copiedKey.value = key
    if (copiedTimer !== undefined) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 1500)
  }).catch(() => {})
}

function downloadWasm(meta: OracleModuleSummary | undefined, bytes: Uint8Array) {
  if (!meta || !bytes.length) return
  const buf = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer
  const url = URL.createObjectURL(new Blob([buf], { type: 'application/wasm' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `${meta.module_id}_v${meta.version}.wasm`
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function downloadActiveWasm() {
  downloadWasm(activeModuleMeta.value, activeModuleBytes.value)
}

function onGlobalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (activeTip.value) closeTip()
    else if (selectedProposal.value) closeProposalDetail()
    else closePopover()
  }
}

function onGlobalPointerDown(e: Event) {
  const target = e.target
  if (!(target instanceof Node)) return
  if (popoverEl.value?.contains(target)) return
  if (target instanceof Element && target.closest('.feed-inspect-btn')) return
  closePopover()
}

function onGlobalResize() {
  if (!popoverFeedId.value) return
  if (!popoverPinned.value) closePopover()
  else repositionPopover()
}

function onGlobalScroll(e: Event) {
  if (!popoverFeedId.value) return
  if (e.target instanceof Node && popoverEl.value?.contains(e.target)) return
  if (!popoverPinned.value) closePopover()
  else repositionPopover()
}

function attachGlobalListeners() {
  if (typeof window === 'undefined') return
  window.addEventListener('keydown', onGlobalKeydown)
  window.addEventListener('pointerdown', onGlobalPointerDown, true)
  window.addEventListener('resize', onGlobalResize)
  window.addEventListener('scroll', onGlobalScroll, true)
}

function detachGlobalListeners() {
  if (typeof window === 'undefined') return
  window.removeEventListener('keydown', onGlobalKeydown)
  window.removeEventListener('pointerdown', onGlobalPointerDown, true)
  window.removeEventListener('resize', onGlobalResize)
  window.removeEventListener('scroll', onGlobalScroll, true)
}

watch(popoverFeedId, (next, prev) => {
  if (next && !prev) attachGlobalListeners()
  else if (!next && prev) detachGlobalListeners()
})
watch(section, s => {
  closeTip()
  if (s !== 'oracle') closePopover()
  if (s !== 'governance') closeProposalDetail()
  loadError.value = ''
  if (props.node) void loadSection(s, false)
})

const totalFbBurnedRaw = computed(() => {
  const b = buyback.value
  if (!b) return '0'
  try {
    return (BigInt(b.total_fb_burned_buyback || '0') + BigInt(b.total_fb_burned_rent || '0')).toString()
  } catch {
    return '0'
  }
})

function fmt18(raw?: string): string {
  return raw && /^\d+$/.test(raw) ? fmtRawFixed(raw, 18, 3) : '0.000'
}

function fmt8(raw?: string): string {
  return raw && /^\d+$/.test(raw) ? fmtRawFixed(raw, 8, 3) : '0.000'
}

function cleanEnum(v?: string | number, prefix = ''): string {
  if (v === undefined || v === null) return ''
  const s = String(v)
  return prefix && s.startsWith(prefix) ? s.slice(prefix.length) : s
}

function buybackKindLabel(kind?: string): string {
  const k = (kind || '').toLowerCase()
  if (k === 'buyback_ioc' || k === 'buyback') return text('自动回购销毁', 'Auto Buyback')
  if (k.startsWith('rent_')) return text('租金回收清算', 'Rent Recycle')
  return kind || '—'
}

const SKIP_REASON_MAP: Record<string, [string, string]> = {
  invalid_ref_ema: ['等待现货参考均价建立', 'Waiting for spot reference price'],
  insufficient_anchor_samples: ['现货成交样本不足，暂缓回购', 'Waiting for enough spot samples'],
  anchor_stale: ['现货参考价过久未更新，暂缓回购', 'Spot reference price is stale'],
  no_liquidity_within_limit: ['卖盘价格超出滑点保护上限', 'No sell depth within slippage cap'],
  below_min_quote: ['回购池余额低于单次门槛', 'Pool below minimum threshold'],
  buyback_disabled: ['自动回购已由治理暂停', 'Paused by governance'],
  zero_max_base_qty: ['预算不足买入最小单位', 'Budget below min order unit'],
  missing_buyback_state: ['回购参数初始化中', 'Initializing config'],
  invalid_config: ['回购参数初始化中', 'Initializing config'],
}

function skipReasonLabel(reason?: string): string {
  if (!reason) return ''
  const hit = SKIP_REASON_MAP[reason]
  if (hit) return text(hit[0], hit[1])
  if (reason.startsWith('ioc_failed:')) return text('盘口未成交（深度或滑点不足）', 'IOC order unfilled')
  return reason
}

const ASSET_CLASS_MAP: Record<string, [string, string]> = {
  CRYPTO: ['加密货币', 'Crypto'],
  METAL: ['贵金属', 'Metals'],
  US_EQUITY: ['美股', 'US Stocks'],
}

function assetClassLabel(v?: string): string {
  const k = cleanEnum(v, 'ORACLE_ASSET_').toUpperCase()
  const hit = ASSET_CLASS_MAP[k]
  return hit ? text(hit[0], hit[1]) : (k || '—')
}

const PROTECT_MAP: Record<string, [string, string]> = {
  COLD_START: ['初始化中', 'Cold Start'],
  FEED_STALE: ['报价暂未更新', 'Feed Stale'],
  FEED_DISAGREEMENT: ['节点报价分歧', 'Disagreement'],
  THIN_BOOK_CLOSED: ['休市薄盘保护', 'Thin-Book Halt'],
  MARKET_HALTED: ['治理暂停', 'Governance Halt'],
}

function protectionLabel(v?: string): string {
  const k = cleanEnum(v, 'ORACLE_PROTECT_').toUpperCase()
  const hit = PROTECT_MAP[k]
  return hit ? text(hit[0], hit[1]) : (k || '—')
}

const MARKET_STATUS_MAP: Record<string, [string, string]> = {
  ACTIVE: ['交易中', 'Active'],
  REDUCE_ONLY: ['仅支持平仓', 'Reduce Only'],
  SETTLED: ['已结算', 'Settled'],
  DELISTED: ['已下架', 'Delisted'],
}

function marketStatusLabel(v?: string): string {
  const k = cleanEnum(v, 'ORACLE_MARKET_').toUpperCase()
  const hit = MARKET_STATUS_MAP[k]
  return hit ? text(hit[0], hit[1]) : (k || '—')
}

const SESSION_MODE_MAP: Record<string, [string, string]> = {
  NORMAL: ['开市中', 'Open'],
  SCHEDULED_CLOSED: ['计划休市', 'Scheduled Closed'],
  REOPEN_CONFIRM: ['复市确认中', 'Reopen Confirm'],
}

function sessionModeLabel(v?: string): string {
  const k = cleanEnum(v, 'ORACLE_SESSION_').toUpperCase()
  const hit = SESSION_MODE_MAP[k]
  return hit ? text(hit[0], hit[1]) : (k || '—')
}

const PROPOSAL_STATUS_MAP: Record<string, [string, string]> = {
  voting: ['投票中', 'Voting'],
  locked: ['已通过 · 等待生效', 'Passed · Pending'],
  executed: ['已生效', 'Executed'],
  rejected: ['未通过', 'Rejected'],
  expired: ['已过期', 'Expired'],
  execution_failed: ['执行失败', 'Execution Failed'],
}

function proposalStatusLabel(status?: string): string {
  const k = (status || '').toLowerCase()
  const hit = PROPOSAL_STATUS_MAP[k]
  return hit ? text(hit[0], hit[1]) : (status || '—').toUpperCase()
}

const ORACLE_ACTION_LABELS: Record<string, string> = {
  '1': 'UPSERT_MODULE',
  '2': 'UPSERT_SOURCE',
  '3': 'UPSERT_FEED',
  '4': 'CREATE_MARKET',
  '6': 'UPDATE_MARKET_SAFE',
  '7': 'UPDATE_MARKET_RISK',
  '8': 'TRANSITION_DELIST',
  '9': 'CORPORATE_SPLIT',
  '10': 'UPDATE_GLOBAL_CFG',
  '11': 'UPDATE_BUYBACK_CFG',
  '12': 'EMERGENCY_HALT',
}

const ORACLE_ACTION_TEXT: Record<string, [string, string]> = {
  UPSERT_MODULE: ['更新 WASM 模块', 'UPSERT_MODULE'],
  UPSERT_SOURCE: ['新增/更新数据源', 'UPSERT_SOURCE'],
  UPSERT_FEED: ['新增/更新价格源', 'UPSERT_FEED'],
  CREATE_MARKET: ['新增市场', 'CREATE_MARKET'],
  UPDATE_MARKET_SAFE: ['收紧风控', 'UPDATE_MARKET_SAFE'],
  UPDATE_MARKET_RISK: ['调整风控', 'UPDATE_MARKET_RISK'],
  TRANSITION_DELIST: ['平滑下架', 'TRANSITION_DELIST'],
  CORPORATE_SPLIT: ['拆股/合股', 'CORPORATE_SPLIT'],
  UPDATE_GLOBAL_CFG: ['更新预言机配置', 'UPDATE_GLOBAL_CFG'],
  UPDATE_BUYBACK_CFG: ['更新回购配置', 'UPDATE_BUYBACK_CFG'],
  EMERGENCY_HALT: ['紧急暂停', 'EMERGENCY_HALT'],
}

function oracleActionCode(a: GovOracleActionView): string {
  const raw = String(a.kind ?? '')
  return ORACLE_ACTION_LABELS[raw] || raw.replace(/^GOV_ORACLE_/, '') || 'UNKNOWN'
}

function oracleActionCodeLabel(code: string): string {
  const hit = ORACLE_ACTION_TEXT[code]
  return hit ? text(hit[0], hit[1]) : code
}

function oracleActionLabel(a: GovOracleActionView): string {
  return oracleActionCodeLabel(oracleActionCode(a))
}

function shortPairLabel(pair: string): string {
  return pair.endsWith('_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f')
    ? `${pair.slice(0, pair.indexOf('_'))}/ETH.DAI`
    : pair
}

function oracleActionTarget(a: GovOracleActionView): string {
  if (a.target_pair) return shortPairLabel(a.target_pair) + (a.halt_flag ? text('（暂停）', ' (HALT)') : '')
  if (a.market?.pair) return shortPairLabel(a.market.pair)
  if (a.feed?.feed_id) return a.feed.feed_id
  if (a.source?.source_id) return a.source.source_id
  if (a.module?.module_id) return a.module.module_id
  if (a.corporate_split?.pair) {
    return `${shortPairLabel(a.corporate_split.pair)} (${a.corporate_split.numerator}/${a.corporate_split.denominator} @ #${a.corporate_split.effective_height ?? 0})`
  }
  return '—'
}

function isHighRiskDelay(p: GovProposalView): boolean {
  if ((p.exec_delay_blocks || 0) >= 17280) return true
  if (!p.oracle_actions?.length) return false
  return p.oracle_actions.some(a => {
    const code = oracleActionCode(a)
    return code !== 'UPDATE_MARKET_SAFE' && code !== 'EMERGENCY_HALT'
  })
}

                                                     
const selectedProposal = ref<GovProposalView | null>(null)
const detailVotes = ref<GovVoteRecordView[]>([])
const detailNextVoteAfter = ref('')
const detailLoading = ref(false)
const detailVotesLoadingMore = ref(false)
const detailError = ref('')
const detailSelectedModuleId = ref('')
const detailExpandedHex = ref(false)
const oracleCtxLoading = ref(false)
let detailController: AbortController | undefined
let oracleCtxController: AbortController | undefined

interface MergedSourceItem {
  source_id: string
  version: number
  canonical_upstream_id: string
  module_id: string
  allowed_hosts: string[]
  endpoints: { region_tag: string; url_template: string }[]
  parse_spec: string
  allow_relay: boolean
  enabled: boolean
  origin: 'proposal' | 'live'
}

const MARKET_STATUS_NUM: Record<string, string> = {
  '2': 'ACTIVE', '3': 'REDUCE_ONLY', '4': 'SETTLED', '5': 'DELISTED',
}
const ASSET_CLASS_NUM: Record<string, string> = {
  '0': 'CRYPTO', '1': 'US_EQUITY', '2': 'METAL',
}

function normalizeAssetClass(v?: number | string): string {
  const s = v === undefined || v === null ? '' : String(v)
  return cleanEnum(ASSET_CLASS_NUM[s] ?? s, 'ORACLE_ASSET_').toUpperCase()
}

function marketStatusText(v?: number | string): string {
  const s = v === undefined || v === null ? '' : String(v)
  return marketStatusLabel(MARKET_STATUS_NUM[s] ?? s)
}

function assetClassText(v?: number | string): string {
  return assetClassLabel(normalizeAssetClass(v))
}

function assetClassTone(code: string): string {
  if (code === 'US_EQUITY') return 'info'
  if (code === 'METAL') return 'warn'
  if (code === 'CRYPTO') return 'ok'
  return 'neutral'
}

function inferAssetClassFromFeedId(feedId: string): string {
  const upper = feedId.toUpperCase()
  if (upper.startsWith('USEQ_') || upper.startsWith('EQUITY_')) return 'US_EQUITY'
  if (upper.startsWith('METAL_')) return 'METAL'
  if (upper.startsWith('CRYPTO_')) return 'CRYPTO'
  return ''
}

function pushMergedSource(
  list: MergedSourceItem[],
  seen: Set<string>,
  raw: Partial<MergedSourceItem> & { source_id?: string },
  origin: 'proposal' | 'live',
) {
  const sid = raw.source_id || ''
  if (!sid || seen.has(sid)) return
  seen.add(sid)
  list.push({
    source_id: sid,
    version: raw.version ?? 1,
    canonical_upstream_id: raw.canonical_upstream_id || '',
    module_id: raw.module_id || '',
    allowed_hosts: raw.allowed_hosts || [],
    endpoints: raw.endpoints || [],
    parse_spec: raw.parse_spec || '',
    allow_relay: Boolean(raw.allow_relay),
    enabled: raw.enabled !== false,
    origin,
  })
}

function formatOiCap(v?: string): string {
  return (!v || /^0+$/.test(v)) ? text('不限', 'Unlimited') : `${fmt18(v)} DAI`
}

const detailContext = computed(() => {
  const p = selectedProposal.value
  const actions = p?.oracle_actions || []
  const actionLabels = [...new Set(actions.map(oracleActionCode))]
  const proposalModules = actions.map(a => a.module).filter((m): m is NonNullable<GovOracleActionView['module']> => Boolean(m?.module_id))
  const proposalMarket = actions.find(a => a.market)?.market
  const proposalFeed = actions.find(a => a.feed)?.feed
  const pair = proposalMarket?.pair || actions.find(a => a.target_pair)?.target_pair || actions.find(a => a.corporate_split?.pair)?.corporate_split?.pair || ''
  const relatedMarket = pair ? markets.value.find(m => m.pair === pair) : undefined

  const proposalSourceIds = new Set(actions.map(a => a.source?.source_id).filter((s): s is string => Boolean(s)))
  let feedId = proposalFeed?.feed_id || proposalMarket?.feed_id || relatedMarket?.feed_id || ''
  let relatedFeed = feedId ? feeds.value.find(f => f.feed_id === feedId) : undefined
  if (!relatedFeed && proposalSourceIds.size) {
    relatedFeed = feeds.value.find(f => (f.sources || []).some(s => proposalSourceIds.has(s.source_id)))
    if (relatedFeed && !feedId) feedId = relatedFeed.feed_id
  }
  const linkedMarket = relatedMarket || (feedId ? markets.value.find(m => m.feed_id === feedId) : undefined)

  const assetClassCode = normalizeAssetClass(proposalFeed?.asset_class ?? relatedFeed?.asset_class) || inferAssetClassFromFeedId(feedId)
  const baseCode = proposalMarket?.base_code || linkedMarket?.base_code || proposalFeed?.base_symbol || relatedFeed?.base_symbol || (pair.includes('_') ? pair.split('_')[0]! : pair)
  const displayPair = baseCode ? `${baseCode}/ETH.DAI` : pair

  const sources: MergedSourceItem[] = []
  const seenSources = new Set<string>()
  for (const act of actions) {
    if (act.source) pushMergedSource(sources, seenSources, act.source, 'proposal')
  }
  for (const s of relatedFeed?.sources || []) {
    pushMergedSource(sources, seenSources, s, 'live')
  }

  const moduleIds: string[] = []
  const seenMods = new Set<string>()
  const addMod = (id?: string) => {
    if (id && !seenMods.has(id)) {
      seenMods.add(id)
      moduleIds.push(id)
    }
  }
  for (const m of proposalModules) addMod(m.module_id)
  for (const s of sources) addMod(s.module_id)

  const statusCode = proposalMarket?.status !== undefined
    ? (MARKET_STATUS_NUM[String(proposalMarket.status)] ?? cleanEnum(proposalMarket.status, 'ORACLE_MARKET_').toUpperCase())
    : cleanEnum(linkedMarket?.status, 'ORACLE_MARKET_').toUpperCase()
  const statusText = statusCode ? marketStatusLabel(statusCode) : ''
  const statusFromLive = proposalMarket?.status === undefined && Boolean(linkedMarket?.status)
  const maxLeverage = proposalMarket?.max_leverage ?? linkedMarket?.max_leverage
  const mmRateBps = proposalMarket?.mm_rate_bps ?? linkedMarket?.mm_rate_bps
  const hasMarket = Boolean(proposalMarket || linkedMarket)
  const oiCap = proposalMarket ? (proposalMarket.oi_cap ?? '') : (linkedMarket?.oi_cap ?? '')
  const is24x7 = proposalMarket?.schedule?.is_24x7 ?? linkedMarket?.is_24x7
  const haltedByGov = proposalMarket?.halted_by_gov ?? linkedMarket?.halted_by_gov ?? false
  const hasSubject = Boolean(displayPair || feedId || assetClassCode || sources.length || moduleIds.length)

  return {
    hasSubject,
    hasMarket,
    actionLabels,
    assetClassCode,
    assetClassText: assetClassCode ? assetClassLabel(assetClassCode) : '',
    baseCode,
    displayPair,
    pair: pair || linkedMarket?.pair || '',
    feedId,
    relatedFeed,
    linkedMarket,
    proposalModules,
    sources,
    moduleIds,
    statusCode,
    statusText,
    statusFromLive,
    maxLeverage,
    mmRateBps,
    oiCap,
    is24x7,
    haltedByGov,
    priceWad: relatedFeed?.price_wad || linkedMarket?.mark_price || '',
    sourceCount: relatedFeed?.source_count ?? sources.length,
    minSources: proposalFeed?.min_sources ?? relatedFeed?.min_sources,
    proposalHasSources: sources.some(s => s.origin === 'proposal'),
    liveFeedHasSources: sources.some(s => s.origin === 'live'),
  }
})

const detailModuleKey = computed(() =>
  props.node && detailSelectedModuleId.value ? `${props.node}|${detailSelectedModuleId.value}` : '',
)
const detailModuleState = computed<ModuleCacheEntry | undefined>(() =>
  detailModuleKey.value ? moduleCache[detailModuleKey.value] : undefined,
)
const detailModuleMeta = computed<OracleModuleSummary | undefined>(() => {
  const id = detailSelectedModuleId.value
  if (!id) return undefined
  if (detailModuleState.value?.detail) return detailModuleState.value.detail
  if (oracleModules.value[id]) return oracleModules.value[id]
  const pm = detailContext.value.proposalModules.find(m => m.module_id === id)
  if (!pm?.module_id) return undefined
  return {
    module_id: pm.module_id,
    version: pm.version ?? 1,
    abi_version: pm.abi_version ?? 1,
    sha256: pm.sha256 || '',
    size_bytes: pm.size_bytes ?? 0,
    enabled: pm.enabled !== false,
    updated_height: pm.updated_height ?? 0,
  }
})
const detailModuleBytes = computed<Uint8Array>(() => {
  const b64 = detailModuleState.value?.detail?.wasm_base64
  return b64 ? decodeBase64Bytes(b64) : new Uint8Array(0)
})
const detailWasmInfo = computed(() =>
  detailModuleBytes.value.length ? inspectWasmBytecode(detailModuleBytes.value) : null,
)
const detailHexPreview = computed(() => {
  const bytes = detailModuleBytes.value
  if (!bytes.length) return { text: '', truncated: false }
  return formatHexPreview(bytes, detailExpandedHex.value ? bytes.length : 512)
})

const detailOpenSections = reactive<Record<string, boolean>>({})
const resetDetailSections = () => { for (const k of Object.keys(detailOpenSections)) delete detailOpenSections[k] }
const toggleDetailSection = (k: string) => { detailOpenSections[k] = !detailOpenSections[k] }

function selectDetailModule(moduleId: string) {
  if (!moduleId) return
  detailSelectedModuleId.value = moduleId
  detailExpandedHex.value = false
  detailOpenSections.wasm = true
  void ensureModuleLoaded(moduleId)
}

function abortOracleContext() {
  oracleCtxController?.abort()
  oracleCtxController = undefined
  oracleCtxLoading.value = false
}

async function ensureOracleContextLoaded() {
  const node = props.node
  if (!node || loadedSections.has('oracle') || oracleCtxLoading.value) return
  const ctrl = new AbortController()
  oracleCtxController = ctrl
  oracleCtxLoading.value = true
  try {
    const [fd, mk] = await Promise.all([
      fetchOracleFeeds(node, ctrl.signal),
      fetchOracleMarkets(node, ctrl.signal),
    ])
    if (ctrl.signal.aborted || node !== props.node) return
    feeds.value = fd?.feeds || []
    oracleModules.value = fd?.modules || {}
    markets.value = mk?.markets || []
    loadedSections.add('oracle')
  } catch {
                                                                                              
  } finally {
    if (oracleCtxController === ctrl) {
      oracleCtxController = undefined
      oracleCtxLoading.value = false
    }
  }
}

function stakePct(part?: string, total?: string): string {
  try {
    const p = BigInt(part || '0'), t = BigInt(total || '0')
    if (t <= 0n || p <= 0n) return '0.00'
    const bp = (p * 10000n) / t
    return `${bp / 100n}.${String(bp % 100n).padStart(2, '0')}`
  } catch {
    return '0.00'
  }
}

function decodeSourceSpec(raw?: string) {
  if (!raw) return []
  const bytes = decodeBase64Bytes(raw)
  const decoded = bytes.length ? new TextDecoder('utf-8', { fatal: false }).decode(bytes) : ''
  const entries = splitParseSpec(decoded)
  return entries.length ? entries : splitParseSpec(raw)
}

function actionJsonPreview(p: GovProposalView): string {
  try {
    return JSON.stringify({ proposal: p, votes: detailVotes.value }, null, 2)
  } catch {
    return ''
  }
}

                                                         
interface ConceptTipState { key: string; title: string; body: string }
const activeTip = ref<ConceptTipState | null>(null)
const tipPinned = ref(false)
const tipAnchorEl = ref<HTMLElement | null>(null)
const tipEl = ref<HTMLElement | null>(null)
const tipPos = ref({ left: 8, top: 8 })
let tipCloseTimer: ReturnType<typeof setTimeout> | undefined

const CONCEPT_TIPS: Record<string, [string, string, string, string]> = {
  exec_delay: ['执行延迟分级', '安全单调收紧（如降杠杆、紧急暂停）走短延迟快通道；上新、放宽风控、拆股、下架等高危改动走更长等待窗口，给用户留出平仓与复核时间。', 'Execution Delay Tiers', 'Safe tightening (lower leverage, emergency halt) uses a short delay; high-risk changes (listing, loosening limits, splits, delisting) wait longer so traders can react.'],
  scheduled_session: ['非 7×24 交易时段', '美股与贵金属存在周末/盘后休市，闭市期间没有外部实时喂价，系统自动收紧杠杆与 OI 上限，并切换内部盘口 EWMA 保护。', 'Scheduled Session', 'US stocks and metals close on weekends/after-hours without live external quotes. Closed sessions tighten leverage/OI caps and use internal orderbook EWMA protection.'],
  max_leverage: ['最大杠杆', '允许开仓的最高倍数。例如 15x 表示用 100 DAI 保证金最高可开 1,500 DAI 名义价值的仓位。', 'Max Leverage', 'Maximum allowed leverage. E.g. 15x lets 100 DAI margin open up to 1,500 DAI notional.'],
  mm_rate: ['维持保证金率 (bps)', '1 bps = 0.01%（如 400 bps = 4%）。持仓保证金比例跌破该阈值时触发强平，避免亏损扩大到穿仓。', 'Maintenance Margin (bps)', '1 bps = 0.01% (e.g. 400 bps = 4%). Positions dropping below this equity ratio trigger liquidation.'],
  oi_cap: ['OI 上限（未平仓总量上限）', '限制全市场单边开仓总规模（名义价值）。显示「不限」表示开市期间不设上限（美股/贵金属休市仍受 ClosedOiCap 保护）；本链永续采用保险基金 + 方案 A 同步 ADL，不会发生账本资不抵债。', 'Open Interest Cap', 'Caps total one-sided notional exposure. Unlimited means no open-session cap (closed US stock/metal sessions still enforce ClosedOiCap); insurance + synchronous ADL keep the ledger solvent.'],
  sources_ratio: ['数据源（已配 / 最小）', '格式为「总配置源数 / 最小有效源数」，例如 7/3 表示配置了 7 个独立上游源，每轮至少 3 个返回有效报价才合成价格，防止单源故障或插针。', 'Sources (Total / Min)', 'Total configured sources vs minimum required per round (e.g. 7/3), protecting against single-source outages or spikes.'],
  wasm_module: ['链上 WASM 解析模块', '存在链上的纯计算 WebAssembly 字节码，用来把不同交易所返回的 JSON 解析成统一价格，不含网络、文件或系统时间权限。', 'On-Chain WASM Parser', 'Pure-compute WebAssembly bytecode stored on-chain to extract prices from upstream JSON without network, filesystem, or clock access.'],
  allowed_hosts: ['白名单域名', '强制中继/验证节点只能访问列出的 HTTPS 公网域名，拦截内网 IP 与重定向攻击（防 SSRF）。', 'Allowed Hosts', 'Restricts relays/validators to these public HTTPS hostnames, blocking private IPs and SSRF.'],
  parse_spec: ['解析规则 (parse_spec)', '告诉 WASM 解析器从 JSON 响应的哪个字段路径提取价格和时间戳（如 price=data.last）。', 'Parse Spec', 'Tells the WASM parser which JSON field paths contain price and timestamp (e.g. price=data.last).'],
  relay_mode: ['采集模式 (Relay / Direct)', 'Relay 允许验证者经中继节点代采并校验证明；Direct 要求验证者直连目标 HTTPS 接口。', 'Fetch Mode (Relay / Direct)', 'Relay lets validators ingest via relay nodes; Direct requires fetching the HTTPS endpoint directly.'],
  wasm_pure: ['0 imports · 无网络纯计算', 'WASM 文件不含任何外部导入函数，无法联网、读磁盘或取本地时钟，保证所有节点对同一份响应算出完全一致的价格。', '0 imports · Pure Compute', 'Zero imported host functions: cannot access network, disk, or clock, guaranteeing identical deterministic output across all nodes.'],
  ins_target: ['保险基金下限 / 占比', '目标水位线 = max(下限, OI × 标记价 × 占比)。保险基金高于目标水位且无缺口时，永续净手续费 100% 流入 FB 回购池。', 'Insurance Floor / OI BPS', 'Target = max(floor, OI × mark × bps). Once funded with zero shortfall, 100% of perp net fees route to the FB buyback pool.'],
  multiplier: ['合约系数', '拆股/合股比例因子（如 2:1 拆股后为 2/1），调整持仓数量与价格刻度同时保持用户保证金总额不变。', 'Contract Multiplier', 'Split/reverse-split ratio (e.g. 2/1) scaling qty/price while preserving exact position margin.'],
  spread_dev: ['最小源 / 离散阈值', '有效报价数须 ≥ 最小源数，且多源报价最大价差须 ≤ 离散阈值（bps），超限本轮拒绝采信。', 'Min Sources / Spread Cap', 'Requires at least min_sources quotes within max_source_spread_bps; otherwise the round is rejected.'],
  jump_guard: ['偏离 / 跳变阈值', '验证者报价偏离中位数的容忍度及单轮跳变门槛；超跳变阈值需连续确认指定轮数（r）才切换价格。', 'Validator Dev / Jump Guard', 'Max allowed validator deviation and single-round jump; larger jumps require jump_confirm_rounds consecutive confirmations.'],
  source_age: ['源超时 / 过期块数', '单条上游报价的最大允许时间戳延迟（秒）以及喂价停更后触发 STALE 保护的区块数。', 'Max Age / Stale Blocks', 'Maximum upstream quote age (sec) and blocks without update before STALE protection triggers.'],
  session_protect: ['交易时段 / 保护', '展示当前处于开市、休市还是复市确认期；出现红标签表示触发了过期、分歧、休市薄盘或治理暂停等保护（仅允许平仓）。', 'Session / Protection', 'Shows open/closed/reopen state; red badges indicate stale, disagreement, thin-book, or governance-halt protection (reduce-only).'],
}

const ACTION_TIPS: Record<string, [string, string]> = {
  CREATE_MARKET: ['直接新增并启用永续合约市场（无价前由冷启动保护禁开仓）。', 'Creates and activates a new perpetual market (cold-start guarded until priced).'],
  UPDATE_MARKET_SAFE: ['短延迟安全快通道，仅允许单调收紧风控（降杠杆、提维保、降上限、升保险水位）。', 'Short-delay safe path allowing monotonic tightening only.'],
  UPDATE_MARKET_RISK: ['高危延迟参数修改，可放宽杠杆/维保/OI 上限或解除治理暂停。', 'High-risk delayed update that may loosen limits or lift a governance halt.'],
  EMERGENCY_HALT: ['短延迟单调紧急熔断（仅能暂停交易，恢复须走高危延迟）。', 'Monotonic emergency halt (unhalt requires high-risk delay).'],
  TRANSITION_DELIST: ['平滑下架：先进入仅平仓（REDUCE_ONLY），到达目标高度后统一结算下架并归集保险基金。', 'Graceful delist: switches to REDUCE_ONLY, then settles and delists at target height.'],
  CORPORATE_SPLIT: ['按比例拆股/合股，保持用户保证金总额不变。', 'Applies a split/reverse-split while preserving margin.'],
  UPSERT_SOURCE: ['新增或更新单个上游数据源 URL 与解析规则。', 'Adds or updates an upstream source URL and parse spec.'],
  UPSERT_FEED: ['新增或更新价格源（绑定多个独立上游源与防插针阈值）。', 'Adds or updates a price feed and outlier thresholds.'],
  UPSERT_MODULE: ['注册或升级链上 WASM 解析模块字节码。', 'Registers or upgrades on-chain WASM parser bytecode.'],
  UPDATE_GLOBAL_CFG: ['更新预言机全局轮次间隔与法定人数阈值。', 'Updates global oracle round interval and quorum.'],
  UPDATE_BUYBACK_CFG: ['更新 FB 自动回购销毁频率、滑点上限与单次限额。', 'Updates FB buyback interval, slippage cap, and size limits.'],
}

const MARKET_STATUS_TIPS: Record<string, [string, string]> = {
  ACTIVE: ['交易中：正常支持开仓与平仓。', 'Active: normal opening and closing enabled.'],
  REDUCE_ONLY: ['仅支持平仓：禁止开新仓，只允许减仓/平仓（如退市过渡期）。', 'Reduce-only: new opens blocked; closing allowed.'],
  SETTLED: ['已结算：仓位已按结算价清零，等待终态归档。', 'Settled: positions settled at final price.'],
  DELISTED: ['已下架：市场终止交易，保险基金已按规则归集。', 'Delisted: market closed permanently and insurance swept.'],
}

function conceptTip(key: string): ConceptTipState {
  const hit = CONCEPT_TIPS[key]
  return hit ? { key, title: text(hit[0], hit[2]), body: text(hit[1], hit[3]) } : { key, title: key, body: '' }
}

function actionTip(code: string): ConceptTipState {
  const hit = ACTION_TIPS[code]
  const label = oracleActionCodeLabel(code)
  return {
    key: `act:${code}`,
    title: label === code ? code : `${label} (${code})`,
    body: hit ? text(hit[0], hit[1]) : text('链上预言机/市场治理动作。', 'On-chain oracle/market governance action.'),
  }
}

function statusTip(statusCode: string, label: string, fromLive: boolean): ConceptTipState {
  const raw = MARKET_STATUS_TIPS[statusCode]
  const base = raw ? text(raw[0], raw[1]) : label
  return {
    key: `st:${statusCode}`,
    title: label,
    body: fromLive ? `${base}${text('（注：引用型提案显示的是该市场当前链上最新状态）', ' (Live chain status for referencing proposal.)')}` : base,
  }
}

function clearTipCloseTimer() {
  if (tipCloseTimer !== undefined) {
    clearTimeout(tipCloseTimer)
    tipCloseTimer = undefined
  }
}

function closeTip() {
  clearTipCloseTimer()
  activeTip.value = null
  tipPinned.value = false
  tipAnchorEl.value = null
}

function scheduleTipClose() {
  clearTipCloseTimer()
  if (tipPinned.value) return
  tipCloseTimer = setTimeout(() => {
    tipCloseTimer = undefined
    if (!tipPinned.value) closeTip()
  }, 120)
}

function repositionTip() {
  const anchor = tipAnchorEl.value
  if (!anchor || !activeTip.value || typeof window === 'undefined') return
  if (!document.contains(anchor)) {
    closeTip()
    return
  }
  const rect = anchor.getBoundingClientRect()
  const tipRect = tipEl.value?.getBoundingClientRect()
  const pos = computePopoverPosition(
    { left: rect.left, top: rect.top, bottom: rect.bottom, width: rect.width },
    tipRect?.width || 280,
    tipRect?.height || 104,
    window.innerWidth,
    window.innerHeight,
  )
  tipPos.value = { left: pos.left, top: pos.top }
}

function openTip(tip: ConceptTipState, e: Event, pin: boolean) {
  const el = e.currentTarget as HTMLElement | null
  if (!el || !tip.body) return
  clearTipCloseTimer()
  if (pin && tipPinned.value && activeTip.value?.key === tip.key) {
    closeTip()
    return
  }
  activeTip.value = tip
  tipAnchorEl.value = el
  if (pin) tipPinned.value = true
  void nextTick(repositionTip)
}

function onTipPointerDown(e: Event) {
  const target = e.target
  if (!(target instanceof Node)) return
  if (tipEl.value?.contains(target)) return
  if (target instanceof Element && target.closest('.tip-q')) return
  closeTip()
}

function onTipResizeOrScroll(e: Event) {
  if (!activeTip.value) return
  if (e.type === 'scroll' && e.target instanceof Node && tipEl.value?.contains(e.target)) return
  if (!tipPinned.value) closeTip()
  else repositionTip()
}

watch(activeTip, (next, prev) => {
  if (typeof window === 'undefined') return
  if (next && !prev) {
    window.addEventListener('pointerdown', onTipPointerDown, true)
    window.addEventListener('resize', onTipResizeOrScroll)
    window.addEventListener('scroll', onTipResizeOrScroll, true)
    if (!popoverFeedId.value && !selectedProposal.value) window.addEventListener('keydown', onDetailKeydown)
  } else if (!next && prev) {
    window.removeEventListener('pointerdown', onTipPointerDown, true)
    window.removeEventListener('resize', onTipResizeOrScroll)
    window.removeEventListener('scroll', onTipResizeOrScroll, true)
    if (!selectedProposal.value) window.removeEventListener('keydown', onDetailKeydown)
  }
})

function closeProposalDetail() {
  closeTip()
  resetDetailSections()
  detailController?.abort()
  detailController = undefined
  selectedProposal.value = null
  detailVotes.value = []
  detailNextVoteAfter.value = ''
  detailError.value = ''
  detailLoading.value = false
  detailVotesLoadingMore.value = false
  detailSelectedModuleId.value = ''
  detailExpandedHex.value = false
}

async function fetchProposalDetail(id: number, voteAfter = '') {
  if (!props.node) return
  detailController?.abort()
  const ctrl = new AbortController()
  detailController = ctrl
  if (voteAfter) detailVotesLoadingMore.value = true
  else {
    detailLoading.value = true
    detailError.value = ''
  }
  try {
    const resp = await fetchGovProposal(props.node, id, { includeVotes: true, voteAfter: voteAfter || undefined, voteLimit: 200 }, ctrl.signal)
    if (ctrl.signal.aborted || selectedProposal.value?.proposal_id !== id) return
    if (resp?.proposal) selectedProposal.value = resp.proposal
    const incoming = resp?.votes || []
    detailVotes.value = voteAfter ? [...detailVotes.value, ...incoming] : incoming
    detailNextVoteAfter.value = resp?.next_vote_after || ''
  } catch (err) {
    if (!ctrl.signal.aborted) detailError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (detailController === ctrl) {
      detailController = undefined
      detailLoading.value = false
      detailVotesLoadingMore.value = false
    }
  }
}

function openProposalDetail(p: GovProposalView) {
  closePopover()
  resetDetailSections()
  selectedProposal.value = p
  detailVotes.value = []
  detailNextVoteAfter.value = ''
  detailError.value = ''
  detailSelectedModuleId.value = ''
  detailExpandedHex.value = false
  void ensureOracleContextLoaded()
  void fetchProposalDetail(p.proposal_id)
}

watch(
  [selectedProposal, () => detailContext.value.moduleIds],
  ([p, ids]) => {
    if (!p || !ids.length) return
    if (!detailSelectedModuleId.value || !ids.includes(detailSelectedModuleId.value)) {
      detailSelectedModuleId.value = ids[0]!
      detailExpandedHex.value = false
    }
    void ensureModuleLoaded(detailSelectedModuleId.value)
  },
  { immediate: false },
)

function onDetailKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  if (activeTip.value) closeTip()
  else if (selectedProposal.value) closeProposalDetail()
}

watch(selectedProposal, (next, prev) => {
  if (typeof window === 'undefined') return
  if (next && !prev) window.addEventListener('keydown', onDetailKeydown)
  else if (!next && prev) window.removeEventListener('keydown', onDetailKeydown)
})

async function loadSection(target: ProtocolSection, force = false) {
  if (!props.node) return
  if (!force && loadedSections.has(target)) return
  if (force) {
    closePopover()
    if (target === 'oracle') {
      abortOracleContext()
      clearModuleCache()
    }
  }
  controller?.abort()
  const next = new AbortController()
  controller = next
  loading.value = true
  loadError.value = ''
  try {
    if (target === 'buyback') {
      const [bb, hist] = await Promise.all([
        fetchBuybackSummary(props.node, next.signal),
        fetchBuybackHistory(props.node, 20, next.signal),
      ])
      if (next.signal.aborted) return
      buyback.value = bb
      buybackRecords.value = hist?.records || []
    } else if (target === 'oracle') {
      const [fd, mk] = await Promise.all([
        fetchOracleFeeds(props.node, next.signal),
        fetchOracleMarkets(props.node, next.signal),
      ])
      if (next.signal.aborted) return
      feeds.value = fd?.feeds || []
      oracleModules.value = fd?.modules || {}
      markets.value = mk?.markets || []
    } else {
      const [gp, propsResp] = await Promise.all([
        fetchGovParams(props.node, next.signal),
        fetchGovProposals(props.node, { limit: 20 }, next.signal),
      ])
      if (next.signal.aborted) return
      govParams.value = gp
      proposals.value = propsResp?.proposals || []
    }
    loadedSections.add(target)
  } catch (err) {
    if (!next.signal.aborted) {
      loadedSections.delete(target)
      loadError.value = err instanceof Error ? err.message : String(err)
    }
  } finally {
    if (!next.signal.aborted && controller === next) loading.value = false
  }
}

function refreshCurrentSection() {
  void loadSection(section.value, true)
}

watch(() => props.node, () => {
  closePopover()
  closeProposalDetail()
  abortOracleContext()
  clearModuleCache()
  loadedSections.clear()
  loadError.value = ''
  if (props.node) void loadSection(section.value, true)
}, { immediate: true })

onUnmounted(() => {
  controller?.abort()
  abortOracleContext()
  closeTip()
  closePopover()
  closeProposalDetail()
  clearModuleCache()
  detachGlobalListeners()
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', onDetailKeydown)
    window.removeEventListener('pointerdown', onTipPointerDown, true)
    window.removeEventListener('resize', onTipResizeOrScroll)
    window.removeEventListener('scroll', onTipResizeOrScroll, true)
  }
  if (copiedTimer !== undefined) clearTimeout(copiedTimer)
})
</script>

<template>
  <section class="v11-board" data-testid="buyback-oracle-panel">
    <header class="v11-header">
      <span class="v11-title">
        <Flame :size="16" aria-hidden="true" />
        <strong>{{ text('FB 回购销毁 · 价格源 · 链上治理', 'FB Buyback & Burn · Price Feeds · Governance') }}</strong>
      </span>
    </header>

    <div class="v11-body">
      <div class="v11-toolbar">
        <div class="v11-seg" role="tablist">
          <button type="button" role="tab" :aria-selected="section === 'buyback'" :class="['seg-btn', { active: section === 'buyback' }]" @click="section = 'buyback'">
            <Flame :size="14" aria-hidden="true" />
            {{ text('FB 回购销毁', 'FB Buyback & Burn') }}
          </button>
          <button type="button" role="tab" :aria-selected="section === 'oracle'" :class="['seg-btn', { active: section === 'oracle' }]" @click="section = 'oracle'">
            <Radio :size="14" aria-hidden="true" />
            {{ text('价格源 & 市场', 'Price Feeds & Markets') }}
          </button>
          <button type="button" role="tab" :aria-selected="section === 'governance'" :class="['seg-btn', { active: section === 'governance' }]" @click="section = 'governance'">
            <Scale :size="14" aria-hidden="true" />
            {{ text('链上治理提案', 'Governance') }}
          </button>
        </div>
        <button type="button" class="refresh-btn" :disabled="loading || !node" @click="refreshCurrentSection">
          <RefreshCw :size="14" :class="{ spin: loading }" aria-hidden="true" />
          {{ text('刷新', 'Refresh') }}
        </button>
      </div>

      <p v-if="loadError" class="v11-err" role="alert">{{ loadError }}</p>

                                             
      <div v-if="section === 'buyback'" class="v11-pane" data-testid="buyback-pane">
        <div class="metric-grid">
          <article class="m-card">
            <span class="m-label">{{ text('回购池 ETH.DAI 余额', 'Buyback Pool ETH.DAI') }}</span>
            <strong class="m-val mono" data-testid="buyback-pool-dai">{{ fmt18(buyback?.pool_eth_dai_balance) }} DAI</strong>
            <a class="m-sub mono" :href="detailRouteHref('address', buyback?.pool_account || '__fb_buyback_pool__', node)">
              {{ buyback?.pool_account || '__fb_buyback_pool__' }}
            </a>
          </article>
          <article class="m-card">
            <span class="m-label">{{ text('累计销毁 FB（回购 + 租金）', 'Total FB Burned (Buyback + Rent)') }}</span>
            <strong class="m-val mono text-amber" data-testid="buyback-total-burned">{{ fmt8(totalFbBurnedRaw) }} FB</strong>
            <small class="m-sub mono">
              {{ text('回购', 'Buyback') }} {{ fmt8(buyback?.total_fb_burned_buyback) }} · {{ text('租金', 'Rent') }} {{ fmt8(buyback?.total_fb_burned_rent) }}
            </small>
          </article>
          <article class="m-card">
            <span class="m-label">{{ text('累计花费 ETH.DAI', 'Total ETH.DAI Spent') }}</span>
            <strong class="m-val mono" data-testid="buyback-dai-spent">{{ fmt18(buyback?.total_dai_spent) }} DAI</strong>
            <small class="m-sub mono">
              {{ text('永续分流', 'Perp') }} {{ fmt18(buyback?.total_dai_from_future) }} · {{ text('租金', 'Rent') }} {{ fmt18(buyback?.total_dai_from_rent) }}
            </small>
          </article>
          <article class="m-card">
            <span class="m-label">{{ text('FB 剩余流通量', 'FB Circulating Supply') }}</span>
            <strong class="m-val mono" data-testid="buyback-fb-supply">{{ buyback?.fb_total_supply && buyback.fb_total_supply !== '0' ? fmt8(buyback.fb_total_supply) + ' FB' : '—' }}</strong>
            <small class="m-sub">
              {{ text('已扣除回购与租金销毁', 'Net of buyback & rent burns') }}
            </small>
          </article>
          <article class="m-card">
            <span class="m-label">{{ text('参考均价 (FB/ETH.DAI)', 'Reference Avg Price (FB/ETH.DAI)') }}</span>
            <strong class="m-val mono" data-testid="buyback-ref-ema">{{ buyback?.spot_ref_ema_wad && buyback.spot_ref_ema_wad !== '0' ? fmt18(buyback.spot_ref_ema_wad) : '—' }}</strong>
            <small class="m-sub">
              {{ text('样本', 'Samples') }} {{ buyback?.anchor_sample_count ?? 0 }} · #{{ buyback?.last_anchor_height ?? 0 }}
            </small>
          </article>
        </div>

        <div class="sub-block">
          <h4>{{ text('最近回购与销毁记录', 'Recent Buyback & Burn History') }}</h4>
          <div v-if="buybackRecords.length" class="tbl-wrap">
            <table class="v11-table">
              <thead>
                <tr>
                  <th>{{ text('高度', 'Height') }}</th>
                  <th>{{ text('类型', 'Type') }}</th>
                  <th>{{ text('花费 DAI', 'DAI Spent') }}</th>
                  <th>{{ text('销毁 FB', 'FB Burned') }}</th>
                  <th>{{ text('成交均价 / 说明', 'Avg Price / Note') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(rec, idx) in buybackRecords" :key="`${rec.height}-${rec.kind}-${idx}`">
                  <td class="mono">#{{ rec.height ?? 0 }}</td>
                  <td><span class="pill info" :title="rec.kind || undefined">{{ buybackKindLabel(rec.kind) }}</span></td>
                  <td class="mono">{{ fmt18(rec.dai_spent) }}</td>
                  <td class="mono text-amber">{{ fmt8(rec.fb_burned) }}</td>
                  <td :class="{ mono: !rec.skip_reason }" :title="rec.skip_reason || undefined">
                    {{ rec.skip_reason ? skipReasonLabel(rec.skip_reason) : (rec.avg_exec_price_wad && rec.avg_exec_price_wad !== '0' ? fmt18(rec.avg_exec_price_wad) : '—') }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="muted">{{ text('暂无回购销毁历史记录。', 'No buyback or burn records yet.') }}</p>
        </div>
      </div>

                                                      
      <div v-else-if="section === 'oracle'" class="v11-pane" data-testid="oracle-pane">
        <div class="sub-block">
          <h4>{{ text('价格源列表', 'Price Feeds') }} ({{ feeds.length }})</h4>
          <div v-if="feeds.length" class="tbl-wrap">
            <table class="v11-table">
              <thead>
                <tr>
                  <th>{{ text('价格源', 'Price Feed') }}</th>
                  <th>{{ text('类别', 'Class') }}</th>
                  <th>{{ text('最新参考价 (USD)', 'Latest Price (USD)') }}</th>
                  <th>{{ text('状态', 'Status') }}</th>
                  <th>{{ text('数据源 / 验证权重', 'Sources / Weight') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('sources_ratio'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('sources_ratio'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('sources_ratio'), $event, true)">?</button></th>
                  <th>{{ text('轮次', 'Round') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="f in feeds" :key="f.feed_id">
                  <td>
                    <button
                      type="button"
                      class="feed-inspect-btn mono"
                      :class="{ active: popoverFeedId === f.feed_id }"
                      :aria-expanded="popoverFeedId === f.feed_id"
                      :aria-label="text(`查看 ${f.feed_id} 的上游数据源 URL 与链上 WASM 代码`, `Inspect ${f.feed_id} upstream URLs & on-chain WASM`)"
                      @mouseenter="onFeedTriggerEnter(f, $event)"
                      @mouseleave="onFeedTriggerLeave"
                      @focus="onFeedTriggerEnter(f, $event)"
                      @click="onFeedTriggerClick(f, $event)"
                    >{{ f.feed_id }}</button>
                  </td>
                  <td>{{ assetClassLabel(f.asset_class) }}</td>
                  <td class="mono">{{ f.price_wad && f.price_wad !== '0' ? fmt18(f.price_wad) : '—' }}</td>
                  <td>
                    <span :class="['pill', f.valid ? 'ok' : 'warn']" :title="f.valid ? undefined : (f.last_issue || undefined)">
                      {{ f.valid ? text('正常报价', 'Healthy') : protectionLabel(f.last_issue) }}
                    </span>
                  </td>
                  <td class="mono">
                    <button
                      type="button"
                      class="feed-inspect-btn mono"
                      :class="{ active: popoverFeedId === f.feed_id }"
                      :aria-expanded="popoverFeedId === f.feed_id"
                      :aria-label="text(`查看 ${f.feed_id} 数据源 URL 与链上 WASM 代码`, `Inspect ${f.feed_id} source URLs & on-chain WASM`)"
                      @mouseenter="onFeedTriggerEnter(f, $event)"
                      @mouseleave="onFeedTriggerLeave"
                      @focus="onFeedTriggerEnter(f, $event)"
                      @click="onFeedTriggerClick(f, $event)"
                    >{{ f.source_count }}/{{ f.min_sources }}</button>
                    · {{ f.participating_weight ?? 0 }}/{{ f.total_active_weight ?? 0 }}
                  </td>
                  <td class="mono">#{{ f.updated_round ?? 0 }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="muted">{{ text('暂无已注册价格源。', 'No registered price feeds.') }}</p>
        </div>

        <div class="sub-block">
          <h4>{{ text('永续市场状态 (ETH.DAI 结算)', 'Perpetual Markets (ETH.DAI Settled)') }} ({{ markets.length }})</h4>
          <div v-if="markets.length" class="tbl-wrap">
            <table class="v11-table">
              <thead>
                <tr>
                  <th>{{ text('市场', 'Market') }}</th>
                  <th>{{ text('状态', 'Status') }}</th>
                  <th>{{ text('交易时段 / 保护', 'Session / Protection') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('session_protect'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('session_protect'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('session_protect'), $event, true)">?</button></th>
                  <th>{{ text('最大杠杆', 'Max Lev') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('max_leverage'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('max_leverage'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('max_leverage'), $event, true)">?</button></th>
                  <th>{{ text('保险基金', 'Insurance') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('ins_target'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('ins_target'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('ins_target'), $event, true)">?</button></th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="m in markets" :key="m.pair">
                  <td class="mono">{{ m.base_code }}/ETH.DAI</td>
                  <td><span class="pill info" :title="m.status">{{ marketStatusLabel(m.status) }}</span></td>
                  <td>
                    <span :title="m.session_mode">{{ sessionModeLabel(m.session_mode) }}</span>
                    <span
                      v-if="m.halted_by_gov || (m.protection && m.protection !== 'ORACLE_PROTECT_NONE')"
                      class="pill danger ml-1"
                      :title="m.halted_by_gov ? 'GOV_HALT' : m.protection"
                    >
                      {{ m.halted_by_gov ? text('治理暂停', 'Governance Halt') : protectionLabel(m.protection) }}
                    </span>
                  </td>
                  <td class="mono">{{ m.max_leverage }}x</td>
                  <td class="mono">{{ fmt18(m.insurance_balance) }} DAI</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="muted">{{ text('暂无已注册永续市场。', 'No registered perpetual markets.') }}</p>
        </div>
      </div>

                                          
      <div v-else class="v11-pane" data-testid="governance-pane">
        <div v-if="govParams" class="gov-meta">
          <span>{{ text('治理高度', 'Height') }}: <b class="mono">#{{ govParams.height }}</b></span>
          <span>{{ text('投票窗口', 'Voting window') }}: <b class="mono">{{ govParams.voting_window_blocks }}</b> {{ text('块', 'blocks') }}</span>
          <span>{{ text('默认延迟', 'Default delay') }}: <b class="mono">{{ govParams.execution_delay_blocks }}</b> {{ text('块', 'blocks') }}</span>
        </div>

        <div v-if="proposals.length" class="prop-list">
          <article
            v-for="p in proposals"
            :key="p.proposal_id"
            class="prop-card prop-card-clickable"
            role="button"
            tabindex="0"
            aria-haspopup="dialog"
            data-testid="gov-proposal-card"
            @click="openProposalDetail(p)"
            @keydown.enter.prevent="openProposalDetail(p)"
            @keydown.space.prevent="openProposalDetail(p)"
          >
            <header class="prop-head">
              <div>
                <strong class="mono">#{{ p.proposal_id }}</strong>
                <span class="prop-title">{{ p.title }}</span>
              </div>
              <div class="prop-pills">
                <span :class="['pill', p.status === 'executed' ? 'ok' : (p.status === 'voting' || p.status === 'locked' ? 'info' : 'warn')]" :title="p.status">
                  {{ proposalStatusLabel(p.status) }}
                </span>
                <span v-if="p.exec_delay_blocks" :class="['pill', isHighRiskDelay(p) ? 'danger' : 'info']" data-testid="proposal-exec-delay">
                  {{ isHighRiskDelay(p) ? text('高危延迟', 'High-risk delay') : text('执行延迟', 'Exec delay') }}: {{ p.exec_delay_blocks }} {{ text('块', 'blocks') }}
                </span>
                <span class="prop-detail-hint">
                  {{ text('详情', 'Details') }}
                  <ChevronRight :size="13" aria-hidden="true" />
                </span>
              </div>
            </header>
            <p v-if="p.description" class="prop-desc">{{ p.description }}</p>
            <div class="prop-meta mono">
              <span>{{ text('提案人', 'Proposer') }}: <a :href="detailRouteHref('address', p.proposer, node)" @click.stop>{{ p.proposer.slice(0, 14) }}…</a></span>
              <span>{{ text('赞成', 'Yes') }} {{ p.yes_voter_count }} / {{ text('反对', 'No') }} {{ p.no_voter_count }}</span>
              <span>{{ text('截止', 'End') }} #{{ p.voting_end_height }}<template v-if="p.execute_height"> · {{ text('生效', 'Exec') }} #{{ p.execute_height }}</template></span>
            </div>

            <div v-if="p.changes?.length" class="prop-items">
              <span class="sc-label">{{ text('参数变更', 'Param changes') }}:</span>
              <span v-for="(ch, ci) in p.changes" :key="ci" class="mini-tag mono">{{ ch.key }} = {{ ch.value }}</span>
            </div>

            <div v-if="p.oracle_actions?.length" class="prop-items" data-testid="proposal-oracle-actions">
              <span class="sc-label">{{ text('市场 / 回购治理动作', 'Market / Buyback Actions') }} ({{ p.oracle_actions.length }}):</span>
              <span v-for="(act, ai) in p.oracle_actions" :key="ai" class="mini-tag oracle-tag mono" :title="oracleActionCode(act)">
                {{ oracleActionLabel(act) }} · {{ oracleActionTarget(act) }}
              </span>
            </div>
          </article>
        </div>
        <p v-else class="muted">{{ text('暂无链上治理提案。', 'No governance proposals found.') }}</p>
      </div>
    </div>

                                                                                                      
    <Teleport to="body">
      <div
        v-if="activePopoverFeed"
        ref="popoverEl"
        class="oracle-feed-popover"
        role="dialog"
        :aria-label="`${activePopoverFeed.feed_id} ${text('数据源与 WASM 详情', 'sources and WASM details')}`"
        data-testid="oracle-feed-popover"
        :style="{ left: `${popoverPos.left}px`, top: `${popoverPos.top}px` }"
        @mouseenter="clearHoverCloseTimer"
        @mouseleave="scheduleHoverClose"
      >
        <header class="pop-head">
          <div class="pop-title-group">
            <strong class="mono pop-feed-id">{{ activePopoverFeed.feed_id }}</strong>
            <span class="pop-pill info">{{ assetClassLabel(activePopoverFeed.asset_class) }}</span>
            <span class="pop-meta-txt mono">
              {{ text('数据源', 'Sources') }} {{ activePopoverFeed.source_count }}/{{ activePopoverFeed.min_sources }}
            </span>
          </div>
          <div class="pop-head-actions">
            <span v-if="popoverPinned" class="pop-pill pinned">
              <Pin :size="11" aria-hidden="true" />
              {{ text('已固定', 'Pinned') }}
            </span>
            <button
              type="button"
              class="pop-close-btn"
              :aria-label="text('关闭', 'Close')"
              @click="closePopover"
            >
              <X :size="14" aria-hidden="true" />
            </button>
          </div>
        </header>

                                              
        <section class="pop-section">
          <h5 class="pop-sec-title">{{ text('上游数据源', 'Upstream Sources') }} ({{ activePopoverFeed.sources?.length ?? 0 }})</h5>
          <div v-if="activePopoverFeed.sources?.length" class="pop-src-list">
            <article v-for="src in activePopoverFeed.sources" :key="src.source_id" class="pop-src-card">
              <div class="pop-src-head">
                <span class="mono pop-src-id">{{ src.source_id }} <small>v{{ src.version }}</small></span>
                <div class="pop-src-badges">
                  <span v-if="src.canonical_upstream_id" class="pop-pill neutral mono">{{ src.canonical_upstream_id }}</span>
                  <span v-if="src.is_aggregator" class="pop-pill warn">{{ text('聚合源', 'Aggregator') }}</span>
                  <span v-if="src.allow_relay" class="pop-pill info">{{ text('允许中继', 'Relay') }}</span>
                  <span v-if="!src.enabled" class="pop-pill danger">{{ text('已停用', 'Disabled') }}</span>
                </div>
              </div>

              <div v-if="src.is_aggregator && src.underlying_upstreams?.length" class="pop-kv-row">
                <span class="pop-k">{{ text('底层上游', 'Underlying') }}:</span>
                <span class="mono pop-v">{{ src.underlying_upstreams.join(', ') }}</span>
              </div>

              <div v-if="src.endpoints?.length" class="pop-ep-list">
                <div v-for="(ep, ei) in src.endpoints" :key="`${src.source_id}-ep-${ei}`" class="pop-ep-row">
                  <span class="pop-region mono">[{{ ep.region_tag || 'default' }}]</span>
                  <a
                    v-if="safeOracleHttpsUrl(ep.url_template)"
                    :href="safeOracleHttpsUrl(ep.url_template)!"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="pop-url mono"
                  >
                    {{ ep.url_template }}
                    <ExternalLink :size="11" aria-hidden="true" />
                  </a>
                  <code v-else class="pop-url-code mono">{{ ep.url_template }}</code>
                </div>
              </div>

              <div v-if="src.allowed_hosts?.length" class="pop-kv-row">
                <span class="pop-k">{{ text('白名单域名', 'Allowed hosts') }}:</span>
                <span class="mono pop-v">{{ src.allowed_hosts.join(', ') }}</span>
              </div>

              <div v-if="splitParseSpec(src.parse_spec).length" class="pop-chip-row">
                <span class="pop-k">{{ text('解析规则', 'Parse spec') }}:</span>
                <span v-for="(kv, ki) in splitParseSpec(src.parse_spec)" :key="ki" class="pop-chip mono">
                  {{ kv.key }}<template v-if="kv.value">={{ kv.value }}</template>
                </span>
              </div>

              <div v-if="src.module_id" class="pop-kv-row">
                <span class="pop-k">{{ text('解析模块', 'WASM module') }}:</span>
                <button
                  type="button"
                  class="pop-mod-link mono"
                  :class="{ active: selectedModuleId === src.module_id }"
                  @click="selectModule(src.module_id)"
                >{{ src.module_id }}</button>
              </div>
            </article>
          </div>
          <p v-else class="pop-empty">
            {{ text('当前节点未返回该价格源的上游数据源明细。', 'This node did not return upstream source details for this feed.') }}
          </p>
        </section>

                                               
        <section v-if="activeFeedModuleIds.length" class="pop-section">
          <div class="pop-sec-head">
            <h5 class="pop-sec-title">{{ text('链上 WASM 解析模块', 'On-Chain WASM Parser Module') }}</h5>
            <div v-if="activeFeedModuleIds.length > 1" class="pop-mod-tabs">
              <button
                v-for="mid in activeFeedModuleIds"
                :key="mid"
                type="button"
                class="pop-mod-tab mono"
                :class="{ active: selectedModuleId === mid }"
                @click="selectModule(mid)"
              >{{ mid }}</button>
            </div>
          </div>

          <div v-if="activeModuleMeta" class="pop-wasm-meta">
            <div class="pop-wasm-stats mono">
              <strong>{{ activeModuleMeta.module_id }}</strong>
              <span>v{{ activeModuleMeta.version }}</span>
              <span>ABI v{{ activeModuleMeta.abi_version }}</span>
              <span>{{ activeModuleMeta.size_bytes }} B</span>
              <span v-if="!activeModuleMeta.enabled" class="pop-pill danger">{{ text('已停用', 'Disabled') }}</span>
            </div>
            <div class="pop-sha-row">
              <span class="pop-k">SHA-256:</span>
              <code class="mono pop-sha">{{ activeModuleMeta.sha256 }}</code>
              <button
                type="button"
                class="pop-mini-btn"
                @click="copyText(`sha:${activeModuleMeta.module_id}`, activeModuleMeta.sha256)"
              >
                <Check v-if="copiedKey === `sha:${activeModuleMeta.module_id}`" :size="12" aria-hidden="true" />
                <Copy v-else :size="12" aria-hidden="true" />
                {{ copiedKey === `sha:${activeModuleMeta.module_id}` ? text('已复制', 'Copied') : text('复制', 'Copy') }}
              </button>
              <button
                v-if="activeModuleBytes.length"
                type="button"
                class="pop-mini-btn"
                @click="downloadActiveWasm"
              >
                <Download :size="12" aria-hidden="true" />
                {{ text('下载 .wasm', 'Download .wasm') }}
              </button>
            </div>
          </div>

          <p v-if="activeModuleState?.loading" class="pop-empty">
            {{ text('正在加载链上 WASM 字节码…', 'Loading on-chain WASM bytecode…') }}
          </p>
          <div v-else-if="activeModuleState?.error" class="pop-err-row">
            <span>{{ activeModuleState.error }}</span>
            <button type="button" class="pop-mini-btn" @click="ensureModuleLoaded(selectedModuleId, true)">
              {{ text('重试', 'Retry') }}
            </button>
          </div>
          <template v-else-if="activeWasmInfo">
            <div class="pop-wasm-inspect">
              <span :class="['pop-pill', activeWasmInfo.valid && activeWasmInfo.importCount === 0 ? 'ok' : 'warn']">
                {{ activeWasmInfo.importCount === 0
                  ? text('0 imports · 无网络纯计算', '0 imports · Pure / No network')
                  : `${activeWasmInfo.importCount} imports` }}
              </span>
              <span v-if="!activeWasmInfo.valid" class="pop-pill danger">{{ text('非标准 WASM 头', 'Invalid WASM header') }}</span>
              <span v-else class="pop-pill neutral mono">WASM v{{ activeWasmInfo.version }}</span>
            </div>

            <div v-if="activeWasmInfo.exports.length" class="pop-chip-row">
              <span class="pop-k">{{ text('导出符号', 'Exports') }}:</span>
              <span v-for="exp in activeWasmInfo.exports" :key="exp" class="pop-chip mono">{{ exp }}</span>
            </div>

            <div v-if="activeWasmInfo.sections.length" class="pop-chip-row">
              <span class="pop-k">Sections:</span>
              <span v-for="(sec, si) in activeWasmInfo.sections" :key="si" class="pop-chip mono">
                {{ sec.name }} ({{ sec.size }}B)
              </span>
            </div>

            <div v-if="activeHexPreview.text" class="pop-hex-box">
              <div class="pop-hex-bar">
                <span class="pop-k">
                  {{ text('字节码 Hex 预览', 'Bytecode Hex Preview') }}
                  ({{ expandedHex ? activeModuleBytes.length : Math.min(512, activeModuleBytes.length) }} / {{ activeModuleBytes.length }} B)
                </span>
                <div class="pop-hex-actions">
                  <button
                    type="button"
                    class="pop-mini-btn"
                    @click="copyText(`hex:${selectedModuleId}`, activeHexPreview.text)"
                  >
                    <Check v-if="copiedKey === `hex:${selectedModuleId}`" :size="12" aria-hidden="true" />
                    <Copy v-else :size="12" aria-hidden="true" />
                    {{ copiedKey === `hex:${selectedModuleId}` ? text('已复制', 'Copied') : text('复制 Hex', 'Copy Hex') }}
                  </button>
                  <button
                    v-if="activeModuleBytes.length > 512"
                    type="button"
                    class="pop-mini-btn"
                    @click="expandedHex = !expandedHex"
                  >
                    {{ expandedHex ? text('收起', 'Collapse') : text('展开全部', 'Expand all') }}
                  </button>
                </div>
              </div>
              <pre class="pop-hex-pre mono">{{ activeHexPreview.text }}</pre>
            </div>
          </template>
        </section>
      </div>
    </Teleport>

                                           
    <Teleport to="body">
      <div
        v-if="selectedProposal"
        class="gov-modal-backdrop"
        data-testid="gov-proposal-modal"
        @click.self="closeProposalDetail"
      >
        <div
          class="gov-modal"
          role="dialog"
          aria-modal="true"
          :aria-label="`#${selectedProposal.proposal_id} ${selectedProposal.title}`"
        >
          <header class="gm-head">
            <div class="gm-title-wrap">
              <div class="gm-title-row">
                <strong class="mono gm-id">#{{ selectedProposal.proposal_id }}</strong>
                <h3 class="gm-title">{{ selectedProposal.title }}</h3>
              </div>
              <div class="gm-pills">
                <span :class="['pop-pill', selectedProposal.status === 'executed' ? 'ok' : (selectedProposal.status === 'voting' || selectedProposal.status === 'locked' ? 'info' : 'warn')]">
                  {{ proposalStatusLabel(selectedProposal.status) }}
                </span>
                <span v-if="selectedProposal.exec_delay_blocks" :class="['pop-pill', isHighRiskDelay(selectedProposal) ? 'danger' : 'info']">
                  {{ isHighRiskDelay(selectedProposal) ? text('高危延迟', 'High-risk delay') : text('执行延迟', 'Exec delay') }}: {{ selectedProposal.exec_delay_blocks }} {{ text('块', 'blocks') }}
                  <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('exec_delay'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('exec_delay'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('exec_delay'), $event, true)">?</button>
                </span>
              </div>
            </div>
            <button type="button" class="pop-close-btn" :aria-label="text('关闭', 'Close')" data-testid="gov-modal-close" @click="closeProposalDetail">
              <X :size="15" aria-hidden="true" />
            </button>
          </header>

          <div class="gm-body">
                                                                                                                        
            <section v-if="detailContext.hasSubject" class="gm-subject-card" data-testid="gov-detail-subject">
              <div class="gm-subject-top">
                <div class="gm-subject-badges">
                  <span v-if="detailContext.assetClassText" :class="['pop-pill', assetClassTone(detailContext.assetClassCode)]" data-testid="gov-detail-asset-class">
                    {{ detailContext.assetClassText }}
                  </span>
                  <span v-for="code in detailContext.actionLabels" :key="code" class="pop-pill neutral mono" :title="code">
                    {{ oracleActionCodeLabel(code) }}
                    <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(actionTip(code), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(actionTip(code), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(actionTip(code), $event, true)">?</button>
                  </span>
                  <span v-if="detailContext.is24x7 === false" class="pop-pill warn">
                    {{ text('非 7×24 交易时段', 'Scheduled Session') }}
                    <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('scheduled_session'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('scheduled_session'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('scheduled_session'), $event, true)">?</button>
                  </span>
                  <span v-if="detailContext.haltedByGov" class="pop-pill danger">{{ text('治理暂停', 'Gov Halted') }}</span>
                </div>
                <div v-if="detailContext.priceWad && detailContext.priceWad !== '0'" class="gm-subject-price mono">
                  ${{ fmt18(detailContext.priceWad) }}
                </div>
              </div>
              <div class="gm-subject-main">
                <strong v-if="detailContext.displayPair" class="gm-subject-pair mono" data-testid="gov-detail-pair">{{ detailContext.displayPair }}</strong>
                <span v-if="detailContext.feedId" class="gm-subject-feed mono">{{ detailContext.feedId }}</span>
                <span v-if="detailContext.statusText" class="pop-pill info">
                  {{ detailContext.statusText }}
                  <button type="button" class="tip-q" data-testid="tip-btn-status" aria-label="?" @mouseenter="openTip(statusTip(detailContext.statusCode, detailContext.statusText, detailContext.statusFromLive), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(statusTip(detailContext.statusCode, detailContext.statusText, detailContext.statusFromLive), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(statusTip(detailContext.statusCode, detailContext.statusText, detailContext.statusFromLive), $event, true)">?</button>
                </span>
              </div>
              <div class="gm-subject-stats mono">
                <span v-if="detailContext.maxLeverage">{{ text('杠杆', 'Max Lev') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('max_leverage'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('max_leverage'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('max_leverage'), $event, true)">?</button>: <b>{{ detailContext.maxLeverage }}x</b></span>
                <span v-if="detailContext.mmRateBps">{{ text('维保', 'MM') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('mm_rate'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('mm_rate'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('mm_rate'), $event, true)">?</button>: <b>{{ detailContext.mmRateBps }} bps</b></span>
                <span v-if="detailContext.hasMarket">{{ text('OI 上限', 'OI Cap') }} <button type="button" class="tip-q" data-testid="tip-btn-oi-cap" aria-label="?" @mouseenter="openTip(conceptTip('oi_cap'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('oi_cap'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('oi_cap'), $event, true)">?</button>: <b>{{ formatOiCap(detailContext.oiCap) }}</b></span>
                <span v-if="detailContext.sources.length || detailContext.minSources">
                  {{ text('数据源', 'Sources') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('sources_ratio'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('sources_ratio'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('sources_ratio'), $event, true)">?</button>: <b>{{ detailContext.sourceCount }}<template v-if="detailContext.minSources">/{{ detailContext.minSources }}</template></b>
                </span>
                <span v-if="detailContext.moduleIds.length">{{ text('WASM 模块', 'WASM') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('wasm_module'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('wasm_module'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('wasm_module'), $event, true)">?</button>: <b>{{ detailContext.moduleIds.join(', ') }}</b></span>
              </div>
            </section>

            <p v-if="selectedProposal.description" class="gm-desc">{{ selectedProposal.description }}</p>
            <p v-if="selectedProposal.status_reason" class="gm-reason mono">{{ text('状态说明', 'Reason') }}: {{ selectedProposal.status_reason }}</p>

                                                                               
            <section v-if="detailContext.hasSubject" class="gm-section gm-fold" data-testid="gov-detail-sources">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.sources)"
                data-testid="gov-fold-sources"
                @click="toggleDetailSection('sources')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.sources }" aria-hidden="true" />
                  {{ text('上游数据源与 URL', 'Upstream Data Sources & URLs') }} ({{ detailContext.sources.length }})
                </span>
                <span v-if="oracleCtxLoading" class="gm-k">{{ text('正在补齐链上 Feed…', 'Loading live feed…') }}</span>
                <span v-else-if="detailContext.proposalHasSources && detailContext.liveFeedHasSources" class="gm-k">
                  {{ text('已合并提案携带与链上 Feed', 'Merged proposal & live feed') }}
                </span>
                <span v-else-if="detailContext.liveFeedHasSources" class="gm-k">
                  {{ text('来自当前链上 Feed', 'From live feed') }}
                </span>
              </button>
              <div v-show="detailOpenSections.sources" class="gm-fold-body">
              <div v-if="detailContext.sources.length" class="gm-src-list">
                <article
                  v-for="src in detailContext.sources"
                  :key="src.source_id"
                  class="gm-src-card"
                  :class="{ 'is-proposal': src.origin === 'proposal' }"
                >
                  <div class="gm-src-head">
                    <span class="gm-src-id mono">
                      {{ src.source_id }} <small>v{{ src.version }}</small>
                    </span>
                    <div class="gm-src-badges">
                      <span :class="['pop-pill', src.origin === 'proposal' ? 'ok' : 'neutral']">
                        {{ src.origin === 'proposal' ? text('提案携带', 'From Proposal') : text('当前链上 Feed', 'Live Feed') }}
                      </span>
                      <span v-if="src.canonical_upstream_id" class="pop-pill info mono">{{ src.canonical_upstream_id }}</span>
                      <span :class="['pop-pill', src.enabled ? 'ok' : 'danger']">{{ src.enabled ? 'ON' : 'OFF' }}</span>
                      <span class="pop-pill neutral">{{ src.allow_relay ? 'Relay' : 'Direct' }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('relay_mode'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('relay_mode'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('relay_mode'), $event, true)">?</button></span>
                    </div>
                  </div>
                  <div v-if="src.endpoints.length" class="pop-ep-list">
                    <div v-for="(ep, ei) in src.endpoints" :key="ei" class="pop-ep-row">
                      <span class="pop-region mono">[{{ ep.region_tag || 'default' }}]</span>
                      <a v-if="safeOracleHttpsUrl(ep.url_template)" :href="safeOracleHttpsUrl(ep.url_template)!" target="_blank" rel="noopener noreferrer" class="pop-url mono">
                        {{ ep.url_template }} <ExternalLink :size="11" aria-hidden="true" />
                      </a>
                      <code v-else class="pop-url-code mono">{{ ep.url_template }}</code>
                    </div>
                  </div>
                  <div v-if="src.allowed_hosts.length" class="pop-kv-row">
                    <span class="pop-k">{{ text('白名单域名', 'Allowed hosts') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('allowed_hosts'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('allowed_hosts'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('allowed_hosts'), $event, true)">?</button>:</span>
                    <span class="mono pop-v">{{ src.allowed_hosts.join(', ') }}</span>
                  </div>
                  <div v-if="decodeSourceSpec(src.parse_spec).length" class="pop-chip-row">
                    <span class="pop-k">{{ text('解析规则', 'Parse spec') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('parse_spec'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('parse_spec'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('parse_spec'), $event, true)">?</button>:</span>
                    <span v-for="(kv, ki) in decodeSourceSpec(src.parse_spec)" :key="ki" class="pop-chip mono">
                      {{ kv.key }}<template v-if="kv.value">={{ kv.value }}</template>
                    </span>
                  </div>
                  <div v-if="src.module_id" class="pop-kv-row">
                    <span class="pop-k">{{ text('解析模块', 'WASM module') }}:</span>
                    <button
                      type="button"
                      class="pop-mod-link mono"
                      :class="{ active: detailSelectedModuleId === src.module_id }"
                      @click="selectDetailModule(src.module_id)"
                    >{{ src.module_id }}</button>
                  </div>
                </article>
              </div>
              <p v-else class="pop-empty">
                {{ oracleCtxLoading ? text('正在加载上游数据源…', 'Loading upstream sources…') : text('暂无关联上游数据源 URL。', 'No upstream source URLs found.') }}
              </p>
              </div>
            </section>

                                                                                       
            <section v-if="detailContext.moduleIds.length" class="gm-section gm-fold" data-testid="gov-detail-wasm">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.wasm)"
                data-testid="gov-fold-wasm"
                @click="toggleDetailSection('wasm')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.wasm }" aria-hidden="true" />
                  {{ text('链上 WASM 解析模块', 'On-Chain WASM Parser Module') }} ({{ detailContext.moduleIds.length }})
                </span>
                <span class="gm-k mono">{{ detailSelectedModuleId || detailContext.moduleIds[0] }}</span>
              </button>
              <div v-show="detailOpenSections.wasm" class="gm-fold-body">
              <div v-if="detailContext.moduleIds.length > 1" class="pop-mod-tabs">
                <button
                  v-for="mid in detailContext.moduleIds"
                  :key="mid"
                  type="button"
                  class="pop-mod-tab mono"
                  :class="{ active: detailSelectedModuleId === mid }"
                  @click="selectDetailModule(mid)"
                >{{ mid }}</button>
              </div>

              <div v-if="detailModuleMeta" class="pop-wasm-meta">
                <div class="pop-wasm-stats mono">
                  <strong>{{ detailModuleMeta.module_id }}</strong>
                  <span>v{{ detailModuleMeta.version }}</span>
                  <span>ABI v{{ detailModuleMeta.abi_version }}</span>
                  <span v-if="detailModuleMeta.size_bytes">{{ detailModuleMeta.size_bytes }} B</span>
                  <span v-if="!detailModuleMeta.enabled" class="pop-pill danger">{{ text('已停用', 'Disabled') }}</span>
                </div>
                <div v-if="detailModuleMeta.sha256" class="pop-sha-row">
                  <span class="pop-k">SHA-256:</span>
                  <code class="mono pop-sha">{{ detailModuleMeta.sha256 }}</code>
                  <button
                    type="button"
                    class="pop-mini-btn"
                    @click="copyText(`gm-sha:${detailModuleMeta.module_id}`, detailModuleMeta.sha256)"
                  >
                    <Check v-if="copiedKey === `gm-sha:${detailModuleMeta.module_id}`" :size="12" aria-hidden="true" />
                    <Copy v-else :size="12" aria-hidden="true" />
                    {{ copiedKey === `gm-sha:${detailModuleMeta.module_id}` ? text('已复制', 'Copied') : text('复制', 'Copy') }}
                  </button>
                  <button
                    v-if="detailModuleBytes.length"
                    type="button"
                    class="pop-mini-btn"
                    data-testid="gov-wasm-download"
                    @click="downloadWasm(detailModuleMeta, detailModuleBytes)"
                  >
                    <Download :size="12" aria-hidden="true" />
                    {{ text('下载 .wasm', 'Download .wasm') }}
                  </button>
                </div>
              </div>

              <p v-if="detailModuleState?.loading" class="pop-empty">
                {{ text('正在加载链上 WASM 字节码…', 'Loading on-chain WASM bytecode…') }}
              </p>
              <div v-else-if="detailModuleState?.error" class="pop-err-row">
                <span>{{ detailModuleState.error }}</span>
                <button type="button" class="pop-mini-btn" @click="ensureModuleLoaded(detailSelectedModuleId, true)">
                  {{ text('重试', 'Retry') }}
                </button>
              </div>
              <template v-else-if="detailWasmInfo">
                <div class="pop-wasm-inspect">
                  <span :class="['pop-pill', detailWasmInfo.valid && detailWasmInfo.importCount === 0 ? 'ok' : 'warn']">
                    {{ detailWasmInfo.importCount === 0
                      ? text('0 imports · 无网络纯计算', '0 imports · Pure / No network')
                      : `${detailWasmInfo.importCount} imports` }}
                    <button v-if="detailWasmInfo.importCount === 0" type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('wasm_pure'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('wasm_pure'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('wasm_pure'), $event, true)">?</button>
                  </span>
                  <span v-if="!detailWasmInfo.valid" class="pop-pill danger">{{ text('非标准 WASM 头', 'Invalid WASM header') }}</span>
                  <span v-else class="pop-pill neutral mono">WASM v{{ detailWasmInfo.version }}</span>
                </div>
                <div v-if="detailWasmInfo.exports.length" class="pop-chip-row">
                  <span class="pop-k">{{ text('导出符号', 'Exports') }}:</span>
                  <span v-for="exp in detailWasmInfo.exports" :key="exp" class="pop-chip mono">{{ exp }}</span>
                </div>
                <div v-if="detailWasmInfo.sections.length" class="pop-chip-row">
                  <span class="pop-k">Sections:</span>
                  <span v-for="(sec, si) in detailWasmInfo.sections" :key="si" class="pop-chip mono">
                    {{ sec.name }} ({{ sec.size }}B)
                  </span>
                </div>
                <div v-if="detailHexPreview.text" class="pop-hex-box">
                  <div class="pop-hex-bar">
                    <span class="pop-k">
                      {{ text('字节码 Hex 预览', 'Bytecode Hex Preview') }}
                      ({{ detailExpandedHex ? detailModuleBytes.length : Math.min(512, detailModuleBytes.length) }} / {{ detailModuleBytes.length }} B)
                    </span>
                    <div class="pop-hex-actions">
                      <button
                        type="button"
                        class="pop-mini-btn"
                        @click="copyText(`gm-hex:${detailSelectedModuleId}`, detailHexPreview.text)"
                      >
                        <Check v-if="copiedKey === `gm-hex:${detailSelectedModuleId}`" :size="12" aria-hidden="true" />
                        <Copy v-else :size="12" aria-hidden="true" />
                        {{ copiedKey === `gm-hex:${detailSelectedModuleId}` ? text('已复制', 'Copied') : text('复制 Hex', 'Copy Hex') }}
                      </button>
                      <button
                        v-if="detailModuleBytes.length > 512"
                        type="button"
                        class="pop-mini-btn"
                        @click="detailExpandedHex = !detailExpandedHex"
                      >
                        {{ detailExpandedHex ? text('收起', 'Collapse') : text('展开全部', 'Expand all') }}
                      </button>
                    </div>
                  </div>
                  <pre class="pop-hex-pre mono">{{ detailHexPreview.text }}</pre>
                </div>
              </template>
              </div>
            </section>

                                                                                          
            <section v-if="selectedProposal.oracle_actions?.length" class="gm-section gm-fold" data-testid="gov-detail-actions">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.actions)"
                data-testid="gov-fold-actions"
                @click="toggleDetailSection('actions')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.actions }" aria-hidden="true" />
                  {{ text('治理动作明细', 'Governance Actions') }} ({{ selectedProposal.oracle_actions.length }})
                </span>
              </button>
              <div v-show="detailOpenSections.actions" class="gm-fold-body gm-act-list">
                <article v-for="(act, ai) in selectedProposal.oracle_actions" :key="ai" class="gm-act-card">
                  <div class="gm-act-head">
                    <span class="pop-pill info mono" :title="oracleActionCode(act)">#{{ ai + 1 }} {{ oracleActionLabel(act) }}</span>
                    <span class="mono gm-act-target">{{ oracleActionTarget(act) }}</span>
                  </div>

                                 
                  <div v-if="act.source" class="gm-act-fields">
                    <div class="gm-kv-grid">
                      <div class="gm-kv"><span class="gm-k">source_id</span><span class="gm-v mono">{{ act.source.source_id }} v{{ act.source.version ?? 1 }}</span></div>
                      <div class="gm-kv"><span class="gm-k">upstream</span><span class="gm-v mono">{{ act.source.canonical_upstream_id || '—' }}</span></div>
                      <div class="gm-kv"><span class="gm-k">module_id</span><span class="gm-v mono">{{ act.source.module_id || '—' }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('状态 / 中继', 'Enabled / Relay') }}</span><span class="gm-v mono">{{ act.source.enabled ? 'ON' : 'OFF' }} · {{ act.source.allow_relay ? 'Relay' : 'Direct' }}</span></div>
                    </div>
                  </div>

                               
                  <div v-else-if="act.feed" class="gm-act-fields">
                    <div class="gm-kv-grid">
                      <div class="gm-kv"><span class="gm-k">feed_id</span><span class="gm-v mono">{{ act.feed.feed_id }} v{{ act.feed.version ?? 1 }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('类别 / 币对', 'Class / Pair') }}</span><span class="gm-v mono">{{ assetClassText(act.feed.asset_class) }} · {{ act.feed.base_symbol }}/{{ act.feed.quote_symbol }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('最小源 / 离散阈值', 'Min Src / Spread') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('spread_dev'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('spread_dev'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('spread_dev'), $event, true)">?</button></span><span class="gm-v mono">{{ act.feed.min_sources ?? 0 }} / {{ act.feed.max_source_spread_bps ?? 0 }} bps</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('偏离 / 跳变阈值', 'Dev / Jump') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('jump_guard'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('jump_guard'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('jump_guard'), $event, true)">?</button></span><span class="gm-v mono">{{ act.feed.max_validator_dev_bps ?? 0 }} / {{ act.feed.max_jump_bps ?? 0 }} bps ({{ act.feed.jump_confirm_rounds ?? 0 }}r)</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('源超时 / 过期块数', 'Age / Stale') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('source_age'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('source_age'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('source_age'), $event, true)">?</button></span><span class="gm-v mono">{{ act.feed.max_source_age_sec ?? 0 }}s / {{ act.feed.max_stale_blocks ?? 0 }} blk</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('启用状态', 'Enabled') }}</span><span class="gm-v mono">{{ act.feed.enabled ? 'ON' : 'OFF' }}</span></div>
                    </div>
                    <div v-if="act.feed.source_ids?.length" class="pop-chip-row">
                      <span class="pop-k">{{ text('源列表', 'Sources') }} ({{ act.feed.source_ids.length }}):</span>
                      <span v-for="sid in act.feed.source_ids" :key="sid" class="pop-chip mono">{{ sid }}</span>
                    </div>
                  </div>

                                 
                  <div v-else-if="act.market" class="gm-act-fields">
                    <div class="gm-kv-grid">
                      <div class="gm-kv"><span class="gm-k">{{ text('市场', 'Pair') }}</span><span class="gm-v mono">{{ act.market.base_code || act.market.pair }}</span></div>
                      <div class="gm-kv"><span class="gm-k">feed_id</span><span class="gm-v mono">{{ act.market.feed_id || '—' }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('状态', 'Status') }}</span><span class="gm-v mono">{{ marketStatusText(act.market.status) }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('最大杠杆 / 维保率', 'Max Lev / MM') }}</span><span class="gm-v mono">{{ act.market.max_leverage ?? '—' }}x / {{ act.market.mm_rate_bps ?? '—' }} bps</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('OI 上限', 'OI Cap') }}</span><span class="gm-v mono">{{ formatOiCap(act.market.oi_cap) }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('保险下限 / 占比', 'Ins Floor / BPS') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('ins_target'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('ins_target'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('ins_target'), $event, true)">?</button></span><span class="gm-v mono">{{ act.market.insurance_floor ? `${fmt18(act.market.insurance_floor)} DAI` : '—' }} / {{ act.market.insurance_oi_bps ?? 0 }} bps</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('治理熔断 / 时段', 'Halt / Schedule') }}</span><span class="gm-v mono">{{ act.market.halted_by_gov ? 'HALTED' : 'NORMAL' }} · {{ act.market.schedule?.is_24x7 === false ? text('非 7×24', 'Scheduled') : '7×24' }}</span></div>
                      <div class="gm-kv"><span class="gm-k">{{ text('合约系数', 'Multiplier') }} <button type="button" class="tip-q" aria-label="?" @mouseenter="openTip(conceptTip('multiplier'), $event, false)" @mouseleave="scheduleTipClose" @focus="openTip(conceptTip('multiplier'), $event, false)" @blur="scheduleTipClose" @click.stop="openTip(conceptTip('multiplier'), $event, true)">?</button></span><span class="gm-v mono">{{ act.market.contract_multiplier_num || '1' }}/{{ act.market.contract_multiplier_den || '1' }}</span></div>
                    </div>
                  </div>

                                 
                  <div v-else-if="act.module" class="gm-act-fields gm-kv-grid">
                    <div class="gm-kv"><span class="gm-k">module_id</span><span class="gm-v mono">{{ act.module.module_id }} v{{ act.module.version ?? 1 }}</span></div>
                    <div class="gm-kv"><span class="gm-k">ABI / {{ text('启用', 'Enabled') }}</span><span class="gm-v mono">v{{ act.module.abi_version ?? 1 }} · {{ act.module.enabled ? 'ON' : 'OFF' }}</span></div>
                    <div v-if="act.module.sha256" class="gm-kv gm-kv-full"><span class="gm-k">SHA-256</span><span class="gm-v mono">{{ act.module.sha256 }}</span></div>
                  </div>

                                          
                  <div v-else-if="act.corporate_split" class="gm-act-fields gm-kv-grid">
                    <div class="gm-kv"><span class="gm-k">{{ text('拆合股比例', 'Ratio') }}</span><span class="gm-v mono">{{ act.corporate_split.numerator }} : {{ act.corporate_split.denominator }}</span></div>
                    <div class="gm-kv"><span class="gm-k">{{ text('生效高度', 'Effective Height') }}</span><span class="gm-v mono">{{ act.corporate_split.effective_height ? `#${act.corporate_split.effective_height}` : text('立即', 'Immediate') }}</span></div>
                  </div>

                                                      
                  <div v-else-if="act.target_pair" class="gm-act-fields gm-kv-grid">
                    <div class="gm-kv"><span class="gm-k">{{ text('目标市场', 'Target Pair') }}</span><span class="gm-v mono">{{ act.target_pair }}</span></div>
                    <div class="gm-kv">
                      <span class="gm-k">{{ oracleActionCode(act) === 'EMERGENCY_HALT' ? 'halt_flag' : text('目标高度', 'Target Height') }}</span>
                      <span class="gm-v mono">{{ oracleActionCode(act) === 'EMERGENCY_HALT' ? String(Boolean(act.halt_flag)) : (act.target_height ? `#${act.target_height}` : text('立即', 'Immediate')) }}</span>
                    </div>
                  </div>

                                               
                  <div v-else-if="act.global_cfg" class="gm-act-fields gm-kv-grid">
                    <div class="gm-kv"><span class="gm-k">round_interval_blocks</span><span class="gm-v mono">{{ act.global_cfg.round_interval_blocks }}</span></div>
                    <div class="gm-kv"><span class="gm-k">quorum_bps</span><span class="gm-v mono">{{ act.global_cfg.quorum_bps }}</span></div>
                  </div>
                  <div v-else-if="act.buyback_cfg" class="gm-act-fields gm-kv-grid">
                    <div class="gm-kv"><span class="gm-k">enabled / interval</span><span class="gm-v mono">{{ act.buyback_cfg.enabled ? 'ON' : 'OFF' }} / {{ act.buyback_cfg.interval_blocks }}</span></div>
                    <div class="gm-kv"><span class="gm-k">slippage_bps / makers</span><span class="gm-v mono">{{ act.buyback_cfg.max_slippage_bps }} / {{ act.buyback_cfg.max_makers_per_exec }}</span></div>
                    <div class="gm-kv"><span class="gm-k">min / max quote</span><span class="gm-v mono">{{ fmt18(act.buyback_cfg.min_quote_per_exec) }} / {{ fmt18(act.buyback_cfg.max_quote_per_exec) }} DAI</span></div>
                  </div>
                </article>
              </div>
            </section>

            <section v-if="selectedProposal.changes?.length" class="gm-section gm-fold" data-testid="gov-detail-changes">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.changes)"
                data-testid="gov-fold-changes"
                @click="toggleDetailSection('changes')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.changes }" aria-hidden="true" />
                  {{ text('参数变更', 'Parameter Changes') }} ({{ selectedProposal.changes.length }})
                </span>
              </button>
              <div v-show="detailOpenSections.changes" class="gm-fold-body">
              <div class="gm-tbl-wrap">
                <table class="gm-table">
                  <thead><tr><th>{{ text('参数键', 'Key') }}</th><th>{{ text('目标值', 'Value') }}</th></tr></thead>
                  <tbody>
                    <tr v-for="(ch, ci) in selectedProposal.changes" :key="ci">
                      <td class="mono">{{ ch.key }}</td>
                      <td class="mono">{{ ch.value }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
              </div>
            </section>

                                                                                                      
            <section class="gm-section gm-fold" data-testid="gov-detail-overview">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.overview)"
                data-testid="gov-fold-overview"
                @click="toggleDetailSection('overview')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.overview }" aria-hidden="true" />
                  {{ text('提案概况与时间线', 'Overview & Timeline') }}
                </span>
                <span class="gm-k mono">#{{ selectedProposal.create_height }} → {{ selectedProposal.finalized_height ? `#${selectedProposal.finalized_height}` : `#${selectedProposal.voting_end_height}` }}</span>
              </button>
              <div v-show="detailOpenSections.overview" class="gm-fold-body">
              <div class="gm-kv-grid">
                <div class="gm-kv gm-kv-full">
                  <span class="gm-k">{{ text('提案人', 'Proposer') }}</span>
                  <div class="gm-v-row">
                    <a class="gm-link mono" :href="detailRouteHref('address', selectedProposal.proposer, node)">{{ selectedProposal.proposer }}</a>
                    <button type="button" class="pop-mini-btn" @click="copyText(`prop:${selectedProposal.proposal_id}`, selectedProposal.proposer)">
                      <Check v-if="copiedKey === `prop:${selectedProposal.proposal_id}`" :size="11" aria-hidden="true" />
                      <Copy v-else :size="11" aria-hidden="true" />
                      {{ copiedKey === `prop:${selectedProposal.proposal_id}` ? text('已复制', 'Copied') : text('复制', 'Copy') }}
                    </button>
                  </div>
                </div>
                <div class="gm-kv"><span class="gm-k">{{ text('创建高度', 'Created') }}</span><span class="gm-v mono">#{{ selectedProposal.create_height }}</span></div>
                <div class="gm-kv"><span class="gm-k">{{ text('投票截止', 'Voting End') }}</span><span class="gm-v mono">#{{ selectedProposal.voting_end_height }}</span></div>
                <div class="gm-kv"><span class="gm-k">{{ text('锁定高度', 'Locked') }}</span><span class="gm-v mono">{{ selectedProposal.lock_height ? `#${selectedProposal.lock_height}` : '—' }}</span></div>
                <div class="gm-kv"><span class="gm-k">{{ text('计划生效', 'Execute') }}</span><span class="gm-v mono">{{ selectedProposal.execute_height ? `#${selectedProposal.execute_height}` : '—' }}</span></div>
                <div class="gm-kv"><span class="gm-k">{{ text('终态高度', 'Finalized') }}</span><span class="gm-v mono">{{ selectedProposal.finalized_height ? `#${selectedProposal.finalized_height}` : '—' }}</span></div>
                <div class="gm-kv"><span class="gm-k">{{ text('快照验证者', 'Snapshot Voters') }}</span><span class="gm-v mono">{{ selectedProposal.snapshot_voter_count }}</span></div>
              </div>
              </div>
            </section>

            <section class="gm-section gm-fold" data-testid="gov-detail-tally">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.tally)"
                data-testid="gov-fold-tally"
                @click="toggleDetailSection('tally')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.tally }" aria-hidden="true" />
                  {{ text('质押票权汇总', 'Stake Tally') }}
                </span>
                <span class="gm-yes mono">{{ text('赞成', 'Yes') }} {{ stakePct(selectedProposal.yes_stake, selectedProposal.total_matured_stake) }}%</span>
              </button>
              <div v-show="detailOpenSections.tally" class="gm-fold-body">
              <div class="gm-tally-bar" aria-hidden="true">
                <div class="gm-bar-yes" :style="{ width: `${stakePct(selectedProposal.yes_stake, selectedProposal.total_matured_stake)}%` }"></div>
                <div class="gm-bar-no" :style="{ width: `${stakePct(selectedProposal.no_stake, selectedProposal.total_matured_stake)}%` }"></div>
              </div>
              <div class="gm-tally-meta mono">
                <span class="gm-yes">{{ text('赞成', 'Yes') }}: {{ fmt8(selectedProposal.yes_stake) }} FB ({{ stakePct(selectedProposal.yes_stake, selectedProposal.total_matured_stake) }}% · {{ selectedProposal.yes_voter_count }} {{ text('票', 'votes') }})</span>
                <span class="gm-no">{{ text('反对', 'No') }}: {{ fmt8(selectedProposal.no_stake) }} FB ({{ stakePct(selectedProposal.no_stake, selectedProposal.total_matured_stake) }}% · {{ selectedProposal.no_voter_count }} {{ text('票', 'votes') }})</span>
                <span class="gm-tot">{{ text('总成熟质押', 'Total Stake') }}: {{ fmt8(selectedProposal.total_matured_stake) }} FB</span>
              </div>
              </div>
            </section>

                                                                  
            <section class="gm-section gm-fold" data-testid="gov-detail-votes">
              <button
                type="button"
                class="gm-fold-head"
                :aria-expanded="Boolean(detailOpenSections.votes)"
                data-testid="gov-fold-votes"
                @click="toggleDetailSection('votes')"
              >
                <span class="gm-fold-title">
                  <ChevronRight :size="14" class="gm-fold-arrow" :class="{ open: detailOpenSections.votes }" aria-hidden="true" />
                  {{ text('投票记录明细', 'Vote Records') }} ({{ detailVotes.length }})
                </span>
                <span v-if="detailLoading" class="gm-k">{{ text('加载中…', 'Loading…') }}</span>
                <span v-else-if="detailError" class="gm-no">{{ text('加载失败', 'Error') }}</span>
              </button>
              <div v-show="detailOpenSections.votes" class="gm-fold-body">
              <div v-if="detailError" class="gm-sec-head">
                <p class="gm-reason">{{ detailError }}</p>
                <button type="button" class="pop-mini-btn" @click="fetchProposalDetail(selectedProposal.proposal_id)">
                  {{ text('重试', 'Retry') }}
                </button>
              </div>
              <p v-else-if="detailLoading" class="pop-empty">{{ text('正在加载提案详情与投票记录…', 'Loading proposal details & votes…') }}</p>
              <template v-else-if="detailVotes.length">
                <div class="gm-tbl-wrap">
                  <table class="gm-table">
                    <thead>
                      <tr>
                        <th>{{ text('验证者', 'Validator') }}</th>
                        <th>{{ text('选项', 'Option') }}</th>
                        <th>{{ text('成熟质押', 'Stake') }}</th>
                        <th>{{ text('高度', 'Height') }}</th>
                        <th>{{ text('交易', 'Tx') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="v in detailVotes" :key="`${v.voter}-${v.tx_id}`">
                        <td class="mono"><a class="gm-link" :href="detailRouteHref('address', v.voter, node)">{{ v.voter.slice(0, 12) }}…{{ v.voter.slice(-6) }}</a></td>
                        <td><span :class="['pop-pill', v.option === 'yes' ? 'ok' : 'danger']">{{ v.option === 'yes' ? text('赞成', 'Yes') : text('反对', 'No') }}</span></td>
                        <td class="mono">{{ fmt8(v.matured_stake) }} FB</td>
                        <td class="mono">#{{ v.vote_height }}</td>
                        <td class="mono"><a v-if="v.tx_id" class="gm-link" :href="detailRouteHref('tx', v.tx_id, node)">{{ v.tx_id.slice(0, 10) }}…</a><span v-else>—</span></td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <div v-if="detailNextVoteAfter" class="gm-more-row">
                  <button
                    type="button"
                    class="pop-mini-btn"
                    :disabled="detailVotesLoadingMore"
                    data-testid="gov-votes-load-more"
                    @click="fetchProposalDetail(selectedProposal.proposal_id, detailNextVoteAfter)"
                  >
                    {{ detailVotesLoadingMore ? text('加载中…', 'Loading…') : text('加载更多投票', 'Load more votes') }}
                  </button>
                </div>
              </template>
              <p v-else class="pop-empty">{{ text('暂无已归档投票记录。', 'No archived votes found.') }}</p>
              </div>
            </section>

            <details class="gm-raw-box">
              <summary>{{ text('查看原始 JSON', 'Raw JSON') }}</summary>
              <pre class="pop-hex-pre mono">{{ actionJsonPreview(selectedProposal) }}</pre>
            </details>
          </div>
        </div>
      </div>
    </Teleport>
                                           
    <Teleport to="body">
      <div
        v-if="activeTip"
        ref="tipEl"
        class="v11-tip-popover"
        role="tooltip"
        data-testid="concept-tip-popover"
        :style="{ left: `${tipPos.left}px`, top: `${tipPos.top}px` }"
        @mouseenter="clearTipCloseTimer"
        @mouseleave="scheduleTipClose"
      >
        <div class="tip-pop-head">
          <strong>{{ activeTip.title }}</strong>
          <button v-if="tipPinned" type="button" class="tip-pop-x" :aria-label="text('关闭', 'Close')" @click="closeTip">×</button>
        </div>
        <p class="tip-pop-body">{{ activeTip.body }}</p>
      </div>
    </Teleport>
  </section>
</template>

<style scoped>
.v11-board { margin-top: 12px; border: 1px solid #263345; border-radius: 14px; background: #0f172a; }
.v11-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 13px 16px; }
.v11-title { display: flex; align-items: center; gap: 8px; color: #e2e8f0; font-size: .95rem; }
.v11-body { padding: 12px 16px 16px; display: grid; gap: 14px; border-top: 1px solid #1e293b; }
.v11-toolbar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; }
.v11-seg { display: flex; flex-wrap: wrap; gap: 6px; }
.seg-btn { display: inline-flex; align-items: center; gap: 5px; padding: 6px 12px; border-radius: 8px; border: 1px solid #334762; background: #152238; color: #cbd5e1; font-size: .8rem; cursor: pointer; }
.seg-btn.active { background: #1e4978; border-color: #60a5fa; color: #fff; font-weight: 600; }
.refresh-btn { display: inline-flex; align-items: center; gap: 5px; padding: 6px 10px; border-radius: 7px; border: 1px solid #334762; background: #192a42; color: #dbeafe; font-size: .78rem; cursor: pointer; }
.refresh-btn:disabled { opacity: .55; cursor: default; }
.v11-err { margin: 0; color: #fca5a5; font-size: .82rem; }
.v11-pane { display: grid; gap: 14px; }
.metric-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(195px, 1fr)); gap: 10px; }
.m-card { padding: 11px 12px; border-radius: 10px; background: #0b1221; border: 1px solid #1e293b; display: grid; gap: 4px; }
.m-label { font-size: .74rem; color: #94a3b8; }
.m-val { font-size: 1rem; color: #f8fafc; overflow-wrap: anywhere; }
.m-sub { font-size: .72rem; color: #94a3b8; overflow-wrap: anywhere; text-decoration: none; }
a.m-sub { color: #93c5fd; }
.text-amber { color: #fcd34d; }
.sub-block { display: grid; gap: 8px; }
.sub-block h4 { margin: 0; font-size: .88rem; color: #cbd5e1; font-weight: 650; }
.tbl-wrap { overflow-x: auto; border: 1px solid #1e293b; border-radius: 9px; background: #0b1221; }
.v11-table { width: 100%; border-collapse: collapse; font-size: .78rem; text-align: left; }
.v11-table th { padding: 8px 10px; color: #94a3b8; border-bottom: 1px solid #1e293b; white-space: nowrap; }
.v11-table td { padding: 8px 10px; border-top: 1px solid rgba(148, 163, 184, 0.08); color: #e2e8f0; }
.feed-inspect-btn {
  padding: 1px 4px; border: 0; border-bottom: 1px dashed rgba(125, 211, 252, 0.55); border-radius: 4px;
  background: transparent; color: #bae6fd; font-size: inherit; cursor: pointer; transition: background .15s, color .15s;
}
.feed-inspect-btn:hover, .feed-inspect-btn.active { background: rgba(56, 189, 248, 0.14); color: #e0f2fe; border-bottom-color: #38bdf8; }
.pill { display: inline-flex; align-items: center; padding: 2px 7px; border-radius: 999px; font-size: .68rem; font-weight: 700; }
.pill.ok { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; }
.pill.info { background: rgba(56, 189, 248, 0.16); color: #7dd3fc; }
.pill.warn { background: rgba(245, 158, 11, 0.16); color: #fcd34d; }
.pill.danger { background: rgba(239, 68, 68, 0.18); color: #fca5a5; }
.ml-1 { margin-left: 6px; }
.gov-meta { display: flex; flex-wrap: wrap; gap: 14px; font-size: .8rem; color: #94a3b8; }
.prop-list { display: grid; gap: 10px; }
.prop-card { padding: 12px; border-radius: 10px; background: #0b1221; border: 1px solid #263345; display: grid; gap: 7px; }
.prop-card-clickable { cursor: pointer; transition: border-color .15s, background .15s, box-shadow .15s; }
.prop-card-clickable:hover, .prop-card-clickable:focus-visible { outline: none; border-color: #60a5fa; background: #0f1a2f; box-shadow: 0 0 0 1px rgba(96, 165, 250, 0.25); }
.prop-detail-hint { display: inline-flex; align-items: center; gap: 1px; font-size: .72rem; color: #93c5fd; margin-left: 2px; }
.prop-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; }
.prop-title { margin-left: 6px; font-weight: 650; color: #f8fafc; }
.prop-pills { display: flex; gap: 6px; flex-wrap: wrap; }
.prop-desc { margin: 0; font-size: .8rem; color: #cbd5e1; }
.prop-meta { display: flex; flex-wrap: wrap; gap: 12px; font-size: .74rem; color: #94a3b8; }
.prop-meta a { color: #93c5fd; text-decoration: none; }
.prop-items { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; font-size: .76rem; }
.sc-label { color: #94a3b8; }
.mini-tag { padding: 2px 7px; border-radius: 6px; background: #152238; color: #e2e8f0; }
.oracle-tag { border: 1px solid rgba(167, 139, 250, 0.35); color: #ddd6fe; }
.muted { color: #94a3b8; font-size: .8rem; margin: 0; }
.mono { font-family: 'JetBrains Mono', ui-monospace, monospace; }
.spin { animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 900px) {
  .metric-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>

<style>
                                                                                          
.oracle-feed-popover {
  position: fixed;
  z-index: 1200;
  width: min(620px, calc(100vw - 16px));
  max-width: min(620px, calc(100vw - 16px));
  max-height: min(72vh, 540px);
  overflow-y: auto;
  color-scheme: dark;
  scrollbar-width: thin;
  scrollbar-color: #334762 #0b1221;
  box-sizing: border-box;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid rgba(56, 189, 248, 0.38);
  background: #0b1221;
  color: #e2e8f0;
  box-shadow: 0 18px 48px rgba(2, 6, 23, 0.78);
  display: grid;
  gap: 12px;
  font-size: 0.78rem;
}
.oracle-feed-popover .mono { font-family: 'JetBrains Mono', ui-monospace, monospace; }
.oracle-feed-popover .pop-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; padding-bottom: 8px; border-bottom: 1px solid #1e293b; }
.oracle-feed-popover .pop-title-group { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.oracle-feed-popover .pop-feed-id { font-size: 0.86rem; color: #f8fafc; }
.oracle-feed-popover .pop-meta-txt { color: #94a3b8; font-size: 0.73rem; }
.oracle-feed-popover .pop-head-actions { display: flex; align-items: center; gap: 6px; }
.oracle-feed-popover .pop-close-btn { display: inline-flex; align-items: center; justify-content: center; width: 24px; height: 24px; border-radius: 6px; border: 1px solid #334762; background: #152238; color: #cbd5e1; cursor: pointer; }
.oracle-feed-popover .pop-close-btn:hover { background: #1e3a5f; color: #fff; }
.oracle-feed-popover .pop-section { display: grid; gap: 8px; }
.oracle-feed-popover .pop-sec-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 6px; }
.oracle-feed-popover .pop-sec-title { margin: 0; font-size: 0.78rem; font-weight: 700; color: #93c5fd; }
.oracle-feed-popover .pop-src-list { display: grid; gap: 8px; }
.oracle-feed-popover .pop-src-card { padding: 9px 10px; border-radius: 8px; background: #0f172a; border: 1px solid #1e293b; display: grid; gap: 5px; }
.oracle-feed-popover .pop-src-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 6px; }
.oracle-feed-popover .pop-src-id { font-weight: 700; color: #f1f5f9; }
.oracle-feed-popover .pop-src-id small { font-weight: 500; color: #94a3b8; margin-left: 3px; }
.oracle-feed-popover .pop-src-badges { display: flex; flex-wrap: wrap; gap: 4px; }
.oracle-feed-popover .pop-pill { display: inline-flex; align-items: center; gap: 3px; padding: 1px 7px; border-radius: 999px; font-size: 0.67rem; font-weight: 700; }
.oracle-feed-popover .pop-pill.ok { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; }
.oracle-feed-popover .pop-pill.info { background: rgba(56, 189, 248, 0.16); color: #7dd3fc; }
.oracle-feed-popover .pop-pill.warn { background: rgba(245, 158, 11, 0.16); color: #fcd34d; }
.oracle-feed-popover .pop-pill.danger { background: rgba(239, 68, 68, 0.18); color: #fca5a5; }
.oracle-feed-popover .pop-pill.neutral { background: rgba(148, 163, 184, 0.16); color: #cbd5e1; }
.oracle-feed-popover .pop-pill.pinned { background: rgba(129, 140, 248, 0.2); color: #c7d2fe; }
.oracle-feed-popover .pop-ep-list { display: grid; gap: 4px; }
.oracle-feed-popover .pop-ep-row { display: flex; align-items: baseline; gap: 6px; flex-wrap: wrap; line-height: 1.4; }
.oracle-feed-popover .pop-region { color: #7dd3fc; font-size: 0.72rem; flex-shrink: 0; }
.oracle-feed-popover .pop-url { display: inline-flex; align-items: center; gap: 4px; color: #93c5fd; text-decoration: none; overflow-wrap: anywhere; font-size: 0.73rem; }
.oracle-feed-popover .pop-url:hover { text-decoration: underline; color: #bae6fd; }
.oracle-feed-popover .pop-url-code { color: #cbd5e1; overflow-wrap: anywhere; font-size: 0.73rem; }
.oracle-feed-popover .pop-kv-row, .oracle-feed-popover .pop-chip-row { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; font-size: 0.73rem; }
.oracle-feed-popover .pop-k { color: #94a3b8; flex-shrink: 0; }
.oracle-feed-popover .pop-v { color: #cbd5e1; overflow-wrap: anywhere; }
.oracle-feed-popover .pop-chip { padding: 1px 6px; border-radius: 5px; background: #152238; border: 1px solid #263345; color: #dbeafe; font-size: 0.7rem; }
.oracle-feed-popover .pop-mod-link { padding: 1px 7px; border-radius: 5px; border: 1px solid #334762; background: #152238; color: #93c5fd; font-size: 0.71rem; cursor: pointer; }
.oracle-feed-popover .pop-mod-link.active, .oracle-feed-popover .pop-mod-link:hover { border-color: #38bdf8; color: #e0f2fe; background: rgba(56, 189, 248, 0.16); }
.oracle-feed-popover .pop-mod-tabs { display: flex; flex-wrap: wrap; gap: 5px; }
.oracle-feed-popover .pop-mod-tab { padding: 2px 8px; border-radius: 6px; border: 1px solid #334762; background: #152238; color: #cbd5e1; font-size: 0.71rem; cursor: pointer; }
.oracle-feed-popover .pop-mod-tab.active { background: #1e4978; border-color: #60a5fa; color: #fff; font-weight: 600; }
.oracle-feed-popover .pop-wasm-meta { padding: 8px 10px; border-radius: 8px; background: #0f172a; border: 1px solid #1e293b; display: grid; gap: 6px; }
.oracle-feed-popover .pop-wasm-stats { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; color: #e2e8f0; font-size: 0.74rem; }
.oracle-feed-popover .pop-sha-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 0.72rem; }
.oracle-feed-popover .pop-sha { color: #cbd5e1; overflow-wrap: anywhere; flex: 1 1 200px; }
.oracle-feed-popover .pop-mini-btn { display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 5px; border: 1px solid #334762; background: #192a42; color: #dbeafe; font-size: 0.7rem; cursor: pointer; }
.oracle-feed-popover .pop-mini-btn:hover { background: #1e3a5f; border-color: #60a5fa; }
.oracle-feed-popover .pop-wasm-inspect { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.oracle-feed-popover .pop-hex-box { border: 1px solid #1e293b; border-radius: 8px; background: #020617; overflow: hidden; }
.oracle-feed-popover .pop-hex-bar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 6px; padding: 6px 8px; border-bottom: 1px solid #1e293b; background: #0f172a; }
.oracle-feed-popover .pop-hex-actions { display: flex; gap: 5px; }
.oracle-feed-popover .pop-hex-pre { margin: 0; padding: 8px 10px; font-size: 0.68rem; line-height: 1.45; color: #93c5fd; overflow-x: auto; max-height: 220px; overflow-y: auto; }
.oracle-feed-popover .pop-empty { margin: 0; color: #94a3b8; font-size: 0.75rem; }
.oracle-feed-popover .pop-err-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 8px; border-radius: 6px; background: rgba(239, 68, 68, 0.12); color: #fca5a5; font-size: 0.74rem; }

                                    
.gov-modal-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1250;
  background: rgba(2, 6, 23, 0.72);
  backdrop-filter: blur(3px);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 16px;
}
.gov-modal {
  width: min(820px, 100%);
  max-height: 86vh;
  display: flex;
  flex-direction: column;
  border-radius: 14px;
  border: 1px solid rgba(96, 165, 250, 0.35);
  background: #0b1221;
  color: #e2e8f0;
  box-shadow: 0 24px 64px rgba(2, 6, 23, 0.85);
  color-scheme: dark;
  overflow: hidden;
}
.gov-modal .mono { font-family: 'JetBrains Mono', ui-monospace, monospace; }
.gm-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; padding: 14px 16px; border-bottom: 1px solid #1e293b; background: #0f172a; }
.gm-title-wrap { display: grid; gap: 6px; min-width: 0; }
.gm-title-row { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.gm-id { color: #93c5fd; font-size: .95rem; }
.gm-title { margin: 0; font-size: 1rem; color: #f8fafc; overflow-wrap: anywhere; }
.gm-pills { display: flex; flex-wrap: wrap; gap: 6px; }
.gm-body { padding: 14px 16px 18px; overflow-y: auto; display: grid; gap: 14px; font-size: .8rem; scrollbar-width: thin; scrollbar-color: #334762 #0b1221; }
.gm-desc { margin: 0; color: #cbd5e1; line-height: 1.5; }
.gm-reason { margin: 0; padding: 7px 10px; border-radius: 8px; background: rgba(239, 68, 68, 0.12); color: #fca5a5; font-size: .75rem; }
.gm-section { display: grid; gap: 8px; }
.gm-fold { gap: 0; border: 1px solid #1e293b; border-radius: 9px; background: #0f172a; overflow: hidden; }
.gm-fold-head {
  width: 100%;
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border: 0;
  background: #0f172a;
  color: #93c5fd;
  font-size: .8rem;
  font-weight: 700;
  text-align: left;
  cursor: pointer;
  transition: background .12s;
}
.gm-fold-head:hover, .gm-fold-head:focus-visible { outline: none; background: #152238; }
.gm-fold-title { display: inline-flex; align-items: center; gap: 6px; min-width: 0; }
.gm-fold-arrow { flex-shrink: 0; color: #7dd3fc; transition: transform .15s; }
.gm-fold-arrow.open { transform: rotate(90deg); }
.gm-fold-body { display: grid; gap: 8px; padding: 10px 12px 12px; border-top: 1px solid #1e293b; background: #0b1221; }
.gm-sec-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.gm-sec-title { margin: 0; font-size: .8rem; font-weight: 700; color: #93c5fd; }
.gm-kv-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 8px; padding: 10px; border-radius: 9px; background: #0f172a; border: 1px solid #1e293b; }
.gm-kv { display: grid; gap: 2px; min-width: 0; }
.gm-kv-full { grid-column: 1 / -1; }
.gm-k { font-size: .7rem; color: #94a3b8; }
.gm-v { font-size: .77rem; color: #f1f5f9; overflow-wrap: anywhere; }
.gm-v-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.gm-link { color: #93c5fd; text-decoration: none; overflow-wrap: anywhere; }
.gm-link:hover { text-decoration: underline; color: #bae6fd; }
.gm-tally-bar { display: flex; height: 8px; border-radius: 999px; overflow: hidden; background: #1e293b; }
.gm-bar-yes { background: #10b981; transition: width .2s; }
.gm-bar-no { background: #ef4444; transition: width .2s; }
.gm-tally-meta { display: flex; flex-wrap: wrap; gap: 12px; font-size: .74rem; }
.gm-yes { color: #6ee7b7; }
.gm-no { color: #fca5a5; }
.gm-tot { color: #94a3b8; }
.gm-act-list { display: grid; gap: 8px; }
.gm-act-card { padding: 10px; border-radius: 9px; background: #0f172a; border: 1px solid #1e293b; display: grid; gap: 8px; }
.gm-act-head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.gm-act-target { font-size: .76rem; color: #e2e8f0; overflow-wrap: anywhere; }
.gm-act-fields { display: grid; gap: 6px; }
.gm-act-fields .gm-kv-grid { padding: 8px; background: #0b1221; }
.gm-tbl-wrap { overflow-x: auto; border: 1px solid #1e293b; border-radius: 9px; background: #0f172a; }
.gm-table { width: 100%; border-collapse: collapse; font-size: .75rem; text-align: left; }
.gm-table th { padding: 7px 10px; color: #94a3b8; border-bottom: 1px solid #1e293b; white-space: nowrap; }
.gm-table td { padding: 7px 10px; border-top: 1px solid rgba(148, 163, 184, 0.08); color: #e2e8f0; }
.gm-more-row { display: flex; justify-content: center; }
.gm-raw-box { border: 1px solid #1e293b; border-radius: 9px; background: #020617; overflow: hidden; }
.gm-raw-box summary { padding: 8px 10px; font-size: .75rem; color: #94a3b8; cursor: pointer; background: #0f172a; }
.gm-subject-card { padding: 12px 14px; border-radius: 10px; background: linear-gradient(135deg, rgba(30, 58, 95, 0.45), rgba(15, 23, 42, 0.92)); border: 1px solid rgba(56, 189, 248, 0.32); display: grid; gap: 8px; }
.gm-subject-top { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; }
.gm-subject-badges { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.gm-subject-price { font-size: 1rem; font-weight: 700; color: #f8fafc; }
.gm-subject-main { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px 12px; }
.gm-subject-pair { font-size: 1.15rem; color: #f8fafc; letter-spacing: .01em; }
.gm-subject-feed { font-size: .78rem; color: #7dd3fc; overflow-wrap: anywhere; }
.gm-subject-stats { display: flex; flex-wrap: wrap; gap: 6px 14px; font-size: .74rem; color: #cbd5e1; }
.gm-subject-stats b { color: #f8fafc; font-weight: 600; }
.gm-src-list { display: grid; gap: 8px; }
.gm-src-card { padding: 10px 11px; border-radius: 9px; background: #0f172a; border: 1px solid #1e293b; display: grid; gap: 5px; }
.gm-src-card.is-proposal { border-color: rgba(16, 185, 129, 0.38); }
.gm-src-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 6px; }
.gm-src-id { font-weight: 700; color: #f1f5f9; }
.gm-src-id small { font-weight: 500; color: #94a3b8; margin-left: 3px; }
.gm-src-badges { display: flex; flex-wrap: wrap; gap: 4px; }
.gov-modal .pop-pill { display: inline-flex; align-items: center; gap: 3px; padding: 2px 7px; border-radius: 999px; font-size: .68rem; font-weight: 700; }
.gov-modal .pop-pill.ok { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; }
.gov-modal .pop-pill.info { background: rgba(56, 189, 248, 0.16); color: #7dd3fc; }
.gov-modal .pop-pill.warn { background: rgba(245, 158, 11, 0.16); color: #fcd34d; }
.gov-modal .pop-pill.danger { background: rgba(239, 68, 68, 0.18); color: #fca5a5; }
.gov-modal .pop-pill.neutral { background: rgba(148, 163, 184, 0.16); color: #cbd5e1; }
.gov-modal .pop-mod-link { padding: 1px 7px; border-radius: 5px; border: 1px solid #334762; background: #152238; color: #93c5fd; font-size: .71rem; cursor: pointer; }
.gov-modal .pop-mod-link.active, .gov-modal .pop-mod-link:hover { border-color: #38bdf8; color: #e0f2fe; background: rgba(56, 189, 248, 0.16); }
.gov-modal .pop-mod-tabs { display: flex; flex-wrap: wrap; gap: 5px; }
.gov-modal .pop-mod-tab { padding: 2px 8px; border-radius: 6px; border: 1px solid #334762; background: #152238; color: #cbd5e1; font-size: .71rem; cursor: pointer; }
.gov-modal .pop-mod-tab.active { background: #1e4978; border-color: #60a5fa; color: #fff; font-weight: 600; }
.gov-modal .pop-wasm-meta { padding: 8px 10px; border-radius: 8px; background: #0f172a; border: 1px solid #1e293b; display: grid; gap: 6px; }
.gov-modal .pop-wasm-stats { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; color: #e2e8f0; font-size: .74rem; }
.gov-modal .pop-sha-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: .72rem; }
.gov-modal .pop-sha { color: #cbd5e1; overflow-wrap: anywhere; flex: 1 1 200px; }
.gov-modal .pop-wasm-inspect { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.gov-modal .pop-hex-box { border: 1px solid #1e293b; border-radius: 8px; background: #020617; overflow: hidden; }
.gov-modal .pop-hex-bar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 6px; padding: 6px 8px; border-bottom: 1px solid #1e293b; background: #0f172a; }
.gov-modal .pop-hex-actions { display: flex; gap: 5px; }
.gov-modal .pop-err-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 8px; border-radius: 6px; background: rgba(239, 68, 68, 0.12); color: #fca5a5; font-size: .74rem; }
.gov-modal .pop-close-btn { display: inline-flex; align-items: center; justify-content: center; width: 28px; height: 28px; border-radius: 7px; border: 1px solid #334762; background: #152238; color: #cbd5e1; cursor: pointer; flex-shrink: 0; }
.gov-modal .pop-close-btn:hover { background: #1e3a5f; color: #fff; }
.gov-modal .pop-mini-btn { display: inline-flex; align-items: center; gap: 4px; padding: 3px 8px; border-radius: 6px; border: 1px solid #334762; background: #192a42; color: #dbeafe; font-size: .72rem; cursor: pointer; }
.gov-modal .pop-mini-btn:hover:not(:disabled) { background: #1e3a5f; border-color: #60a5fa; }
.gov-modal .pop-mini-btn:disabled { opacity: .55; cursor: default; }
.gov-modal .pop-ep-list { display: grid; gap: 4px; }
.gov-modal .pop-ep-row { display: flex; align-items: baseline; gap: 6px; flex-wrap: wrap; line-height: 1.4; }
.gov-modal .pop-region { color: #7dd3fc; font-size: .72rem; flex-shrink: 0; }
.gov-modal .pop-url { display: inline-flex; align-items: center; gap: 4px; color: #93c5fd; text-decoration: none; overflow-wrap: anywhere; font-size: .73rem; }
.gov-modal .pop-url:hover { text-decoration: underline; color: #bae6fd; }
.gov-modal .pop-url-code { color: #cbd5e1; overflow-wrap: anywhere; font-size: .73rem; }
.gov-modal .pop-kv-row, .gov-modal .pop-chip-row { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; font-size: .73rem; }
.gov-modal .pop-k { color: #94a3b8; flex-shrink: 0; }
.gov-modal .pop-v { color: #cbd5e1; overflow-wrap: anywhere; }
.gov-modal .pop-chip { padding: 1px 6px; border-radius: 5px; background: #152238; border: 1px solid #263345; color: #dbeafe; font-size: .7rem; }
.gov-modal .pop-empty { margin: 0; color: #94a3b8; font-size: .76rem; }
.gov-modal .pop-hex-pre { margin: 0; padding: 10px; font-size: .7rem; line-height: 1.45; color: #93c5fd; overflow-x: auto; max-height: 240px; overflow-y: auto; }
.tip-q {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  margin-left: 2px;
  padding: 0;
  border-radius: 999px;
  border: 1px solid rgba(148, 163, 184, 0.45);
  background: rgba(15, 23, 42, 0.55);
  color: #94a3b8;
  font: 700 10px/1 ui-monospace, monospace;
  cursor: help;
  vertical-align: middle;
  transition: color .12s, border-color .12s, background .12s;
}
.tip-q:hover, .tip-q:focus-visible {
  outline: none;
  color: #e0f2fe;
  border-color: #38bdf8;
  background: rgba(56, 189, 248, 0.2);
}
.v11-tip-popover {
  position: fixed;
  z-index: 1350;
  width: min(300px, calc(100vw - 16px));
  padding: 9px 11px;
  border-radius: 10px;
  border: 1px solid rgba(56, 189, 248, 0.42);
  background: #0b1221;
  color: #e2e8f0;
  box-shadow: 0 14px 36px rgba(2, 6, 23, 0.82);
  font-size: .74rem;
  line-height: 1.5;
  display: grid;
  gap: 4px;
}
.tip-pop-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; color: #7dd3fc; font-size: .75rem; }
.tip-pop-x { border: 0; background: transparent; color: #94a3b8; font-size: 14px; line-height: 1; padding: 0 2px; cursor: pointer; }
.tip-pop-x:hover { color: #fff; }
.tip-pop-body { margin: 0; color: #cbd5e1; }
</style>
