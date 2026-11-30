// @vitest-environment happy-dom

import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import FuturesPanel from './components/FuturesPanel.vue'
import TradingPanel from './components/TradingPanel.vue'
import { GENESIS_ASSET_METADATA } from './assetMetadata'
import en from './locales/en'
import { clearDecimals, initDecimals } from './utils'

const node = '127.0.0.1:16003'
const pair = 'FB_ETH.USDT'
const btc = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'BTC')!
const ethUsdt = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.USDT')!
const mocks = vi.hoisted(() => ({
  address: '0x1111111111111111111111111111111111111111',
  subscribe: vi.fn(),
  send: vi.fn(),
  pairs: vi.fn(),
  tokens: vi.fn(),
  orientation: vi.fn(),
}))

vi.mock('./walletStore', () => ({
  wallet: { address: mocks.address, connected: true },
  walletAvailable: () => true,
  sendWalletTransaction: mocks.send,
}))
vi.mock('./local20Wallet', async importOriginal => ({
  ...await importOriginal<typeof import('./local20Wallet')>(),
}))
vi.mock('./api', () => ({
  fetchAddress: vi.fn(async () => ({ account: { address: mocks.address, balances: { 'ETH.USDT': { balance: '100000000' } } } })),
  fetchKLines: vi.fn(async () => ({ klines: [] })),
  fetchClosedFuturePositionsPage: vi.fn(async () => ({ positions: [], has_more: false, next_cursor: '' })),
  fetchTradingPairs: mocks.pairs,
  fetchMarketDepth: async () => ({ ...await mocks.pairs(), group: 'FB', assets: [{ asset_id: 'FB', label: 'FB', source: 'Frostbit', decimals: 8 }], window_minutes: 1440, band_percent: 5, coverage: 'full', as_of: 1, sample_minutes: 1440 }),
  fetchMarketSearch: mocks.pairs,
  fetchTokens: mocks.tokens,
  fetchMarketOrientation: mocks.orientation,
}))
vi.mock('./useWebSocket', () => ({
  useWebSocket: () => ({ connected: ref(true) }),
  subscribe: mocks.subscribe,
  refreshSubscription: vi.fn(),
  unsubscribe: vi.fn(),
  createSubscriptionTimeout: () => ({ restart: vi.fn(), clear: vi.fn() }),
}))
vi.mock('./components/KLineChart.vue', () => ({ default: { render: () => null } }))

let app: App<Element> | undefined
let root: HTMLDivElement | undefined

beforeEach(() => {
  vi.useFakeTimers()
  mocks.send.mockReset().mockResolvedValue({ txId: 'order-tx' })
  mocks.subscribe.mockReset()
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
  root?.remove()
  clearDecimals()
  vi.unstubAllGlobals()
  vi.clearAllTimers()
  vi.useRealTimers()
})

async function flush() {
  for (let i = 0; i < 8; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

async function mount(panel: typeof TradingPanel | typeof FuturesPanel) {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(panel, { nodes: [node], defaultNode: node }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  await flush()
  return root
}

async function placeOrder(element: HTMLElement) {
  const fields = element.querySelectorAll<HTMLInputElement>('.order-fields .o-input')
  for (const [index, value] of ['2', '3'].entries()) {
    fields[index].value = value
    fields[index].dispatchEvent(new Event('input'))
  }
  await flush()
  const submit = element.querySelector<HTMLButtonElement>('.submit-order-btn')!
  expect(submit.disabled).toBe(false)
  submit.click()
  await flush()
}

it.each([
  ['spot', TradingPanel, { type: 'order' }],
  ['perpetual', FuturesPanel, { type: 'future_order', leverage: '10' }],
] as const)('submits a %s order via the selected node and connected Local20 wallet', async (_name, panel, extra) => {
  const legacy = vi.fn()
  vi.stubGlobal('frostbit', { sendTransaction: legacy })
  const element = await mount(panel)
  await placeOrder(element)

  expect(mocks.send).toHaveBeenCalledExactlyOnceWith(node, {
    ...extra, pair, side: 'BUY', baseToken: 'FB', quoteToken: 'ETH.USDT', price: '2000000', amount: '300000000',
  })
  expect(legacy).not.toHaveBeenCalled()
})

it('submits a cancellation for the selected spot order through the same wallet facade', async () => {
  const element = await mount(TradingPanel)
  const push = mocks.subscribe.mock.calls.find(call => call[0] === 'my_orders')?.[2]
  expect(push).toBeDefined()
  push({ orders: [{
    order_id: 'order-to-cancel', pair, side: 'sell', price: '2000000', amount: '300000000', status: 'open',
    base_token: 'FB', quote_token: 'ETH.USDT',
  }] })
  await flush()
  element.querySelector<HTMLButtonElement>('.cancel-btn')!.click()
  await flush()

  expect(mocks.send).toHaveBeenCalledExactlyOnceWith(node, {
    type: 'order', op: 'REMOVE', opTargetId: 'order-to-cancel', baseToken: 'FB', quoteToken: 'ETH.USDT', side: 'SELL',
  })
})

it.each([['spot', TradingPanel], ['perpetual', FuturesPanel]] as const)(
  'shows independently registered assets with no %s markets and opens without submitting a transaction',
  async (_name, panel) => {
    const tokens = [
      { address: 'FB', symbol: 'FB' },
      { address: ethUsdt.address, icon_asset: 'ETH.USDT' },
      { address: btc.address, icon_asset: 'BTC' },
      ...Array.from({ length: 13 }, (_, i) => ({ address: `asset_${i}` })),
    ]
    mocks.pairs.mockResolvedValue({ pairs: [], tokens: [] })
    mocks.tokens.mockImplementation(async (_node, query) => ({
      tokens: query.addresses ? tokens.filter(token => query.addresses.includes(token.address)) : tokens,
    }))
    const canonicalPair = `${btc.address}_${ethUsdt.address}`
    mocks.orientation.mockResolvedValue({
      pair: canonicalPair, base_token: btc.address, quote_token: ethUsdt.address,
      tokens: [tokens[2], tokens[1]],
    })
    const element = await mount(panel)
    const openCustom = () => {
      const button = element.querySelector<HTMLButtonElement>('[data-view="custom"]') || element.querySelector<HTMLButtonElement>('.pair-display')
      button!.click()
    }
    expect(element.querySelector('.pair-empty')?.textContent).toContain('Search all markets or select a custom pair')
    openCustom()
    await flush()
    expect(element.querySelector('.asset-directory-controls')?.textContent).toContain('16 items')
    expect(mocks.tokens).toHaveBeenCalledTimes(1)

    async function selectAsset(role: 'Base asset' | 'Quote asset', id: string, label: string, search = '') {
      const button = element.querySelector<HTMLButtonElement>(`.custom-pair-builder button[aria-label^="${role}"]`)!
      button.click()
      await flush()
      const field = element.querySelector<HTMLInputElement>('.custom-pair-builder input[role="combobox"]')!
      expect(field.value).toBe('')
      if (search) {
        field.value = search
        field.dispatchEvent(new Event('input'))
        await flush()
        expect(element.querySelector(`.custom-pair-builder [role="option"][data-value="${btc.address}"]`)).toBeNull()
      }
      const option = element.querySelector<HTMLElement>(`.custom-pair-builder [role="option"][data-value="${id}"]`)
      expect(option?.textContent).toContain(label)
      if (search) field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))
      else option!.click()
      await flush()
      expect(button.textContent).toContain(label)
      expect(element.querySelector('.custom-pair-builder input[role="combobox"]')).toBeNull()
    }

    await selectAsset('Quote asset', btc.address, 'BTC')
    await selectAsset('Quote asset', ethUsdt.address, 'ETH.USDT', 'eth.usdt')
    await selectAsset('Base asset', btc.address, 'BTC')
    vi.advanceTimersByTime(5000)
    await flush()
    expect(mocks.tokens).toHaveBeenCalledTimes(1)
    expect(mocks.orientation).not.toHaveBeenCalled()
    element.querySelector<HTMLButtonElement>('.custom-pair-open')!.click()
    await flush()
    expect(mocks.tokens).toHaveBeenCalledTimes(1)
    expect(mocks.orientation).toHaveBeenCalledExactlyOnceWith(node, btc.address, ethUsdt.address, expect.any(AbortSignal))
    expect(element.querySelector('.pair-current')?.getAttribute('title')).toBe(canonicalPair)

    openCustom()
    await flush()
    await selectAsset('Base asset', ethUsdt.address, 'ETH.USDT')
    await selectAsset('Quote asset', btc.address, 'BTC')
    element.querySelector<HTMLButtonElement>('.custom-pair-open')!.click()
    await flush()
    expect(mocks.orientation).toHaveBeenLastCalledWith(node, ethUsdt.address, btc.address, expect.any(AbortSignal))
    expect(element.querySelector('.pair-current')?.getAttribute('title')).toBe(canonicalPair)
    expect(element.querySelector('.order-fields')?.textContent).toContain('ETH.USDT/BTC')
    expect(mocks.send).not.toHaveBeenCalled()
  },
)

it('refreshes newly issued tokens on custom view re-entry / refresh button and normalizes uppercase asset IDs', async () => {
  const issuedID = `0x${'ab'.repeat(32)}`
  const offPageID = `0x${'cd'.repeat(32)}`
  let list = [{ address: 'FB', symbol: 'FB' }, { address: ethUsdt.address, icon_asset: 'ETH.USDT' }]
  mocks.pairs.mockResolvedValue({ pairs: [], tokens: [] })
  mocks.tokens.mockImplementation(async () => ({ tokens: list }))
  const element = await mount(TradingPanel)
  const openCustom = () => element.querySelector<HTMLButtonElement>('[data-view="custom"]')!.click()

  openCustom()
  await flush()
  expect(element.querySelector('.asset-directory-controls')?.textContent).toContain('2 items')

                                                                           
  list = [...list, { address: issuedID, symbol: 'AFT' }]
  const refreshBtn = Array.from(element.querySelectorAll<HTMLButtonElement>('.asset-directory-controls button'))
    .find(btn => btn.textContent?.trim() === 'Refresh')
  expect(refreshBtn).toBeDefined()
  refreshBtn!.click()
  await flush()
  expect(element.querySelector('.asset-directory-controls')?.textContent).toContain('3 items')

                                                                                                     
  element.querySelector<HTMLButtonElement>('.custom-pair-builder button[aria-label^="Base asset"]')!.click()
  await flush()
  const field = element.querySelector<HTMLInputElement>('.custom-pair-builder input[role="combobox"]')!
  field.value = offPageID.toUpperCase()
  field.dispatchEvent(new Event('input'))
  await flush()
  const fallback = element.querySelector<HTMLElement>(`.custom-pair-builder [role="option"][data-value="${offPageID}"]`)
  expect(fallback?.textContent).toContain('Use this asset ID')
})
