// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { fetchWalletTransactionReceipt } from './api'
import { explorerStore } from './explorerStore'
import { useMarketPreview } from './useMarketPreview'

vi.mock('./api', () => ({ fetchWalletTransactionReceipt: vi.fn() }))

const node = ref('auto')
const pair = ref('FB_DAI')
const account = ref('trader')
const connected = ref(true)
const ticket = 'a'.repeat(32)
const submitted = { txId: 'one', previewTicket: ticket }
const snapshot = {
  node: 'auto', pair: 'FB_DAI', kind: 'snapshot', optimistic: true, base_height: 21,
  base_hash: 'parent', revision: 2, pool_seq: 4,
  asks: [{ price: '9007199254740993', amount: '400000000' }, { price: '9007199254740992', amount: '1' }],
}
const personal = { ...snapshot, order_updates: [{ tx_id: 'one', filled: '2' }] }
let scope: ReturnType<typeof effectScope>
let preview: ReturnType<typeof useMarketPreview>

beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(fetchWalletTransactionReceipt).mockReset()
  explorerStore.current = ''
  node.value = 'auto'
  pair.value = 'FB_DAI'
  account.value = 'trader'
  connected.value = true
  scope = effectScope()
  preview = scope.run(() => useMarketPreview(node, pair, connected, () => account.value))!
})
afterEach(() => {
  scope.stop()
  vi.useRealTimers()
})

it('applies absolute levels, detects a missing delta and requests a single replacement snapshot', () => {
  const refresh = vi.fn()
  preview.consume(snapshot, refresh)
  expect(preview.book.value?.asks.map(l => l.price)).toEqual(['9007199254740992', '9007199254740993'])
  const delta = { ...snapshot, kind: 'delta', revision: 3, previous: 2, pool_seq: 5, asks: [
    { price: '9007199254740992', amount: '0' }, { price: '9007199254740993', amount: '300000000' },
  ] }
  preview.consume(delta, refresh)
  expect(preview.book.value?.asks).toMatchObject([{ amount: '300000000', total: '27021597764222979' }])
  preview.consume({ ...delta, revision: 5, previous: 4 }, refresh)
  preview.consume({ ...delta, revision: 6, previous: 5 }, refresh)
  expect(preview.book.value).toBeNull()
  expect(refresh).toHaveBeenCalledTimes(1)
  preview.consume({ ...snapshot, revision: 7 }, refresh)
  expect(preview.book.value?.asks).toHaveLength(2)
  connected.value = false
  expect(preview.book.value).toBeNull()
  connected.value = true
  preview.consume({ ...snapshot, revision: 1 }, refresh)
  expect(preview.book.value?.height).toBe(21)
  pair.value = 'BTC_DAI'
  preview.consume(snapshot, refresh)
  expect(preview.book.value).toBeNull()
})

it('bridges partial finalization without repainting the intermediate book or extending a failed handoff', () => {
  const refresh = vi.fn()
  preview.consume(snapshot, refresh)
  const old = preview.book.value
  preview.consume({ finalized_height: 22 }, refresh)
  preview.consume({ ...snapshot, revision: 3 }, refresh)
  vi.advanceTimersByTime(50)
  expect(preview.book.value).toBe(old)
  preview.consume({ ...snapshot, revision: 4, base_height: 22, base_hash: 'next' }, refresh)
  vi.advanceTimersByTime(300)
  expect(preview.book.value?.height).toBe(22)
  const done = { ...snapshot, kind: 'finalized', optimistic: false, base_height: 23 }
  preview.consume(done, refresh)
  vi.advanceTimersByTime(200)
  preview.consume(done, refresh)
  vi.advanceTimersByTime(101)
  expect(preview.book.value).toBeNull()
  preview.consume({ ...snapshot, revision: 6 }, refresh)
  expect(preview.book.value).toBeNull()
})

it('removes only the projection on disconnect, and waits for an actual matching finalized receipt', async () => {
  vi.mocked(fetchWalletTransactionReceipt).mockResolvedValueOnce({ tx_id: 'one', error: 'not found' })
  await preview.track(Promise.resolve(submitted))
  preview.consume(personal)
  expect(preview.pending.value[0].order?.filled).toBe('2')
  connected.value = false
  expect(preview.pending.value[0].order).toBeUndefined()
  expect(preview.tickets.value).toEqual([ticket])
  connected.value = true
  preview.consume(personal)
  await vi.advanceTimersByTimeAsync(1501)
  expect(preview.pending.value[0].state).toBe('waiting')
  await preview.track(Promise.resolve({ txId: 'two', previewTicket: 'b'.repeat(32) }))
  vi.mocked(fetchWalletTransactionReceipt).mockImplementation(async (_, id) =>
    ({ tx_id: id, status: id === 'one' ? 'FAILED' : 'SUCCEED', block_height: 23 }))
  await vi.advanceTimersByTimeAsync(2000)
  preview.consume(personal)
  expect(preview.pending.value.map(p => [p.state, p.order])).toEqual([['confirmed', undefined], ['failed', undefined]])
  expect(preview.orderParams()).toEqual({})
})

it('expires stale depth and private results even if the receipt request hangs, without claiming failure', async () => {
  vi.mocked(fetchWalletTransactionReceipt).mockImplementation((_, __, signal) => new Promise((_, reject) => {
    signal!.addEventListener('abort', () => reject(new Error('offline')), { once: true })
  }))
  await preview.track(Promise.resolve(submitted))
  preview.consume(snapshot, vi.fn())
  preview.consume(personal)
  await vi.advanceTimersByTimeAsync(2501)
  expect(preview.book.value).toBeNull()
  expect(preview.pending.value[0]).toMatchObject({ state: 'absent', order: undefined, ticket })
  await vi.advanceTimersByTimeAsync(65000)
  expect(preview.pending.value[0]).toMatchObject({ state: 'unknown', ticket: '' })
  expect(preview.orderParams()).toEqual({})
})

it.each(['FAILED', 'SUCCEED'])('accepts a late %s receipt but never revives an expired prediction', async status => {
  const receipt = vi.mocked(fetchWalletTransactionReceipt).mockResolvedValue({ tx_id: 'one' })
  await preview.track(Promise.resolve(submitted))
  await vi.advanceTimersByTimeAsync(65_000)
  expect(preview.pending.value[0].state).toBe('unknown')
  expect(preview.orderParams()).toEqual({})
  const calls = receipt.mock.calls.length
  preview.consume(personal)
  expect(preview.pending.value[0].order).toBeUndefined()
  await vi.advanceTimersByTimeAsync(25_000)
  expect(receipt.mock.calls.length - calls).toBeLessThanOrEqual(4)
  receipt.mockResolvedValue({ tx_id: 'one', block_height: 37, status })
  await vi.advanceTimersByTimeAsync(30_000)
  expect(preview.pending.value[0].state).toBe(status === 'SUCCEED' ? 'confirmed' : 'failed')
  expect(vi.getTimerCount()).toBe(0)
})

it('isolates account changes, ignores stale responses and does not carry tickets to a new Explorer', async () => {
  const late = preview.track(Promise.resolve(submitted))
  account.value = 'other'
  await late
  expect(preview.pending.value).toEqual([])
  await preview.track(Promise.resolve(submitted))
  preview.consume(personal)
  preview.consume({ finalized_height: 22 })
  preview.consume(personal)
  expect(preview.pending.value[0].order).toBeUndefined()
  explorerStore.current = 'https://other.example'
  expect(preview.orderParams()).toEqual({})
  explorerStore.current = ''
})
