import { describe, expect, it } from 'vitest'
import { calcConservativeLiquidationPriceRaw, calcRequiredMarginRaw, FUTURE_PRICE_SCALE, mergeProjectedPosition, priceDistanceBps } from './futuresRiskMath'

describe('futuresRiskMath (exact future/math.go & future/types.go parity)', () => {
  it('rounds required margin upward (ceil) like future/math.go CalcRequiredMargin', () => {
                                                                 
    expect(calcRequiredMarginRaw(1n, 1n, 10)).toBe(1n)
                                                                                              
    expect(calcRequiredMarginRaw(FUTURE_PRICE_SCALE, 100n * FUTURE_PRICE_SCALE, 10)).toBe(10n * FUTURE_PRICE_SCALE)
                               
    expect(calcRequiredMarginRaw(FUTURE_PRICE_SCALE, 100n * FUTURE_PRICE_SCALE + 1n, 10)).toBe(10n * FUTURE_PRICE_SCALE + 1n)
  })

  it('matches positionConservativeLiquidationPrice across 1x/2x/10x/50x LONG & SHORT', () => {
    const qty = FUTURE_PRICE_SCALE            
    const entry = 100n * FUTURE_PRICE_SCALE         
    const mmBps = 500      

                                                                                                                         
    const long1x = calcConservativeLiquidationPriceRaw({ side: 'LONG', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 100n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: mmBps })
    expect(long1x).toBe(2n)

                                               
    const longSafe = calcConservativeLiquidationPriceRaw({ side: 'LONG', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 101n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: mmBps })
    expect(longSafe).toBe(0n)

                                                                                                    
    const long10x = calcConservativeLiquidationPriceRaw({ side: 'LONG', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 10n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: mmBps })
    expect(long10x).toBe(94_73684212n)

                                                                                                       
    const short10x = calcConservativeLiquidationPriceRaw({ side: 'SHORT', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 10n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: mmBps })
    expect(short10x).toBe(104_76190475n)

                                                                                                                 
    const short2x = calcConservativeLiquidationPriceRaw({ side: 'SHORT', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 50n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: mmBps })
    expect(short2x).toBe(142_85714284n)

                                                                           
    const long50x = calcConservativeLiquidationPriceRaw({ side: 'LONG', entryPriceRaw: entry, quantityRaw: qty, marginRaw: 2n * FUTURE_PRICE_SCALE, maintenanceMarginRateBps: 50 })
    expect(long50x).toBe(98_49246233n)
  })

  it('merges same-side existing positions and computes signed distance in bps', () => {
    const merged = mergeProjectedPosition({
      existingQtyRaw: 100n, existingEntryPriceRaw: 1000n, existingMarginRaw: 10n,
      addQtyRaw: 100n, addPriceRaw: 1200n, addMarginRaw: 12n,
    })
    expect(merged).toEqual({ quantityRaw: 200n, entryPriceRaw: 1100n, marginRaw: 22n })
    expect(priceDistanceBps(900n, 1000n)).toBe(-1000)
    expect(priceDistanceBps(1050n, 1000n)).toBe(500)
  })
})
