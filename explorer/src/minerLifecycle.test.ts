// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchMinerDistribution, fetchMinerLifecycle, fetchMinerList, formatMinerVersion, resolveProbationDeadline } from './minerLifecycle'
import { explorerStore } from './explorerStore'

const address = `0x${'12'.repeat(20)}`
const txID = `0x${'34'.repeat(32)}`
function state() {
  return { schema_version: 1, chain_id: '50120', address, node_address: address, observed_height: '9007199254740993123', consistent: true,
    account: { exists: true, is_miner: false, finalized_nonce: '9007199254740993124', miner_locked: '900719925474099312345678' },
    exit: { phase: 'exit_pending', blockers: [] }, custody: { complete: true, duties: [] }, mining_and_custody_clear: true }
}
const fetchMock = vi.fn()
beforeEach(() => { fetchMock.mockReset(); vi.stubGlobal('fetch', fetchMock); explorerStore.current = 'https://explorer.example' })
afterEach(() => { vi.unstubAllGlobals(); explorerStore.current = '' })
describe('miner lifecycle client', () => {
  it('keeps heights and amounts as strings and forwards abort/query context', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify(state())))
    const controller = new AbortController()
    const result = await fetchMinerLifecycle('node-a:6000', address, { signal: controller.signal })
    expect(result.observed_height).toBe('9007199254740993123')
    expect(result.account.miner_locked).toBe('900719925474099312345678')
    expect(fetchMock).toHaveBeenCalledWith(`https://explorer.example/api/miner/status?node=node-a%3A6000&address=${address}`, { signal: controller.signal, cache: 'no-store' })
  })
  it.each([undefined, 0, 3])('accepts exiting count %s, including older nodes without this field', async exiting => {
    const network = { active_count: 19, probation_count: 0, exiting_count: exiting, processed_height: state().observed_height }
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ ...state(), network })))
    expect((await fetchMinerLifecycle('node-a', address)).network?.exiting_count).toBe(exiting)
  })
  it.each([-1, 1.5, Number.MAX_SAFE_INTEGER + 1, '3', null])('rejects invalid exiting count %s', async exiting => {
    const network = { active_count: 19, probation_count: 0, exiting_count: exiting, processed_height: state().observed_height }
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ ...state(), network })))
    await expect(fetchMinerLifecycle('node-a', address)).rejects.toThrow('Invalid network miner counts')
  })
  it.each([
    { ...state(), address: `0x${'ff'.repeat(20)}` },
    { ...state(), custody: { complete: 'true', duties: [] } },
    { ...state(), custody: { complete: true, duties: [null] } },
    { ...state(), observed_height: 9007199254740991 },
    { ...state(), network: { active_count: -1, probation_count: 0, processed_height: '1' } },
  ])('rejects malformed state instead of displaying clear duties', async bad => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify(bad)))
    await expect(fetchMinerLifecycle('node-a', address)).rejects.toThrow()
  })
  it('preserves an explicitly unknown projection, but never substitutes a failed request', async () => {
    const unknown = { ...state(), consistent: false, custody: { complete: false, duties: [] }, exit: { phase: 'unknown', blockers: [] }, error: 'state changed' }
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify(unknown)))
    expect((await fetchMinerLifecycle('node-a', address)).error).toBe('state changed')
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ error: 'node unavailable' }), { status: 503 }))
    await expect(fetchMinerLifecycle('node-a', address)).rejects.toThrow('node unavailable')
  })
  it('requires the response to carry the requested transaction receipt', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify(state())))
    await expect(fetchMinerLifecycle('node-a', address, { txID })).rejects.toThrow('does not match')
  })
  it('preserves a commit-window error when the unknown response has no receipt', async () => {
    const unknown = { ...state(), consistent: false, custody: { complete: false, duties: [] }, exit: { phase: 'unknown', blockers: [] }, error: 'finalized runtime and StateDB identities differ' }
    fetchMock.mockResolvedValue(new Response(JSON.stringify(unknown)))
    const result = await fetchMinerLifecycle('node-a', address, { txID })
    expect(result.consistent).toBe(false)
    expect(result.error).toBe(unknown.error)
    expect(result.receipt).toBeUndefined()
  })

  it('requests just the selected node’s bounded, complete network distribution', async () => {
    const distribution = { observed_height: '9007199254740993123', total: 3200, unknown: 2, countries: { DE: 3197, JP: 1 } }
    const controller = new AbortController()
    fetchMock.mockResolvedValueOnce(Response.json(distribution))
    expect(await fetchMinerDistribution('node-a:6000', { signal: controller.signal })).toEqual(distribution)
    expect(fetchMock).toHaveBeenCalledWith('https://explorer.example/api/miner/distribution?node=node-a%3A6000', { signal: controller.signal, cache: 'no-store' })
    for (const invalid of [
      { observed_height: 3 }, { observed_height: '0' }, { observed_height: '18446744073709551616' },
      { total: 3201, unknown: 3 }, { unknown: -1 }, { unknown: 3 },
      { countries: [] }, { countries: { de: 3198 } }, { countries: { USA: 3198 } }, { countries: { ZZ: 3198 } },
      { countries: { US: 0, DE: 3198 } }, { countries: { DE: 1.5, US: 3196.5 } },
    ]) {
      fetchMock.mockResolvedValueOnce(Response.json({ ...distribution, ...invalid }))
      await expect(fetchMinerDistribution('node-a')).rejects.toThrow('Invalid miner distribution')
    }
    fetchMock.mockResolvedValueOnce(Response.json({ ...distribution, padding: '市'.repeat(350_000) }))
    await expect(fetchMinerDistribution('node-a')).rejects.toThrow('too large')
    fetchMock.mockResolvedValueOnce(Response.json(distribution, { status: 503 }))
    await expect(fetchMinerDistribution('node-a')).rejects.toThrow('503')
  })

  it('accepts up to 3200 city points and limits the decoded distribution to 1 MiB', async () => {
    const cities = Array.from({ length: 3200 }, (_, index) => ({
      country_code: 'DE', city: '市'.repeat(40) + String(index).padStart(8, '0'),
      lat: 50.5, lon: 12.3, count: 1,
    }))
    const data = { observed_height: '100', total: 3200, countries: { DE: 3200 }, unknown: 0, cities }
    const raw = JSON.stringify(data)
    const atLimit = raw + ' '.repeat(1024 * 1024 - new TextEncoder().encode(raw).length)
    fetchMock.mockResolvedValueOnce(new Response(atLimit))
    expect((await fetchMinerDistribution('node-a')).cities).toHaveLength(3200)
    fetchMock.mockResolvedValueOnce(new Response(atLimit + ' '))
    await expect(fetchMinerDistribution('node-a')).rejects.toThrow('too large')
  })

  it('retains valid countries if city coordinates, names or per-country totals are invalid', async () => {
    const data = { observed_height: '100', total: 4, countries: { DE: 2, JP: 1 }, unknown: 1 }
    const point = { country_code: 'DE', city: 'Berlin', lat: 52.5, lon: 13.4, count: 1 }
    fetchMock.mockResolvedValueOnce(Response.json({ ...data, cities: [point] }))
    expect((await fetchMinerDistribution('node-a')).cities).toEqual([point])
    const badCities = [
      null, {}, [null], Array(5).fill(point), [point, { ...point, city: 'Bonn', count: 2 }],
      ...[{ city: ' ' }, { city: '市'.repeat(43) }, { city: 'unknown' }, { city: 'Ber\nlin' },
        { country_code: 'NO' }, { country_code: 'toString' },
        { lat: 90.1 }, { lat: '1' }, { lon: -180.1 }, { lon: 12.34 }, { lat: 0, lon: 0 },
        { count: 0 }, { count: 3 }, { count: 0.5 }].map(overrides => [{ ...point, ...overrides }]),
    ]
    for (const cities of badCities) {
      fetchMock.mockResolvedValueOnce(Response.json({ ...data, cities }))
      expect(await fetchMinerDistribution('node-a')).toEqual(data)
    }
  })

  it('validates miner list responses and forwards filter/cursor parameters', async () => {
    const payload = {
      schema_version: 1, chain_id: '50120', node_address: address, observed_height: '1234', observed_block_id: 'block-1234',
      consistent: true, state: 'active', has_more: true, scan_truncated: false, next_cursor: 'cur1',
      network: { active_count: 5, probation_count: 1, exiting_count: 0, processed_height: '1234' },
      items: [{ address, state: 'active', is_miner: true, miner_locked: '1000000000', join_height: '10', exit_height: '0', kicked: false, custody_duty_count: 1, has_custody_duty: true }],
    }
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify(payload)))
    const res = await fetchMinerList('node-a:6000', { state: 'active', limit: 25, cursor: 'prev' })
    expect(res.items).toHaveLength(1)
    expect(res.next_cursor).toBe('cur1')
    expect(fetchMock).toHaveBeenCalledWith('https://explorer.example/api/miner/list?node=node-a%3A6000&state=active&limit=25&cursor=prev', { signal: undefined, cache: 'no-store' })

    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...payload, items: [{ ...payload.items[0], miner_locked: 100 }] })))
    await expect(fetchMinerList('node-a:6000')).rejects.toThrow('Invalid miner list response')

                                                                                                                           
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...payload, earnings: { available: false } })))
    expect((await fetchMinerList('node-a:6000')).earnings).toEqual({ available: false })

    const validEarnings = {
      available: true, generation: 'gen-1', source_node: 'node-a:6000', first_height: '1',
      indexed_height: '1234', indexed_block_id: 'block-1234', partial: false, missing_blocks: '0',
      totals: { [address]: '9007199254740993123456' },
    }
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...payload, earnings: validEarnings })))
    expect((await fetchMinerList('node-a:6000')).earnings).toEqual(validEarnings)

    for (const badEarnings of [
      { available: 'yes' },
      { available: false, totals: { [address]: '0' } },
      { ...validEarnings, totals: {} },                        
      { ...validEarnings, totals: { [address]: '1', [`0x${'ff'.repeat(20)}`]: '1' } },                   
      { ...validEarnings, totals: { [address]: '-1' } },
      { ...validEarnings, first_height: '1235', indexed_height: '1234' },
      { ...validEarnings, partial: 'false' },
    ]) {
      fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...payload, earnings: badEarnings })))
      await expect(fetchMinerList('node-a:6000')).rejects.toThrow('Invalid miner list earnings')
    }
  })

  it('resolves exact BigInt probation deadlines on mainnet and small non-mainnet networks', () => {
                                                                                                                      
    expect(resolveProbationDeadline({ chainId: '51025', joinHeight: '100', observedHeight: '1000' })).toEqual({
      endHeight: '17380', probationBlocks: '17280', reached: false, remainingBlocks: '16380',
    })
    expect(resolveProbationDeadline({
      chainId: '51025', joinHeight: '9007199254740993123', observedHeight: '9007199254741010403',
      network: { active_count: 500, probation_count: 100, processed_height: '9007199254741010403' },
    })).toEqual({
      endHeight: '9007199254741010403', probationBlocks: '17280', reached: true, remainingBlocks: '0',
    })
    expect(resolveProbationDeadline({ chainId: '51025', joinHeight: '100' })).toEqual({
      endHeight: '17380', probationBlocks: '17280', reached: null, remainingBlocks: null,
    })

                                                                                               
    expect(resolveProbationDeadline({
      chainId: '50120', joinHeight: '50', observedHeight: '65',
      network: { active_count: 29, probation_count: 10, processed_height: '65' },
    })).toEqual({
      endHeight: '70', probationBlocks: '20', reached: false, remainingBlocks: '5',
    })
    expect(resolveProbationDeadline({
      chainId: '50120', joinHeight: '50', observedHeight: '80',
      network: { active_count: 30, probation_count: 0, processed_height: '80' },
    })).toEqual({
      endHeight: '70', probationBlocks: '20', reached: true, remainingBlocks: '0',
    })
    expect(resolveProbationDeadline({
      chainId: '50120', joinHeight: '50', observedHeight: '65',
      network: { active_count: 30, probation_count: 1, processed_height: '65' },
    })).toBeNull()
    expect(resolveProbationDeadline({ chainId: '50120', joinHeight: '50', observedHeight: '65' })).toBeNull()
    expect(resolveProbationDeadline({
      chainId: '50120', joinHeight: '50', observedHeight: '65',
      network: { active_count: 10, probation_count: 1, processed_height: '64' },
    })).toBeNull()

                                                 
    expect(resolveProbationDeadline({ chainId: '0', joinHeight: '10' })).toBeNull()
    expect(resolveProbationDeadline({ chainId: '51025', joinHeight: 'bad' })).toBeNull()
    expect(resolveProbationDeadline({ chainId: '51025', joinHeight: '10', observedHeight: 'bad' })).toBeNull()
  })

  it('validates optional dex_version and build_commit fields on list and status responses', async () => {
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...state(), dex_version: 'v1.2.3-rc.1', build_commit: 'abcdef0123' })))
    const statusRes = await fetchMinerLifecycle('node-a', address)
    expect(statusRes.dex_version).toBe('v1.2.3-rc.1')
    expect(statusRes.build_commit).toBe('abcdef0123')

    for (const badStatus of [
      { ...state(), dex_version: '' },
      { ...state(), dex_version: 'v1.0<script>' },
      { ...state(), dex_version: 'a'.repeat(65) },
      { ...state(), build_commit: 'ABCDEF0' },
      { ...state(), build_commit: 'abc123' },
      { ...state(), dex_version: 123 },
    ]) {
      fetchMock.mockResolvedValueOnce(new Response(JSON.stringify(badStatus)))
      await expect(fetchMinerLifecycle('node-a', address)).rejects.toThrow('Invalid miner status response')
    }

    const listPayload = {
      schema_version: 1, chain_id: '51025', node_address: address, observed_height: '10', observed_block_id: 'block-10',
      consistent: true, state: 'all', has_more: false, scan_truncated: false,
      items: [{ address, state: 'active', is_miner: true, miner_locked: '100', join_height: '1', exit_height: '0', kicked: false, dex_version: 'dev', build_commit: '0123456789abcdef', custody_duty_count: 0, has_custody_duty: false }],
    }
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify(listPayload)))
    expect((await fetchMinerList('node-a')).items[0]?.dex_version).toBe('dev')

    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ ...listPayload, items: [{ ...listPayload.items[0], dex_version: '../bad' }] })))
    await expect(fetchMinerList('node-a')).rejects.toThrow('Invalid miner list response')

    expect(formatMinerVersion()).toBe('—')
    expect(formatMinerVersion('v1.2.3', 'abcdef0123')).toBe('v1.2.3')
    expect(formatMinerVersion('dev', 'abcdef0123')).toBe('dev (abcdef0)')
    expect(formatMinerVersion('dev')).toBe('dev')
  })
})
