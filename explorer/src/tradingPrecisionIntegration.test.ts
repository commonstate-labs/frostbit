// @vitest-environment happy-dom

import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import TradingPanel from './components/TradingPanel.vue'
import FuturesPanel from './components/FuturesPanel.vue'
import { fetchTokens } from './api'
import { subscribe } from './useWebSocket'
import { walletActionFields, local20WalletActionTypedData } from './local20WalletActions'
import { GENESIS_ASSET_METADATA, saveAssetMetadata } from './assetMetadata'
import { clearDecimals, fmtAmt, toPairPriceRaw, toRawAmt } from './utils'
import en from './locales/en'
import zh from './locales/zh'

const node = '127.0.0.1:16003'
const ethUsdt = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.USDT')!
const ethDai = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.DAI')!
const bnbUsdt = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'BNB.USDT')!
const mocks = vi.hoisted(() => ({
  address: '0x1111111111111111111111111111111111111111', connected: true, send: vi.fn(),
}))
vi.mock('./walletStore', () => ({
  wallet: { get address() { return mocks.connected ? mocks.address : '' }, get connected() { return mocks.connected } },
  walletAvailable: () => mocks.connected,
  sendWalletTransaction: mocks.send,
}))
vi.mock('./useWebSocket', () => ({
  useWebSocket: () => ({ connected: ref(true) }),
  subscribe: vi.fn(), unsubscribe: vi.fn(), refreshSubscription: vi.fn(),
  createSubscriptionTimeout: () => ({ restart: vi.fn(), clear: vi.fn() }),
}))
vi.mock('./components/KLineChart.vue', () => ({ default: { render: () => null } }))

let app: App<Element> | undefined
let root: HTMLDivElement | undefined
let tokens: Array<{ address: string, native_chain?: string, native_contract?: string }>
let balances: Record<string, { balance: string }>
let requests: URL[]

beforeEach(() => {
  vi.useFakeTimers()
  clearDecimals()
  localStorage.clear()
  mocks.connected = true
  mocks.send.mockReset().mockResolvedValue({ txId: 'mock-only-order' })
  vi.mocked(subscribe).mockClear()
  tokens = GENESIS_ASSET_METADATA.map(({ address, native_chain, native_contract }) => ({ address, native_chain, native_contract }))
  balances = { [FB_ASSET_ID]: { balance: '1787997000' }, [ethUsdt.address]: { balance: '17879970' } }
  requests = []
                                                                             
                                                                               
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = new URL(input, 'http://localhost')
    requests.push(url)
    let response: unknown
    if (url.pathname === '/api/tokens') {
      const addresses = url.searchParams.get('addresses')?.split(',')
      response = { tokens: addresses ? tokens.filter(token => addresses.includes(token.address)) : tokens }
    } else if (url.pathname === '/api/market/orientation') {
      const base = url.searchParams.get('asset_a')!
      const quote = url.searchParams.get('asset_b')!
      response = {
        pair: `${base}_${quote}`, base_token: base, quote_token: quote,
        tokens: [tokens.find(token => token.address === base), tokens.find(token => token.address === quote)],
      }
    } else if ((url.pathname === '/api/spot/markets/hot' || url.pathname === '/api/future/markets/hot')) response = {
      assets: [{ asset_id: FB_ASSET_ID, label: 'FB', source: 'Frostbit', decimals: 8 }], group: FB_ASSET_ID,
      pairs: [], tokens: [], window_minutes: 1440, band_percent: 5, coverage: 'unavailable', sample_minutes: 0,
    }
    else if (url.pathname === '/api/tradingpairs' || url.pathname === '/api/spot/markets/search' || url.pathname === '/api/future/markets/search') response = { pairs: [], tokens: [] }
    else if (url.pathname === '/api/address') response = { account: { address: mocks.address, balances } }
    else if (url.pathname.endsWith('/klines')) response = { klines: [] }
    else throw new Error(`Unexpected test request: ${url.pathname}`)
    return new Response(JSON.stringify(response), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})

it('finds the same source contract on distinct networks beyond the loaded market page', async () => {
  const contract = '0x' + 'a1'.repeat(20)
  const registry = ['eth', 'bnb'].map((chain, index) => ({
    address: '0x' + [1, 56][index].toString(16).padStart(24, '0') + contract.slice(2),
    native_chain: chain, native_contract: contract, symbol: 'SAME', type: 'bridged',
  }))
  const existingFetch = globalThis.fetch
  const queried: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, options?: RequestInit) => {
    const url = new URL(input, 'http://localhost')
    if (url.pathname !== '/api/token') return existingFetch(input, options)
    expect(url.searchParams.get('native_contract')).toBe(contract)
    const chain = url.searchParams.get('native_chain')!
    queried.push(chain)
    const token = registry.find(record => record.native_chain === chain)
    return new Response(JSON.stringify(token ? { token } : { error: 'Unknown token' }))
  }))
  const element = await mount(TradingPanel)
  ;(element.querySelector<HTMLButtonElement>('[data-view="custom"]') ?? element.querySelector<HTMLButtonElement>('.pair-display'))!.click()
  await flush()
  const button = element.querySelector<HTMLButtonElement>('.custom-pair-builder button[aria-label^="Quote asset"]')!
  button.click()
  await flush()
  const field = element.querySelector<HTMLInputElement>('input[role="combobox"]')!
  field.value = contract
  field.dispatchEvent(new Event('input'))
  await flush()
  expect(queried.sort()).toEqual(['arb', 'base', 'bnb', 'eth'])
  expect(Array.from(element.querySelectorAll('[role="option"]')).map(option => option.getAttribute('data-value')).sort()).toEqual(registry.map(token => token.address).sort())
  field.value = 'bnb:' + contract
  field.dispatchEvent(new Event('input'))
  await flush()
  expect(queried[queried.length - 1]).toBe('bnb')
  expect(Array.from(element.querySelectorAll('[role="option"]')).map(option => option.getAttribute('data-value'))).toEqual([registry[1].address])
})

afterEach(() => {
  app?.unmount()
  root?.remove()
  app = undefined
  root = undefined
  clearDecimals()
  vi.unstubAllGlobals()
  vi.clearAllTimers()
  vi.useRealTimers()
})

async function flush() {
  for (let i = 0; i < 20; i++) { await Promise.resolve(); await nextTick() }
}

async function mount(panel: typeof TradingPanel | typeof FuturesPanel, locale = 'en') {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(panel, { nodes: [node], defaultNode: node }) })
  app.use(createI18n({ legacy: false, locale, messages: { en, zh } }))
  app.mount(root)
  await flush()
  return root
}

async function openPair(element: HTMLElement, base = FB_ASSET_ID, quote = ethUsdt.address) {
  ;(element.querySelector<HTMLButtonElement>('[data-view="custom"]') ?? element.querySelector<HTMLButtonElement>('.pair-display'))!.click()
  await flush()
  for (const [role, id] of [['Base asset', base], ['Quote asset', quote]]) {
    const button = element.querySelector<HTMLButtonElement>(`.custom-pair-builder button[aria-label^="${role}"]`)!
    button.click()
    await flush()
    const option = element.querySelector<HTMLElement>(`.custom-pair-builder [role="option"][data-value="${id}"]`)
    expect(option).not.toBeNull()
    option!.click()
    await flush()
  }
  element.querySelector<HTMLButtonElement>('.custom-pair-open')!.click()
  await flush()
  expect(element.querySelector('.pair-current')?.getAttribute('title')).toBe(`${base}_${quote}`)
}

it('collapses and reopens the spot market selector without changing the pair or search', async () => {
  const element = await mount(TradingPanel)
  await openPair(element)
  const toggle = element.querySelector<HTMLButtonElement>('.pair-display')!
  const panel = element.querySelector<HTMLElement>('.discovery')!
  expect(toggle.getAttribute('aria-controls')).toBe(panel.id)
  expect(toggle.getAttribute('aria-expanded')).toBe('true')
  expect(panel.querySelector('[data-view="hot"]')?.getAttribute('aria-pressed')).toBe('true')

  panel.querySelector<HTMLButtonElement>('[data-view="search"]')!.click()
  await flush()
  const input = panel.querySelector<HTMLInputElement>('input[type="search"]')!
  input.value = 'USDT'
  input.dispatchEvent(new Event('input'))
  await vi.advanceTimersByTimeAsync(180)
  await flush()
  const requestCount = requests.length
  const subscriptionCount = vi.mocked(subscribe).mock.calls.length

  toggle.click()
  await nextTick()
  expect(toggle.getAttribute('aria-expanded')).toBe('false')
  expect(toggle.querySelector('.chevron')?.classList.contains('rotated')).toBe(false)
  expect(getComputedStyle(panel).display).toBe('none')

  toggle.click()
  await nextTick()
  expect(toggle.getAttribute('aria-expanded')).toBe('true')
  expect(toggle.querySelector('.chevron')?.classList.contains('rotated')).toBe(true)
  expect(getComputedStyle(panel).display).not.toBe('none')
  expect(panel.querySelector<HTMLInputElement>('input[type="search"]')?.value).toBe('USDT')
  expect(toggle.querySelector('.pair-current')?.getAttribute('title')).toBe(`${FB_ASSET_ID}_${ethUsdt.address}`)
  expect(requests).toHaveLength(requestCount)
  expect(vi.mocked(subscribe).mock.calls).toHaveLength(subscriptionCount)
})

async function enterOrder(element: HTMLElement, side: 'buy' | 'sell' = 'sell') {
  element.querySelector<HTMLButtonElement>(`.side-btn.${side}`)!.click()
  const fields = element.querySelectorAll<HTMLInputElement>('.order-fields .o-input')
  for (const [index, value] of ['2', '1'].entries()) {
    fields[index].value = value
    fields[index].dispatchEvent(new Event('input'))
  }
  await flush()
}

function summary(element: HTMLElement, label: string) {
  return Array.from(element.querySelectorAll('.summary-row')).find(row => row.querySelector('span')?.textContent === label)?.querySelector('b')?.textContent
}

it.each([
  [TradingPanel, 'my_orders', 'Order'],
  [FuturesPanel, 'my_future_orders', 'FutureOrder'],
] as const)('labels %s orders from their signed type and gives liquidations no TX link', async (panel, topic, txType) => {
  const visibility = new Map<Element, (visible: boolean) => void>()
  vi.stubGlobal('IntersectionObserver', class {
    constructor(private callback: (entries: unknown[]) => void) {}
    observe(el: Element) { visibility.set(el, visible => this.callback([{ target: el, isIntersecting: visible }])) }
    unobserve(el: Element) { visibility.delete(el) }
    disconnect() {}
  })
  const originalFetch = fetch
  const lookups: string[] = []
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://localhost')
    if (url.pathname !== '/api/tx') return originalFetch(input, init)
    const tx_id = url.searchParams.get('tx_id') || JSON.parse(String(init?.body)).tx_id
    lookups.push(tx_id)
    const detail = tx_id === 'pruned' ? { indexed_summary: true } : { details: { is_market: tx_id === 'market' } }
    return new Response(JSON.stringify({ transaction: { tx_id, tx_type: txType, ...detail } }))
  })
  const element = await mount(panel, 'zh')
  element.querySelectorAll<HTMLButtonElement>('.mo-tab')[2].click()
  await flush()
  const sub = vi.mocked(subscribe).mock.calls.find(([name, params]) => name === topic && 'status' in params && params.status === 'all')
  expect(sub).toBeDefined()
  const ids = ['open', 'market', 'limit', 'pruned', ...(txType === 'FutureOrder' ? ['liq_ob_position'] : ['zero'])]
  const orders = ids.map(order_id => ({
    order_id, side: 'buy', price: order_id === 'zero' ? '0' : '2000000', amount: '3', filled_base: '1',
    create_height: 12, leverage: 2, status: order_id === 'open' ? 'open' : order_id.startsWith('liq_') ? 'liquidated' : 'filled',
  }))
  sub![2]({ orders })
  await flush()
  const table = element.querySelector('.my-orders-section')!
  expect(table.querySelector('h3')?.textContent).toBe('我的订单')
  const headers = Array.from(table.querySelectorAll('.mo-table-header span'), el => el.textContent)
  expect(headers).toContain('下单 TX')
  const rows = Array.from(table.querySelectorAll<HTMLElement>('.mo-row'))
  const types = () => rows.map(row => row.children[headers.indexOf('类型')].textContent)
  expect(lookups).toEqual([])
  for (const row of rows) visibility.get(row)?.(true)
  expect(lookups).toEqual(['market', 'limit'])
  await flush()
  expect(lookups).toEqual(['market', 'limit', 'pruned'])
  expect(types()).toEqual(['限价', '市价', '限价', '未知', txType === 'FutureOrder' ? '—' : '市价'])
  expect(rows[1].children[headers.indexOf('下单 TX')].getAttribute('title')).toBe('market')
  if (txType === 'FutureOrder') {
    expect(rows[4].children[headers.indexOf('下单 TX')].textContent).toBe('系统强平')
    expect(rows[4].querySelector('.mo-tx')).toBeNull()
  }
  sub![2]({ orders })
  await flush()
  for (const row of rows) visibility.get(row)?.(true)
  expect(lookups).toHaveLength(3)
})


it.each([
  [TradingPanel, 'my_orders'], [FuturesPanel, 'my_future_orders'],
] as const)('keeps later orders visible in %s and permits cancellation only after verification', async (panel, topic) => {
  const element = await mount(panel)
  element.querySelectorAll<HTMLButtonElement>('.mo-tab')[2].click()
  await flush()
  const sub = vi.mocked(subscribe).mock.calls.find(([name, params]) => name === topic && 'status' in params && params.status === 'all')
  expect(sub).toBeDefined()
  const table = element.querySelector('.my-orders-section')!
  const orders = [{ order_id: 'open', side: 'buy', status: 'open', create_height: 400, amount: '2', price: '1' }]
  const history_sync = { enabled: true, state: 'ready', gap_count: 1, last_gap_start: 292, last_gap_end: 292 }
  sub![2]({ orders, history_sync, partial: true, open_orders_unverified: true })
  await flush()
  expect(table.querySelectorAll('.mo-row')).toHaveLength(orders.length)
  expect(table.querySelector('.history-hint')?.getAttribute('title')).toContain('#292')
  expect(table.querySelector('.mo-row .mo-status')?.textContent).toBe('Unverified')
  expect(table.querySelector('.cancel-btn')).toBeNull()
  sub![2]({ orders, history_sync })
  await flush()
  expect(table.querySelector('.cancel-btn')).not.toBeNull()
  sub![2]({ orders: [], history_sync })
  await flush()
  expect(table.querySelector('.empty-trades')?.textContent).toContain('available records')
})

it.each([
  ['spot', TradingPanel, 'orderbook', 'order'],
  ['perpetual', FuturesPanel, 'futures', 'future_order'],
] as const)('quotes and signs buy and sell %s market orders using the selected book', async (_name, panel, topic, action) => {
  const element = await mount(panel)
  const pair = `${FB_ASSET_ID}_${ethUsdt.address}`
  await openPair(element)
  const [limit, market] = Array.from(element.querySelectorAll<HTMLButtonElement>('.order-type-switch button'))
  expect(limit.getAttribute('aria-pressed')).toBe('true')
  market.click()
  await flush()
  const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
  expect(submit.disabled).toBe(true)
  const push = vi.mocked(subscribe).mock.calls.find(([name, params]) => name === topic && (params as { pair?: string }).pair === pair)?.[2]
  expect(push).toBeDefined()
  const book = { pair, bids: [{ price: '1500000', amount: '100000000', filled: '0' }], asks: [{ price: '2400000', amount: '100000000', filled: '0' }] }
  const tick = { node, pair, orderbook: book, trades: [], market: {
    pair, mark_price: '2000000', spot_price: '2000000', future_price: '2000000', insurance_fund: '0', funding_rate_bps: '0', max_leverage: 100,
  } }
  push!(tick)
  await flush()
  expect(element.querySelector('.order-fields .input-with-action input')).toBeNull()
  const requestCount = requests.length
  if (action === 'future_order') {
    const amount = element.querySelector<HTMLInputElement>('.order-fields input')!
    amount.value = '0.00000049'
    amount.dispatchEvent(new Event('input'))
    await flush()
    expect(submit.disabled).toBe(true)
    amount.value = '0.00000051'
    amount.dispatchEvent(new Event('input'))
    await flush()
    expect(submit.disabled).toBe(false)
    expect(summary(element, 'Margin reserved at mark price')).toBe('0.000 ETH.USDT')
  }
  for (const side of ['BUY', 'SELL'] as const) {
    element.querySelector<HTMLButtonElement>(`.side-btn.${side.toLowerCase()}`)!.click()
    await flush()
    const amount = element.querySelector<HTMLInputElement>('.order-fields input')!
    amount.value = '2'
    amount.dispatchEvent(new Event('input'))
    await flush()
    expect(submit.disabled).toBe(false)
    expect(element.querySelector('.order-summary')!.textContent).toContain(side === 'BUY' ? '2.4' : '1.5')
    submit.click()
    await flush()
    const [target, description] = mocks.send.mock.lastCall!
    expect(target).toBe(node)
    expect(description).toMatchObject({ type: action, side, price: '0', amount: '200000000', isMarket: true })
    const typed = local20WalletActionTypedData({
      account: mocks.address, action, fields: walletActionFields(description), nonce: '0', valid_until_height: '5',
    })
    expect(typed.message).toMatchObject({ isMarket: 'true', price: '0', maxSlippageBps: '0', amount: '200000000' })
    if (action === 'future_order') expect(typed.message).toMatchObject({ isClose: 'false', leverage: '10' })
  }
  expect(requests).toHaveLength(requestCount)
  limit.click()
  await flush()
  expect(element.querySelector('.input-with-action input')).not.toBeNull()
  expect(submit.disabled).toBe(true)
})

it.each([
  ['spot', TradingPanel, 'Estimated receive before fees', { type: 'order' }],
  ['perpetual', FuturesPanel, 'Notional', { type: 'future_order', leverage: '10' }],
] as const)('prices a first %s order from registered assets with no markets or manual precision initialization', async (_name, panel, label, extra) => {
  const element = await mount(panel)
  await openPair(element)
  await enterOrder(element)
  expect(element.querySelector('.balance-strip')?.textContent).toContain(_name === 'perpetual' ? '17.880' : '17.87997')
  expect(summary(element, label)).toBe(_name === 'perpetual' ? '2.000 ETH.USDT' : '2 ETH.USDT')
  expect(element.textContent).not.toContain('Enter a valid price.')
  const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
  expect(submit.disabled).toBe(false)
  expect(mocks.send).not.toHaveBeenCalled()
  submit.click()
  await flush()
  expect(mocks.send).toHaveBeenCalledExactlyOnceWith(node, {
    ...extra, pair: `${FB_ASSET_ID}_${ethUsdt.address}`, side: 'SELL', baseToken: FB_ASSET_ID, quoteToken: ethUsdt.address,
    price: '2000000', amount: '100000000',
  })
  expect(requests.filter(url => url.pathname === '/api/tokens')).toHaveLength(1)
  expect(requests.filter(url => url.pathname === '/api/market/orientation')).toHaveLength(1)
})

it('checks the matching spot anchor before signing the first perpetual limit order', async () => {
  const element = await mount(FuturesPanel)
  await openPair(element)
  await enterOrder(element)
  const pair = `${FB_ASSET_ID}_${ethUsdt.address}`
  const push = vi.mocked(subscribe).mock.calls.find(([topic, params]) => topic === 'futures' && (params as { pair?: string }).pair === pair)![2]
  const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
  const market = { pair, mark_price: '0', future_price: '0', spot_price: '0', insurance_fund: '0', funding_rate_bps: '0' }
  const snapshot = { node, pair, market, trades: [], orderbook: { pair, bids: [], asks: [] } }

  push({ ...snapshot, node: 'old-node' })
  push({ ...snapshot, market: { ...market, pair: 'old-pair' } })
  await flush()
  expect(submit.disabled).toBe(false)

  push(snapshot)
  await flush()
  expect(submit.disabled).toBe(true)
  expect(element.querySelector('.form-hint.error')?.textContent).toContain('A valid spot trade price is required')
  submit.click()
  expect(mocks.send).not.toHaveBeenCalled()

  push({ ...snapshot, market: { ...market, spot_price: '2000000' } })
  await flush()
  expect(submit.disabled).toBe(false)
  submit.click()
  await flush()
  expect(mocks.send).toHaveBeenCalledExactlyOnceWith(node, expect.objectContaining({ pair, type: 'future_order', price: '2000000' }))
})

it('keeps 6- and 18-decimal assets with the same symbol isolated by full AssetID', async () => {
  await fetchTokens(node, { addresses: [ethUsdt.address, bnbUsdt.address] })
  expect(toPairPriceRaw('2', FB_ASSET_ID, ethUsdt.address)).toBe('2000000')
  expect(toPairPriceRaw('2', FB_ASSET_ID, bnbUsdt.address)).toBe('2000000000000000000')
  expect(toRawAmt('1', ethUsdt.address)).toBe('1000000')
  expect(toRawAmt('1', bnbUsdt.address)).toBe('1000000000000000000')
  expect(() => toRawAmt('1', 'USDT')).toThrow('token decimals unavailable')
})

it.each([['spot', TradingPanel, 'Estimated Pay'], ['perpetual', FuturesPanel, 'Notional']] as const)(
  'blocks an unknown-precision %s asset until metadata is supplied, and invalidates removed precision',
  async (_name, panel, label) => {
    const unknown = '0x000000000000000000000001' + (_name === 'spot' ? 'ab' : 'cd').repeat(20)
    const unknownToken = { address: unknown, native_chain: 'eth', native_contract: '0x' + unknown.slice(-40) }
    tokens.push(unknownToken)
    balances[unknown] = { balance: '1787997000' }
    const element = await mount(panel)
    await openPair(element, FB_ASSET_ID, unknown)
    await enterOrder(element, 'buy')
    const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
    expect(element.textContent).toContain('Asset precision is not configured. Orders are unavailable.')
    expect(element.querySelector('.balance-strip')?.textContent).toContain('1787997000 raw')
    expect(summary(element, label)).toBeUndefined()
    expect(submit.disabled).toBe(true)
    submit.click()
    expect(mocks.send).not.toHaveBeenCalled()

    saveAssetMetadata(unknownToken, { symbol: 'USDT', decimals: 6 })
    await flush()
    expect(submit.disabled).toBe(false)
    expect(element.textContent).not.toContain('Asset precision is not configured.')
    expect(summary(element, label)).toBe(_name === 'perpetual' ? '2.000 USDT' : '2 USDT')
    expect(fmtAmt('1787997000', unknown)).toBe('1,787.997')

    for (const decimals of [undefined, -1, 256, 1.5]) {
      saveAssetMetadata(unknownToken, { symbol: 'USDT', decimals: 6 })
      saveAssetMetadata(unknownToken, { symbol: 'USDT', decimals })
      await fetchTokens(node, { addresses: [unknown] })
      await flush()
      expect(submit.disabled).toBe(true)
      expect(fmtAmt('1787997000', unknown)).toBe('1787997000 raw')
      expect(summary(element, label)).toBeUndefined()
    }
    expect(mocks.send).not.toHaveBeenCalled()
  },
)

it.each([['spot', TradingPanel], ['future', FuturesPanel]] as const)('selects an off-list %s result with exact pre-sign identities and never borrows a same-symbol balance', async (kind, panel) => {
  const original = globalThis.fetch
  const fakeID = '0x' + 'ec'.repeat(32)
  const native = { address: fakeID, type: 'native', metadata: { version: 1, name: 'User-issued Tether', symbol: 'USDT', decimals: 6 } }
  const fb = { address: FB_ASSET_ID, type: 'system', metadata: { version: 1, name: 'Frostbit', symbol: 'FB', decimals: 8 } }
  const market = { pair: FB_ASSET_ID + '_' + fakeID, base_token: FB_ASSET_ID, quote_token: fakeID }
  const listed = [{ asset_id: FB_ASSET_ID, label: 'FB', source: 'Frostbit', decimals: 8, verification_url: 'https://example.org/assets/fb' }]
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const path = new URL(input, 'http://localhost').pathname
    if (path === `/api/${kind}/markets/search`) return new Response(JSON.stringify({ pairs: [market], tokens: [fb, native] }))
    if (path === `/api/${kind}/markets/hot`) return new Response(JSON.stringify({ assets: listed, group: FB_ASSET_ID,
      pairs: [], tokens: [], sample_minutes: 0, coverage: 'unavailable', as_of: 1, band_percent: 5, window_minutes: 1440 }))
    return original(input, init)
  })
  balances = { USDT: { balance: '1000000000000' }, [ethUsdt.address]: { balance: '1000000000000' }, [FB_ASSET_ID]: { balance: '100000000' } }
  const element = await mount(panel)
  element.querySelector<HTMLButtonElement>('[data-view="search"]')!.click()
  await flush()
  element.querySelector<HTMLButtonElement>('.market-row')!.click()
  await flush()
  expect(element.querySelector('.pair-current')?.getAttribute('title')).toBe(market.pair)
  const identities = element.querySelector('.order-identities')!
  expect(identities.textContent).toContain('Issuer unverified')
  expect(identities.textContent).toContain(fakeID)
  expect(identities.querySelector('a')?.href).toBe('https://example.org/assets/fb')
  await enterOrder(element, 'buy')
  expect(element.querySelector('.balance-strip')?.textContent).toContain('0')
  expect(element.querySelector<HTMLButtonElement>('.submit-order-btn')?.disabled).toBe(true)
  if (kind === 'future') {
    const account = vi.mocked(subscribe).mock.calls.find(([topic]) => topic === 'account')!
    account[2]({ account: { address: mocks.address, balances: { ...balances, [fakeID]: { balance: '1000000000' } } } })
    await flush()
  }
  await enterOrder(element, 'sell')
  element.querySelector<HTMLButtonElement>('.submit-order-btn')!.click()
  await flush()
  expect(mocks.send).toHaveBeenCalledWith(node, expect.objectContaining({ baseToken: FB_ASSET_ID, quoteToken: fakeID, pair: market.pair }))
})

it.each([['spot', TradingPanel], ['perpetual', FuturesPanel]] as const)(
  'keeps %s submit actions outside the scrollable ticket body and lazy-renders fee details',
  async (_kind, panel) => {
    const element = await mount(panel)
    const section = element.querySelector('.place-order-section')!
    const body = section.querySelector(':scope > .ticket-body')!
    const actions = section.querySelector(':scope > .ticket-actions')!
    expect(body.querySelector('.order-fields')).not.toBeNull()
    expect(body.querySelector('.submit-order-btn')).toBeNull()
    expect(actions.querySelector('.submit-order-btn')).not.toBeNull()
    expect(actions.querySelector('.form-hint.error')).not.toBeNull()
    expect(section.querySelector('.fee-popover')).toBeNull()
    expect(body.querySelector('.order-summary')).toBeNull()
    const fees = body.querySelectorAll<HTMLDetailsElement>('details.ticket-fees')
    expect(fees).toHaveLength(1)
    expect(fees[0].querySelectorAll('.fee-detail-row')).toHaveLength(0)
    fees[0].open = true
    fees[0].dispatchEvent(new Event('toggle'))
    await flush()
    expect(fees[0].querySelectorAll('.fee-detail-row').length).toBeGreaterThan(0)
    fees[0].open = false
    fees[0].dispatchEvent(new Event('toggle'))
    await flush()
    expect(fees[0].querySelectorAll('.fee-detail-row')).toHaveLength(0)
  },
)

it('renders spot estimate only for valid inputs and keeps disconnected fee disclosure usable', async () => {
  const element = await mount(TradingPanel)
  await openPair(element)
  const setInput = async (selector: string, value: string) => {
    const input = element.querySelector<HTMLInputElement>(selector)!
    input.value = value
    input.dispatchEvent(new Event('input'))
    await flush()
  }
  expect(element.querySelector('.order-summary')).toBeNull()
  await setInput('.input-with-action input', '2')
  expect(element.querySelector('.order-summary')).toBeNull()
  await setInput('.input-with-action input', '')
  await setInput('.order-fields input[inputmode="decimal"]', '1')
  expect(element.querySelector('.order-summary')).toBeNull()
  await setInput('.input-with-action input', '2')
  expect(element.querySelector('.order-summary')?.textContent).toContain('Limit orders fill at your limit price or better.')

  element.querySelectorAll<HTMLButtonElement>('.order-type-switch button')[1]!.click()
  await flush()
  await setInput('.order-fields input[inputmode="decimal"]', '')
  expect(element.querySelector('.order-summary')).toBeNull()
  await setInput('.order-fields input[inputmode="decimal"]', '1')
  expect(element.querySelector('.order-summary')?.textContent).toContain('Fills at the available prices when matched.')

  app?.unmount()
  root?.remove()
  mocks.connected = false
  const disconnected = await mount(TradingPanel)
  expect(disconnected.querySelector('.place-order-section > .ticket-actions')).toBeNull()
  expect(disconnected.querySelector('.ticket-body .order-notice')).not.toBeNull()
  const fees = disconnected.querySelector<HTMLDetailsElement>('.ticket-body details.ticket-fees')!
  expect(fees.querySelectorAll('.fee-detail-row')).toHaveLength(0)
  fees.open = true
  fees.dispatchEvent(new Event('toggle'))
  await flush()
  expect(fees.querySelectorAll('.fee-detail-row').length).toBeGreaterThan(0)
})

it.each([
  ['spot', TradingPanel, 'Estimated receive before fees', { type: 'order' }],
  ['future', FuturesPanel, 'Notional', { type: 'future_order', leverage: '10' }],
] as const)('auto-selects pinned FB/ETH.DAI in %s hot markets with bridge identity and 8/18 precision when depth ranking is empty', async (kind, panel, label, extra) => {
  const original = globalThis.fetch
  const pair = `${FB_ASSET_ID}_${ethDai.address}`
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const path = new URL(input, 'http://localhost').pathname
    if (path === `/api/${kind}/markets/hot`) {
      return new Response(JSON.stringify({
        assets: [
          { asset_id: FB_ASSET_ID, label: 'FB', source: 'Frostbit', decimals: 8 },
          { asset_id: ethDai.address, label: 'ETH.DAI', source: 'Ethereum', decimals: 18 },
        ],
        group: FB_ASSET_ID, pairs: [], tokens: [],
        window_minutes: 1440, band_percent: 5, coverage: 'unavailable', sample_minutes: 0,
      }), { headers: { 'Content-Type': 'application/json' } })
    }
    return original(input, init)
  })
  const element = await mount(panel)
  const pinnedRow = element.querySelector<HTMLButtonElement>('.market-row[data-pinned="true"]')!
  expect(pinnedRow?.dataset.pair).toBe(pair)
  expect(element.querySelector('.pair-current')?.getAttribute('title')).toBe(pair)
  const identities = element.querySelector('.order-identities')!
  expect(identities.textContent).toContain('Ethereum bridge · Listed')
  expect(identities.textContent).toContain(ethDai.native_contract!)
  await enterOrder(element, 'sell')
  expect(summary(element, label)).toBe(kind === 'future' ? '2.000 ETH.DAI' : '2 ETH.DAI')
  if (kind === 'future') {
    const account = vi.mocked(subscribe).mock.calls.find(([topic]) => topic === 'account')!
    account[2]({ account: { address: mocks.address, balances: { ...balances, [ethDai.address]: { balance: '2000000000000000000' } } } })
    await flush()
  }
  const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
  expect(submit.disabled).toBe(false)
  submit.click()
  await flush()
  expect(mocks.send).toHaveBeenCalledExactlyOnceWith(node, {
    ...extra, pair, side: 'SELL', baseToken: FB_ASSET_ID, quoteToken: ethDai.address,
    price: '2000000000000000000', amount: '100000000',
  })
  expect(requests.filter(url => url.pathname === '/api/tokens')).toHaveLength(0)
  expect(requests.filter(url => url.pathname === '/api/market/orientation')).toHaveLength(0)
})
