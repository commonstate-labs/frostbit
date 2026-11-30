// @vitest-environment happy-dom
import 'fake-indexeddb/auto'
import { expect, it } from 'vitest'
import { cacheMessagePage, readCachedMessages, messageScope, cachedGroup, type MessagePage } from './userMessageCache'

function page(network: string, address: string, first: number, last: number): MessagePage {
  return { network_id: network, address, indexed_height: last, partial: false,
    groups: [{ kind: 'TRANSFER_IN', first, last }],
    items: Array.from({ length: last - first + 1 }, (_, i) => ({ key: `event-${first + i}`, seq: first + i, record: { owner: address, kind: 'TRANSFER_IN', height: first + i } })) }
}
it('retains browser history beyond 100, deduplicates and isolates wallets and network resets', async () => {
  const a = page('chain-one', 'alice', 1, 100)
  expect(await cacheMessagePage(a, a.groups[0])).toBe(false)
  const b = page('chain-one', 'alice', 51, 150)
  expect(await cacheMessagePage(b, b.groups[0])).toBe(false)
  await cacheMessagePage(b, b.groups[0])
  const older = await readCachedMessages(messageScope('chain-one', 'alice'), '', 100, 50)
  expect(older.total).toBe(150); expect(older.items[49].seq).toBe(1)
  expect((await readCachedMessages(messageScope('chain-one', 'bob'), '', 0, 50)).total).toBe(0)
  expect((await readCachedMessages(messageScope('chain-two', 'alice'), '', 0, 50)).total).toBe(0)
})
it('records a permanent gap when an offline client misses more than the retained window', async () => {
  const a = page('gap-chain', 'alice', 1, 100); await cacheMessagePage(a, a.groups[0])
  const b = page('gap-chain', 'alice', 201, 300)
  expect(await cacheMessagePage(b, b.groups[0])).toBe(true)
  const c = page('gap-chain', 'alice', 202, 301)
  expect(await cacheMessagePage(c, c.groups[0])).toBe(true)
  expect((await cachedGroup(messageScope('gap-chain', 'alice'), 'TRANSFER_IN'))?.last).toBe(301)
})
it('never advances coverage from a partial page or a mismatched owner', async () => {
  const a = page('partial-chain', 'alice', 1, 100); a.items = a.items.slice(50)
  await expect(cacheMessagePage(a, a.groups[0])).rejects.toThrow()
  expect(await cachedGroup(messageScope('partial-chain', 'alice'), 'TRANSFER_IN')).toBeUndefined()
  const b = page('partial-chain', 'alice', 1, 1); b.items[0].record.owner = 'bob'
  await expect(cacheMessagePage(b, b.groups[0])).rejects.toThrow()
})
