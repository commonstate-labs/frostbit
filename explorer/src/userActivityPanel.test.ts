// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18548"}
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import type { CachedMessage } from './userMessageCache'

const cache = vi.hoisted(() => ({ read: vi.fn(), write: vi.fn() }))
vi.mock('./userMessageCache', async (importOriginal) => ({
  ...await importOriginal<typeof import('./userMessageCache')>(),
  readCachedMessages: cache.read,
  cacheMessagePage: cache.write,
}))

vi.mock('./local20Wallet', async () => {
  const { reactive } = await import('vue')
  return {
    disconnectLocal20Wallet: vi.fn(),
    local20ChainId: '0xc3c8',
    local20Wallet: reactive({ address: '', chainId: '', walletId: '' }),
  }
})

type Message = {
  action: 'sub' | 'unsub'
  topic: string
  params?: { address: string; node: string; offset: string; limit: string; kind: string }
}

class ActivitySocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  static instances: ActivitySocket[] = []

  readyState = ActivitySocket.CONNECTING
  sent: Message[] = []
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null

  constructor(readonly url: string) {
    ActivitySocket.instances.push(this)
  }

  open() {
    this.readyState = ActivitySocket.OPEN
    this.onopen?.()
  }

  send(message: string) {
    this.sent.push(JSON.parse(message) as Message)
  }

  close() {
    this.readyState = ActivitySocket.CLOSED
  }

  push(address: string, note: string, offset = 0, total = offset + 1, network_id?: string) {
    this.onmessage?.({
      data: JSON.stringify({
        topic: 'user_activity',
        data: {
          address,
          network_id,
          total,
          offset,
          limit: 50,
          has_more: total > offset + 50,
          items: [{ key: note, record: { kind: 'BLOCK_REWARD_PROPOSER', height: 10, note } }],
        },
      }),
    })
  }
}

const alice = '0x1111111111111111111111111111111111111111'
const bob = '0x2222222222222222222222222222222222222222'
const localNode = '127.0.0.1:16000'
const legacyAddress = '0x67fb2e13ab2d81703eefb7080d7753c592ae0d6c'
let app: App<Element> | undefined

async function mount(node = localNode) {
  const { default: UserActivityPanel } = await import('./components/UserActivityPanel.vue')
  const props = reactive({ node })
  const root = document.createElement('div')
  app = createApp({ render: () => h(UserActivityPanel, { node: props.node }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  await nextTick()
  return { root, props }
}

function socket() {
  const sockets = ActivitySocket.instances
  const current = sockets[sockets.length - 1]
  if (!current) throw new Error('Expected a WebSocket connection')
  return current
}

function subscription(address: string, node = localNode, offset = 0): Message {
  return { action: 'sub', topic: 'user_activity', params: { address, node, kind: '', offset: String(offset), limit: '50' } }
}

async function selectLocalWallet(address = alice, chainId = '0xc3c8') {
  const { local20Wallet } = await import('./local20Wallet')
  Object.assign(local20Wallet, { address, chainId, walletId: address ? 'metamask' : '' })
  await nextTick()
}

beforeEach(async () => {
  vi.resetModules()
  cache.read.mockReset().mockResolvedValue({ items: [], total: 0 })
  cache.write.mockReset().mockResolvedValue(false)
  vi.stubGlobal('WebSocket', ActivitySocket)
  localStorage.clear()
  ActivitySocket.instances = []
  await selectLocalWallet('', '')
})

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

async function flushActivity() {
  for (let i = 0; i < 5; i++) { await Promise.resolve(); await nextTick() }
}

async function activateCache(network = 'local20-chain-20261117') {
  const { messageHistory } = await import('./userMessageHistory')
  Object.assign(messageHistory, { address: alice, network })
  return messageHistory
}

it.each(['slow write', 'failed write', 'failed read'] as const)('shows a network-matched live page despite %s', async mode => {
  await selectLocalWallet()
  const history = await activateCache()
  const slow = deferred<boolean>()
  if (mode === 'slow write') cache.write.mockReturnValue(slow.promise)
  if (mode === 'failed write') cache.write.mockRejectedValue(new Error('write failed'))
  if (mode === 'failed read') cache.read.mockRejectedValue(new Error('read failed'))
  const { root } = await mount()
  const connection = socket()
  connection.open()
  connection.push(alice, 'Newest live message', 0, 2310, history.network)
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Newest live message')
  expect(root.querySelector<HTMLButtonElement>('.ua-btn')?.disabled).toBe(false)
  expect(cache.write).toHaveBeenCalledOnce()
  slow.resolve(false)
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Newest live message')
})

function cachedRows(note: string, count = 1, height = 10): CachedMessage[] {
  return Array.from({ length: count }, (_, i) => ({ key: `${note}-${i}`, seq: count - i,
    record: { kind: 'BLOCK_REWARD_PROPOSER', height, note: `${note}-${i}` } }))
}

function pushCachedPage(connection: ActivitySocket, network: string, rows: CachedMessage[], offset = 0, total = rows.length, address = alice) {
  connection.onmessage?.({ data: JSON.stringify({ topic: 'user_activity', data: {
    address, network_id: network, items: rows, offset, total, limit: 50, groups: [], partial: false,
  } }) })
}

function changePage(root: HTMLElement, direction = '›') {
  const button = Array.from(root.querySelectorAll<HTMLButtonElement>('.pager-btn')).find(button => button.textContent === direction)
  expect(button?.disabled).toBe(false)
  button!.click()
}

it('scopes an empty message page to its reported history window even without a browser cache', async () => {
  await selectLocalWallet()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  connection.onmessage?.({ data: JSON.stringify({ topic: 'user_activity', data: {
    address: alice, offset: 0, items: [], total: 0, partial: true, complete_from_height: 181,
  } }) })
  await flushActivity()
  expect(root.querySelector('[role="tooltip"]')?.textContent).toContain('#181')
  expect(root.querySelector('.ua-empty')?.textContent).toBe('No activity in the available history')
  pushCachedPage(connection, 'new-network', [])
  await flushActivity()
  expect(root.querySelector('[role="tooltip"]')?.textContent ?? '').not.toContain('#181')
  expect(root.querySelector('.ua-empty')?.textContent).toBe('No activity yet')
})

it('rejects an old empty read and a stale page, then restores the large history after persistence', async () => {
  await selectLocalWallet()
  const history = await activateCache()
  const initialRead = deferred<{ items: CachedMessage[]; total: number }>()
  const write = deferred<boolean>()
  cache.read.mockReturnValueOnce(initialRead.promise)
  cache.write.mockReturnValue(write.promise)
  const { root } = await mount()
  const connection = socket()
  connection.open()
  const live = cachedRows('live', 1, 100)
  pushCachedPage(connection, history.network, live, 0, 2310)
  initialRead.resolve({ items: [], total: 0 })
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('live-0')

  cache.read.mockResolvedValue({ items: cachedRows('stale', 50, 50), total: 400_000 })
  history.version++
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('live-0')
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400000')

  cache.read.mockResolvedValue({ items: [...live, ...cachedRows('archived', 49, 50)], total: 400_001 })
  write.resolve(false)
  await flushActivity()
  expect(root.querySelectorAll('.ua-row')).toHaveLength(50)
  expect(root.querySelector('.ua-row')?.textContent).toContain('live-0')
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400001')
  expect(cache.read.mock.calls.every(call => call[3] === 50)).toBe(true)
})

it.each(['empty', 'short'] as const)('keeps deep cached history and its total when the server retention window is %s', async retained => {
  await selectLocalWallet()
  const history = await activateCache()
  cache.read.mockImplementation(async (_scope, _kind, offset) => ({ items: cachedRows(offset ? 'deep-history' : 'history', 50), total: 400_000 }))
  const { root } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  changePage(root, '»')
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('deep-history')
  expect(cache.read).toHaveBeenLastCalledWith(`${history.network}/${alice}`, '', 399_950, 50)
  const write = deferred<boolean>()
  cache.write.mockReturnValue(write.promise)
  pushCachedPage(connection, history.network, retained === 'empty' ? [] : cachedRows('different-server-window'), 399_950, 2310)
  await flushActivity()
  expect(root.querySelectorAll('.ua-row')).toHaveLength(50)
  expect(root.querySelector('.ua-row')?.textContent).toContain('deep-history')
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400000')
  expect(root.querySelector('.ua-empty')).toBeNull()
})

it('does not replace a nonempty deep live page with empty cache, but accepts a confirmed empty page', async () => {
  await selectLocalWallet()
  const history = await activateCache()
  cache.read.mockResolvedValue({ items: cachedRows('history', 50), total: 101 })
  const { root } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  cache.read.mockResolvedValue({ items: [], total: 101 })
  changePage(root)
  await flushActivity()
  pushCachedPage(connection, history.network, cachedRows('deep-live'), 50, 101)
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('deep-live')
  pushCachedPage(connection, history.network, [], 50, 101)
  await flushActivity()
  expect(root.querySelectorAll('.ua-row')).toHaveLength(0)
  expect(root.querySelector('.ua-empty')?.textContent).toBe(en.userActivity.empty)
})

it.each(['address', 'node', 'network', 'filter', 'page', 'backend', 'unmount'] as const)('isolates pending cache callbacks after changing %s', async change => {
  await selectLocalWallet()
  const history = await activateCache()
  const { root, props } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  const write = deferred<boolean>()
  cache.write.mockReturnValue(write.promise)
  pushCachedPage(connection, history.network, cachedRows('before-switch'), 0, 101)
  await flushActivity()
  const read = deferred<{ items: CachedMessage[]; total: number }>()
  cache.read.mockReturnValueOnce(read.promise)
  history.version++
  await flushActivity()
  const readsBefore = cache.read.mock.calls.length
  if (change === 'address') await selectLocalWallet(bob)
  if (change === 'node') props.node = '127.0.0.1:16001'
  if (change === 'network') history.network = 'replacement-network'
  if (change === 'filter') {
    const select = root.querySelector<HTMLSelectElement>('.type-select')!
    select.value = 'TRANSFER_IN'
    select.dispatchEvent(new Event('change'))
  }
  if (change === 'page') changePage(root)
  if (change === 'backend') (await import('./explorerStore')).setExplorer('https://remote.example')
  if (change === 'unmount') { app?.unmount(); app = undefined }
  await flushActivity()
  read.resolve({ items: cachedRows('stale-context'), total: 400_000 })
  write.reject(new Error('old context write failed'))
  await flushActivity()
  expect(root.textContent).not.toContain('stale-context')
  expect(root.textContent).not.toContain('before-switch')
  expect(history.error).toBe('')
  expect(root.querySelector('.ua-count-badge')?.textContent).not.toBe('400000')
  if (change === 'unmount') expect(cache.read).toHaveBeenCalledTimes(readsBefore)
  if (change === 'network') expect(connection.sent.filter(item => item.action === 'sub')).toHaveLength(2)
})

it('coalesces repeated read triggers and newer pushes while a cache read is in flight', async () => {
  await selectLocalWallet()
  const history = await activateCache()
  const read = deferred<{ items: CachedMessage[]; total: number }>()
  cache.read.mockReturnValueOnce(read.promise).mockResolvedValue({ items: cachedRows('latest-live'), total: 400_000 })
  const { root } = await mount()
  const connection = socket()
  connection.open()
  for (let i = 0; i < 20; i++) {
    history.version++
    pushCachedPage(connection, history.network, cachedRows(`push-${i}`), 0, 2310)
    await flushActivity()
  }
  pushCachedPage(connection, history.network, cachedRows('latest-live'), 0, 2310)
  await flushActivity()
  expect(cache.read).toHaveBeenCalledOnce()
  expect(root.querySelector('.ua-row')?.textContent).toContain('latest-live')
  read.resolve({ items: cachedRows('superseded'), total: 1 })
  await flushActivity()
  expect(cache.read).toHaveBeenCalledTimes(2)
  expect(root.textContent).not.toContain('superseded')
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400000')
})

it.each([49, 50, 51])('bounds live and cached page processing to 50 rows at the %i-row boundary', async count => {
  await selectLocalWallet()
  const history = await activateCache()
  cache.read.mockResolvedValue({ items: cachedRows('live', Math.min(count, 50)), total: 400_000 })
  const { root } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  pushCachedPage(connection, history.network, cachedRows('live', count), 0, count)
  await flushActivity()
  expect(root.querySelectorAll('.ua-row')).toHaveLength(Math.min(count, 50))
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400000')
  expect(cache.write.mock.calls[0]?.[0].items).toHaveLength(Math.min(count, 50))
  expect(cache.read.mock.calls.every(call => call[2] === 0 && call[3] === 50)).toBe(true)
})

it('allows a newer full cache page to move an older live row beyond the first page', async () => {
  await selectLocalWallet()
  const history = await activateCache()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  cache.read.mockResolvedValue({ items: cachedRows('newer-cache', 50, 101), total: 400_000 })
  pushCachedPage(connection, history.network, cachedRows('older-live', 1, 100), 0, 2310)
  await flushActivity()
  expect(root.querySelectorAll('.ua-row')).toHaveLength(50)
  expect(root.querySelector('.ua-row')?.textContent).toContain('newer-cache')
  expect(root.textContent).not.toContain('older-live')
})

it.each([
  { kind: 'ADL', seq: 500, accept: true },
  { kind: 'TRANSFER_IN', seq: 1, accept: false },
  { kind: 'BLOCK_REWARD_PROPOSER', seq: 99, accept: true },
  { kind: 'BLOCK_REWARD_PROPOSER', seq: 101, accept: false },
])('compares cache frontier by height/kind/seq for $kind sequence $seq', async ({ kind, seq, accept }) => {
  await selectLocalWallet()
  const history = await activateCache()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  await flushActivity()
  const full = cachedRows('cache-frontier', 50, 100).map((item, i) => ({ ...item, seq: 149 - i }))
  cache.read.mockResolvedValue({ items: full, total: 400_000 })
  const live = cachedRows('live-frontier', 1, 100)
  live[0]!.seq = seq
  live[0]!.record.kind = kind
  pushCachedPage(connection, history.network, live, 0, 2310)
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain(accept ? 'cache-frontier' : 'live-frontier')
})

it('does not call a waiting cache an empty result before the current read completes', async () => {
  await selectLocalWallet()
  const history = await activateCache()
  const read = deferred<{ items: CachedMessage[]; total: number }>()
  cache.read.mockReturnValueOnce(read.promise).mockResolvedValue({ items: cachedRows('retained'), total: 400_000 })
  const { root } = await mount()
  const connection = socket()
  connection.open()
  expect(root.querySelector('.ua-cache-loading')?.textContent).toBe(en.userActivity.loading)
  expect(root.querySelector('.ua-empty')).toBeNull()
  pushCachedPage(connection, history.network, [])
  await flushActivity()
  expect(root.querySelector('.ua-empty')).toBeNull()
  expect(root.querySelector('.ua-cache-loading')?.textContent).toBe(en.userActivity.loading)
  expect(root.querySelector<HTMLButtonElement>('.ua-btn')?.disabled).toBe(false)
  read.resolve({ items: [], total: 0 })
  await flushActivity()
  expect(root.querySelector('.ua-row')?.textContent).toContain('retained')
})

it('clears cached counts as well as rows when the wallet network is no longer eligible', async () => {
  await selectLocalWallet()
  await activateCache()
  cache.read.mockResolvedValue({ items: cachedRows('cached'), total: 400_000 })
  const { root } = await mount()
  await flushActivity()
  expect(root.querySelector('.ua-count-badge')?.textContent).toBe('400000')
  await selectLocalWallet(alice, '0x1')
  await flushActivity()
  expect(root.querySelector('.ua-count-badge')).toBeNull()
  expect(root.querySelector('.ua-row')).toBeNull()
  expect(root.querySelector('.pager')).toBeNull()
})

afterEach(() => {
  app?.unmount()
  app = undefined
  Reflect.deleteProperty(window, 'frostbit')
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

it('subscribes with the connected Local20 address and resends the request on refresh', async () => {
  const getAccounts = vi.fn(async () => [legacyAddress])
  Object.assign(window, { frostbit: { getAccounts } })
  const { refreshWalletAccount } = await import('./walletStore')
  expect(await refreshWalletAccount()).toBe('')
  expect(getAccounts).not.toHaveBeenCalled()
  const { root } = await mount()
  expect(root.textContent).toContain(en.userActivity.connectFirst)
  expect(ActivitySocket.instances).toHaveLength(0)

  await selectLocalWallet()
  const connection = socket()
  connection.open()
  expect(connection.sent).toEqual([subscription(alice)])

  connection.push(alice, 'Alice activity')
  await nextTick()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Alice activity')

  const refresh = root.querySelector<HTMLButtonElement>('.ua-btn')
  expect(refresh?.disabled).toBe(false)
  refresh?.click()
  await nextTick()
  expect(connection.sent).toEqual([subscription(alice), subscription(alice)])
  expect(refresh?.disabled).toBe(true)
})

it('ends loading after a timeout and can refresh the same subscription', async () => {
  vi.useFakeTimers()
  await selectLocalWallet()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  const refresh = root.querySelector<HTMLButtonElement>('.ua-btn')
  expect(refresh?.disabled).toBe(true)

  await vi.advanceTimersByTimeAsync(15_000)
  expect(root.querySelector('.ua-error')?.textContent).toBe(en.userActivity.timeout)
  expect(refresh?.disabled).toBe(false)

  refresh?.click()
  connection.push(alice, 'Activity after retry')
  await nextTick()
  expect(connection.sent).toEqual([subscription(alice), subscription(alice)])
  expect(root.querySelector('.ua-error')).toBeNull()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Activity after retry')
})

it('clears the prior account and page and ignores late pushes for an old address or offset', async () => {
  await selectLocalWallet()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  connection.push(alice, 'Alice page one', 0, 51)
  await nextTick()
  const nextPage = Array.from(root.querySelectorAll<HTMLButtonElement>('.pager-btn')).find(button => button.textContent === '›')
  expect(nextPage?.disabled).toBe(false)
  nextPage?.click()
  await nextTick()
  expect(connection.sent.filter(message => message.action === 'sub')).toEqual([subscription(alice), subscription(alice, localNode, 50)])

  connection.push(alice, 'Alice page two', 50, 51)
  await nextTick()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Alice page two')

  await selectLocalWallet(bob)
  expect(connection.sent.filter(message => message.action === 'sub').slice(-1)).toEqual([subscription(bob)])
  expect(root.querySelector('.ua-row')).toBeNull()
  connection.push(alice, 'Old Alice push')
  connection.push(bob, 'Wrong page for Bob', 50)
  await nextTick()
  expect(root.querySelector('.ua-row')).toBeNull()

  connection.push(bob, 'Bob activity')
  await nextTick()
  expect(root.querySelector('.ua-row')?.textContent).toContain('Bob activity')
})

it.each(['disconnect', 'wrong chain', 'non-Local20 node'] as const)('stops the activity subscription after %s', async (change) => {
  await selectLocalWallet()
  const { root, props } = await mount()
  const connection = socket()
  connection.open()
  connection.push(alice, 'Alice activity')
  await nextTick()
  expect(root.querySelector('.ua-row')).not.toBeNull()

  if (change === 'disconnect') await selectLocalWallet('', '')
  if (change === 'wrong chain') await selectLocalWallet(alice, '0x1')
  if (change === 'non-Local20 node') props.node = '127.0.0.1:16020'
  await nextTick()
  expect(connection.sent).toEqual([subscription(alice), { action: 'unsub', topic: 'user_activity' }])
  expect(root.querySelector('.ua-row')).toBeNull()
  expect(root.textContent).toContain(change === 'disconnect' ? en.userActivity.connectFirst : change === 'wrong chain' ? en.userActivity.switchLocalNetwork : en.userActivity.selectLocalNode)
  connection.push(alice, 'Late push')
  await nextTick()
  expect(root.querySelector('.ua-row')).toBeNull()
})

it('clears activity and never replays the Local20 subscription to a remote backend', async () => {
  const { setExplorer } = await import('./explorerStore')
  await selectLocalWallet()
  const { root } = await mount()
  const local = socket()
  local.open()
  local.push(alice, 'Alice activity')
  await nextTick()
  expect(root.querySelector('.ua-row')).not.toBeNull()

  setExplorer('https://remote.example')
  await nextTick()
  const remote = socket()
  expect(remote.url).toBe('wss://remote.example/api/ws')
  remote.open()
  expect(remote.sent).toEqual([])
  expect(root.textContent).toContain(en.userActivity.selectLocalNode)
  local.push(alice, 'Late local push')
  remote.push(alice, 'Unsolicited remote push')
  await nextTick()
  expect(root.querySelector('.ua-row')).toBeNull()
})

it('does not query an unconfigured network with the connected third-party account', async () => {
  await selectLocalWallet()
  const { root } = await mount('public-node:9000')
  expect(root.textContent).toContain(en.userActivity.selectLocalNode)
  expect(ActivitySocket.instances).toHaveLength(0)
})

it('shows incoming, outgoing and self transfers with amounts, counterparties and transaction links', async () => {
  await selectLocalWallet()
  const { root } = await mount()
  const connection = socket()
  connection.open()
  const txID = `0x${'ab'.repeat(32)}`
  connection.onmessage?.({ data: JSON.stringify({ topic: 'user_activity', data: {
    address: alice, offset: 0, total: 3,
    items: ['TRANSFER_IN', 'TRANSFER_OUT', 'TRANSFER_SELF'].map(kind => ({ key: kind, record: {
      kind, height: 10, tx_id: txID, ref: txID, token: FB_ASSET_ID, amount: '300000000', note: bob,
    } })),
  } }) })
  await nextTick()
  const rows = Array.from(root.querySelectorAll('.ua-row'))
  expect(rows).toHaveLength(3)
  expect(rows[0].textContent).toContain(en.userActivity.kind.TRANSFER_IN)
  expect(rows[0].querySelector('.val')?.textContent).toContain('+3 FB')
  expect(rows[1].querySelector('.val')?.textContent).toContain('-3 FB')
  expect(rows[2].querySelector('.val')?.textContent?.trim()).toBe('3 FB')
  for (const row of rows) {
    expect(row.textContent).toContain(bob)
    expect(row.querySelector('a')?.getAttribute('href')).toBe(`#tx/${txID}?node=127.0.0.1%3A16000`)
  }
  const select = root.querySelector<HTMLSelectElement>('.type-select')!
  select.value = 'TRANSFER_IN'
  select.dispatchEvent(new Event('change'))
  await nextTick()
  expect(connection.sent[connection.sent.length - 1]?.params?.kind).toBe('TRANSFER_IN')
})
