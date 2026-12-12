import { describe, expect, it, vi } from 'vitest'
import { planPriceLineOverlayDiff, selectVisiblePriceLines, toPriceLineOverlayCreate, type ChartPriceLine } from './blockChartPriceLines'

describe('blockChartPriceLines', () => {
  it('computes minimal diff and produces zero operations when lines are unchanged', () => {
    const l1: ChartPriceLine = { id: 'pos-entry-LONG', kind: 'entry', price: 100, label: 'Long', priceText: '100', color: '#22c55e' }
    const l2: ChartPriceLine = { id: 'order-1', kind: 'order', price: 95, label: 'Buy 10', priceText: '95', color: '#10b981', orderId: 'o1' }
    const d1 = planPriceLineOverlayDiff(new Map(), [l1, l2])
    expect(d1.create).toHaveLength(2)
    expect(d1.update).toHaveLength(0)
    expect(d1.removeIds).toHaveLength(0)

    const d2 = planPriceLineOverlayDiff(d1.nextSignatures, [l1, l2])
    expect(d2.create).toHaveLength(0)
    expect(d2.update).toHaveLength(0)
    expect(d2.removeIds).toHaveLength(0)

    const d3 = planPriceLineOverlayDiff(d2.nextSignatures, [{ ...l1, price: 101 }])
    expect(d3.create).toHaveLength(0)
    expect(d3.update.map(x => x.id)).toEqual(['pos-entry-LONG'])
    expect(d3.removeIds).toEqual(['order-1'])
  })

  it('caps order lines to 20 closest to reference price while retaining all position lines', () => {
    const pos: ChartPriceLine = { id: 'pos-liq-LONG', kind: 'liq', price: 50, label: 'Liq', priceText: '50', color: '#ef4444' }
    const orders: ChartPriceLine[] = Array.from({ length: 25 }, (_, i) => ({
      id: `order-${i}`, kind: 'order', price: 80 + i * 2, label: `O${i}`, priceText: `${80 + i * 2}`, color: '#10b981', orderId: `o-${i}`,
    }))
    const visible = selectVisiblePriceLines([pos, ...orders], 100, 20)
    expect(visible.filter(x => x.kind !== 'order')).toHaveLength(1)
    const keptOrders = visible.filter(x => x.kind === 'order')
    expect(keptOrders).toHaveLength(20)
    expect(keptOrders.some(x => x.price === 100)).toBe(true)
    expect(keptOrders.some(x => x.price === 128)).toBe(false)
  })

  it('triggers cancel callback only when cancel_btn is clicked on non-cancelling order line', () => {
    const onCancel = vi.fn()
    const line: ChartPriceLine = { id: 'order-1', kind: 'order', price: 95, label: 'Buy', priceText: '95', color: '#10b981', orderId: 'ord-abc' }
    const cfg = toPriceLineOverlayCreate(line, onCancel)
    expect(cfg.onClick?.({ figureKey: 'line', overlay: { extendData: line } } as any)).toBe(false)
    expect(onCancel).not.toHaveBeenCalled()
    expect(cfg.onClick?.({ figureKey: 'cancel_btn', overlay: { extendData: line } } as any)).toBe(true)
    expect(onCancel).toHaveBeenCalledWith('ord-abc')

    onCancel.mockClear()
    const busy = { ...line, cancelling: true }
    expect(cfg.onClick?.({ figureKey: 'cancel_btn', overlay: { extendData: busy } } as any)).toBe(false)
    expect(onCancel).not.toHaveBeenCalled()
  })
})
