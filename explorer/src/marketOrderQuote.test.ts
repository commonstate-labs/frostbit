import { expect, it } from 'vitest'
import { estimateMarketFill, marketBuyQuantity } from './marketOrderQuote'

const asks = [
  { price: '1000000', amount: '100000000' },
  { price: '3000000', amount: '200000000' },
]

it('estimates available fills across levels using raw base and quote precision', () => {
  expect(estimateMarketFill(asks, 200000000n)).toEqual({ filled: 200000000n, quote: 4000000n, averagePrice: 2000000n })
  expect(estimateMarketFill(asks, 400000000n)).toEqual({ filled: 300000000n, quote: 7000000n, averagePrice: 2333333n })
  expect(estimateMarketFill([{ price: '', amount: '9' }, { price: '100', amount: '-15' }], 20n)).toEqual({ filled: 0n, quote: 0n, averagePrice: 0n })
})

it('spends a quote budget across consecutive asks without exceeding visible depth', () => {
  expect(marketBuyQuantity(asks, 0n)).toBe(0n)
  expect(marketBuyQuantity(asks, 1000000n)).toBe(100000000n)
  expect(marketBuyQuantity(asks, 4000001n)).toBe(200000033n)
  expect(marketBuyQuantity(asks, 8000000n)).toBe(300000000n)
  const large = 10n ** 30n + 1n
  expect(marketBuyQuantity([{ price: '100000000', amount: large.toString() }], large)).toBe(large)
})
