import { PRICE_SCALE_DECIMALS } from './utils'

const priceScale = 10n ** BigInt(PRICE_SCALE_DECIMALS)
interface DepthLevel { price: string; amount: string }

                                                                           
                                                                    
function* pricedLevels(levels: readonly DepthLevel[]) {
  for (const level of levels) {
    if (!/^\d+$/.test(level?.price) || !/^\d+$/.test(level?.amount)) continue
    const price = BigInt(level.price)
    const amount = BigInt(level.amount)
    if (price > 0n && amount > 0n) yield { price, amount }
  }
}

export function estimateMarketFill(levels: readonly DepthLevel[], quantity: bigint) {
  let filled = 0n
  let weightedPrice = 0n
  if (quantity > 0n) {
    for (const { price, amount } of pricedLevels(levels)) {
      const remaining = quantity - filled
      const take = amount < remaining ? amount : remaining
      weightedPrice += price * take
      filled += take
      if (filled === quantity) break
    }
  }
  return { filled, quote: weightedPrice / priceScale, averagePrice: filled ? weightedPrice / filled : 0n }
}

export function marketBuyQuantity(levels: readonly DepthLevel[], budget: bigint) {
  let available = budget * priceScale
  let quantity = 0n
  if (available <= 0n) return quantity
  for (const { price, amount } of pricedLevels(levels)) {
    const affordable = available / price
    if (affordable <= amount) return quantity + affordable
    available -= amount * price
    quantity += amount
  }
  return quantity
}
