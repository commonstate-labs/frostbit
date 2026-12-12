<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Maximize2, Minimize2, Ruler } from 'lucide-vue-next'
import { ActionType, FormatDateType, TooltipShowRule, type Chart, type VisibleRange } from 'klinecharts'
import type { KLineChartPro, Datafeed } from '@klinecharts/pro'
import { BlockChartDrawings } from '../blockChartDrawings'
import {
  blockMeasureName, blockTimeXAxisName, createBlockTimeFormatter,
  localTimeZoneLabel, registerBlockChartTools, resolveLocalTimeZone,
} from '../blockChartTools'
import {
  createBlockTradeMerger, normalizeBlockSnapshot, planBlockChartUpdate,
  type BlockCandle, type BlockSnapshot, type BlockTrade,
} from '../blockChartData'
import {
  dexPriceLineGroupId, planPriceLineOverlayDiff, selectVisiblePriceLines, toPriceLineOverlayCreate,
  type ChartPriceLine,
} from '../blockChartPriceLines'
import { fmtAmt, getDecimals, getKnownDecimals, PRICE_SCALE_DECIMALS } from '../utils'

const props = defineProps<{
  marketKey: string
  trades: BlockTrade[]
  title: string
  subtitle?: string
  baseToken?: string | number
  quoteToken?: string | number
  emptyText: string
  klineBuckets?: Record<string, BlockSnapshot[]>
  priceLines?: ChartPriceLine[]
}>()
const emit = defineEmits<{ cancelOrder: [orderId: string] }>()

const { locale } = useI18n()
const ui = (zh: string, en: string) => locale.value === 'zh' ? zh : en
const chartLocale = computed(() => ui('zh-CN', 'en-US'))
const buckets = [1, 5, 20, 100]
const bucketApproxLabel: Record<number, string> = { 1: '~5s', 5: '~25s', 20: '~2m', 100: '~8m' }
const bucketKey = 'dex.kline.bucketBlocks'
function storedBucket() {
  try {
    const stored = Number(localStorage.getItem(bucketKey))
    if (buckets.includes(stored)) return stored
  } catch {                                }
  return 5
}
const selectedBucket = ref(storedBucket())
const root = ref<HTMLElement>()
const chartHost = ref<HTMLElement>()
const fullscreen = ref(false)
const measuring = ref('')
const ready = ref(false)
const loadFailed = ref(false)
const range = ref<Pick<VisibleRange, 'from' | 'to'>>()
const snapshot = computed(() => {
  const rows = props.klineBuckets?.[selectedBucket.value]
  if (props.klineBuckets && !rows) return []
  return rows?.length
    ? normalizeBlockSnapshot(rows, selectedBucket.value, props.baseToken, props.quoteToken)
    : undefined
})
const mergeTrades = computed(() => createBlockTradeMerger(
  snapshot.value, selectedBucket.value, props.baseToken, props.quoteToken,
))
const candles = computed(() => mergeTrades.value(props.trades))

const stats = computed(() => {
  const bars = candles.value
  const from = Math.max(0, range.value?.from ?? bars.length - 100)
  const to = Math.min(bars.length, range.value?.to ?? bars.length)
  if (from >= to) return undefined
  let high = bars[from].high
  let low = bars[from].low
  let volume = 0n
  let trades = 0
  let hasTime = false
  for (let i = from; i < to; i++) {
    const candle = bars[i]
    if (candle.high > high) high = candle.high
    if (candle.low < low) low = candle.low
    volume += candle.volume
    trades += candle.trades
    if (candle.startTimeMs) hasTime = true
  }
  return { first: bars[from], last: bars[to - 1], high, low, volume, trades, hasTime }
})

const localTimeZone = resolveLocalTimeZone()
const tzLabel = localTimeZoneLabel(localTimeZone)
const formatBlockTime = createBlockTimeFormatter(localTimeZone)

let widget: KLineChartPro | undefined
let chart: Chart | undefined
let drawn: readonly BlockCandle[] = []
const heightTimeMap = new Map<number, number>()
let lastBucket = selectedBucket.value
let resize: ResizeObserver | undefined
let unmounted = false
let measureName = ''
let drawings = new BlockChartDrawings(drawingScope())

function drawingScope() {
  return JSON.stringify([props.marketKey, selectedBucket.value])
}

const priceScale = computed(() => {
  const known = (asset?: string | number) => typeof asset === 'string' ? getKnownDecimals(asset) : getDecimals(asset)
  const base = known(props.baseToken)
  const quote = known(props.quoteToken)
  return base === undefined || quote === undefined ? PRICE_SCALE_DECIMALS : PRICE_SCALE_DECIMALS + quote - base
})

function symbol() {
  return {
    ticker: [props.baseToken, props.quoteToken].filter(Boolean).join('/'),
    pricePrecision: Math.max(0, Math.min(100, priceScale.value)),
    volumePrecision: Math.min(100, getDecimals(props.baseToken)),
  }
}

function formatPrice(raw: bigint) {
  return priceScale.value < 0
    ? fmtAmt(raw * 10n ** BigInt(-priceScale.value), 0)
    : fmtAmt(raw, priceScale.value)
}

function syncBars() {
  if (!chart) return
  const next = candles.value
  const bucketChanged = lastBucket !== selectedBucket.value
  const update = bucketChanged ? 'replace' : planBlockChartUpdate(drawn, next)
  const firstLoad = !drawn.length && next.length > 0
  if (bucketChanged) {
    cancelMeasure()
    drawings.detach(chart)
    drawings = new BlockChartDrawings(drawingScope())
  }
  if (update === 'tail') {
    const tail = next[next.length - 1]
    if (tail.startTimeMs) heightTimeMap.set(tail.startHeight, tail.startTimeMs)
    else heightTimeMap.delete(tail.startHeight)
    chart.updateData(tail.bar)
  } else if (update === 'replace') {
    heightTimeMap.clear()
    for (const c of next) if (c.startTimeMs) heightTimeMap.set(c.startHeight, c.startTimeMs)
    const right = chart.getVisibleRange().to
    const anchor = !bucketChanged && right < drawn.length ? drawn[right - 1]?.startHeight : undefined
    chart.applyNewData(next.map(c => c.bar), false)
    if (anchor !== undefined && next.length) chart.scrollToTimestamp(anchor)
  }
  if (firstLoad || bucketChanged) {
    const width = chartHost.value?.clientWidth ?? 0
    if (width) chart.setBarSpace(Math.max(2, (width - 130) / 100))
    chart.scrollToRealTime()
  }
  if (update === 'replace' && next.length) drawings.restore(chart)
  drawn = next
  lastBucket = selectedBucket.value
  syncPriceLines(update === 'replace')
}

let renderedPriceLines = new Map<string, string>()

function clearPriceLines() {
  if (chart && renderedPriceLines.size) chart.removeOverlay({ groupId: dexPriceLineGroupId })
  renderedPriceLines = new Map()
}

function syncPriceLines(forceReset = false) {
  if (!chart || !drawn.length) {
    if (renderedPriceLines.size) clearPriceLines()
    return
  }
  if (forceReset && renderedPriceLines.size) clearPriceLines()
  const refPrice = drawn[drawn.length - 1]?.bar.close
  const visible = selectVisiblePriceLines(props.priceLines ?? [], refPrice)
  const diff = planPriceLineOverlayDiff(renderedPriceLines, visible)
  for (const id of diff.removeIds) chart.removeOverlay({ id, groupId: dexPriceLineGroupId })
  for (const line of diff.update) {
    chart.overrideOverlay({
      id: line.id,
      groupId: dexPriceLineGroupId,
      points: [{ value: line.price }],
      extendData: line,
    })
  }
  for (const line of diff.create) {
    chart.createOverlay(toPriceLineOverlayCreate(line, orderId => emit('cancelOrder', orderId)), 'candle_pane')
  }
  renderedPriceLines = diff.nextSignatures
}

                                                                                          
const localFeed: Datafeed = {
  searchSymbols: async () => [],
  getHistoryKLineData: async () => [],
  subscribe() {},
  unsubscribe() {},
}

function applyLocale() {
  widget?.setLocale(chartLocale.value)
  if (measureName) chart?.overrideOverlay({ name: measureName, extendData: { locale: locale.value } })
  chart?.setStyles({ candle: { tooltip: { custom: [
    { title: ui('块高 / 时间', 'Block / Time'), value: '{time}' },
    ...['open', 'high', 'low', 'close', 'volume'].map(key => ({ title: key, value: '{' + key + '}' })),
  ] } } })
}

async function mountChart() {
  loadFailed.value = false
  try {
    const [pro] = await Promise.all([
      import('@klinecharts/pro'),
      import('@klinecharts/pro/dist/klinecharts-pro.css'),
    ])
    if (unmounted || !chartHost.value) return
    registerBlockChartTools()
    measureName = blockMeasureName
    const compact = chartHost.value.clientWidth < 440
    widget = new pro.KLineChartPro({
      container: chartHost.value,
      managedData: true,
      onCreateOverlay: (instance, overlay) => { drawings.create(instance, overlay) },
      onRemoveDrawings: instance => { drawings.clear(instance) },
      datafeed: localFeed,
      theme: 'dark',
      locale: chartLocale.value,
      ...(localTimeZone ? { timezone: localTimeZone } : {}),
      symbol: symbol(),
      period: { multiplier: selectedBucket.value, timespan: 'block', text: '' },
      periods: [],
      drawingBarVisible: !compact,
      mainIndicators: ['MA'],
      subIndicators: ['VOL'],
      watermark: '',
      styles: {
        grid: { horizontal: { color: '#212b3a' }, vertical: { color: '#1b2532' } },
        candle: {
          bar: {
            upColor: '#10b981', downColor: '#ef4444',
            upBorderColor: '#10b981', downBorderColor: '#ef4444',
            upWickColor: '#10b981', downWickColor: '#ef4444',
          },
          tooltip: { showRule: compact ? TooltipShowRule.FollowCross : TooltipShowRule.Always },
        },
      },
    })
    chart = widget.getChart()
    chart.setCustomApi({
      formatDate: (_, height, __, type) =>
        formatBlockTime(height, heightTimeMap.get(height), type === FormatDateType.XAxis ? 'axis' : 'detail'),
    })
    chart.setPaneOptions({ id: 'x_axis_pane', axisOptions: { name: blockTimeXAxisName } })
    applyLocale()
    chart.setOffsetRightDistance(6)
    chart.subscribeAction(ActionType.OnVisibleRangeChange, (next: VisibleRange) => {
      if (next.from !== range.value?.from || next.to !== range.value?.to) {
        range.value = { from: next.from, to: next.to }
      }
    })
    syncBars()
    if (typeof ResizeObserver !== 'undefined') {
      resize = new ResizeObserver(() => chart?.resize())
      resize.observe(chartHost.value)
    }
    ready.value = true
  } catch {
    chart = undefined
    widget?.dispose()
    widget = undefined
    if (!unmounted) loadFailed.value = true
  }
}

function cancelMeasure() {
  if (measuring.value) chart?.removeOverlay(measuring.value)
  measuring.value = ''
}
function toggleMeasure() {
  if (measuring.value) return cancelMeasure()
  if (!chart || !candles.value.length) return
  const id = drawings.create(chart, {
    name: measureName, groupId: 'drawing_tools', extendData: { locale: locale.value },
    onDrawEnd: () => { measuring.value = ''; return false },
    onRemoved: ({ overlay }) => {
      if (measuring.value === overlay.id) measuring.value = ''
      return false
    },
  }, 'candle_pane')
  if (typeof id === 'string') measuring.value = id
}
function onToolClick(event: Event) {
  if (measuring.value && event.target instanceof Element && event.target.closest('.klinecharts-pro-drawing-bar')) {
    cancelMeasure()
  }
}
function onFullscreen() {
  fullscreen.value = document.fullscreenElement === root.value
}
function toggleFullscreen() {
  const action = fullscreen.value ? document.exitFullscreen() : root.value?.requestFullscreen()
  action?.catch(() => {})
}

watch([selectedBucket, candles], syncBars)
watch(() => props.priceLines, () => syncPriceLines(false), { deep: true })
watch(() => props.marketKey, () => clearPriceLines())
watch(selectedBucket, (value) => {
  try { localStorage.setItem(bucketKey, String(value)) } catch {                           }
})
watch(chartLocale, applyLocale)
watch(symbol, value => widget?.setSymbol(value))

onMounted(() => {
  document.addEventListener('fullscreenchange', onFullscreen)
  void mountChart()
})
onBeforeUnmount(() => {
  unmounted = true
  resize?.disconnect()
  document.removeEventListener('fullscreenchange', onFullscreen)
  if (chart) {
    clearPriceLines()
    drawings.detach(chart)
  }
  widget?.dispose()
  chart = undefined
})
</script>

<template>
  <section ref="root" class="kline-chart" @keydown.esc="cancelMeasure">
    <div class="kline-head">
      <div class="kline-title-group">
        <div class="kline-title">{{ title }}</div>
        <div class="kline-subtitle">{{ subtitle }}</div>
      </div>
      <div class="kline-controls">
        <div class="kline-buckets" role="group" :aria-label="ui('每根 K 线的区块数', 'Blocks per candle')">
          <button v-for="bucket in buckets" :key="bucket" type="button"
            :class="{ active: selectedBucket === bucket }" :aria-pressed="selectedBucket === bucket"
            :title="ui(`每根 K 线聚合 ${bucket} 个区块（按约 5 秒/块估算 ${bucketApproxLabel[bucket]}，空块节能期会拉长）`, `${bucket} blocks per bar (~${bucketApproxLabel[bucket].slice(1)} at ~5s/block; longer during idle blocks)`)"
            @click="selectedBucket = bucket">{{ bucket }}{{ ui('块', 'B') }}<span class="bucket-approx"> · {{ bucketApproxLabel[bucket] }}</span></button>
        </div>
        <button type="button" class="kline-tool measure" :class="{ active: measuring }"
          :aria-pressed="!!measuring" :disabled="!ready || !candles.length"
          :title="ui('选择两个点，测量块高差、价差与涨跌幅', 'Select two points to measure blocks, price and percent change')"
          @click="toggleMeasure">
          <Ruler :size="15" aria-hidden="true" />{{ ui('测量', 'Measure') }}
        </button>
        <button v-if="root?.requestFullscreen" type="button" class="kline-tool fullscreen"
          :aria-label="fullscreen ? ui('退出全屏', 'Exit full screen') : ui('全屏', 'Full screen')"
          :title="fullscreen ? ui('退出全屏', 'Exit full screen') : ui('全屏', 'Full screen')" @click="toggleFullscreen">
          <component :is="fullscreen ? Minimize2 : Maximize2" :size="15" aria-hidden="true" />
        </button>
      </div>
    </div>

    <div v-if="stats" class="kline-stats">
      <div><span>{{ ui('收盘', 'Close') }}</span><b :class="stats.last.close >= stats.last.open ? 'up' : 'down'">{{ formatPrice(stats.last.close) }}</b></div>
      <div><span>{{ ui('高', 'High') }}</span><b>{{ formatPrice(stats.high) }}</b></div>
      <div><span>{{ ui('低', 'Low') }}</span><b>{{ formatPrice(stats.low) }}</b></div>
      <div><span>{{ ui('量', 'Vol') }}</span><b>{{ fmtAmt(stats.volume, baseToken) }}</b></div>
    </div>

    <div class="kline-canvas" @pointerdown.capture="onToolClick">
      <div ref="chartHost" class="pro-chart"></div>
      <div v-if="loadFailed" class="kline-empty" role="status">
        {{ ui('图表加载失败', 'Chart could not load') }}
        <button type="button" class="kline-tool" @click="mountChart">{{ ui('重试', 'Retry') }}</button>
      </div>
      <div v-else-if="!candles.length" class="kline-empty">{{ emptyText }}</div>
    </div>
    <div class="kline-foot">
      <span v-if="measuring" role="status">{{ ui('在主图上选择两个点', 'Select two points on the price chart') }}</span>
      <span v-else>{{ stats ? '#' + stats.first.startHeight + '–#' + stats.last.endHeight + (stats.hasTime ? ' · ' + tzLabel : '') : '—' }}</span>
      <span>{{ ui('成交 ', 'Trades ') + (stats?.trades ?? 0) }}</span>
    </div>
  </section>
</template>

<style scoped>
.kline-chart {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 420px;
  min-width: 0;
}

.kline-chart:fullscreen { box-sizing: border-box; height: 100%; padding: 6px; background: #0b1019; }

.kline-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin-bottom: 3px;
}

.kline-title-group { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 8px; min-width: 0; }
.kline-title { color: #fff; font-size: .9rem; font-weight: 800; line-height: 1.2; }
.kline-subtitle {
  color: #94a3b8;
  font-size: 0.68rem;
  font-weight: 600;
}

.kline-buckets {
  display: flex;
  gap: 4px;
  background: rgba(0,0,0,0.26);
  border: 1px solid rgba(255,255,255,0.06);
  border-radius: 8px;
  padding: 3px;
  flex-shrink: 0;
}

.kline-controls { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.kline-tool {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  box-sizing: border-box;
  min-height: 29px;
  padding: 4px 8px;
  border: 1px solid rgba(148,163,184,.22);
  border-radius: 6px;
  color: #cbd5e1;
  background: #141c2a;
  font-family: inherit;
  font-size: .72rem;
  font-weight: 700;
  cursor: pointer;
}
.kline-tool:hover, .kline-tool.active { color: #eef2ff; border-color: #818cf8; background: #272943; }
.kline-tool:disabled { opacity: .45; cursor: default; }
.kline-buckets button {
  border: 0;
  background: transparent;
  color: #64748b;
  border-radius: 6px;
  padding: 5px 8px;
  font-size: 0.66rem;
  font-weight: 900;
  cursor: pointer;
  font-family: inherit;
}

.kline-buckets button.active {
  color: #f8fafc;
  background: rgba(99,102,241,0.2);
}
.bucket-approx { opacity: 0.72; font-weight: 600; }

.kline-stats {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 16px;
  margin-bottom: 4px;
  line-height: 1.4;
}

.kline-stats div {
  display: inline-flex;
  align-items: baseline;
  gap: 5px;
  max-width: 100%;
}

.kline-stats span {
  color: #94a3b8;
  font-size: .68rem;
}

.kline-stats b {
  color: #e2e8f0;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.73rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.kline-stats b.up { color: #10b981; }
.kline-stats b.down { color: #ef4444; }

.kline-canvas {
  position: relative;
  flex: 1 1 0;
  min-height: 360px;
  overflow: hidden;
  border: 1px solid rgba(255,255,255,0.05);
  border-radius: 3px;
  background: rgba(2,6,23,0.38);
}

.pro-chart.klinecharts-pro, .pro-chart {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
}

.pro-chart.klinecharts-pro[data-theme=dark] {
  --klinecharts-pro-background-color: #0d141f;
  --klinecharts-pro-popover-background-color: #1a2434;
  --klinecharts-pro-primary-color: #a5b4fc;
  --klinecharts-pro-hover-background-color: rgba(129,140,248,.16);
  --klinecharts-pro-selected-color: rgba(129,140,248,.2);
  --klinecharts-pro-text-color: #dbe4ef;
  --klinecharts-pro-text-second-color: #91a0b5;
  --klinecharts-pro-border-color: #283249;
}

                                                                          
                                                                              
                               
.pro-chart :deep(.klinecharts-pro-period-bar .symbol),
.pro-chart :deep(.klinecharts-pro-period-bar .symbol + .tools + .tools),
.pro-chart :deep(.klinecharts-pro-period-bar .tools:last-child) { display: none; }
.pro-chart :deep(.klinecharts-pro-period-bar .tools) { padding-inline: 9px; font-size: 12px; }
.pro-chart :deep(.klinecharts-pro-modal .inner) {
  max-width: calc(100% - 12px);
  max-height: calc(100% - 12px);
  overflow: auto;
}
.pro-chart :deep(.klinecharts-pro-drawing-bar .item .icon-arrow) { opacity: .7; }

.kline-empty {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: #94a3b8;
  font-weight: 700;
  font-size: 0.82rem;
  text-align: center;
  padding: 24px;
  pointer-events: none;
}
.kline-empty button { pointer-events: auto; }

.kline-foot {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  padding-top: 3px;
  color: #64748b;
  font-size: 0.68rem;
  font-weight: 800;
  font-family: 'JetBrains Mono', monospace;
}

@media (max-width: 720px) {
  .kline-head { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 3px 6px; }
  .kline-controls { display: contents; }
  .kline-title-group { grid-area: 1 / 1; }
  .kline-tool.fullscreen { grid-area: 1 / 2; justify-self: end; }
  .kline-buckets { grid-area: 2 / 1; justify-self: start; gap: 2px; }
  .bucket-approx { display: none; }
  .kline-tool.measure { grid-area: 2 / 2; justify-self: end; }
  .kline-stats { gap: 1px 10px; }
  .kline-stats div { gap: 3px; }
  .kline-stats b { font-size: .66rem; }
  .kline-canvas { min-height: 470px; }
}
@media (max-height: 520px) { .kline-chart:fullscreen, .kline-chart:fullscreen .kline-canvas { min-height: 0; } }
</style>
