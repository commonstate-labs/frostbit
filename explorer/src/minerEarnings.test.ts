// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchMinerEarnings, formatMinerEarningAmount, minerEarningAssetLabel, MinerEarningsRequestError, validateMinerEarningsPage } from './minerEarnings'
import { explorerStore } from './explorerStore'

const address = `0x${'ab'.repeat(20)}`, other = `0x${'cd'.repeat(20)}`
const large = '900719925474099312345678'
const asset = { asset_id: FB_ASSET_ID, block_proposer: large, block_active: '1', spot_fee: '0', total: '900719925474099312345679' }
const block = { height: '9007199254740993123', block_id: 'block-9007199254740993123-id', fb_reward: large, reward_address: other, spot_fee_asset_count: '2' }
const reward = { height: block.height, block_id: block.block_id, kind: 'BLOCK_PROPOSER', asset_id: FB_ASSET_ID, amount: large, reward_address: other }
function page(items: unknown[] = [asset], changes: object = {}) {
  return { schema_version: 1, generation: 'gen1', source_node: 'source:123', address, first_height: '20', indexed_height: block.height,
    indexed_block_id: block.block_id, partial: true, missing_blocks: '2', produced_blocks: '9007199254740993122', retention_limit: 1000,
    detail_available: true, detail_pruned: false, retained_from_height: '0', fb: asset, items, has_more: false, next_cursor: '', ...changes }
}
beforeEach(() => { explorerStore.current = ''; localStorage.clear() })
afterEach(() => { vi.unstubAllGlobals(); explorerStore.current = ''; localStorage.clear() })

describe('miner earnings exact response boundary', () => {
  it('preserves amounts, heights and counts above safe integer precision', () => {
    expect(validateMinerEarningsPage(page(), address, 'summary', 20).items[0]?.total).toBe('900719925474099312345679')
    expect(validateMinerEarningsPage(page([block]), address, 'blocks', 20).produced_blocks).toBe('9007199254740993122')
    expect(formatMinerEarningAmount(large, FB_ASSET_ID)).toEqual({ value: '9007199254740993.12345678', raw: false })
    expect(formatMinerEarningAmount('1', FB_ASSET_ID)).toEqual({ value: '0.00000001', raw: false })
    expect(validateMinerEarningsPage(page([reward]), address, 'rewards', 20, block.height).items[0]?.reward_address).toBe(other)
  })

  it('keeps unrelated assets distinct and never guesses precision or names', () => {
    const id = `0x${'ef'.repeat(32)}`
    localStorage.setItem('frostbit.asset-metadata.v1', JSON.stringify({ [`asset:${id}`]: { symbol: 'FB', decimals: 8 } }))
    expect(minerEarningAssetLabel(id)).toBe(id)
    expect(formatMinerEarningAmount(large, id)).toEqual({ value: large, raw: true })
    const foreign = { asset_id: id, block_proposer: '0', block_active: '0', spot_fee: large, total: large }
    expect(validateMinerEarningsPage(page([asset, foreign]), address, 'summary', 20).items).toHaveLength(2)
  })

  it.each([
    { address: other }, { first_height: '18446744073709551616' }, { indexed_height: 9007199254740992 },
    { produced_blocks: 2 }, { missing_blocks: '-1' }, { first_height: '099' }, { generation: '' },
    { has_more: true }, { has_more: false, next_cursor: 'extra' }, { retention_limit: 2000 },
    { fb: { ...asset, total: large } }, { retained_from_height: '18446744073709551615' },
  ])('rejects malformed scope, integer or pagination metadata %#', changes => {
    expect(() => validateMinerEarningsPage(page([asset], changes), address, 'summary', 20)).toThrow()
  })

  it('rejects duplicate entries, inexact totals, ascending blocks and wrong height filters', () => {
    expect(() => validateMinerEarningsPage(page([asset, asset]), address, 'summary', 20)).toThrow('Duplicate')
    expect(() => validateMinerEarningsPage(page([{ ...asset, total: large }]), address, 'summary', 20)).toThrow('total')
    expect(() => validateMinerEarningsPage(page([asset, { ...asset, asset_id: 'BTC' }]), address, 'summary', 1)).toThrow()
    expect(() => validateMinerEarningsPage(page([{ ...block, height: '25' }, block]), address, 'blocks', 20)).toThrow('identity')
    expect(() => validateMinerEarningsPage(page([reward]), address, 'rewards', 20, '42')).toThrow('identity')
    expect(() => validateMinerEarningsPage(page([{ ...reward, kind: 'RUNTIME_FEE' }]), address, 'rewards', 20)).toThrow()
    expect(() => validateMinerEarningsPage(page([{ ...reward, amount: 9007199254740992 }]), address, 'rewards', 20)).toThrow()
  })

  it('accepts a ready empty range without inventing earnings', () => {
    const zero = { asset_id: FB_ASSET_ID, block_proposer: '0', block_active: '0', spot_fee: '0', total: '0' }
    expect(validateMinerEarningsPage(page([], { fb: zero, produced_blocks: '0' }), address, 'summary', 20).items).toEqual([])
  })

  it('counts a zero reward block without inventing its historical payout address', () => {
    const zero = { ...block, fb_reward: '0', spot_fee_asset_count: '0', reward_address: '' }
    expect(validateMinerEarningsPage(page([zero]), address, 'blocks', 20).items[0]?.reward_address).toBe('')
    expect(() => validateMinerEarningsPage(page([{ ...zero, fb_reward: '1' }]), address, 'blocks', 20)).toThrow('recipient')
    expect(() => validateMinerEarningsPage(page([{ ...zero, spot_fee_asset_count: '1' }]), address, 'blocks', 20)).toThrow('recipient')
  })
})

describe('miner earnings API query budget', () => {
  it('binds hot identity, cursor, height, abort signal and Explorer base without selected node', async () => {
    explorerStore.current = 'https://explorer.example'
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify(page([reward]))))
    vi.stubGlobal('fetch', fetcher)
    const controller = new AbortController()
    await fetchMinerEarnings(address, 'rewards', { height: block.height, cursor: 'a+/=', signal: controller.signal })
    expect(fetcher).toHaveBeenCalledTimes(1)
    const [url, init] = fetcher.mock.calls[0]!
    const parsed = new URL(url)
    expect(parsed.origin).toBe('https://explorer.example')
    expect(parsed.pathname).toBe('/api/miner/earnings')
    expect([...parsed.searchParams]).toEqual([['address', address], ['view', 'rewards'], ['limit', '20'], ['cursor', 'a+/='], ['height', block.height]])
    expect(parsed.searchParams.has('node')).toBe(false)
    expect(init).toEqual({ cache: 'no-store', signal: controller.signal })
  })

  it('rejects invalid requests before fetching', async () => {
    const fetcher = vi.fn(); vi.stubGlobal('fetch', fetcher)
    await expect(fetchMinerEarnings('invalid', 'summary')).rejects.toThrow('query')
    for (const limit of [0, 101, 1.5, NaN]) await expect(fetchMinerEarnings(address, 'summary', { limit })).rejects.toThrow('query')
    await expect(fetchMinerEarnings(address, 'blocks', { height: '1' })).rejects.toThrow('query')
    await expect(fetchMinerEarnings(address, 'rewards', { height: '1e10' })).rejects.toThrow('query')
    await expect(fetchMinerEarnings(address, 'summary', { cursor: 'x'.repeat(2049) })).rejects.toThrow('query')
    expect(fetcher).not.toHaveBeenCalled()
  })

  it.each([[503, 'EARNINGS_NOT_READY'], [409, 'INVALID_CURSOR'], [400, 'INVALID_QUERY']] as const)('preserves %s error semantics', async (status, code) => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: 'not available', code }), { status })))
    const error = await fetchMinerEarnings(address, 'summary').catch(error => error)
    expect(error).toBeInstanceOf(MinerEarningsRequestError)
    expect(error).toMatchObject({ status, code })
  })

  it('cancels oversized streamed responses instead of retaining an unbounded page', async () => {
    const cancel = vi.fn()
    const body = new ReadableStream<Uint8Array>({ start(controller) { controller.enqueue(new Uint8Array(512 * 1024 + 1)) }, cancel })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(body)))
    await expect(fetchMinerEarnings(address, 'summary')).rejects.toThrow('too large')
    expect(cancel).toHaveBeenCalledTimes(1)
  })
})
