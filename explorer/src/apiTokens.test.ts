import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchTokens } from './api'
import { assetMetadataForAddress, assetPairIdentityForKey, needsAssetIdentity } from './assetMetadata'
import { clearDecimals, getKnownDecimals, toRawAmt } from './utils'

function jsonResponse(data: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify(data),
  } as Response
}

describe('bounded Token queries', () => {
  beforeEach(() => {
    clearDecimals()
    vi.stubGlobal('fetch', vi.fn())
  })
  afterEach(() => vi.unstubAllGlobals())

  it('queries bridged assets through the Explorer API', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({
      tokens: [{ address: 'br_token', type: 'bridged', native_chain: 'btc' }],
    }))

    await expect(fetchTokens('node-a:6000', { type: 'bridged' })).resolves.toMatchObject({
      tokens: [{ address: 'br_token', type: 'bridged', native_chain: 'btc' }],
    })
    expect(fetch).toHaveBeenCalledWith('/api/tokens?node=node-a%3A6000&type=bridged', undefined)
  })

  it('deduplicates explicit addresses and skips empty queries', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({
      tokens: [{ address: 'token-a', type: 'native' }, { address: 'token-b', type: 'native' }],
    }))

    await fetchTokens('node-a:6000', { addresses: [' token-a ', 'token-b', 'token-a', ''] })
    expect(fetch).toHaveBeenCalledWith('/api/tokens?node=node-a%3A6000&addresses=token-a%2Ctoken-b', undefined)

    vi.mocked(fetch).mockClear()
    await expect(fetchTokens('node-a:6000', { addresses: [] })).resolves.toEqual({ tokens: [] })
    expect(fetch).not.toHaveBeenCalled()
  })

  it('preserves the server cursor and requests a bounded next page', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: [], next_cursor: '512' }))
    await expect(fetchTokens('node', { type: 'bridged', cursor: '256', limit: 256 })).resolves.toEqual({ tokens: [], next_cursor: '512' })
    expect(fetch).toHaveBeenCalledWith('/api/tokens?node=node&type=bridged&cursor=256&limit=256', undefined)
  })

  it('requests all registered asset types as a bounded abortable page', async () => {
    const controller = new AbortController()
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: [{ address: 'FB', type: 'system' }], next_cursor: '256' }))
    await expect(fetchTokens('node', { type: 'all', limit: 256 }, controller.signal)).resolves.toMatchObject({
      tokens: [{ address: 'FB', type: 'system' }], next_cursor: '256',
    })
    expect(fetch).toHaveBeenCalledWith('/api/tokens?node=node&type=all&limit=256', { signal: controller.signal })
  })

  it('enriches a whole page with one custom metadata read and does not retain its identities globally', async () => {
    const getItem = vi.fn(() => '{}')
    vi.stubGlobal('localStorage', { getItem })
    const assets = Array.from({ length: 256 }, (_, i) => ({
      address: `br_page_only_${i}`, type: 'bridged', native_chain: 'eth', native_contract: `0x${(i + 1000).toString(16).padStart(40, '0')}`,
      icon_url: `/api/token-icon?addr=br_page_only_${i}`,
    }))
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: assets }))
    const result = await fetchTokens('node', { type: 'all', limit: 256 })
    expect(result.tokens).toHaveLength(256)
    expect(getItem).toHaveBeenCalledTimes(1)
    expect(needsAssetIdentity(assets[0].address)).toBe(true)
    expect(assetMetadataForAddress(assets[0].address)).toBeUndefined()
    const pair = `${assets[0].address}_${assets[1].address}`
    expect(assetPairIdentityForKey(pair)).toBeUndefined()
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: assets.slice(0, 2) }))
    await fetchTokens('node', { addresses: assets.slice(0, 2).map(asset => asset.address) })
    expect(needsAssetIdentity(assets[0].address)).toBe(false)
    expect(assetPairIdentityForKey(pair)).toEqual({ base: assets[0].address, quote: assets[1].address })
    expect(assetMetadataForAddress(assets[0].address)?.icon_url).toBe(assets[0].icon_url)
  })

  it('binds a backend icon only to its exact AssetID', async () => {
    const first = `br_${'a'.repeat(64)}`
    const second = `br_${'b'.repeat(64)}`
    const icon = `/api/token-icon?node=node-a&addr=${first}`
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({
      tokens: [
        { address: first, type: 'bridged', native_chain: 'eth', icon_url: icon },
        { address: second, type: 'bridged', native_chain: 'eth', icon_url: icon },
      ],
    }))
    await fetchTokens('node-a', { addresses: [first, second] })
    expect(assetMetadataForAddress(first)?.icon_url).toBe(icon)
    expect(assetMetadataForAddress(second)?.icon_url).toBeUndefined()
  })

  it('does not retain page precisions, and reads remembered precisions without storage IO', async () => {
    const getItem = vi.fn(() => '{}')
    vi.stubGlobal('localStorage', { getItem })
    const assets = Array.from({ length: 256 }, (_, i) => ({
      address: `br_precision_page_${i}`, native_chain: 'eth', native_contract: '0xdac17f958d2ee523a2206206994597c13d831ec7',
    }))
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: assets }))
    const page = await fetchTokens('node', { type: 'all', limit: 256 })
    expect(page.tokens.every(token => token.decimals === 6)).toBe(true)
    expect(getItem).toHaveBeenCalledTimes(1)
    for (const asset of assets) expect(getKnownDecimals(asset.address)).toBeUndefined()

    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ tokens: assets.slice(0, 2) }))
    await fetchTokens('node', { addresses: assets.slice(0, 2).map(asset => asset.address) })
    expect(getItem).toHaveBeenCalledTimes(3)
    for (let i = 0; i < 10_000; i++) {
      expect(toRawAmt('2', assets[i % 2].address)).toBe('2000000')
    }
    expect(getItem).toHaveBeenCalledTimes(3)
    expect(getKnownDecimals(assets[2].address)).toBeUndefined()
    expect(fetch).toHaveBeenCalledTimes(2)
  })
})
