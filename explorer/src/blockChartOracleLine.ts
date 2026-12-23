import * as klinecharts from 'klinecharts'
import type { IndicatorSeries, KLineData, LineType } from 'klinecharts'
import type { BlockCandle } from './blockChartData'

export const oracleLineIndicatorName = 'DEX_ORACLE_INDEX'
const ORACLE_LINE_COLOR = 'rgba(16, 185, 129, 0.65)'

export interface OracleChartPoint {
  round: number
  height: number
  price: number
}

export interface OracleIndicatorExtendData {
  mode: 'candles' | 'oracle_only'
  aligned?: readonly (number | undefined)[]
}

interface OracleIndicatorDatum {
  oracle?: number
}

function validPoint(p: OracleChartPoint): boolean {
  return Number.isSafeInteger(p.height) && p.height > 0 && Number.isFinite(p.price) && p.price > 0
}

function orderedPoints(points: readonly OracleChartPoint[]): readonly OracleChartPoint[] {
  let clean = true
  let sorted = true
  for (let i = 0; i < points.length; i++) {
    const cur = points[i]
    if (!validPoint(cur)) { clean = false; break }
    if (i > 0) {
      const prev = points[i - 1]
      if (cur.height < prev.height || (cur.height === prev.height && cur.round < prev.round)) {
        sorted = false
      }
    }
  }
  if (clean && sorted) return points
  const filtered = clean ? points.slice() : points.filter(validPoint)
  return filtered.sort((a, b) => a.height - b.height || a.round - b.round)
}

                                                                                                                                      
export function alignOracleToCandles(
  candles: readonly Pick<BlockCandle, 'startHeight' | 'endHeight'>[],
  points: readonly OracleChartPoint[],
): (number | undefined)[] {
  if (!candles.length) return []
  const sorted = orderedPoints(points)
  if (!sorted.length) return candles.map(() => undefined)
  const aligned: (number | undefined)[] = new Array(candles.length)
  let j = 0
  let latest: number | undefined
  for (let i = 0; i < candles.length; i++) {
    const endHeight = candles[i].endHeight
    while (j < sorted.length && sorted[j].height <= endHeight) {
      latest = sorted[j].price
      j++
    }
    aligned[i] = latest
  }
  return aligned
}

                                                                                                                         
export function buildOracleSkeletonBars(
  points: readonly OracleChartPoint[],
  bucketSize: number,
): KLineData[] {
  const size = Math.max(1, Math.trunc(bucketSize))
  const sorted = orderedPoints(points)
  const bars: KLineData[] = []
  for (let i = 0; i < sorted.length; i++) {
    const { height, price } = sorted[i]
    const startHeight = Math.floor((height - 1) / size) * size + 1
    const last = bars[bars.length - 1]
    if (last && last.timestamp === startHeight) {
      last.open = price
      last.high = price
      last.low = price
      last.close = price
    } else {
      bars.push({ timestamp: startHeight, open: price, high: price, low: price, close: price, volume: 0 })
    }
  }
  return bars
}

                                                                                                  
export function planOracleSkeletonUpdate(
  prev: readonly KLineData[],
  next: readonly KLineData[],
): 'none' | 'tail' | 'replace' {
  if (prev === next || (!prev.length && !next.length)) return 'none'
  if (!prev.length || next.length < prev.length || next.length > prev.length + 1) return 'replace'
  const prefix = next.length === prev.length ? prev.length - 1 : prev.length
  for (let i = 0; i < prefix; i++) {
    if (prev[i].timestamp !== next[i].timestamp || prev[i].close !== next[i].close) return 'replace'
  }
  if (next.length > prev.length) return 'tail'
  const oldLast = prev[prefix]
  const newLast = next[prefix]
  if (oldLast.timestamp !== newLast.timestamp) return 'replace'
  return oldLast.close === newLast.close ? 'none' : 'tail'
}

let registered = false

export function registerOracleLineIndicator(): void {
  if (registered) return
  const register = Object.prototype.hasOwnProperty.call(klinecharts, 'registerIndicator')
    ? klinecharts.registerIndicator
    : undefined
  if (typeof register !== 'function') return
  registered = true
  const seriesPrice = (Object.prototype.hasOwnProperty.call(klinecharts, 'IndicatorSeries')
    ? klinecharts.IndicatorSeries?.Price
    : undefined) ?? ('price' as IndicatorSeries)
  const lineSolid = (Object.prototype.hasOwnProperty.call(klinecharts, 'LineType')
    ? klinecharts.LineType?.Solid
    : undefined) ?? ('solid' as LineType)
  register<OracleIndicatorDatum>({
    name: oracleLineIndicatorName,
    shortName: '',
    series: seriesPrice,
    shouldFormatBigNumber: false,
    figures: [{ key: 'oracle', title: 'Oracle ', type: 'line' }],
    styles: {
      lines: [{ style: lineSolid, size: 1.5, color: ORACLE_LINE_COLOR, dashedValue: [], smooth: false }],
    },
    calc(dataList, indicator) {
      const ext = indicator.extendData as OracleIndicatorExtendData | undefined
      if (ext?.mode === 'oracle_only') {
        return dataList.map(d => ({ oracle: Number.isFinite(d.close) && d.close > 0 ? d.close : undefined }))
      }
      const aligned = ext?.aligned
      return dataList.map((_, i) => ({ oracle: aligned?.[i] }))
    },
    draw({ ctx, indicator, visibleRange, bounding, xAxis, yAxis }) {
      const result = indicator.result
      if (!result.length) return false
      const from = Math.max(0, visibleRange.from)
      const to = Math.min(result.length - 1, visibleRange.to)
      const pts: { x: number; y: number }[] = []
      for (let i = from; i <= to; i++) {
        const v = result[i]?.oracle
        if (v !== undefined && Number.isFinite(v)) {
          pts.push({ x: xAxis.convertToPixel(i), y: yAxis.convertToPixel(v) })
        }
      }
      if (pts.length === 1) {
        ctx.save()
        ctx.beginPath()
        ctx.arc(pts[0].x, pts[0].y, 2.5, 0, Math.PI * 2)
        ctx.fillStyle = ORACLE_LINE_COLOR
        ctx.fill()
        ctx.restore()
      } else if (pts.length >= 2 && (indicator.extendData as OracleIndicatorExtendData | undefined)?.mode === 'oracle_only') {
        const bottom = bounding.height
        let top = bottom
        for (const p of pts) if (p.y < top) top = p.y
        if (top < 0) top = 0
        if (top < bottom) {
          ctx.save()
          ctx.beginPath()
          ctx.moveTo(pts[0].x, bottom)
          for (const p of pts) ctx.lineTo(p.x, p.y)
          ctx.lineTo(pts[pts.length - 1].x, bottom)
          ctx.closePath()
          const grad = ctx.createLinearGradient(0, top, 0, bottom)
          grad.addColorStop(0, 'rgba(16, 185, 129, 0.14)')
          grad.addColorStop(1, 'rgba(16, 185, 129, 0)')
          ctx.fillStyle = grad
          ctx.fill()
          ctx.restore()
        }
      }
      return false
    },
  })
}
