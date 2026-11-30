// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Chart, Overlay, OverlayCreate, OverlayEvent, OverlayRemove, Point } from 'klinecharts'
import { BlockChartDrawings } from './blockChartDrawings'

                                                                       
                                                                        
vi.mock('klinecharts', () => vi.importActual('klinecharts/dist/index.esm.js'))

function mockChart() {
  const shapes = new Map<string, OverlayCreate>()
  const bars = [101, 106, 121]
  const createOverlay = vi.fn((shape: OverlayCreate, pane: string) => {
    expect(pane).toBe('candle_pane')
    shapes.set(shape.id!, shape)
    return shape.id
  })
  const removeOverlay = vi.fn((which: string | OverlayRemove) => {
    for (const [id, shape] of shapes) {
      if (id === which || (typeof which === 'object' && which.groupId === shape.groupId)) {
        shape.onRemoved?.({ overlay: shape as Overlay })
        shapes.delete(id)
      }
    }
  })
  const chart = {
    createOverlay, removeOverlay, getLocale: () => 'en-US',
    getDataList: () => bars.map(timestamp => ({ timestamp })),
  } as unknown as Chart
  return { chart, shapes, bars }
}

function event(shape: OverlayCreate, points: Array<Partial<Point>>, currentStep = -1): OverlayEvent {
  return { overlay: { ...shape, points, currentStep } as Overlay }
}

const anchors = [
  { timestamp: 101, value: 9, dataIndex: 0 },
  { timestamp: 121, value: 12, dataIndex: 2 },
]

const values = new Map<string, string>()
const storage = {
  getItem: vi.fn((key: string) => values.get(key) ?? null),
  setItem: vi.fn((key: string, value: string) => { values.set(key, value) }),
  removeItem: vi.fn((key: string) => { values.delete(key) }),
}
beforeEach(() => {
  values.clear()
  vi.clearAllMocks()
  vi.stubGlobal('localStorage', storage)
})
afterEach(() => vi.unstubAllGlobals())

describe('block-chart drawings', () => {
  it('saves completed/edit endpoints in block units and keeps market scopes independent', async () => {
    const spot = new BlockChartDrawings('spot:A_B:5')
    const { chart, shapes } = mockChart()
    spot.restore(chart)
    const made = vi.fn(() => false)
    spot.create(chart, { id: 'line', name: 'segment', onDrawEnd: made })
    const shape = shapes.get('line')!
    expect(shape.groupId).toBe('drawing_tools')
    shape.onPressedMoveEnd?.(event(shape, [anchors[0]], 2))
    await Promise.resolve()
    expect(storage.setItem).not.toHaveBeenCalled()
    shape.onDrawEnd?.(event(shape, anchors))
    expect(made).toHaveBeenCalledOnce()
    await Promise.resolve()
    expect([...values.values()][0]).not.toContain('dataIndex')
    shape.onPressedMoveEnd?.(event(shape, anchors))
    await Promise.resolve()
    expect(storage.setItem).toHaveBeenCalledTimes(1)
    const moved = [anchors[0], { timestamp: 106, value: 14, dataIndex: 1 }]
    shape.onPressedMoveEnd?.(event(shape, moved))
    await Promise.resolve()
    expect(storage.setItem).toHaveBeenCalledTimes(2)
    spot.detach(chart)
    shape.onPressedMoveEnd?.(event(shape, anchors))
    await Promise.resolve()
    expect(storage.setItem).toHaveBeenCalledTimes(2)
    const next = mockChart()
    new BlockChartDrawings('future:A_B:5').restore(next.chart)
    expect(next.shapes.size).toBe(0)
    new BlockChartDrawings('spot:A_B:5').restore(next.chart)
    expect(next.shapes.get('line')?.points).toEqual([{ timestamp: 101, value: 9 }, { timestamp: 106, value: 14 }])
    next.chart.removeOverlay('line')
    await Promise.resolve()
    expect(values.size).toBe(0)
  })

  it('keeps missing anchors suspended, handles window slides and clears hidden shapes', async () => {
    const first = mockChart()
    const own = new BlockChartDrawings('market')
    own.restore(first.chart)
    own.create(first.chart, { id: 'line', name: 'segment' })
    const shape = first.shapes.get('line')!
    shape.onDrawEnd?.(event(shape, anchors))
    await Promise.resolve()
    const second = mockChart()
    const again = new BlockChartDrawings('market')
    second.bars.splice(0, 1)
    again.restore(second.chart)
    expect(second.shapes.size).toBe(0)
    second.bars.unshift(101)
    again.restore(second.chart)
    again.restore(second.chart)
    expect(second.chart.createOverlay).toHaveBeenCalledTimes(1)
    second.bars.pop()
    again.restore(second.chart)
    expect(second.shapes.size).toBe(0)
    expect(values.size).toBe(1)
    again.clear(second.chart)
    await Promise.resolve()
    expect(values.size).toBe(0)
  })

  it('merges independent sessions and coalesces a group deletion', async () => {
    for (const id of ['a', 'b']) {
      const { chart, shapes } = mockChart()
      const session = new BlockChartDrawings('market')
      session.restore(chart)
      session.create(chart, { id, name: 'segment' })
      const shape = shapes.get(id)!
      shape.onDrawEnd?.(event(shape, anchors))
    }
    await Promise.resolve()
    const both = mockChart()
    new BlockChartDrawings('market').restore(both.chart)
    expect([...both.shapes.keys()].sort()).toEqual(['a', 'b'])
    storage.getItem.mockClear()
    both.chart.removeOverlay({ groupId: 'drawing_tools' })
    await Promise.resolve()
    expect(storage.getItem).toHaveBeenCalledTimes(1)
    expect(storage.removeItem).toHaveBeenCalledTimes(1)
  })

  it('keeps charts usable with bad storage, unsupported panes and out-of-window edits', async () => {
    const { chart, shapes } = mockChart()
    const own = new BlockChartDrawings('market')
    storage.getItem.mockReturnValueOnce('{')
    own.restore(chart)
    expect(own.create(chart, { name: 'segment' }, 'indicator_1')).toBeNull()
    own.create(chart, { id: 'line', name: 'segment' })
    const shape = shapes.get('line')!
    shape.onDrawEnd?.(event(shape, [anchors[0], { dataIndex: 90, value: 1 }]))
    await Promise.resolve()
    expect(storage.setItem).not.toHaveBeenCalled()
    storage.setItem.mockImplementationOnce(() => { throw new Error('storage denied') })
    shape.onDrawEnd?.(event(shape, anchors))
    await Promise.resolve()
    expect(shapes.get('line')).toBe(shape)
    expect(storage.setItem).toHaveBeenCalledTimes(1)
  })
})
