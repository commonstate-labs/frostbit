// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18548"}
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '../locales/en'
import { FB_ASSET_ID, GENESIS_ASSET_METADATA } from '../../../shared/assetMetadata.mjs'

const ethDai = GENESIS_ASSET_METADATA.find(a => a.metadata.icon_asset === 'ETH.DAI')!.address
const ethUsdt = GENESIS_ASSET_METADATA.find(a => a.metadata.icon_asset === 'ETH.USDT')!.address
const fbUsdtPair = `${FB_ASSET_ID}_${ethUsdt}`
const btcPair = `BTC_${ethDai}`

const mocks = vi.hoisted(() => ({
  fetchOracleMarkets: vi.fn(),
  pairs: vi.fn(),
  restore: vi.fn(),
  klines: vi.fn(),
  address: vi.fn(),
  closedPositions: vi.fn(),
}))

vi.mock('../api', () => ({
  fetchOracleMarkets: mocks.fetchOracleMarkets,
  fetchMarketDepth: async (...args: unknown[]) => ({ ...await mocks.pairs(...args), group: 'ETH.DAI', assets: [], coverage: 'partial', sample_minutes: 1 }),
  fetchMarketSearch: mocks.pairs,
  fetchMarketOrientation: mocks.restore,
  fetchKLines: mocks.klines,
  fetchAddress: mocks.address,
  fetchClosedFuturePositionsPage: mocks.closedPositions,
}))
vi.mock('../walletStore', async () => {
  const { reactive } = await import('vue')
  return { wallet: reactive({ connected: false, address: '' }), walletAvailable: () => false, sendWalletTransaction: vi.fn() }
})
vi.mock('../useTradingAssetDirectory', async () => {
  const { ref } = await import('vue')
  return { useTradingAssetDirectory: () => ({
    options: ref([]), pageTokens: ref([]), loading: ref(false), error: ref(''), resolving: ref(false),
    selectionError: ref(''), pageNumber: ref(1), hasPrevious: ref(false), nextCursor: ref(''),
    retry: vi.fn(), previous: vi.fn(), next: vi.fn(), resolveSelection: vi.fn(),
  }) }
})
vi.mock('./KLineChart.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./AssetPairIcon.vue', () => ({ default: { template: '<span />' } }))
vi.mock('./TradingAssetPairPicker.vue', () => ({ default: { template: '<div />' } }))

class MockSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  readyState = MockSocket.OPEN
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  onmessage: (() => void) | null = null
  send() {}
  close() { this.readyState = MockSocket.CLOSED }
}

const mkMarket = (protection: string, sessionMode = 'ORACLE_SESSION_NORMAL') => ({
  markets: [{
    pair: btcPair, base_code: 'BTC', quote_token: ethDai, feed_id: 'CRYPTO_BTC_USDT',
    status: 'ORACLE_MARKET_ACTIVE', session_mode: sessionMode, protection,
    max_leverage: 20, mm_rate_bps: 250, oi_cap: '', long_oi: '0', short_oi: '0',
    insurance_floor: '0', insurance_oi_bps: 0, insurance_balance: '0',
    mark_price: '50000000000000000000000', contract_multiplier_num: '1', contract_multiplier_den: '1',
    halted_by_gov: false, is_24x7: true,
  }],
})

let app: App | undefined
let root: HTMLDivElement
const flush = async () => { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
const stripText = () => root.querySelector('.oracle-status-strip')?.textContent?.trim() || ''

async function mountPanel() {
  const { default: FuturesPanel } = await import('./FuturesPanel.vue')
  const props = reactive({ nodes: ['node-1:6000', 'node-2:6000'], defaultNode: 'node-1:6000' })
  root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(FuturesPanel, props) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  await flush()
  return { props }
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.resetModules()
  vi.clearAllMocks()
  vi.stubGlobal('WebSocket', MockSocket)
  Object.defineProperty(document, 'hidden', { configurable: true, value: false })
  localStorage.clear()
  mocks.restore.mockResolvedValue({ pair: btcPair, base_token: 'BTC', quote_token: ethDai, tokens: [] })
  mocks.pairs.mockResolvedValue({ tokens: [], pairs: [{ pair: btcPair, base_token: 'BTC', quote_token: ethDai, base_symbol: 'BTC', activity: 10 }] })
  mocks.klines.mockResolvedValue({ buckets: {} })
  mocks.address.mockResolvedValue({ account: { balances: {} } })
  mocks.closedPositions.mockResolvedValue({ positions: [], has_more: false, total: 0 })
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('FuturesPanel oracle status refresh', () => {
  it('polls every 10s when visible, clears stale badge, skips hidden, preserves on failure, avoids overlapping abort, and cleans up on unmount', async () => {
    mocks.fetchOracleMarkets
      .mockResolvedValueOnce(mkMarket('ORACLE_PROTECT_FEED_STALE'))
      .mockResolvedValueOnce(mkMarket('ORACLE_PROTECT_NONE'))
      .mockRejectedValueOnce(new Error('network blip'))

    const { props } = await mountPanel()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(1)
    expect(stripText()).toContain('Oracle feed stale')

                                                              
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(2)
    expect(stripText()).not.toContain('Oracle feed stale')

                                     
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(3)
    expect(stripText()).toContain('ACTIVE')

                                                                    
    let resolveSlow!: (v: unknown) => void
    let slowSignal!: AbortSignal
    mocks.fetchOracleMarkets.mockImplementationOnce((_n: string, sig: AbortSignal) => {
      slowSignal = sig
      return new Promise(res => { resolveSlow = res })
    })
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(slowSignal.aborted).toBe(false)
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(4)
    resolveSlow(mkMarket('ORACLE_PROTECT_NONE'))
    await flush()

                                                                           
    Object.defineProperty(document, 'hidden', { configurable: true, value: true })
    document.dispatchEvent(new Event('visibilitychange'))
    mocks.fetchOracleMarkets.mockResolvedValueOnce(mkMarket('ORACLE_PROTECT_FEED_STALE'))
    await vi.advanceTimersByTimeAsync(15_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(4)

    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
    document.dispatchEvent(new Event('visibilitychange'))
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(5)
    expect(stripText()).toContain('Oracle feed stale')

                                                                                   
    let resolveOld!: (v: unknown) => void
    let oldSig!: AbortSignal
    let resolveNew!: (v: unknown) => void
    mocks.fetchOracleMarkets
      .mockImplementationOnce((_n: string, sig: AbortSignal) => {
        oldSig = sig
        return new Promise(res => { resolveOld = res })
      })
      .mockImplementationOnce(() => new Promise(res => { resolveNew = res }))
    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(6)
    props.defaultNode = 'node-2:6000'
    await flush()
    expect(oldSig.aborted).toBe(true)
    expect(stripText()).not.toContain('ACTIVE')
    expect(stripText()).not.toContain('Oracle feed stale')
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(7)
    resolveOld(mkMarket('ORACLE_PROTECT_FEED_STALE'))
    await flush()
    expect(stripText()).not.toContain('Oracle feed stale')
    expect(stripText()).not.toContain('ACTIVE')
    resolveNew(mkMarket('ORACLE_PROTECT_NONE'))
    await flush()
    expect(stripText()).toContain('ACTIVE')
    expect(stripText()).not.toContain('Oracle feed stale')

                                  
    const beforeUnmount = mocks.fetchOracleMarkets.mock.calls.length
    app?.unmount()
    app = undefined
    await vi.advanceTimersByTimeAsync(30_000)
    await flush()
    expect(mocks.fetchOracleMarkets).toHaveBeenCalledTimes(beforeUnmount)
  })

  it('waits for oracle markets before auto-selecting and replaces stale FB perpetual pairs with BTC / ETH.DAI', async () => {
    mocks.pairs.mockResolvedValue({
      tokens: [],
      pairs: [{ pair: fbUsdtPair, base_token: FB_ASSET_ID, quote_token: ethUsdt, base_symbol: 'FB', activity: 100 }],
    })
    let resolveOracle!: (v: unknown) => void
    mocks.fetchOracleMarkets.mockImplementationOnce(() => new Promise(res => { resolveOracle = res }))

    await mountPanel()
    expect(localStorage.getItem('dex.futures.selectedPair')).toBeNull()
    expect(root.querySelector('.pair-current')?.getAttribute('title')).toBe('')

    resolveOracle({
      markets: [
        { ...mkMarket('ORACLE_PROTECT_NONE').markets[0], pair: `AAVE_${ethDai}`, base_code: 'AAVE', feed_id: 'CRYPTO_AAVE_USDT' },
        mkMarket('ORACLE_PROTECT_NONE').markets[0],
      ],
    })
    await flush()
    expect(root.querySelector('.pair-current')?.getAttribute('title')).toBe(btcPair)
    expect(localStorage.getItem('dex.futures.selectedPair')).toBe(btcPair)

    app?.unmount()
    app = undefined
    root.remove()

    localStorage.setItem('dex.futures.selectedPair', fbUsdtPair)
    mocks.restore.mockResolvedValueOnce({ pair: fbUsdtPair, base_token: FB_ASSET_ID, quote_token: ethUsdt, tokens: [] })
    mocks.fetchOracleMarkets.mockResolvedValueOnce({
      markets: [
        { ...mkMarket('ORACLE_PROTECT_NONE').markets[0], pair: `AAVE_${ethDai}`, base_code: 'AAVE', feed_id: 'CRYPTO_AAVE_USDT' },
        mkMarket('ORACLE_PROTECT_NONE').markets[0],
      ],
    })
    await mountPanel()
    expect(root.querySelector('.pair-current')?.getAttribute('title')).toBe(btcPair)
    expect(localStorage.getItem('dex.futures.selectedPair')).toBe(btcPair)
  })
})
