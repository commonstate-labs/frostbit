import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { effectScope, ref, type EffectScope } from 'vue'
import { APIRequestError, fetchMarketOrientation, fetchTokens, type MarketOrientation, type TokenInfo, type TokensResponse } from './api'
import { useTradingAssetDirectory } from './useTradingAssetDirectory'

vi.mock('./api', async importOriginal => ({ ...await importOriginal<typeof import('./api')>(), fetchTokens: vi.fn(), fetchMarketOrientation: vi.fn() }))
let scope: EffectScope
const asset = (address: string): TokenInfo => ({ address, type: 'native', symbol: 'SAME' })
const market = (base: string, quote: string): MarketOrientation => ({
  pair: `${base}_${quote}`, base_token: base, quote_token: quote, tokens: [asset(base), asset(quote)],
})
const flush = async () => { for (let i = 0; i < 8; i++) await Promise.resolve() }

function setup() {
  const node = ref('node-a'), base = ref(''), quote = ref('')
  scope = effectScope()
  const directory = scope.run(() => useTradingAssetDirectory(node, base, quote, (_zh, en) => en))!
  return { node, base, quote, directory }
}

beforeEach(() => {
  vi.mocked(fetchTokens).mockReset()
  vi.mocked(fetchMarketOrientation).mockReset().mockImplementation(async (_node, base, quote) => market(base, quote))
})
afterEach(() => scope?.stop())

it.each([0, 255, 256, 257])('keeps a bounded page and reaches every asset in a %i item registry', async count => {
  const all = Array.from({ length: count }, (_, i) => asset(`asset_${i}`))
  vi.mocked(fetchTokens).mockImplementation(async (_node, query) => {
    if (query.addresses) return { tokens: all.filter(token => query.addresses!.includes(token.address)) }
    const start = Number(query.cursor || 0)
    return { tokens: all.slice(start, start + 256), ...(start + 256 < count ? { next_cursor: String(start + 256) } : {}) }
  })
  const { directory, base, quote } = setup()
  await flush()
  expect(directory.pageTokens.value).toHaveLength(Math.min(count, 256))
  expect(fetchTokens).toHaveBeenCalledTimes(1)
  if (count > 256) {
    base.value = 'asset_0'
    quote.value = 'asset_256'
    await directory.next()
    expect(directory.pageTokens.value.map(token => token.address)).toEqual(['asset_256'])
    expect(directory.options.value.length).toBeLessThanOrEqual(3)
    expect(base.value).toBe('asset_0')
    expect(quote.value).toBe('asset_256')
    expect(directory.hasPrevious.value).toBe(true)
    vi.mocked(fetchMarketOrientation).mockResolvedValueOnce(market('asset_256', 'asset_0'))
    await expect(directory.resolveSelection()).resolves.toEqual({ pair: 'asset_256_asset_0', base: 'asset_256', quote: 'asset_0' })
    expect(fetchMarketOrientation).toHaveBeenCalledExactlyOnceWith('node-a', 'asset_0', 'asset_256', expect.any(AbortSignal))
    base.value = 'asset_256'
    quote.value = 'asset_0'
    await flush()
    expect(directory.options.value.map(token => token.address)).toEqual(['asset_256', 'asset_0'])
    await directory.previous()
    expect(directory.pageTokens.value).toHaveLength(256)
    expect(directory.options.value).toHaveLength(257)
    expect(directory.options.value.find(token => token.address === 'asset_256')).toBeDefined()
  }
})

it('validates both complete IDs in one request, keeps identical symbols distinct and rejects unknown IDs', async () => {
  const all = [asset('base_with_underscore'), asset('quote_with_underscore')]
  vi.mocked(fetchTokens).mockImplementation(async (_node, query) => ({
    tokens: query.addresses ? all.filter(token => query.addresses!.includes(token.address)) : all,
  }))
  const { base, quote, directory } = setup()
  await flush()
  expect(directory.options.value).toHaveLength(2)
  await expect(directory.resolveSelection()).resolves.toEqual({ pair: 'base_with_underscore_quote_with_underscore', base: all[0].address, quote: all[1].address })
  expect(fetchMarketOrientation).toHaveBeenCalledExactlyOnceWith('node-a', all[0].address, all[1].address, expect.any(AbortSignal))
  quote.value = 'unknown'
  vi.mocked(fetchMarketOrientation).mockRejectedValueOnce(new APIRequestError(404, 'asset missing'))
  await expect(directory.resolveSelection()).resolves.toBeNull()
  expect(directory.selectionError.value).toContain('not registered')
  quote.value = base.value
  const calls = vi.mocked(fetchMarketOrientation).mock.calls.length
  await expect(directory.resolveSelection()).resolves.toBeNull()
  expect(directory.selectionError.value).toBe('Assets must differ')
  expect(fetchMarketOrientation).toHaveBeenCalledTimes(calls)
})

it('aborts a previous node and ignores its late response', async () => {
  let finishOld!: (value: TokensResponse) => void
  vi.mocked(fetchTokens).mockImplementation(async node => node === 'node-a'
    ? new Promise(resolve => { finishOld = resolve })
    : { tokens: [asset('new-base'), asset('new-quote')] })
  const { node, directory, base } = setup()
  const oldSignal = vi.mocked(fetchTokens).mock.calls[0][2]!
  node.value = 'node-b'
  await flush()
  expect(oldSignal.aborted).toBe(true)
  finishOld({ tokens: [asset('stale')] })
  await flush()
  expect(directory.pageTokens.value.map(token => token.address)).toEqual(['new-base', 'new-quote'])
  expect(base.value).toBe('new-base')
})

it('keeps errors distinct from empty success and retries from the first page', async () => {
  vi.mocked(fetchTokens).mockRejectedValueOnce(new Error('directory offline')).mockResolvedValue({ tokens: [asset('FB')] })
  const { directory } = setup()
  await flush()
  expect(directory.error.value).toBe('directory offline')
  await directory.retry()
  expect(directory.error.value).toBe('')
  expect(directory.pageTokens.value[0].address).toBe('FB')
  expect(vi.mocked(fetchTokens).mock.calls[1][1]).toEqual({ type: 'all', limit: 256 })
})

it('ignores stale page and selection results after retry, input change or disposal', async () => {
  const pending: Array<(value: TokensResponse) => void> = []
  vi.mocked(fetchTokens).mockImplementation(() => new Promise(resolve => pending.push(resolve)))
  const { directory, base, quote } = setup()
  const second = directory.retry()
  pending[1]({ tokens: [asset('fresh-a'), asset('fresh-b')] })
  await second
  pending[0]({ tokens: [asset('old')] })
  await flush()
  expect(directory.pageTokens.value[0].address).toBe('fresh-a')
  let finishSelection!: (value: MarketOrientation) => void
  vi.mocked(fetchMarketOrientation).mockImplementationOnce(() => new Promise(resolve => { finishSelection = resolve }))
  const selecting = directory.resolveSelection()
  const selectionSignal = vi.mocked(fetchMarketOrientation).mock.calls[0][3]!
  quote.value = 'changed'
  finishSelection(market(base.value, 'fresh-b'))
  await expect(selecting).resolves.toBeNull()
  expect(selectionSignal.aborted).toBe(true)
  const refreshing = directory.retry()
  const refreshSignal = vi.mocked(fetchTokens).mock.calls[2][2]!
  scope.stop()
  pending[2]({ tokens: [asset('after-unmount')] })
  await refreshing
  expect(refreshSignal.aborted).toBe(true)
  expect(directory.pageTokens.value[0].address).toBe('fresh-a')
})

it('loads lazily and refreshes the current page when active toggles or refresh() is called', async () => {
  let version = 1
  vi.mocked(fetchTokens).mockImplementation(async (_node, query) => {
    const start = 'cursor' in query ? Number(query.cursor || 0) : 0
    if (start === 256) {
      return { tokens: version === 1 ? [asset('asset_256')] : [asset('asset_256'), asset('asset_new')] }
    }
    return { tokens: Array.from({ length: 256 }, (_, i) => asset(`asset_${i}`)), next_cursor: '256' }
  })
  const node = ref('node-a'), base = ref(''), quote = ref(''), active = ref(false)
  scope = effectScope()
  const directory = scope.run(() => useTradingAssetDirectory(node, base, quote, (_zh, en) => en, active))!
  await flush()
  expect(fetchTokens).not.toHaveBeenCalled()

  active.value = true
  await flush()
  expect(fetchTokens).toHaveBeenCalledTimes(1)
  await directory.next()
  expect(directory.pageTokens.value.map(t => t.address)).toEqual(['asset_256'])

  version = 2
  active.value = false
  await flush()
  expect(fetchTokens).toHaveBeenCalledTimes(2)
  active.value = true
  await flush()
  expect(fetchTokens).toHaveBeenCalledTimes(3)
  expect(vi.mocked(fetchTokens).mock.calls[2][1]).toEqual({ type: 'all', limit: 256, cursor: '256' })
  expect(directory.pageTokens.value.map(t => t.address)).toEqual(['asset_256', 'asset_new'])

  await directory.refresh()
  expect(fetchTokens).toHaveBeenCalledTimes(4)
  expect(vi.mocked(fetchTokens).mock.calls[3][1]).toEqual({ type: 'all', limit: 256, cursor: '256' })
})
