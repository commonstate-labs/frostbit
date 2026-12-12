import type { KLineData } from 'klinecharts'
import { DEFAULT_FUTURE_LIVE_TRADE_LIMIT } from './futuresUi'
import { getDecimals, getKnownDecimals, PRICE_SCALE_DECIMALS } from './utils'

export interface BlockTrade {
  id?: string
  time?: string
  observed_at?: number
  height?: number
  price: string
  amount: string
  side?: string
  type?: string
}

export interface BlockSnapshot {
  start_height?: number
  end_height?: number
  last_trade_height?: number
  start_time_ms?: number
  startHeight?: number
  endHeight?: number
  lastTradeHeight?: number
  startTimeMs?: number
  open: string
  high: string
  low: string
  close: string
  volume: string
  trades?: number
  liquidations?: number
}

interface RawCandle {
  startHeight: number
  endHeight: number
  lastTradeHeight: number
  startTimeMs?: number
  open: bigint
  high: bigint
  low: bigint
  close: bigint
  volume: bigint
  trades: number
  liquidations: number
}

export interface BlockCandle extends RawCandle {
  bar: KLineData
}

type Token = string | number | undefined

function positiveRaw(value: string): bigint | null {
  if (typeof value !== 'string' || !/^\d+$/.test(value.trim())) return null
  const raw = BigInt(value)
  return raw > 0n ? raw : null
}

function positiveInteger(value: unknown): number {
  const n = Number(value)
  return Number.isSafeInteger(n) && n > 0 ? n : 0
}

function chartScales(base: Token, quote: Token) {
  const baseDecimals = getDecimals(base)
  const quoteDecimals = getDecimals(quote)
  const knownPair = (typeof base !== 'string' || getKnownDecimals(base) !== undefined)
    && (typeof quote !== 'string' || getKnownDecimals(quote) !== undefined)
                                                                              
                                                                            
                                                                            
  const priceDecimals = PRICE_SCALE_DECIMALS + (knownPair ? quoteDecimals - baseDecimals : 0)
  return { price: `e${-priceDecimals}`, volume: `e${-baseDecimals}` }
}

export function rawPriceToChartNumber(raw: string | bigint | undefined | null, base: Token, quote: Token): number {
  const s = typeof raw === 'bigint' ? raw.toString() : String(raw ?? '').trim()
  if (!/^\d+$/.test(s) || s === '0') return 0
  const n = Number(`${s}${chartScales(base, quote).price}`)
  return Number.isFinite(n) && n > 0 ? n : 0
}

function withBar(candle: RawCandle, scales: ReturnType<typeof chartScales>): BlockCandle {
  return {
    ...candle,
    bar: {
      timestamp: candle.startHeight,
      open: Number(`${candle.open}${scales.price}`),
      high: Number(`${candle.high}${scales.price}`),
      low: Number(`${candle.low}${scales.price}`),
      close: Number(`${candle.close}${scales.price}`),
      volume: Number(`${candle.volume}${scales.volume}`),
    },
  }
}

                                                                                         
export function normalizeBlockSnapshot(
  items: readonly BlockSnapshot[], size: number, base?: Token, quote?: Token,
): BlockCandle[] {
  const byStart = new Map<number, BlockCandle>()
  const scales = chartScales(base, quote)
  for (const item of items) {
    const startHeight = positiveInteger(item.start_height ?? item.startHeight)
    const endHeight = positiveInteger(item.end_height ?? item.endHeight) || startHeight + size - 1
    const lastTradeHeight = positiveInteger(item.last_trade_height ?? item.lastTradeHeight) || endHeight
    const startTimeMs = positiveInteger(item.start_time_ms ?? item.startTimeMs)
    if (!startHeight || lastTradeHeight < startHeight || lastTradeHeight > endHeight) continue
    const open = positiveRaw(item.open)
    const high = positiveRaw(item.high)
    const low = positiveRaw(item.low)
    const close = positiveRaw(item.close)
    const volume = positiveRaw(item.volume)
    if (!open || !high || !low || !close || !volume) continue
    byStart.set(startHeight, withBar({
      startHeight, endHeight, lastTradeHeight, ...(startTimeMs ? { startTimeMs } : {}), open, high, low, close, volume,
      trades: positiveInteger(item.trades),
      liquidations: positiveInteger(item.liquidations),
    }, scales))
  }
  return Array.from(byStart.values()).sort((a, b) => a.startHeight - b.startHeight)
}

function compareText(a = '', b = ''): number {
  return a < b ? -1 : a > b ? 1 : 0
}

interface PendingTrade {
  height: number
  price: bigint
  amount: bigint
  trade: BlockTrade
}

function compareTrades(a: PendingTrade, b: PendingTrade): number {
  return a.height - b.height || compareText(a.trade.time, b.trade.time) || compareText(a.trade.id, b.trade.id)
}

function applyTrades(history: readonly BlockCandle[], trades: readonly BlockTrade[], size: number,
  scales: ReturnType<typeof chartScales>, covered: number): readonly BlockCandle[] {
  const last = history[history.length - 1]
  const ids = new Set<string>()
  const pending: PendingTrade[] = []
  let newestFirst = true
  for (const trade of trades) {
    const height = positiveInteger(trade.height)
    if (height <= covered || (trade.id && ids.has(trade.id))) continue
    const price = positiveRaw(trade.price)
    const amount = positiveRaw(trade.amount)
    if (!price || !amount) continue
    if (trade.id) ids.add(trade.id)
    const fill = { height, price, amount, trade }
    const prior = pending[pending.length - 1]
    if (newestFirst && prior && compareTrades(prior, fill) <= 0) newestFirst = false
    pending.push(fill)
  }
  if (pending.length === 0) return history
  if (newestFirst) pending.reverse()
  else pending.sort(compareTrades)

  const result = history.slice()
  let current: RawCandle | undefined
  for (const { height, price, amount, trade } of pending) {
    const startHeight = height - ((height - 1) % size)
    const observedAt = positiveInteger(trade.observed_at)
    if (current?.startHeight !== startHeight) {
      if (current) result.push(withBar(current, scales))
      if (last?.startHeight === startHeight) {
        current = { ...last }
        result.pop()
      } else {
        current = {
          startHeight, endHeight: startHeight + size - 1, lastTradeHeight: height,
          ...(observedAt ? { startTimeMs: observedAt } : {}),
          open: price, high: price, low: price, close: price,
          volume: 0n, trades: 0, liquidations: 0,
        }
      }
    }
    if (!current.startTimeMs && observedAt) current.startTimeMs = observedAt
    if (price > current.high) current.high = price
    if (price < current.low) current.low = price
    current.close = price
    current.volume += amount
    current.lastTradeHeight = height
    current.trades++
    if (trade.type === 'liquidation') current.liquidations++
  }
  if (current) result.push(withBar(current, scales))
  return result
}

function tradeOrder(a: BlockTrade, b: BlockTrade): number {
  return Number(a.height) - Number(b.height) || compareText(a.time, b.time) || compareText(a.id, b.id)
}

function sameTrade(a: BlockTrade, b: BlockTrade): boolean {
  return a === b || (a.id === b.id && a.height === b.height && a.time === b.time && a.observed_at === b.observed_at
    && a.price === b.price && a.amount === b.amount && a.type === b.type)
}

                                                                              
                                                                                
function appendedCount(previous: readonly BlockTrade[], next: readonly BlockTrade[]): number {
  if (!previous.length || !next.length) return -1
  const addedIds = new Set<string>()
  let added = 0
  while (added < next.length && next[added].id !== previous[0].id) {
    const { id, height } = next[added]
    if (!id || !positiveInteger(height) || addedIds.has(id) || (added && tradeOrder(next[added - 1], next[added]) <= 0)) return -1
    addedIds.add(id)
    added++
  }
  const overlap = next.length - added
  if (!overlap || overlap > previous.length || (added && tradeOrder(next[added - 1], previous[0]) <= 0)) return -1
  for (let i = 0; i < previous.length; i++) {
    if ((i < overlap && !sameTrade(previous[i], next[added + i])) || addedIds.has(previous[i].id!)) return -1
  }
  return added
}

function isOrderedWindow(trades: readonly BlockTrade[]): boolean {
  const ids = new Set<string>()
  return trades.every((trade, i) => {
    if (!trade.id || !positiveInteger(trade.height) || ids.has(trade.id)) return false
    ids.add(trade.id)
    return !i || tradeOrder(trades[i - 1], trade) > 0
  })
}

                                                                                       
export function createBlockTradeMerger(snapshot: readonly BlockCandle[] | undefined, size: number, base?: Token, quote?: Token) {
  const history = snapshot ?? []
  const covered = history[history.length - 1]?.lastTradeHeight ?? 0
  const scales = chartScales(base, quote)
  const maxBars = history.length + DEFAULT_FUTURE_LIVE_TRADE_LIMIT
  const bounded = (bars: readonly BlockCandle[]) => bars.length > maxBars ? bars.slice(-maxBars) : bars
  let previous: readonly BlockTrade[] = []
  let rows: readonly BlockCandle[] = history
                                                                          
                                                                        
  let beforeWindow = history
  let lastEvicted: BlockTrade | undefined
  let ordered = false
  return (trades: readonly BlockTrade[]): readonly BlockCandle[] => {
    if (snapshot?.length === 0 || previous === trades) return rows
    const added = ordered ? appendedCount(previous, trades) : -1
    if (added < 0) {
      const boundary = lastEvicted
                                                                         
                                                                        
      if (boundary && (!trades.length || trades.some(t => !t.id || t.id === boundary.id
        || !positiveInteger(t.height) || tradeOrder(t, boundary) <= 0))) {
        beforeWindow = history
        lastEvicted = undefined
      }
      rows = bounded(applyTrades(beforeWindow, trades, size, scales, covered))
      ordered = isOrderedWindow(trades)
    } else {
      const retained = trades.length - added
      const boundary = previous[retained]
      if (boundary && positiveInteger(boundary.height) > covered) {
        beforeWindow = bounded(applyTrades(beforeWindow, previous.slice(retained), size, scales, covered))
        lastEvicted = boundary
      }
      if (added) rows = bounded(applyTrades(rows, trades.slice(0, added), size, scales, covered))
    }
    previous = trades
    return rows
  }
}

function sameChartBar(a: BlockCandle, b: BlockCandle): boolean {
  return a === b || (a.bar.timestamp === b.bar.timestamp && a.startTimeMs === b.startTimeMs && a.bar.open === b.bar.open
    && a.bar.high === b.bar.high && a.bar.low === b.bar.low && a.bar.close === b.bar.close
    && a.bar.volume === b.bar.volume)
}

                                                                                               
export function planBlockChartUpdate(
  previous: readonly BlockCandle[], next: readonly BlockCandle[],
): 'none' | 'tail' | 'replace' {
  if (previous === next || (!previous.length && !next.length)) return 'none'
  if (!previous.length || next.length < previous.length || next.length > previous.length + 1) return 'replace'
  const prefix = next.length === previous.length ? previous.length - 1 : previous.length
  for (let i = 0; i < prefix; i++) {
    if (!sameChartBar(previous[i], next[i])) return 'replace'
  }
  if (next.length > previous.length) return 'tail'
  const oldLast = previous[prefix]
  const newLast = next[prefix]
  if (oldLast.startHeight !== newLast.startHeight) return 'replace'
  return sameChartBar(oldLast, newLast) ? 'none' : 'tail'
}
