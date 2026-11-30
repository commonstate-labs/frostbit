// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { FB_ASSET_ID as fb, GENESIS_ASSET_METADATA } from '../../shared/assetMetadata.mjs'
import MarketDiscovery from './components/MarketDiscovery.vue'
import { fetchMarketDepth } from './api'

const eth = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.USDT')!.address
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
const real = { pair: fb + '_' + eth, base_token: fb, quote_token: eth }
const other = { pair: impostor + '_' + eth, base_token: impostor, quote_token: eth }
const hotPage = (group = fb) => ({
  group, assets, band_percent: 5, window_minutes: 1440, as_of: 1, sample_minutes: 120, coverage: 'partial',
  pairs: [{ ...real, depth_raw: '100000000000000001', sample_minutes: 120 }], tokens: registry.slice(0, 2),
})

const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { 'Content-Type': 'application/json' } })
const node = ref('first')
const view = ref<'hot' | 'search' | 'custom'>('hot')
const selected = ref('')
const select = vi.fn((row: { pair: string }) => { selected.value = row.pair })
let el: HTMLElement
let app: App
async function flush() { for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() } }
async function mount() {
  el = document.createElement('div')
  document.body.append(el)
  app = createApp(() => h(MarketDiscovery, { node: node.value, selectedPair: selected.value, modelValue: view.value,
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
  expect(el.querySelector('.depth-number')!.textContent).toContain('1,000,000,000.00000001 FB')
  const group = el.querySelector('select')!
  group.value = eth
  group.dispatchEvent(new Event('change'))
  await flush()
  expect(el.querySelector('.depth-number')!.textContent).toContain('100,000,000,000.000001 ETH.USDT')
  expect(select).toHaveBeenCalledTimes(1)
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
  expect(el.querySelector('.market-row')).toBeNull()
  expect(select).not.toHaveBeenCalled()
  button('[data-view=search]').click()
  await flush()
  expect(button('.market-row').dataset.pair).toBe(other.pair)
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
  expect(el.querySelector('.depth-number')!.textContent).toContain('1.9 USDT')
  expect(button('.market-row').textContent).toContain('Issuer unverified')
  expect(el.querySelectorAll('optgroup[label="Listed assets"] option')).toHaveLength(2)
  expect(selected.value).toBe(real.pair)
})
