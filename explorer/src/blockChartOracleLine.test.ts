import { describe, expect, it } from 'vitest'
import { GENESIS_ASSET_METADATA } from '../../shared/assetMetadata.mjs'
import { rawPriceToChartNumber } from './blockChartData'
import {
  alignOracleToCandles,
  buildOracleSkeletonBars,
  planOracleSkeletonUpdate,
  type OracleChartPoint,
} from './blockChartOracleLine'
import { registerAssetDecimals } from './utils'

const ETH_DAI = GENESIS_ASSET_METADATA.find(a => a.metadata.icon_asset === 'ETH.DAI')!.address

describe('blockChartOracleLine', () => {
  it('aligns oracle points to candles by latest height <= endHeight without lookahead', () => {
    const candles = [
      { startHeight: 1, endHeight: 5 },
      { startHeight: 6, endHeight: 10 },
      { startHeight: 11, endHeight: 15 },
      { startHeight: 16, endHeight: 20 },
      { startHeight: 21, endHeight: 25 },
    ]
    const points: OracleChartPoint[] = [
                                                      
      { round: 2, height: 10, price: 95200 },
      { round: 1, height: 10, price: 95100 },
      { round: 3, height: 22, price: 96000 },
    ]
                                                                                                  
                                                          
                                                                         
                                     
    expect(alignOracleToCandles(candles, points)).toEqual([
      undefined,
      95200,
      95200,
      95200,
      96000,
    ])
    expect(alignOracleToCandles(candles, [])).toEqual([undefined, undefined, undefined, undefined, undefined])
    expect(alignOracleToCandles([], points)).toEqual([])
  })

  it('builds oracle skeleton bars across bucket sizes 1, 5, 20, 100 taking last price per bucket with zero volume', () => {
    const points: OracleChartPoint[] = [
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 5, price: 105 },
      { round: 3, height: 6, price: 110 },
      { round: 4, height: 20, price: 120 },
      { round: 5, height: 21, price: 125 },
      { round: 6, height: 100, price: 130 },
      { round: 7, height: 101, price: 135 },
    ]

    const b1 = buildOracleSkeletonBars(points, 1)
    expect(b1.map(b => [b.timestamp, b.close, b.volume])).toEqual([
      [1, 100, 0], [5, 105, 0], [6, 110, 0], [20, 120, 0], [21, 125, 0], [100, 130, 0], [101, 135, 0],
    ])

    const b5 = buildOracleSkeletonBars(points, 5)
    expect(b5.map(b => [b.timestamp, b.open, b.high, b.low, b.close, b.volume])).toEqual([
      [1, 105, 105, 105, 105, 0],
      [6, 110, 110, 110, 110, 0],
      [16, 120, 120, 120, 120, 0],
      [21, 125, 125, 125, 125, 0],
      [96, 130, 130, 130, 130, 0],
      [101, 135, 135, 135, 135, 0],
    ])

    const b20 = buildOracleSkeletonBars(points, 20)
    expect(b20.map(b => [b.timestamp, b.close, b.volume])).toEqual([
      [1, 120, 0],
      [21, 125, 0],
      [81, 130, 0],
      [101, 135, 0],
    ])

    const b100 = buildOracleSkeletonBars(points, 100)
    expect(b100.map(b => [b.timestamp, b.close, b.volume])).toEqual([
      [1, 130, 0],
      [101, 135, 0],
    ])
  })

  it('plans skeleton updates accurately (none / tail / replace)', () => {
    const base = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 6, price: 110 },
    ], 5)
    const same = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 6, price: 110 },
    ], 5)
    const tailUpdated = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 6, price: 110 },
      { round: 3, height: 8, price: 112 },
    ], 5)
    const tailAppended = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 6, price: 110 },
      { round: 3, height: 11, price: 115 },
    ], 5)
    const prefixMutated = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 101 },
      { round: 2, height: 6, price: 110 },
    ], 5)
    const multiAppended = buildOracleSkeletonBars([
      { round: 1, height: 1, price: 100 },
      { round: 2, height: 6, price: 110 },
      { round: 3, height: 11, price: 115 },
      { round: 4, height: 16, price: 120 },
    ], 5)

    expect(planOracleSkeletonUpdate([], [])).toBe('none')
    expect(planOracleSkeletonUpdate([], base)).toBe('replace')
    expect(planOracleSkeletonUpdate(base, same)).toBe('none')
    expect(planOracleSkeletonUpdate(base, tailUpdated)).toBe('tail')
    expect(planOracleSkeletonUpdate(base, tailAppended)).toBe('tail')
    expect(planOracleSkeletonUpdate(base, prefixMutated)).toBe('replace')
    expect(planOracleSkeletonUpdate(base, multiAppended)).toBe('replace')
    expect(planOracleSkeletonUpdate(tailAppended, base)).toBe('replace')
  })

  it('converts 18-decimal oracle price_wad on the exact same Y-axis scale as perpetual ETH.DAI candles', () => {
    registerAssetDecimals('BTC', 8, true)
                                                                      
    const wad = '95123450000000000000000'
    expect(rawPriceToChartNumber(wad, 'BTC', ETH_DAI)).toBeCloseTo(95123.45, 8)
                                                                 
    registerAssetDecimals('ARB', 8, true)
    expect(rawPriceToChartNumber('875000000000000000', 'ARB', ETH_DAI)).toBeCloseTo(0.875, 8)
  })
})
