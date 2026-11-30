export type LimitOrderSide = 'BUY' | 'SELL'
export type PriceReferenceSource = 'mark' | 'bestAsk' | 'bestBid' | 'lastTrade' | 'spot'
export type LimitPriceDeviationLevel = 'none' | 'warn' | 'confirm'

export interface PriceReference {
  priceRaw: bigint
  source: PriceReferenceSource
}

export interface LimitPriceDeviationResult {
  level: LimitPriceDeviationLevel
  direction: 'above' | 'below' | null
  reference: PriceReference | null
  deviationTenths: bigint
  deviationText: string
}

export interface TradePriceLike {
  price?: unknown
  height?: unknown
}

export interface KLinePriceLike {
  close?: unknown
  last_trade_height?: unknown
  lastTradeHeight?: unknown
  start_height?: unknown
  startHeight?: unknown
}

export interface SpotReferenceInput {
  side: LimitOrderSide
  bestBidRaw?: unknown
  bestAskRaw?: unknown
  lastTradeRaw?: unknown
}

export interface FutureReferenceInput extends SpotReferenceInput {
  markPriceRaw?: unknown
  futurePriceRaw?: unknown
  spotPriceRaw?: unknown
}

export interface LimitPriceGuardOptions {
  warnBps?: bigint
  confirmBps?: bigint
}

export const BPS_DENOMINATOR = 10_000n
export const LIMIT_PRICE_WARN_BPS = 500n
export const LIMIT_PRICE_CONFIRM_BPS = 1500n
export const TIGHT_SPREAD_MAX_BPS = 1000n
const MAX_DISPLAY_TENTHS = 99_990n

const NONE_RESULT: LimitPriceDeviationResult = {
  level: 'none',
  direction: null,
  reference: null,
  deviationTenths: 0n,
  deviationText: '',
}

export function parsePositiveRawPrice(value: unknown): bigint {
  if (typeof value === 'bigint') return value > 0n ? value : 0n
  if (typeof value === 'number') return Number.isSafeInteger(value) && value > 0 ? BigInt(value) : 0n
  if (typeof value !== 'string') return 0n
  const text = value.trim()
  if (!/^\d+$/.test(text)) return 0n
  const parsed = BigInt(text)
  return parsed > 0n ? parsed : 0n
}

function parsePositiveHeight(value: unknown): number {
  const n = Number(value)
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0
}

                                                                                                      
export function latestTradePriceRaw(
  trades?: readonly TradePriceLike[] | null,
  klineBuckets?: Record<string, readonly KLinePriceLike[] | undefined> | null,
): bigint {
  const head = trades?.[0]
  const tradePrice = parsePositiveRawPrice(head?.price)
  const tradeHeight = parsePositiveHeight(head?.height)

  let klinePrice = 0n
  let klineHeight = -1
  for (const candles of Object.values(klineBuckets || {})) {
    if (!Array.isArray(candles) || candles.length === 0) continue
    const endpoints = candles.length === 1 ? [candles[0]] : [candles[0], candles[candles.length - 1]]
    for (const candle of endpoints) {
      const close = parsePositiveRawPrice(candle?.close)
      if (close <= 0n) continue
      const height = parsePositiveHeight(
        candle?.last_trade_height ?? candle?.lastTradeHeight ?? candle?.start_height ?? candle?.startHeight,
      )
      if (height >= klineHeight) {
        klineHeight = height
        klinePrice = close
      }
    }
  }

  if (tradePrice > 0n && (klinePrice <= 0n || tradeHeight === 0 || tradeHeight >= klineHeight)) {
    return tradePrice
  }
  return klinePrice
}

function isTightTwoSidedBook(bestBid: bigint, bestAsk: bigint): boolean {
  return bestBid > 0n
    && bestAsk > 0n
    && bestBid <= bestAsk
    && (bestAsk - bestBid) * BPS_DENOMINATOR <= bestAsk * TIGHT_SPREAD_MAX_BPS
}

function fallbackBookReference(side: LimitOrderSide, bestBid: bigint, bestAsk: bigint): PriceReference | null {
  if (side === 'BUY') {
    if (bestAsk > 0n) return { priceRaw: bestAsk, source: 'bestAsk' }
    if (bestBid > 0n) return { priceRaw: bestBid, source: 'bestBid' }
    return null
  }
  if (bestBid > 0n) return { priceRaw: bestBid, source: 'bestBid' }
  if (bestAsk > 0n) return { priceRaw: bestAsk, source: 'bestAsk' }
  return null
}

export function resolveSpotReferencePrice(input: SpotReferenceInput): PriceReference | null {
  const bid = parsePositiveRawPrice(input.bestBidRaw)
  const ask = parsePositiveRawPrice(input.bestAskRaw)
  if (isTightTwoSidedBook(bid, ask)) {
    return input.side === 'BUY' ? { priceRaw: ask, source: 'bestAsk' } : { priceRaw: bid, source: 'bestBid' }
  }
  const lastTrade = parsePositiveRawPrice(input.lastTradeRaw)
  if (lastTrade > 0n) return { priceRaw: lastTrade, source: 'lastTrade' }
  return fallbackBookReference(input.side, bid, ask)
}

export function resolveFutureReferencePrice(input: FutureReferenceInput): PriceReference | null {
  const mark = parsePositiveRawPrice(input.markPriceRaw)
  if (mark > 0n) return { priceRaw: mark, source: 'mark' }

  const bid = parsePositiveRawPrice(input.bestBidRaw)
  const ask = parsePositiveRawPrice(input.bestAskRaw)
  if (isTightTwoSidedBook(bid, ask)) {
    return input.side === 'BUY' ? { priceRaw: ask, source: 'bestAsk' } : { priceRaw: bid, source: 'bestBid' }
  }
  const lastTrade = parsePositiveRawPrice(input.futurePriceRaw) || parsePositiveRawPrice(input.lastTradeRaw)
  if (lastTrade > 0n) return { priceRaw: lastTrade, source: 'lastTrade' }

  const spot = parsePositiveRawPrice(input.spotPriceRaw)
  if (spot > 0n) return { priceRaw: spot, source: 'spot' }
  return fallbackBookReference(input.side, bid, ask)
}

export function formatDeviationPercent(tenths: bigint): string {
  if (tenths <= 0n) return '0.0%'
  if (tenths > MAX_DISPLAY_TENTHS) return '>9,999%'
  const whole = tenths / 10n
  const frac = tenths % 10n
  const wholeText = whole >= 1000n ? whole.toString().replace(/\B(?=(\d{3})+(?!\d))/g, ',') : whole.toString()
  return `${wholeText}.${frac.toString()}%`
}

export function evaluateLimitPriceDeviation(
  side: LimitOrderSide,
  orderPriceRaw: bigint,
  reference: PriceReference | null,
  options?: LimitPriceGuardOptions,
): LimitPriceDeviationResult {
  if (orderPriceRaw <= 0n || !reference || reference.priceRaw <= 0n) return NONE_RESULT
  const ref = reference.priceRaw
  const isUnfavorable = side === 'BUY' ? orderPriceRaw > ref : orderPriceRaw < ref
  if (!isUnfavorable) return NONE_RESULT

  const diff = side === 'BUY' ? orderPriceRaw - ref : ref - orderPriceRaw
  const warnBps = options?.warnBps ?? LIMIT_PRICE_WARN_BPS
  const confirmBps = options?.confirmBps ?? LIMIT_PRICE_CONFIRM_BPS
  const scaledDiff = diff * BPS_DENOMINATOR

  let level: LimitPriceDeviationLevel = 'none'
  if (scaledDiff >= ref * confirmBps) level = 'confirm'
  else if (scaledDiff >= ref * warnBps) level = 'warn'
  if (level === 'none') return NONE_RESULT

  const deviationTenths = (diff * 1000n) / ref
  return {
    level,
    direction: side === 'BUY' ? 'above' : 'below',
    reference,
    deviationTenths,
    deviationText: formatDeviationPercent(deviationTenths),
  }
}
