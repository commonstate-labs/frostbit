<script setup lang="ts">
import { FB_ASSET_ID } from '../../../shared/assetMetadata.mjs'
import HistoryNotice from './HistoryNotice.vue'
import { orderHistoryNotice, type OrderHistoryCoverage } from '../historySyncUi'
import { ref, shallowRef, computed, nextTick, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as api from '../api'
import { fetchAddress, fetchKLines } from '../api'
import { useTradingAssetDirectory } from '../useTradingAssetDirectory'
import { DEFAULT_FUTURE_LIVE_TRADE_LIMIT, mergeFutureTradeSnapshots, pruneFutureTradesCoveredByKLines } from '../futuresUi'
import { refreshSubscription, subscribe, unsubscribe, useWebSocket } from '../useWebSocket'
import { useMarketPreview } from '../useMarketPreview'
import MarketPreviewOrders from './MarketPreviewOrders.vue'
import type { OrderBookData, TradeRecord, TokenBalance } from '../types'
import type { MyOrderEntry, MarketListedAsset, MarketIdentity, TokenInfo } from '../api'
import { local20WalletErrorMessage } from '../local20Wallet'
import { sendWalletTransaction, wallet, walletAvailable } from '../walletStore'
import { findLocalSessionByAddress, findLocalSessionForPair, sendSessionKeyTransaction, sessionKeyStore } from '../sessionKeyStore'
import { isCanonicalSessionAddress } from '../dexAccountAddress'
import type { SessionRecord } from '../v11Api'
import { fmtAmt, fmtPairPrice, fmtPairPriceAdaptive, fmtPairPriceFixed, getKnownDecimals, toPairPriceRaw, toRawAmt } from '../utils'
import { assetDisplayLabel, assetPairIdentityForKey, enrichAsset } from '../assetMetadata'
import AssetPairIcon from './AssetPairIcon.vue'
import TradingAssetPairPicker from './TradingAssetPairPicker.vue'
import MarketDiscovery from './MarketDiscovery.vue'
import MarketAssetIdentities from './MarketAssetIdentities.vue'
import { marketAssetIdentity } from '../marketAssetIdentity'
import KLineChart from './KLineChart.vue'
import OrderTypeSwitch from './OrderTypeSwitch.vue'
import LimitPriceDeviationModal from './LimitPriceDeviationModal.vue'
import { useOrderHistoryType } from '../useOrderHistoryType'
import { estimateMarketFill, marketBuyQuantity } from '../marketOrderQuote'
import {
  evaluateLimitPriceDeviation,
  latestTradePriceRaw,
  resolveSpotReferencePrice,
  type PriceReferenceSource,
} from '../limitPriceGuard'
import { rawPriceToChartNumber } from '../blockChartData'
import type { ChartPriceLine } from '../blockChartPriceLines'
import { previewSpotOrderFee } from '../tradingFeePreview'
import './tradingLayout.css'

const props = defineProps<{
  nodes: string[]
  defaultNode: string
}>()
const emit = defineEmits<{ switchSubTab: [value: 'spot' | 'futures'], selectTx: [txId: string] }>()

const { t, locale } = useI18n()
const selectedNode = ref(props.defaultNode || '')
const { orderKind, vOrderType } = useOrderHistoryType(selectedNode, 'Order')
const selectedPair = ref('')
const loading = ref(false)

const orderBookError = ref('')
const tradesError = ref('')

const orderBook = ref<OrderBookData>({
  bids: [], asks: [], pair: '', lastUpdate: ''
})
const displayedDepth = 12
const { connected: bookConnected } = useWebSocket()
const preview = useMarketPreview(selectedNode, selectedPair, bookConnected, () => wallet.address)
const { book: liveDepth, pending: pendingOrders } = preview
const shownBook = computed(() => liveDepth.value ?? orderBook.value)
const depthParams = () => ({ node: selectedNode.value, pair: selectedPair.value, optimistic: '1' })
watch(liveDepth, scrollAsksToBottom)
function clearOrderBook() {
  preview.clearBook()
  orderBook.value = { bids: [], asks: [], pair: '', lastUpdate: '' }
}
watch(bookConnected, connected => { if (!connected) clearOrderBook() }, { flush: 'sync' })
const recentTrades = shallowRef<TradeRecord[]>([])
const klineBuckets = shallowRef<Record<string, any[]> | undefined>({})
const chartMarketKey = computed(() => JSON.stringify(['spot', selectedNode.value, selectedPair.value]))
let klineReqSeq = 0
const asksViewport = ref<HTMLElement | null>(null)
const pricePrecisionOptions = ['auto', '0', '1', '2', '3', '4', '5', '6', '7', '8']
const storedPricePrecision = localStorage.getItem('dex.orderbook.pricePrecision') || 'auto'
const orderBookPricePrecision = ref(pricePrecisionOptions.includes(storedPricePrecision) ? storedPricePrecision : 'auto')

watch(orderBookPricePrecision, (value) => {
  localStorage.setItem('dex.orderbook.pricePrecision', value)
})

function pricePrecisionLabel(option: string): string {
  return option === 'auto' ? t('trading.precisionAuto') : t('trading.precisionDecimals', { n: option })
}

function formatOrderBookPrice(raw: string | number | undefined | null): string {
  if (!raw) return '--'
  if (orderBookPricePrecision.value === 'auto') return fmtPairPrice(raw, baseAmountToken.value, quoteAmountToken.value)
  return fmtPairPriceFixed(raw, baseAmountToken.value, quoteAmountToken.value, Number(orderBookPricePrecision.value))
}

function scrollAsksToBottom() {
  void nextTick(() => {
    const el = asksViewport.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

                                
const isMobileViewport = () => typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 768px)').matches
const marketDiscoveryOpen = ref(!isMobileViewport())
const mobileView = ref<'trade' | 'chart'>('trade')
const priceFlash = ref(false)
let priceFlashTimer: ReturnType<typeof setTimeout> | undefined
const marketView = ref<'hot' | 'search' | 'custom'>('hot')
const listedAssets = shallowRef<MarketListedAsset[] | null>(null)
const listedByID = computed(() => listedAssets.value && new Map(listedAssets.value.map(row => [row.asset_id, row])))
const marketTokens = shallowRef<TokenInfo[]>([])
const currentMarket = shallowRef<MarketIdentity | null>(null)
const customBaseToken = ref('')
const customQuoteToken = ref('')
const customAssetsActive = computed(() => marketDiscoveryOpen.value && marketView.value === 'custom')
const {
  options: availableTokens, pageTokens: assetPageTokens, loading: assetsLoading, error: assetsError,
  resolving: assetsResolving, selectionError: assetSelectionError, pageNumber: assetPageNumber,
  hasPrevious: assetsHasPrevious, nextCursor: assetsNextCursor,
  refresh: refreshAssets, retry: retryAssets, previous: previousAssets, next: nextAssets, resolveSelection: resolveAssetSelection,
} = useTradingAssetDirectory(selectedNode, customBaseToken, customQuoteToken, ui, customAssetsActive)
function resolvePairInfo(pair: string) {
  if (currentMarket.value?.pair === pair) return currentMarket.value
  const identity = assetPairIdentityForKey(pair)
  return identity ? { pair, base_token: identity.base, quote_token: identity.quote } : null
}

const baseToken = computed(() => currentMarket.value?.base_token || '')
const quoteToken = computed(() => currentMarket.value?.quote_token || '')
function identityFor(address: string) {
  return marketAssetIdentity(address, marketTokens.value.find(t => t.address === address), listedByID.value, locale.value !== 'zh')
}
const baseSymbol = computed(() => identityFor(baseToken.value).name)
const quoteSymbol = computed(() => identityFor(quoteToken.value).name)
const selectedPairDisplay = computed(() => currentMarket.value ? baseSymbol.value + ' / ' + quoteSymbol.value : '')

const customBaseTokenID = computed(() => customBaseToken.value.trim())
const customQuoteTokenID = computed(() => customQuoteToken.value.trim())
const customPairTokensEqual = computed(() => Boolean(customBaseTokenID.value && customBaseTokenID.value === customQuoteTokenID.value))
const customPairReady = computed(() => Boolean(customBaseTokenID.value && customQuoteTokenID.value && !customPairTokensEqual.value))

function ui(zh: string, en: string) { return locale.value === 'zh' ? zh : en }

async function loadKLines() {
  const node = selectedNode.value
  const pair = selectedPair.value
  if (!node || !pair) return
  const seq = ++klineReqSeq
  try {
    const res = await fetchKLines(node, pair, 'spot')
    if (seq !== klineReqSeq || node !== selectedNode.value || pair !== selectedPair.value) return
    const hasHistory = Object.values(res.buckets || {}).some(rows => rows.length)
    if (!hasHistory && Object.values(klineBuckets.value || {}).some(rows => rows.length)) return
    klineBuckets.value = hasHistory ? res.buckets : undefined
    recentTrades.value = pruneFutureTradesCoveredByKLines(recentTrades.value, klineBuckets.value)
  } catch {
                                                                                       
    if (seq === klineReqSeq && node === selectedNode.value && pair === selectedPair.value && !Object.keys(klineBuckets.value || {}).length) {
      klineBuckets.value = undefined
    }
  }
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
  const { pair, base, quote } = identity
  selectMarket({ pair, base_token: base, quote_token: quote }, availableTokens.value)
  marketView.value = 'hot'
}

                             
const myOrders = ref<MyOrderEntry[]>([])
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
  } catch {                                                     }
}

function sessionTokenBalance(rec: SessionRecord | undefined, token: string): { balance: string; order_frozen: string } {
  if (!rec?.balances?.length || !token) return { balance: '0', order_frozen: '0' }
  const lower = token.toLowerCase()
  const hit = rec.balances.find(b => b.token === token || b.token.toLowerCase() === lower)
  return hit ? { balance: hit.balance || '0', order_frozen: hit.order_frozen || '0' } : { balance: '0', order_frozen: '0' }
}

function spotOrderOwnerKind(owner?: string): 'main' | 'session_local' | 'session_remote' {
  if (!owner || !isCanonicalSessionAddress(owner)) return 'main'
  return findLocalSessionByAddress(wallet.address, owner) ? 'session_local' : 'session_remote'
}

const activeSpotSession = computed(() =>
  wallet.connected && selectedPair.value
    ? findLocalSessionForPair(wallet.address, selectedPair.value, false)
    : undefined,
)
const useSpotSession = computed(() => Boolean(activeSpotSession.value && sessionKeyStore.quickTradeEnabled))
const activeSpotSessionRecord = computed(() =>
  activeSpotSession.value ? chainSessionsByAddr.value[activeSpotSession.value.sessionAddress] : undefined,
)
const activeSpotSessionFbRaw = computed(() => {
  try { return BigInt(sessionTokenBalance(activeSpotSessionRecord.value, FB_ASSET_ID).balance || '0') } catch { return 0n }
})
const spotSessionLowFbNotice = computed(() => {
  if (!useSpotSession.value || !activeSpotSessionRecord.value) return ''
  if (activeSpotSessionFbRaw.value < 1000n) {
    return ui('快捷账户手续费 FB 不足（低于 0.00001 FB），请先前往「我的资产 → 免弹窗快捷交易」转入 FB。', 'Quick-trade gas FB is below 0.00001 FB. Fund FB in My Assets → One-Click Trading.')
  }
  if (activeSpotSessionFbRaw.value < 10_000n) {
    return ui(`快捷账户手续费 FB 余额较低（${fmtAmt(activeSpotSessionFbRaw.value.toString(), FB_ASSET_ID)} FB），建议及时转入以免下单失败。`, `Quick-trade gas FB balance is low (${fmtAmt(activeSpotSessionFbRaw.value.toString(), FB_ASSET_ID)} FB). Consider funding more.`)
  }
  return ''
})

function getTokenBalance(token: string): TokenBalance | null {
  if (!token) return null
  return walletBalances.value[token] || walletBalances.value[token.toUpperCase()] || walletBalances.value[token.toLowerCase()] || null
}

const baseBalance = computed(() => getTokenBalance(baseToken.value))
const quoteBalance = computed(() => getTokenBalance(quoteToken.value))
const baseAmountToken = computed(() => baseToken.value || baseSymbol.value)
const quoteAmountToken = computed(() => quoteToken.value || quoteSymbol.value)
const orderPrecisionAvailable = computed(() => getKnownDecimals(baseAmountToken.value) !== undefined && getKnownDecimals(quoteAmountToken.value) !== undefined)
const spendTokenLabel = computed(() => orderSide.value === 'BUY' ? quoteSymbol.value : baseSymbol.value)
const spendAmountToken = computed(() => orderSide.value === 'BUY' ? quoteAmountToken.value : baseAmountToken.value)
const spendBalanceRaw = computed(() => {
  if (useSpotSession.value) {
    const token = orderSide.value === 'BUY' ? quoteToken.value : baseToken.value
    return sessionTokenBalance(activeSpotSessionRecord.value, token).balance
  }
  return orderSide.value === 'BUY' ? (quoteBalance.value?.balance || '0') : (baseBalance.value?.balance || '0')
})
const orderFrozenRaw = computed(() => {
  if (useSpotSession.value) {
    const token = orderSide.value === 'BUY' ? quoteToken.value : baseToken.value
    return sessionTokenBalance(activeSpotSessionRecord.value, token).order_frozen
  }
  return orderSide.value === 'BUY' ? (quoteBalance.value?.order_frozen_balance || '0') : (baseBalance.value?.order_frozen_balance || '0')
})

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

watch(() => props.defaultNode, (val) => {
  if (val) selectedNode.value = val
}, { immediate: true })

                         
function mergeSpotTradeWindow(incoming: TradeRecord[]) {
  const previous = recentTrades.value
  const newest = mergeFutureTradeSnapshots<TradeRecord>([], incoming)
  if (!previous.length) { recentTrades.value = newest; return }
  const overlap = newest.findIndex(t => t.id && t.id === previous[0].id)
                                                                                   
                                                                                       
  if (overlap >= 0 && newest.slice(overlap).every((t, i) => {
    const old = previous[i]
    return old && old.id === t.id && old.height === t.height && old.time === t.time && old.observed_at === t.observed_at
      && old.price === t.price && old.amount === t.amount && old.side === t.side
  })) {
    if (overlap) recentTrades.value = [...newest.slice(0, overlap), ...previous.slice(0, DEFAULT_FUTURE_LIVE_TRADE_LIMIT - overlap)]
    return
  }
  if ((newest[newest.length - 1]?.height ?? 0) > (previous[0].height ?? 0)) {
    recentTrades.value = newest.concat(previous.slice(0, DEFAULT_FUTURE_LIVE_TRADE_LIMIT - newest.length))
    return
  }
  recentTrades.value = mergeFutureTradeSnapshots(previous, newest)
}

function onOrderbookPush(data: any) {
  if (preview.consume(data, () => refreshSubscription('orderbook', depthParams(), onOrderbookPush))) return
  if (!data || (data.node && selectedNode.value !== 'auto' && data.node !== selectedNode.value) || (data.pair && data.pair !== selectedPair.value)
    || (data.orderbook?.pair && data.orderbook.pair !== selectedPair.value)) return
  if (data.error) {
    orderBookError.value = friendlyError(data.error)
    tradesError.value = friendlyError(data.error)
    return
  }
  if (data.orderbook?.pair === selectedPair.value && Array.isArray(data.orderbook.bids) && Array.isArray(data.orderbook.asks)) {
    orderBook.value = data.orderbook
    scrollAsksToBottom()
  } else {
    clearOrderBook()
  }
  if (Array.isArray(data.trades) && data.trades.length) {
    mergeSpotTradeWindow(data.trades)
  }
  orderBookError.value = ''
  tradesError.value = ''
}

function subscribeOrderbook() {
  if (!selectedNode.value || !selectedPair.value) return
  void loadKLines()
  subscribe('orderbook', depthParams(), onOrderbookPush)
  if (wallet.connected && wallet.address) loadMyOrders()
  if (wallet.connected && wallet.address) subscribeWalletBalances()
}

function onMyOrdersPush(data: any) {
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

function loadMyOrders() {
  orderCoverage.value = {}
  myOrdersError.value = ''
  if (!selectedNode.value || !wallet.connected || !wallet.address) {
    unsubscribe('my_orders', onMyOrdersPush)
    myOrders.value = []
    return
  }
  myOrders.value = []
  myOrdersLoading.value = true
  subscribeMyOrders()
}

function subscribeMyOrders() {
  if (!wallet.connected || !wallet.address || !selectedNode.value || !selectedPair.value || pausedByVisibility) return
  subscribe('my_orders', {
    node: selectedNode.value, address: wallet.address,
    pair: selectedPair.value, status: myOrdersTab.value,
    include_sessions: '1',
    ...preview.orderParams(),
  }, onMyOrdersPush)
}

watch(myOrdersTab, loadMyOrders)
watch(() => preview.tickets.value.join(), subscribeMyOrders)
watch(() => wallet.address, () => {
  clearWalletBalances()
  loadMyOrders()
  subscribeWalletBalances()
  void loadWalletBalances()
  void loadChainSessions()
})
watch([selectedNode, () => wallet.connected], () => { void loadChainSessions() }, { immediate: true })
watch(selectedNode, () => {
  marketView.value = 'hot'
  listedAssets.value = null
  marketTokens.value = []
  currentMarket.value = null
  selectedPair.value = ''
  clearOrderBook()
  recentTrades.value = []
  klineBuckets.value = {}
  unsubscribe('orderbook', onOrderbookPush)
  unsubscribe('my_orders', onMyOrdersPush)
  myOrders.value = []
  orderCoverage.value = {}
  myOrdersError.value = ''
  myOrdersLoading.value = false
})
watch(selectedNode, subscribeWalletBalances)
watch([selectedNode, selectedPair], loadWalletBalances)

watch(selectedPair, () => {
  clearOrderBook()
  recentTrades.value = []
  klineBuckets.value = {}
  if (selectedPair.value) subscribeOrderbook()
})
watch(selectedNode, () => { if (selectedNode.value && selectedPair.value) subscribeOrderbook() })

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
      unsubscribe('orderbook', onOrderbookPush)
      unsubscribe('my_orders', onMyOrdersPush)
      unsubscribe('account', onAccountPush)
    }, VISIBILITY_UNSUB_DELAY_MS)
  } else {
    clearVisibilityTimer()
    if (pausedByVisibility) {
      pausedByVisibility = false
      if (selectedPair.value) subscribeOrderbook()
      else if (wallet.connected && wallet.address) subscribeWalletBalances()
    }
  }
}

onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  if (selectedPair.value) subscribeOrderbook()
})
onUnmounted(() => {
  chainSessionsController?.abort()
  clearVisibilityTimer()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  unsubscribe('orderbook', onOrderbookPush)
  unsubscribe('my_orders', onMyOrdersPush)
  unsubscribe('account', onAccountPush)
})

                             
type OrderSide = 'BUY' | 'SELL'
const orderSide = ref<OrderSide>('BUY')
const orderType = ref<'limit' | 'market'>('limit')
const isMarketOrder = computed(() => orderType.value === 'market')
const orderPrice = ref('')
const orderAmount = ref('')
watch(selectedPair, () => {
  orderPrice.value = ''
  orderAmount.value = ''
})
const orderLoading = ref(false)
const feesExpanded = ref(false)
const orderResult = ref('')
const orderResultKind = ref<'success' | 'error' | 'info'>('info')
const orderStep = ref<'idle' | 'signing' | 'submitted'>('idle')
const PRICE_SCALE = 100_000_000n
const RUNTIME_FEE_RAW = '1000'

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

const bestAskRaw = computed(() => orderBook.value.asks?.[0]?.price || '')
const bestBidRaw = computed(() => orderBook.value.bids?.[0]?.price || '')
const orderPriceRaw = computed(() => parsePositivePriceRaw(orderPrice.value))
const orderAmountRaw = computed(() => parsePositiveRaw(orderAmount.value, baseAmountToken.value))
const liveSpotBook = computed(() =>
  bookConnected.value && !orderBookError.value && Boolean(selectedPair.value) && orderBook.value.pair === selectedPair.value,
)
const latestSpotTradeRaw = computed(() =>
  bookConnected.value && !tradesError.value && Boolean(selectedPair.value)
    ? latestTradePriceRaw(recentTrades.value, klineBuckets.value)
    : 0n,
)
const spotReferencePrice = computed(() => resolveSpotReferencePrice({
  side: orderSide.value,
  bestBidRaw: liveSpotBook.value ? bestBidRaw.value : '',
  bestAskRaw: liveSpotBook.value ? bestAskRaw.value : '',
  lastTradeRaw: latestSpotTradeRaw.value,
}))
const limitPriceDeviation = computed(() => evaluateLimitPriceDeviation(
  orderSide.value,
  !isMarketOrder.value && orderPrecisionAvailable.value ? orderPriceRaw.value : 0n,
  spotReferencePrice.value,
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
    refPrice: `${fmtPairPriceAdaptive(dev.reference.priceRaw, baseAmountToken.value, quoteAmountToken.value)} ${quoteSymbol.value}`.trim(),
  })
})
const showOrderEstimate = computed(() => orderAmountRaw.value > 0n && (isMarketOrder.value || orderPriceRaw.value > 0n))
const oppositeDepth = computed(() => {
  if (!bookConnected.value || !selectedPair.value || orderBook.value.pair !== selectedPair.value) return []
  return (orderSide.value === 'BUY' ? orderBook.value.asks : orderBook.value.bids).slice(0, displayedDepth)
})
const marketFill = computed(() => estimateMarketFill(oppositeDepth.value, orderAmountRaw.value))
const orderQuoteTotalRaw = computed(() => {
  if (isMarketOrder.value) return marketFill.value.quote
  try { return orderPriceRaw.value > 0n && orderAmountRaw.value > 0n ? (orderPriceRaw.value * orderAmountRaw.value) / PRICE_SCALE : 0n } catch { return 0n }
})
const selectedSpendRaw = computed(() => orderSide.value === 'BUY' ? orderQuoteTotalRaw.value : orderAmountRaw.value)
const spendableRaw = computed(() => {
  const available = BigInt(spendBalanceRaw.value || '0')
  if (isMarketOrder.value && spendAmountToken.value === FB_ASSET_ID) {
    const remaining = available - BigInt(RUNTIME_FEE_RAW)
    return remaining > 0n ? remaining : 0n
  }
  return available
})
const orderValidation = computed(() => {
  if (!wallet.connected) return ui('请先连接钱包。', 'Connect wallet first.')
  if (!walletAvailable()) return ui('钱包不可用，请重新连接。', 'Wallet is unavailable. Reconnect and retry.')
  if (!selectedPair.value) return ui('请先选择交易对。', 'Select a trading pair first.')
  if (!orderPrecisionAvailable.value) return ui('资产精度未配置，暂不能下单。', 'Asset precision is not configured. Orders are unavailable.')
  if (isMarketOrder.value && !oppositeDepth.value.length) return ui('当前交易对暂无可用对手盘。', 'No opposite orders are available for this market.')
  if (!isMarketOrder.value && orderPriceRaw.value <= 0n) return ui('请输入有效价格。', 'Enter a valid price.')
  if (orderAmountRaw.value <= 0n) return ui('请输入有效数量。', 'Enter a valid amount.')
  if (isMarketOrder.value && (marketFill.value.filled <= 0n || marketFill.value.quote <= 0n)) return ui('可见盘口无法报出有效成交金额。', 'Visible depth cannot quote a positive fill.')
  if (selectedSpendRaw.value > spendableRaw.value) return ui(`可用 ${spendTokenLabel.value} 不足，请减少数量或充值。`, `Insufficient ${spendTokenLabel.value}. Reduce amount or deposit more.`)
  if (useSpotSession.value && activeSpotSessionRecord.value && activeSpotSessionFbRaw.value < BigInt(RUNTIME_FEE_RAW)) {
    return ui('快捷账户手续费 FB 不足（低于 0.00001 FB），请先转入 FB。', 'Quick-trade gas FB is below 0.00001 FB. Fund FB first.')
  }
  return ''
})
const marketBaseLabel = computed(() => `${fmtAmt(marketFill.value.filled, baseAmountToken.value)} ${baseSymbol.value}`)
const marketQuoteLabel = computed(() => `${fmtAmt(marketFill.value.quote, quoteAmountToken.value)} ${quoteSymbol.value}`)
const marketTakerFeeLabel = computed(() => {
  const buy = orderSide.value === 'BUY'
  const gross = buy ? marketFill.value.filled : marketFill.value.quote
  return `${fmtAmt(gross * 5n / 10000n, buy ? baseAmountToken.value : quoteAmountToken.value)} ${buy ? baseSymbol.value : quoteSymbol.value}`
})
const orderSummaryRows = computed(() => isMarketOrder.value ? [
  { label: ui('预计均价', 'Estimated average price'), value: marketFill.value.filled > 0n ? `${fmtPairPriceAdaptive(marketFill.value.averagePrice, baseAmountToken.value, quoteAmountToken.value)} ${quoteSymbol.value}` : '--' },
  { label: ui('预计成交数量', 'Estimated fill'), value: marketBaseLabel.value },
  { label: ui(orderSide.value === 'BUY' ? '预计花费' : '预计所得（扣费前）', orderSide.value === 'BUY' ? 'Estimated Pay' : 'Estimated receive before fees'), value: marketQuoteLabel.value },
  ...(marketFill.value.filled < orderAmountRaw.value ? [
    { label: ui('可见深度未覆盖', 'Beyond visible depth'), value: `${fmtAmt(orderAmountRaw.value - marketFill.value.filled, baseAmountToken.value)} ${baseSymbol.value}` },
  ] : []),
] : [
  { label: ui('方向', 'Side'), value: `${orderSide.value} ${selectedPairDisplay.value}`.trim() },
  { label: ui('限价', 'Limit'), value: `${orderPrice.value || '--'} ${quoteSymbol.value}` },
  { label: ui(orderSide.value === 'BUY' ? '预计花费' : '预计卖出', orderSide.value === 'BUY' ? 'Estimated Pay' : 'Estimated Sell'), value: !orderPrecisionAvailable.value ? '--' : orderSide.value === 'BUY' ? `${fmtAmt(orderQuoteTotalRaw.value.toString(), quoteAmountToken.value)} ${quoteSymbol.value}` : `${orderAmount.value || '--'} ${baseSymbol.value}` },
  { label: ui('预计所得（扣费前）', 'Estimated receive before fees'), value: !orderPrecisionAvailable.value ? '--' : orderSide.value === 'BUY' ? `${orderAmount.value || '--'} ${baseSymbol.value}` : `${fmtAmt(orderQuoteTotalRaw.value.toString(), quoteAmountToken.value)} ${quoteSymbol.value}` },
])
const runtimeFeeLabel = computed(() => ui(`${RUNTIME_FEE_RAW} 最小单位 (${fmtAmt(RUNTIME_FEE_RAW, FB_ASSET_ID)} FB)`, `${RUNTIME_FEE_RAW} min-unit (${fmtAmt(RUNTIME_FEE_RAW, FB_ASSET_ID)} FB)`))
const spotFeeRows = computed(() => [
  {
    label: ui('Runtime fee', 'Runtime fee'),
    value: runtimeFeeLabel.value,
    detail: ui('每笔现货下单/撤单交易进入 VM 执行时扣除。这里的 1000 是 FB 最小单位，不是 1000 个完整 FB；FB 精度为 8 位，因此 1000 raw = 0.00001 FB。fee 低于 1000 raw 会被拒绝，已进入执行的失败交易也会消耗该 fee。', 'Charged when the spot order/cancel tx enters VM execution. The value 1000 is FB min-unit raw amount, not 1000 whole FB; FB has 8 decimals, so 1000 raw = 0.00001 FB. Fees below 1000 raw are rejected, and executed failures can still consume the fee.'),
  },
  {
    label: ui('现货成交手续费', 'Spot trading fee'),
    value: isMarketOrder.value ? ui(`预计 ${marketTakerFeeLabel.value}（吃单 0.05%：0.04% 返 Maker / 0.01% 归矿工）`, `Est. ${marketTakerFeeLabel.value} (0.05% taker: 0.04% maker rebate / 0.01% proposer)`) : ui('吃单 0.05% / 挂单 0%（获 0.04% 返佣）', 'Taker 0.05% / Maker 0% (+0.04% rebate)'),
    detail: ui('挂单方（Maker）免手续费，吃单方（Taker）按收到资产的 0.05% 向下取整扣费：其中 floor(TakerFee × 4 / 5)（约 0.04%）直接返佣给同笔成交的挂单方，余数（至少 1 最小单位，约 0.01%）归本块出块矿工的奖励地址。', 'Makers pay 0% fee and takers pay 0.05% of the received asset rounded down: floor(TakerFee * 4 / 5) (about 0.04%) is rebated directly to the counterparty maker in that asset, and the remainder (at least 1 min-unit, about 0.01%) goes to the block proposer’s reward address.'),
  },
  {
    label: ui('非手续费项', 'Not fees'),
    value: !orderPrecisionAvailable.value ? '--' : orderSide.value === 'BUY' ? `${fmtAmt(orderQuoteTotalRaw.value.toString(), quoteAmountToken.value)} ${quoteSymbol.value}` : `${orderAmount.value || '--'} ${baseSymbol.value}`,
    detail: isMarketOrder.value ? ui('市价买单按实际成交金额支付报价币。市价卖单先冻结委托数量，成交后释放剩余部分。', 'Market buys pay the actual cost of fills. Market sells reserve the requested quantity and release the unfilled amount.') : ui('限价买单按限价乘数量冻结报价币，卖单冻结卖出数量。撤单成功后释放未成交部分的本金，买单以更优价格成交时退回价差。', 'Limit buys reserve the limit price times the amount in the quote asset. Sell orders reserve the amount sold. Canceling releases the unfilled principal, and buys filled at a better price receive a refund for the difference.'),
  },
])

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

function ensureOrderPriceForPercent(): bigint {
  if (orderPriceRaw.value > 0n) return orderPriceRaw.value
  const raw = orderSide.value === 'BUY' ? bestAskRaw.value : bestBidRaw.value
  if (!raw) return 0n
  try {
    orderPrice.value = inputPrice(raw)
    return BigInt(raw)
  } catch { return 0n }
}

function maxOrderAmountRaw(priceRaw = orderPriceRaw.value): bigint {
  try {
    const available = BigInt(spendBalanceRaw.value || '0')
    if (available <= 0n) return 0n
    if (orderSide.value === 'SELL') return available
    if (priceRaw <= 0n) return 0n
    return (available * PRICE_SCALE) / priceRaw
  } catch { return 0n }
}

function applyOrderPercent(percent: number) {
  if (isMarketOrder.value) {
    const budget = spendableRaw.value * BigInt(percent) / 100n
    const quantity = orderSide.value === 'BUY'
      ? marketBuyQuantity(oppositeDepth.value, budget)
      : estimateMarketFill(oppositeDepth.value, budget).filled
    orderAmount.value = quantity > 0n ? inputAmount(quantity, baseAmountToken.value) : ''
    return
  }
  const maxRaw = maxOrderAmountRaw(ensureOrderPriceForPercent())
  if (maxRaw <= 0n) return
  orderAmount.value = inputAmount(((maxRaw * BigInt(percent)) / 100n).toString(), baseAmountToken.value)
}

function friendlyError(raw: any): string {
  const msg = String(raw || '')
  const lower = msg.toLowerCase()
  if (lower.includes('user rejected') || lower.includes('reject')) return ui('签名已取消。', 'Signature was cancelled.')
  if (lower.includes('insufficient') || lower.includes('balance')) return ui('余额不足，请减少数量、降低价格或充值后重试。', 'Insufficient balance. Reduce amount/price or deposit more.')
  if (lower.includes('nonce')) return ui('账户 nonce 可能已变化，请刷新后重试。', 'Account nonce may have changed. Refresh and retry.')
  if (lower.includes('wallet') || lower.includes('frostbit')) return ui('钱包不可用，请确认扩展已解锁并重新连接。', 'Wallet is unavailable. Unlock the extension and reconnect.')
  if (!msg) return ui('交易提交失败，请重试。', 'Transaction failed. Retry.')
  return msg
}

interface SpotPriceConfirmSnapshot {
  node: string
  pair: string
  pairDisplay: string
  side: OrderSide
  orderType: 'limit' | 'market'
  priceRaw: bigint
  priceDisplay: string
  amountRaw: bigint
  amountDisplay: string
  baseSymbol: string
  quoteSymbol: string
  refPriceDisplay: string
  refSource: PriceReferenceSource
  deviationText: string
}
const pendingPriceConfirm = ref<SpotPriceConfirmSnapshot | null>(null)
watch(
  [selectedNode, selectedPair, orderSide, orderType, orderPrice, orderAmount, () => wallet.connected, () => wallet.address],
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
      priceDisplay: fmtPairPriceAdaptive(orderPriceRaw.value, baseAmountToken.value, quoteAmountToken.value),
      amountRaw: orderAmountRaw.value,
      amountDisplay: fmtAmt(orderAmountRaw.value, baseAmountToken.value),
      baseSymbol: baseSymbol.value,
      quoteSymbol: quoteSymbol.value,
      refPriceDisplay: fmtPairPriceAdaptive(dev.reference.priceRaw, baseAmountToken.value, quoteAmountToken.value),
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
    const rawAmount = toRawAmt(cleanNumberInput(orderAmount.value), baseAmountToken.value)
    const rawPrice = isMarketOrder.value
      ? '0'
      : toPairPriceRaw(cleanNumberInput(orderPrice.value), baseAmountToken.value, quoteAmountToken.value)
    if (useSpotSession.value && activeSpotSession.value) {
      await preview.track(sendSessionKeyTransaction(selectedNode.value, activeSpotSession.value, {
        kind: 'order',
        op: 'ADD',
        baseToken: baseToken.value,
        quoteToken: quoteToken.value,
        side: orderSide.value,
        amount: rawAmount,
        price: rawPrice,
        isMarket: isMarketOrder.value,
        maxSlippageBps: 0,
      }))
    } else {
      await preview.track(sendWalletTransaction(selectedNode.value, {
        type: 'order',
        side: orderSide.value,
        pair: selectedPair.value,
        baseToken: baseToken.value,
        quoteToken: quoteToken.value,
        ...(isMarketOrder.value ? { isMarket: true, maxSlippageBps: 0, price: '0' } : {
          price: rawPrice,
        }),
        amount: rawAmount,
      }))
    }
    orderStep.value = 'submitted'
    orderResultKind.value = 'success'
    orderResult.value = `${orderSide.value === 'BUY' ? t('trading.buyOrder') : t('trading.sellOrder')} ${t('trading.submitted')}`
    orderPrice.value = ''
    orderAmount.value = ''
    setTimeout(() => { if (wallet.connected && wallet.address) { loadMyOrders(); loadWalletBalances(); void loadChainSessions() } }, 1500)
  } catch (e: any) {
    orderStep.value = 'idle'
    orderResultKind.value = 'error'
    orderResult.value = local20WalletErrorMessage(e, locale.value === 'en')
  } finally {
    orderLoading.value = false
  }
}

const cancellingId = ref('')
const cancelResult = ref('')

async function cancelOrder(order: MyOrderEntry) {
  if (orderCoverage.value.open_orders_unverified || order.status !== 'open' || !wallet.connected || !walletAvailable()) return
  const pairInfo = order.base_token && order.quote_token
    ? { pair: order.pair, base_token: order.base_token, quote_token: order.quote_token, base_symbol: assetDisplayLabel(order.base_token) }
    : resolvePairInfo(order.pair)
  if (!pairInfo) {
    cancelResult.value = ui('无法解析交易对资产。', 'Unable to resolve pair assets.')
    return
  }
  const { base_token: baseToken, quote_token: quoteToken } = pairInfo
  cancellingId.value = order.order_id
  cancelResult.value = ''
  try {
                                                                                                                      
    if (isCanonicalSessionAddress(order.owner)) {
      const sess = findLocalSessionByAddress(wallet.address, order.owner)
      if (!sess) {
        cancelResult.value = ui(
          '该挂单属于本页未载入的快捷账户，请前往「我的资产 → 免弹窗快捷交易」停用该账户（停用将自动撤单）。',
          'This order belongs to a quick-trade account not loaded in this tab. Disable it in My Assets → One-Click Trading to cancel all orders automatically.',
        )
        return
      }
      await preview.track(sendSessionKeyTransaction(selectedNode.value, sess, {
        kind: 'order',
        op: 'REMOVE',
        opTargetId: order.order_id,
        baseToken,
        quoteToken,
        side: order.side.toUpperCase() === 'SELL' ? 'SELL' : 'BUY',
      }))
    } else {
      await preview.track(sendWalletTransaction(selectedNode.value, {
        type: 'order',
        op: 'REMOVE',
        opTargetId: order.order_id,
        baseToken,
        quoteToken,
        side: order.side.toUpperCase(),
      }))
    }
    setTimeout(() => { loadMyOrders(); loadWalletBalances(); void loadChainSessions() }, 1500)
  } catch (e: any) {
    cancelResult.value = local20WalletErrorMessage(e, locale.value === 'en')
  } finally {
    cancellingId.value = ''
  }
}

const spotFeePreview = computed(() => previewSpotOrderFee({
  side: orderSide.value,
  orderKind: isMarketOrder.value ? 'market' : 'limit',
  priceRaw: orderPriceRaw.value,
  qtyRaw: orderAmountRaw.value,
  bestBidRaw: bestBidRaw.value && /^\d+$/.test(bestBidRaw.value) ? BigInt(bestBidRaw.value) : null,
  bestAskRaw: bestAskRaw.value && /^\d+$/.test(bestAskRaw.value) ? BigInt(bestAskRaw.value) : null,
  baseToken: baseAmountToken.value,
  quoteToken: quoteAmountToken.value,
  baseSymbol: baseSymbol.value,
  quoteSymbol: quoteSymbol.value,
}))

const spotChartPriceLines = computed<ChartPriceLine[]>(() => {
  if (!wallet.connected || !selectedPair.value || orderCoverage.value.open_orders_unverified) return []
  const lines: ChartPriceLine[] = []
  for (const o of myOrders.value) {
    if (o.status !== 'open' || o.pair !== selectedPair.value) continue
    const priceNum = rawPriceToChartNumber(o.price, baseAmountToken.value, quoteAmountToken.value)
    if (priceNum <= 0) continue
    const isBuy = (o.side || '').toUpperCase() === 'BUY'
    const qtyText = fmtAmt(o.amount, baseAmountToken.value)
    lines.push({
      id: `spot-order-${o.order_id}`,
      kind: 'order',
      price: priceNum,
      label: `${isBuy ? ui('买', 'Buy') : ui('卖', 'Sell')} ${qtyText}`,
      priceText: formatOrderBookPrice(o.price),
      color: isBuy ? '#10b981' : '#ef4444',
      dashed: true,
      orderId: o.order_id,
      cancelling: cancellingId.value === o.order_id,
    })
  }
  return lines
})

function cancelOrderById(orderId: string) {
  const target = myOrders.value.find(o => o.order_id === orderId && o.status === 'open')
  if (target) void cancelOrder(target)
}
</script>


<template>
  <div class="trading-viewport trading-workspace">
                       
    <header class="action-bar panel">
      <div class="market-switch">
        <button class="switch-btn active">{{ t('trading.spotTab') }}</button>
        <button class="switch-btn" @click="emit('switchSubTab', 'futures')">{{ t('trading.futuresTab') }}</button>
      </div>
      <div class="settings-group">
        <div class="setting-item">
          <label>{{ t('trading.tradingPair') }}</label>
          <div class="pair-combobox" :class="{ open: marketDiscoveryOpen }">
            <button type="button" class="pair-display" aria-controls="spot-market-discovery"
              :aria-expanded="marketDiscoveryOpen" @click="marketDiscoveryOpen = !marketDiscoveryOpen">
              <AssetPairIcon aria-hidden="true" :pair="selectedPair" :base="baseAmountToken" :quote="quoteAmountToken" :size="22" />
              <span class="pair-current" :title="selectedPair">{{ selectedPair ? selectedPairDisplay : t('trading.selectPair') }}</span>
              <svg class="chevron" :class="{ rotated: marketDiscoveryOpen }" aria-hidden="true" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m6 9 6 6 6-6"/></svg>
            </button>
          </div>
        </div>
      </div>

      <button @click="subscribeOrderbook" class="refresh-orb" :aria-label="ui('刷新行情', 'Refresh market data')" :disabled="loading">
        <svg :class="{ 'spin': loading }" xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M3 21v-5h5"/></svg>
      </button>
    </header>

    <MarketDiscovery id="spot-market-discovery" v-show="marketDiscoveryOpen" :key="selectedNode" v-model="marketView" :node="selectedNode" :selected-pair="selectedPair" :selected-tokens="marketTokens"
      @listed="listedAssets = $event" @select="selectMarket">
      <div class="custom-pair-builder">
        <p class="custom-pair-hint">{{ ui('选择两种资产，打开后按市场的计价单位下单。', 'Select two assets. The market determines the quote currency.') }}</p>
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

    <div class="mobile-trade-tabs" role="tablist">
      <button type="button" role="tab" :aria-selected="mobileView === 'trade'" :class="['m-trade-tab', { active: mobileView === 'trade' }]" @click="mobileView = 'trade'">{{ t('trading.mobileTabs.trade') }}</button>
      <button type="button" role="tab" :aria-selected="mobileView === 'chart'" :class="['m-trade-tab', { active: mobileView === 'chart' }]" @click="mobileView = 'chart'">{{ t('trading.mobileTabs.chart') }}</button>
    </div>

    <div class="trading-core-grid" :class="'m-view-' + mobileView">
      <section class="panel trade-history-premium">
        <div v-if="tradesError" class="error-notice">{{ tradesError }}</div>
        <KLineChart
          :key="chartMarketKey"
          :market-key="chartMarketKey"
          :trades="recentTrades"
          :title="t('trading.executionHistory')"
          :subtitle="ui('现货全网 K 线', 'Spot Market K-line')"
          :base-token="baseAmountToken"
          :quote-token="quoteAmountToken"
          :empty-text="t('trading.waitingActivity')"
          :kline-buckets="klineBuckets"
          :price-lines="spotChartPriceLines"
          @cancel-order="cancelOrderById"
        />
      </section>
      <div class="mobile-chart-cta">
        <button type="button" class="m-cta-btn buy" @click="quickTradeFromChart('BUY')">{{ t('trading.mobileTabs.quickBuy') }}</button>
        <button type="button" class="m-cta-btn sell" @click="quickTradeFromChart('SELL')">{{ t('trading.mobileTabs.quickSell') }}</button>
      </div>

                                 
      <section class="panel order-book-premium" :data-preview-height="liveDepth?.height" :data-pool-seq="liveDepth?.seq">
        <div class="section-header">
            <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="12" x2="12" y1="20" y2="10"/><line x1="18" x2="18" y1="20" y2="4"/><line x1="6" x2="6" y1="20" y2="16"/></svg>
            <h3>{{ t('trading.orderLiquidity') }}</h3>
            <div class="live-tag" :class="{ 'preview-tag': liveDepth }">{{ liveDepth ? ui('预估 · 未确认', 'Preview · pending') : t('trading.live') }}</div>
            <div class="ob-controls">
              <span class="ob-count">{{ shownBook.bids.length + shownBook.asks.length }} {{ ui('档', 'levels') }}</span>
              <label for="spot-ob-price-precision">{{ t('trading.pricePrecision') }}</label>
              <select id="spot-ob-price-precision" v-model="orderBookPricePrecision">
                <option v-for="option in pricePrecisionOptions" :key="option" :value="option">
                  {{ pricePrecisionLabel(option) }}
                </option>
              </select>
            </div>
        </div>

        <div v-if="orderBookError" class="error-notice">{{ orderBookError }}</div>

        <div class="ob-table-header">
          <span class="price-col">{{ t('trading.price') }}</span>
          <span class="amount-col">{{ t('trading.amount') }}</span>
          <span class="total-col">{{ t('trading.total') }}</span>
        </div>

                             
        <div ref="asksViewport" class="asks-viewport">
          <div v-for="ask in shownBook.asks.slice(0, displayedDepth).reverse()" :key="ask.price" class="ob-row ask" @click="fillPriceFromBook(ask.price)">
             <div class="row-bg" :style="{ width: (parseFloat(ask.total) / (parseFloat(shownBook.asks[shownBook.asks.length-1]?.total || '1')) * 100) + '%' }"></div>
             <span class="price-val" :title="formatOrderBookPrice(ask.price)">{{ formatOrderBookPrice(ask.price) }}</span>
             <span :key="ask.amount" class="amount-val" :title="fmtAmt(ask.amount, baseAmountToken)">{{ fmtAmt(ask.amount, baseAmountToken) }}</span>
             <span class="total-val" :title="fmtAmt(ask.total, quoteAmountToken)">{{ fmtAmt(ask.total, quoteAmountToken) }}</span>
             <div class="conf-stats">
               <span v-if="ask.confirmedCount" class="c-badge" :title="String(ask.confirmedCount)">✓{{ ask.confirmedCount }}</span>
             </div>
          </div>
        </div>

        <div class="spread-banner">
          <div class="price-big">{{ formatOrderBookPrice(shownBook.asks[0]?.price) }}</div>
          <div v-if="liveDepth?.fills.length" class="book-price-unit preview-fill">{{ ui('预成交', 'Est. fill') }} {{ formatOrderBookPrice(liveDepth.fills[liveDepth.fills.length - 1].price) }}</div>
          <div v-else class="book-price-unit">{{ quoteSymbol }} / {{ baseSymbol }}</div>
        </div>

                            
        <div class="bids-viewport">
          <div v-for="bid in shownBook.bids.slice(0, displayedDepth)" :key="bid.price" class="ob-row bid" @click="fillPriceFromBook(bid.price)">
             <div class="row-bg" :style="{ width: (parseFloat(bid.total) / (parseFloat(shownBook.bids[shownBook.bids.length-1]?.total || '1')) * 100) + '%' }"></div>
             <span class="price-val" :title="formatOrderBookPrice(bid.price)">{{ formatOrderBookPrice(bid.price) }}</span>
             <span :key="bid.amount" class="amount-val" :title="fmtAmt(bid.amount, baseAmountToken)">{{ fmtAmt(bid.amount, baseAmountToken) }}</span>
             <span class="total-val" :title="fmtAmt(bid.total, quoteAmountToken)">{{ fmtAmt(bid.total, quoteAmountToken) }}</span>
             <div class="conf-stats">
               <span v-if="bid.confirmedCount" class="c-badge" :title="String(bid.confirmedCount)">✓{{ bid.confirmedCount }}</span>
             </div>
          </div>
        </div>
      </section>

                         
    <section class="panel place-order-section">
      <div class="ticket-body">
        <div class="section-header">
          <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2L2 7l10 5 10-5-10-5z"/><path d="M2 17l10 5 10-5"/><path d="M2 12l10 5 10-5"/></svg>
          <h3>{{ ui('现货委托', 'Spot order') }}</h3>
          <span v-if="wallet.connected" class="wallet-pill connected">
            {{ wallet.address.slice(0,8) }}…{{ wallet.address.slice(-6) }}
          </span>
          <span v-else class="wallet-pill disconnected">{{ t('trading.disconnected') }}</span>
        </div>

        <MarketAssetIdentities v-if="currentMarket" :base="baseToken" :quote="quoteToken" :tokens="marketTokens" :listed="listedByID" />
        <div v-if="activeSpotSession" class="session-quick-bar" data-testid="spot-session-bar">
          <label class="session-quick-toggle">
            <input v-model="sessionKeyStore.quickTradeEnabled" type="checkbox" />
            <span>⚡ {{ ui('免弹窗快捷交易', 'One-Click Trading') }}</span>
          </label>
          <span class="session-quick-id" :title="activeSpotSession.sessionAddress">{{ ui('快捷账户', 'Quick-trade') }}</span>
        </div>
        <OrderTypeSwitch v-model="orderType" :disabled="orderLoading" />
        <div v-if="!wallet.connected" class="order-notice">{{ t('trading.connectPrompt') }}</div>
        <template v-else>
                                    
          <div class="side-tabs">
            <button :class="['side-btn buy', { active: orderSide === 'BUY' }]" @click="orderSide = 'BUY'">BUY</button>
            <button :class="['side-btn sell', { active: orderSide === 'SELL' }]" @click="orderSide = 'SELL'">SELL</button>
          </div>

          <div class="balance-strip" data-testid="spot-balance-strip">
            <div>
              <span>{{ useSpotSession ? ui('快捷可用', 'Quick-trade Available') : ui('可用', 'Available') }} {{ spendTokenLabel }}</span>
              <b data-testid="spot-available-balance">{{ !useSpotSession && balancesLoading ? ui('读取中', 'Loading') : fmtAmt(spendBalanceRaw, spendAmountToken) }}</b>
            </div>
            <div>
              <span>{{ ui('挂单冻结', 'Frozen') }}</span>
              <b>{{ fmtAmt(orderFrozenRaw, spendAmountToken) }}</b>
            </div>
            <div v-if="useSpotSession" data-testid="spot-session-fb-balance">
              <span>{{ ui('手续费 (FB)', 'Gas (FB)') }}</span>
              <b>{{ fmtAmt(activeSpotSessionFbRaw.toString(), FB_ASSET_ID) }}</b>
            </div>
          </div>
          <div v-if="spotSessionLowFbNotice" class="form-hint warn" data-testid="spot-session-low-fb">{{ spotSessionLowFbNotice }}</div>
          <div v-if="balancesError" class="form-hint error">{{ balancesError }}</div>

          <div class="order-fields">
            <div v-if="!isMarketOrder" class="o-field">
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
            <div v-if="isMarketOrder" class="summary-note">{{ ui('按撮合时的盘口成交，剩余数量自动撤销。成交价可能与预估不同。', 'Fills at the available prices when matched. Any remainder is canceled. Execution prices may differ from the estimate.') }}</div>
            <div v-else class="summary-note">{{ ui('限价单只会按你的限价或更优价格成交。', 'Limit orders fill at your limit price or better.') }}</div>
          </div>
        </template>

        <details class="ticket-fees" @toggle="feesExpanded = ($event.currentTarget as HTMLDetailsElement).open">
          <summary>{{ ui('手续费说明', 'Fee breakdown') }}</summary>
          <template v-if="feesExpanded">
            <div v-for="row in spotFeeRows" :key="row.label" class="fee-detail-row">
              <span>{{ row.label }}</span>
              <b>{{ row.value }}</b>
              <small>{{ row.detail }}</small>
            </div>
          </template>
        </details>
      </div>
      <div v-if="wallet.connected" class="ticket-actions">
        <div
          v-if="selectedPair"
          class="fee-highlight-pill"
          :class="spotFeePreview.role === 'maker' ? 'is-maker' : (spotFeePreview.role === 'taker_crossing' ? 'is-crossing' : 'is-market')"
          data-testid="spot-fee-highlight"
        >
          <template v-if="spotFeePreview.role === 'maker'">
            <span>{{ ui('挂单 Maker 0% 费率 · 成交倒赚 +0.04%', 'Maker 0% fee · Earn +0.04% rebate') }}</span>
            <b v-if="spotFeePreview.amountRaw !== null && orderPrecisionAvailable">+{{ fmtAmt(spotFeePreview.amountRaw.toString(), spotFeePreview.assetToken) }} {{ spotFeePreview.assetSymbol }}</b>
          </template>
          <template v-else-if="spotFeePreview.role === 'taker_crossing'">
            <span>{{ ui('当前价穿盘口将立即吃单（0.05%），挂入盘口内可倒赚 +0.04%', 'Crosses book (0.05% taker); place inside spread to earn +0.04%') }}</span>
            <b v-if="spotFeePreview.amountRaw !== null && orderPrecisionAvailable">−{{ fmtAmt(spotFeePreview.amountRaw.toString(), spotFeePreview.assetToken) }} {{ spotFeePreview.assetSymbol }}</b>
          </template>
          <template v-else>
            <span>{{ ui('市价吃单 Taker 0.05%（改用限价挂单可倒赚 +0.04%）', 'Market Taker 0.05% (use Limit Maker to earn +0.04%)') }}</span>
            <b v-if="spotFeePreview.amountRaw !== null && orderPrecisionAvailable">−{{ fmtAmt(spotFeePreview.amountRaw.toString(), spotFeePreview.assetToken) }} {{ spotFeePreview.assetSymbol }}</b>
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
          <span>{{ t('trading.myOrders.height') }}</span>
          <span>{{ t('trading.myOrders.status') }}</span>
          <span>{{ t('trading.myOrders.orderId') }}</span>
          <span>{{ t('trading.myOrders.tx') }}</span>
          <span class="text-right">{{ t('trading.myOrders.action') }}</span>
        </div>

        <div class="mo-list">
          <div v-for="order in myOrders" :key="order.order_id" v-order-type="order" class="mo-row">
            <span :class="['mo-side', order.side]">{{ order.side.toUpperCase() }}</span>
            <span class="mo-mono" :title="orderKind(order) === 'unavailable' ? t('trading.myOrders.unavailableTip') : undefined">{{ t('trading.myOrders.' + orderKind(order)) }}</span>
            <span class="mo-mono" :data-label="t('trading.price')">{{ orderKind(order) === 'limit' ? fmtPairPrice(order.price, baseAmountToken, quoteAmountToken) : '—' }}</span>
            <span class="mo-mono" :data-label="t('trading.amount')">{{ fmtAmt(order.amount, baseAmountToken) }}</span>
            <span class="mo-mono" :data-label="t('trading.myOrders.filledCol')">{{ fmtAmt(order.filled_base || '0', baseAmountToken) }}</span>
            <span class="mo-mono" :data-label="t('trading.myOrders.height')">{{ order.create_height || '-' }}</span>
            <span>
              <span :class="['mo-status', 'st-' + order.status]">{{ order.status === 'open' && orderCoverage.open_orders_unverified ? ui('待核实', 'Unverified') : order.status }}</span>
              <span :class="['order-owner-tag', spotOrderOwnerKind(order.owner)]" data-testid="spot-order-owner-badge">
                {{ spotOrderOwnerKind(order.owner) === 'session_local' ? ui('快捷交易 ⚡', 'One-Click ⚡') : spotOrderOwnerKind(order.owner) === 'session_remote' ? ui('快捷账户（本页未载入）', 'Quick-trade (Not in tab)') : ui('主钱包', 'Main Wallet') }}
              </span>
            </span>
            <span class="mo-oid" :data-label="t('trading.myOrders.orderId')" :title="order.order_id" @click="copyOrderId(order.order_id)">
              {{ copiedOrderId === order.order_id ? '✓ ' + t('trading.myOrders.copied') : order.order_id.slice(0, 10) + '…' }}
            </span>
            <button type="button" class="mo-tx" :data-label="t('trading.myOrders.tx')" :title="order.order_id" @click="emit('selectTx', order.order_id)">{{ order.order_id.slice(0, 10) }}…</button>
            <span class="text-right">
              <button v-if="order.status === 'open' && !orderCoverage.open_orders_unverified" class="cancel-btn" :disabled="cancellingId === order.order_id" @click="cancelOrder(order)">
                {{ cancellingId === order.order_id ? '…' : t('trading.myOrders.cancel') }}
              </button>
            </span>
          </div>
          <div v-if="!myOrdersError && !myOrdersLoading && myOrders.length === 0" class="empty-trades">{{ orderNotice ? ui('可查记录中暂无符合条件的委托。', 'No matching orders in the available records.') : t('trading.myOrders.noOrders') }}</div>
          <div v-if="cancelResult" class="order-result error">{{ cancelResult }}</div>
        </div>
      </template>
    </section>
    </div>
    <LimitPriceDeviationModal
      :show="Boolean(pendingPriceConfirm)"
      :pair-display="pendingPriceConfirm?.pairDisplay || selectedPairDisplay"
      :side="pendingPriceConfirm?.side || orderSide"
      :limit-price-text="pendingPriceConfirm?.priceDisplay || ''"
      :reference-price-text="pendingPriceConfirm?.refPriceDisplay || ''"
      :reference-source="pendingPriceConfirm?.refSource || 'bestBid'"
      :quote-symbol="pendingPriceConfirm?.quoteSymbol || quoteSymbol"
      :amount-text="pendingPriceConfirm?.amountDisplay || ''"
      :base-symbol="pendingPriceConfirm?.baseSymbol || baseSymbol"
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
  position: relative; z-index: 10; overflow: visible;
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

                       
.row-bg { position: absolute; height: 100%; top: 0; right: 0; pointer-events: none; opacity: 0.1; transition: width 0.5s; }

.ask .price-val { color: #ef4444; }
.ask .row-bg { background: #ef4444; }
.bid .price-val { color: #10b981; }
.bid .row-bg { background: #10b981; }

.conf-stats { display: flex; align-items: center; justify-content: flex-end; position: relative; z-index: 1; }
.c-badge { font-size: 0.6rem; background: #10b98122; color: #10b981; padding: 2px 4px; border-radius: 4px; }

.spread-banner {
  text-align: center; padding: 5px 0; margin: 2px 0; overflow-wrap: anywhere;
  background: rgba(255, 255, 255, 0.02); border-radius: 8px;
  flex-shrink: 0;
}
.price-big { font-size: 1.25rem; font-weight: 800; color: #fff; line-height: 1.2; }
.book-price-unit { font-size: 0.7rem; color: #64748b; margin-top: 2px; }

                   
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

.spin { animation: spin 1s linear infinite; }
@keyframes pulse { 0% { opacity: 0.5; } 50% { opacity: 1; } 100% { opacity: 0.5; } }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

.error-notice { color: #ef4444; font-size: 0.75rem; background: #ef444411; padding: 10px; border-radius: 8px; margin-bottom: 20px; }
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

               
.my-orders-section {
  --my-order-columns: .6fr .7fr 1fr 1fr 1fr .7fr .8fr 1.1fr 1.1fr .7fr;
  overflow-x: auto;
  scrollbar-width: thin;
}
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
.cancel-btn {
  padding: 4px 10px; border: 1px solid rgba(239,68,68,0.3); border-radius: 6px;
  background: rgba(239,68,68,0.08); color: #f87171; font-size: 0.7rem; font-weight: 700;
  cursor: pointer; transition: all 0.2s; font-family: inherit;
}
.cancel-btn:hover:not(:disabled) { background: rgba(239,68,68,0.2); }
.cancel-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.session-quick-bar { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 10px; border-radius: 8px; background: rgba(16, 185, 129, 0.1); border: 1px solid rgba(16, 185, 129, 0.35); font-size: 0.74rem; color: #6ee7b7; }
.session-quick-toggle { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; font-weight: 600; }
.session-quick-id { font-family: 'JetBrains Mono', monospace; font-size: 0.68rem; color: #a7f3d0; }
.form-hint.warn { color: #fcd34d; background: rgba(245, 158, 11, 0.12); border: 1px solid rgba(245, 158, 11, 0.32); padding: 6px 8px; border-radius: 7px; font-size: 0.74rem; }
.order-owner-tag { display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 999px; font-size: 0.64rem; font-weight: 700; margin-left: 4px; }
.order-owner-tag.main { background: rgba(148, 163, 184, 0.14); color: #cbd5e1; border: 1px solid rgba(148, 163, 184, 0.25); }
.order-owner-tag.session_local { background: rgba(16, 185, 129, 0.15); color: #6ee7b7; border: 1px solid rgba(16, 185, 129, 0.38); }
.order-owner-tag.session_remote { background: rgba(100, 116, 139, 0.2); color: #94a3b8; border: 1px solid rgba(148, 163, 184, 0.3); }
</style>
