import { registerOverlay, type OverlayCreate } from 'klinecharts'

export const dexPriceLineName = 'dexPriceLine'
export const dexPriceLineGroupId = 'dex_trading_lines'
export const MAX_CHART_ORDER_LINES = 20

export interface ChartPriceLine {
  id: string
  kind: 'entry' | 'liq' | 'order'
  price: number
  label: string
  priceText: string
  color: string
  dashed?: boolean
  orderId?: string
  cancelling?: boolean
}

export interface PriceLineOverlayDiff {
  removeIds: string[]
  create: ChartPriceLine[]
  update: ChartPriceLine[]
  nextSignatures: Map<string, string>
}

export function priceLineSignature(line: ChartPriceLine): string {
  return JSON.stringify([line.kind, line.price, line.label, line.priceText, line.color, !!line.dashed, line.orderId || '', !!line.cancelling])
}

export function selectVisiblePriceLines(lines: readonly ChartPriceLine[], referencePrice?: number, maxOrders = MAX_CHART_ORDER_LINES): ChartPriceLine[] {
  const valid = lines.filter(l => l.id && Number.isFinite(l.price) && l.price > 0)
  const nonOrders = valid.filter(l => l.kind !== 'order')
  const orders = valid.filter(l => l.kind === 'order')
  if (orders.length <= maxOrders) return [...nonOrders, ...orders]
  const ref = referencePrice && Number.isFinite(referencePrice) && referencePrice > 0 ? referencePrice : undefined
  const ranked = [...orders].sort((a, b) => {
    if (ref !== undefined) {
      const d = Math.abs(a.price - ref) - Math.abs(b.price - ref)
      if (d !== 0) return d
    }
    return a.id.localeCompare(b.id)
  })
  return [...nonOrders, ...ranked.slice(0, maxOrders)]
}

export function planPriceLineOverlayDiff(
  prevSignatures: ReadonlyMap<string, string>,
  nextLines: readonly ChartPriceLine[],
): PriceLineOverlayDiff {
  const nextSignatures = new Map<string, string>()
  const create: ChartPriceLine[] = []
  const update: ChartPriceLine[] = []
  for (const line of nextLines) {
    const sig = priceLineSignature(line)
    nextSignatures.set(line.id, sig)
    const prev = prevSignatures.get(line.id)
    if (prev === undefined) create.push(line)
    else if (prev !== sig) update.push(line)
  }
  const removeIds: string[] = []
  for (const id of prevSignatures.keys()) {
    if (!nextSignatures.has(id)) removeIds.push(id)
  }
  return { removeIds, create, update, nextSignatures }
}

const CANCEL_IGNORE_EVENTS = [
  'mouseDownEvent', 'touchStartEvent', 'mouseMoveEvent', 'touchMoveEvent',
  'mouseDoubleClickEvent', 'doubleTapEvent', 'mouseRightClickEvent',
]

export function toPriceLineOverlayCreate(
  line: ChartPriceLine,
  onCancel?: (orderId: string) => void,
): OverlayCreate {
  return {
    name: dexPriceLineName,
    id: line.id,
    groupId: dexPriceLineGroupId,
    lock: true,
    needDefaultPointFigure: false,
    needDefaultXAxisFigure: false,
    needDefaultYAxisFigure: false,
    points: [{ value: line.price }],
    extendData: line,
    onRightClick: () => true,
    onClick: (event: any) => {
      const data = event?.overlay?.extendData as ChartPriceLine | undefined
      if (event?.figureKey === 'cancel_btn' && data?.kind === 'order' && data.orderId && !data.cancelling) {
        onCancel?.(data.orderId)
        return true
      }
      return false
    },
  }
}

let registered = false

export function registerPriceLineOverlay() {
  if (registered) return
  registered = true
  registerOverlay({
    name: dexPriceLineName,
    totalStep: 2,
    needDefaultPointFigure: false,
    needDefaultXAxisFigure: false,
    needDefaultYAxisFigure: false,
    createPointFigures: ({ coordinates, bounding, overlay }) => {
      if (!coordinates.length) return []
      const data = overlay.extendData as ChartPriceLine | undefined
      if (!data) return []
      const y = coordinates[0].y
      if (y < -20 || y > bounding.height + 20) return []
      const color = data.color || '#38bdf8'
      const text = data.label || ''
      const pillW = Math.min(bounding.width * 0.55, Math.max(46, text.length * 7.2 + 14))
      const btnW = data.kind === 'order' && data.orderId ? 20 : 0
      const pillH = 18
      const pillX = Math.max(6, bounding.width - pillW - btnW - 10)
      const pillY = Math.max(2, Math.min(bounding.height - pillH - 2, y - pillH / 2))

      const figures: any[] = [
        {
          type: 'line',
          ignoreEvent: true,
          attrs: { coordinates: [{ x: 0, y }, { x: bounding.width, y }] },
          styles: {
            style: data.dashed ? 'dashed' : 'solid',
            dashedValue: [4, 4],
            color,
            size: 1,
          },
        },
        {
          type: 'rect',
          ignoreEvent: true,
          attrs: { x: pillX, y: pillY, width: pillW, height: pillH },
          styles: { style: 'fill', color: 'rgba(15, 23, 42, 0.9)', borderColor: color, borderSize: 1, borderRadius: 3 },
        },
        {
          type: 'text',
          ignoreEvent: true,
          attrs: { x: pillX + 6, y: pillY + pillH / 2, text, align: 'left', baseline: 'middle' },
          styles: { color, size: 11, weight: 600, backgroundColor: 'transparent', paddingLeft: 0, paddingRight: 0, paddingTop: 0, paddingBottom: 0 },
        },
      ]

      if (btnW > 0) {
        const bx = pillX + pillW + 2
        figures.push({
          key: 'cancel_btn',
          type: 'rect',
          ignoreEvent: CANCEL_IGNORE_EVENTS,
          attrs: { x: bx, y: pillY, width: btnW, height: pillH },
          styles: { style: 'fill', color: data.cancelling ? 'rgba(100,116,139,0.85)' : 'rgba(220,38,38,0.88)', borderRadius: 3 },
        })
        figures.push({
          key: 'cancel_btn',
          type: 'text',
          ignoreEvent: CANCEL_IGNORE_EVENTS,
          attrs: { x: bx + btnW / 2, y: pillY + pillH / 2, text: data.cancelling ? '…' : '✕', align: 'center', baseline: 'middle' },
          styles: { color: '#ffffff', size: 11, weight: 700, backgroundColor: 'transparent', paddingLeft: 0, paddingRight: 0, paddingTop: 0, paddingBottom: 0 },
        })
      }
      return figures
    },
    createYAxisFigures: ({ coordinates, bounding, overlay }) => {
      if (!coordinates.length) return []
      const data = overlay.extendData as ChartPriceLine | undefined
      if (!data?.priceText) return []
      const y = coordinates[0].y
      if (y < -12 || y > bounding.height + 12) return []
      return [{
        type: 'text',
        ignoreEvent: true,
        attrs: { x: 2, y, text: data.priceText, align: 'left', baseline: 'middle' },
        styles: {
          color: '#ffffff',
          backgroundColor: data.color || '#38bdf8',
          size: 11,
          weight: 600,
          borderRadius: 2,
          paddingLeft: 4,
          paddingRight: 4,
          paddingTop: 2,
          paddingBottom: 2,
        },
      }]
    },
  })
}
