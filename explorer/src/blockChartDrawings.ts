import { getOverlayClass, getSupportedOverlays, type Chart, type KLineData, type Overlay, type OverlayCreate } from 'klinecharts'

const groupId = 'drawing_tools'
const pricePane = 'candle_pane'

interface Anchor {
  timestamp: number
  value: number
}

interface Drawing {
  id: string
  name: string
  points: Anchor[]
}

function isAnchor(point: unknown): point is Anchor {
  if (!point || typeof point !== 'object') return false
  const { timestamp, value } = point as Partial<Anchor>
  return typeof timestamp === 'number' && Number.isSafeInteger(timestamp) && timestamp > 0 && Number.isFinite(value)
}

function readDrawings(key: string): Map<string, Drawing> {
  const drawings = new Map<string, Drawing>()
  const items: unknown = JSON.parse(localStorage.getItem(key) || '[]')
  if (!Array.isArray(items)) return drawings
  for (const item of items) {
    if (typeof item?.id === 'string' && typeof item.name === 'string'
      && Array.isArray(item.points) && item.points.length && item.points.every(isAnchor)) {
      drawings.set(item.id, item)
    }
  }
  return drawings
}

function chartHasHeight(bars: readonly KLineData[], height: number): boolean {
  let lo = 0
  let hi = bars.length - 1
  while (lo <= hi) {
    const mid = Math.floor((lo + hi) / 2)
    const actual = bars[mid].timestamp
    if (actual === height) return true
    if (actual < height) lo = mid + 1
    else hi = mid - 1
  }
  return false
}

function drawingId() {
  const bytes = crypto.getRandomValues(new Uint32Array(4))
  return 'drawing-' + Array.from(bytes, n => n.toString(16).padStart(8, '0')).join('')
}

                                                                                                   
export class BlockChartDrawings {
  private readonly key: string
  private chart: Chart | null = null
  private drawings = new Map<string, Drawing>()
  private loaded = false
  private restoring = false
  private clearPending = false
  private flushQueued = false
  private readonly visible = new Set<string>()
  private readonly changed = new Map<string, Drawing | null>()

  constructor(scope: string) {
    this.key = 'dex.kline.drawings.v1.' + scope
  }

  create(chart: Chart, overlay: OverlayCreate, paneId = pricePane) {
    if (paneId !== pricePane) return null
    this.chart = chart
    const id = overlay.id ?? drawingId()
    const active = () => this.chart === chart && !this.restoring
    return chart.createOverlay({
      ...overlay, id, groupId,
      onDrawEnd: event => {
        if (active()) this.save(event.overlay)
        return overlay.onDrawEnd?.(event) ?? false
      },
      onPressedMoveEnd: event => {
        if (active() && event.overlay.currentStep === -1) this.save(event.overlay)
        return overlay.onPressedMoveEnd?.(event) ?? false
      },
      onRemoved: event => {
        if (active()) {
          this.visible.delete(id)
          if (this.drawings.delete(id)) this.queueChange(id, null)
        }
        return overlay.onRemoved?.(event) ?? false
      },
    }, paneId)
  }

  restore(chart: Chart) {
    this.chart = chart
    if (!this.loaded) {
      try { this.drawings = readDrawings(this.key) } catch {                                             }
      this.loaded = true
    }
    if (!this.drawings.size) return
    const bars = chart.getDataList()
    const supported = new Set(getSupportedOverlays())
    this.restoring = true
    try {
      for (const drawing of this.drawings.values()) {
        if (!drawing.points.every(p => chartHasHeight(bars, p.timestamp))) {
                                                                               
                                                                           
          if (this.visible.delete(drawing.id)) chart.removeOverlay(drawing.id)
          continue
        }
        if (this.visible.has(drawing.id) || !supported.has(drawing.name)) continue
        const template = getOverlayClass(drawing.name)
        if (!template || drawing.points.length !== new template().totalStep - 1) continue
        const created = this.create(chart, {
          id: drawing.id, name: drawing.name, points: drawing.points.map(({ timestamp, value }) => ({ timestamp, value })),
          extendData: { locale: chart.getLocale().startsWith('zh') ? 'zh' : 'en' },
        })
        if (created) this.visible.add(drawing.id)
      }
    } finally {
      this.restoring = false
    }
  }

  detach(chart: Chart) {
    this.chart = null
    chart.removeOverlay({ groupId })
    this.visible.clear()
  }

  clear(chart: Chart) {
    this.restoring = true
    try { chart.removeOverlay({ groupId }) } finally { this.restoring = false }
    this.visible.clear()
    this.drawings.clear()
    this.changed.clear()
    this.clearPending = true
    this.scheduleFlush()
  }

  private save(overlay: Overlay) {
    const { id, name, points } = overlay
    if (!points.length || !points.every(isAnchor)) {
                                                                         
                                                                             
      if (this.drawings.delete(id)) this.queueChange(id, null)
      return
    }
    this.visible.add(id)
    const old = this.drawings.get(id)
    if (old?.points.length === points.length && points.every((p, i) =>
      p.timestamp === old.points[i].timestamp && p.value === old.points[i].value)) return
    const drawing = { id, name, points: points.map(({ timestamp, value }) => ({ timestamp, value })) }
    this.drawings.set(id, drawing)
    this.queueChange(id, drawing)
  }

  private queueChange(id: string, drawing: Drawing | null) {
    this.changed.set(id, drawing)
    this.scheduleFlush()
  }

  private scheduleFlush() {
    if (this.flushQueued) return
    this.flushQueued = true
    queueMicrotask(() => this.flush())
  }

  private flush() {
    try {
      let latest: Map<string, Drawing>
      try { latest = this.clearPending ? new Map() : readDrawings(this.key) } catch { latest = new Map() }
                                                                              
                                                                            
      for (const [id, value] of this.changed) {
        if (value) latest.set(id, value)
        else latest.delete(id)
      }
      if (latest.size) localStorage.setItem(this.key, JSON.stringify([...latest.values()]))
      else localStorage.removeItem(this.key)
    } catch {                                                                        }
    this.changed.clear()
    this.clearPending = false
    this.flushQueued = false
  }
}
