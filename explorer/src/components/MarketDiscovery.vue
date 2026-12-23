<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { fetchMarketDepth, fetchMarketSearch, type MarketKind, type MarketDepthPage, type MarketListedAsset, type MarketSearchPage, type TokenInfo, type MarketIdentity } from '../api'
import type { OracleMarketView } from '../v11Api'
import { marketAssetIdentity } from '../marketAssetIdentity'
import { fmtAmt, fmtRawFixed } from '../utils'
import { FB_ASSET_ID, GENESIS_ASSET_METADATA, isAssetID } from '../../../shared/assetMetadata.mjs'
import { shortAssetID } from '../assetMetadata'
import AssetIcon from './AssetIcon.vue'
import AssetPairIcon from './AssetPairIcon.vue'

const pinnedBase = GENESIS_ASSET_METADATA.find(a => a.address === FB_ASSET_ID)!
const pinnedQuote = GENESIS_ASSET_METADATA.find(a => a.metadata.icon_asset === 'ETH.DAI')!
const PINNED_HOT_MARKET: MarketIdentity = {
  pair: `${pinnedBase.address}_${pinnedQuote.address}`,
  base_token: pinnedBase.address,
  quote_token: pinnedQuote.address,
}
const PINNED_HOT_TOKENS: TokenInfo[] = [pinnedBase, pinnedQuote].map(a => ({
  address: a.address, type: a.native_chain ? 'bridged' : 'system',
  native_chain: a.native_chain, native_contract: a.native_contract, ...a.metadata,
}))

const props = withDefaults(defineProps<{ kind?: MarketKind, node: string, selectedPair: string, selectedTokens?: TokenInfo[], autoSelect?: boolean, oracleMarkets?: OracleMarketView[] }>(), { kind: 'spot', autoSelect: true })
const mode = defineModel<'hot' | 'search' | 'custom'>({ required: true })
const emit = defineEmits<{
  select: [pair: MarketIdentity, tokens: TokenInfo[], userInitiated?: boolean]
  listed: [assets: MarketListedAsset[] | null]
}>()
const { locale } = useI18n()
const ui = (zh: string, en: string) => locale.value === 'zh' ? zh : en
const group = ref('')
const compareAsset = ref(false)
const hot = shallowRef<MarketDepthPage>()
const assets = shallowRef<MarketListedAsset[] | null>(null)
const listed = computed(() => assets.value && new Map(assets.value.map(a => [a.asset_id, a])))
const hotError = ref('')
const hotLoading = ref(false)
let hotRequest: AbortController | undefined
let refreshTimer: number | undefined
const groupAsset = computed(() => hot.value?.unit || listed.value?.get(group.value || hot.value?.group || ''))
                                                                               
const extraUnits = computed(() => {
  const options = new Map<string, string>()
  for (const token of props.selectedTokens || []) {
    if (!listed.value?.has(token.address)) options.set(token.address, marketAssetIdentity(token.address, token, listed.value, locale.value !== 'zh').name)
  }
  if (compareAsset.value && group.value && !listed.value?.has(group.value)) {
    options.set(group.value, hot.value?.unit?.label || options.get(group.value) || shortAssetID(group.value))
  }
  return [...options].map(([id, name]) => ({ id, name: name + ' · ' + shortAssetID(id) }))
})

async function loadHot() {
  hotRequest?.abort()
  const node = props.node
  if (!node) return
  const controller = new AbortController()
  hotRequest = controller
  hotLoading.value = true
  hotError.value = ''
  try {
    const page = await fetchMarketDepth(props.kind, node, group.value, controller.signal, compareAsset.value)
    if (controller.signal.aborted || node !== props.node) return
    hot.value = page
    assets.value = page.assets
    emit('listed', page.assets)
    selectFirstHotMarket()
  } catch (cause) {
    if (controller.signal.aborted || node !== props.node) return
    hot.value = undefined
    hotError.value = cause instanceof Error ? cause.message : ui('深度数据暂不可用', 'Depth unavailable')
  } finally {
    if (!controller.signal.aborted) hotLoading.value = false
  }
}

function selectFirstHotMarket() {
  const page = hot.value
  if (props.autoSelect && !props.selectedPair && mode.value === 'hot' && (page || useOracleFutures.value)) {
    const first = useOracleFutures.value ? hotPairs.value[0] : (page?.pairs[0] || PINNED_HOT_MARKET)
    if (first) emit('select', first, hotTokens.value, false)
  }
}
watch(() => props.autoSelect, selectFirstHotMarket)
watch(() => props.oracleMarkets, selectFirstHotMarket)

function showUnit(id: string) {
  group.value = id
  compareAsset.value = !listed.value?.has(id)
  mode.value = 'hot'
  hot.value = undefined
  void loadHot()
}

const query = ref('')
const cursor = ref('')
const previousCursors = ref<string[]>([])
const results = shallowRef<MarketSearchPage>()
const searchLoading = ref(false)
const searchError = ref('')
const searchInput = ref<HTMLInputElement>()
const retryKey = ref(0)
watch([() => props.node, () => props.kind, query], () => {
  cursor.value = ''
  previousCursors.value = []
}, { flush: 'sync' })

watch([mode, query, cursor, () => props.node, retryKey, () => props.kind], ([view, input, after, node], _, onCleanup) => {
  results.value = undefined
  searchError.value = ''
  searchLoading.value = false
  if (view !== 'search' || !node) return
  const controller = new AbortController()
  searchLoading.value = true
  async function load() {
    try {
      const page = await fetchMarketSearch(props.kind, node, input.trim(), after, controller.signal)
      if (!controller.signal.aborted) results.value = page
    } catch (cause) {
      if (!controller.signal.aborted) searchError.value = cause instanceof Error ? cause.message : ui('市场搜索失败', 'Market search failed')
    } finally {
      if (!controller.signal.aborted) searchLoading.value = false
    }
  }
  const timer = input && !after ? window.setTimeout(load, 180) : undefined
  if (timer === undefined) void load()
  onCleanup(() => { window.clearTimeout(timer); controller.abort() })
}, { immediate: true })

function nextPage() {
  const next = results.value?.next_cursor
  if (!next || next === cursor.value) return
  previousCursors.value.push(cursor.value)
  cursor.value = next
}

function previousPage() {
  cursor.value = previousCursors.value.pop() || ''
}

watch(mode, view => { if (view === 'search') void nextTick(() => searchInput.value?.focus({ preventScroll: true })) })
watch([() => props.node, () => props.kind], () => {
  group.value = ''
  compareAsset.value = false
  query.value = ''
  hot.value = undefined
  assets.value = null
  emit('listed', null)
  void loadHot()
}, { immediate: true, flush: 'sync' })

onMounted(() => {
  refreshTimer = window.setInterval(() => {
    if (mode.value === 'hot' && !hotLoading.value && !document.hidden) void loadHot()
  }, 60_000)
})
onBeforeUnmount(() => { hotRequest?.abort(); window.clearInterval(refreshTimer) })

type OracleCategory = 'crypto' | 'metal' | 'equity'
const oracleCategory = ref<OracleCategory>('crypto')
const oracleFilter = ref('')
const oracleCategoryInitialized = ref(false)
function oracleMarketCategory(m?: OracleMarketView): OracleCategory {
  const id = String(m?.feed_id || '').toUpperCase()
  if (id.startsWith('CRYPTO_')) return 'crypto'
  if (id.startsWith('METAL_')) return 'metal'
  return 'equity'
}
const oracleByPair = computed(() => {
  const map = new Map<string, OracleMarketView>()
  for (const m of props.oracleMarkets || []) {
    if (m?.pair && !String(m.status || '').includes('DELISTED')) map.set(m.pair, m)
  }
  return map
})
const hasMetalOracleMarkets = computed(() => [...oracleByPair.value.values()].some(m => oracleMarketCategory(m) === 'metal'))
watch(hasMetalOracleMarkets, has => {
  if (!has && oracleCategory.value === 'metal') oracleCategory.value = 'crypto'
}, { immediate: true })
watch([() => oracleByPair.value.size, () => props.selectedPair], ([size, pair]) => {
  if (!size || oracleCategoryInitialized.value) return
  oracleCategoryInitialized.value = true
  const cur = pair ? oracleByPair.value.get(pair) : undefined
  if (cur) oracleCategory.value = oracleMarketCategory(cur)
}, { immediate: true })
const oraclePairs = computed<MarketIdentity[]>(() => {
  if (props.kind !== 'future') return []
  return [...oracleByPair.value.values()].map(m => ({ pair: m.pair, base_token: m.base_code, quote_token: m.quote_token }))
})
const oracleTokens = computed<TokenInfo[]>(() => {
  if (!oraclePairs.value.length) return []
  const list: TokenInfo[] = []
  const seen = new Set<string>()
  for (const m of oracleByPair.value.values()) {
    if (m.base_code && !seen.has(m.base_code)) {
      seen.add(m.base_code)
      list.push({ address: m.base_code, type: 'oracle', symbol: m.base_code, name: m.base_code, decimals: 8, metadata: { version: 1, name: m.base_code, symbol: m.base_code, decimals: 8 } })
    }
    if (m.quote_token === pinnedQuote.address && !seen.has(pinnedQuote.address)) {
      seen.add(pinnedQuote.address)
      list.push(PINNED_HOT_TOKENS[1])
    }
  }
  return list
})
const useOracleFutures = computed(() => props.kind === 'future' && oraclePairs.value.length > 0)
const hotPairs = computed<MarketIdentity[]>(() => {
  const raw = hot.value?.pairs ?? []
  if (useOracleFutures.value) {
    const seen = new Set(raw.map(r => r.pair))
    const merged = [...raw, ...oraclePairs.value.filter(row => !seen.has(row.pair))]
    const q = oracleFilter.value.trim().toUpperCase()
    const filtered = merged.filter(row => {
      const m = oracleByPair.value.get(row.pair)
      if (!m || oracleMarketCategory(m) !== oracleCategory.value) return false
      return !q || m.base_code.toUpperCase().includes(q) || m.pair.toUpperCase().includes(q)
    })
    return filtered
  }
  const existing = raw.find(row => row.pair === PINNED_HOT_MARKET.pair)
  return existing ? [existing, ...raw.filter(row => row.pair !== PINNED_HOT_MARKET.pair)] : [PINNED_HOT_MARKET, ...raw]
})
const hotTokens = computed<TokenInfo[]>(() => {
  const raw = hot.value?.tokens ?? []
  const seen = new Set(raw.map(t => t.address))
  const extras = useOracleFutures.value ? oracleTokens.value : PINNED_HOT_TOKENS
  return [...raw, ...extras.filter(t => !seen.has(t.address))]
})
const loadingPage = computed(() => mode.value === 'hot' ? hotLoading.value && !hot.value && !oraclePairs.value.length : searchLoading.value)
const pageError = computed(() => mode.value === 'hot' ? (oraclePairs.value.length ? '' : hotError.value) : searchError.value)
const displayPairs = computed<MarketIdentity[]>(() => useOracleFutures.value || mode.value === 'hot'
  ? (!loadingPage.value && (hot.value || hotError.value || oraclePairs.value.length > 0) ? hotPairs.value : [])
  : (!searchError.value && !searchLoading.value ? (results.value?.pairs ?? []) : []))
const displayTokens = computed<TokenInfo[]>(() => useOracleFutures.value || mode.value === 'hot' ? hotTokens.value : (results.value?.tokens ?? []))
const showEmptyStatus = computed(() => !pageError.value && !loadingPage.value && (useOracleFutures.value
  ? !displayPairs.value.length
  : mode.value === 'hot'
    ? Boolean(hot.value && !hot.value.pairs.length && !oraclePairs.value.length)
    : !results.value?.pairs.length))
const tokenMap = computed(() => new Map(displayTokens.value.map(t => [t.address, t])))
const identity = (id: string) => marketAssetIdentity(id, tokenMap.value.get(id), listed.value, locale.value !== 'zh')
const depthRows = computed(() => new Map(hot.value?.pairs.map(row => [row.pair, row])))
function oracleRefPrice(pair: string): string {
  const m = oracleByPair.value.get(pair)
  const raw = m?.mark_price && m.mark_price !== '0' ? m.mark_price : (m?.internal_ref_wad || m?.anchor_index_wad)
  if (!raw || raw === '0' || !/^\d+$/.test(raw)) return ''
  return '$' + fmtRawFixed(raw, 18, 3)
}
function oracleSublabel(pair: string): string {
  const m = oracleByPair.value.get(pair)
  const lev = m?.max_leverage ? `${m.max_leverage}x` : ''
  return [lev, 'ETH.DAI'].filter(Boolean).join(' · ')
}
function oracleDepthSublabel(pair: string): string {
  const raw = depthRows.value.get(pair)?.depth_raw
  const asset = groupAsset.value
  if (raw != null && asset?.decimals != null) {
    return `${ui('深度', 'Depth')} ${fmtRawFixed(raw, asset.decimals, 3)} ${asset.label}`
  }
  return oracleByPair.value.get(pair)?.is_24x7 ? '24/7 Oracle' : 'Oracle'
}
function depthAmount(pair: string) {
  const raw = depthRows.value.get(pair)?.depth_raw
  const asset = groupAsset.value
  if (!asset || raw == null) return oracleRefPrice(pair) || '—'
  const text = asset.decimals == null
    ? raw + ' raw'
    : (useOracleFutures.value ? fmtRawFixed(raw, asset.decimals, 3) : fmtAmt(raw, asset.decimals))
  return text + ' ' + asset.label
}
function sampleMinutes(pair: string) {
  const minutes = depthRows.value.get(pair)?.sample_minutes
  return minutes != null && minutes < 1440 ? minutes : null
}
</script>

<template>
  <section class="discovery panel" :aria-label="kind === 'future' ? ui('合约市场', 'Perpetual markets') : ui('现货市场', 'Spot markets')">
    <div class="market-tools">
      <div v-if="useOracleFutures" class="market-views" :aria-label="ui('合约分类', 'Perpetual categories')" role="group">
        <button type="button" data-category="crypto" :aria-pressed="oracleCategory === 'crypto'" @click="oracleCategory = 'crypto'">{{ ui('加密货币', 'Crypto') }}</button>
        <button v-if="hasMetalOracleMarkets" type="button" data-category="metal" :aria-pressed="oracleCategory === 'metal'" @click="oracleCategory = 'metal'">{{ ui('贵金属', 'Metals') }}</button>
        <button type="button" data-category="equity" :aria-pressed="oracleCategory === 'equity'" @click="oracleCategory = 'equity'">{{ ui('美股', 'US Stocks') }}</button>
      </div>
      <div v-else class="market-views" :aria-label="ui('市场视图', 'Market view')" role="group">
        <button type="button" data-view="hot" :aria-pressed="mode === 'hot'" @click="mode = 'hot'">{{ ui('热门市场', 'Hot markets') }}</button>
        <button type="button" data-view="search" :aria-pressed="mode === 'search'" @click="mode = 'search'">{{ ui('搜索全部市场', 'Search all markets') }}</button>
        <button type="button" data-view="custom" :aria-pressed="mode === 'custom'" @click="mode = 'custom'">{{ ui('自由组合', 'Custom pair') }}</button>
      </div>
      <input v-if="useOracleFutures" v-model="oracleFilter" type="search" class="market-query" maxlength="64" autocomplete="off" spellcheck="false"
        :aria-label="ui('筛选合约标的', 'Filter perpetual markets')" :placeholder="ui('搜索标的，如 BTC / ANT / NVDA', 'Filter symbol, e.g. BTC / ANT / NVDA')"/>
      <label v-else-if="mode === 'hot' && (assets?.length || extraUnits.length)" class="market-group">
        {{ ui('按资产分组', 'Group by asset') }}
        <select :value="group || hot?.group || assets?.[0]?.asset_id" @change="showUnit(($event.target as HTMLSelectElement).value)">
          <optgroup v-if="assets?.length" :label="ui('已收录资产', 'Listed assets')">
            <option v-for="asset in assets" :key="asset.asset_id" :value="asset.asset_id">{{ asset.label }} · {{ asset.source }}</option>
          </optgroup>
          <optgroup v-if="extraUnits.length" :label="ui('按指定资产比较', 'Compare by exact asset')">
            <option v-for="asset in extraUnits" :key="asset.id" :value="asset.id">{{ asset.name }}</option>
          </optgroup>
        </select>
      </label>
      <div v-else-if="mode === 'search'" class="search-tools">
        <input ref="searchInput" v-model="query" type="search" class="market-query" maxlength="240" autocomplete="off" spellcheck="false"
          :aria-label="kind === 'future' ? ui('搜索全部合约市场', 'Search all perpetual markets') : ui('搜索全部现货市场', 'Search all spot markets')" :placeholder="ui('币名、交易对、合约或资产 ID', 'Name, pair, contract or asset ID')"/>
        <button v-if="isAssetID(query.trim())" class="compare-unit" type="button" @click="showUnit(query.trim())">{{ ui('按此资产比较深度', 'Compare depth in this asset') }}</button>
      </div>
    </div>
    <slot v-if="!useOracleFutures && mode === 'custom'" />
    <template v-else>
      <div v-if="!useOracleFutures && mode === 'hot'" class="depth-caption">
        <span>{{ hot?.coverage === 'full' ? ui('中间价 ±5% · 过去 24 小时双边深度中位数', '±5% of mid-price · Median two-sided depth over 24h')
          : ui('中间价 ±5% · 已观测双边深度中位数', '±5% of mid-price · Median observed two-sided depth') }}</span>
        <span v-if="hot?.coverage === 'partial'" class="coverage" role="status">{{ ui(`观察中 · 已覆盖 ${hot.sample_minutes} / 1440 分钟`, `Warming up · ${hot.sample_minutes} / 1440 min covered`) }}</span>
        <span v-if="hot?.as_of">{{ ui('截至', 'As of') }} {{ new Date(hot.as_of * 1000).toLocaleString(locale) }}</span>
        <details class="depth-help">
          <summary>{{ ui('深度怎么算', 'How depth is ranked') }}</summary>
          <p>{{ ui('每分钟看一次买卖盘口。以最高买价和最低卖价的中点为准，分别加总上下 5% 内的买单和卖单，取金额较小的一边。每组都用所选资产计量，再按过去 24 小时已观测分钟的中位数排序。', 'Each minute, we total bids and asks within 5% of the midpoint between the best bid and ask. The smaller side is the depth, measured in the selected asset. Markets are ranked by the median of the observed minutes over the last 24 hours.') }}</p>
        </details>
      </div>
      <div v-if="pageError" class="market-status" role="alert">
        {{ pageError }}
        <button type="button" @click="mode === 'hot' ? loadHot() : retryKey++">{{ ui('重试', 'Retry') }}</button>
      </div>
      <div v-if="!pageError && loadingPage" class="market-status" role="status">{{ ui('加载中…', 'Loading…') }}</div>
      <div v-if="displayPairs.length" class="market-list" :class="{ 'oracle-grid': useOracleFutures }">
        <button v-for="row in displayPairs" :key="row.pair" class="market-row" type="button" :data-pair="row.pair"
          :data-pinned="mode === 'hot' && !useOracleFutures && row.pair === PINNED_HOT_MARKET.pair ? 'true' : undefined"
          :aria-current="row.pair === selectedPair ? 'true' : undefined" @click="emit('select', row, displayTokens, true)">
          <template v-if="useOracleFutures">
            <span class="market-pair">
              <AssetIcon aria-hidden="true" :asset="row.base_token" :size="26" />
              <span class="market-leg" :title="row.base_token"><strong>{{ identity(row.base_token).name }}</strong><small>{{ oracleSublabel(row.pair) }}</small></span>
            </span>
            <span class="depth-number">
              <strong>{{ oracleRefPrice(row.pair) || '—' }}</strong>
              <small>{{ oracleDepthSublabel(row.pair) }}</small>
            </span>
          </template>
          <template v-else>
            <span class="market-pair">
              <AssetIcon v-if="props.kind === 'future' && row.quote_token === pinnedQuote.address" aria-hidden="true" :asset="row.base_token" :size="22" />
              <AssetPairIcon v-else aria-hidden="true" :pair="row.pair" :base="row.base_token" :quote="row.quote_token" :size="22" />
              <span class="market-leg">
                <strong class="pair-title" :title="`${row.base_token} / ${row.quote_token}`">{{ identity(row.base_token).name }} <span aria-hidden="true" class="separator">/</span> {{ identity(row.quote_token).name }}</strong>
                <small>{{ identity(row.base_token).source }} · {{ identity(row.quote_token).source }}</small>
              </span>
            </span>
            <span v-if="mode === 'hot'" class="depth-number">
              {{ depthAmount(row.pair) }}
              <small v-if="sampleMinutes(row.pair) != null">{{ oracleRefPrice(row.pair) ? oracleRefPrice(row.pair) + ' · ' : '' }}{{ ui('样本', 'Observed') }} {{ sampleMinutes(row.pair) }} min</small>
              <small v-else-if="!useOracleFutures && row.pair === PINNED_HOT_MARKET.pair && !depthRows.has(row.pair)">{{ ui('热门置顶', 'Pinned') }}</small>
              <small v-else-if="oracleByPair.has(row.pair)">{{ oracleByPair.get(row.pair)?.is_24x7 ? '24/7 Oracle' : 'Oracle' }}</small>
            </span>
          </template>
        </button>
      </div>
      <p v-if="showEmptyStatus" class="market-status pair-empty" role="status">{{ useOracleFutures ? ui('没有匹配的合约标的', 'No matching perpetual markets')
        : mode === 'search' ? (results?.next_cursor ? ui('本页没有匹配的市场，可点下一页继续查找。', 'No matches on this page. Continue with Next page.') : ui('没有匹配的已登记市场', 'No matching registered markets'))
        : hot?.coverage === 'unavailable' ? ui('尚无可用深度记录，可搜索全部市场或自由组合。', 'Depth history is unavailable. Search all markets or select a custom pair.')
        : ui('本组暂无可排名的市场，可搜索全部市场或自由组合。', 'No ranked markets in this group. Search all markets or select a custom pair.') }}</p>
      <div v-if="!useOracleFutures && mode === 'search' && (cursor || results?.next_cursor)" class="pages">
        <button type="button" :disabled="!cursor || searchLoading" @click="previousPage">{{ ui('上一页', 'Previous page') }}</button>
        <button type="button" :disabled="!results?.next_cursor || searchLoading" @click="nextPage">{{ ui('下一页', 'Next page') }}</button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.discovery { background: #10192b; color: #e2e8f0; }
.market-tools, .market-views, .market-group, .depth-caption, .search-tools, .pages { display:flex; align-items:center; flex-wrap:wrap; gap:6px 12px; }
.market-tools { justify-content:flex-start; gap:8px 12px; }
.market-views { gap:3px; }
button, select, input { font:inherit; }
.market-views button, .pages button, .market-status button, .compare-unit, select, .market-query { color:#cbd5e1; border:1px solid #34435e; border-radius:5px; background:#141f35; padding:5px 9px; font-size:.76rem; }
button, select { cursor:pointer; }
.market-views button[aria-pressed="true"] { background:#29355b; color:#e1e7ff; border-color:#6876b6; }
.market-group, .depth-caption, small, .market-status { font-size:.73rem; color:#aab6ca; }
.market-query { min-width:min(16rem,100%); }
.depth-caption { margin:7px 0 5px; }
.coverage { color:#e2bd7c; }
.depth-help summary { cursor:pointer; text-decoration:underline dotted; text-underline-offset:3px; }
.depth-help p { max-width:60ch; margin:5px 0; line-height:1.5; }
.market-list { display:grid; grid-template-columns:repeat(auto-fill, minmax(320px, 1fr)); gap:8px; margin-top:8px; max-height:12rem; overflow:auto; scrollbar-width:thin; }
.market-list.oracle-grid { grid-template-columns:repeat(auto-fill, minmax(220px, 1fr)); }
.market-row { display:flex; align-items:center; justify-content:space-between; gap:10px; width:100%; padding:8px 11px; border:1px solid #243149; border-radius:8px; color:#edf2fa; background:#141f35; text-align:start; transition:border-color .15s, background .15s; }
.market-row:hover, .market-row[aria-current="true"] { background:#1d2b47; border-color:#6876b6; }
.market-pair { display:flex; align-items:center; gap:9px; min-width:0; }
.market-leg { display:grid; min-width:0; }
.market-leg strong, .depth-number { font-size:.82rem; }
.market-leg .pair-title { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.market-leg small { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.separator { color:#74839b; }
.depth-number { display:grid; text-align:end; flex-shrink:0; font-variant-numeric:tabular-nums; overflow-wrap:anywhere; }
.market-status { margin:6px 0 0; padding:5px; }
.pages { margin-top:7px; justify-content:flex-end; }
.pages button:disabled { opacity:.45; }
:focus-visible { outline:2px solid #a5b4fc; outline-offset:-2px; }
@media(max-width:600px) {
  .market-tools { align-items:flex-start; }
  .market-query { width:100%; }
  .market-list { max-height:10.5rem; }
}
</style>
