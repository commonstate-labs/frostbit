// @vitest-environment happy-dom

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import zh from './locales/zh'
import {
  evaluateLimitPriceDeviation,
  formatDeviationPercent,
  latestTradePriceRaw,
  parsePositiveRawPrice,
  resolveFutureReferencePrice,
  resolveSpotReferencePrice,
} from './limitPriceGuard'
import { clearDecimals, initDecimals, toPairPriceRaw } from './utils'
import TradingPanel from './components/TradingPanel.vue'
import FuturesPanel from './components/FuturesPanel.vue'

const node = '127.0.0.1:16003'
const pair = 'FB_ETH.USDT'

const mocks = vi.hoisted(() => ({
  address: '0x1111111111111111111111111111111111111111',
  connected: true,
  callbacks: new Map<string, (data: any) => void>(),
  send: vi.fn(),
  pairs: vi.fn(),
  tokens: vi.fn(),
  orientation: vi.fn(),
  klines: vi.fn(),
}))

const wsConnected = ref(true)

vi.mock('./walletStore', () => ({
  wallet: { address: mocks.address, connected: true },
  walletAvailable: () => true,
  sendWalletTransaction: mocks.send,
}))
vi.mock('./local20Wallet', async importOriginal => ({
  ...await importOriginal<typeof import('./local20Wallet')>(),
}))
vi.mock('./api', () => ({
  fetchAddress: vi.fn(async () => ({
    account: {
      address: mocks.address,
      balances: {
        FB: { balance: '1000000000000000' },
        'ETH.USDT': { balance: '1000000000000000' },
      },
    },
  })),
  fetchKLines: mocks.klines,
  fetchClosedFuturePositionsPage: vi.fn(async () => ({ positions: [], has_more: false, next_cursor: '' })),
  fetchTradingPairs: mocks.pairs,
  fetchMarketDepth: async () => ({
    ...await mocks.pairs(),
    group: 'FB',
    assets: [{ asset_id: 'FB', label: 'FB', source: 'Frostbit', decimals: 8 }],
    window_minutes: 1440,
    band_percent: 5,
    coverage: 'full',
    as_of: 1,
    sample_minutes: 1440,
  }),
  fetchMarketSearch: mocks.pairs,
  fetchTokens: mocks.tokens,
  fetchMarketOrientation: mocks.orientation,
}))
vi.mock('./useWebSocket', () => ({
  useWebSocket: () => ({ connected: wsConnected }),
  subscribe: vi.fn((topic: string, _params: Record<string, string>, cb: (data: any) => void) => {
    mocks.callbacks.set(topic, cb)
  }),
  refreshSubscription: vi.fn(),
  unsubscribe: vi.fn(),
  createSubscriptionTimeout: () => ({ restart: vi.fn(), clear: vi.fn() }),
}))
vi.mock('./components/KLineChart.vue', () => ({ default: { render: () => null } }))

function collectLeafKeys(obj: Record<string, unknown>, prefix = ''): string[] {
  const keys: string[] = []
  for (const [k, v] of Object.entries(obj)) {
    const path = prefix ? `${prefix}.${k}` : k
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      keys.push(...collectLeafKeys(v as Record<string, unknown>, path))
    } else {
      keys.push(path)
    }
  }
  return keys.sort()
}

function getByPath(obj: Record<string, unknown>, path: string): unknown {
  return path.split('.').reduce<unknown>((cur, key) => (cur && typeof cur === 'object' ? (cur as Record<string, unknown>)[key] : undefined), obj)
}

describe('limitPriceGuard pure logic', () => {
  it('parses only strictly positive integer raw prices', () => {
    expect(parsePositiveRawPrice('100000000')).toBe(100_000_000n)
    expect(parsePositiveRawPrice('  42  ')).toBe(42n)
    expect(parsePositiveRawPrice(500n)).toBe(500n)
    expect(parsePositiveRawPrice(123)).toBe(123n)
    expect(parsePositiveRawPrice('0')).toBe(0n)
    expect(parsePositiveRawPrice(0n)).toBe(0n)
    expect(parsePositiveRawPrice(-5n)).toBe(0n)
    expect(parsePositiveRawPrice('-10')).toBe(0n)
    expect(parsePositiveRawPrice('1.5')).toBe(0n)
    expect(parsePositiveRawPrice('1e8')).toBe(0n)
    expect(parsePositiveRawPrice(1.5)).toBe(0n)
    expect(parsePositiveRawPrice(null)).toBe(0n)
  })

  it('enforces exact 5% warn and 15% confirm boundaries for BUY and SELL', () => {
    const refPrice = { priceRaw: 10_000n, source: 'bestBid' as const }

                                   
    expect(evaluateLimitPriceDeviation('SELL', 9501n, refPrice).level).toBe('none')
    const sellWarnExact = evaluateLimitPriceDeviation('SELL', 9500n, refPrice)
    expect(sellWarnExact.level).toBe('warn')
    expect(sellWarnExact.direction).toBe('below')
    expect(sellWarnExact.deviationText).toBe('5.0%')

    const sellWarnUpper = evaluateLimitPriceDeviation('SELL', 8501n, refPrice)
    expect(sellWarnUpper.level).toBe('warn')
    expect(sellWarnUpper.deviationText).toBe('14.9%')

    const sellConfirmExact = evaluateLimitPriceDeviation('SELL', 8500n, refPrice)
    expect(sellConfirmExact.level).toBe('confirm')
    expect(sellConfirmExact.deviationText).toBe('15.0%')

                                  
    const buyRef = { priceRaw: 10_000n, source: 'bestAsk' as const }
    expect(evaluateLimitPriceDeviation('BUY', 10_499n, buyRef).level).toBe('none')
    const buyWarnExact = evaluateLimitPriceDeviation('BUY', 10_500n, buyRef)
    expect(buyWarnExact.level).toBe('warn')
    expect(buyWarnExact.direction).toBe('above')
    expect(buyWarnExact.deviationText).toBe('5.0%')

    const buyWarnUpper = evaluateLimitPriceDeviation('BUY', 11_499n, buyRef)
    expect(buyWarnUpper.level).toBe('warn')
    expect(buyWarnUpper.deviationText).toBe('14.9%')

    const buyConfirmExact = evaluateLimitPriceDeviation('BUY', 11_500n, buyRef)
    expect(buyConfirmExact.level).toBe('confirm')
    expect(buyConfirmExact.deviationText).toBe('15.0%')
  })

  it('ignores favorable deviations and handles huge raw values without float drift', () => {
    const ref = { priceRaw: 10n ** 28n, source: 'mark' as const }
    expect(evaluateLimitPriceDeviation('BUY', 10n ** 27n, ref).level).toBe('none')
    expect(evaluateLimitPriceDeviation('SELL', 10n ** 29n, ref).level).toBe('none')
    expect(evaluateLimitPriceDeviation('BUY', ref.priceRaw, ref).level).toBe('none')
    expect(evaluateLimitPriceDeviation('SELL', ref.priceRaw, ref).level).toBe('none')

                         
    const exactFivePctLow = (ref.priceRaw * 95n) / 100n
    const res = evaluateLimitPriceDeviation('SELL', exactFivePctLow, ref)
    expect(res.level).toBe('warn')
    expect(res.deviationText).toBe('5.0%')

                          
    const hugeBuy = evaluateLimitPriceDeviation('BUY', ref.priceRaw * 200n, ref)
    expect(hugeBuy.level).toBe('confirm')
    expect(hugeBuy.deviationText).toBe('>9,999%')
    expect(formatDeviationPercent(99_990n)).toBe('9,999.0%')
    expect(formatDeviationPercent(99_991n)).toBe('>9,999%')
  })

  it('reads latest trade price in O(1) across live trades and pruned K-line buckets', () => {
    const klines = {
      '1m': [
        { start_height: 10, last_trade_height: 15, close: '100' },
        { start_height: 20, last_trade_height: 25, close: '200' },
      ],
    }
                                                           
    expect(latestTradePriceRaw([], klines)).toBe(200n)
                                        
    expect(latestTradePriceRaw([{ height: 26, price: '210' }], klines)).toBe(210n)
                                              
    expect(latestTradePriceRaw([{ height: 25, price: '205' }], klines)).toBe(205n)
                                              
    expect(latestTradePriceRaw([{ height: 24, price: '190' }], klines)).toBe(200n)
  })

  it('resolves spot reference price with tight-book guard and fallbacks', () => {
                                                                  
    expect(resolveSpotReferencePrice({
      side: 'SELL', bestBidRaw: '900', bestAskRaw: '1000', lastTradeRaw: '500',
    })).toEqual({ priceRaw: 900n, source: 'bestBid' })
    expect(resolveSpotReferencePrice({
      side: 'BUY', bestBidRaw: '900', bestAskRaw: '1000', lastTradeRaw: '500',
    })).toEqual({ priceRaw: 1000n, source: 'bestAsk' })

                                                                
    expect(resolveSpotReferencePrice({
      side: 'BUY', bestBidRaw: '100', bestAskRaw: '10000', lastTradeRaw: '100',
    })).toEqual({ priceRaw: 100n, source: 'lastTrade' })

                                                                                  
    expect(resolveSpotReferencePrice({
      side: 'BUY', bestBidRaw: '100', bestAskRaw: '', lastTradeRaw: '0',
    })).toEqual({ priceRaw: 100n, source: 'bestBid' })
    expect(resolveSpotReferencePrice({
      side: 'SELL', bestBidRaw: '', bestAskRaw: '120', lastTradeRaw: '',
    })).toEqual({ priceRaw: 120n, source: 'bestAsk' })

                                
    expect(resolveSpotReferencePrice({ side: 'SELL' })).toBeNull()
  })

  it('resolves future reference price with mark -> tight book -> trade -> spot -> book fallbacks', () => {
    expect(resolveFutureReferencePrice({
      side: 'SELL', markPriceRaw: '1000', bestBidRaw: '990', bestAskRaw: '1010', futurePriceRaw: '980', spotPriceRaw: '970',
    })).toEqual({ priceRaw: 1000n, source: 'mark' })

    expect(resolveFutureReferencePrice({
      side: 'BUY', markPriceRaw: '0', bestBidRaw: '950', bestAskRaw: '1000', futurePriceRaw: '980', spotPriceRaw: '970',
    })).toEqual({ priceRaw: 1000n, source: 'bestAsk' })

    expect(resolveFutureReferencePrice({
      side: 'BUY', markPriceRaw: '0', bestBidRaw: '100', bestAskRaw: '10000', futurePriceRaw: '980', spotPriceRaw: '970',
    })).toEqual({ priceRaw: 980n, source: 'lastTrade' })

    expect(resolveFutureReferencePrice({
      side: 'SELL', markPriceRaw: '', bestBidRaw: '', bestAskRaw: '', futurePriceRaw: '', lastTradeRaw: '960', spotPriceRaw: '970',
    })).toEqual({ priceRaw: 960n, source: 'lastTrade' })

    expect(resolveFutureReferencePrice({
      side: 'SELL', markPriceRaw: '', bestBidRaw: '', bestAskRaw: '', futurePriceRaw: '', lastTradeRaw: '', spotPriceRaw: '970',
    })).toEqual({ priceRaw: 970n, source: 'spot' })

    expect(resolveFutureReferencePrice({
      side: 'SELL', markPriceRaw: '', bestBidRaw: '910', bestAskRaw: '', futurePriceRaw: '', lastTradeRaw: '', spotPriceRaw: '',
    })).toEqual({ priceRaw: 910n, source: 'bestBid' })

    expect(resolveFutureReferencePrice({ side: 'BUY' })).toBeNull()
  })

  it('keeps zh and en trading.priceGuard locale keys complete and non-empty', () => {
    const zhGuard = zh.trading.priceGuard as Record<string, unknown>
    const enGuard = en.trading.priceGuard as Record<string, unknown>
    const zhKeys = collectLeafKeys(zhGuard)
    const enKeys = collectLeafKeys(enGuard)
    expect(zhKeys.length).toBeGreaterThan(0)
    expect(zhKeys).toEqual(enKeys)
    for (const key of zhKeys) {
      expect(typeof getByPath(zhGuard, key)).toBe('string')
      expect(String(getByPath(zhGuard, key)).trim().length).toBeGreaterThan(0)
      expect(typeof getByPath(enGuard, key)).toBe('string')
      expect(String(getByPath(enGuard, key)).trim().length).toBeGreaterThan(0)
    }
  })
})

describe('TradingPanel and FuturesPanel price deviation UX', () => {
  let app: App<Element> | undefined
  let root: HTMLDivElement | undefined

  beforeEach(() => {
    vi.useFakeTimers()
    wsConnected.value = true
    mocks.callbacks.clear()
    mocks.send.mockReset().mockResolvedValue({ txId: 'order-tx' })
    mocks.klines.mockReset().mockResolvedValue({ buckets: {} })
    mocks.pairs.mockReset().mockResolvedValue({
      pairs: [{ pair, base_token: 'FB', quote_token: 'ETH.USDT', base_symbol: 'FB' }],
      tokens: [
        { address: 'FB', type: 'system', metadata: { version: 1, name: 'Frostbit', symbol: 'FB', decimals: 8 } },
        { address: 'ETH.USDT', type: 'bridged', metadata: { version: 1, name: 'Tether', symbol: 'ETH.USDT', decimals: 6 } },
      ],
    })
    mocks.tokens.mockReset().mockResolvedValue({ tokens: [{ address: 'FB' }, { address: 'ETH.USDT' }] })
    mocks.orientation.mockReset()
    initDecimals([{ address: 'FB', decimals: 8 }, { address: 'ETH.USDT', decimals: 6 }])
    localStorage.clear()
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    root?.remove()
    root = undefined
    document.body.innerHTML = ''
    clearDecimals()
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  async function flush() {
    for (let i = 0; i < 8; i++) {
      await Promise.resolve()
      await nextTick()
    }
  }

  async function mountPanel(panel: typeof TradingPanel | typeof FuturesPanel) {
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(panel, { nodes: [node], defaultNode: node }) })
    app.use(createI18n({ legacy: false, locale: 'zh', messages: { zh, en } }))
    app.mount(root)
    await flush()
    return root
  }

  async function fillInput(input: HTMLInputElement, value: string) {
    input.value = value
    input.dispatchEvent(new Event('input'))
    await flush()
  }

  it('warns at >=5%, confirms at >=15%, cancels on Edit/Escape/change, and allows favorable prices in Spot', async () => {
    const el = await mountPanel(TradingPanel)
    const p1 = toPairPriceRaw('1', 'FB', 'ETH.USDT')
    const p101 = toPairPriceRaw('1.01', 'FB', 'ETH.USDT')

    mocks.callbacks.get('orderbook')?.({
      node,
      pair,
      orderbook: {
        pair,
        bids: [{ price: p1, amount: '10000000000', total: '10000000000', confirmedCount: 1 }],
        asks: [{ price: p101, amount: '10000000000', total: '10000000000', confirmedCount: 1 }],
      },
      trades: [],
    })
    await flush()

                     
    el.querySelector<HTMLButtonElement>('.side-btn.sell')!.click()
    await flush()

    const inputs = el.querySelectorAll<HTMLInputElement>('.order-fields .o-input')
    const priceInput = inputs[0]
    const amountInput = inputs[1]
    const submitBtn = () => el.querySelector<HTMLButtonElement>('.submit-order-btn')!

                                                                        
    await fillInput(priceInput, '10')
    await fillInput(amountInput, '10')
    expect(el.querySelector('[data-testid="limit-price-warning"]')).toBeNull()
    submitBtn().click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).toHaveBeenCalledTimes(1)

                                                                                            
    mocks.send.mockClear()
    await fillInput(priceInput, '0.94')
    await fillInput(amountInput, '10')
    const warnBanner = el.querySelector('[data-testid="limit-price-warning"]')
    expect(warnBanner?.classList.contains('warn')).toBe(true)
    expect(warnBanner?.textContent).toContain('6.0%')
    submitBtn().click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).toHaveBeenCalledTimes(1)

                                                                                    
    mocks.send.mockClear()
    await fillInput(priceInput, '0.1')
    await fillInput(amountInput, '100')
    const confirmBanner = el.querySelector('[data-testid="limit-price-warning"]')
    expect(confirmBanner?.classList.contains('confirm')).toBe(true)
    expect(confirmBanner?.textContent).toContain('90.0%')

    submitBtn().click()
    await flush()
    expect(mocks.send).not.toHaveBeenCalled()
    expect(document.querySelector('[role="alertdialog"]')).not.toBeNull()
    expect(document.activeElement).toBe(document.querySelector('.price-guard-actions .pg-btn.cancel'))

                        
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).not.toHaveBeenCalled()

                                                             
    submitBtn().click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).not.toBeNull()
    await fillInput(priceInput, '0.12')
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()

                                    
    submitBtn().click()
    await flush()
    document.querySelector<HTMLButtonElement>('.price-guard-actions .pg-btn.cancel')!.click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).not.toHaveBeenCalled()

                                    
    submitBtn().click()
    await flush()
    document.querySelector<HTMLButtonElement>('.price-guard-actions .pg-btn.confirm')!.click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).toHaveBeenCalledTimes(1)

                                                  
    await fillInput(priceInput, '0.1')
    expect(el.querySelector('[data-testid="limit-price-warning"]')).not.toBeNull()
    const switchButtons = el.querySelectorAll<HTMLButtonElement>('.order-type-switch button')
    expect(switchButtons.length).toBe(2)
    switchButtons[1].click()
    await flush()
    expect(el.querySelector('[data-testid="limit-price-warning"]')).toBeNull()

                                                                             
    switchButtons[0].click()
    await flush()
    wsConnected.value = false
    await flush()
    await fillInput(el.querySelectorAll<HTMLInputElement>('.order-fields .o-input')[0], '0.1')
    await fillInput(el.querySelectorAll<HTMLInputElement>('.order-fields .o-input')[1], '10')
    expect(el.querySelector('[data-testid="limit-price-warning"]')).toBeNull()
    mocks.send.mockClear()
    submitBtn().click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).toHaveBeenCalledTimes(1)
  })

  it('uses mark price and requires confirmation for extreme limit orders in Futures', async () => {
    const el = await mountPanel(FuturesPanel)
    const p1 = toPairPriceRaw('1', 'FB', 'ETH.USDT')

    mocks.callbacks.get('futures')?.({
      node,
      pair,
      market: {
        pair,
        mark_price: p1,
        spot_price: p1,
        future_price: p1,
        funding_rate_bps: '0',
        insurance_fund: '1000000',
        max_leverage: 100,
      },
      orderbook: { pair, bids: [], asks: [] },
      trades: [],
    })
    await flush()

    const inputs = el.querySelectorAll<HTMLInputElement>('.order-fields .o-input')
    const priceInput = inputs[0]
    const amountInput = inputs[1]
    const submitBtn = () => el.querySelector<HTMLButtonElement>('.submit-order-btn')!

                                                                                         
    await fillInput(priceInput, '10')
    await fillInput(amountInput, '1')
    const banner = el.querySelector('[data-testid="limit-price-warning"]')
    expect(banner?.classList.contains('confirm')).toBe(true)
    expect(banner?.textContent).toContain('900.0%')
    expect(banner?.textContent).toContain('标记价')

    submitBtn().click()
    await flush()
    expect(mocks.send).not.toHaveBeenCalled()
    const dialog = document.querySelector('[role="alertdialog"]')
    expect(dialog).not.toBeNull()
    expect(dialog?.textContent).toContain('10x')
    expect(dialog?.textContent).toContain('+900.0%')

    document.querySelector<HTMLButtonElement>('.price-guard-actions .pg-btn.confirm')!.click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).toHaveBeenCalledTimes(1)

                                                                                  
    mocks.send.mockClear()
    el.querySelector<HTMLButtonElement>('.side-btn.sell')!.click()
    await flush()
    await fillInput(priceInput, '0.1')
    await fillInput(amountInput, '10')
    expect(el.querySelector('[data-testid="limit-price-warning"]')?.classList.contains('confirm')).toBe(true)
    submitBtn().click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')?.textContent).toContain('-90.0%')
    document.querySelector<HTMLButtonElement>('.price-guard-actions .pg-btn.cancel')!.click()
    await flush()
    expect(document.querySelector('[role="alertdialog"]')).toBeNull()
    expect(mocks.send).not.toHaveBeenCalled()
  })
})
