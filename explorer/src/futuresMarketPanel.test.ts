// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18548"}
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'

const mocks = vi.hoisted(() => ({ pairs: vi.fn(), restore: vi.fn(), klines: vi.fn(), address: vi.fn(), closedPositions: vi.fn() }))
vi.mock('./api', () => ({
  fetchMarketDepth: async (...args: unknown[]) => ({ ...await mocks.pairs(...args), group: 'FB', assets: [{ asset_id: 'FB', label: 'FB', source: 'Frostbit' }], coverage: 'partial', sample_minutes: 1 }),
  fetchMarketSearch: mocks.pairs,
  fetchMarketOrientation: mocks.restore,
  fetchKLines: mocks.klines, fetchAddress: mocks.address, fetchClosedFuturePositionsPage: mocks.closedPositions,
}))
vi.mock('./walletStore', async () => {
  const { reactive } = await import('vue')
  return { wallet: reactive({ connected: true, address: '0x1111111111111111111111111111111111111111' }), walletAvailable: () => true, sendWalletTransaction: vi.fn() }
})
vi.mock('./useTradingAssetDirectory', async () => {
  const { ref } = await import('vue')
  return { useTradingAssetDirectory: () => ({
    options: ref([]), pageTokens: ref([]), loading: ref(false), error: ref(''), resolving: ref(false),
    selectionError: ref(''), pageNumber: ref(1), hasPrevious: ref(false), nextCursor: ref(''),
    retry: vi.fn(), previous: vi.fn(), next: vi.fn(), resolveSelection: vi.fn(),
  }) }
})
vi.mock('./components/KLineChart.vue', () => ({ default: { template: '<div data-testid="kline-chart" />' } }))
vi.mock('./components/AssetPairIcon.vue', () => ({ default: { template: '<span />' } }))
vi.mock('./components/TradingAssetPairPicker.vue', () => ({ default: { template: '<div />' } }))

type Subscription = { action: string; topic: string; params: Record<string, string> }
class MarketSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  static instances: MarketSocket[] = []
  readyState = MarketSocket.CONNECTING
  sent: Subscription[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  constructor(readonly url: string) { MarketSocket.instances.push(this) }
  open() { this.readyState = MarketSocket.OPEN; this.onopen?.() }
  close() { this.readyState = MarketSocket.CLOSED; this.onclose?.() }
  send(raw: string) {
    const message = JSON.parse(raw) as Subscription
    this.sent.push(message)
    if (message.action !== 'sub' || message.topic === 'futures') return
                                                                              
                                                                                 
    queueMicrotask(() => this.onmessage?.({ data: JSON.stringify({ topic: message.topic, data: {
      request_id: message.params.request_id, positions: [], orders: [], has_more: false, total: 0,
      account: { address: message.params.address, balances: {} },
    } }) }))
  }
  push(data: unknown) { this.onmessage?.({ data: JSON.stringify({ topic: 'futures', data }) }) }
  subscriptions(topic = 'futures') { return this.sent.filter(message => message.action === 'sub' && message.topic === topic) }
}

const firstPair = 'FB_USDT'
const secondPair = 'BTC_USDT'
const firstNode = 'node-1:6000'
let app: App | undefined
let root: HTMLDivElement
async function flush() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
const payload = (node = firstNode, pair = firstPair, values: Record<string, unknown> = {}) => ({
  node, pair,
  market: { pair, mark_price: '50000000', spot_price: '40000000', future_price: '50000000', funding_rate_bps: '5', insurance_fund: '700000000',
    settled_funding_rate_bps: '-2', cumulative_long: '12', cumulative_short: '-12', last_funding_height: 100, next_funding_height: 110, ...values },
  orderbook: { pair, bids: [], asks: [] }, trades: [],
})
const marketText = () => Array.from(root.querySelectorAll('.market-inline .mi-val')).map(element => element.textContent?.trim())
const last = <T,>(items: T[]): T => items[items.length - 1]!
const refresh = () => root.querySelector<HTMLButtonElement>('.refresh-orb')!
async function mount() {
  const { registerAssetDecimals } = await import('./utils')
  for (const token of ['FB', 'USDT', 'BTC']) registerAssetDecimals(token, 8, true)
  const { default: FuturesPanel } = await import('./components/FuturesPanel.vue')
  const props = reactive({ nodes: [firstNode, 'node-2:6000'], defaultNode: firstNode })
  root = document.createElement('div'); document.body.append(root)
  app = createApp({ render: () => h(FuturesPanel, props) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root); await flush()
  const socket = last(MarketSocket.instances)
  socket.open(); await flush()
  return { socket, props }
}

beforeEach(() => {
  vi.useFakeTimers(); vi.resetModules(); vi.clearAllMocks()
  vi.stubGlobal('WebSocket', MarketSocket)
  MarketSocket.instances = []; localStorage.clear()
  mocks.restore.mockImplementation(async (_node, base, quote) => ({ pair: base + '_' + quote, base_token: base, quote_token: quote, tokens: [] }))
  mocks.pairs.mockResolvedValue({ tokens: [], pairs: [
    { pair: firstPair, base_token: 'FB', quote_token: 'USDT', base_symbol: 'FB', activity: 10 },
    { pair: secondPair, base_token: 'BTC', quote_token: 'USDT', base_symbol: 'BTC', activity: 1 },
  ] })
  mocks.klines.mockResolvedValue({ buckets: { '1m': [{ start_height: 1, last_trade_height: 1, open: '50000000', high: '50000000', low: '50000000', close: '50000000' }] } })
  mocks.address.mockResolvedValue({ account: { balances: {} } })
})
afterEach(() => {
  app?.unmount(); app = undefined; root?.remove()
  vi.clearAllTimers(); vi.useRealTimers(); vi.unstubAllGlobals()
})

describe('futures header subscription lifecycle', () => {
  it('keeps live prices without polling the full directory or restarting subscriptions', async () => {
    const { socket } = await mount()
    expect(marketText()).toEqual(['--', '--', '--', '--', '--'])
    socket.push(payload()); await flush()
    const successful = marketText()
    expect(successful[0]).toBe('0.500')
    expect(refresh().disabled).toBe(false)
    const walletRequests = socket.sent.filter(message => message.action === 'sub' && message.topic !== 'futures').length
    const addressRequests = mocks.address.mock.calls.length
    for (let i = 0; i < 5; i++) {
      await vi.advanceTimersByTimeAsync(5000); await flush()
      expect(marketText()).toEqual(successful)
      expect(refresh().disabled).toBe(false)
    }
    expect(mocks.pairs).toHaveBeenCalledTimes(1)
    expect(socket.subscriptions()).toHaveLength(1)
    expect(mocks.klines).toHaveBeenCalledTimes(1)
    expect(socket.sent.filter(message => message.action === 'sub' && message.topic !== 'futures')).toHaveLength(walletRequests)
    expect(mocks.address).toHaveBeenCalledTimes(addressRequests)
  })

  it('times out at 15 seconds without waiting for another directory request', async () => {
    const { socket } = await mount()
    await vi.advanceTimersByTimeAsync(14_999); await flush()
    expect(refresh().disabled).toBe(true)
    expect(root.textContent).not.toContain('Futures market request timed out')
    await vi.advanceTimersByTimeAsync(1); await flush()
    expect(refresh().disabled).toBe(false)
    expect(root.textContent).toContain('Futures market request timed out')
    await vi.advanceTimersByTimeAsync(10_000); await flush()
    expect(socket.subscriptions()).toHaveLength(1)
    expect(mocks.pairs).toHaveBeenCalledTimes(1)
    expect(marketText()).toEqual(['--', '--', '--', '--', '--'])
    socket.push(payload()); await flush()
    expect(marketText()[0]).toBe('0.500')
    expect(root.textContent).not.toContain('Futures market request timed out')
  })

  it('forces a real same-context refresh while retaining the snapshot and K-line schedule', async () => {
    const { socket } = await mount()
    socket.push(payload()); await flush()
    const successful = marketText()
    socket.push({ ...payload(), market: { error: 'market temporarily unavailable' } }); await flush()
    expect(root.textContent).toContain('market temporarily unavailable')
    expect(marketText()).toEqual(successful)
    refresh().click(); await flush()
    expect(socket.subscriptions()).toHaveLength(2)
    expect(socket.subscriptions()[1].params).toEqual(socket.subscriptions()[0].params)
    expect(mocks.klines).toHaveBeenCalledTimes(1)
    expect(marketText()).toEqual(successful)
    expect(root.textContent).not.toContain('market temporarily unavailable')
    expect(refresh().disabled).toBe(true)
    await vi.advanceTimersByTimeAsync(15_000); await flush()
    expect(root.textContent).toContain('Futures market request timed out')
    expect(marketText()).toEqual(successful)
    expect(refresh().disabled).toBe(false)
  })

  it('renders genuine zero separately from absent optional market fields', async () => {
    const { socket } = await mount()
    socket.push(payload(firstNode, firstPair, { mark_price: '0', spot_price: '0', insurance_fund: '0', funding_rate_bps: '0', settled_funding_rate_bps: '0', cumulative_long: '0', cumulative_short: '0', last_funding_height: 0, next_funding_height: 0 }))
    await flush()
    expect(marketText()).toEqual(['0.000', '0.000', '0.0000%', '0.0000%', '0.000'])
    expect(root.querySelector('.market-inline')?.textContent).toContain('#0')
    socket.push(payload(firstNode, firstPair, { settled_funding_rate_bps: undefined, cumulative_long: undefined, cumulative_short: undefined, last_funding_height: undefined, next_funding_height: undefined }))
    await flush()
    expect(marketText()[2]).toBe('--')
    expect(root.querySelector('.market-inline')?.textContent).toContain('#--')
  })

  it.each(['0', '000', undefined, '', 'bad', '-1', '1.5', 1])('does not confirm funding using unavailable perpetual price %j', async futurePrice => {
    const { socket } = await mount()
    const unconfirmed = { future_price: futurePrice, funding_rate_bps: '0', settled_funding_rate_bps: '0', cumulative_long: '0', cumulative_short: '0', last_funding_height: 30, next_funding_height: 40 }
    socket.push(payload(firstNode, firstPair, unconfirmed)); await flush()
    expect(marketText()).toEqual(['0.500', '0.400', '--', '--', '7.000'])
    const notice = root.querySelector('.funding-availability-notice')?.textContent
    expect(notice).toContain('No usable perpetual trade price is available')
    expect(notice).toContain('cannot currently be confirmed')
    const header = root.querySelector('.market-inline')!
    expect(header.textContent).not.toContain('#30')
    expect(header.textContent).not.toContain('#40')
    expect(header.textContent).not.toContain('0.0000%')
    const titles = Array.from(header.querySelectorAll('[title]')).map(element => element.getAttribute('title')).join('\n')
    expect(titles).toContain('cannot currently be confirmed')
    expect(titles).not.toContain('#30')
    expect(titles).not.toContain('#40')
    expect(root.querySelector('.place-order-section .summary-row')).toBeNull()
    for (const field of Array.from(root.querySelectorAll<HTMLInputElement>('.order-fields .input-with-action input, .order-fields input[inputmode="decimal"]'))) {
      field.value = '1'
      field.dispatchEvent(new Event('input'))
    }
    await flush()
    const summary = Array.from(root.querySelectorAll('.summary-row')).find(element => element.textContent?.includes('Predicted Funding'))!
    expect(summary.textContent).toContain('--')
    expect(summary.textContent).not.toContain('Flat')
    socket.push(payload(firstNode, firstPair, { ...unconfirmed, future_price: '50000000' })); await flush()
    expect(marketText()).toEqual(['0.500', '0.400', '0.0000%', '0.0000%', '7.000'])
    expect(header.textContent).toContain('#30')
    expect(header.textContent).toContain('#40')
    expect(root.querySelector('.funding-availability-notice')).toBeNull()
    expect(summary.textContent).toContain('Flat')
  })

  it('guards only position predictions and preserves actual settled and pending funding', async () => {
    const { socket } = await mount()
    socket.push(payload(firstNode, firstPair, { future_price: '0', funding_rate_bps: '0', last_funding_height: 30, next_funding_height: 40 }))
    socket.onmessage?.({ data: JSON.stringify({ topic: 'my_positions', data: {
      request_id: last(socket.subscriptions('my_positions')).params.request_id,
      positions: [{ position_id: 'live-position', owner: '0x1111111111111111111111111111111111111111', pair: firstPair,
        side: 'LONG', entry_price: '50000000', quantity: '100000000', margin: '100000000', status: 'OPEN', open_height: 1,
        settled_funding: '100000000', last_settled_funding: '200000000', pending_funding: '300000000', adl_withheld_pnl: '0' }],
    } }) }); await flush()
    const cell = (label: string) => Array.from(root.querySelectorAll('.pos-cell')).find(element => element.querySelector('.pos-cell-label')?.textContent === label)!
    const predicted = cell(en.futures.positions.predictedFunding)
    expect(predicted.querySelector('.pos-cell-value')?.textContent).toBe('--')
    expect(predicted.getAttribute('title')).toContain('cannot currently be confirmed')
    expect(predicted.getAttribute('title')).not.toContain('#40')
    const settled = cell(en.futures.positions.settledFunding).querySelector('.pos-cell-value')?.textContent
    const lastSettled = cell(en.futures.positions.lastSettledFunding).querySelector('.pos-cell-value')?.textContent
    expect(settled).toBe('+1.000')
    expect(lastSettled).toBe('+2.000')
    expect(root.textContent).toContain('Pending Funding +3.000')
    socket.push(payload(firstNode, firstPair, { future_price: '50000000', funding_rate_bps: '0' })); await flush()
    expect(predicted.querySelector('.pos-cell-value')?.textContent).toBe('0.000')
    expect(cell(en.futures.positions.settledFunding).querySelector('.pos-cell-value')?.textContent).toBe(settled)
    expect(cell(en.futures.positions.lastSettledFunding).querySelector('.pos-cell-value')?.textContent).toBe(lastSettled)
    expect(root.textContent).toContain('Pending Funding +3.000')
  })

  it.each([null, {}, { mark_price: '-1' }, { spot_price: 'bad' }, { insurance_fund: 0 }, { funding_rate_bps: undefined }])('preserves a previous success on invalid market data %j', async invalid => {
    const { socket } = await mount()
    socket.push(payload()); await flush()
    const successful = marketText()
    socket.push({ ...payload(), market: invalid && Object.keys(invalid).length ? { ...payload().market, ...invalid } : invalid })
    await flush()
    expect(marketText()).toEqual(successful)
    expect(root.textContent).toContain('Invalid futures market response')
    expect(refresh().disabled).toBe(false)
  })

  it('shows missing data without inventing zero before any successful snapshot', async () => {
    const { socket } = await mount()
    socket.push({ node: firstNode, pair: firstPair }); await flush()
    expect(marketText()).toEqual(['--', '--', '--', '--', '--'])
    expect(root.textContent).toContain('The node did not return futures market data')
    expect(refresh().disabled).toBe(false)
  })

  it('waits for the node to validate a remembered market before subscribing', async () => {
    localStorage.setItem('dex.futures.selectedPair', secondPair)
    let finish!: () => void
    mocks.restore.mockImplementationOnce(async () => {
      await new Promise<void>(resolve => { finish = resolve })
      return { pair: secondPair, base_token: 'BTC', quote_token: 'USDT', tokens: [] }
    })
    const { socket } = await mount()
    expect(socket.subscriptions()).toHaveLength(0)
    expect(root.querySelector('[data-view="hot"]')?.getAttribute('aria-pressed')).toBe('true')
    expect(mocks.pairs.mock.calls[0].slice(0, 2)).toEqual(['future', firstNode])
    finish()
    await flush()
    expect(socket.subscriptions().map(s => s.params.pair)).toEqual([secondPair])
    const toggle = root.querySelector<HTMLButtonElement>('.pair-display')!
    toggle.click()
    await flush()
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(root.querySelector<HTMLElement>('#future-market-discovery')?.style.display).toBe('none')
    toggle.click()
    await flush()
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(socket.subscriptions()).toHaveLength(1)
  })

  it('selects the ranked contract when the remembered pair is unavailable', async () => {
    localStorage.setItem('dex.futures.selectedPair', secondPair)
    mocks.restore.mockRejectedValueOnce(new Error('Asset no longer on this network'))
    const { socket } = await mount()
    expect(socket.subscriptions().map(s => s.params.pair)).toEqual([firstPair])
  })

  it('rejects an old pair, an old node with the same pair, and unattributed legacy replies', async () => {
    const { socket, props } = await mount()
    socket.push(payload()); await flush()
    root.querySelector<HTMLButtonElement>('[data-view="search"]')!.click(); await flush()
    const pairOption = root.querySelector<HTMLButtonElement>(`[data-pair="${secondPair}"]`)!
    pairOption.click(); await flush()
    expect(last(socket.subscriptions()).params).toEqual({ node: firstNode, pair: secondPair, optimistic: '1' })
    socket.push(payload()); socket.push({ ...payload(firstNode, secondPair), node: undefined }); await flush()
    expect(marketText()[0]).toBe('--'); expect(refresh().disabled).toBe(true)
    socket.push(payload(firstNode, secondPair)); await flush()
    expect(marketText()[0]).toBe('0.500')
    props.defaultNode = 'node-2:6000'; await flush()
    expect(last(socket.subscriptions()).params).toEqual({ node: 'node-2:6000', pair: secondPair, optimistic: '1' })
    socket.push(payload(firstNode, secondPair)); await flush()
    expect(marketText()[0]).toBe('--'); expect(refresh().disabled).toBe(true)
    socket.push(payload('node-2:6000', secondPair)); await flush()
    expect(marketText()[0]).toBe('0.500'); expect(refresh().disabled).toBe(false)
  })

  it('retains the snapshot across disconnect and waits once for transport replay on reconnect', async () => {
    const { socket } = await mount()
    socket.push(payload()); await flush()
    const successful = marketText()
    socket.close(); await flush()
    expect(marketText()).toEqual(successful)
    expect(root.textContent).toContain('Market connection lost; reconnecting')
    expect(refresh().disabled).toBe(false)
    await vi.advanceTimersByTimeAsync(1500)
    const reconnected = last(MarketSocket.instances)
    expect(reconnected).not.toBe(socket)
    reconnected.open(); await flush()
    expect(reconnected.subscriptions()).toHaveLength(1)
    expect(marketText()).toEqual(successful)
    expect(refresh().disabled).toBe(true)
    socket.push(payload(firstNode, firstPair, { mark_price: '99900000000' })); await flush()
    expect(marketText()).toEqual(successful)
    reconnected.push(payload()); await flush()
    expect(refresh().disabled).toBe(false)
  })

  it('cleans all component timers and subscriptions on unmount', async () => {
    const { socket } = await mount()
    app!.unmount(); app = undefined; await flush()
    expect(socket.sent).toContainEqual({ action: 'unsub', topic: 'futures' })
    const calls = { pairs: mocks.pairs.mock.calls.length, klines: mocks.klines.mock.calls.length, socket: socket.sent.length }
    await vi.advanceTimersByTimeAsync(30_000); await flush()
    expect(mocks.pairs).toHaveBeenCalledTimes(calls.pairs)
    expect(mocks.klines).toHaveBeenCalledTimes(calls.klines)
    expect(socket.sent).toHaveLength(calls.socket)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('explains perpetual header metrics and position funding in plain language', async () => {
    const { socket } = await mount()
    socket.push(payload(firstNode, firstPair, {
      future_price: '50597096',
      spot_ema: '50251509',
      future_ema: '50597096',
      funding_rate_bps: '68',
      settled_funding_rate_bps: '69',
      last_funding_height: 2536,
      next_funding_height: 2546,
      funding_interval: 10,
      cumulative_long: '12',
      cumulative_short: '12',
    }))
    socket.onmessage?.({ data: JSON.stringify({ topic: 'my_positions', data: {
      request_id: last(socket.subscriptions('my_positions')).params.request_id,
      positions: [{
        position_id: 'plain-pos', owner: '0x1111111111111111111111111111111111111111', pair: firstPair,
        side: 'LONG', entry_price: '50000000', quantity: '150000000', margin: '100000000', status: 'OPEN', open_height: 1,
        settled_funding: '100000000', last_settled_funding: '200000000', pending_funding: '-50000000', adl_withheld_pnl: '0',
      }],
    } }) })
    await flush()

    const items = Array.from(root.querySelectorAll('.market-inline .mi-item')).map(el => el.getAttribute('title') || '')
    expect(items).toHaveLength(5)
    expect(items[0]).toContain('median')
    expect(items[0]).not.toContain('Spot + EMA')
    expect(items[1]).toContain('spot market')
    expect(items[2]).toContain('#2536')
    expect(items[2]).not.toContain('clamp(')
    expect(items[2]).not.toContain('futEMA')
    expect(items[3]).toContain('#2546')
    expect(items[3]).not.toContain('futEMA')
    expect(items[4]).toContain('safety pool')
    expect(items[4]).not.toBe('USDT')
    expect(root.querySelector('.market-inline')?.textContent).not.toContain('L +12')

    const predicted = Array.from(root.querySelectorAll('.pos-cell')).find(
      element => element.querySelector('.pos-cell-label')?.textContent === en.futures.positions.predictedFunding,
    )!
    const predTip = predicted.getAttribute('title') || ''
    expect(predTip).toContain('1.5')
    expect(predTip).not.toContain('150000000')
    expect(predTip).not.toContain('notional = qty')
    expect(root.querySelector('.risk-meta span:last-child')?.getAttribute('title')).toContain('liquidation')
  })
})
