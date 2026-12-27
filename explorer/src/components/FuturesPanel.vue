<script setup lang="ts">
import { FB_ASSET_ID, GENESIS_ASSET_METADATA, isAssetID } from '../../../shared/assetMetadata.mjs'
import HistoryNotice from './HistoryNotice.vue'
import { orderHistoryNotice, type OrderHistoryCoverage } from '../historySyncUi'
import { ref, shallowRef, computed, nextTick, onMounted, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import * as api from '../api'
import { fetchAddress, fetchClosedFuturePositionsPage, fetchKLines, fetchMarketOrientation, fetchTokens } from '../api'
import { useTradingAssetDirectory } from '../useTradingAssetDirectory'
import type { MarketListedAsset, MarketIdentity, TokenInfo } from '../api'
import { local20WalletErrorMessage } from '../local20Wallet'
import { sendWalletTransaction, wallet, walletAvailable } from '../walletStore'
import { findLocalSessionByAddress, findLocalSessionForPair, sendSessionKeyTransaction, sessionKeyStore } from '../sessionKeyStore'
import { isCanonicalSessionAddress } from '../dexAccountAddress'
import type { OracleFeedHistoryPoint, OracleMarketView, SessionRecord } from '../v11Api'
import type { OracleChartPoint } from '../blockChartOracleLine'
import { fmtAmt, fmtPairPrice, fmtRawFixed, getKnownDecimals, pairPriceRawToDisplayRaw, PRICE_SCALE_DECIMALS, registerAssetDecimals, toPairPriceRaw, toRawAmt } from '../utils'
import { assetDisplayLabel, assetPairDisplayLabel, assetPairIdentityForKey, enrichAsset, needsAssetIdentity } from '../assetMetadata'
import { createSubscriptionTimeout, refreshSubscription, subscribe, unsubscribe, useWebSocket } from '../useWebSocket'
import { useMarketPreview } from '../useMarketPreview'
import MarketPreviewOrders from './MarketPreviewOrders.vue'
import { useOpenFuturePositions } from '../useOpenFuturePositions'
import { historySyncNotice, isCurrentClosedPositionResponse } from '../historySyncUi'
import type { TokenBalance } from '../types'
import {
  aggregateFutureOrders,
  groupAggregatedFutureOrdersByLabel,
  mergeFutureKLineBuckets,
  mergeFuturePositionPages,
  mergeFutureTradeSnapshots,
  pruneFutureTradesCoveredByKLines,
  reconcileFuturePositionLivePage,
} from '../futuresUi'
import MarketDiscovery from './MarketDiscovery.vue'
import MarketAssetIdentities from './MarketAssetIdentities.vue'
import { marketAssetIdentity } from '../marketAssetIdentity'
import AssetIcon from './AssetIcon.vue'
import AssetPairIcon from './AssetPairIcon.vue'
import TradingAssetPairPicker from './TradingAssetPairPicker.vue'
import OrderTypeSwitch from './OrderTypeSwitch.vue'
import LimitPriceDeviationModal from './LimitPriceDeviationModal.vue'
import { useOrderHistoryType } from '../useOrderHistoryType'
import { estimateMarketFill } from '../marketOrderQuote'
import {
  evaluateLimitPriceDeviation,
  latestTradePriceRaw,
  resolveFutureReferencePrice,
  type PriceReferenceSource,
} from '../limitPriceGuard'
import KLineChart from './KLineChart.vue'
import './tradingLayout.css'
import MetricHelp from './MetricHelp.vue'
import { rawPriceToChartNumber } from '../blockChartData'
import type { ChartPriceLine } from '../blockChartPriceLines'
import { previewFutureOrderFee } from '../tradingFeePreview'
import { calcConservativeLiquidationPriceRaw, calcRequiredMarginRaw, mergeProjectedPosition, priceDistanceBps } from '../futuresRiskMath'

const props = defineProps<{
  nodes: string[]
  defaultNode: string
}>()
const emit = defineEmits<{ switchSubTab: [value: 'spot' | 'futures'], selectTx: [txId: string] }>()

const { t, locale } = useI18n()
const selectedNode = ref(props.defaultNode || '')
const { orderKind, vOrderType } = useOrderHistoryType(selectedNode, 'FutureOrder')
const selectedPair = ref('')
const chartMarketKey = computed(() => JSON.stringify(['future', selectedNode.value, selectedPair.value]))
const klineBuckets = ref<Record<string, any[]> | undefined>(undefined)
let klineReqSeq = 0

                                
const isMobileViewport = () => typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 768px)').matches
const marketView = ref<'hot' | 'search' | 'custom'>('hot')
const marketDiscoveryOpen = ref(!isMobileViewport())
const mobileView = ref<'trade' | 'chart'>('trade')
const mobileAccountTab = ref<'positions' | 'orders'>('positions')
const priceFlash = ref(false)
let priceFlashTimer: ReturnType<typeof setTimeout> | undefined
const currentMarket = shallowRef<MarketIdentity | null>(null)
const marketTokens = shallowRef<TokenInfo[]>([])
const listedAssets = shallowRef<MarketListedAsset[] | null>(null)
const listedByID = computed(() => listedAssets.value && new Map(listedAssets.value.map(asset => [asset.asset_id, asset])))
const restoringPair = ref(false)
const customBaseToken = ref('')
const customQuoteToken = ref('')
const customAssetsActive = computed(() => marketDiscoveryOpen.value && marketView.value === 'custom')
const {
  options: availableTokens, pageTokens: assetPageTokens, loading: assetsLoading, error: assetsError,
  resolving: assetsResolving, selectionError: assetSelectionError, pageNumber: assetPageNumber,
  hasPrevious: assetsHasPrevious, nextCursor: assetsNextCursor,
  refresh: refreshAssets, retry: retryAssets, previous: previousAssets, next: nextAssets, resolveSelection: resolveAssetSelection,
} = useTradingAssetDirectory(selectedNode, customBaseToken, customQuoteToken, ui, customAssetsActive)
const FUTURES_PAIR_STORAGE_KEY = 'dex.futures.selectedPair'

function storedFuturesPair(): string {
  try { return (localStorage.getItem(FUTURES_PAIR_STORAGE_KEY) || '').trim() }
  catch { return '' }
}

function rememberFuturesPair(pair: string) {
  if (!pair) return
  try { localStorage.setItem(FUTURES_PAIR_STORAGE_KEY, pair) }
  catch {                               }
}

function pairAssets(pair: string) {
                                                                             
                                                                           
  const [base, quote, extra] = pair.split('_')
  if (base && quote && extra === undefined) return { base, quote }
  return assetPairIdentityForKey(pair)
}

const baseToken = computed(() => currentMarket.value?.base_token || '')
const quoteToken = computed(() => currentMarket.value?.quote_token || '')
function marketAssetName(address: string) {
  if (!address) return ''
  return marketAssetIdentity(address, marketTokens.value.find(t => t.address === address), listedByID.value, locale.value !== 'zh').name
}
const baseSymbol = computed(() => marketAssetName(baseToken.value))
const quoteSymbol = computed(() => marketAssetName(quoteToken.value))
const selectedPairDisplay = computed(() => currentMarket.value ? baseSymbol.value + ' / ' + quoteSymbol.value : '')
const baseAmountToken = computed(() => baseToken.value || baseSymbol.value)
const quoteAmountToken = computed(() => quoteToken.value || quoteSymbol.value)
const orderPrecisionAvailable = computed(() => getKnownDecimals(baseAmountToken.value) !== undefined && getKnownDecimals(quoteAmountToken.value) !== undefined)

const customBaseTokenID = computed(() => customBaseToken.value.trim())
const customQuoteTokenID = computed(() => customQuoteToken.value.trim())
const customPairTokensEqual = computed(() => Boolean(customBaseTokenID.value && customBaseTokenID.value === customQuoteTokenID.value))
const customPairReady = computed(() => Boolean(customBaseTokenID.value && customQuoteTokenID.value && !customPairTokensEqual.value))

function pairTokenMeta(pair: string) {
  const identity = pairAssets(pair)
  const baseToken = identity?.base || ''
  const quoteToken = identity?.quote || ''
  return {
    baseToken,
    quoteToken,
    baseSymbol: assetDisplayLabel(baseToken),
    quoteSymbol: assetDisplayLabel(quoteToken),
  }
}

function posBaseToken(pos: FuturePosition) { return pairTokenMeta(pos.pair).baseToken }
function posQuoteToken(pos: FuturePosition) { return pairTokenMeta(pos.pair).quoteToken }
function posQuoteSymbol(pos: FuturePosition) { return pairTokenMeta(pos.pair).quoteSymbol }
function posPairDisplay(pos: FuturePosition) { return assetPairDisplayLabel(posBaseToken(pos), posQuoteToken(pos)) }

function ui(zh: string, en: string) { return locale.value === 'zh' ? zh : en }

async function loadKLines(node: string, pair: string) {
  if (!node || !pair) return
  const seq = ++klineReqSeq
  try {
    const res = await fetchKLines(node, pair, 'future')
    if (
      seq !== klineReqSeq
      || node !== selectedNode.value
      || pair !== selectedPair.value
      || pair !== activeFuturesPair
    ) return

    const buckets = res.buckets && typeof res.buckets === 'object' ? res.buckets : {}
    const hasCandles = Object.values(buckets).some(bucket => Array.isArray(bucket) && bucket.length > 0)
                                                                          
                                                                             
                                                 
    if (!hasCandles) return
    const mergedBuckets = mergeFutureKLineBuckets(klineBuckets.value, buckets)
    klineBuckets.value = mergedBuckets
                                                                             
                                                                       
    recentTrades.value = pruneFutureTradesCoveredByKLines(recentTrades.value, mergedBuckets)
  } catch {                                                                    }
}

function selectMarket(row: MarketIdentity, tokens: TokenInfo[], userInitiated = false) {
  marketTokens.value = tokens.filter(t => t.address === row.base_token || t.address === row.quote_token)
  for (const token of marketTokens.value) enrichAsset(token)
  currentMarket.value = row
  selectedPair.value = row.pair
  customBaseToken.value = row.base_token
  customQuoteToken.value = row.quote_token
  if (userInitiated || isMobileViewport()) marketDiscoveryOpen.value = false
}

async function selectCustomPair() {
  if (!customPairReady.value || assetsResolving.value) return
  const node = selectedNode.value
  const first = customBaseTokenID.value
  const second = customQuoteTokenID.value
  const identity = await resolveAssetSelection()
  if (!identity || marketView.value !== 'custom' || node !== selectedNode.value || first !== customBaseTokenID.value || second !== customQuoteTokenID.value) return
  selectMarket({ pair: identity.pair, base_token: identity.base, quote_token: identity.quote }, availableTokens.value)
  marketView.value = 'hot'
}

const loading = ref(false)

               
interface MarketInfo {
  pair: string
  mark_price: string
  spot_price: string
  future_price?: string
  funding_rate_bps: string
  settled_funding_rate_bps?: string
  last_funding_height?: number
  next_funding_height?: number
  funding_interval?: number
  insurance_fund: string
  settle_mark_price?: string                                                           
  spot_ema?: string                                      
  future_ema?: string
  ema_window?: number
  max_funding_rate_bps?: number
  max_leverage?: number
  maintenance_margin_rate_bps?: number
}

            
interface OrderEntry {
  order_id?: string
  owner?: string
  side: string
  price: string
  amount: string
  filled?: string
  leverage?: number
}
interface OrderBookData {
  pair: string
  bids: OrderEntry[]
  asks: OrderEntry[]
}

               
interface FutureTradeRecord {
  id: string
  time: string
  observed_at?: number
  height?: number
  price: string
  amount: string
  side: string
  type: string                           
}

function emptyMarket(pair = ''): MarketInfo {
  return { pair, mark_price: '0', spot_price: '0', future_price: '0', funding_rate_bps: '0', settled_funding_rate_bps: '0', last_funding_height: 0, next_funding_height: 0, funding_interval: 10, insurance_fund: '0', max_leverage: 100, maintenance_margin_rate_bps: 50 }
}

const market = ref<MarketInfo>(emptyMarket())
const hasValidMarket = ref(false)
const hasUsableFuturePrice = computed(() => {
  const price = market.value.future_price
  return hasValidMarket.value && typeof price === 'string' && /^\d+$/.test(price) && /[1-9]/.test(price)
})
const fundingAvailabilityNotice = computed(() => ui(
  '暂无可用永续成交价，资金费预测和结算时间暂不可确认',
  'No usable perpetual trade price is available. Funding predictions and settlement timing cannot currently be confirmed.',
))
const orderbook = ref<OrderBookData>({ pair: '', bids: [], asks: [] })
const recentTrades = ref<FutureTradeRecord[]>([])
const asksViewport = ref<HTMLElement | null>(null)
const PERP_DECIMALS = 3
const pricePrecisionOptions = ['auto', '0', '1', '2', '3', '4', '5', '6', '7', '8']
const storedPricePrecision = localStorage.getItem('dex.future.orderbook.pricePrecision') || String(PERP_DECIMALS)
const orderBookPricePrecision = ref(pricePrecisionOptions.includes(storedPricePrecision) ? storedPricePrecision : String(PERP_DECIMALS))

watch(orderBookPricePrecision, (value) => {
  localStorage.setItem('dex.future.orderbook.pricePrecision', value)
})

function pricePrecisionLabel(option: string): string {
  return option === 'auto' ? t('trading.precisionAuto') : t('trading.precisionDecimals', { n: option })
}

function fmtPerpAmt(raw: string | number | bigint | undefined | null, token?: string | number): string {
  if (raw === undefined || raw === null) return '--'
  const text = String(raw).trim()
  if (!/^-?\d+$/.test(text)) return '--'
  const decimals = typeof token === 'number' ? Math.max(0, Math.trunc(token))
    : typeof token === 'string' ? getKnownDecimals(token) : 8
  if (typeof token === 'string' && decimals === undefined) return `${text} raw`
  const value = BigInt(text)
  const out = fmtRawFixed((value < 0n ? -value : value).toString(), decimals ?? 8, PERP_DECIMALS)
  return value < 0n && /[1-9]/.test(out) ? `-${out}` : out
}

function fmtPerpSignedAmt(raw: string | number | bigint | undefined | null, token?: string | number): string {
  if (raw === undefined || raw === null) return '--'
  const text = String(raw).trim()
  if (!/^[+-]?\d+$/.test(text)) return '--'
  const value = BigInt(text)
  const mag = fmtPerpAmt(value < 0n ? -value : value, token)
  if (value === 0n || !/[1-9]/.test(mag)) return mag
  return `${value < 0n ? '-' : '+'}${mag}`
}

function fmtPerpPrice(raw: string | number | bigint | undefined | null, baseToken?: string | number, quoteToken?: string | number, digits = PERP_DECIMALS): string {
  if (raw === undefined || raw === null) return '--'
  const text = String(raw).trim()
  if (!/^\d+$/.test(text)) return '--'
  const displayRaw = pairPriceRawToDisplayRaw(text, baseToken, quoteToken)
  if (!/^\d+$/.test(displayRaw)) return '--'
  return fmtRawFixed(displayRaw, PRICE_SCALE_DECIMALS, digits)
}

function formatOrderBookPrice(raw: string | number | undefined | null): string {
  const digits = orderBookPricePrecision.value === 'auto' ? PERP_DECIMALS : Number(orderBookPricePrecision.value)
  return fmtPerpPrice(raw, baseAmountToken.value, quoteAmountToken.value, digits)
}

function scrollAsksToBottom() {
  void nextTick(() => {
    const el = asksViewport.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

                                                                                                                                 
const asksRawAgg = computed(() => aggregateFutureOrders(orderbook.value.asks || [], true))
const bidsRawAgg = computed(() => aggregateFutureOrders(orderbook.value.bids || [], false))
const asksAgg = computed(() => groupAggregatedFutureOrdersByLabel(asksRawAgg.value, formatOrderBookPrice).slice(0, 12))
const bidsAgg = computed(() => groupAggregatedFutureOrdersByLabel(bidsRawAgg.value, formatOrderBookPrice).slice(0, 12))
const marketError = ref('')
const orderbookError = ref('')
const tradesError = ref('')
let activeFuturesPair = ''
let activeFuturesNode = ''
const { connected: futuresConnected } = useWebSocket()
const preview = useMarketPreview(selectedNode, selectedPair, futuresConnected, () => wallet.address)
const { book: liveDepth, pending: pendingOrders } = preview
const depthParams = () => ({ node: selectedNode.value, pair: selectedPair.value, optimistic: '1' })
const shownAsks = computed(() => liveDepth.value
  ? groupAggregatedFutureOrdersByLabel(aggregateFutureOrders(liveDepth.value.asks, true), formatOrderBookPrice).slice(0, 12)
  : asksAgg.value)
const shownBids = computed(() => liveDepth.value
  ? groupAggregatedFutureOrdersByLabel(aggregateFutureOrders(liveDepth.value.bids, false), formatOrderBookPrice).slice(0, 12)
  : bidsAgg.value)
watch(liveDepth, scrollAsksToBottom)

const futuresSubscriptionTimeout = createSubscriptionTimeout(() => {
  if (!activeFuturesPair) return
  const message = ui('永续行情请求超时，请刷新或切换节点重试', 'Futures market request timed out. Refresh or try another node.')
  if (!marketError.value) marketError.value = message
  if (!orderbookError.value) orderbookError.value = message
  if (!tradesError.value) tradesError.value = message
  loading.value = false
})

function resetFuturesMarketData(pair = '') {
  klineReqSeq++
  klineBuckets.value = undefined
  market.value = emptyMarket(pair)
  hasValidMarket.value = false
  orderbook.value = { pair, bids: [], asks: [] }
  preview.clearBook()
  recentTrades.value = []
  marketError.value = ''
  orderbookError.value = ''
  tradesError.value = ''
  loading.value = false
  futuresSubscriptionTimeout.clear()
}

                             
interface FuturePosition {
  position_id: string
  owner: string
  pair: string
  side: string
  entry_price: string
  quantity: string
  margin: string
  status: string
  open_height: number
  fifo_seq?: number
  last_cumulative_funding?: string
                                                                                                      
  pending_funding?: string
  display_funding?: string
  effective_margin?: string
  unrealized_pnl?: string
  mark_price?: string
  current_liq_price?: string
  health?: string
  settled_funding?: string
  last_settled_funding?: string
                                                     
  realized_pnl?: string
  adl_withheld_pnl: string
  closed_qty?: string
  exit_notional?: string
  max_quantity?: string
  initial_margin?: string
  close_height?: number
                                                                                       
  session_status?: 'active' | 'closing' | string
}
const openPositions = useOpenFuturePositions<FuturePosition>({
  context: () => wallet.connected && wallet.address && selectedNode.value
    ? { owner: wallet.address, node: selectedNode.value } : null,
  message: (kind) => kind === 'timeout'
    ? ui('节点未及时返回当前仓位，请刷新重试', 'The node did not return current positions in time; refresh to retry')
    : kind === 'disconnected'
      ? ui('连接已断开，正在重新连接', 'Disconnected; reconnecting')
      : ui('节点返回的当前仓位数据无效', 'The node returned invalid current positions'),
  formatError: friendlyError,
})
const { positions: myPositions, loading: openPositionsLoading, error: openPositionsError } = openPositions
const closedPositions = ref<FuturePosition[]>([])
const positionsTab = ref<'open' | 'closed'>('open')
                                                                                
                                                           
const positionAssetIDs = computed(() => {
  const ids = new Set<string>()
  for (const position of positionsTab.value === 'open' ? myPositions.value : closedPositions.value) {
    const pair = pairAssets(position.pair)
    if (pair) { ids.add(pair.base); ids.add(pair.quote) }
  }
  return [...ids].filter(isAssetID).sort().join(',')
})
watch([selectedNode, positionAssetIDs], async ([node, ids], _, onCleanup) => {
  if (!node || !ids) return
  const missing = ids.split(',').filter(needsAssetIdentity)
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    for (let offset = 0; offset < missing.length; offset += 256) {
      await fetchTokens(node, { addresses: missing.slice(offset, offset + 256) }, controller.signal)
      if (controller.signal.aborted) return
    }
  } catch {                                                                   }
})
const closedPositionsLoading = ref(false)
const positionsLoading = computed(() => positionsTab.value === 'closed' ? closedPositionsLoading.value : openPositionsLoading.value)
const closedPositionsError = ref('')
const closedHistorySync = ref<{ status: unknown; completeFrom: unknown } | null>(null)
const closedHistoryNotice = computed(() =>
  historySyncNotice(closedHistorySync.value?.status, locale.value, closedHistorySync.value?.completeFrom))
const positionsError = computed(() => positionsTab.value === 'closed' ? closedPositionsError.value : openPositionsError.value)
const CLOSED_POSITIONS_PAGE_SIZE = 10
const closedPositionsHasMore = ref(false)
const closedPositionsNextCursor = ref('')
interface ClosedPositionsRequest {
  id: string
  owner: string
  source: string
}
const closedPositionsRequestPrefix = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
let closedPositionsReqSeq = 0
let closedPositionsAppendSeq = 0
let closedPositionsAppendController: AbortController | null = null
let closedPositionsOwner = ''
let activeClosedPositionsRequest: ClosedPositionsRequest | null = null
let closedPositionsFirstPageReady = false
let closedPositionsHasAppendedPage = false
let closedPositionsLiveHeadIDs: string[] | null = null
const closedPositionsSubscriptionTimeout = createSubscriptionTimeout(() => {
  closedPositionsLoading.value = false
  closedPositionsError.value = ui('Explorer 未返回已平仓记录', 'Explorer did not return closed positions')
})

const walletBalances = ref<Record<string, TokenBalance>>({})
const balancesLoading = ref(false)
const balancesError = ref('')
let balancesReqSeq = 0

                                                                                                                   
const chainSessionsByAddr = shallowRef<Record<string, SessionRecord>>({})
let chainSessionsController: AbortController | undefined
let chainSessionsReqSeq = 0

async function loadChainSessions() {
  chainSessionsController?.abort()
  const fetchList = Object.prototype.hasOwnProperty.call(api, 'fetchSessionList') ? api.fetchSessionList : undefined
  if (!selectedNode.value || !wallet.connected || !wallet.address || typeof fetchList !== 'function') {
    chainSessionsByAddr.value = {}
    return
  }
  const seq = ++chainSessionsReqSeq
  const node = selectedNode.value
  const owner = wallet.address
  const controller = new AbortController()
  chainSessionsController = controller
  try {
    const res = await fetchList(node, owner, controller.signal)
    if (controller.signal.aborted || seq !== chainSessionsReqSeq || node !== selectedNode.value || owner !== wallet.address) return
    const map: Record<string, SessionRecord> = {}
    for (const s of res?.sessions || []) {
      if (s?.session_address) map[s.session_address] = s
    }
    chainSessionsByAddr.value = map
  } catch {                                                           }
}

function sessionTokenBalance(rec: SessionRecord | undefined, token: string): { balance: string; order_frozen: string } {
  if (!rec?.balances?.length || !token) return { balance: '0', order_frozen: '0' }
  const lower = token.toLowerCase()
  const hit = rec.balances.find(b => b.token === token || b.token.toLowerCase() === lower)
  return hit ? { balance: hit.balance || '0', order_frozen: hit.order_frozen || '0' } : { balance: '0', order_frozen: '0' }
}

const activeFutureSession = computed(() =>
  wallet.connected && selectedPair.value
    ? findLocalSessionForPair(wallet.address, selectedPair.value, true)
    : undefined,
)
const useFutureSession = computed(() => Boolean(activeFutureSession.value && sessionKeyStore.quickTradeEnabled))
const activeSessionChainRecord = computed(() =>
  activeFutureSession.value ? chainSessionsByAddr.value[activeFutureSession.value.sessionAddress] : undefined,
)
const activeSessionQuoteBal = computed(() => sessionTokenBalance(activeSessionChainRecord.value, quoteToken.value))
const activeSessionFbRaw = computed(() => {
  try { return BigInt(sessionTokenBalance(activeSessionChainRecord.value, FB_ASSET_ID).balance || '0') } catch { return 0n }
})
const sessionLowFbNotice = computed(() => {
  if (!useFutureSession.value || !activeSessionChainRecord.value) return ''
  if (activeSessionFbRaw.value < 1000n) {
    return ui('快捷账户手续费 FB 不足（低于 0.00001 FB），请先前往「我的资产 → 免弹窗快捷交易」转入 FB。', 'Quick-trade gas FB is below 0.00001 FB. Fund FB in My Assets → One-Click Trading.')
  }
  if (activeSessionFbRaw.value < 10_000n) {
    return ui(`快捷账户手续费 FB 余额较低（${fmtAmt(activeSessionFbRaw.value.toString(), FB_ASSET_ID)} FB），建议及时转入以免下单失败。`, `Quick-trade gas FB balance is low (${fmtAmt(activeSessionFbRaw.value.toString(), FB_ASSET_ID)} FB). Consider funding more.`)
  }
  return ''
})

                                                                              
                                                 
const quoteBalance = computed(() => walletBalances.value[quoteToken.value])
const quoteAvailableRaw = computed(() =>
  useFutureSession.value ? activeSessionQuoteBal.value.balance : (quoteBalance.value?.balance || '0'),
)
const quoteFrozenRaw = computed(() =>
  useFutureSession.value ? activeSessionQuoteBal.value.order_frozen : (quoteBalance.value?.order_frozen_balance || '0'),
)

function clearWalletBalances() {
  balancesReqSeq++
  walletBalances.value = {}
  balancesError.value = ''
  balancesLoading.value = false
}

function applyWalletAccount(data: any) {
  if (data?.error) {
    walletBalances.value = {}
    balancesError.value = friendlyError(data.error)
    return
  }
  if (data?.account?.address && wallet.address && data.account.address !== wallet.address) return
  walletBalances.value = data?.account?.balances || {}
  balancesError.value = ''
}

async function loadWalletBalances() {
  if (!selectedNode.value || !wallet.connected || !wallet.address) {
    clearWalletBalances()
    return
  }
  const seq = ++balancesReqSeq
  const node = selectedNode.value
  const address = wallet.address
  balancesLoading.value = true
  balancesError.value = ''
  try {
    const res = await fetchAddress({ node, address })
    if (seq !== balancesReqSeq || node !== selectedNode.value || address !== wallet.address) return
    applyWalletAccount(res)
  } catch (e: any) {
    if (seq !== balancesReqSeq) return
    walletBalances.value = {}
    balancesError.value = friendlyError(e?.message || e)
  } finally {
    if (seq === balancesReqSeq) balancesLoading.value = false
  }
}

function onAccountPush(data: any) {
  if (!selectedNode.value || !wallet.connected || !wallet.address) return
  applyWalletAccount(data)
  balancesLoading.value = false
}

function subscribeWalletBalances() {
  if (!selectedNode.value || !wallet.connected || !wallet.address) {
    unsubscribe('account', onAccountPush)
    clearWalletBalances()
    return
  }
  balancesLoading.value = true
  subscribe('account', { node: selectedNode.value, address: wallet.address }, onAccountPush)
}

                        
const marginModal = ref<{ show: boolean; mode: 'add' | 'remove'; posId: string; pair: string }>({ show: false, mode: 'add', posId: '', pair: '' })
const marginAmount = ref('')
const marginLoading = ref(false)
const marginResult = ref('')
const marginResultKind = ref<'success' | 'error'>('success')
const maxRemovable = ref('0')

               
const closingId = ref('')
const closeAllLoading = ref(false)
const closeResult = ref('')

const PRICE_SCALE = 100_000_000n
const BPS = 10000n
const DEFAULT_MAINTENANCE_MARGIN_RATE_BPS = 50n

function maintenanceMarginRateBps(): bigint {
  const rate = market.value.maintenance_margin_rate_bps
  return rate && rate > 0 ? BigInt(rate) : DEFAULT_MAINTENANCE_MARGIN_RATE_BPS
}

function maintenanceMarginRateBpsForPos(pos: FuturePosition): bigint {
  const om = oracleMarketsByPair.value[pos.pair]
  if (om && om.mm_rate_bps > 0) return BigInt(om.mm_rate_bps)
  const mRate = market.value.maintenance_margin_rate_bps
  if (pos.pair === market.value.pair && mRate && mRate > 0) return BigInt(mRate)
  return DEFAULT_MAINTENANCE_MARGIN_RATE_BPS
}

function maxLeverageForPos(pos: FuturePosition): bigint {
  const om = oracleMarketsByPair.value[pos.pair]
  let maxLev = om && om.max_leverage > 0
    ? BigInt(om.max_leverage)
    : (pos.pair === market.value.pair && market.value.max_leverage && market.value.max_leverage > 0
      ? BigInt(market.value.max_leverage)
      : 100n)
  if (isCanonicalSessionAddress(pos.owner)) {
    const sessLev = chainSessionsByAddr.value[pos.owner]?.max_leverage ?? findLocalSessionByAddress(wallet.address, pos.owner)?.maxLeverage
    if (sessLev && sessLev > 0 && BigInt(sessLev) < maxLev) maxLev = BigInt(sessLev)
  }
  return maxLev
}

function positionMarkPrice(pos: FuturePosition): string {
  if (pos.mark_price && pos.mark_price !== '0') return pos.mark_price
  return pos.pair === market.value.pair ? (market.value.mark_price || '0') : '0'
}

function calcLiquidationPrice(pos: FuturePosition): string {
  try {
    if (pos.current_liq_price && BigInt(pos.current_liq_price) > 0n) return pos.current_liq_price
    const qty = BigInt(pos.quantity)
    const entry = BigInt(pos.entry_price)
    const margin = BigInt(pos.effective_margin || pos.margin)
    if (qty <= 0n || entry <= 0n) return '0'
    return calcConservativeLiquidationPriceRaw({
      side: pos.side === 'SHORT' ? 'SHORT' : 'LONG',
      entryPriceRaw: entry,
      quantityRaw: qty,
      marginRaw: margin,
      maintenanceMarginRateBps: maintenanceMarginRateBpsForPos(pos),
    }).toString()
  } catch { return '0' }
}

function calcEffectiveLeverage(pos: FuturePosition): string {
  try {
    const qty = BigInt(pos.quantity)
    const mark = BigInt(positionMarkPrice(pos))
    const margin = BigInt(pos.effective_margin || pos.margin)
    if (margin <= 0n || mark <= 0n) return '--'
    const lev = (qty * mark) / PRICE_SCALE / margin
    return '×' + lev.toString()
  } catch { return '--' }
}

function calcPositionHealthBps(pos: FuturePosition): number {
  try {
    if (pos.health) return Math.max(0, Math.round(Number(pos.health) * 10000))
    const qty = BigInt(pos.quantity)
    const mark = BigInt(positionMarkPrice(pos))
    const margin = BigInt(pos.effective_margin || pos.margin)
    if (qty <= 0n || mark <= 0n || margin <= 0n) return 0
    const notional = (qty * mark) / PRICE_SCALE
    if (notional <= 0n) return 0
    const mm = notional * maintenanceMarginRateBpsForPos(pos) / BPS
    if (mm <= 0n) return 0
    const bps = Number((margin * BPS) / mm)
    return Math.max(0, bps)
  } catch { return 0 }
}

function calcLiqDistanceBps(pos: FuturePosition): number {
  try {
    const mark = BigInt(positionMarkPrice(pos))
    const liq = BigInt(calcLiquidationPrice(pos))
    if (mark <= 0n || liq <= 0n) return 10000
    const diff = mark > liq ? mark - liq : liq - mark
    return Number((diff * BPS) / mark)
  } catch { return 0 }
}

function riskLevel(pos: FuturePosition): 'danger' | 'warn' | 'ok' {
  const health = calcPositionHealthBps(pos)
  const distance = calcLiqDistanceBps(pos)
  if (health <= 10500 || distance <= 100) return 'danger'
  if (health <= 13000 || distance <= 250) return 'warn'
  return 'ok'
}

function riskText(pos: FuturePosition): string {
  const level = riskLevel(pos)
  if (level === 'danger') return ui('接近强平', 'Near liquidation')
  if (level === 'warn') return ui('风险升高', 'Elevated risk')
  return ui('风险正常', 'Normal risk')
}

function formatPercentFromBps(bps: number): string {
  return (bps / 100).toFixed(2) + '%'
}

function formatSignedQuoteAmount(raw: string | undefined, token?: string | number): string {
  return fmtPerpSignedAmt(raw, token)
}

function formatPositionQuote(pos: FuturePosition, raw: string | undefined): string { return formatSignedQuoteAmount(raw, posQuoteToken(pos)) }

function signedRaw(raw?: string): string {
  if (raw === undefined || raw === null) return '--'
  const v = raw.trim()
  if (!/^[+-]?\d+$/.test(v)) return '--'
  try {
    const n = BigInt(v)
    if (n === 0n) return '0'
    return n > 0n ? '+' + n.toString() : n.toString()
  } catch { return '--' }
}

function fundingClass(raw?: string) {
  const v = signedRaw(raw)
  return { 'text-green': v.startsWith('+'), 'text-red': v.startsWith('-') }
}

                                                          
                                     
function calcUnrealizedPnl(pos: FuturePosition): string {
  try {
    if (pos.unrealized_pnl !== undefined) return signedRaw(pos.unrealized_pnl)
    const qty = BigInt(pos.quantity)
    const entry = BigInt(pos.entry_price)
    const mark = BigInt(positionMarkPrice(pos))
    if (qty === 0n) return '0'
    if (qty < 0n || entry <= 0n || mark <= 0n) return '--'
    const pnl = pos.side === 'LONG'
      ? (qty * (mark - entry)) / PRICE_SCALE
      : (qty * (entry - mark)) / PRICE_SCALE
    if (pnl === 0n) return '0'
    return (pnl > 0n ? '+' : '') + pnl.toString()
  } catch { return '--' }
}

                                                               
function calcRoi(pos: FuturePosition): string {
  try {
    const margin = BigInt(pos.margin)
    if (margin <= 0n) return '--'
    const raw = calcUnrealizedPnl(pos)
    if (raw === '--') return '--'
    if (raw === '0') return '0.00%'
    const pnl = BigInt(raw.replace(/^[+]/, ''))
    const bps = (pnl * 10000n) / margin
    if (bps === 0n) return '0.00%'
    const neg = bps < 0n
    const abs = neg ? -bps : bps
    const intp = abs / 100n
    const frac = abs % 100n
    return (neg ? '−' : '+') + intp.toString() + '.' + frac.toString().padStart(2, '0') + '%'
  } catch { return '--' }
}

                                      
function formatSignedBig(v?: string): string {
  return signedRaw(v)
}

function calcGrossRealizedPnl(pos: FuturePosition): string {
  try { return signedRaw((BigInt(pos.realized_pnl || '0') + BigInt(pos.adl_withheld_pnl)).toString()) }
  catch { return '--' }
}

function calcADLWithheldPnl(pos: FuturePosition): string {
  try {
    const amount = BigInt(pos.adl_withheld_pnl)
    return amount > 0n ? `-${amount}` : '0'
  } catch { return '--' }
}

                                                                   
function calcClosedRoi(pos: FuturePosition): string {
  try {
    if (pos.initial_margin === undefined || pos.realized_pnl === undefined) return '--'
    const init = BigInt(pos.initial_margin)
    if (init <= 0n) return '--'
    const pnl = BigInt(pos.realized_pnl)
    const bps = (pnl * 10000n) / init
    if (bps === 0n) return '0.00%'
    const neg = bps < 0n
    const abs = neg ? -bps : bps
    const intp = abs / 100n
    const frac = abs % 100n
    return (neg ? '−' : '+') + intp.toString() + '.' + frac.toString().padStart(2, '0') + '%'
  } catch { return '--' }
}

                                                                        
function calcExitAvgPrice(pos: FuturePosition): string {
  try {
    if (pos.closed_qty === undefined || pos.exit_notional === undefined) return '--'
    const qty = BigInt(pos.closed_qty)
    if (qty <= 0n) return '--'
    const notional = BigInt(pos.exit_notional)
    if (notional < 0n) return '--'
    const price = (notional * PRICE_SCALE) / qty
    return price.toString()
  } catch { return '--' }
}

                                                                                                          
function calcClosedLeverage(pos: FuturePosition): string {
  try {
    const qty = BigInt(pos.max_quantity || pos.closed_qty || '0')
    const entry = BigInt(pos.entry_price)
    const init = BigInt(pos.initial_margin || '0')
    if (init <= 0n || entry <= 0n || qty <= 0n) return '--'
    const lev = (qty * entry) / PRICE_SCALE / init
    return '×' + lev.toString()
  } catch { return '--' }
}

function calcSettledFunding(pos: FuturePosition): string { return signedRaw(pos.settled_funding) }
function calcLastSettledFunding(pos: FuturePosition): string {
  const last = pos.last_settled_funding
  return signedRaw(last !== undefined && last.trim() !== '' ? last : pos.display_funding)
}

function closedSideLabel(pos: FuturePosition): string {
  return pos.side === 'LONG' ? t('futures.long') : t('futures.short')
}

function closedSideTip(pos: FuturePosition): string {
  return pos.side === 'LONG'
    ? t('futures.positions.longSideTip')
    : t('futures.positions.shortSideTip')
}

function closedStatusLabel(pos: FuturePosition): string {
  if (pos.status === 'LIQUIDATED') return t('futures.positions.liquidatedBadge')
  if (pos.status === 'ADL_CLOSED') return t('futures.positions.adlBadge')
  if (pos.status === 'INSURED_DELEVERAGED') return t('futures.positions.insuredDeleverageBadge')
  return t('futures.positions.fullClosed')
}

function closedStatusTip(pos: FuturePosition): string {
  if (pos.status === 'LIQUIDATED') return t('futures.positions.liquidatedBadgeTip')
  if (pos.status === 'ADL_CLOSED') return t('futures.positions.adlBadgeTip')
  if (pos.status === 'INSURED_DELEVERAGED') return t('futures.positions.insuredDeleverageBadgeTip')
  return t('futures.positions.normalCloseBadgeTip')
}

function closedMarginLeverageTip(): string {
  return `${t('futures.positions.positionMarginTip')}\n${t('futures.positions.closedLeverageTip')}`
}

function calcPredictedNextFunding(pos: FuturePosition): string {
  if (!hasUsableFuturePrice.value) return '--'
  try {
    if (pos.pair !== market.value.pair) return '0'
    const qty = BigInt(pos.quantity)
    const mark = BigInt(market.value.mark_price || '0')
    const rateBps = BigInt(market.value.funding_rate_bps || '0')
    if (qty <= 0n || mark <= 0n || rateBps === 0n) return '0'
    const notional = (qty * mark) / PRICE_SCALE
    let funding = (notional * rateBps) / BPS
    if (pos.side === 'LONG') funding = -funding
    return signedRaw(funding.toString())
  } catch { return '0' }
}

function predictedFundingDiag(pos: FuturePosition): string {
  if (!hasUsableFuturePrice.value) return fundingAvailabilityNotice.value
  let notional = '0'
  try {
    notional = ((BigInt(pos.quantity) * BigInt(positionMarkPrice(pos))) / PRICE_SCALE).toString()
  } catch {}
  const base = posBaseToken(pos)
  const quote = posQuoteToken(pos)
  const baseSym = pairTokenMeta(pos.pair).baseSymbol
  const quoteSym = posQuoteSymbol(pos)
  const sideText = pos.side === 'LONG' ? ui('多头', 'Long') : ui('空头', 'Short')
  const qtyText = `${fmtPerpAmt(pos.quantity, base)} ${baseSym}`.trim()
  const markText = formatPositionPrice(pos, positionMarkPrice(pos))
  const notionalText = `${fmtPerpAmt(notional, quote)} ${quoteSym}`.trim()
  const rateText = formatBps(market.value.funding_rate_bps)
  const nextHeight = market.value.next_funding_height ?? '--'
  const predText = `${formatPositionQuote(pos, calcPredictedNextFunding(pos))} ${quoteSym}`.trim()
  const settledText = `${formatPositionQuote(pos, calcSettledFunding(pos))} ${quoteSym}`.trim()

  return [
    t('futures.positions.predictedFundingTip'),
    '',
    ui(`方向：${sideText} · 持仓数量：${qtyText}`, `Side: ${sideText} · Size: ${qtyText}`),
    ui(`持仓价值：约 ${notionalText}（按标记价 ${markText}）`, `Position value: ~${notionalText} (at mark price ${markText})`),
    ui(`当前预测费率：${rateText}（预计区块 #${nextHeight} 结算）`, `Predicted rate: ${rateText} (expected at block #${nextHeight})`),
    ui(`预计下一轮：${predText} · 累计已落账：${settledText}`, `Estimated next round: ${predText} · Settled so far: ${settledText}`),
  ].join('\n')
}

function calcMaxRemovable(pos: FuturePosition): string {
  try {
    const margin = BigInt(pos.margin)
    const rawEff = BigInt(pos.effective_margin || pos.margin)
    const riskMargin = rawEff < margin ? rawEff : margin
    const qty = BigInt(pos.quantity)
    const entry = BigInt(pos.entry_price)
    const mark = BigInt(positionMarkPrice(pos))
    if (qty <= 0n || mark <= 0n || margin <= 0n || riskMargin <= 0n) return '0'

    const notional = (qty * mark) / PRICE_SCALE
    const pnl = pos.side === 'LONG' ? (qty * (mark - entry)) / PRICE_SCALE : (qty * (entry - mark)) / PRICE_SCALE
    const mm = notional * maintenanceMarginRateBpsForPos(pos) / BPS

                                                                                     
                                                                          
                                                                                     
    const maxLev = maxLeverageForPos(pos)
    const reqEntry = calcRequiredMarginRaw(qty, entry, maxLev)
    const reqMark = calcRequiredMarginRaw(qty, mark, maxLev)
    const minMarginByLev = reqEntry > reqMark ? reqEntry : reqMark
    const limit1 = riskMargin - 1n
    const limit2 = riskMargin + pnl - mm - 1n
    const limitLev = riskMargin > minMarginByLev ? riskMargin - minMarginByLev : 0n
    let max = limit1 < limit2 ? limit1 : limit2
    if (limitLev < max) max = limitLev
    if (max < 0n) max = 0n
    return max.toString()
  } catch { return '0' }
}

                             
interface FutureMyOrder {
  order_id: string
  pair: string
  side: string
  price: string
  amount: string
  filled_base: string
  leverage: number
  is_close: boolean
  status: string
  owner: string
  create_height: number
}
const myOrders = ref<FutureMyOrder[]>([])
const myOrdersLoading = ref(false)
const myOrdersError = ref('')
const orderCoverage = ref<OrderHistoryCoverage>({})
const orderNotice = computed(() => orderHistoryNotice(orderCoverage.value, locale.value))
const myOrdersTab = ref<'open' | 'filled' | 'all'>('open')
const copiedOrderId = ref('')
function copyOrderId(id: string) {
  if (!id) return
  navigator.clipboard.writeText(id)
  copiedOrderId.value = id
  setTimeout(() => { if (copiedOrderId.value === id) copiedOrderId.value = '' }, 1500)
}

watch(() => props.defaultNode, (val) => {
  if (val && val !== selectedNode.value) selectedNode.value = val
}, { immediate: true })

const formatPrice = (v: string) => fmtPerpPrice(v, baseAmountToken.value, quoteAmountToken.value)

function formatPositionPrice(pos: FuturePosition, raw: string | undefined): string {
  return fmtPerpPrice(raw, posBaseToken(pos), posQuoteToken(pos))
}

function formatPositionAmount(raw: string | undefined, token: string): string {
  if (raw === undefined || raw === null || !/^\d+$/.test(raw.trim())) return '--'
  return fmtPerpAmt(raw, token)
}

const formatBps = (v?: string) => {
  if (typeof v !== 'string' || !/^-?\d+$/.test(v)) return '--'
  const n = Number(v)
  if (!Number.isFinite(n)) return '--'
  return (n / 100).toFixed(4) + '%'
}

const fundingRateBpsNumber = (v?: string) => {
  const n = parseFloat(v || '0')
  return isNaN(n) ? 0 : n
}

const fundingRateClass = (v?: string) => ({
  'text-green': fundingRateBpsNumber(v) < 0,
  'text-red': fundingRateBpsNumber(v) > 0,
})

const fundingDirectionText = (v?: string) => {
  const n = fundingRateBpsNumber(v)
  if (n > 0) return t('futures.fundingPayLongToShort')
  if (n < 0) return t('futures.fundingPayShortToLong')
  return ''
}

function buildFundingTooltip(kind: 'last' | 'predicted'): string {
  const m = market.value
  const lead = kind === 'last' ? t('futures.lastFundingTip') : t('futures.predictedFundingTip')
  const rule = t('futures.fundingRateTip')
  if (!hasValidMarket.value) return `${lead}\n${rule}`
  if (!hasUsableFuturePrice.value) return `${lead}\n${rule}\n\n${fundingAvailabilityNotice.value}`
  const spotRef = m.spot_ema === undefined ? '--' : formatPrice(m.spot_ema)
  const futRef = m.future_ema === undefined ? '--' : formatPrice(m.future_ema)
  const settled = formatBps(m.settled_funding_rate_bps)
  const live = formatBps(m.funding_rate_bps)
  const interval = m.funding_interval || 10
  const maxPct = ((m.max_funding_rate_bps ?? 75) / 100).toFixed(2).replace(/\.?0+$/, '') + '%'
  const statusLine = kind === 'last'
    ? ui(`上次结算：${settled}（区块 #${m.last_funding_height ?? '--'}）`, `Last settled: ${settled} (block #${m.last_funding_height ?? '--'})`)
    : ui(`预计下次：${live}（区块 #${m.next_funding_height ?? '--'}）`, `Expected next: ${live} (block #${m.next_funding_height ?? '--'})`)
  return [
    lead,
    `${rule} ${ui(`每 ${interval} 块结算一次，单轮上限 ±${maxPct}。`, `Settles every ${interval} blocks, capped at ±${maxPct} per round.`)}`,
    '',
    statusLine,
    ui(`当前平滑参考价：合约 ${futRef} / 现货 ${spotRef}`, `Smoothed reference prices: Perp ${futRef} / Spot ${spotRef}`),
  ].join('\n')
}

const lastFundingTooltip = computed(() => buildFundingTooltip('last'))
const predictedFundingTooltip = computed(() => buildFundingTooltip('predicted'))

function responseError(payload: any, fallback: string): string {
  const message = payload && typeof payload.error === 'string' ? payload.error.trim() : ''
  return message || fallback
}

function validMarket(payload: any, pair: string): payload is MarketInfo {
  return !!payload && typeof payload === 'object' && !Array.isArray(payload)
    && !payload.error && payload.pair === pair
    && ['mark_price', 'spot_price', 'insurance_fund'].every(key =>
      typeof payload[key] === 'string' && /^\d+$/.test(payload[key]))
    && typeof payload.funding_rate_bps === 'string' && /^-?\d+$/.test(payload.funding_rate_bps)
}

                                                                                
                                                                             
function onFuturesPush(data: any) {
  const expectedPair = activeFuturesPair
  if (!expectedPair || activeFuturesNode !== selectedNode.value || expectedPair !== selectedPair.value) return
  if (preview.consume(data, () => refreshSubscription('futures', depthParams(), onFuturesPush))) return
  if (!data || typeof data !== 'object') return

  const invalidResponse = ui('永续行情响应无效', 'Invalid futures market response')
  if (typeof data.error === 'string' && data.error && data.node === undefined && data.pair === undefined) {
    const message = responseError(data, invalidResponse)
    loading.value = false
    futuresSubscriptionTimeout.clear()
    marketError.value = message
    orderbookError.value = message
    tradesError.value = message
    return
  }

  const nodeMatches = data.node === activeFuturesNode
    || (activeFuturesNode === 'auto' && typeof data.node === 'string' && data.node !== '')
  if (!nodeMatches || data.pair !== expectedPair) return

  const advertisedPairs = [data.market?.pair, data.orderbook?.pair]
    .filter((pair): pair is string => typeof pair === 'string' && pair !== '')
  if (advertisedPairs.some(pair => pair !== expectedPair)) return

  loading.value = false
  futuresSubscriptionTimeout.clear()

  if (!Object.prototype.hasOwnProperty.call(data, 'market')) {
    marketError.value = ui('节点未返回永续市场数据', 'The node did not return futures market data')
  } else if (data.market?.error) {
    marketError.value = responseError(data.market, invalidResponse)
  } else if (validMarket(data.market, expectedPair)) {
    const nextSpot = data.market.spot_price
    market.value = data.market
    hasValidMarket.value = true
    marketError.value = ''
    if (nextSpot !== lastObservedSpotPrice) {
      const hadPrev = lastObservedSpotPrice !== ''
      lastObservedSpotPrice = nextSpot
      if (hadPrev && currentOracleFeedId.value && Date.now() - lastOracleHistoryFetchAt >= ORACLE_HISTORY_THROTTLE_MS) {
        void loadOracleFeedHistory(selectedNode.value, currentOracleFeedId.value)
      }
    }
  } else {
    marketError.value = invalidResponse
  }

  if (!Object.prototype.hasOwnProperty.call(data, 'orderbook')) {
    orderbookError.value = ui('节点未返回永续盘口数据', 'The node did not return the futures order book')
  } else if (data.orderbook?.error) {
    orderbookError.value = responseError(data.orderbook, invalidResponse)
  } else if (data.orderbook && typeof data.orderbook === 'object') {
    orderbook.value = {
      pair: data.orderbook.pair || expectedPair,
      bids: Array.isArray(data.orderbook.bids) ? data.orderbook.bids : [],
      asks: Array.isArray(data.orderbook.asks) ? data.orderbook.asks : [],
    }
    orderbookError.value = ''
    scrollAsksToBottom()
  } else {
    orderbookError.value = invalidResponse
  }

  if (!Object.prototype.hasOwnProperty.call(data, 'trades')) {
    tradesError.value = ui('节点未返回永续成交历史', 'The node did not return futures trade history')
  } else if (data.trades?.error) {
    tradesError.value = responseError(data.trades, invalidResponse)
  } else if (Array.isArray(data.trades)) {
    const incoming = data.trades.filter((trade: unknown) => !!trade && typeof trade === 'object') as FutureTradeRecord[]
    recentTrades.value = mergeFutureTradeSnapshots(recentTrades.value, incoming)
    tradesError.value = ''
  } else {
    tradesError.value = invalidResponse
  }
}

function stopFuturesSubscription() {
  activeFuturesPair = ''
  activeFuturesNode = ''
  futuresSubscriptionTimeout.clear()
  unsubscribe('futures', onFuturesPush)
  resetFuturesMarketData()
}

function subscribeFutures() {
  const node = selectedNode.value
  const pair = selectedPair.value
  if (!node || !pair) {
    stopFuturesSubscription()
    return
  }
                                                                              
                                                                         
  if (activeFuturesNode === node && activeFuturesPair === pair) return
  activeFuturesNode = node
  activeFuturesPair = pair
  resetFuturesMarketData(pair)
  loading.value = true
  void loadKLines(node, pair)
  futuresSubscriptionTimeout.restart()
  subscribe('futures', depthParams(), onFuturesPush)
  if (wallet.connected && wallet.address) {
    loadMyPositions()
    loadFutureMyOrders()
    subscribeWalletBalances()
  }
}

function refreshFutures() {
  const node = selectedNode.value
  const pair = selectedPair.value
  if (!node || !pair || activeFuturesNode !== node || activeFuturesPair !== pair) {
    subscribeFutures()
    return
  }
  marketError.value = ''
  orderbookError.value = ''
  tradesError.value = ''
  loading.value = true
  futuresSubscriptionTimeout.restart()
  refreshSubscription('futures', depthParams(), onFuturesPush)
  void loadOracleStatus(node, true)
  if (currentOracleFeedId.value) void loadOracleFeedHistory(node, currentOracleFeedId.value)
}

watch(futuresConnected, ready => {
  if (!activeFuturesNode || !activeFuturesPair) return
  futuresSubscriptionTimeout.clear()
  loading.value = ready
  if (ready) {
                                                                           
    marketError.value = ''
    orderbookError.value = ''
    tradesError.value = ''
    futuresSubscriptionTimeout.restart()
  } else {
    const message = ui('行情连接已断开，正在重新连接', 'Market connection lost; reconnecting')
    marketError.value = message
    orderbookError.value = message
    tradesError.value = message
  }
}, { flush: 'sync' })

function onMyFutureOrdersPush(data: any) {
  if (preview.consume(data)) return
  if (data?.error) {
    myOrdersError.value = data.error
    myOrders.value = []
    orderCoverage.value = {}
  } else {
    const { history_sync, partial, open_orders_unverified, node_orders_unavailable } = data || {}
    orderCoverage.value = { history_sync, partial, open_orders_unverified, node_orders_unavailable }
    const list = (data?.orders || []).slice()
    list.sort((a: any, b: any) => Number(b.create_height || 0) - Number(a.create_height || 0))
    myOrders.value = list
    myOrdersError.value = ''
  }
  myOrdersLoading.value = false
}

function loadFutureMyOrders() {
  orderCoverage.value = {}
  myOrdersError.value = ''
  if (!selectedNode.value || !wallet.connected || !wallet.address) {
    unsubscribe('my_future_orders', onMyFutureOrdersPush)
    myOrders.value = []
    return
  }
  myOrders.value = []
  myOrdersLoading.value = true
  subscribeMyOrders()
}

function subscribeMyOrders() {
  if (!wallet.connected || !wallet.address || !selectedNode.value || !selectedPair.value || pausedByVisibility) return
  subscribe('my_future_orders', {
    node: selectedNode.value, address: wallet.address,
    pair: selectedPair.value, status: myOrdersTab.value,
    include_sessions: '1',
    ...preview.orderParams(),
  }, onMyFutureOrdersPush)
}

watch(myOrdersTab, loadFutureMyOrders)
watch(() => preview.tickets.value.join(), subscribeMyOrders)
watch(() => wallet.address, () => {
  clearWalletBalances()
  marginModal.value.show = false
  loadFutureMyOrders()
  loadClosedPositions()
  subscribeWalletBalances()
  void loadWalletBalances()
  void loadChainSessions()
})
watch([selectedNode, () => wallet.connected], () => { void loadChainSessions() }, { immediate: true })
watch(selectedNode, subscribeWalletBalances)
watch([selectedNode, selectedPair], loadWalletBalances)

function positionsFromResponse(data: any): FuturePosition[] {
  if (Array.isArray(data?.positions)) return data.positions
  return []
}

function cancelClosedPositionsAppend() {
  closedPositionsAppendSeq++
  closedPositionsAppendController?.abort()
  closedPositionsAppendController = null
}

function clearClosedPositions() {
  cancelClosedPositionsAppend()
  unsubscribe('my_closed_positions', onMyClosedPositionsPush)
  closedPositionsSubscriptionTimeout.clear()
  activeClosedPositionsRequest = null
  closedPositionsOwner = ''
  closedPositionsFirstPageReady = false
  closedPositionsHasAppendedPage = false
  closedPositionsLiveHeadIDs = null
  closedPositions.value = []
  closedPositionsHasMore.value = false
  closedPositionsNextCursor.value = ''
  closedPositionsLoading.value = false
  closedPositionsError.value = ''
  closedHistorySync.value = null
}

function clearPositions() {
  openPositions.clear()
  clearClosedPositions()
}

function loadOpenPositions() {
  openPositions.refresh()
}

function nextClosedPositionsRequestID(): string {
  return `${closedPositionsRequestPrefix}-${++closedPositionsReqSeq}`
}

function subscribeClosedPositionsLive(owner: string, showLoading: boolean) {
  const request: ClosedPositionsRequest = {
    id: nextClosedPositionsRequestID(),
    owner,
    source: selectedNode.value,
  }
  activeClosedPositionsRequest = request
  closedPositionsSubscriptionTimeout.clear()
  closedPositionsLoading.value = showLoading
  if (showLoading) closedPositionsSubscriptionTimeout.restart()
  refreshSubscription('my_closed_positions', {
    address: owner,
    status: 'closed',
    cursor: '',
    limit: String(CLOSED_POSITIONS_PAGE_SIZE),
    request_id: request.id,
  }, onMyClosedPositionsPush)
}

function onMyClosedPositionsPush(data: any) {
  const request = activeClosedPositionsRequest
  const context = wallet.connected && wallet.address === closedPositionsOwner
    ? { owner: wallet.address, source: selectedNode.value }
    : null
  if (!request || !context) return
  const isBrokerError = typeof data?.error === 'string' && data.error && data.request_id === undefined
  if (!isBrokerError && !isCurrentClosedPositionResponse(request, data?.request_id, context)) return

  if (data?.history_sync !== undefined || data?.complete_from_height !== undefined) {
    closedHistorySync.value = { status: data?.history_sync, completeFrom: data?.complete_from_height }
  }
  closedPositionsSubscriptionTimeout.clear()
  if (closedPositionsAppendController === null) closedPositionsLoading.value = false
  if (data?.error) {
    closedPositionsError.value = friendlyError(data.error)
    return
  }

  const incoming = positionsFromResponse(data)
  const livePage = reconcileFuturePositionLivePage(closedPositions.value, incoming, closedPositionsLiveHeadIDs)
  closedPositions.value = livePage.positions
  closedPositionsLiveHeadIDs = livePage.headIDs
  if (livePage.headChanged) {
    cancelClosedPositionsAppend()
    closedPositionsHasAppendedPage = false
    closedPositionsLoading.value = false
  }
  if (!closedPositionsHasAppendedPage) {
    closedPositionsNextCursor.value = typeof data.next_cursor === 'string' ? data.next_cursor : ''
    closedPositionsHasMore.value = data.has_more === true && closedPositionsNextCursor.value !== ''
  }
  closedPositionsFirstPageReady = true
  closedPositionsError.value = ''
}

async function loadMoreClosedPositions(owner: string) {
  if (!closedPositionsFirstPageReady || !closedPositionsHasMore.value || closedPositionsLoading.value || !closedPositionsNextCursor.value) return
  cancelClosedPositionsAppend()
  const seq = ++closedPositionsAppendSeq
  const cursor = closedPositionsNextCursor.value
  const controller = new AbortController()
  closedPositionsAppendController = controller
  closedPositionsLoading.value = true
  closedPositionsError.value = ''
  try {
    const data = await fetchClosedFuturePositionsPage(owner, cursor, CLOSED_POSITIONS_PAGE_SIZE, controller.signal)
    if (controller.signal.aborted || seq !== closedPositionsAppendSeq || !wallet.connected || wallet.address !== owner || closedPositionsOwner !== owner) return
    if (data?.history_sync !== undefined || data?.complete_from_height !== undefined) {
      closedHistorySync.value = { status: data.history_sync, completeFrom: data.complete_from_height }
    }
    if (data?.error) {
      closedPositionsError.value = friendlyError(data.error)
      return
    }
    closedPositions.value = mergeFuturePositionPages(closedPositions.value, positionsFromResponse(data))
    closedPositionsHasAppendedPage = true
    closedPositionsNextCursor.value = typeof data?.next_cursor === 'string' ? data.next_cursor : ''
    closedPositionsHasMore.value = data?.has_more === true && closedPositionsNextCursor.value !== ''
    closedPositionsError.value = ''
  } catch (e: any) {
    if (controller.signal.aborted || seq !== closedPositionsAppendSeq || !wallet.connected || wallet.address !== owner || closedPositionsOwner !== owner) return
    closedPositionsError.value = friendlyError(e?.message || e)
  } finally {
    if (closedPositionsAppendController === controller) closedPositionsAppendController = null
    if (seq === closedPositionsAppendSeq) closedPositionsLoading.value = false
  }
}

function loadClosedPositions(append = false) {
  if (!wallet.connected || !wallet.address) {
    if (!append) clearClosedPositions()
    return
  }
  const owner = wallet.address
  if (append) {
    void loadMoreClosedPositions(owner)
    return
  }

                                                                            
                                                                               
  if (closedPositionsOwner === owner && activeClosedPositionsRequest) {
    if (activeClosedPositionsRequest.source === selectedNode.value) return
    closedHistorySync.value = null
    subscribeClosedPositionsLive(owner, false)
    return
  }
  cancelClosedPositionsAppend()
  closedPositionsOwner = owner
  closedPositionsFirstPageReady = false
  closedPositionsHasAppendedPage = false
  closedPositionsLiveHeadIDs = null
  closedPositions.value = []
  closedPositionsHasMore.value = false
  closedPositionsNextCursor.value = ''
  closedPositionsError.value = ''
  closedHistorySync.value = null
  subscribeClosedPositionsLive(owner, true)
}

watch(selectedNode, () => loadClosedPositions(), { flush: 'sync' })

function loadMyPositions() {
  if (!wallet.connected || !wallet.address) {
    clearPositions()
    return
  }
  if (selectedNode.value) {
    loadOpenPositions()
  } else {
    openPositions.clear()
  }
  loadClosedPositions()
}

function openMarginModal(mode: 'add' | 'remove', posId: string, pair: string) {
  const pos = myPositions.value.find(p => p.position_id === posId)
  const kind = pos ? positionOwnerKind(pos) : 'main'
  if (kind === 'session_remote') return
  if (kind === 'closing' && mode === 'remove') return
  marginModal.value = { show: true, mode, posId, pair }
  marginAmount.value = ''
  marginResult.value = ''
  marginResultKind.value = 'success'
  if (mode === 'remove') {
    maxRemovable.value = pos ? calcMaxRemovable(pos) : '0'
  }
}

function marginQuoteToken(): string | number {
  const pos = myPositions.value.find(p => p.position_id === marginModal.value.posId)
  return pos ? posQuoteToken(pos) : pairTokenMeta(marginModal.value.pair).quoteToken
}

const oracleMarketsByPair = shallowRef<Record<string, OracleMarketView>>({})
const oracleMarketList = computed<OracleMarketView[]>(() => Object.values(oracleMarketsByPair.value))
const ethDaiGenesis = GENESIS_ASSET_METADATA.find(a => a.metadata.icon_asset === 'ETH.DAI')!
const ethDaiToken: TokenInfo = { address: ethDaiGenesis.address, type: 'bridged', native_chain: ethDaiGenesis.native_chain, native_contract: ethDaiGenesis.native_contract, ...ethDaiGenesis.metadata }
function oracleBaseTokenInfo(code: string): TokenInfo {
  return { address: code, type: 'oracle', symbol: code, name: code, decimals: 8, metadata: { version: 1, name: code, symbol: code, decimals: 8 } }
}
const ORACLE_STATUS_POLL_MS = 10_000
let oracleStatusController: AbortController | undefined
let oracleStatusReqSeq = 0
let oracleStatusInFlightNode = ''
let lastOracleStatusFetchAt = 0
const oracleStatusSettled = ref(false)
let oracleStatusTimer: ReturnType<typeof setInterval> | null = null

async function loadOracleStatus(node: string, force = false) {
  const loadMarkets = Object.prototype.hasOwnProperty.call(api, 'fetchOracleMarkets') ? api.fetchOracleMarkets : undefined
  if (!node || typeof loadMarkets !== 'function') {
    oracleStatusController?.abort()
    oracleStatusController = undefined
    oracleStatusInFlightNode = ''
    oracleStatusReqSeq++
    oracleMarketsByPair.value = {}
    oracleStatusSettled.value = Boolean(node)
    return
  }
  if (!force && oracleStatusController && oracleStatusInFlightNode === node) return
  oracleStatusController?.abort()
  const controller = new AbortController()
  oracleStatusController = controller
  oracleStatusInFlightNode = node
  const seq = ++oracleStatusReqSeq
  lastOracleStatusFetchAt = Date.now()
  try {
    const mkts = await loadMarkets(node, controller.signal).catch(() => null)
    if (controller.signal.aborted || seq !== oracleStatusReqSeq || node !== selectedNode.value) return
    if (mkts && Array.isArray(mkts.markets)) {
      const map: Record<string, OracleMarketView> = {}
      for (const m of mkts.markets) {
        if (m?.pair) {
          map[m.pair] = m
          if (m.base_code && !isAssetID(m.base_code)) registerAssetDecimals(m.base_code, 8, true)
        }
      }
      oracleMarketsByPair.value = map
                                                                                                                                                    
      const active = mkts.markets.filter(m => m?.pair && !String(m.status || '').includes('DELISTED'))
      if (active.length > 0 && (!selectedPair.value || selectedPair.value.startsWith(`${FB_ASSET_ID}_`))) {
        const preferred = active.find(m => m.base_code === 'BTC') || active[0]
        selectMarket({ pair: preferred.pair, base_token: preferred.base_code, quote_token: preferred.quote_token }, [oracleBaseTokenInfo(preferred.base_code), ethDaiToken])
      }
    }
  } catch {                                         } finally {
    if (seq === oracleStatusReqSeq) {
      oracleStatusController = undefined
      oracleStatusInFlightNode = ''
      if (!controller.signal.aborted && node === selectedNode.value) oracleStatusSettled.value = true
    }
  }
}

watch(selectedNode, (node, prev) => {
  if (prev && prev !== node) {
    oracleMarketsByPair.value = {}
    lastOracleStatusFetchAt = 0
    oracleStatusSettled.value = false
  }
  void loadOracleStatus(node, true)
}, { immediate: true })
onMounted(() => {
  oracleStatusTimer = setInterval(() => {
    if (document.hidden || !selectedNode.value) return
    void loadOracleStatus(selectedNode.value, false)
  }, ORACLE_STATUS_POLL_MS)
})
onUnmounted(() => {
  if (oracleStatusTimer !== null) {
    clearInterval(oracleStatusTimer)
    oracleStatusTimer = null
  }
  oracleStatusController?.abort()
  oracleStatusController = undefined
  oracleStatusInFlightNode = ''
  oracleHistoryController?.abort()
})

const currentOracleMarket = computed(() => selectedPair.value ? oracleMarketsByPair.value[selectedPair.value] : undefined)
const currentOracleFeedId = computed(() => currentOracleMarket.value?.feed_id || '')
const oracleFeedHistory = shallowRef<OracleFeedHistoryPoint[]>([])
const ORACLE_HISTORY_THROTTLE_MS = 10_000
let oracleHistoryController: AbortController | undefined
let oracleHistoryReqSeq = 0
let lastOracleHistoryFetchAt = 0
let lastObservedSpotPrice = ''

async function loadOracleFeedHistory(node: string, feedId: string) {
  const fetchHistory = Object.prototype.hasOwnProperty.call(api, 'fetchOracleFeedHistory')
    ? api.fetchOracleFeedHistory
    : undefined
  if (!node || !feedId || typeof fetchHistory !== 'function') return
  oracleHistoryController?.abort()
  const controller = new AbortController()
  oracleHistoryController = controller
  const seq = ++oracleHistoryReqSeq
  lastOracleHistoryFetchAt = Date.now()
  try {
    const resp = await fetchHistory(node, feedId, 200, controller.signal)
    if (controller.signal.aborted || seq !== oracleHistoryReqSeq || node !== selectedNode.value || feedId !== currentOracleFeedId.value) return
    if (Array.isArray(resp?.points)) oracleFeedHistory.value = resp.points
  } catch {                                                           }
}

watch([selectedNode, currentOracleFeedId], ([node, feedId]) => {
  oracleHistoryController?.abort()
  oracleHistoryReqSeq++
  oracleFeedHistory.value = []
  lastObservedSpotPrice = ''
  lastOracleHistoryFetchAt = 0
  if (node && feedId) void loadOracleFeedHistory(node, feedId)
}, { immediate: true })

const oracleChartPoints = computed<OracleChartPoint[]>(() => {
  const raw = oracleFeedHistory.value
  if (!raw.length) return []
  const base = baseAmountToken.value
  const quote = quoteAmountToken.value
  const out: OracleChartPoint[] = []
  for (const pt of raw) {
    if (!pt?.valid || !(pt.height > 0)) continue
    const price = rawPriceToChartNumber(pt.price_wad, base, quote)
    if (price > 0) out.push({ round: pt.round, height: pt.height, price })
  }
  return out
})
const isEthDaiSettled = computed(() =>
  currentOracleMarket.value?.quote_token === '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f'
  || quoteToken.value === '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f',
)

function oracleStatusBadge(status?: string): { label: string; cls: string } {
  const s = (status || '').replace(/^ORACLE_MARKET_/, '')
  if (s === 'ACTIVE') return { label: 'ACTIVE', cls: 'ok' }
  if (s === 'REDUCE_ONLY') return { label: ui('REDUCE_ONLY 仅减仓', 'REDUCE_ONLY'), cls: 'warn' }
  if (s === 'SETTLED' || s === 'DELISTED') return { label: s, cls: 'danger' }
  return { label: s || 'ACTIVE', cls: 'ok' }
}

function oracleProtectionLabel(reason?: string): string {
  const r = (reason || '').replace(/^ORACLE_PROTECT_/, '')
  const map: Record<string, [string, string]> = {
    COLD_START: ['冷启动保护', 'Cold start protection'],
    FEED_STALE: ['预言机报价过期', 'Oracle feed stale'],
    FEED_DISAGREEMENT: ['验证者报价分歧', 'Feed disagreement'],
    THIN_BOOK_CLOSED: ['休市薄盘熔断', 'Thin-book halt (closed)'],
    MARKET_HALTED: ['治理停牌熔断', 'Governance halt'],
  }
  const pair = map[r]
  return pair ? ui(pair[0], pair[1]) : r
}

type PositionOwnerKind = 'main' | 'session_local' | 'session_remote' | 'closing'
type OrderOwnerKind = 'main' | 'session_local' | 'session_remote'

function positionOwnerKind(pos: FuturePosition): PositionOwnerKind {
  if (!isCanonicalSessionAddress(pos.owner)) return 'main'
  if (pos.session_status === 'closing' || chainSessionsByAddr.value[pos.owner]?.status === 'closing') return 'closing'
  return findLocalSessionByAddress(wallet.address, pos.owner) ? 'session_local' : 'session_remote'
}

function orderOwnerKind(owner?: string): OrderOwnerKind {
  if (!owner || !isCanonicalSessionAddress(owner)) return 'main'
  return findLocalSessionByAddress(wallet.address, owner) ? 'session_local' : 'session_remote'
}

const marginModalPosKind = computed<PositionOwnerKind>(() => {
  const pos = myPositions.value.find(p => p.position_id === marginModal.value.posId)
  return pos ? positionOwnerKind(pos) : 'main'
})

async function closePosition(pos: FuturePosition): Promise<boolean> {
  if (!wallet.connected || !walletAvailable()) return false
  const kind = positionOwnerKind(pos)
  if (kind === 'session_remote') {
    closeResult.value = ui(
      '该仓位属于本页未载入的快捷账户，请前往「我的资产 → 免弹窗快捷交易」停用后，再由主钱包接管平仓。',
      'This position belongs to a quick-trade account not loaded in this tab. Disable it in My Assets → One-Click Trading to close with your main wallet.',
    )
    return false
  }
  const oppSide = pos.side === 'LONG' ? 'SELL' : 'BUY'
  const mark = positionMarkPrice(pos) !== '0' ? positionMarkPrice(pos) : '1'
  try {
    if (kind === 'session_local') {
      const sess = findLocalSessionByAddress(wallet.address, pos.owner)
      if (!sess) return false
      await preview.track(sendSessionKeyTransaction(selectedNode.value, sess, {
        kind: 'future_order',
        pair: pos.pair,
        side: oppSide,
        quantity: pos.quantity,
        price: mark,
        leverage: 1,
        isMarket: true,
        isClose: true,
        closePositionId: pos.position_id,
      }))
    } else {
                                                                           
      await preview.track(sendWalletTransaction(selectedNode.value, {
        type: 'future_order',
        side: oppSide,
        pair: pos.pair,
        price: mark,
        amount: pos.quantity,
        leverage: '1',
        isMarket: true,
        isClose: true,
        closePositionId: pos.position_id,
      }))
    }
    return true
  } catch (e: any) {
    closeResult.value = transactionError(e)
    return false
  }
}

const pendingClosePosId = ref('')
let pendingCloseTimer: ReturnType<typeof setTimeout> | undefined
function clearPendingClose() {
  pendingClosePosId.value = ''
  if (pendingCloseTimer !== undefined) { clearTimeout(pendingCloseTimer); pendingCloseTimer = undefined }
}
function requestInlineClose(pos: FuturePosition) {
  clearPendingClose()
  pendingClosePosId.value = pos.position_id
  pendingCloseTimer = setTimeout(() => clearPendingClose(), 5000)
}
function closeEstimateText(pos: FuturePosition): string {
  if (pos.pair !== selectedPair.value || !liveFutureBook.value) return ''
  const levels = pos.side === 'LONG' ? bidsAgg.value : asksAgg.value
  if (!levels.length) return ui('对手盘无挂单', 'No book depth')
  try {
    const qty = BigInt(pos.quantity)
    const fill = estimateMarketFill(levels, qty)
    if (fill.filled <= 0n) return ui('对手盘无挂单', 'No book depth')
    return `≈${formatPrice(fill.averagePrice.toString())}`
  } catch { return '' }
}

async function handleClose(pos: FuturePosition) {
  clearPendingClose()
  closingId.value = pos.position_id
  closeResult.value = ''
  const ok = await closePosition(pos)
  closingId.value = ''
  if (ok) setTimeout(() => { loadMyPositions(); loadWalletBalances(); void loadChainSessions() }, 1500)
}
onUnmounted(clearPendingClose)

const cancellingOrderId = ref('')
const cancelOrderResult = ref('')

async function cancelFutureOrder(order: FutureMyOrder) {
  if (orderCoverage.value.open_orders_unverified || order.status !== 'open' || !wallet.connected || !walletAvailable()) return
  cancellingOrderId.value = order.order_id
  cancelOrderResult.value = ''
  try {
                                                                                                                      
    if (isCanonicalSessionAddress(order.owner)) {
      const sess = findLocalSessionByAddress(wallet.address, order.owner)
      if (!sess) {
        cancelOrderResult.value = ui(
          '该挂单属于本页未载入的快捷账户，请前往「我的资产 → 免弹窗快捷交易」停用该账户（停用将自动撤单）。',
          'This order belongs to a quick-trade account not loaded in this tab. Disable it in My Assets → One-Click Trading to cancel all orders automatically.',
        )
        return
      }
      await preview.track(sendSessionKeyTransaction(selectedNode.value, sess, {
        kind: 'future_order_cancel',
        orderId: order.order_id,
      }))
    } else {
      await preview.track(sendWalletTransaction(selectedNode.value, {
        type: 'future_order_cancel',
        orderId: order.order_id,
      }))
    }
    setTimeout(() => { loadFutureMyOrders(); loadWalletBalances(); void loadChainSessions() }, 1500)
  } catch (e: any) {
    cancelOrderResult.value = transactionError(e)
  } finally {
    cancellingOrderId.value = ''
  }
}

function cancelFutureOrderById(orderId: string) {
  const target = myOrders.value.find(o => o.order_id === orderId && o.status === 'open')
  if (target) void cancelFutureOrder(target)
}

async function handleCloseAll() {
  const closeable = myPositions.value.filter(p => positionOwnerKind(p) !== 'session_remote')
  if (!closeable.length) {
    if (myPositions.value.length) {
      closeResult.value = ui('当前仓位均属于本页未载入的快捷账户，请前往「我的资产 → 免弹窗快捷交易」停用后由主钱包接管平仓。', 'All positions belong to quick-trade accounts not loaded in this tab. Disable them in My Assets → One-Click Trading first.')
    }
    return
  }
  if (!confirm(t('futures.positions.confirmCloseAll', { n: closeable.length }))) return
  const owner = wallet.address
  const node = selectedNode.value
  closeAllLoading.value = true
  closeResult.value = ''
  for (const pos of closeable) {
    if (wallet.address !== owner || selectedNode.value !== node) break
    closingId.value = pos.position_id
    const accepted = await closePosition(pos)
    if (!accepted) break
  }
  closingId.value = ''
  closeAllLoading.value = false
  setTimeout(() => { loadMyPositions(); loadWalletBalances(); void loadChainSessions() }, 1500)
}

async function submitMargin() {
  if (!wallet.connected || !walletAvailable() || !marginAmount.value) return
  const pos = myPositions.value.find(p => p.position_id === marginModal.value.posId)
  const kind = pos ? positionOwnerKind(pos) : 'main'
  if (kind === 'session_remote') return
  if (kind === 'closing' && marginModal.value.mode === 'remove') return
  marginLoading.value = true
  marginResult.value = ''
  try {
    const rawAmt = toRawAmt(cleanNumberInput(marginAmount.value), marginQuoteToken())
    if (kind === 'session_local' && pos) {
      const sess = findLocalSessionByAddress(wallet.address, pos.owner)
      if (!sess) throw new Error(ui('本页未载入快捷交易密钥。', 'Quick-trade key not loaded in this tab.'))
      await sendSessionKeyTransaction(selectedNode.value, sess, {
        kind: marginModal.value.mode === 'add' ? 'future_add_margin' : 'future_remove_margin',
        positionId: marginModal.value.posId,
        amount: rawAmt,
      })
    } else {
                                                                                        
      const txType = marginModal.value.mode === 'add' ? 'future_add_margin' : 'future_remove_margin'
      await sendWalletTransaction(selectedNode.value, {
        type: txType,
        positionId: marginModal.value.posId,
        amount: rawAmt,
      })
    }
    marginResultKind.value = 'success'
    marginResult.value = `${marginModal.value.mode === 'add' ? t('futures.margin.add') : t('futures.margin.remove')} ${t('trading.submitted')}`
    setTimeout(() => { loadMyPositions(); loadWalletBalances(); void loadChainSessions(); marginModal.value.show = false }, 1500)
  } catch (e: any) {
    marginResultKind.value = 'error'
    marginResult.value = transactionError(e)
  } finally {
    marginLoading.value = false
  }
}

const VISIBILITY_UNSUB_DELAY_MS = 30_000
let visibilityTimer: ReturnType<typeof setTimeout> | null = null
let pausedByVisibility = false

function clearVisibilityTimer() {
  if (visibilityTimer !== null) {
    clearTimeout(visibilityTimer)
    visibilityTimer = null
  }
}

function handleVisibilityChange() {
  if (document.hidden) {
    clearVisibilityTimer()
    visibilityTimer = setTimeout(() => {
      visibilityTimer = null
      if (!document.hidden) return
      pausedByVisibility = true
      futuresSubscriptionTimeout.clear()
      unsubscribe('futures', onFuturesPush)
      unsubscribe('my_future_orders', onMyFutureOrdersPush)
      closedPositionsSubscriptionTimeout.clear()
      unsubscribe('my_closed_positions', onMyClosedPositionsPush)
      unsubscribe('account', onAccountPush)
      openPositions.clear()
    }, VISIBILITY_UNSUB_DELAY_MS)
  } else {
    clearVisibilityTimer()
    if (selectedNode.value && Date.now() - lastOracleStatusFetchAt >= ORACLE_STATUS_POLL_MS) {
      void loadOracleStatus(selectedNode.value, false)
    }
    if (!pausedByVisibility) return
    pausedByVisibility = false
    const node = selectedNode.value
    const pair = selectedPair.value
    if (node && pair) {
      activeFuturesNode = node
      activeFuturesPair = pair
      loading.value = true
      futuresSubscriptionTimeout.restart()
      subscribe('futures', depthParams(), onFuturesPush)
      void loadKLines(node, pair)
      if (currentOracleFeedId.value) void loadOracleFeedHistory(node, currentOracleFeedId.value)
    }
    if (wallet.connected && wallet.address) {
      if (node) {
        openPositions.refresh()
        loadFutureMyOrders()
        subscribeWalletBalances()
        void loadChainSessions()
      }
      if (closedPositionsOwner === wallet.address && activeClosedPositionsRequest) {
        subscribeClosedPositionsLive(wallet.address, false)
      } else {
        loadClosedPositions()
      }
    }
  }
}

onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  if (wallet.connected && wallet.address) void loadClosedPositions()
})

watch(selectedPair, (pair) => {
  if (pair) rememberFuturesPair(pair)
  subscribeFutures()
})

watch(selectedNode, async (node, previous, onCleanup) => {
  if (previous) stopFuturesSubscription()
  currentMarket.value = null
  selectedPair.value = ''
  marketTokens.value = []
  listedAssets.value = null
  customBaseToken.value = ''
  customQuoteToken.value = ''
  marketView.value = 'hot'
  const remembered = pairAssets(storedFuturesPair())
  if (node && remembered && !isAssetID(remembered.base) && isAssetID(remembered.quote)) {
    registerAssetDecimals(remembered.base, 8, true)
    selectMarket({ pair: `${remembered.base}_${remembered.quote}`, base_token: remembered.base, quote_token: remembered.quote }, [oracleBaseTokenInfo(remembered.base), ethDaiToken])
    restoringPair.value = false
    return
  }
  restoringPair.value = Boolean(node && remembered)
  if (!node || !remembered) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const row = await fetchMarketOrientation(node, remembered.base, remembered.quote, controller.signal)
    if (!controller.signal.aborted && !selectedPair.value && marketView.value === 'hot') selectMarket(row, row.tokens)
  } catch {
                                                                                                      
  } finally {
    if (!controller.signal.aborted) restoringPair.value = false
  }
}, { immediate: true })

onUnmounted(() => {
  chainSessionsController?.abort()
  clearVisibilityTimer()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  stopFuturesSubscription()
  unsubscribe('my_future_orders', onMyFutureOrdersPush)
  openPositions.dispose()
  cancelClosedPositionsAppend()
  unsubscribe('my_closed_positions', onMyClosedPositionsPush)
  closedPositionsSubscriptionTimeout.clear()
  activeClosedPositionsRequest = null
  unsubscribe('account', onAccountPush)
})

                             
type OrderSide = 'BUY' | 'SELL'
const orderType = ref<'limit' | 'market'>('limit')
const isMarketOrder = computed(() => orderType.value === 'market')
const orderSide = ref<OrderSide>('BUY')
const orderPrice = ref('')
const orderAmount = ref('')
watch(selectedPair, () => {
  orderPrice.value = ''
  orderAmount.value = ''
})
const orderLeverage = ref('10')
const orderLoading = ref(false)
const feesExpanded = ref(false)
const orderResult = ref('')
const orderResultKind = ref<'success' | 'error' | 'info'>('info')
const orderStep = ref<'idle' | 'signing' | 'submitted'>('idle')
const RUNTIME_FEE_RAW = '1000'
const FUTURE_TAKER_FEE_BPS = 5n
const FUTURE_MAKER_REBATE_BPS = 3n
const REFEREE_DISCOUNT_BPS = 1000n
const REFERRER_REBATE_BPS = 2000n

function cleanNumberInput(value: string): string {
  const text = String(value || '0').trim()
  return /^\d{1,3}(?:,\d{3})+(?:\.\d*)?$/.test(text) ? text.replace(/,/g, '') : text
}

function inputAmount(raw: string | number | bigint | undefined | null, token?: string | number): string {
  return fmtAmt(raw, token).replace(/,/g, '')
}

function inputPrice(raw: string | number | bigint | undefined | null): string {
  return fmtPairPrice(raw, baseAmountToken.value, quoteAmountToken.value).replace(/,/g, '')
}

function parsePositiveRaw(value: string, token?: string | number): bigint {
  try { return BigInt(toRawAmt(cleanNumberInput(value), token)) } catch { return 0n }
}

function parsePositivePriceRaw(value: string): bigint {
  try { return BigInt(toPairPriceRaw(cleanNumberInput(value), baseAmountToken.value, quoteAmountToken.value)) } catch { return 0n }
}

function normalizedLeverage(): bigint {
  const n = Math.floor(Number(orderLeverage.value || '1'))
  const maxLev = market.value.max_leverage || 100
  return BigInt(Math.max(1, Math.min(maxLev, Number.isFinite(n) ? n : 1)))
}

const bestAskRaw = computed(() => asksRawAgg.value[0]?.price || '')
const bestBidRaw = computed(() => bidsRawAgg.value[0]?.price || '')
const orderPriceRaw = computed(() => parsePositivePriceRaw(orderPrice.value))
const orderAmountRaw = computed(() => parsePositiveRaw(orderAmount.value, baseAmountToken.value))
const showOrderEstimate = computed(() => orderAmountRaw.value > 0n && (isMarketOrder.value || orderPriceRaw.value > 0n))
const selectedMarketSnapshot = computed(() => hasValidMarket.value && market.value.pair === selectedPair.value && activeFuturesNode === selectedNode.value
  ? market.value : null)
const liveMarketSnapshot = computed(() =>
  futuresConnected.value && !loading.value && !marketError.value ? selectedMarketSnapshot.value : null,
)
const liveFutureBook = computed(() =>
  futuresConnected.value && !loading.value && !orderbookError.value && orderbook.value.pair === selectedPair.value && activeFuturesNode === selectedNode.value,
)
const latestFutureTradeRaw = computed(() =>
  futuresConnected.value && !loading.value && !marketError.value && Boolean(selectedPair.value) && activeFuturesNode === selectedNode.value
    ? latestTradePriceRaw(recentTrades.value, klineBuckets.value)
    : 0n,
)
const futureReferencePrice = computed(() => resolveFutureReferencePrice({
  side: orderSide.value,
  markPriceRaw: liveMarketSnapshot.value?.mark_price,
  bestBidRaw: liveFutureBook.value ? bestBidRaw.value : '',
  bestAskRaw: liveFutureBook.value ? bestAskRaw.value : '',
  futurePriceRaw: liveMarketSnapshot.value?.future_price,
  lastTradeRaw: latestFutureTradeRaw.value,
  spotPriceRaw: liveMarketSnapshot.value?.spot_price,
}))
const limitPriceDeviation = computed(() => evaluateLimitPriceDeviation(
  orderSide.value,
  !isMarketOrder.value && orderPrecisionAvailable.value ? orderPriceRaw.value : 0n,
  futureReferencePrice.value,
))
const limitPriceWarningText = computed(() => {
  const dev = limitPriceDeviation.value
  if (dev.level === 'none' || !dev.reference) return ''
  const key = dev.direction === 'below'
    ? (dev.level === 'confirm' ? 'trading.priceGuard.confirmSell' : 'trading.priceGuard.warnSell')
    : (dev.level === 'confirm' ? 'trading.priceGuard.confirmBuy' : 'trading.priceGuard.warnBuy')
  return t(key, {
    deviation: dev.deviationText,
    source: t(`trading.priceGuard.source.${dev.reference.source}`),
    refPrice: `${fmtPerpPrice(dev.reference.priceRaw, baseAmountToken.value, quoteAmountToken.value)} ${quoteSymbol.value}`.trim(),
  })
})
const marketMarkRaw = computed(() => {
  if (!liveMarketSnapshot.value) return 0n
  return BigInt(liveMarketSnapshot.value.mark_price)
})
const opposingLevels = computed(() => {
  if (!futuresConnected.value || loading.value || orderbookError.value || orderbook.value.pair !== selectedPair.value || activeFuturesNode !== selectedNode.value) return []
  return orderSide.value === 'BUY' ? asksRawAgg.value : bidsRawAgg.value
})
const marketFill = computed(() => estimateMarketFill(opposingLevels.value, orderAmountRaw.value))
const orderNotionalRaw = computed(() => {
  if (isMarketOrder.value) return marketFill.value.quote
  try { return orderPriceRaw.value > 0n && orderAmountRaw.value > 0n ? (orderPriceRaw.value * orderAmountRaw.value) / PRICE_SCALE : 0n } catch { return 0n }
})
const requiredMarginRaw = computed(() => {
  const lev = normalizedLeverage()
  if (isMarketOrder.value) return calcRequiredMarginRaw(orderAmountRaw.value, marketMarkRaw.value, lev)
  return calcRequiredMarginRaw(orderAmountRaw.value, orderPriceRaw.value, lev)
})
const hasEnoughMargin = computed(() => requiredMarginRaw.value <= BigInt(quoteAvailableRaw.value || '0'))
const orderValidation = computed(() => {
  if (!wallet.connected) return ui('请先连接钱包。', 'Connect wallet first.')
  if (!walletAvailable()) return ui('钱包不可用，请重新连接。', 'Wallet is unavailable. Reconnect and retry.')
  if (!selectedPair.value) return ui('请先选择交易对。', 'Select a trading pair first.')
  if (!orderPrecisionAvailable.value) return ui('资产精度未配置，暂不能下单。', 'Asset precision is not configured. Orders are unavailable.')
  const om = currentOracleMarket.value
  if (om) {
    const st = (om.status || '').replace(/^ORACLE_MARKET_/, '').toUpperCase()
    if (st === 'SETTLED' || st === 'DELISTED') {
      return ui('该市场已结算或下架，已停止委托（仍可撤单与追加保证金）。', 'This market is settled or delisted; new orders are disabled (cancel and add margin remain available).')
    }
    if (st === 'REDUCE_ONLY') {
      return ui('该市场处于仅减仓（REDUCE_ONLY）模式，禁止开新仓（仍可平仓、撤单与追加保证金）。', 'This market is in REDUCE_ONLY mode; new orders are disabled (close, cancel, and add margin remain available).')
    }
    if (om.halted_by_gov) {
      return ui('该市场已由治理熔断停牌，暂禁新委托（仍可撤单与追加保证金）。', 'This market is halted by governance; new orders are disabled (cancel and add margin remain available).')
    }
    const prot = (om.protection || '').replace(/^ORACLE_PROTECT_/, '').toUpperCase()
    if (prot && prot !== 'NONE') {
      return ui(`市场处于保护态（${oracleProtectionLabel(om.protection)}），暂禁新委托（仍可撤单与追加保证金）。`, `Market is in protection mode (${oracleProtectionLabel(om.protection)}); new orders are disabled (cancel and add margin remain available).`)
    }
  }
  if (selectedMarketSnapshot.value) {
    const spot = BigInt(selectedMarketSnapshot.value.spot_price || '0')
    const mark = BigInt(selectedMarketSnapshot.value.mark_price || '0')
    if (om ? (spot <= 0n && mark <= 0n) : spot === 0n) {
      return om
        ? ui('该预言机市场暂无有效的参考价格（标记价/指数价），暂不能下单。', 'A valid mark or index price is required before placing an order for this oracle market.')
        : ui('该交易对需要先有有效的现货成交价，才能提交合约委托。', 'A valid spot trade price is required before placing a perpetual order for this pair.')
    }
  }
  if (isMarketOrder.value) {
    if (marketMarkRaw.value <= 0n) return ui('当前交易对暂无有效标记价。', 'A valid mark price is unavailable for this market.')
    if (!opposingLevels.value.length) return ui('对手盘暂无可成交挂单。', 'There are no orders on the opposite side.')
  } else if (orderPriceRaw.value <= 0n) return ui('请输入有效价格。', 'Enter a valid price.')
  if (orderAmountRaw.value <= 0n) return ui('请输入有效数量。', 'Enter a valid amount.')
  if (isMarketOrder.value && orderAmountRaw.value * marketMarkRaw.value < PRICE_SCALE) {
    return ui('按标记价计算，委托金额低于报价资产的一个最小单位。', 'At the mark price, the order value is below one quote-asset base unit.')
  }
  if (!hasEnoughMargin.value) return ui(`可用 ${quoteSymbol.value} 不足，请减少数量、降低杠杆占用或充值。`, `Insufficient ${quoteSymbol.value}. Reduce amount or deposit more.`)
  if (useFutureSession.value && activeSessionChainRecord.value && activeSessionFbRaw.value < BigInt(RUNTIME_FEE_RAW)) {
    return ui('快捷账户手续费 FB 不足（低于 0.00001 FB），请先转入 FB。', 'Quick-trade gas FB is below 0.00001 FB. Fund FB first.')
  }
  if (isIsolatedMultiPosMode.value && sameSideOpenCount.value >= MAX_OPEN_POSITIONS_PER_MARKET) {
    return ui(`当前市场同方向独立仓位已达 ${MAX_OPEN_POSITIONS_PER_MARKET} 笔上限，请先平仓后再开新仓。`, `Open position limit (${MAX_OPEN_POSITIONS_PER_MARKET}) reached for this side. Close a position first.`)
  }
  return ''
})

const MAX_OPEN_POSITIONS_PER_MARKET = 100
const isIsolatedMultiPosMode = computed(() =>
  Boolean(currentOracleMarket.value) || isEthDaiSettled.value || myPositions.value.some(p => (p.fifo_seq ?? 0) > 0),
)
const sameSideOpenCount = computed(() => {
  const targetSide = orderSide.value === 'BUY' ? 'LONG' : 'SHORT'
  return myPositions.value.filter(p => p.pair === selectedPair.value && p.side === targetSide).length
})
const sameSideExistingPos = computed(() => {
  const targetSide = orderSide.value === 'BUY' ? 'LONG' : 'SHORT'
  return myPositions.value.find(p => p.pair === selectedPair.value && p.side === targetSide)
})

const estimatedLiqPrice = computed(() => {
  try {
    const price = isMarketOrder.value ? marketFill.value.averagePrice : orderPriceRaw.value
    const qty = orderAmountRaw.value
    const lev = normalizedLeverage()
    if (price <= 0n || lev <= 0n) return '0'
    const effQty = qty > 0n ? qty : PRICE_SCALE
    const addMargin = qty > 0n ? calcRequiredMarginRaw(qty, price, lev) : calcRequiredMarginRaw(PRICE_SCALE, price, lev)
    const existing = !isIsolatedMultiPosMode.value && qty > 0n ? sameSideExistingPos.value : undefined
    const projected = existing
      ? mergeProjectedPosition({
          existingQtyRaw: BigInt(existing.quantity || '0'),
          existingEntryPriceRaw: BigInt(existing.entry_price || '0'),
          existingMarginRaw: BigInt(existing.effective_margin || existing.margin || '0'),
          addQtyRaw: effQty,
          addPriceRaw: price,
          addMarginRaw: addMargin,
        })
      : { quantityRaw: effQty, entryPriceRaw: price, marginRaw: addMargin }
    return calcConservativeLiquidationPriceRaw({
      side: orderSide.value === 'BUY' ? 'LONG' : 'SHORT',
      entryPriceRaw: projected.entryPriceRaw,
      quantityRaw: projected.quantityRaw,
      marginRaw: projected.marginRaw,
      maintenanceMarginRateBps: maintenanceMarginRateBps(),
    }).toString()
  } catch { return '0' }
})

const estimatedLiqDistanceBps = computed(() => {
  const liq = BigInt(estimatedLiqPrice.value || '0')
  const ref = marketMarkRaw.value > 0n ? marketMarkRaw.value : (isMarketOrder.value ? marketFill.value.averagePrice : orderPriceRaw.value)
  return priceDistanceBps(liq, ref)
})

const futureFeePreview = computed(() => previewFutureOrderFee({
  side: orderSide.value === 'BUY' ? 'LONG' : 'SHORT',
  orderKind: isMarketOrder.value ? 'market' : 'limit',
  priceRaw: isMarketOrder.value ? marketFill.value.averagePrice : orderPriceRaw.value,
  qtyRaw: orderAmountRaw.value,
  bestBidRaw: liveFutureBook.value && bestBidRaw.value && /^\d+$/.test(bestBidRaw.value) ? BigInt(bestBidRaw.value) : null,
  bestAskRaw: liveFutureBook.value && bestAskRaw.value && /^\d+$/.test(bestAskRaw.value) ? BigInt(bestAskRaw.value) : null,
  quoteToken: quoteAmountToken.value,
  quoteSymbol: quoteSymbol.value,
}))

const futureChartPriceLines = computed<ChartPriceLine[]>(() => {
  if (!wallet.connected || !selectedPair.value) return []
  const lines: ChartPriceLine[] = []
  let renderedPositions = 0
  for (const pos of myPositions.value) {
    if (pos.pair !== selectedPair.value) continue
    if (renderedPositions >= 10) break
    renderedPositions++
    const isLong = pos.side === 'LONG'
    const entryNum = rawPriceToChartNumber(pos.entry_price, baseAmountToken.value, quoteAmountToken.value)
    if (entryNum > 0) {
      lines.push({
        id: `fut-entry-${pos.position_id}`,
        kind: 'entry',
        price: entryNum,
        label: `${isLong ? ui('多仓均价', 'Long Entry') : ui('空仓均价', 'Short Entry')} ${fmtPerpAmt(pos.quantity, baseAmountToken.value)}`,
        priceText: formatPrice(pos.entry_price),
        color: isLong ? '#22c55e' : '#f97316',
        dashed: false,
      })
    }
    const liqRaw = calcLiquidationPrice(pos)
    const liqNum = rawPriceToChartNumber(liqRaw, baseAmountToken.value, quoteAmountToken.value)
    if (liqNum > 0) {
      lines.push({
        id: `fut-liq-${pos.position_id}`,
        kind: 'liq',
        price: liqNum,
        label: isLong ? ui('多仓强平', 'Long Liq') : ui('空仓强平', 'Short Liq'),
        priceText: formatPrice(liqRaw),
        color: '#ef4444',
        dashed: true,
      })
    }
  }
  if (!orderCoverage.value.open_orders_unverified) {
    for (const o of myOrders.value) {
      if (o.status !== 'open' || o.pair !== selectedPair.value) continue
      const priceNum = rawPriceToChartNumber(o.price, baseAmountToken.value, quoteAmountToken.value)
      if (priceNum <= 0) continue
      const isBuy = (o.side || '').toUpperCase() === 'BUY'
      lines.push({
        id: `fut-order-${o.order_id}`,
        kind: 'order',
        price: priceNum,
        label: `${isBuy ? ui('买单', 'Bid') : ui('卖单', 'Ask')} ${fmtPerpAmt(o.amount, baseAmountToken.value)}`,
        priceText: formatPrice(o.price),
        color: isBuy ? '#10b981' : '#f43f5e',
        dashed: true,
        orderId: o.order_id,
        cancelling: cancellingOrderId.value === o.order_id,
      })
    }
  }
  return lines
})

const orderSummaryRows = computed(() => [
  { label: ui('方向', 'Side'), value: `${orderSide.value === 'BUY' ? ui('开多', 'Long') : ui('开空', 'Short')} ${selectedPairDisplay.value}`.trim() },
  { label: ui('数量', 'Amount'), value: `${orderPrecisionAvailable.value && orderAmountRaw.value > 0n ? fmtPerpAmt(orderAmountRaw.value, baseAmountToken.value) : (orderAmount.value || '--')} ${baseSymbol.value}` },
  ...(isMarketOrder.value ? [
    { label: ui('可见盘口预计成交量', 'Est. fill at visible depth'), value: orderPrecisionAvailable.value ? `${fmtPerpAmt(marketFill.value.filled, baseAmountToken.value)} ${baseSymbol.value}` : '--' },
    { label: ui('预计成交均价', 'Est. average fill price'), value: marketFill.value.filled > 0n ? `${formatPrice(marketFill.value.averagePrice.toString())} ${quoteSymbol.value}` : '--' },
  ] : []),
  { label: isMarketOrder.value ? ui('预计成交金额', 'Est. fill value') : ui('名义价值', 'Notional'), value: formatQuoteFee(orderNotionalRaw.value) },
  { label: isMarketOrder.value ? ui('按标记价预冻结保证金', 'Margin reserved at mark price') : ui('占用保证金', 'Initial Margin'), value: isMarketOrder.value && marketMarkRaw.value <= 0n ? '--' : formatQuoteFee(requiredMarginRaw.value) },
  { label: ui('预估强平价', 'Est. Liq Price'), value: orderPrecisionAvailable.value && (!isMarketOrder.value || marketFill.value.filled > 0n) ? `${formatPrice(estimatedLiqPrice.value)} ${quoteSymbol.value}` : '--' },
  { label: ui('预测资金费', 'Predicted Funding'), value: hasUsableFuturePrice.value ? (fundingDirectionText(market.value.funding_rate_bps) || ui('暂无方向', 'Flat')) : '--' },
])

function calcBps(raw: bigint, bps: bigint): bigint {
  return raw > 0n ? (raw * bps) / BPS : 0n
}

function formatQuoteFee(raw: bigint): string {
  if (!orderPrecisionAvailable.value) return '--'
  return `${fmtPerpAmt(raw, quoteAmountToken.value)} ${quoteSymbol.value}`
}

const runtimeFeeLabel = computed(() => ui(`${RUNTIME_FEE_RAW} 最小单位 (${fmtAmt(RUNTIME_FEE_RAW, FB_ASSET_ID)} FB)`, `${RUNTIME_FEE_RAW} min-unit (${fmtAmt(RUNTIME_FEE_RAW, FB_ASSET_ID)} FB)`))

function formatPercent(value: number): string {
  return `${value.toFixed(4).replace(/\.?0+$/, '')}%`
}

function formatBpsRate(bps: bigint): string {
  return `${bps.toString()} bps = ${formatPercent(Number(bps) / 100)}`
}

function formatSplitRate(baseFeeBps: bigint, splitBps: bigint): string {
  return formatPercent((Number(baseFeeBps) * Number(splitBps)) / Number(BPS) / 100)
}

const futureTakerFeeRaw = computed(() => calcBps(orderNotionalRaw.value, FUTURE_TAKER_FEE_BPS))
const futureMakerRebateRaw = computed(() => (futureTakerFeeRaw.value * FUTURE_MAKER_REBATE_BPS) / FUTURE_TAKER_FEE_BPS)
const futureFeeRows = computed(() => {
  const taker = futureTakerFeeRaw.value
  const makerRebate = futureMakerRebateRaw.value
  const chargedSplitBps = BPS - REFEREE_DISCOUNT_BPS
  const takerDiscounted = calcBps(taker, chargedSplitBps)
  const takerRebate = calcBps(taker, REFERRER_REBATE_BPS)
  const withRefMakerRebate = takerDiscounted > 0n
    ? (makerRebate > takerDiscounted - takerRebate ? (takerDiscounted > takerRebate ? takerDiscounted - takerRebate : 0n) : makerRebate)
    : 0n
  const takerInsurance = takerDiscounted > takerRebate + withRefMakerRebate ? takerDiscounted - takerRebate - withRefMakerRebate : 0n
  const noRefInsurance = taker > makerRebate ? taker - makerRebate : 0n
  const takerRate = formatBpsRate(FUTURE_TAKER_FEE_BPS)
  const makerRebateRate = formatBpsRate(FUTURE_MAKER_REBATE_BPS)
  const takerChargedRate = formatSplitRate(FUTURE_TAKER_FEE_BPS, chargedSplitBps)
  const takerRebateRate = formatSplitRate(FUTURE_TAKER_FEE_BPS, REFERRER_REBATE_BPS)
  return [
    {
      label: ui('Runtime fee', 'Runtime fee'),
      value: runtimeFeeLabel.value,
      detail: ui('提交委托时支付固定链上手续费 0.00001 FB。', 'Submitting an order costs a fixed network fee of 0.00001 FB.'),
    },
    {
      label: ui('Taker 成交费', 'Taker fee'),
      value: `${formatQuoteFee(taker)} (${takerRate})`,
      detail: ui('立即吃单的成交部分按实际成交金额的 0.05% 逐笔计费（其中 0.03% 返给对手挂单方，剩余归保险基金与邀请返现）。', 'Each immediate fill incurs a taker fee of 0.05% of executed value (0.03% rebated to the counterparty maker; the rest goes to referrals and the insurance fund).'),
    },
    ...(isMarketOrder.value ? [] : [{
      label: ui('Maker 挂单返佣', 'Maker rebate'),
      value: `+${formatQuoteFee(makerRebate)} (${makerRebateRate})`,
      detail: ui('挂单不收成交费；未立即成交而留在盘口的部分被他人吃单时，可从对方吃单手续费中获得 floor(FullFee × 3 / 5)（约名义价值 0.03%）的返佣。', 'Maker fills pay 0% fee and earn floor(FullFee * 3 / 5) (about 0.03% of notional) paid directly from the taker fee.'),
    }]),
    {
      label: ui('费用与邀请拆分', 'Fee & referral split'),
      value: ui('无邀请：Maker 0.03% / 保险 0.02%；有邀请：实扣 0.045% → Maker 0.03% / 邀请 0.01% / 保险 0.005%', 'No referrer: Maker 0.03% / Ins. 0.02%; With referrer: 0.045% → Maker 0.03% / Ref. 0.01% / Ins. 0.005%'),
      detail: ui(
        `邀请折扣与返现均以吃单 FullFee（0.05%）为基准。无邀请人时按当前预估实扣 ${formatQuoteFee(taker)}，其中对手 Maker 获返佣 ${formatQuoteFee(makerRebate)}、保险基金收入 ${formatQuoteFee(noRefInsurance)}。有邀请人时吃单方享 10% 折扣实扣 ${formatQuoteFee(takerDiscounted)}（${takerChargedRate}），其中对手 Maker 获返佣 ${formatQuoteFee(withRefMakerRebate)}、邀请人获 ${formatQuoteFee(takerRebate)}（${takerRebateRate}）、保险基金收入 ${formatQuoteFee(takerInsurance)}。`,
        `Referral discounts and rebates are calculated from the taker FullFee (0.05%). Without a referrer, estimated taker fee is ${formatQuoteFee(taker)}: ${formatQuoteFee(makerRebate)} to the counterparty maker and ${formatQuoteFee(noRefInsurance)} to insurance. With a referrer, taker gets 10% off and pays ${formatQuoteFee(takerDiscounted)} (${takerChargedRate}): ${formatQuoteFee(withRefMakerRebate)} to the maker, ${formatQuoteFee(takerRebate)} (${takerRebateRate}) to the referrer, and ${formatQuoteFee(takerInsurance)} to insurance.`,
      ),
    },
    {
      label: ui('非手续费项', 'Not fees'),
      value: ui('保证金 / 资金费', 'Margin / funding'),
      detail: ui('保证金随仓位变化，资金费在结算块按持仓方向落账。', 'Margin changes with the position. Funding settles at funding blocks according to the position direction.'),
    },
  ]
})

function setBestPrice() {
  const raw = orderSide.value === 'BUY' ? bestAskRaw.value : bestBidRaw.value
  if (raw) orderPrice.value = inputPrice(raw)
}

function fillPriceFromBook(raw: string | number | bigint | undefined) {
  if (raw === undefined || raw === null || raw === '') return
  orderType.value = 'limit'
  orderPrice.value = inputPrice(raw)
  priceFlash.value = true
  if (priceFlashTimer) clearTimeout(priceFlashTimer)
  priceFlashTimer = setTimeout(() => { priceFlash.value = false; priceFlashTimer = undefined }, 500)
}

function quickTradeFromChart(side: 'BUY' | 'SELL') {
  orderSide.value = side
  mobileView.value = 'trade'
}

function fallbackFuturePriceRaw(): string {
  return (orderSide.value === 'BUY' ? bestAskRaw.value : bestBidRaw.value) || market.value.mark_price || market.value.future_price || market.value.spot_price || ''
}

function ensureOrderPriceForPercent(): bigint {
  if (orderPriceRaw.value > 0n) return orderPriceRaw.value
  const raw = fallbackFuturePriceRaw()
  if (!raw) return 0n
  try {
    orderPrice.value = inputPrice(raw)
    return BigInt(raw)
  } catch { return 0n }
}

function maxFutureAmountRaw(price = orderPriceRaw.value): bigint {
  try {
    const available = BigInt(quoteAvailableRaw.value || '0')
    if (available <= 0n || price <= 0n) return 0n
    return (available * normalizedLeverage() * PRICE_SCALE) / price
  } catch { return 0n }
}

function applyOrderPercent(percent: number) {
  const maxRaw = maxFutureAmountRaw(isMarketOrder.value ? marketMarkRaw.value : ensureOrderPriceForPercent())
  if (maxRaw <= 0n) return
  orderAmount.value = inputAmount((maxRaw * BigInt(percent) / 100n).toString(), baseAmountToken.value)
}

function friendlyError(raw: any): string {
  const msg = String(raw || '')
  const lower = msg.toLowerCase()
  if (lower.includes('user rejected') || lower.includes('reject')) return ui('签名已取消。', 'Signature was cancelled.')
  if (lower.includes('insufficient') || lower.includes('margin') || lower.includes('balance')) return ui('保证金或余额不足，请减少数量、降低杠杆占用或追加资金。', 'Insufficient margin or balance. Reduce amount or add funds.')
  if (lower.includes('liquid')) return ui('该订单风险过高，可能接近强平，请降低杠杆或减少数量。', 'Order risk is too high. Lower leverage or reduce amount.')
  if (lower.includes('nonce')) return ui('账户 nonce 可能已变化，请刷新后重试。', 'Account nonce may have changed. Refresh and retry.')
  if (lower.includes('wallet') || lower.includes('frostbit')) return ui('钱包不可用，请确认扩展已解锁并重新连接。', 'Wallet is unavailable. Unlock the extension and reconnect.')
  if (!msg) return ui('交易提交失败，请重试。', 'Transaction failed. Retry.')
  return msg
}

function transactionError(error: unknown): string {
  return local20WalletErrorMessage(error, locale.value === 'en')
}

interface FuturePriceConfirmSnapshot {
  node: string
  pair: string
  pairDisplay: string
  side: OrderSide
  orderType: 'limit' | 'market'
  priceRaw: bigint
  priceDisplay: string
  amountRaw: bigint
  amountDisplay: string
  leverage: string
  baseSymbol: string
  quoteSymbol: string
  refPriceDisplay: string
  refSource: PriceReferenceSource
  deviationText: string
}
const pendingPriceConfirm = ref<FuturePriceConfirmSnapshot | null>(null)
watch(
  [selectedNode, selectedPair, orderSide, orderType, orderPrice, orderAmount, orderLeverage, () => wallet.connected, () => wallet.address],
  () => { pendingPriceConfirm.value = null },
)

function cancelPriceConfirm() {
  pendingPriceConfirm.value = null
}

async function submitOrder() {
  if (orderLoading.value) return
  if (orderValidation.value) {
    orderResultKind.value = 'error'
    orderResult.value = orderValidation.value
    return
  }
  const dev = limitPriceDeviation.value
  if (!isMarketOrder.value && dev.level === 'confirm' && dev.reference) {
    pendingPriceConfirm.value = {
      node: selectedNode.value,
      pair: selectedPair.value,
      pairDisplay: selectedPairDisplay.value,
      side: orderSide.value,
      orderType: orderType.value,
      priceRaw: orderPriceRaw.value,
      priceDisplay: fmtPerpPrice(orderPriceRaw.value, baseAmountToken.value, quoteAmountToken.value),
      amountRaw: orderAmountRaw.value,
      amountDisplay: fmtPerpAmt(orderAmountRaw.value, baseAmountToken.value),
      leverage: normalizedLeverage().toString(),
      baseSymbol: baseSymbol.value,
      quoteSymbol: quoteSymbol.value,
      refPriceDisplay: fmtPerpPrice(dev.reference.priceRaw, baseAmountToken.value, quoteAmountToken.value),
      refSource: dev.reference.source,
      deviationText: dev.deviationText,
    }
    return
  }
  await executeOrderSubmit()
}

async function confirmOrderSubmit() {
  const snap = pendingPriceConfirm.value
  pendingPriceConfirm.value = null
  if (!snap || orderLoading.value || orderValidation.value) return
  if (
    selectedNode.value !== snap.node
    || selectedPair.value !== snap.pair
    || orderSide.value !== snap.side
    || orderType.value !== snap.orderType
    || orderPriceRaw.value !== snap.priceRaw
    || orderAmountRaw.value !== snap.amountRaw
    || normalizedLeverage().toString() !== snap.leverage
  ) return
  await executeOrderSubmit()
}

async function executeOrderSubmit() {
  if (orderLoading.value) return
  if (orderValidation.value) {
    orderResultKind.value = 'error'
    orderResult.value = orderValidation.value
    return
  }
  orderLoading.value = true
  orderStep.value = 'signing'
  orderResult.value = ''
  try {
    const levNum = normalizedLeverage()
    const rawQty = toRawAmt(cleanNumberInput(orderAmount.value), baseAmountToken.value)
    const rawPrice = isMarketOrder.value
      ? '0'
      : toPairPriceRaw(cleanNumberInput(orderPrice.value), baseAmountToken.value, quoteAmountToken.value)
    if (useFutureSession.value && activeFutureSession.value) {
      if (levNum > BigInt(activeFutureSession.value.maxLeverage)) {
        throw new Error(ui(
          `当前快捷交易最高允许 ${activeFutureSession.value.maxLeverage}x 杠杆，请调低杠杆或关闭免弹窗快捷交易。`,
          `One-click trading max leverage is ${activeFutureSession.value.maxLeverage}x. Lower leverage or disable One-Click Trading.`,
        ))
      }
      await preview.track(sendSessionKeyTransaction(selectedNode.value, activeFutureSession.value, {
        kind: 'future_order',
        pair: selectedPair.value,
        side: orderSide.value,
        quantity: rawQty,
        price: rawPrice,
        leverage: Number(levNum),
        isMarket: isMarketOrder.value,
      }))
    } else {
      await preview.track(sendWalletTransaction(selectedNode.value, {
        type: 'future_order',
        side: orderSide.value,
        pair: selectedPair.value,
        baseToken: baseToken.value,
        quoteToken: quoteToken.value,
        ...(isMarketOrder.value
          ? { price: '0', isMarket: true }
          : { price: rawPrice }),
        amount: rawQty,
        leverage: levNum.toString(),
      }))
    }
    orderStep.value = 'submitted'
    orderResultKind.value = 'success'
    orderResult.value = `${orderSide.value === 'BUY' ? t('trading.buy') : t('trading.sell')} ${t('trading.submitted')}`
    orderPrice.value = ''
    orderAmount.value = ''
    setTimeout(() => { if (wallet.connected && wallet.address) { loadMyPositions(); loadFutureMyOrders(); loadWalletBalances(); void loadChainSessions() } }, 1500)
  } catch (e: any) {
    orderStep.value = 'idle'
    orderResultKind.value = 'error'
    orderResult.value = transactionError(e)
  } finally {
    orderLoading.value = false
  }
}
</script>


<template>
  <div class="futures-viewport trading-workspace">
                       
    <header class="action-bar panel">
      <div class="market-switch">
        <button class="switch-btn" @click="emit('switchSubTab', 'spot')">{{ t('trading.spotTab') }}</button>
        <button class="switch-btn active">{{ t('trading.futuresTab') }}</button>
      </div>
      <div class="settings-group">
        <div class="setting-item">
          <label>{{ t('trading.tradingPair') }}</label>
          <div class="pair-combobox" :class="{ open: marketDiscoveryOpen }">
            <button type="button" class="pair-display" aria-controls="future-market-discovery"
              :aria-expanded="marketDiscoveryOpen" @click="marketDiscoveryOpen = !marketDiscoveryOpen">
              <AssetIcon v-if="isEthDaiSettled" aria-hidden="true" :asset="baseAmountToken" :size="22" />
              <AssetPairIcon v-else aria-hidden="true" :pair="selectedPair" :base="baseAmountToken" :quote="quoteAmountToken" :size="22" />
              <span class="pair-current" :title="selectedPair">{{ selectedPair ? selectedPairDisplay : t('trading.selectPair') }}</span>
              <svg class="chevron" :class="{ rotated: marketDiscoveryOpen }" aria-hidden="true" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m6 9 6 6 6-6"/></svg>
            </button>
          </div>
        </div>
      </div>
      <div class="market-inline" role="region" :aria-label="ui('永续行情', 'Perpetual market statistics')" tabindex="0">
        <span class="mi-item" :title="t('futures.emaSmoothed')">
          <span class="mi-label">{{ t('futures.markPrice') }}</span>
          <span class="mi-val mark">{{ hasValidMarket ? formatPrice(market.mark_price) : '--' }}</span>
        </span>
        <span class="mi-item" :title="t('futures.indexPrice')">
          <span class="mi-label">{{ t('futures.spotPrice') }}</span>
          <span class="mi-val spot">{{ hasValidMarket ? formatPrice(market.spot_price) : '--' }}</span>
        </span>
        <span class="mi-item" :title="lastFundingTooltip">
          <span class="mi-label">{{ t('futures.lastFundingRate') }}</span>
          <span class="mi-val" :class="fundingRateClass(hasUsableFuturePrice ? market.settled_funding_rate_bps : undefined)">{{ hasUsableFuturePrice ? formatBps(market.settled_funding_rate_bps) : '--' }}</span>
          <span class="mi-note">{{ t('futures.lastSettled') }} #{{ hasUsableFuturePrice ? (market.last_funding_height ?? '--') : '--' }}</span>
          <span v-if="hasUsableFuturePrice && fundingRateBpsNumber(market.settled_funding_rate_bps) !== 0" class="mi-note">
            ({{ fundingDirectionText(market.settled_funding_rate_bps) }})
          </span>
        </span>
        <span class="mi-item" :title="predictedFundingTooltip">
          <span class="mi-label">{{ t('futures.predictedFundingRate') }}</span>
          <span class="mi-val next-funding" :class="fundingRateClass(hasUsableFuturePrice ? market.funding_rate_bps : undefined)">{{ hasUsableFuturePrice ? formatBps(market.funding_rate_bps) : '--' }}</span>
          <span class="mi-note">{{ t('futures.nextFunding') }} #{{ hasUsableFuturePrice ? (market.next_funding_height ?? '--') : '--' }}</span>
          <span v-if="hasUsableFuturePrice && fundingRateBpsNumber(market.funding_rate_bps) !== 0" class="mi-note">
            ({{ fundingDirectionText(market.funding_rate_bps) }})
          </span>
        </span>
        <span class="mi-item" :title="t('futures.insuranceFundTip', { quote: quoteSymbol || '--' })">
          <span class="mi-label">{{ t('futures.insuranceFund') }}</span>
          <span class="mi-val insurance">{{ hasValidMarket ? fmtPerpAmt(market.insurance_fund, quoteAmountToken) : '--' }}</span>
        </span>
      </div>

      <button @click="refreshFutures" class="refresh-orb" :aria-label="ui('刷新行情', 'Refresh market data')" :disabled="loading">
        <svg :class="{ 'spin': loading }" xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M3 21v-5h5"/></svg>
      </button>
    </header>

    <MarketDiscovery kind="future" id="future-market-discovery" :auto-select="!restoringPair && oracleStatusSettled" v-show="marketDiscoveryOpen" :key="selectedNode" v-model="marketView" :node="selectedNode" :selected-pair="selectedPair" :selected-tokens="marketTokens" :oracle-markets="oracleMarketList"
      @listed="listedAssets = $event" @select="selectMarket">
      <div class="custom-pair-builder">
        <p class="custom-pair-hint">{{ ui('选择已上线的永续市场。v1.1 起已关闭无许可永续建市，新增市场须经链上治理批准。', 'Select a listed perpetual market. Permissionless perpetual market creation is disabled in v1.1; new markets require on-chain governance approval.') }}</p>
        <TradingAssetPairPicker :node="selectedNode"
          v-model:base="customBaseToken"
          v-model:quote="customQuoteToken"
          :tokens="availableTokens"
          :whitelist="listedAssets"
          :loading="assetsLoading"
          :page-number="assetPageNumber"
          :page-count="assetPageTokens.length"
          :has-previous="assetsHasPrevious"
          :has-next="Boolean(assetsNextCursor)"
          :error="assetsError"
          @previous="previousAssets"
          @next="nextAssets"
          @refresh="refreshAssets"
          @retry="retryAssets"
        />
        <div v-if="assetSelectionError" class="custom-pair-error" role="alert">{{ assetSelectionError }}</div>
        <div v-if="customPairTokensEqual" class="custom-pair-error">{{ ui('两个资产不能相同', 'Assets must differ') }}</div>
        <button type="button" class="custom-pair-open" :disabled="!customPairReady || assetsResolving" @click="selectCustomPair">{{ assetsResolving ? ui('验证中…', 'Checking…') : ui('打开', 'Open') }}</button>
      </div>
    </MarketDiscovery>

    <div v-if="currentOracleMarket || isEthDaiSettled" class="oracle-status-strip" data-testid="futures-oracle-strip">
      <span v-if="isEthDaiSettled" class="oracle-chip info" data-testid="eth-dai-settlement-badge">
        {{ ui('ETH.DAI 统一结算', 'ETH.DAI Settled') }}
      </span>
      <span v-if="currentOracleMarket" :class="['oracle-chip', oracleStatusBadge(currentOracleMarket.status).cls]" data-testid="oracle-market-status-badge">
        {{ oracleStatusBadge(currentOracleMarket.status).label }}
      </span>
      <span v-if="currentOracleMarket && currentOracleMarket.session_mode === 'ORACLE_SESSION_SCHEDULED_CLOSED'" class="oracle-chip warn" data-testid="oracle-session-mode-badge">
        {{ ui('休市 · 内部定价', 'Closed · Internal Pricing') }}
      </span>
      <span v-else-if="currentOracleMarket && currentOracleMarket.session_mode === 'ORACLE_SESSION_REOPEN_CONFIRM'" class="oracle-chip warn" data-testid="oracle-session-mode-badge">
        {{ ui('复市观察窗', 'Reopen Confirm') }}
      </span>
      <span v-if="currentOracleMarket && (currentOracleMarket.halted_by_gov || (currentOracleMarket.protection && currentOracleMarket.protection !== 'ORACLE_PROTECT_NONE'))" class="oracle-chip danger" data-testid="oracle-protection-badge">
        ⚠ {{ currentOracleMarket.halted_by_gov ? ui('治理熔断停牌', 'Gov Halted') : oracleProtectionLabel(currentOracleMarket.protection) }}
      </span>
    </div>

    <div v-if="marketError" class="error-notice">{{ marketError }}</div>
    <div v-if="hasValidMarket && !hasUsableFuturePrice" class="funding-availability-notice" role="status">{{ fundingAvailabilityNotice }}</div>

    <div class="mobile-trade-tabs" role="tablist">
      <button type="button" role="tab" :aria-selected="mobileView === 'trade'" :class="['m-trade-tab', { active: mobileView === 'trade' }]" @click="mobileView = 'trade'">{{ t('trading.mobileTabs.trade') }}</button>
      <button type="button" role="tab" :aria-selected="mobileView === 'chart'" :class="['m-trade-tab', { active: mobileView === 'chart' }]" @click="mobileView = 'chart'">{{ t('trading.mobileTabs.chart') }}</button>
    </div>

    <div class="trading-core-grid" :class="['m-view-' + mobileView, wallet.connected ? 'm-acc-' + mobileAccountTab : '']">
      <section class="panel trade-history-premium">
        <div v-if="tradesError" class="error-notice">{{ tradesError }}</div>
        <KLineChart
          :key="chartMarketKey"
          :market-key="chartMarketKey"
          :trades="recentTrades"
          :title="t('trading.executionHistory')"
          :subtitle="ui('永续全网 K 线', 'Futures Market K-line')"
          :base-token="baseAmountToken"
          :quote-token="quoteAmountToken"
          :price-decimals="PERP_DECIMALS"
          :volume-decimals="PERP_DECIMALS"
          :empty-text="t('trading.waitingActivity')"
          :kline-buckets="klineBuckets"
          :price-lines="futureChartPriceLines"
          :oracle-points="oracleChartPoints"
          @cancel-order="cancelFutureOrderById"
        />
      </section>
      <div class="mobile-chart-cta">
        <button type="button" class="m-cta-btn buy" @click="quickTradeFromChart('BUY')">{{ t('trading.mobileTabs.quickLong') }}</button>
        <button type="button" class="m-cta-btn sell" @click="quickTradeFromChart('SELL')">{{ t('trading.mobileTabs.quickShort') }}</button>
      </div>

                                 
      <section class="panel order-book-premium" :data-preview-height="liveDepth?.height" :data-pool-seq="liveDepth?.seq">
        <div class="section-header">
            <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="12" x2="12" y1="20" y2="10"/><line x1="18" x2="18" y1="20" y2="4"/><line x1="6" x2="6" y1="20" y2="16"/></svg>
            <h3>{{ t('trading.orderLiquidity') }}</h3>
            <div class="live-tag" :class="{ 'preview-tag': liveDepth }">{{ liveDepth ? ui('预估 · 未确认', 'Preview · pending') : t('trading.live') }}</div>
            <div class="ob-controls">
              <span class="ob-count">{{ (liveDepth ?? orderbook).bids.length + (liveDepth ?? orderbook).asks.length }} {{ ui('档', 'levels') }}</span>
              <label for="future-ob-price-precision">{{ t('trading.pricePrecision') }}</label>
              <select id="future-ob-price-precision" v-model="orderBookPricePrecision">
                <option v-for="option in pricePrecisionOptions" :key="option" :value="option">
                  {{ pricePrecisionLabel(option) }}
                </option>
              </select>
            </div>
        </div>

        <div v-if="orderbookError" class="error-notice">{{ orderbookError }}</div>

        <div class="ob-table-header">
          <span class="price-col">{{ t('trading.price') }}</span>
          <span class="amount-col">{{ t('trading.amount') }}</span>
          <span class="total-col">{{ t('trading.total') }}</span>
          <span></span>
        </div>

                             
        <div ref="asksViewport" class="asks-viewport">
          <div v-for="ask in [...shownAsks].reverse()" :key="ask.price" class="ob-row ask" @click="fillPriceFromBook(ask.price)">
             <div class="row-bg" :style="{ width: (parseFloat(ask.total) / (parseFloat(shownAsks[shownAsks.length-1]?.total || '1')) * 100) + '%' }"></div>
             <span class="price-val" :title="formatOrderBookPrice(ask.price)">{{ formatOrderBookPrice(ask.price) }}</span>
             <span :key="ask.amount" class="amount-val" :title="fmtPerpAmt(ask.amount, baseAmountToken)">{{ fmtPerpAmt(ask.amount, baseAmountToken) }}</span>
             <span class="total-val" :title="fmtPerpAmt(ask.total, baseAmountToken)">{{ fmtPerpAmt(ask.total, baseAmountToken) }}</span>
             <div class="conf-stats">
               <span v-if="!liveDepth && ask.count > 1" class="c-badge" :title="String(ask.count)">✓{{ ask.count }}</span>
             </div>
          </div>
        </div>

        <div class="spread-banner">
          <div class="price-big">{{ formatOrderBookPrice(shownAsks[0]?.price) }}</div>
          <div v-if="liveDepth?.fills.length" class="usd-approx preview-fill">{{ ui('预成交', 'Est. fill') }} {{ formatOrderBookPrice(liveDepth.fills[liveDepth.fills.length - 1].price) }}</div>
          <div v-else class="usd-approx">≈$ {{ formatOrderBookPrice(shownAsks[0]?.price) }}</div>
        </div>

                            
        <div class="bids-viewport">
          <div v-for="bid in shownBids" :key="bid.price" class="ob-row bid" @click="fillPriceFromBook(bid.price)">
             <div class="row-bg" :style="{ width: (parseFloat(bid.total) / (parseFloat(shownBids[shownBids.length-1]?.total || '1')) * 100) + '%' }"></div>
             <span class="price-val" :title="formatOrderBookPrice(bid.price)">{{ formatOrderBookPrice(bid.price) }}</span>
             <span :key="bid.amount" class="amount-val" :title="fmtPerpAmt(bid.amount, baseAmountToken)">{{ fmtPerpAmt(bid.amount, baseAmountToken) }}</span>
             <span class="total-val" :title="fmtPerpAmt(bid.total, baseAmountToken)">{{ fmtPerpAmt(bid.total, baseAmountToken) }}</span>
             <div class="conf-stats">
               <span v-if="!liveDepth && bid.count > 1" class="c-badge" :title="String(bid.count)">✓{{ bid.count }}</span>
             </div>
          </div>
        </div>
      </section>

                         
    <section class="panel place-order-section">
      <div class="ticket-body">
        <div class="section-header">
          <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2L2 7l10 5 10-5-10-5z"/><path d="M2 17l10 5 10-5"/><path d="M2 12l10 5 10-5"/></svg>
          <h3>{{ ui('永续委托', 'Perpetual order') }}</h3>
          <span v-if="wallet.connected" class="wallet-pill connected">
            {{ wallet.address.slice(0,8) }}…{{ wallet.address.slice(-6) }}
          </span>
          <span v-else class="wallet-pill disconnected">{{ t('trading.disconnected') }}</span>
        </div>

        <MarketAssetIdentities v-if="currentMarket" :base="baseToken" :quote="quoteToken" :tokens="marketTokens" :listed="listedByID" />
        <div v-if="activeFutureSession" class="session-quick-bar" data-testid="future-session-bar">
          <label class="session-quick-toggle">
            <input v-model="sessionKeyStore.quickTradeEnabled" type="checkbox" />
            <span>⚡ {{ ui('免弹窗快捷交易', 'One-Click Trading') }} (≤{{ activeFutureSession.maxLeverage }}x)</span>
          </label>
          <span class="session-quick-id" :title="activeFutureSession.sessionAddress">{{ ui('快捷账户', 'Quick-trade') }}</span>
        </div>
        <OrderTypeSwitch v-model="orderType" :disabled="orderLoading" />
        <div v-if="!wallet.connected" class="order-notice">{{ t('trading.connectPrompt') }}</div>
        <template v-else>
                                    
          <div class="side-tabs">
            <button :class="['side-btn buy', { active: orderSide === 'BUY' }]" @click="orderSide = 'BUY'">BUY</button>
            <button :class="['side-btn sell', { active: orderSide === 'SELL' }]" @click="orderSide = 'SELL'">SELL</button>
          </div>

          <div class="balance-strip" data-testid="future-balance-strip">
            <div>
              <span>{{ useFutureSession ? ui('快捷可用保证金', 'Quick-trade Available') : ui('可用保证金', 'Available Margin') }} {{ quoteSymbol }}</span>
              <b data-testid="future-available-margin">{{ !useFutureSession && balancesLoading ? ui('读取中', 'Loading') : fmtPerpAmt(quoteAvailableRaw, quoteAmountToken) }}</b>
            </div>
            <div>
              <span>{{ ui('挂单冻结', 'Frozen') }}</span>
              <b>{{ fmtPerpAmt(quoteFrozenRaw, quoteAmountToken) }}</b>
            </div>
            <div v-if="useFutureSession" data-testid="future-session-fb-balance">
              <span>{{ ui('手续费 (FB)', 'Gas (FB)') }}</span>
              <b>{{ fmtAmt(activeSessionFbRaw.toString(), FB_ASSET_ID) }}</b>
            </div>
          </div>
          <div v-if="sessionLowFbNotice" class="form-hint warn" data-testid="future-session-low-fb">{{ sessionLowFbNotice }}</div>
          <div v-if="balancesError" class="form-hint error">{{ balancesError }}</div>

          <div class="order-fields">
            <div v-if="!isMarketOrder" class="o-field price-field">
              <label>{{ t('trading.priceLabel') }}<span v-if="baseSymbol && quoteSymbol"> · {{ quoteSymbol }}/{{ baseSymbol }}</span></label>
              <div class="input-with-action">
                <input v-model="orderPrice" type="number" min="0" step="any" class="o-input" :class="{ 'price-flash': priceFlash }" placeholder="0.00" />
                <button type="button" class="inline-mini-btn" @click="setBestPrice">{{ ui('盘口', 'Book') }}</button>
              </div>
            </div>
            <div class="o-field">
              <label>{{ t('trading.amountLabel') }}<span v-if="baseSymbol"> · {{ baseSymbol }}</span></label>
              <input v-model="orderAmount" type="text" inputmode="decimal" class="o-input" placeholder="0.00" />
            </div>
            <div class="o-field">
              <label>{{ t('trading.leverage') }}</label>
              <input v-model="orderLeverage" type="number" min="1" max="100" step="1" class="o-input" placeholder="10" />
            </div>
          </div>
          <div
            v-if="!isMarketOrder && limitPriceWarningText"
            :class="['price-deviation-banner', limitPriceDeviation.level]"
            role="status"
            data-testid="limit-price-warning"
          >
            {{ limitPriceWarningText }}
          </div>

          <div class="percent-row">
            <button v-for="p in [25, 50, 75, 100]" :key="p" type="button" @click="applyOrderPercent(p)">
              {{ p === 100 ? 'Max' : p + '%' }}
            </button>
          </div>

          <div v-if="showOrderEstimate" class="order-summary">
            <div v-for="row in orderSummaryRows" :key="row.label" class="summary-row">
              <span>{{ row.label }}</span>
              <b>{{ row.value }}</b>
            </div>
            <div v-if="isMarketOrder" class="summary-note">
              <span v-if="marketFill.filled > 0n && marketFill.filled < orderAmountRaw">{{ ui('按可见盘口预计仅部分成交。', 'Visible depth covers only part of this order.') }} </span>
              {{ ui('实际成交取决于执行时的盘口，未成交余量自动取消。', 'Fills depend on the order book at execution. Any unfilled quantity is cancelled.') }}
              {{ ui('Max 按标记价估算。成交价较高时可能需要额外保证金，成交另收吃单费。', 'Max uses the mark price. A higher fill price can require more margin. Fills also incur a taker fee.') }}
            </div>
            <div v-else class="summary-note">{{ ui('资金费、强平价会随标记价格和结算块变化。高杠杆下请先确认保证金占用。', 'Funding and liquidation price change with mark price and settlement blocks. Review margin before using high leverage.') }}</div>
          </div>
        </template>

        <details class="ticket-fees" @toggle="feesExpanded = ($event.currentTarget as HTMLDetailsElement).open">
          <summary>{{ ui('手续费说明', 'Fee breakdown') }}</summary>
          <template v-if="feesExpanded">
            <div v-for="row in futureFeeRows" :key="row.label" class="fee-detail-row">
              <span>{{ row.label }}</span>
              <b>{{ row.value }}</b>
              <small>{{ row.detail }}</small>
            </div>
          </template>
        </details>
      </div>
      <div v-if="wallet.connected" class="ticket-actions">
        <div
          v-if="selectedPair && estimatedLiqPrice !== '0' && orderPrecisionAvailable && (!isMarketOrder || marketFill.filled > 0n)"
          class="liq-preview-strip"
          :class="{ 'is-danger': estimatedLiqDistanceBps !== null && Math.abs(estimatedLiqDistanceBps) <= 200 }"
          data-testid="future-liq-preview"
        >
          <span>{{ isIsolatedMultiPosMode ? ui('预估强平价（独立逐仓）', 'Est. Liq (Isolated)') : (sameSideExistingPos && orderAmountRaw > 0n ? ui('预估强平价（含现有仓位）', 'Est. Liq (merged)') : ui('预估强平价', 'Est. Liq Price')) }}</span>
          <b>
            {{ formatPrice(estimatedLiqPrice) }} {{ quoteSymbol }}
            <template v-if="estimatedLiqDistanceBps !== null">({{ estimatedLiqDistanceBps >= 0 ? '+' : '' }}{{ (estimatedLiqDistanceBps / 100).toFixed(2) }}%)</template>
          </b>
        </div>
        <div
          v-if="selectedPair"
          class="fee-highlight-pill"
          :class="futureFeePreview.role === 'maker' ? 'is-maker' : (futureFeePreview.role === 'taker_crossing' ? 'is-crossing' : 'is-market')"
          data-testid="future-fee-highlight"
        >
          <template v-if="futureFeePreview.role === 'maker'">
            <span>{{ ui('挂单 Maker 0% 费率 · 成交倒赚 +0.03%', 'Maker 0% fee · Earn +0.03% rebate') }}</span>
            <b v-if="futureFeePreview.amountRaw !== null && orderPrecisionAvailable">+{{ fmtPerpAmt(futureFeePreview.amountRaw, futureFeePreview.assetToken) }} {{ futureFeePreview.assetSymbol }}</b>
          </template>
          <template v-else-if="futureFeePreview.role === 'taker_crossing'">
            <span>{{ ui('当前价穿盘口将立即吃单（0.05%），挂入盘口内可倒赚 +0.03%', 'Crosses book (0.05% taker); rest on book to earn +0.03%') }}</span>
            <b v-if="futureFeePreview.amountRaw !== null && orderPrecisionAvailable">−{{ fmtPerpAmt(futureFeePreview.amountRaw, futureFeePreview.assetToken) }} {{ futureFeePreview.assetSymbol }}</b>
          </template>
          <template v-else>
            <span>{{ ui('市价吃单 Taker 0.05%（改用限价挂单可倒赚 +0.03%）', 'Market Taker 0.05% (use Limit Maker to earn +0.03%)') }}</span>
            <b v-if="futureFeePreview.amountRaw !== null && orderPrecisionAvailable">−{{ fmtPerpAmt(futureFeePreview.amountRaw, futureFeePreview.assetToken) }} {{ futureFeePreview.assetSymbol }}</b>
          </template>
        </div>
        <div v-if="orderValidation" class="form-hint error">{{ orderValidation }}</div>

        <button
          :class="['submit-order-btn', orderSide.toLowerCase()]"
          @click="submitOrder"
          :disabled="orderLoading || !!orderValidation"
        >
          {{ orderLoading ? (orderStep === 'signing' ? ui('等待钱包签名...', 'Waiting for wallet signature...') : t('trading.submitting')) : (orderSide === 'BUY' ? t('trading.buy') : t('trading.sell')) + selectedPairDisplay }}
        </button>
        <div v-if="orderResult" class="order-result" :class="{ error: orderResultKind === 'error' }">{{ orderResult }}</div>
        <MarketPreviewOrders :orders="pendingOrders" :base="baseToken" :quote="quoteToken" :base-label="baseSymbol" :quote-label="quoteSymbol" @select-tx="emit('selectTx', $event)" />
      </div>
    </section>

                                               
    <div v-if="wallet.connected" class="mobile-account-tabs" role="tablist">
      <button type="button" role="tab" :aria-selected="mobileAccountTab === 'positions'" :class="['m-trade-tab', { active: mobileAccountTab === 'positions' }]" @click="mobileAccountTab = 'positions'">
        {{ t('trading.mobileTabs.positions') }}<span v-if="myPositions.length"> ({{ myPositions.length }})</span>
      </button>
      <button type="button" role="tab" :aria-selected="mobileAccountTab === 'orders'" :class="['m-trade-tab', { active: mobileAccountTab === 'orders' }]" @click="mobileAccountTab = 'orders'">
        {{ t('trading.mobileTabs.orders') }}<span v-if="myOrders.length"> ({{ myOrders.length }})</span>
      </button>
    </div>
    <div class="bottom-grid">
    <section v-if="wallet.connected" class="panel positions-section">
      <div class="section-header">
        <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><path d="M3 9h18"/><path d="M9 21V9"/></svg>
        <h3>{{ positionsTab === 'open' ? t('futures.positions.title') : t('futures.positions.closedTitle') }}</h3>
        <div class="pos-tabs">
          <button :class="['pos-tab', { active: positionsTab === 'open' }]" @click="positionsTab = 'open'">
            {{ t('futures.positions.title') }} <span v-if="myPositions.length">({{ myPositions.length }})</span>
          </button>
          <button :class="['pos-tab', { active: positionsTab === 'closed' }]" @click="positionsTab = 'closed'">
            {{ t('futures.positions.closedTitle') }} <span v-if="closedPositions.length">({{ closedPositions.length }}{{ closedPositionsHasMore ? '+' : '' }})</span>
          </button>
        </div>
        <div class="live-tag" v-if="positionsLoading">{{ t('trading.myOrders.loading') }}</div>
        <button v-if="positionsTab === 'open' && myPositions.length > 1" class="close-all-btn" :disabled="closeAllLoading" @click="handleCloseAll">
          {{ closeAllLoading ? t('futures.positions.closing') : t('futures.positions.closeAll') }}
        </button>
      </div>

      <div v-if="positionsTab === 'closed' && closedHistoryNotice" class="history-sync-notice" role="status">{{ closedHistoryNotice }}</div>
      <div v-if="positionsError" class="error-notice">
        {{ positionsError }}
        <button v-if="positionsTab === 'open'" type="button" class="inline-mini-btn" :disabled="openPositionsLoading" @click="loadOpenPositions">{{ ui('重试', 'Retry') }}</button>
      </div>

      <div v-if="positionsTab === 'open'" class="pos-list">
        <div v-for="pos in myPositions" :key="pos.position_id" class="pos-card">
          <div class="pos-card-head">
            <span :class="['pos-side-tag', pos.side.toLowerCase()]">{{ pos.side === 'LONG' ? t('futures.long') : t('futures.short') }}</span>
            <AssetIcon v-if="posQuoteToken(pos) === ethDaiGenesis.address" :asset="posBaseToken(pos)" :size="22" />
            <AssetPairIcon v-else :pair="pos.pair" :base="posBaseToken(pos)" :quote="posQuoteToken(pos)" :size="22" />
            <span class="pos-card-pair" :title="pos.pair">{{ posPairDisplay(pos) }}</span>
            <span class="pos-card-chip">{{ t('futures.positions.perpetual') }}</span>
            <span v-if="(pos.fifo_seq ?? 0) > 0" class="pos-card-chip">{{ ui(`独立逐仓 #${pos.fifo_seq}`, `Isolated #${pos.fifo_seq}`) }} {{ calcEffectiveLeverage(pos) }}</span>
            <span v-else class="pos-card-chip">{{ t('futures.positions.cross') }} {{ calcEffectiveLeverage(pos) }}</span>
            <span :class="['pos-owner-badge', positionOwnerKind(pos)]" data-testid="pos-owner-badge">
              {{
                positionOwnerKind(pos) === 'closing' ? ui('主钱包接管平仓', 'Main Wallet Takeover')
                : positionOwnerKind(pos) === 'session_local' ? ui('快捷交易 ⚡', 'One-Click ⚡')
                : positionOwnerKind(pos) === 'session_remote' ? ui('快捷账户（本页未载入）', 'Quick-trade (Not in tab)')
                : ui('主钱包', 'Main Wallet')
              }}
            </span>
          </div>

          <div class="pos-card-row pos-card-row-2">
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.unrealizedPnl') }} ({{ posQuoteSymbol(pos) }})</div>
              <div class="pos-cell-value pos-big" :class="{ 'text-green': calcUnrealizedPnl(pos).startsWith('+'), 'text-red': calcUnrealizedPnl(pos).startsWith('-') }">{{ formatPositionQuote(pos, calcUnrealizedPnl(pos)) }}</div>
            </div>
            <div class="pos-cell pos-cell-right">
              <div class="pos-cell-label">{{ t('futures.positions.roi') }}</div>
              <div class="pos-cell-value pos-big" :class="{ 'text-green': calcRoi(pos).startsWith('+'), 'text-red': calcRoi(pos).startsWith('−') }">{{ calcRoi(pos) }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.qty') }}</div>
              <div class="pos-cell-value">{{ fmtPerpAmt(pos.quantity, posBaseToken(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.margin') }} ({{ posQuoteSymbol(pos) }})</div>
              <div class="pos-cell-value pos-margin-val">{{ fmtPerpAmt(pos.margin, posQuoteToken(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.openHeight') }}</div>
              <div class="pos-cell-value pos-time-val">#{{ pos.open_height }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell" :title="t('futures.positions.settledFundingTip')">
              <div class="pos-cell-label">{{ t('futures.positions.settledFunding') }}</div>
              <div class="pos-cell-value" :class="fundingClass(pos.settled_funding)">{{ formatPositionQuote(pos, calcSettledFunding(pos)) }}</div>
            </div>
            <div class="pos-cell" :title="t('futures.positions.lastSettledFundingTip')">
              <div class="pos-cell-label">{{ t('futures.positions.lastSettledFunding') }}</div>
              <div class="pos-cell-value" :class="fundingClass(pos.last_settled_funding || pos.display_funding)">{{ formatPositionQuote(pos, calcLastSettledFunding(pos)) }}</div>
            </div>
            <div class="pos-cell" :title="predictedFundingDiag(pos)">
              <div class="pos-cell-label">{{ t('futures.positions.predictedFunding') }}</div>
              <div class="pos-cell-value" :class="hasUsableFuturePrice ? fundingClass(calcPredictedNextFunding(pos)) : undefined">{{ hasUsableFuturePrice ? formatPositionQuote(pos, calcPredictedNextFunding(pos)) : '--' }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.entry') }} ({{ posQuoteSymbol(pos) }})</div>
              <div class="pos-cell-value">{{ formatPositionPrice(pos, pos.entry_price) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.markPrice') }} ({{ posQuoteSymbol(pos) }})</div>
              <div class="pos-cell-value">{{ formatPositionPrice(pos, positionMarkPrice(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label">{{ t('futures.positions.liqPrice') }} ({{ posQuoteSymbol(pos) }})</div>
              <div class="pos-cell-value pos-liq-val">{{ formatPositionPrice(pos, calcLiquidationPrice(pos)) }}</div>
            </div>
          </div>

          <div :class="['risk-panel', riskLevel(pos)]">
            <div class="risk-head">
              <span>{{ riskText(pos) }}</span>
              <b :title="t('futures.positions.liqDistanceTip')">{{ ui('强平距离', 'Liq Distance') }} {{ formatPercentFromBps(calcLiqDistanceBps(pos)) }}</b>
            </div>
            <div class="risk-meter"><span :style="{ width: Math.min(100, calcPositionHealthBps(pos) / 10) + '%' }"></span></div>
            <div class="risk-meta">
              <span :title="t('futures.positions.healthTip')">{{ ui('健康度', 'Health') }} {{ formatPercentFromBps(calcPositionHealthBps(pos)) }}</span>
              <span :title="t('futures.positions.pendingFundingTip')">{{ ui('真实未落账资金费', 'Pending Funding') }} {{ formatPositionQuote(pos, signedRaw(pos.pending_funding)) }}</span>
            </div>
          </div>

          <div class="pos-card-actions">
            <button class="pos-action-btn add" :disabled="positionOwnerKind(pos) === 'session_remote'" @click="openMarginModal('add', pos.position_id, pos.pair)">+ {{ t('futures.margin.add') }}</button>
            <button v-if="positionOwnerKind(pos) !== 'closing'" class="pos-action-btn remove" :disabled="positionOwnerKind(pos) === 'session_remote'" @click="openMarginModal('remove', pos.position_id, pos.pair)">− {{ t('futures.margin.remove') }}</button>
            <div v-if="pendingClosePosId === pos.position_id" class="pos-close-inline">
              <button type="button" class="pos-close-confirm-btn" :disabled="closingId === pos.position_id || closeAllLoading" @click="handleClose(pos)">
                {{ ui('确认市价全平', 'Confirm Market Close') }}{{ closeEstimateText(pos) ? ` (${closeEstimateText(pos)})` : '' }}
              </button>
              <button type="button" class="pos-close-cancel-btn" @click="clearPendingClose">{{ ui('取消', 'Cancel') }}</button>
            </div>
            <button v-else type="button" class="pos-action-btn close" :disabled="closingId === pos.position_id || closeAllLoading || positionOwnerKind(pos) === 'session_remote'" @click="requestInlineClose(pos)">
              {{ closingId === pos.position_id ? t('futures.positions.closing') : ui('市价全平', 'Market Close') }}
            </button>
          </div>
          <div v-if="positionOwnerKind(pos) === 'session_remote'" class="pos-remote-hint" data-testid="pos-remote-hint">
            {{ ui('本页未载入该快捷账户：请前往「我的资产 → 免弹窗快捷交易」停用后，即可由主钱包接管平仓或补保证金。', 'Quick-trade account not loaded in this tab: disable it in My Assets → One-Click Trading to close or add margin with your main wallet.') }}
          </div>
        </div>
        <div v-if="!positionsLoading && !positionsError && myPositions.length === 0" class="empty-trades">{{ t('futures.positions.noPositions') }}</div>
      </div>

      <div v-if="positionsTab === 'closed'" class="pos-list">
        <div v-for="pos in closedPositions" :key="pos.position_id" class="pos-card pos-card-closed">
          <div class="pos-card-head">
            <span :class="['pos-side-tag', pos.side.toLowerCase()]">{{ closedSideLabel(pos) }}</span>
            <MetricHelp :label="closedSideLabel(pos)" :tip="closedSideTip(pos)" />
            <AssetIcon v-if="posQuoteToken(pos) === ethDaiGenesis.address" :asset="posBaseToken(pos)" :size="22" />
            <AssetPairIcon v-else :pair="pos.pair" :base="posBaseToken(pos)" :quote="posQuoteToken(pos)" :size="22" />
            <span class="pos-card-pair" :title="pos.pair">{{ posPairDisplay(pos) }}</span>
            <MetricHelp :label="posPairDisplay(pos)" :tip="t('futures.positions.pairTip')" />
            <span class="pos-card-chip">{{ t('futures.positions.perpetual') }}</span>
            <MetricHelp :label="t('futures.positions.perpetual')" :tip="t('futures.positions.perpetualTip')" />
            <span class="pos-card-chip">{{ t('futures.positions.cross') }} {{ calcClosedLeverage(pos) }}</span>
            <MetricHelp :label="`${t('futures.positions.cross')} ${calcClosedLeverage(pos)}`" :tip="closedMarginLeverageTip()" />
            <span class="pos-status-badge" :class="{ 'st-liquidated': pos.status === 'LIQUIDATED', 'st-adl': pos.status === 'ADL_CLOSED', 'st-insured': pos.status === 'INSURED_DELEVERAGED', 'st-closed': pos.status === 'CLOSED' }">
              {{ closedStatusLabel(pos) }}
            </span>
            <MetricHelp :label="closedStatusLabel(pos)" :tip="closedStatusTip(pos)" />
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.grossRealizedPnl') }} ({{ posQuoteSymbol(pos) }})</span>
                <MetricHelp :label="t('futures.positions.grossRealizedPnl')" :tip="t('futures.positions.grossRealizedPnlTip')" />
              </div>
              <div class="pos-cell-value pos-big" :class="{ 'text-green': calcGrossRealizedPnl(pos).startsWith('+'), 'text-red': calcGrossRealizedPnl(pos).startsWith('-') }">{{ formatPositionQuote(pos, calcGrossRealizedPnl(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.adlWithheldPnl') }} ({{ posQuoteSymbol(pos) }})</span>
                <MetricHelp :label="t('futures.positions.adlWithheldPnl')" :tip="t('futures.positions.adlWithheldPnlTip')" />
              </div>
              <div class="pos-cell-value pos-big" :class="{ 'text-red': calcADLWithheldPnl(pos).startsWith('-') }">{{ formatPositionQuote(pos, calcADLWithheldPnl(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.netRealizedPnl') }} ({{ posQuoteSymbol(pos) }})</span>
                <MetricHelp :label="t('futures.positions.netRealizedPnl')" :tip="t('futures.positions.netRealizedPnlTip')" />
              </div>
              <div class="pos-cell-value pos-big" :class="{ 'text-green': formatSignedBig(pos.realized_pnl).startsWith('+'), 'text-red': formatSignedBig(pos.realized_pnl).startsWith('-') }">{{ formatPositionQuote(pos, formatSignedBig(pos.realized_pnl)) }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-2">
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.closedRoi') }}</span>
                <MetricHelp :label="t('futures.positions.closedRoi')" :tip="t('futures.positions.closedRoiTip')" />
              </div>
              <div class="pos-cell-value pos-big" :class="{ 'text-green': calcClosedRoi(pos).startsWith('+'), 'text-red': calcClosedRoi(pos).startsWith('−') }">{{ calcClosedRoi(pos) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.closedQty') }}</span>
                <MetricHelp :label="t('futures.positions.closedQty')" :tip="t('futures.positions.closedQtyTip')" />
              </div>
              <div class="pos-cell-value">{{ formatPositionAmount(pos.closed_qty, posBaseToken(pos)) }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.settledFunding') }}</span>
                <MetricHelp :label="t('futures.positions.settledFunding')" :tip="t('futures.positions.settledFundingTip')" />
              </div>
              <div class="pos-cell-value" :class="fundingClass(pos.settled_funding)">{{ formatPositionQuote(pos, calcSettledFunding(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.lastSettledFunding') }}</span>
                <MetricHelp :label="t('futures.positions.lastSettledFunding')" :tip="t('futures.positions.lastSettledFundingTip')" />
              </div>
              <div class="pos-cell-value" :class="fundingClass(pos.last_settled_funding || pos.display_funding)">{{ formatPositionQuote(pos, calcLastSettledFunding(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.initialMargin') }}</span>
                <MetricHelp :label="t('futures.positions.initialMargin')" :tip="t('futures.positions.initialMarginTip')" />
              </div>
              <div class="pos-cell-value">{{ formatPositionAmount(pos.initial_margin, posQuoteToken(pos)) }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-row-3">
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.finalEntryPrice') }} ({{ posQuoteSymbol(pos) }})</span>
                <MetricHelp :label="t('futures.positions.finalEntryPrice')" :tip="t('futures.positions.finalEntryPriceTip')" />
              </div>
              <div class="pos-cell-value">{{ formatPositionPrice(pos, pos.entry_price) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.exitAvgPrice') }} ({{ posQuoteSymbol(pos) }})</span>
                <MetricHelp :label="t('futures.positions.exitAvgPrice')" :tip="t('futures.positions.exitAvgPriceTip')" />
              </div>
              <div class="pos-cell-value">{{ formatPositionPrice(pos, calcExitAvgPrice(pos)) }}</div>
            </div>
            <div class="pos-cell">
              <div class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.maxOi') }}</span>
                <MetricHelp :label="t('futures.positions.maxOi')" :tip="t('futures.positions.maxOiTip')" />
              </div>
              <div class="pos-cell-value">{{ formatPositionAmount(pos.max_quantity, posBaseToken(pos)) }}</div>
            </div>
          </div>

          <div class="pos-card-row pos-card-timeline">
            <div class="pos-timeline-row">
              <span class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.openedAt') }}</span>
                <MetricHelp :label="t('futures.positions.openedAt')" :tip="t('futures.positions.openedAtTip')" />
              </span>
              <span class="pos-cell-value pos-time-val">#{{ pos.open_height }}</span>
            </div>
            <div class="pos-timeline-row">
              <span class="pos-cell-label pos-metric-label">
                <span>{{ t('futures.positions.closedAt') }}</span>
                <MetricHelp :label="t('futures.positions.closedAt')" :tip="t('futures.positions.closedAtTip')" />
              </span>
              <span class="pos-cell-value pos-time-val">#{{ pos.close_height || '—' }}</span>
            </div>
          </div>
        </div>
        <div v-if="!positionsLoading && !positionsError && !closedHistoryNotice && closedPositions.length === 0" class="empty-trades">{{ t('futures.positions.noClosed') }}</div>
        <button
          v-if="closedPositionsHasMore"
          class="closed-load-more"
          :disabled="closedPositionsLoading"
          @click="loadClosedPositions(true)"
        >
          {{ closedPositionsLoading ? t('trading.myOrders.loading') : t('futures.positions.loadMore') }}
        </button>
      </div>

      <div v-if="closeResult" class="order-result error">{{ closeResult }}</div>

                                    
      <Teleport to="body">
        <div v-if="marginModal.show" class="margin-overlay" @click.self="marginModal.show = false">
          <div class="margin-dialog">
            <h4>{{ marginModal.mode === 'add' ? t('futures.margin.add') : t('futures.margin.remove') }}</h4>
            <p class="margin-pos-id">Position: {{ marginModal.posId.slice(0,12) }}…</p>
            <p v-if="marginModalPosKind === 'closing'" class="margin-closing-note">
              {{ ui('主钱包接管模式：本次追加保证金将直接从主钱包扣除。', 'Main wallet takeover: this margin top-up will be funded from your main wallet.') }}
            </p>
            <div v-if="marginModal.mode === 'remove'" class="max-row">
              <span class="max-label">{{ t('futures.margin.maxRemovable') }} <b>{{ fmtPerpAmt(maxRemovable, marginQuoteToken()) }}</b></span>
              <button class="max-btn" @click="marginAmount = inputAmount(maxRemovable, marginQuoteToken())">MAX</button>
            </div>
            <input v-model="marginAmount" type="number" min="0" step="any" class="o-input" placeholder="Amount" />
            <button class="submit-margin-btn" :class="marginModal.mode" @click="submitMargin" :disabled="marginLoading || !marginAmount">
              {{ marginLoading ? t('trading.submitting') : (marginModal.mode === 'add' ? '+' : '−') }}
            </button>
            <div v-if="marginResult" class="order-result" :class="{ error: marginResultKind === 'error' }">{{ marginResult }}</div>
          </div>
        </div>
      </Teleport>
    </section>

                         
    <section class="panel my-orders-section">
      <div class="my-orders-top">
        <div class="section-header">
          <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z"/><path d="M14 2v6h6"/><path d="M16 13H8"/><path d="M16 17H8"/><path d="M10 9H8"/></svg>
          <h3>{{ t('trading.myOrders.title') }}</h3>
          <HistoryNotice :notice="orderNotice" />
          <div class="live-tag" v-if="wallet.connected && myOrdersLoading">{{ t('trading.myOrders.loading') }}</div>
        </div>

        <div v-if="wallet.connected" class="my-orders-tabs">
          <button :class="['mo-tab', { active: myOrdersTab === 'open' }]" @click="myOrdersTab = 'open'">{{ t('trading.myOrders.open') }}</button>
          <button :class="['mo-tab', { active: myOrdersTab === 'filled' }]" @click="myOrdersTab = 'filled'">{{ t('trading.myOrders.filled') }}</button>
          <button :class="['mo-tab', { active: myOrdersTab === 'all' }]" @click="myOrdersTab = 'all'">{{ t('trading.myOrders.all') }}</button>
        </div>
      </div>
      <div v-if="!wallet.connected" class="empty-trades my-orders-connect">{{ ui('连接钱包后查看自己的委托。', 'Connect your wallet to view your orders.') }}</div>
      <template v-else>
        <div v-if="myOrdersError" class="error-notice">{{ myOrdersError }}</div>

        <div class="mo-table-header">
          <span>{{ t('trading.myOrders.side') }}</span>
          <span>{{ t('trading.myOrders.type') }}</span>
          <span>{{ t('trading.price') }}</span>
          <span>{{ t('trading.amount') }}</span>
          <span>{{ t('trading.myOrders.filledCol') }}</span>
          <span>{{ t('trading.myOrders.lev') }}</span>
          <span>{{ t('trading.myOrders.height') }}</span>
          <span>{{ t('trading.myOrders.status') }}</span>
          <span>{{ t('trading.myOrders.orderId') }}</span>
          <span>{{ t('trading.myOrders.tx') }}</span>
          <span class="text-right">{{ t('trading.myOrders.action') }}</span>
        </div>

        <div class="mo-list">
          <div v-for="order in myOrders" :key="order.order_id" v-order-type="order" class="mo-row">
            <span :class="['mo-side', order.side]">{{ order.side.toUpperCase() }}</span>
            <span class="mo-mono" :title="orderKind(order) === 'unavailable' ? t('trading.myOrders.unavailableTip') : undefined">{{ orderKind(order) === 'system' ? '—' : t('trading.myOrders.' + orderKind(order)) }}</span>
            <span class="mo-mono" :data-label="t('trading.price')">{{ orderKind(order) === 'limit' || orderKind(order) === 'system' ? formatPrice(order.price) : '—' }}</span>
            <span class="mo-mono" :data-label="t('trading.amount')">{{ fmtPerpAmt(order.amount, baseAmountToken) }}</span>
            <span class="mo-mono" :data-label="t('trading.myOrders.filledCol')">{{ fmtPerpAmt(order.filled_base || '0', baseAmountToken) }}</span>
            <span class="leverage-badge" :data-label="t('trading.myOrders.lev')">{{ order.leverage }}x</span>
            <span class="mo-mono" :data-label="t('trading.myOrders.height')">{{ order.create_height || '-' }}</span>
            <span>
              <span :class="['mo-status', 'st-' + order.status]">{{ order.status === 'open' && orderCoverage.open_orders_unverified ? ui('待核实', 'Unverified') : order.status }}</span>
              <span v-if="order.is_close && order.status !== 'closed' && order.status !== 'liquidated'" class="close-badge">CLOSE</span>
              <span :class="['order-owner-tag', orderOwnerKind(order.owner)]" data-testid="future-order-owner-badge">
                {{ orderOwnerKind(order.owner) === 'session_local' ? ui('快捷交易 ⚡', 'One-Click ⚡') : orderOwnerKind(order.owner) === 'session_remote' ? ui('快捷账户（本页未载入）', 'Quick-trade (Not in tab)') : ui('主钱包', 'Main Wallet') }}
              </span>
            </span>
            <span class="mo-oid" :data-label="t('trading.myOrders.orderId')" :title="order.order_id" @click="copyOrderId(order.order_id)">
              {{ copiedOrderId === order.order_id ? '✓ ' + t('trading.myOrders.copied') : order.order_id.slice(0, 10) + '…' }}
            </span>
            <span v-if="orderKind(order) === 'system'" class="mo-mono" :data-label="t('trading.myOrders.tx')">{{ t('trading.myOrders.system') }}</span>
            <button v-else type="button" class="mo-tx" :data-label="t('trading.myOrders.tx')" :title="order.order_id" @click="emit('selectTx', order.order_id)">{{ order.order_id.slice(0, 10) }}…</button>
            <span class="text-right">
              <button v-if="order.status === 'open' && !orderCoverage.open_orders_unverified && !order.is_close" class="cancel-btn" :disabled="cancellingOrderId === order.order_id" @click="cancelFutureOrder(order)">
                {{ cancellingOrderId === order.order_id ? '…' : t('trading.myOrders.cancel') }}
              </button>
            </span>
          </div>
          <div v-if="!myOrdersError && !myOrdersLoading && myOrders.length === 0" class="empty-trades">{{ orderNotice ? ui('可查记录中暂无符合条件的委托。', 'No matching orders in the available records.') : t('trading.myOrders.noOrders') }}</div>
          <div v-if="cancelOrderResult" class="order-result error">{{ cancelOrderResult }}</div>
        </div>
      </template>
    </section>
    </div>
    </div>
    <LimitPriceDeviationModal
      :show="Boolean(pendingPriceConfirm)"
      :pair-display="pendingPriceConfirm?.pairDisplay || selectedPairDisplay"
      :side="pendingPriceConfirm?.side || orderSide"
      :limit-price-text="pendingPriceConfirm?.priceDisplay || ''"
      :reference-price-text="pendingPriceConfirm?.refPriceDisplay || ''"
      :reference-source="pendingPriceConfirm?.refSource || 'mark'"
      :quote-symbol="pendingPriceConfirm?.quoteSymbol || quoteSymbol"
      :amount-text="pendingPriceConfirm?.amountDisplay || ''"
      :base-symbol="pendingPriceConfirm?.baseSymbol || baseSymbol"
      :leverage="pendingPriceConfirm?.leverage"
      :deviation-text="pendingPriceConfirm?.deviationText || ''"
      @confirm="confirmOrderSubmit"
      @cancel="cancelPriceConfirm"
    />
  </div>
</template>

<style scoped>
.action-bar {
  display: flex; justify-content: flex-start; align-items: center; gap: 10px;
  background: rgba(13, 17, 23, 0.4);
  position: relative; z-index: 10; overflow: visible; flex-wrap: wrap;
}
.market-switch {
  display: flex; gap: 0; background: rgba(0, 0, 0, 0.3);
  border: 1px solid rgba(255,255,255,0.05); border-radius: 8px; padding: 3px;
}
.switch-btn {
  background: transparent; border: none; color: #64748b;
  padding: 6px 16px; border-radius: 6px; font-size: 0.8rem; font-weight: 700;
  cursor: pointer; transition: all 0.2s; font-family: inherit;
}
.switch-btn:hover { color: #818cf8; }
.switch-btn.active { background: rgba(99,102,241,0.18); color: #818cf8; }

.settings-group { display: flex; gap: 20px; align-items: center; margin-left: 0; }
.setting-item { display: flex; flex-direction: row; align-items: center; gap: 10px; }
.setting-item label { font-size: 0.65rem; font-weight: 800; color: #475569; text-transform: uppercase; letter-spacing: 0.05em; }

.select-box {
  display: flex; align-items: center; gap: 10px;
  background: rgba(0, 0, 0, 0.2); border: 1px solid rgba(255, 255, 255, 0.05);
  border-radius: 10px; padding: 2px 12px;
}
.select-box .icon { color: #6366f1; }
.select-box select {
  background: transparent; border: none; color: #fff;
  padding: 8px 0; font-size: 0.85rem; font-weight: 600; outline: none;
}

.refresh-orb {
  width: 32px; height: 32px; border-radius: 8px;
  background: rgba(99, 102, 241, 0.1); border: 1px solid rgba(99, 102, 241, 0.2);
  display: flex; align-items: center; justify-content: center;
  color: #818cf8; cursor: pointer; transition: all 0.2s; flex-shrink: 0; margin-left: auto;
}
.refresh-orb:hover { background: #6366f1; color: #fff; }

                                                      
.market-inline { display: flex; align-items: center; gap: 14px; flex: 1 1 320px; flex-wrap: wrap; min-width: 0; }
.mi-item { display: inline-flex; align-items: baseline; gap: 6px; white-space: nowrap; }
.market-inline:focus-visible { outline: 1px solid #818cf8; outline-offset: 1px; }
@media (max-width: 1099px) {
  .market-inline {
    grid-column: 1 / -1;
    grid-row: 2;
    flex-wrap: nowrap;
    overflow-x: auto;
    overscroll-behavior-x: contain;
    scrollbar-width: thin;
    scrollbar-color: #4b5166 transparent;
    padding-block: 3px;
  }
  .market-inline .mi-item { flex: none; }
}
.mi-label { font-size: 0.65rem; font-weight: 700; color: #64748b; text-transform: uppercase; letter-spacing: 0.04em; }
.mi-val { font-size: 0.9rem; font-weight: 800; color: #fff; font-family: 'JetBrains Mono', monospace; line-height: 1.2; }
.mi-val.mark { color: #818cf8; }
.mi-val.spot { color: #60a5fa; }
.mi-val.insurance { color: #fbbf24; }
.mi-val.next-funding { color: #34d399; }
.mi-note { font-size: 0.7rem; color: #94a3b8; font-weight: 600; }
.text-green { color: #10b981 !important; }
.text-red { color: #ef4444 !important; }

.section-header {
  display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 20px;
}
.section-header svg { flex-shrink: 0; }
.section-header h3 { margin: 0; font-size: 1rem; font-weight: 700; color: #fff; white-space: nowrap; flex: 0 0 auto; }
.ob-controls label { font-size: 0.62rem; font-weight: 800; color: #64748b; text-transform: uppercase; }
.ob-controls select {
  min-width: 60px; height: 25px; background: rgba(0,0,0,0.28);
  border: 1px solid rgba(255,255,255,0.08); border-radius: 8px;
  color: #e2e8f0; font-size: 0.72rem; font-weight: 700; outline: none;
}
.ob-controls select:focus { border-color: rgba(99,102,241,0.55); }

.live-tag {
  background: rgba(239, 68, 68, 0.1); color: #ef4444; border: 1px solid rgba(239, 68, 68, 0.2);
  padding: 2px 8px; border-radius: 4px; font-size: 0.6rem; font-weight: 900;
  animation: pulse 2s infinite;
}
.ob-count { font-size: 0.7rem; font-weight: 800; color: #818cf8; background: rgba(99,102,241,0.1); padding: 2px 8px; border-radius: 6px; }

                       
.ob-row:hover { background: rgba(255,255,255,0.02); }
.row-bg { position: absolute; height: 100%; top: 0; right: 0; pointer-events: none; opacity: 0.1; transition: width 0.5s; }

.ask .price-val { color: #ef4444; font-weight: 700; }
.ask .row-bg { background: #ef4444; }
.bid .price-val { color: #10b981; font-weight: 700; }
.bid .row-bg { background: #10b981; }

.conf-stats { display: flex; align-items: center; justify-content: flex-end; position: relative; z-index: 1; }
.c-badge { font-size: 0.6rem; background: #10b98122; color: #10b981; padding: 2px 4px; border-radius: 4px; }

.spread-banner {
  text-align: center; padding: 5px 0; margin: 2px 0; overflow-wrap: anywhere;
  background: rgba(255, 255, 255, 0.02); border-radius: 8px;
  flex-shrink: 0;
}
.price-big { font-size: 1.25rem; font-weight: 800; color: #fff; line-height: 1.2; }
.usd-approx { font-size: 0.7rem; color: #64748b; margin-top: 2px; }

                   
.th-table-header {
  display: grid; grid-template-columns: 1fr 1fr 1fr;
  font-size: 0.65rem; font-weight: 800; color: #475569;
  text-transform: uppercase; padding: 10px 0;
}

.trades-viewport { max-height: 280px; overflow-y: auto; padding-right: 4px; }
.trades-viewport::-webkit-scrollbar { width: 4px; }
.trades-viewport::-webkit-scrollbar-thumb { background: rgba(99,102,241,0.25); border-radius: 2px; }
.trade-item {
  display: grid; grid-template-columns: 1fr 1fr 1fr;
  padding: 8px 0; border-bottom: 1px solid rgba(255,255,255,0.02);
  font-size: 0.8rem; font-family: 'JetBrains Mono', monospace;
}
.t-price.buy { color: #10b981; }
.t-price.sell { color: #ef4444; }

.t-vol-group { display: flex; align-items: center; justify-content: flex-end; gap: 10px; }
.side-tick { width: 4px; height: 12px; border-radius: 2px; }
.side-tick.buy { background: #10b981; }
.side-tick.sell { background: #ef4444; }

.liq-badge {
  font-size: 0.6rem; font-weight: 800; background: rgba(239,68,68,0.15); color: #f87171;
  padding: 2px 6px; border-radius: 4px; white-space: nowrap;
}

.spin { animation: spin 1s linear infinite; }
@keyframes pulse { 0% { opacity: 0.5; } 50% { opacity: 1; } 100% { opacity: 0.5; } }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

.error-notice { color: #ef4444; font-size: 0.75rem; background: #ef444411; padding: 10px; border-radius: 8px; margin-bottom: 20px; }
.history-sync-notice, .funding-availability-notice { color: #fbbf24; font-size: 0.75rem; line-height: 1.5; background: #fbbf2411; padding: 10px 12px; border-radius: 8px; margin-bottom: 16px; }
.empty-trades { text-align: center; padding: 40px; color: #334155; }

                   
.pair-combobox { position: relative; }
.pair-display {
  display: flex; align-items: center; gap: 8px;
  background: linear-gradient(135deg, rgba(56, 189, 248, 0.24), rgba(99, 102, 241, 0.34));
  border: 1.5px solid #60a5fa;
  box-shadow: 0 0 0 1px rgba(56, 189, 248, 0.35), 0 0 18px rgba(56, 189, 248, 0.38), 0 0 32px rgba(99, 102, 241, 0.28), inset 0 1px 0 rgba(255, 255, 255, 0.22);
  border-radius: 9px; padding: 6px 13px; cursor: pointer; transition: border-color 0.2s, background 0.2s, box-shadow 0.2s;
  width: 100%; font: inherit; text-align: left;
}
.pair-display:hover, .pair-combobox.open .pair-display {
  background: linear-gradient(135deg, rgba(56, 189, 248, 0.36), rgba(129, 140, 248, 0.48));
  border-color: #7dd3fc;
  box-shadow: 0 0 0 2px rgba(56, 189, 248, 0.45), 0 0 24px rgba(56, 189, 248, 0.55), 0 0 42px rgba(99, 102, 241, 0.4), inset 0 1px 0 rgba(255, 255, 255, 0.32);
}
.pair-display .icon { color: #7dd3fc; }
.pair-current { color: #fff; font-size: 0.88rem; font-weight: 700; min-width: 80px; text-shadow: 0 0 10px rgba(125, 211, 252, 0.45); }
.chevron { color: #7dd3fc; transition: transform 0.2s; margin-left: auto; filter: drop-shadow(0 0 4px rgba(56, 189, 248, 0.6)); }
.chevron.rotated { transform: rotate(180deg); }

.custom-pair-builder {
  padding: 4px 2px 8px; margin-bottom: 8px; border-bottom: 1px solid rgba(255,255,255,0.06);
}
.custom-pair-title { color: #94a3b8; font-size: 0.72rem; margin: 0 2px 6px; }
.custom-pair-hint { color: #94a3b8; font-size: 0.68rem; margin: 0 2px 8px; }
.custom-pair-open {
  display: block; width: 100%; margin-top: 8px; border: 0; border-radius: 8px;
  padding: 8px 12px; color: #fff; background: #4f46e5; cursor: pointer; font-size: 0.8rem;
}
.custom-pair-open:hover:not(:disabled) { background: #5b50ec; }
.custom-pair-open:disabled { opacity: 0.4; cursor: not-allowed; }
.custom-pair-error { color: #f87171; font-size: 0.68rem; margin-top: 5px; }

                 
.wallet-pill { font-size: 0.65rem; font-weight: 700; padding: 3px 10px; border-radius: 99px; }
.wallet-pill.connected { background: rgba(16,185,129,0.1); color: #34d399; border: 1px solid rgba(16,185,129,0.2); }
.wallet-pill.disconnected { background: rgba(239,68,68,0.08); color: #f87171; border: 1px solid rgba(239,68,68,0.15); }
.order-notice { font-size: 0.85rem; color: #475569; padding: 20px; text-align: center; }
.side-tabs { display: flex; gap: 0; background: rgba(0,0,0,0.3); border-radius: 7px; padding: 2px; margin-bottom: 8px; }
.side-btn { flex: 1; border: none; background: transparent; color: #64748b; padding: 9px; border-radius: 7px; font-size: 0.9rem; font-weight: 800; cursor: pointer; transition: all 0.2s; }
.side-btn.buy.active { background: rgba(16,185,129,0.2); color: #10b981; }
.side-btn.sell.active { background: rgba(239,68,68,0.15); color: #ef4444; }
.o-field { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.o-field label { font-size: 0.65rem; font-weight: 800; color: #475569; text-transform: uppercase; }
.o-input { width: 100%; min-width: 0; box-sizing: border-box; background: rgba(0,0,0,0.3); border: 1px solid rgba(255,255,255,0.07); border-radius: 10px; color: #fff; padding: 10px 12px; font-size: 0.9rem; outline: none; transition: border-color 0.2s; }
.o-input:focus { border-color: rgba(99,102,241,0.5); }
.balance-strip {
  display: grid; gap: 3px; margin-bottom: 8px;
}
.balance-strip > div {
  display: flex; justify-content: space-between; align-items: center; gap: 10px;
  background: rgba(15,23,42,0.62); border: 1px solid rgba(255,255,255,0.06);
  border-radius: 5px; padding: 4px 6px; min-width: 0;
}
.balance-strip span { color: #64748b; font-size: 0.68rem; font-weight: 800; text-transform: uppercase; }
.balance-strip b { color: #e2e8f0; font-family: 'JetBrains Mono', monospace; font-size: 0.75rem; overflow-wrap: anywhere; text-align: right; }
.input-with-action { display: flex; gap: 8px; }
.input-with-action .o-input { flex: 1; min-width: 0; }
.inline-mini-btn {
  border: 1px solid rgba(99,102,241,0.28); background: rgba(99,102,241,0.1);
  color: #a5b4fc; border-radius: 8px; padding: 0 10px; font-size: 0.72rem;
  font-weight: 800; cursor: pointer; font-family: inherit;
}
.inline-mini-btn:hover { background: rgba(99,102,241,0.2); color: #fff; }
.percent-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 4px; margin: 0 0 8px; }
.percent-row button {
  border: 1px solid rgba(255,255,255,0.07); background: rgba(255,255,255,0.03);
  color: #94a3b8; border-radius: 7px; padding: 6px 0; font-size: 0.72rem;
  font-weight: 800; cursor: pointer; font-family: inherit;
}
.percent-row button:hover { color: #f1f5f9; border-color: rgba(99,102,241,0.35); }
.order-summary {
  display: flex; flex-direction: column; gap: 5px; margin-bottom: 8px;
  background: rgba(2,6,23,0.38); border: 1px solid rgba(255,255,255,0.06);
  border-radius: 10px; padding: 10px; position: relative; overflow: visible;
}
.summary-row { display: flex; justify-content: space-between; gap: 12px; align-items: center; }
.summary-row span { color: #64748b; font-size: 0.72rem; font-weight: 700; }
.summary-row b { color: #e2e8f0; font-family: 'JetBrains Mono', monospace; font-size: 0.74rem; text-align: right; overflow-wrap: anywhere; }
.summary-note { color: #64748b; font-size: 0.72rem; line-height: 1.35; padding-top: 4px; border-top: 1px solid rgba(255,255,255,0.05); }
.ticket-body .order-fields { grid-template-columns: minmax(0, 1fr) minmax(64px, .55fr); }
.ticket-body .price-field { grid-column: 1 / -1; }
.form-hint { margin: -2px 0 12px; font-size: 0.75rem; line-height: 1.4; }
.form-hint.error { color: #f87171; }
.submit-order-btn { width: 100%; padding: 13px; border: none; border-radius: 11px; font-size: 0.95rem; font-weight: 800; cursor: pointer; transition: all 0.2s; letter-spacing: 0.02em; }
.submit-order-btn:disabled { opacity: 0.4; cursor: not-allowed; }
.submit-order-btn.buy { background: linear-gradient(135deg,#10b981,#34d399); color: #fff; box-shadow: 0 4px 20px rgba(16,185,129,0.3); }
.submit-order-btn.buy:hover:not(:disabled) { opacity: 0.85; transform: translateY(-1px); }
.submit-order-btn.sell { background: linear-gradient(135deg,#ef4444,#f87171); color: #fff; box-shadow: 0 4px 20px rgba(239,68,68,0.3); }
.submit-order-btn.sell:hover:not(:disabled) { opacity: 0.85; transform: translateY(-1px); }
.order-result { margin-top: 12px; font-size: 0.8rem; color: #34d399; padding: 10px; background: rgba(16,185,129,0.08); border-radius: 9px; }
.order-result.error { color: #f87171; background: rgba(239,68,68,0.08); }

               
.bottom-grid { display: grid; grid-template-columns: 1fr 1fr; gap: var(--trade-gap); min-width: 0; }
.bottom-grid > .panel { min-width: 0; overflow-x: auto; }
@media (max-width: 1280px) { .bottom-grid { grid-template-columns: 1fr; } }
.my-orders-section { --my-order-columns: .5fr .65fr 1fr 1fr 1fr .5fr .7fr .8fr 1.1fr 1.1fr .7fr; }
.my-orders-tabs { display: flex; gap: 0; background: rgba(0,0,0,0.3); border-radius: 10px; padding: 4px; margin-bottom: 16px; }
.mo-tab { flex: 1; border: none; background: transparent; color: #64748b; padding: 7px; border-radius: 7px; font-size: 0.8rem; font-weight: 700; cursor: pointer; transition: all 0.2s; font-family: inherit; }
.mo-tab.active { background: rgba(99,102,241,0.15); color: #818cf8; }

.mo-table-header {
  display: grid; grid-template-columns: var(--my-order-columns);
  font-size: 0.65rem; font-weight: 800; color: #475569;
  text-transform: uppercase; padding: 8px 0; border-bottom: 1px solid rgba(255,255,255,0.04);
}

.mo-row {
  display: grid; grid-template-columns: var(--my-order-columns);
  padding: 9px 0; border-bottom: 1px solid rgba(255,255,255,0.02);
  font-size: 0.8rem; font-family: 'JetBrains Mono', monospace; align-items: center;
}

.mo-tx { overflow: hidden; padding: 0; border: 0; background: none; color: #818cf8; text-align: start; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; font: inherit; font-size: 0.72rem; }
.mo-tx:hover { color: #a5b4fc; text-decoration: underline; }
.mo-oid { color: #94a3b8; cursor: pointer; font-size: 0.72rem; }
.mo-oid:hover { color: #cbd5e1; }

.mo-side { font-weight: 800; font-size: 0.7rem; }
.mo-side.buy { color: #10b981; }
.mo-side.sell { color: #ef4444; }
.mo-mono { color: #94a3b8; }

.mo-status { font-size: 0.65rem; font-weight: 700; padding: 2px 8px; border-radius: 4px; text-transform: uppercase; }
.st-open { background: rgba(99,102,241,0.1); color: #818cf8; }
.st-filled { background: rgba(16,185,129,0.1); color: #10b981; }
.st-cancelled { background: rgba(239,68,68,0.08); color: #f87171; }
.st-closed { background: rgba(96,165,250,0.1); color: #60a5fa; }
.st-liquidated { background: rgba(239,68,68,0.15); color: #ef4444; font-weight: 800; }
.close-badge { font-size: 0.55rem; font-weight: 800; background: rgba(251,191,36,0.15); color: #fbbf24; padding: 1px 5px; border-radius: 3px; margin-left: 4px; }

                               
.positions-section { }
.pos-list {
  display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 14px; padding-top: 10px;
}
.pos-card {
  display: flex; flex-direction: column; gap: 14px;
  padding: 16px 18px; border-radius: 12px;
  background: rgba(255,255,255,0.02); border: 1px solid rgba(255,255,255,0.05);
}
.pos-card-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.pos-side-tag {
  font-weight: 800; font-size: 0.7rem; letter-spacing: 0.04em;
  padding: 3px 8px; border-radius: 5px;
}
.pos-side-tag.long { background: rgba(16,185,129,0.15); color: #10b981; }
.pos-side-tag.short { background: rgba(239,68,68,0.15); color: #ef4444; }
.pos-card-pair { color: #fff; font-weight: 800; font-size: 1rem; letter-spacing: 0.02em; }
.pos-card-chip {
  font-size: 0.65rem; font-weight: 700; color: #94a3b8;
  padding: 2px 7px; border-radius: 4px; background: rgba(255,255,255,0.05);
}
.pos-card-row { display: grid; gap: 12px; }
.pos-card-row-2 { grid-template-columns: 1fr 1fr; }
.pos-card-row-3 { grid-template-columns: repeat(3, 1fr); }
.pos-cell { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.pos-cell-right { align-items: flex-end; text-align: right; }
.pos-cell-label { font-size: 0.65rem; color: #64748b; font-weight: 600; }
.pos-metric-label { display: inline-flex; align-items: center; min-width: 0; }
.pos-cell-value {
  font-size: 0.85rem; font-weight: 700; color: #cbd5e1;
  font-family: 'JetBrains Mono', monospace;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.pos-big { font-size: 1.25rem; font-weight: 800; letter-spacing: 0.01em; }
.pos-margin-val { color: #fbbf24; }
.pos-liq-val { color: #f97316; }
.risk-panel {
  display: flex; flex-direction: column; gap: 8px;
  border: 1px solid rgba(255,255,255,0.07); border-radius: 10px;
  padding: 10px 12px; background: rgba(15,23,42,0.55);
}
.risk-panel.ok { border-color: rgba(16,185,129,0.18); }
.risk-panel.warn { border-color: rgba(251,191,36,0.28); background: rgba(251,191,36,0.06); }
.risk-panel.danger { border-color: rgba(239,68,68,0.34); background: rgba(239,68,68,0.08); }
.risk-head, .risk-meta { display: flex; justify-content: space-between; gap: 10px; align-items: center; }
.risk-head span { font-size: 0.75rem; font-weight: 900; color: #e2e8f0; }
.risk-head b { font-size: 0.72rem; color: #94a3b8; font-family: 'JetBrains Mono', monospace; }
.risk-meter { height: 7px; border-radius: 999px; overflow: hidden; background: rgba(255,255,255,0.06); }
.risk-meter span { display: block; height: 100%; min-width: 4px; border-radius: inherit; background: #10b981; }
.risk-panel.warn .risk-meter span { background: #fbbf24; }
.risk-panel.danger .risk-meter span { background: #ef4444; }
.risk-meta span { color: #64748b; font-size: 0.68rem; font-weight: 700; font-family: 'JetBrains Mono', monospace; }
.pos-card-actions { display: flex; gap: 8px; padding-top: 4px; }
.pos-action-btn {
  flex: 1; padding: 9px 12px; border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.08); background: rgba(255,255,255,0.03);
  color: #cbd5e1; font-size: 0.75rem; font-weight: 700; letter-spacing: 0.02em;
  cursor: pointer; transition: all 0.2s;
}
.pos-action-btn:hover:not(:disabled) { background: rgba(255,255,255,0.07); color: #fff; }
.pos-action-btn.add:hover:not(:disabled) { background: rgba(16,185,129,0.18); color: #10b981; border-color: rgba(16,185,129,0.35); }
.pos-action-btn.remove:hover:not(:disabled) { background: rgba(239,68,68,0.15); color: #f87171; border-color: rgba(239,68,68,0.35); }
.pos-action-btn.close { background: rgba(249,115,22,0.1); color: #f97316; border-color: rgba(249,115,22,0.25); }
.pos-action-btn.close:hover:not(:disabled) { background: rgba(249,115,22,0.22); }
.pos-action-btn:disabled { opacity: 0.4; cursor: not-allowed; }
.pos-tabs { display: flex; gap: 4px; margin-left: 12px; }
.pos-tab {
  padding: 5px 12px; border-radius: 7px; border: 1px solid transparent;
  background: transparent; color: #64748b; font-size: 0.72rem; font-weight: 700;
  cursor: pointer; transition: all 0.15s; letter-spacing: 0.02em;
}
.pos-tab:hover { color: #cbd5e1; background: rgba(255,255,255,0.04); }
.pos-tab.active { color: #f1f5f9; background: rgba(255,255,255,0.06); border-color: rgba(255,255,255,0.1); }
.pos-card-closed { opacity: 0.95; }
.closed-load-more {
  align-self: center; min-width: 128px; padding: 8px 18px; border-radius: 8px;
  border: 1px solid rgba(255,255,255,0.1); background: rgba(255,255,255,0.04);
  color: #cbd5e1; font-size: 0.75rem; font-weight: 700; font-family: inherit;
  cursor: pointer; transition: all 0.15s;
}
.closed-load-more:hover:not(:disabled) { color: #fff; background: rgba(255,255,255,0.08); }
.closed-load-more:disabled { opacity: 0.5; cursor: not-allowed; }
.pos-status-badge {
  margin-left: auto; font-size: 0.65rem; font-weight: 800; letter-spacing: 0.04em;
  padding: 3px 9px; border-radius: 5px;
}
.pos-status-badge.st-closed { background: rgba(96,165,250,0.12); color: #60a5fa; }
.pos-status-badge.st-liquidated { background: rgba(239,68,68,0.15); color: #ef4444; }
.pos-status-badge.st-adl { background: rgba(168,85,247,0.15); color: #c084fc; }
.pos-status-badge.st-insured { background: rgba(14,165,233,0.15); color: #38bdf8; }
.pos-card-timeline { display: flex; flex-direction: column; gap: 8px; padding-top: 4px; border-top: 1px solid rgba(255,255,255,0.05); }
.pos-timeline-row { display: flex; justify-content: space-between; align-items: center; }
.pos-time-val { color: #94a3b8; font-size: 0.78rem; font-weight: 600; font-family: 'JetBrains Mono', monospace; }
.close-all-btn {
  margin-left: auto; padding: 5px 12px; border-radius: 7px; border: 1px solid rgba(249,115,22,0.3);
  background: rgba(249,115,22,0.1); color: #f97316; font-size: 0.72rem; font-weight: 800;
  cursor: pointer; transition: all 0.2s; letter-spacing: 0.02em;
}
.close-all-btn:hover:not(:disabled) { background: rgba(249,115,22,0.22); }
.close-all-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.cancel-btn {
  padding: 4px 10px; border: 1px solid rgba(239,68,68,0.3); border-radius: 6px;
  background: rgba(239,68,68,0.08); color: #f87171; font-size: 0.7rem; font-weight: 700;
  cursor: pointer; transition: all 0.2s; font-family: inherit;
}
.cancel-btn:hover:not(:disabled) { background: rgba(239,68,68,0.2); }
.cancel-btn:disabled { opacity: 0.5; cursor: not-allowed; }
@media (max-width: 768px) {
  .market-inline { scrollbar-width: none; }
  .market-inline::-webkit-scrollbar { display: none; }
  .pos-list { grid-template-columns: minmax(0, 1fr); gap: 10px; }
  .pos-card { padding: 12px; gap: 10px; }
  .pos-big { font-size: 1.05rem; }
  .pos-tabs { margin-left: 0; }
  .risk-head, .risk-meta { flex-wrap: wrap; gap: 4px 10px; }
  .pos-card-actions { flex-wrap: wrap; }
  .pos-action-btn { min-height: 38px; padding: 8px 10px; }
  .pos-close-inline { flex: 1 1 100%; justify-content: flex-end; }
  .pos-close-confirm-btn, .pos-close-cancel-btn { min-height: 34px; padding: 6px 10px; }
}
@media (max-width: 420px) {
  .pos-card-closed .pos-card-row-3 { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
.oracle-status-strip { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 7px 12px; border-radius: 10px; background: rgba(15, 23, 42, 0.72); border: 1px solid rgba(148, 163, 184, 0.16); font-size: 0.75rem; }
.oracle-chip { display: inline-flex; align-items: center; gap: 5px; padding: 2px 8px; border-radius: 999px; font-weight: 700; letter-spacing: 0.02em; }
.oracle-chip small { font-weight: 500; opacity: 0.85; font-family: 'JetBrains Mono', monospace; }
.oracle-chip.ok { background: rgba(16, 185, 129, 0.14); border: 1px solid rgba(16, 185, 129, 0.38); color: #6ee7b7; }
.oracle-chip.info { background: rgba(56, 189, 248, 0.14); border: 1px solid rgba(56, 189, 248, 0.36); color: #7dd3fc; }
.oracle-chip.warn { background: rgba(245, 158, 11, 0.16); border: 1px solid rgba(245, 158, 11, 0.42); color: #fcd34d; }
.oracle-chip.danger { background: rgba(239, 68, 68, 0.16); border: 1px solid rgba(239, 68, 68, 0.45); color: #fca5a5; }
.session-quick-bar { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 10px; border-radius: 8px; background: rgba(16, 185, 129, 0.1); border: 1px solid rgba(16, 185, 129, 0.35); font-size: 0.74rem; color: #6ee7b7; }
.session-quick-toggle { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; font-weight: 600; }
.session-quick-id { font-family: 'JetBrains Mono', monospace; font-size: 0.68rem; color: #a7f3d0; }
.form-hint.warn { color: #fcd34d; background: rgba(245, 158, 11, 0.12); border: 1px solid rgba(245, 158, 11, 0.32); padding: 6px 8px; border-radius: 7px; font-size: 0.74rem; }
.pos-owner-badge, .order-owner-tag { display: inline-flex; align-items: center; padding: 1px 7px; border-radius: 999px; font-size: 0.66rem; font-weight: 700; margin-left: 4px; }
.pos-owner-badge.main, .order-owner-tag.main { background: rgba(148, 163, 184, 0.14); color: #cbd5e1; border: 1px solid rgba(148, 163, 184, 0.25); }
.pos-owner-badge.session_local, .order-owner-tag.session_local { background: rgba(16, 185, 129, 0.15); color: #6ee7b7; border: 1px solid rgba(16, 185, 129, 0.38); }
.pos-owner-badge.session_remote, .order-owner-tag.session_remote { background: rgba(100, 116, 139, 0.2); color: #94a3b8; border: 1px solid rgba(148, 163, 184, 0.3); }
.pos-owner-badge.closing { background: rgba(249, 115, 22, 0.18); color: #fdba74; border: 1px solid rgba(249, 115, 22, 0.5); }
.pos-remote-hint { margin-top: 6px; padding: 6px 8px; border-radius: 6px; font-size: 0.72rem; color: #fcd34d; background: rgba(245, 158, 11, 0.1); border: 1px solid rgba(245, 158, 11, 0.3); }
.pos-action-btn:disabled { opacity: 0.42; cursor: not-allowed; }
.margin-closing-note { margin: 0; font-size: 0.76rem; color: #fdba74; background: rgba(249, 115, 22, 0.12); border: 1px solid rgba(249, 115, 22, 0.35); padding: 6px 10px; border-radius: 8px; }
</style>

<style>
                                                       
.margin-overlay {
  position: fixed; inset: 0; padding: 12px; box-sizing: border-box;
  background: rgba(0,0,0,0.6); display: flex; align-items: center; justify-content: center; z-index: 9999;
}
.margin-dialog {
  background: #0f172a; border: 1px solid rgba(99,102,241,0.2); border-radius: 16px;
  padding: 28px; width: min(380px, 100%); min-width: 0; max-height: 90dvh; overflow-y: auto; box-sizing: border-box;
  display: flex; flex-direction: column; gap: 14px;
  box-shadow: 0 20px 60px rgba(0,0,0,0.5);
}
@media (max-width: 768px) {
  .margin-dialog { padding: 18px; }
  .margin-dialog .o-input { font-size: 16px; min-height: 44px; }
  .submit-margin-btn { min-height: 44px; }
}
.margin-dialog h4 { margin: 0; color: #fff; font-size: 1.1rem; font-weight: 800; }
.margin-pos-id { margin: 0; font-size: 0.75rem; color: #64748b; font-family: 'JetBrains Mono', monospace; }
.margin-dialog .o-input { background: rgba(0,0,0,0.3); border: 1px solid rgba(255,255,255,0.07); border-radius: 10px; color: #fff; padding: 10px 12px; font-size: 0.9rem; outline: none; }
.margin-dialog .o-input:focus { border-color: rgba(99,102,241,0.5); }
.submit-margin-btn {
  padding: 11px; border: none; border-radius: 10px; font-size: 0.9rem; font-weight: 800;
  cursor: pointer; transition: all 0.2s; color: #fff;
}
.submit-margin-btn:disabled { opacity: 0.4; cursor: not-allowed; }
.submit-margin-btn.add { background: linear-gradient(135deg,#10b981,#34d399); }
.submit-margin-btn.remove { background: linear-gradient(135deg,#ef4444,#f87171); }
.margin-dialog .order-result { font-size: 0.8rem; color: #34d399; padding: 10px; background: rgba(16,185,129,0.08); border-radius: 9px; }
.margin-dialog .order-result.error { color: #f87171; background: rgba(239,68,68,0.08); }
.max-row { display: flex; align-items: center; justify-content: space-between; background: rgba(99,102,241,0.08); padding: 8px 12px; border-radius: 8px; }
.max-label { font-size: 0.78rem; color: #94a3b8; }
.max-label b { color: #fbbf24; font-family: 'JetBrains Mono', monospace; }
.max-btn { background: rgba(251,191,36,0.15); color: #fbbf24; border: 1px solid rgba(251,191,36,0.3); border-radius: 6px; padding: 3px 10px; font-size: 0.7rem; font-weight: 800; cursor: pointer; transition: all 0.2s; }
.max-btn:hover { background: rgba(251,191,36,0.3); }
</style>
