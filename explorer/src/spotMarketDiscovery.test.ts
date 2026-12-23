// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { FB_ASSET_ID as fb, GENESIS_ASSET_METADATA } from '../../shared/assetMetadata.mjs'
import MarketDiscovery from './components/MarketDiscovery.vue'
import { fetchMarketDepth } from './api'

const eth = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.USDT')!.address
const daiAsset = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.DAI')!
const dai = daiAsset.address
const impostor = '0x' + 'aa'.repeat(32)
const registry = [
  { address: fb, type: 'system' },
  { address: eth, type: 'bridged', native_chain: 'eth' },
  { address: impostor, type: 'native', metadata: { version: 1, name: 'Tether', symbol: 'USDT', decimals: 8 } },
]
const assets = [
  { asset_id: fb, label: 'FB', source: 'Frostbit', decimals: 8 },
  { asset_id: eth, label: 'ETH.USDT', source: 'Ethereum', decimals: 6 },
]
const pinned = { pair: fb + '_' + dai, base_token: fb, quote_token: dai }
const real = { pair: fb + '_' + eth, base_token: fb, quote_token: eth }
const other = { pair: impostor + '_' + eth, base_token: impostor, quote_token: eth }
const hotPage = (group = fb) => ({
  group, assets, band_percent: 5, window_minutes: 1440, as_of: 1, sample_minutes: 120, coverage: 'partial',
  pairs: [{ ...real, depth_raw: '100000000000000001', sample_minutes: 120 }], tokens: registry.slice(0, 2),
})

const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { 'Content-Type': 'application/json' } })
const node = ref('first')
const kind = ref<'spot' | 'future'>('spot')
const view = ref<'hot' | 'search' | 'custom'>('hot')
const selected = ref('')
const select = vi.fn((row: { pair: string }, _tokens?: unknown[]) => { selected.value = row.pair })
let el: HTMLElement
let app: App
async function flush() { for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() } }
async function mount() {
  el = document.createElement('div')
  document.body.append(el)
  app = createApp(() => h(MarketDiscovery, { kind: kind.value, node: node.value, selectedPair: selected.value, modelValue: view.value,
    'onUpdate:modelValue': value => { view.value = value }, onSelect: select,
  }, { default: () => 'Custom assets' }))
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount(el)
  await flush()
}
const button = (selector: string) => el.querySelector<HTMLButtonElement>(selector)!
beforeEach(() => {
  vi.useFakeTimers()
  select.mockClear()
  node.value = 'first'
  kind.value = 'spot'
  view.value = 'hot'
  selected.value = ''
})
afterEach(() => {
  app?.unmount()
  el?.remove()
  vi.unstubAllGlobals()
  vi.clearAllTimers()
  vi.useRealTimers()
})

it('switches depth units for the same pair without switching the open order ticket, and labels partial coverage', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => json(hotPage(new URL(url, 'http://localhost').searchParams.get('group') || fb))))
  await mount()
  expect(el.textContent).toContain('120 / 1440 min covered')
  const first = button('.market-row')
  expect(first.dataset.pair).toBe(pinned.pair)
  expect(first.dataset.pinned).toBe('true')
  expect(first.querySelector('.depth-number')!.textContent).toContain('—')
  expect(first.querySelector('.depth-number')!.textContent).toContain('Pinned')
  expect(first.querySelector('.depth-number')!.textContent).not.toContain('undefined')
  expect(el.querySelector(`[data-pair="${real.pair}"] .depth-number`)!.textContent).toContain('1,000,000,000.00000001 FB')
  const group = el.querySelector('select')!
  group.value = eth
  group.dispatchEvent(new Event('change'))
  await flush()
  expect(button('.market-row').dataset.pair).toBe(pinned.pair)
  expect(el.querySelector(`[data-pair="${real.pair}"] .depth-number`)!.textContent).toContain('100,000,000,000.000001 ETH.USDT')
  expect(select).toHaveBeenCalledTimes(1)
  expect(selected.value).toBe(real.pair)
})

it('pages outside hot markets, distinguishes both assets on the result, and resolves a new query ahead of stale responses', async () => {
  let release: (() => void) | undefined
  let lateSignal: AbortSignal | undefined
  const queries: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const path = new URL(url, 'http://localhost')
    if (path.pathname.endsWith('/hot')) return json(hotPage())
    const q = path.searchParams.get('q')
    const cursor = path.searchParams.get('cursor')
    queries.push(q + ':' + (cursor || ''))
    if (q === 'slow') {
      lateSignal = init?.signal || undefined
      await new Promise<void>(resolve => { release = resolve })
      return json({ pairs: [], tokens: [] })
    }
    if (!cursor && !q) return json({ pairs: [real], tokens: registry.slice(0, 2), next_cursor: 'page2' })
    return json({ pairs: [other], tokens: registry.slice(1) })
  }))
  await mount()
  button('[data-view=search]').click()
  await flush()
  button('.pages button:last-child').click()
  await flush()
  expect(queries).toEqual([':', ':page2'])
  const row = button('.market-row')
  expect(row.textContent).toContain('Issuer unverified')
  expect(row.textContent).toContain('Ethereum bridge · Listed')
  row.click()
  expect(selected.value).toBe(other.pair)
  const input = el.querySelector<HTMLInputElement>('input[type=search]')!
  async function write(q: string) {
    input.value = q
    input.dispatchEvent(new Event('input'))
    await flush()
    await vi.advanceTimersByTimeAsync(180)
    await flush()
  }
  await write('slow')
  await write(impostor)
  expect(lateSignal?.aborted).toBe(true)
  release!()
  await flush()
  expect(button('.market-row').dataset.pair).toBe(other.pair)
  expect(queries.slice(-2)).toEqual(['slow:', impostor + ':'])
  expect(select).toHaveBeenCalledTimes(2)
})

it('can continue an empty page and revisit every page of a long search', async () => {
  const pages: number[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const path = new URL(url, 'http://localhost')
    if (path.pathname.endsWith('/hot')) return json(hotPage())
    const page = Number(path.searchParams.get('cursor'))
    pages.push(page)
    return json({ pairs: [], tokens: [], next_cursor: String(page + 1) })
  }))
  await mount()
  button('[data-view=search]').click()
  await flush()
  expect(el.textContent).toContain('Continue with Next page')
  for (let i = 0; i < 36; i++) {
    button('.pages button:last-child').click()
    await flush()
  }
  for (let i = 0; i < 36; i++) {
    button('.pages button:first-child').click()
    await flush()
  }
  expect(pages).toEqual([...Array.from({ length: 37 }, (_, i) => i), ...Array.from({ length: 36 }, (_, i) => 35 - i)])
  expect(button('.pages button:first-child').disabled).toBe(true)
})

it('keeps search and free pairing usable when depth is unavailable, and never applies a late old-node group', async () => {
  let release: (() => void) | undefined
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const path = new URL(url, 'http://localhost')
    if (path.pathname.endsWith('/search')) return json({ pairs: [other], tokens: registry.slice(1) })
    if (path.searchParams.get('node') === 'first') {
      await new Promise<void>(resolve => { release = resolve })
      return json(hotPage())
    }
    return json({ ...hotPage(), coverage: 'unavailable', sample_minutes: 0, pairs: [], tokens: [] })
  }))
  await mount()
  node.value = 'second'
  await flush()
  release!()
  await flush()
  expect(el.textContent).toContain('Depth history is unavailable')
  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([pinned.pair])
  expect(select).toHaveBeenCalledTimes(1)
  expect(selected.value).toBe(pinned.pair)
  button('[data-view=search]').click()
  await flush()
  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([other.pair])
  button('[data-view=custom]').click()
  await flush()
  expect(el.textContent).toContain('Custom assets')
})

it('rejects a wrong-group row or false complete coverage and accepts a deliberate empty whitelist', async () => {
  const mock = vi.fn()
  vi.stubGlobal('fetch', mock)
  mock.mockResolvedValueOnce(json({ ...hotPage(), pairs: [{ ...other, depth_raw: '1', sample_minutes: 120 }] }))
    .mockResolvedValueOnce(json({ ...hotPage(), coverage: 'full' }))
    .mockResolvedValueOnce(json({ ...hotPage(), group: '', assets: [], pairs: [], tokens: [], coverage: 'unavailable', sample_minutes: 0 }))
  await expect(fetchMarketDepth('spot', 'a', fb)).rejects.toThrow('Invalid spot depth ranking')
  await expect(fetchMarketDepth('spot', 'a', fb)).rejects.toThrow('Invalid spot depth ranking')
  expect((await fetchMarketDepth('spot', 'a', '')).assets).toEqual([])
})

it('compares a searched exact asset without adding it to the confirmed issuer list', async () => {
  const calls: URL[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const path = new URL(url, 'http://localhost')
    calls.push(path)
    if (path.searchParams.get('asset_id') === impostor) {
      return json({ ...hotPage(impostor), unit: { asset_id: impostor, label: 'USDT', decimals: 8, source: 'Frostbit' },
        pairs: [{ ...other, depth_raw: '190000000', sample_minutes: 120 }], tokens: registry.slice(1) })
    }
    if (path.pathname.endsWith('/hot')) return json(hotPage())
    return json({ pairs: [other], tokens: registry.slice(1) })
  }))
  await mount()
  button('[data-view=search]').click()
  await flush()
  const input = el.querySelector<HTMLInputElement>('.market-query')!
  input.value = impostor
  input.dispatchEvent(new Event('input'))
  await flush()
  button('.compare-unit').click()
  await flush()
  const request = calls[calls.length - 1]
  expect(request.searchParams.get('asset_id')).toBe(impostor)
  expect(request.searchParams.has('group')).toBe(false)
  const pinnedRow = button('.market-row')
  expect(pinnedRow.dataset.pair).toBe(pinned.pair)
  expect(pinnedRow.querySelector('.depth-number')!.textContent).toContain('—')
  expect(pinnedRow.querySelector('.depth-number')!.textContent).not.toContain('USDT')
  const comparedRow = button(`[data-pair="${other.pair}"]`)
  expect(comparedRow.querySelector('.depth-number')!.textContent).toContain('1.9 USDT')
  expect(comparedRow.textContent).toContain('Issuer unverified')
  expect(el.querySelectorAll('optgroup[label="Listed assets"] option')).toHaveLength(2)
  expect(selected.value).toBe(real.pair)
})

it.each(['spot', 'future'] as const)('deduplicates pinned FB/ETH.DAI to top of %s hot markets while preserving real depth and server tokens', async marketKind => {
  kind.value = marketKind
  const daiToken = { address: dai, type: 'bridged', native_chain: 'eth', native_contract: daiAsset.native_contract, icon_url: `/api/token-icon?addr=${dai}` }
  const serverAssets = [...assets, { asset_id: dai, label: 'ETH.DAI', source: 'Ethereum', decimals: 18 }]
  vi.stubGlobal('fetch', vi.fn(async () => json({
    group: fb, assets: serverAssets, band_percent: 5, window_minutes: 1440, as_of: 1, sample_minutes: 60, coverage: 'partial',
    pairs: [
      { ...real, depth_raw: '900000000', sample_minutes: 60 },
      { ...pinned, depth_raw: '250000000', sample_minutes: 60 },
    ],
    tokens: [registry[0], registry[1], daiToken],
  })))
  await mount()
  const rows = Array.from(el.querySelectorAll<HTMLButtonElement>('.market-row'))
  expect(rows.map(r => r.dataset.pair)).toEqual([pinned.pair, real.pair])
  expect(rows[0].dataset.pinned).toBe('true')
  expect(rows[0].querySelector('.depth-number')!.textContent).toContain('2.5 FB')
  expect(rows[0].querySelector('.depth-number')!.textContent).toContain('Observed 60 min')
  expect(rows[0].querySelector('.depth-number')!.textContent).not.toContain('Pinned')
  expect(selected.value).toBe(real.pair)
  rows[0].click()
  await flush()
  expect(selected.value).toBe(pinned.pair)
  const emittedTokens = select.mock.calls[select.mock.calls.length - 1][1] as Array<{ address: string, icon_url?: string }>
  expect(emittedTokens.find(t => t.address === dai)?.icon_url).toBe(daiToken.icon_url)
})

it('keeps pinned FB/ETH.DAI clickable with builtin token metadata when hot depth request fails, without auto-selecting', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'depth service down' }), { status: 500, headers: { 'Content-Type': 'application/json' } })))
  await mount()
  expect(el.querySelector('[role="alert"]')?.textContent).toContain('depth service down')
  expect(select).not.toHaveBeenCalled()
  const row = button('.market-row')
  expect(row.dataset.pair).toBe(pinned.pair)
  expect(row.dataset.pinned).toBe('true')
  expect(row.querySelector('.depth-number')!.textContent).toContain('—')
  expect(row.querySelector('.depth-number')!.textContent).toContain('Pinned')
  expect(row.querySelector('.depth-number')!.textContent).not.toContain('undefined')
  row.click()
  await flush()
  expect(select).toHaveBeenCalledTimes(1)
  expect(selected.value).toBe(pinned.pair)
  const emittedTokens = select.mock.calls[0][1] as Array<{ address: string, type?: string, native_chain?: string, native_contract?: string }>
  expect(emittedTokens.find(t => t.address === fb)).toMatchObject({ address: fb, type: 'system' })
  expect(emittedTokens.find(t => t.address === dai)).toMatchObject({
    address: dai, type: 'bridged', native_chain: 'eth', native_contract: daiAsset.native_contract,
  })
})

it('partitions perpetual oracle markets into crypto, metal, and equity categories and hides metal when absent', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => json({ ...hotPage(), pairs: [], tokens: [] })))
  const btc = { pair: `BTC_${dai}`, base_code: 'BTC', quote_token: dai, feed_id: 'CRYPTO_BTC_USDT', status: 'ORACLE_MARKET_ACTIVE', session_mode: 'ORACLE_SESSION_NORMAL', protection: 'ORACLE_PROTECT_NONE', max_leverage: 20, mm_rate_bps: 500, oi_cap: '0', long_oi: '0', short_oi: '0', insurance_floor: '0', insurance_oi_bps: 0, insurance_balance: '0', mark_price: '90000000000000000000000', halted_by_gov: false, is_24x7: true }
  const xau = { pair: `XAU_${dai}`, base_code: 'XAU', quote_token: dai, feed_id: 'METAL_XAU_USD', status: 'ORACLE_MARKET_ACTIVE', session_mode: 'ORACLE_SESSION_NORMAL', protection: 'ORACLE_PROTECT_NONE', max_leverage: 20, mm_rate_bps: 500, oi_cap: '0', long_oi: '0', short_oi: '0', insurance_floor: '0', insurance_oi_bps: 0, insurance_balance: '0', mark_price: '2600000000000000000000', halted_by_gov: false, is_24x7: false }
  const nvda = { pair: `NVDA_${dai}`, base_code: 'NVDA', quote_token: dai, feed_id: 'USEQ_NVDA_USD', status: 'ORACLE_MARKET_ACTIVE', session_mode: 'ORACLE_SESSION_NORMAL', protection: 'ORACLE_PROTECT_NONE', max_leverage: 10, mm_rate_bps: 500, oi_cap: '0', long_oi: '0', short_oi: '0', insurance_floor: '0', insurance_oi_bps: 0, insurance_balance: '0', mark_price: '130000000000000000000', halted_by_gov: false, is_24x7: false }
  const oracleMarkets = ref([btc, xau, nvda])
  el = document.createElement('div')
  document.body.append(el)
  app = createApp(() => h(MarketDiscovery, {
    kind: 'future', node: 'first', selectedPair: '', modelValue: 'hot', oracleMarkets: oracleMarkets.value,
    'onUpdate:modelValue': value => { view.value = value }, onSelect: select,
  }))
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount(el)
  await flush()

  expect(button('[data-category="crypto"]').textContent).toContain('Crypto')
  expect(button('[data-category="metal"]').textContent).toContain('Metals')
  expect(button('[data-category="equity"]').textContent).toContain('US Stocks')
  expect(el.querySelector<HTMLInputElement>('.market-query')?.placeholder).toBe('Filter symbol, e.g. BTC / ANT / NVDA')

  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([`BTC_${dai}`])

  button('[data-category="metal"]').click()
  await flush()
  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([`XAU_${dai}`])

                                                                                                         
  oracleMarkets.value = [btc, nvda]
  await flush()
  expect(el.querySelector('button[data-category="metal"]')).toBeNull()
  expect(button('[data-category="crypto"]').getAttribute('aria-pressed')).toBe('true')
  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([`BTC_${dai}`])

  button('[data-category="equity"]').click()
  await flush()
  expect(Array.from(el.querySelectorAll<HTMLElement>('.market-row'), r => r.dataset.pair)).toEqual([`NVDA_${dai}`])
})
