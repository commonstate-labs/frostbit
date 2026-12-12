export const PRICE_SCALE = 100_000_000n
export const FEE_BPS_DENOM = 10_000n
export const SPOT_TAKER_FEE_BPS = 5n
export const SPOT_MAKER_REBATE_NUM = 4n
export const SPOT_MAKER_REBATE_DEN = 5n
export const FUTURE_TAKER_FEE_BPS = 5n
export const FUTURE_MAKER_REBATE_NUM = 3n
export const FUTURE_MAKER_REBATE_DEN = 5n

export type FeePreviewRole = 'maker' | 'taker_crossing' | 'taker_market'

export interface TradingFeePreview {
  market: 'spot' | 'future'
  role: FeePreviewRole
  rateBps: number
  isRebate: boolean
  amountRaw: bigint | null
  assetToken: string
  assetSymbol: string
}

function calcTakerFeeRaw(amount: bigint, bps: bigint): bigint {
  return amount > 0n ? (amount * bps) / FEE_BPS_DENOM : 0n
}

function calcMakerRebateRaw(takerFee: bigint, num: bigint, den: bigint): bigint {
  return takerFee > 0n ? (takerFee * num) / den : 0n
}

export function previewSpotOrderFee(params: {
  side: 'BUY' | 'SELL'
  orderKind: 'limit' | 'market'
  priceRaw: bigint
  qtyRaw: bigint
  bestBidRaw?: bigint | null
  bestAskRaw?: bigint | null
  baseToken: string
  quoteToken: string
  baseSymbol: string
  quoteSymbol: string
}): TradingFeePreview {
  const { side, orderKind, priceRaw, qtyRaw, bestBidRaw, bestAskRaw, baseToken, quoteToken, baseSymbol, quoteSymbol } = params
  const crossing = orderKind === 'limit' && priceRaw > 0n && (
    (side === 'BUY' && bestAskRaw != null && bestAskRaw > 0n && priceRaw >= bestAskRaw) ||
    (side === 'SELL' && bestBidRaw != null && bestBidRaw > 0n && priceRaw <= bestBidRaw)
  )
  const role: FeePreviewRole = orderKind === 'market' ? 'taker_market' : (crossing ? 'taker_crossing' : 'maker')
  const quoteAmount = priceRaw > 0n && qtyRaw > 0n ? (qtyRaw * priceRaw) / PRICE_SCALE : 0n

  if (role === 'maker') {
                                                                                                                                                          
    const isBuy = side === 'BUY'
    const baseOrQuote = isBuy ? quoteAmount : qtyRaw
    const amountRaw = baseOrQuote > 0n
      ? calcMakerRebateRaw(calcTakerFeeRaw(baseOrQuote, SPOT_TAKER_FEE_BPS), SPOT_MAKER_REBATE_NUM, SPOT_MAKER_REBATE_DEN)
      : null
    return {
      market: 'spot',
      role,
      rateBps: 4,
      isRebate: true,
      amountRaw,
      assetToken: isBuy ? quoteToken : baseToken,
      assetSymbol: isBuy ? quoteSymbol : baseSymbol,
    }
  }

                                                             
  const isBuy = side === 'BUY'
  const receivedAmt = isBuy ? qtyRaw : quoteAmount
  return {
    market: 'spot',
    role,
    rateBps: 5,
    isRebate: false,
    amountRaw: receivedAmt > 0n ? calcTakerFeeRaw(receivedAmt, SPOT_TAKER_FEE_BPS) : null,
    assetToken: isBuy ? baseToken : quoteToken,
    assetSymbol: isBuy ? baseSymbol : quoteSymbol,
  }
}

export function previewFutureOrderFee(params: {
  side: 'LONG' | 'SHORT'
  orderKind: 'limit' | 'market'
  priceRaw: bigint
  qtyRaw: bigint
  bestBidRaw?: bigint | null
  bestAskRaw?: bigint | null
  quoteToken: string
  quoteSymbol: string
}): TradingFeePreview {
  const { side, orderKind, priceRaw, qtyRaw, bestBidRaw, bestAskRaw, quoteToken, quoteSymbol } = params
  const crossing = orderKind === 'limit' && priceRaw > 0n && (
    (side === 'LONG' && bestAskRaw != null && bestAskRaw > 0n && priceRaw >= bestAskRaw) ||
    (side === 'SHORT' && bestBidRaw != null && bestBidRaw > 0n && priceRaw <= bestBidRaw)
  )
  const role: FeePreviewRole = orderKind === 'market' ? 'taker_market' : (crossing ? 'taker_crossing' : 'maker')
  const notional = priceRaw > 0n && qtyRaw > 0n ? (qtyRaw * priceRaw) / PRICE_SCALE : 0n
  const takerFee = notional > 0n ? calcTakerFeeRaw(notional, FUTURE_TAKER_FEE_BPS) : 0n

  if (role === 'maker') {
    return {
      market: 'future',
      role,
      rateBps: 3,
      isRebate: true,
      amountRaw: notional > 0n ? calcMakerRebateRaw(takerFee, FUTURE_MAKER_REBATE_NUM, FUTURE_MAKER_REBATE_DEN) : null,
      assetToken: quoteToken,
      assetSymbol: quoteSymbol,
    }
  }
  return {
    market: 'future',
    role,
    rateBps: 5,
    isRebate: false,
    amountRaw: notional > 0n ? takerFee : null,
    assetToken: quoteToken,
    assetSymbol: quoteSymbol,
  }
}
