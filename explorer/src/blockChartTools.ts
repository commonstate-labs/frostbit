import { registerOverlay, registerXAxis, utils, type AxisTick, type Point } from 'klinecharts'
import { registerOracleLineIndicator } from './blockChartOracleLine'
import { registerPriceLineOverlay } from './blockChartPriceLines'

export const blockMeasureName = 'blockPriceMeasure'
export const blockTimeXAxisName = 'dex_block_time'

export function resolveLocalTimeZone(): string | undefined {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined }
  catch { return undefined }
}

export function localTimeZoneLabel(timeZone?: string, refMs = Date.now()): string {
  try {
    const part = new Intl.DateTimeFormat('en-US', {
      ...(timeZone ? { timeZone } : {}), timeZoneName: 'shortOffset',
    }).formatToParts(new Date(refMs)).find(p => p.type === 'timeZoneName')?.value
    if (part && /^GMT([+-]\d{1,2}(:\d{2})?)?$/.test(part)) return /^GMT([+-]0{1,2}(:00)?)?$/.test(part) ? 'UTC' : part.replace(/^GMT/, 'UTC')
  } catch {                      }
  const offsetMin = -new Date(refMs).getTimezoneOffset()
  if (offsetMin === 0) return 'UTC'
  const sign = offsetMin > 0 ? '+' : '-'
  const abs = Math.abs(offsetMin)
  const hh = Math.floor(abs / 60)
  const mm = abs % 60
  return mm ? `UTC${sign}${hh}:${String(mm).padStart(2, '0')}` : `UTC${sign}${hh}`
}

interface TimeParts { year: string; month: string; day: string; hour: string; minute: string; second: string }

function extractLocalParts(date: Date): TimeParts {
  const pad = (n: number) => String(n).padStart(2, '0')
  return {
    year: String(date.getFullYear()), month: pad(date.getMonth() + 1), day: pad(date.getDate()),
    hour: pad(date.getHours()), minute: pad(date.getMinutes()), second: pad(date.getSeconds()),
  }
}

export function createBlockTimeFormatter(timeZone?: string) {
  let formatter: Intl.DateTimeFormat | undefined
  try {
    formatter = new Intl.DateTimeFormat('en-GB', {
      ...(timeZone ? { timeZone } : {}),
      year: 'numeric', month: '2-digit', day: '2-digit',
      hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
    })
  } catch {                                     }
  const partsOf = (ms: number): TimeParts => {
    const d = new Date(ms)
    if (!formatter) return extractLocalParts(d)
    const out: Record<string, string> = {}
    for (const p of formatter.formatToParts(d)) if (p.type !== 'literal') out[p.type] = p.value
    return {
      year: out.year || '0000', month: out.month || '00', day: out.day || '00',
      hour: out.hour === '24' ? '00' : (out.hour || '00'), minute: out.minute || '00', second: out.second || '00',
    }
  }
  return (height: number, timeMs: number | undefined, kind: 'axis' | 'detail', nowMs?: number): string => {
    if (!timeMs || !Number.isSafeInteger(timeMs) || timeMs <= 0) return '#' + height
    const p = partsOf(timeMs)
    if (kind === 'detail') return `#${height} · ${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`
    const refYear = partsOf(nowMs ?? Date.now()).year
    const datePart = p.year !== refYear ? `${p.year.slice(-2)}-${p.month}-${p.day}` : `${p.month}-${p.day}`
    return `#${height} ${datePart} ${p.hour}:${p.minute}`
  }
}

export function filterXAxisTicks(
  ticks: readonly AxisTick[], width: number, measure: (text: string) => number, minGap = 14,
): AxisTick[] {
  if (!ticks.length || width <= 0) return []
  const kept: AxisTick[] = []
  let lastRight = -Infinity
  for (const tick of ticks) {
    const half = measure(tick.text) / 2
    const left = tick.coord - half
    const right = tick.coord + half
    if (left < 2 || right > width - 2 || left < lastRight + minGap) continue
    kept.push(tick)
    lastRight = right
  }
  if (kept.length) return kept
  const center = width / 2
  let best = ticks[0]
  let bestDist = Math.abs(best.coord - center)
  for (let i = 1; i < ticks.length; i++) {
    const dist = Math.abs(ticks[i].coord - center)
    if (dist < bestDist) { best = ticks[i]; bestDist = dist }
  }
  return [best]
}

function signed(value: number, precision: number): string {
  const magnitude = Math.abs(value).toFixed(precision)
  return Number(magnitude) === 0 ? '0' : (value > 0 ? '+' : '−') + magnitude
}

export function measureLabels(start: Partial<Point>, end: Partial<Point>, precision: number, zh: boolean): string[] {
  const from = start.value
  const to = end.value
  if (from == null || to == null || !Number.isFinite(from) || !Number.isFinite(to)) return []
  const change = to - from
  const price = signed(change, precision).replace(/(\.\d*?[1-9])0+$|\.0+$/, '$1')
  const relative = from === 0 ? '—' : signed(100 * change / from, 2) + '%'
  const labels = [`Δ ${price}  (${relative})`]
                                                                          
                                                                           
  if (start.timestamp != null && end.timestamp != null && Number.isSafeInteger(start.timestamp) && Number.isSafeInteger(end.timestamp)) {
    const distance = Math.abs(end.timestamp - start.timestamp)
    labels.push(zh ? `${distance} 块` : `${distance} ${distance === 1 ? 'block' : 'blocks'}`)
  }
  return labels
}

let registered = false

export function registerBlockChartTools() {
  if (registered) return
  registered = true
  registerOracleLineIndicator()
  registerPriceLineOverlay()
  registerXAxis({
    name: blockTimeXAxisName,
    createTicks: ({ defaultTicks, bounding }) =>
      filterXAxisTicks(defaultTicks, bounding.width, text => utils.calcTextWidth(text, 12)),
  })
  registerOverlay({
    name: blockMeasureName,
    totalStep: 3,
    needDefaultPointFigure: true,
    needDefaultXAxisFigure: true,
    needDefaultYAxisFigure: true,
    createPointFigures({ coordinates, overlay, precision, bounding }) {
      if (coordinates.length < 2 || overlay.points.length < 2) return []
      const [start, end] = coordinates
      const [first, last] = overlay.points
      const labels = measureLabels(first, last, precision.price, overlay.extendData?.locale === 'zh')
      const x = Math.max(4, Math.min(bounding.width - 4, end.x))
      const y = Math.max(4, Math.min(bounding.height - 44, end.y + 8))
      return [
        {
          type: 'line',
          attrs: { coordinates: [start, end] },
          styles: { color: '#38bdf8', size: 2 },
        },
        {
          type: 'text',
          attrs: labels.map((text, index) => ({
            text, x, y: y + index * 20, align: x < bounding.width / 2 ? 'left' : 'right', baseline: 'top',
          })),
          styles: {
            color: '#e0f2fe', backgroundColor: '#12324a', size: 12, weight: 600, borderRadius: 3,
            paddingLeft: 5, paddingRight: 5, paddingTop: 2, paddingBottom: 2,
          },
        },
      ]
    },
  })
}
