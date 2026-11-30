import { describe, expect, it } from 'vitest'
import {
  createBlockTradeMerger, normalizeBlockSnapshot, planBlockChartUpdate,
  type BlockCandle, type BlockSnapshot, type BlockTrade,
} from './blockChartData'

function mergeBlockTrades(history: readonly BlockCandle[] | undefined, trades: readonly BlockTrade[], size: number) {
  return createBlockTradeMerger(history, size)(trades)
}

function candle(height: number, overrides: Partial<BlockSnapshot> = {}): BlockSnapshot {
  return {
    start_height: height, end_height: height, last_trade_height: height,
    open: '100000000', high: '100000000', low: '100000000', close: '100000000',
    volume: '100000000', trades: 1, ...overrides,
  }
}

function trade(height: number, id: string, price: string, amount = '100000000'): BlockTrade {
  return { height, id, price, amount }
}

describe('block-height chart candles', () => {
  it('keeps block height, sparse buckets, chain precision and original integer totals', () => {
    const raw = '90071992547409931234'
    const rows = normalizeBlockSnapshot([
      candle(201), candle(1, { close: raw, high: raw, volume: raw }), candle(0),
    ], 1, 18, 6)
    expect(rows.map(c => c.bar.timestamp)).toEqual([1, 201])
    expect(rows[0].volume).toBe(BigInt(raw))
    expect(rows[0].bar.volume).toBeCloseTo(90.07199254740993)
    expect(rows[0].bar.open).toBe(1e12)
    expect(normalizeBlockSnapshot([candle(1, { low: '1' })], 1, 6, 18)[0].bar.low).toBe(1e-20)
  })

  it('orders and deduplicates uncovered fills without changing the finalized snapshot', () => {
    const history = normalizeBlockSnapshot([candle(101, { end_height: 105, last_trade_height: 102 })], 5)
    const stream = [
      trade(109, 'd', '150000000'), trade(104, 'b', '80000000'), trade(102, 'covered', '1'),
      { ...trade(104, 'z', '90000000'), type: 'liquidation' }, trade(104, 'b', '80000000'),
    ]
    const rows = mergeBlockTrades(history, stream, 5)
    expect(rows.map(c => [c.startHeight, c.endHeight, c.lastTradeHeight])).toEqual([[101, 105, 104], [106, 110, 109]])
    expect(rows[0]).toMatchObject({
      open: 100000000n, high: 100000000n, low: 80000000n, close: 90000000n,
      trades: 3, liquidations: 1, volume: 300000000n,
    })
    expect(history[0]).toMatchObject({ lastTradeHeight: 102, volume: 100000000n })
    expect(planBlockChartUpdate(rows, mergeBlockTrades(history, stream, 5))).toBe('none')
    const refreshed = normalizeBlockSnapshot([candle(101, {
      end_height: 105, last_trade_height: 104, low: '80000000', close: '90000000',
      trades: 3, volume: '300000000', liquidations: 1,
    })], 5)
    expect(planBlockChartUpdate(rows, mergeBlockTrades(refreshed, stream, 5))).toBe('none')
  })

  it('handles an absent or pending baseline and skips fills without a known height', () => {
    const stream = [trade(0, 'no height', '1'), trade(25, 'valid', '100000000')]
    expect(mergeBlockTrades([], stream, 20)).toEqual([])
    const live = mergeBlockTrades(undefined, stream, 20)
    expect(live.map(c => [c.bar.timestamp, c.trades])).toEqual([[21, 1]])
    const restored = normalizeBlockSnapshot([candle(21, { end_height: 40, last_trade_height: 25 })], 20)
    expect(mergeBlockTrades(restored, stream, 20)).toBe(restored)
    expect(planBlockChartUpdate(live, restored)).toBe('none')
  })

  it('handles repeated starts and legacy bucket cursors', () => {
    const rows = normalizeBlockSnapshot([
      candle(201, { close: '4' }), candle(101), {
        startHeight: 201, open: '10', high: '20', low: '10', close: '20', volume: '2',
      },
    ], 100)
    expect(rows.map(c => c.startHeight)).toEqual([101, 201])
    expect(rows[1]).toMatchObject({ endHeight: 300, lastTradeHeight: 300, close: 20n })
    expect(mergeBlockTrades(rows, [trade(250, 'unknown cursor', '100')], 100)).toBe(rows)
  })

  it('advances a full rolling window without losing evicted volume or recounting repeated frames', () => {
    const history = normalizeBlockSnapshot([candle(1)], 1)
    const merge = createBlockTradeMerger(history, 1)
    let priceReads = 0
    const entries = Array.from({ length: 10_000 }, (_, i) => ({
      id: String(10_000 - i).padStart(6, '0'), height: 2, amount: '1',
      get price() { priceReads++; return '100000000' },
    }))
    const initial = merge(entries)
    expect(initial[1].volume).toBe(10_000n)
    priceReads = 0
    const newest = trade(2, '010001', '120000000', '2')
    const nextWindow = [newest, ...entries.slice(0, -1)]
    const advanced = merge(nextWindow)
    expect(priceReads).toBe(1)                                                        
    expect(advanced[1]).toMatchObject({ volume: 10_002n, trades: 10_001, close: 120000000n })
    expect(planBlockChartUpdate(initial, advanced)).toBe('tail')
    expect(merge(nextWindow.slice())).toBe(advanced)
    expect(merge([{ ...newest }, ...nextWindow.slice(1)])).toBe(advanced)
    const corrected = nextWindow.slice()
    corrected[corrected.length - 1] = { ...corrected[corrected.length - 1], amount: '4' }
                                                                        
    expect(merge(corrected)[1]).toMatchObject({ volume: 10_005n, trades: 10_001 })
    const backfill = [...corrected, entries[entries.length - 1]]
    expect(merge(backfill)[1]).toMatchObject({ volume: 10_005n, trades: 10_001 })
    const refreshed = createBlockTradeMerger(normalizeBlockSnapshot([candle(2, { volume: '999' })], 1), 1)
    expect(refreshed(nextWindow)[0].volume).toBe(999n)
    expect(createBlockTradeMerger(undefined, 1)([])).toEqual([])
  })

  it('rebuilds historical corrections, out-of-order fills and duplicated IDs', () => {
    const merge = createBlockTradeMerger(undefined, 1)
    const first = trade(10, 'a', '100000000')
    const second = trade(11, 'b', '110000000')
    const third = trade(12, 'c', '120000000')
    const original = merge([second, first])
    const corrected = merge([third, second, { ...first, amount: '3' }])
    expect(corrected[0].volume).toBe(3n)
    expect(planBlockChartUpdate(original, corrected)).toBe('replace')
    const outOfOrder = [trade(9, 'early', '210000000'), second, first, third]
    expect(merge(outOfOrder)).toEqual(mergeBlockTrades(undefined, outOfOrder, 1))
    const duplicate = [third, third, second, first]
    expect(merge(duplicate)).toEqual(mergeBlockTrades(undefined, duplicate, 1))
  })

  it.each([999, 1000, 1001, 5000])('uses at most one chart write for a %i-bar history', n => {
    const records = Array.from({ length: n }, (_, index) => candle(index + 1))
    const snapshot = normalizeBlockSnapshot(records, 1)
    expect(planBlockChartUpdate([], snapshot)).toBe('replace')
    const covered = {
      height: n, get price(): string { throw new Error('covered price read') }, amount: '1',
    }
    expect(mergeBlockTrades(snapshot, [covered], 1)).toBe(snapshot)
    const appended = mergeBlockTrades(snapshot, [covered, trade(n + 1, 'new', '150000000')], 1)
    expect(appended.slice(0, n).every((row, i) => row === snapshot[i])).toBe(true)
    expect(planBlockChartUpdate(snapshot, appended)).toBe('tail')
    expect(planBlockChartUpdate(snapshot, normalizeBlockSnapshot(records, 1))).toBe('none')
    expect(planBlockChartUpdate(appended, snapshot)).toBe('replace')
    expect(planBlockChartUpdate(snapshot, appended.slice(1))).toBe('replace')
    const correction = normalizeBlockSnapshot([candle(n, { close: '150000000', high: '150000000' })], 1)
    expect(planBlockChartUpdate(snapshot, [...snapshot.slice(0, -1), ...correction])).toBe('tail')
    expect(planBlockChartUpdate(snapshot, [...snapshot.slice(0, -1), ...correction, appended[n]])).toBe('replace')
    const batch = mergeBlockTrades(snapshot, [trade(n + 1, 'first', '10'), trade(n + 2, 'second', '20')], 1)
    expect(planBlockChartUpdate(snapshot, batch)).toBe('replace')
  })

  it('preserves earliest startTimeMs across snapshots and live observed_at trades', () => {
    const t1 = Date.UTC(2026, 10, 23, 8, 0, 0)
    const t2 = Date.UTC(2026, 10, 23, 8, 0, 5)
    const t3 = Date.UTC(2026, 10, 23, 8, 0, 30)
    const history = normalizeBlockSnapshot([
      candle(1, { end_height: 5, last_trade_height: 2, start_time_ms: t1 }),
    ], 5)
    expect(history[0].startTimeMs).toBe(t1)
    const merged = mergeBlockTrades(history, [
      { ...trade(7, 'b', '110000000'), observed_at: t3 },
      { ...trade(3, 'a', '105000000'), observed_at: t2 },
    ], 5)
    expect(merged[0].startTimeMs).toBe(t1)
    expect(merged[1].startTimeMs).toBe(t3)
    const untimed = normalizeBlockSnapshot([candle(6, { end_height: 10, last_trade_height: 6 })], 5)
    const timed = normalizeBlockSnapshot([candle(6, { end_height: 10, last_trade_height: 6, start_time_ms: t3 })], 5)
    expect(untimed[0].startTimeMs).toBeUndefined()
    expect(planBlockChartUpdate(untimed, timed)).toBe('tail')
  })
})
