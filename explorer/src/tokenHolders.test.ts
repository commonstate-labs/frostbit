import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { APIRequestError, fetchTokenHolders } from './api'
import { TOKEN_HOLDER_FIELDS, validateTokenHoldersPage, type TokenHolder, type TokenHoldersPage } from './tokenHolders'

function holder(address: string, values: Partial<TokenHolder>): TokenHolder {
  const row = { address, ...Object.fromEntries(TOKEN_HOLDER_FIELDS.map(field => [field, '0'])), ...values } as TokenHolder
  row.total = TOKEN_HOLDER_FIELDS.reduce((sum, field) => sum + BigInt(row[field]), 0n).toString()
  return row
}
function page(items: TokenHolder[] = []): TokenHoldersPage {
  return { version: 1, asset_id: 'FB', indexed_height: 200, baseline_height: 100, source_node: 'node-1', items, has_more: false, next_cursor: '' }
}
const response = (body: unknown, status = 200) => ({ ok: status < 400, status, text: async () => JSON.stringify(body) }) as Response

describe('holder API boundaries', () => {
  beforeEach(() => vi.stubGlobal('fetch', vi.fn()))
  afterEach(() => vi.unstubAllGlobals())

  it('requests one exact asset and opaque cursor with cancellation', async () => {
    const assetID = `br_${'cd'.repeat(32)}`
    const signal = new AbortController().signal
    vi.mocked(fetch).mockResolvedValue(response({ ...page(), asset_id: assetID }))
    await fetchTokenHolders(assetID, { limit: 25, cursor: 'generation:asset/owner+=', signal })
    expect(fetch).toHaveBeenCalledExactlyOnceWith(`/api/token/holders?asset_id=${assetID}&limit=25&cursor=generation%3Aasset%2Fowner%2B%3D`, { signal })
  })

  it('preserves enormous, locked-only, claims-only and protocol holdings without Number conversion', () => {
    const value = page([
      holder('0x1111111111111111111111111111111111111111', { witness_locked_balance: '90071992547409931234567890123456789' }),
      holder('0x2222222222222222222222222222222222222222', { claim_total: '555' }),
      holder('__runtime_fee_pool__', { balance: '999' }),
    ])
    expect(validateTokenHoldersPage(value, 'FB', 50)).toBe(value)
    expect(value.items[0].total).toBe('90071992547409931234567890123456789')
  })

  it.each([0, 201, 2.5])('rejects unbounded or invalid page size %s before querying', async limit => {
    await expect(fetchTokenHolders('FB', { limit })).rejects.toThrow('Invalid token holder query')
    expect(fetch).not.toHaveBeenCalled()
  })

  it('rejects malformed asset IDs and oversized cursors before querying', async () => {
    await expect(fetchTokenHolders('../FB')).rejects.toThrow()
    await expect(fetchTokenHolders('FB', { cursor: 'x'.repeat(2049) })).rejects.toThrow()
    expect(fetch).not.toHaveBeenCalled()
  })

  it.each([409, 503])('preserves HTTP %s for reset versus unavailable UI', async status => {
    vi.mocked(fetch).mockResolvedValue(response({ code: status === 409 ? 'INVALID_CURSOR' : 'HOLDERS_NOT_READY', error: 'not ready' }, status))
    await expect(fetchTokenHolders('FB')).rejects.toMatchObject({ status, name: 'APIRequestError' })
    await expect(fetchTokenHolders('FB')).rejects.toBeInstanceOf(APIRequestError)
  })

  it('rejects incorrect totals, duplicate owners, number amounts and over-budget responses', () => {
    const one = holder('0x1111111111111111111111111111111111111111', { balance: '1' })
    expect(() => validateTokenHoldersPage(page([{ ...one, total: '2' }]), 'FB', 50)).toThrow('total')
    expect(() => validateTokenHoldersPage(page([one, one]), 'FB', 50)).toThrow('identity')
    expect(() => validateTokenHoldersPage(page([{ ...one, balance: 1 } as unknown as TokenHolder]), 'FB', 50)).toThrow('amount')
    expect(() => validateTokenHoldersPage(page([one]), 'other', 50)).toThrow('page')
    expect(() => validateTokenHoldersPage(page([one]), 'FB', 0)).toThrow('page')
    expect(() => validateTokenHoldersPage({ ...page(), has_more: true, next_cursor: 'next' }, 'FB', 50)).toThrow('empty')
  })

  it.each([49, 50, 51, 199, 200])('validates the requested page boundary at %s holders', count => {
    const items = Array.from({ length: count }, (_, i) => holder(`0x${(i + 1).toString(16).padStart(40, '0')}`, { balance: '1' }))
    expect(validateTokenHoldersPage(page(items), 'FB', 200).items).toHaveLength(count)
    if (count > 50) expect(() => validateTokenHoldersPage(page(items), 'FB', 50)).toThrow()
  })
})
