                                                                                                         

export const FUTURE_PRICE_SCALE = 100_000_000n
export const FUTURE_BPS_DENOM = 10_000n
export const MAX_LIQUIDATION_INDEX_PRICE = 10n ** 33n

export function calcRequiredMarginRaw(quantityRaw: bigint, priceRaw: bigint, leverage: number | bigint): bigint {
  const lev = typeof leverage === 'bigint' ? leverage : BigInt(Math.floor(leverage))
  if (quantityRaw <= 0n || priceRaw <= 0n || lev <= 0n) return 0n
  const denom = FUTURE_PRICE_SCALE * lev
  return (quantityRaw * priceRaw + denom - 1n) / denom
}

                                                                                                               
export function calcConservativeLiquidationPriceRaw(params: {
  side: 'LONG' | 'SHORT'
  entryPriceRaw: bigint
  quantityRaw: bigint
  marginRaw: bigint
  maintenanceMarginRateBps: number | bigint
  closePnlRemainderRaw?: bigint
}): bigint {
  const { side, entryPriceRaw, quantityRaw, marginRaw } = params
  if (quantityRaw <= 0n || entryPriceRaw <= 0n) return 0n
  const rate = typeof params.maintenanceMarginRateBps === 'bigint'
    ? params.maintenanceMarginRateBps
    : BigInt(Math.max(0, Math.floor(params.maintenanceMarginRateBps)))
  const margin = marginRaw > 0n ? marginRaw : 0n
  const remainderCarry = params.closePnlRemainderRaw ?? 0n

  let effectiveEntry = quantityRaw * entryPriceRaw
  effectiveEntry = side === 'LONG' ? effectiveEntry - remainderCarry : effectiveEntry + remainderCarry

  const marginNum = margin * FUTURE_PRICE_SCALE
  const roundingGuard = FUTURE_PRICE_SCALE - 1n

  let adjusted: bigint
  let denom: bigint
  if (side === 'LONG') {
    if (rate >= FUTURE_BPS_DENOM) return MAX_LIQUIDATION_INDEX_PRICE
    adjusted = effectiveEntry - marginNum + roundingGuard
    if (adjusted <= 0n) return 0n
    denom = quantityRaw * (FUTURE_BPS_DENOM - rate)
  } else {
    adjusted = effectiveEntry + marginNum - roundingGuard
    if (adjusted <= 0n) return 1n
    denom = quantityRaw * (FUTURE_BPS_DENOM + rate)
  }

  const num = adjusted * FUTURE_BPS_DENOM
  let price = num / denom
  if (side === 'LONG' && num % denom > 0n) price += 1n
  if (side === 'SHORT' && price <= 0n) price = 1n
  return price > MAX_LIQUIDATION_INDEX_PRICE ? MAX_LIQUIDATION_INDEX_PRICE : price
}

export function mergeProjectedPosition(params: {
  existingQtyRaw: bigint
  existingEntryPriceRaw: bigint
  existingMarginRaw: bigint
  addQtyRaw: bigint
  addPriceRaw: bigint
  addMarginRaw: bigint
}): { quantityRaw: bigint; entryPriceRaw: bigint; marginRaw: bigint } {
  const { existingQtyRaw, existingEntryPriceRaw, existingMarginRaw, addQtyRaw, addPriceRaw, addMarginRaw } = params
  if (existingQtyRaw <= 0n || existingEntryPriceRaw <= 0n) {
    return { quantityRaw: addQtyRaw, entryPriceRaw: addPriceRaw, marginRaw: addMarginRaw }
  }
  const totalQty = existingQtyRaw + addQtyRaw
  const weightedEntry = totalQty > 0n
    ? (existingQtyRaw * existingEntryPriceRaw + addQtyRaw * addPriceRaw) / totalQty
    : addPriceRaw
  return {
    quantityRaw: totalQty,
    entryPriceRaw: weightedEntry,
    marginRaw: existingMarginRaw + addMarginRaw,
  }
}

                                                                                                   
export function priceDistanceBps(targetPriceRaw: bigint, referencePriceRaw: bigint): number | null {
  if (targetPriceRaw <= 0n || referencePriceRaw <= 0n) return null
  const bps = ((targetPriceRaw - referencePriceRaw) * FUTURE_BPS_DENOM) / referencePriceRaw
  const n = Number(bps)
  return Number.isFinite(n) ? n : null
}
