import { describe, expect, it } from 'vitest'
import { previewFutureOrderFee, previewSpotOrderFee } from './tradingFeePreview'

describe('tradingFeePreview', () => {
  it('computes spot BUY Maker rebate in Quote (4 bps) and SELL Maker rebate in Base (4 bps)', () => {
    const buyMaker = previewSpotOrderFee({
      side: 'BUY', orderKind: 'limit',
      priceRaw: 200_000_000n,       
      qtyRaw: 1_000_000_000n,                                           
      bestAskRaw: 210_000_000n, bestBidRaw: 190_000_000n,
      baseToken: 'FB', quoteToken: 'ETH.USDT', baseSymbol: 'FB', quoteSymbol: 'USDT',
    })
    expect(buyMaker.role).toBe('maker')
    expect(buyMaker.isRebate).toBe(true)
    expect(buyMaker.rateBps).toBe(4)
    expect(buyMaker.assetToken).toBe('ETH.USDT')
                                                            
    expect(buyMaker.amountRaw).toBe(800_000n)

    const sellMaker = previewSpotOrderFee({
      side: 'SELL', orderKind: 'limit',
      priceRaw: 220_000_000n,
      qtyRaw: 1_000_000_000n,
      bestAskRaw: 210_000_000n, bestBidRaw: 190_000_000n,
      baseToken: 'FB', quoteToken: 'ETH.USDT', baseSymbol: 'FB', quoteSymbol: 'USDT',
    })
    expect(sellMaker.role).toBe('maker')
    expect(sellMaker.assetToken).toBe('FB')
                                                          
    expect(sellMaker.amountRaw).toBe(400_000n)
  })

  it('detects crossing limit orders as taker (5 bps) and market orders as taker', () => {
    const crossBuy = previewSpotOrderFee({
      side: 'BUY', orderKind: 'limit', priceRaw: 210_000_000n, qtyRaw: 1_000_000_000n,
      bestAskRaw: 210_000_000n, bestBidRaw: 190_000_000n,
      baseToken: 'FB', quoteToken: 'ETH.USDT', baseSymbol: 'FB', quoteSymbol: 'USDT',
    })
    expect(crossBuy.role).toBe('taker_crossing')
    expect(crossBuy.isRebate).toBe(false)
    expect(crossBuy.assetToken).toBe('FB')
    expect(crossBuy.amountRaw).toBe(500_000n)
  })

  it('computes future Maker rebate (3 bps Quote) and Taker fee (5 bps Quote)', () => {
    const maker = previewFutureOrderFee({
      side: 'LONG', orderKind: 'limit', priceRaw: 5_000_000_000_000n, qtyRaw: 100_000_000n,
      bestAskRaw: 5_010_000_000_000n, bestBidRaw: 4_990_000_000_000n,
      quoteToken: 'ETH.USDT', quoteSymbol: 'USDT',
    })
    expect(maker.role).toBe('maker')
    expect(maker.rateBps).toBe(3)
    expect(maker.assetToken).toBe('ETH.USDT')
                                                                               
    expect(maker.amountRaw).toBe(1_500_000_000n)

    const taker = previewFutureOrderFee({
      side: 'SHORT', orderKind: 'market', priceRaw: 5_000_000_000_000n, qtyRaw: 100_000_000n,
      quoteToken: 'ETH.USDT', quoteSymbol: 'USDT',
    })
    expect(taker.role).toBe('taker_market')
    expect(taker.isRebate).toBe(false)
    expect(taker.amountRaw).toBe(2_500_000_000n)
  })
})
