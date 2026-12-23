<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Maximize2, Minimize2, Ruler } from 'lucide-vue-next'
import { ActionType, FormatDateType, TooltipShowRule, type Chart, type KLineData, type VisibleRange } from 'klinecharts'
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
  alignOracleToCandles, buildOracleSkeletonBars, oracleLineIndicatorName, planOracleSkeletonUpdate,
  type OracleChartPoint, type OracleIndicatorExtendData,
} from '../blockChartOracleLine'
import {
  dexPriceLineGroupId, planPriceLineOverlayDiff, selectVisiblePriceLines, toPriceLineOverlayCreate,
  type ChartPriceLine,
} from '../blockChartPriceLines'
import { fmtAmt, fmtRawFixed, getDecimals, getKnownDecimals, PRICE_SCALE_DECIMALS } from '../utils'

const props = defineProps<{
  marketKey: string
  trades: BlockTrade[]
  title: string
  subtitle?: string
  baseToken?: string | number
  quoteToken?: string | number
  priceDecimals?: number
  volumeDecimals?: number
  emptyText: string
  klineBuckets?: Record<string, BlockSnapshot[]>
  priceLines?: ChartPriceLine[]
  oraclePoints?: OracleChartPoint[]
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
const showOracleLine = ref(true)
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
const hasOraclePoints = computed(() => (props.oraclePoints?.length ?? 0) > 0)
const isOracleOnlyMode = computed(() => !candles.value.length && showOracleLine.value && hasOraclePoints.value)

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
let drawnSkeleton: KLineData[] = []
let renderedMode: 'none' | 'candles' | 'oracle_only' = 'none'
let oracleIndicatorActive = false
const heightTimeMap = new Map<number, number>()
let lastBucket = selectedBucket.value
let resize: ResizeObserver | undefined
let mountPromise: Promise<void> | undefined
let lastObservedWidth = 0
let resizeRaf = 0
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
    pricePrecision: props.priceDecimals ?? Math.max(0, Math.min(100, priceScale.value)),
    volumePrecision: props.volumeDecimals ?? Math.min(100, getDecimals(props.baseToken)),
  }
}

function formatPrice(raw: bigint) {
  const scale = priceScale.value
  const scaled = scale < 0 ? raw * 10n ** BigInt(-scale) : raw
  return props.priceDecimals !== undefined
    ? fmtRawFixed(scaled.toString(), Math.max(0, scale), props.priceDecimals)
    : fmtAmt(scaled, Math.max(0, scale))
}

function formatVolume(raw: bigint) {
  return props.volumeDecimals !== undefined
    ? fmtRawFixed(raw.toString(), getDecimals(props.baseToken), props.volumeDecimals)
    : fmtAmt(raw, props.baseToken)
}

function tooltipCustomForMode(oracleOnly: boolean) {
  if (oracleOnly) {
    return [{ title: ui('块高 / 时间', 'Block / Time'), value: '{time}' }]
  }
  return [
    { title: ui('块高 / 时间', 'Block / Time'), value: '{time}' },
    ...['open', 'high', 'low', 'close', 'volume'].map(key => ({ title: key, value: '{' + key + '}' })),
  ]
}

function applyVisualMode(oracleOnly: boolean) {
  if (!chart) return
  if (oracleOnly) {
    chart.setStyles({
      candle: {
        bar: {
          upColor: 'transparent', downColor: 'transparent', noChangeColor: 'transparent',
          upBorderColor: 'transparent', downBorderColor: 'transparent', noChangeBorderColor: 'transparent',
          upWickColor: 'transparent', downWickColor: 'transparent', noChangeWickColor: 'transparent',
        },
        priceMark: { high: { show: false }, low: { show: false }, last: { show: false } },
        tooltip: { custom: tooltipCustomForMode(true) },
      },
      indicator: {
        lastValueMark: {
          show: true,
          text: { show: true, color: '#ecfdf5' },
        },
      },
    })
    if (chart.getIndicatorByPaneId?.('candle_pane', 'MA')) {
      chart.overrideIndicator?.({ name: 'MA', visible: false }, 'candle_pane')
    }
  } else {
    chart.setStyles({
      candle: {
        bar: {
          upColor: '#10b981', downColor: '#ef4444', noChangeColor: '#888888',
          upBorderColor: '#10b981', downBorderColor: '#ef4444', noChangeBorderColor: '#888888',
          upWickColor: '#10b981', downWickColor: '#ef4444', noChangeWickColor: '#888888',
        },
        priceMark: { high: { show: true }, low: { show: true }, last: { show: true } },
        tooltip: { custom: tooltipCustomForMode(false) },
      },
      indicator: { lastValueMark: { show: false } },
    })
    if (chart.getIndicatorByPaneId?.('candle_pane', 'MA')) {
      chart.overrideIndicator?.({ name: 'MA', visible: true }, 'candle_pane')
    }
  }
}

function syncOracleIndicator(extendData: OracleIndicatorExtendData | null) {
  if (!chart) {
    oracleIndicatorActive = false
    return
  }
  if (!extendData) {
    if (oracleIndicatorActive || chart.getIndicatorByPaneId?.('candle_pane', oracleLineIndicatorName)) {
      chart.removeIndicator?.('candle_pane', oracleLineIndicatorName)
    }
    oracleIndicatorActive = false
    return
  }
  if (!oracleIndicatorActive || !chart.getIndicatorByPaneId?.('candle_pane', oracleLineIndicatorName)) {
    chart.createIndicator?.({ name: oracleLineIndicatorName, extendData }, true, { id: 'candle_pane' })
    oracleIndicatorActive = true
  } else {
    chart.overrideIndicator?.({ name: oracleLineIndicatorName, extendData }, 'candle_pane')
  }
}

function syncBars() {
  if (!chart) return
  const next = candles.value
  const oraclePts = props.oraclePoints ?? []
  const bucketChanged = lastBucket !== selectedBucket.value
  const targetMode: 'none' | 'candles' | 'oracle_only' = next.length > 0
    ? 'candles'
    : (showOracleLine.value && oraclePts.length > 0 ? 'oracle_only' : 'none')
  const modeChanged = renderedMode !== targetMode

  if (bucketChanged) {
    cancelMeasure()
    drawings.detach(chart)
    drawings = new BlockChartDrawings(drawingScope())
  }

  if (targetMode === 'candles') {
    if (modeChanged) {
      applyVisualMode(false)
      drawnSkeleton = []
    }
    const update = (bucketChanged || modeChanged) ? 'replace' : planBlockChartUpdate(drawn, next)
    const firstLoad = (!drawn.length || modeChanged) && next.length > 0
    if (update === 'tail') {
      const tail = next[next.length - 1]
      if (tail.startTimeMs) heightTimeMap.set(tail.startHeight, tail.startTimeMs)
      else heightTimeMap.delete(tail.startHeight)
      chart.updateData(tail.bar)
    } else if (update === 'replace') {
      heightTimeMap.clear()
      for (const c of next) if (c.startTimeMs) heightTimeMap.set(c.startHeight, c.startTimeMs)
      const right = chart.getVisibleRange().to
      const anchor = !bucketChanged && !modeChanged && right < drawn.length ? drawn[right - 1]?.startHeight : undefined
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
    syncOracleIndicator(showOracleLine.value && oraclePts.length > 0
      ? { mode: 'candles', aligned: alignOracleToCandles(next, oraclePts) }
      : null)
    syncPriceLines(update === 'replace')
  } else if (targetMode === 'oracle_only') {
    if (modeChanged) {
      cancelMeasure()
      clearPriceLines()
      drawings.detach(chart)
      applyVisualMode(true)
    }
    const nextSkel = buildOracleSkeletonBars(oraclePts, selectedBucket.value)
    const update = (bucketChanged || modeChanged) ? 'replace' : planOracleSkeletonUpdate(drawnSkeleton, nextSkel)
    const firstSkel = (!drawnSkeleton.length || modeChanged) && nextSkel.length > 0
    if (update === 'tail') {
      chart.updateData(nextSkel[nextSkel.length - 1])
    } else if (update === 'replace') {
      heightTimeMap.clear()
      chart.applyNewData(nextSkel, false)
    }
    if (firstSkel || bucketChanged) {
      const width = chartHost.value?.clientWidth ?? 0
      if (width) chart.setBarSpace(Math.max(4, (width - 130) / Math.max(20, Math.min(100, nextSkel.length + 4))))
      chart.scrollToRealTime()
    }
                                                                                              
    drawn = []
    drawnSkeleton = nextSkel
    syncOracleIndicator({ mode: 'oracle_only' })
  } else {
    if (modeChanged || drawn.length || drawnSkeleton.length) {
      syncOracleIndicator(null)
      applyVisualMode(false)
      heightTimeMap.clear()
      chart.applyNewData([], false)
    }
    drawn = []
    drawnSkeleton = []
    clearPriceLines()
  }

  renderedMode = targetMode
  lastBucket = selectedBucket.value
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
  chart?.setStyles({ candle: { tooltip: { custom: tooltipCustomForMode(renderedMode === 'oracle_only') } } })
}

function mountChart(): Promise<void> {
  if (chart) return Promise.resolve()
  if (mountPromise) return mountPromise
  loadFailed.value = false
  mountPromise = (async () => {
    try {
      const [pro] = await Promise.all([
        import('@klinecharts/pro'),
        import('@klinecharts/pro/dist/klinecharts-pro.css'),
      ])
      if (unmounted || !chartHost.value) return
      registerBlockChartTools()
      measureName = blockMeasureName
      const compact = chartHost.value.clientWidth < 520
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
      ready.value = true
    } catch {
      chart = undefined
      widget?.dispose()
      widget = undefined
      if (!unmounted) loadFailed.value = true
    } finally {
      mountPromise = undefined
    }
  })()
  return mountPromise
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

watch([selectedBucket, candles, () => props.oraclePoints, showOracleLine], syncBars)
watch(() => props.priceLines, () => syncPriceLines(false), { deep: true })
watch(() => props.marketKey, () => {
  clearPriceLines()
  syncOracleIndicator(null)
  if (renderedMode === 'oracle_only') applyVisualMode(false)
  drawn = []
  drawnSkeleton = []
  renderedMode = 'none'
})
watch(selectedBucket, (value) => {
  try { localStorage.setItem(bucketKey, String(value)) } catch {                           }
})
watch(chartLocale, applyLocale)
watch(symbol, value => widget?.setSymbol(value))

onMounted(() => {
  document.addEventListener('fullscreenchange', onFullscreen)
  if (typeof ResizeObserver !== 'undefined' && chartHost.value) {
    resize = new ResizeObserver((entries) => {
      const rect = entries[0]?.contentRect
      const width = rect ? rect.width : (chartHost.value?.clientWidth ?? 0)
      const height = rect ? rect.height : (chartHost.value?.clientHeight ?? 0)
      const wasHidden = lastObservedWidth <= 0
      lastObservedWidth = width
      if (width <= 0 || height <= 0) return
      if (!chart && !mountPromise) {
        void mountChart()
        return
      }
      if (chart) {
        if (resizeRaf) cancelAnimationFrame(resizeRaf)
        resizeRaf = requestAnimationFrame(() => {
          resizeRaf = 0
          if (unmounted || !chart) return
          chart.resize()
          if (wasHidden) syncPriceLines(false)
        })
      }
    })
    resize.observe(chartHost.value)
    if (chartHost.value.clientWidth > 0 && chartHost.value.clientHeight > 0) {
      lastObservedWidth = chartHost.value.clientWidth
      void mountChart()
    }
  } else {
    void mountChart()
  }
})
onBeforeUnmount(() => {
  unmounted = true
  if (resizeRaf) cancelAnimationFrame(resizeRaf)
  resize?.disconnect()
  document.removeEventListener('fullscreenchange', onFullscreen)
  if (chart) {
    syncOracleIndicator(null)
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
        <button v-if="hasOraclePoints" type="button" class="kline-tool oracle-toggle"
          :class="{ active: showOracleLine }" :aria-pressed="showOracleLine"
          data-testid="kline-oracle-toggle"
          :title="ui('显示/隐藏预言机指数报价折线', 'Toggle oracle index line')"
          @click="showOracleLine = !showOracleLine">
          <span class="oracle-line-swatch" aria-hidden="true"></span>{{ ui('指数报价', 'Oracle') }}
        </button>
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
      <div><span>{{ ui('量', 'Vol') }}</span><b>{{ formatVolume(stats.volume) }}</b></div>
    </div>

    <div class="kline-canvas" @pointerdown.capture="onToolClick">
      <div ref="chartHost" class="pro-chart"></div>
      <div v-if="loadFailed" class="kline-empty" role="status">
        {{ ui('图表加载失败', 'Chart could not load') }}
        <button type="button" class="kline-tool" @click="mountChart">{{ ui('重试', 'Retry') }}</button>
      </div>
      <div v-else-if="!candles.length && !isOracleOnlyMode" class="kline-empty">{{ emptyText }}</div>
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
.kline-tool.oracle-toggle.active { color: #a7f3d0; border-color: rgba(16,185,129,.48); background: rgba(16,185,129,.14); }
.oracle-line-swatch { display: inline-block; width: 14px; border-top: 2px solid rgba(16,185,129,.65); }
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

@media (max-width: 768px) {
  .kline-head { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 4px 6px; }
  .kline-controls { display: contents; }
  .kline-title-group { grid-area: 1 / 1; }
  .kline-tool { min-height: 32px; }
  .kline-tool.fullscreen { grid-area: 1 / 2; justify-self: end; }
  .kline-buckets { grid-area: 2 / 1; justify-self: start; gap: 2px; }
  .bucket-approx { display: none; }
  .kline-tool.measure { grid-area: 2 / 2; justify-self: end; }
  .kline-tool.oracle-toggle { grid-area: 3 / 1 / 3 / 3; justify-self: start; }
  .kline-stats { gap: 2px 10px; }
  .kline-stats div { gap: 3px; }
  .kline-stats b { font-size: .68rem; }
  .kline-canvas { min-height: 300px; }
}
@media (max-height: 520px) { .kline-chart:fullscreen, .kline-chart:fullscreen .kline-canvas { min-height: 0; } }
</style>
