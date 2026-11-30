import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'

class MockWebSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  static instances: MockWebSocket[] = []
  readyState = MockWebSocket.CONNECTING
  sent: string[] = []
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  constructor(readonly url: string) { MockWebSocket.instances.push(this) }
  send(message: string) { this.sent.push(message) }
  open() { this.readyState = MockWebSocket.OPEN; this.onopen?.() }
  close() { this.readyState = MockWebSocket.CLOSED; this.onclose?.() }
  reply(requestID: string, data: object) {
    this.onmessage?.({ data: JSON.stringify({ topic: 'my_positions', data: { ...data, request_id: requestID } }) })
  }
  requests() { return this.sent.map(raw => JSON.parse(raw)).filter(message => message.action === 'sub') }
  latestRequest() { const requests = this.requests(); return requests[requests.length - 1] }
  latestID() { return this.latestRequest().params.request_id as string }
}

const disposers: Array<() => void> = []
async function setup() {
  const { useOpenFuturePositions } = await import('./useOpenFuturePositions')
  const account = reactive({ owner: 'alice', node: 'node-1', connected: true })
  const state = useOpenFuturePositions<{ position_id: string; status: string }>({
    context: () => account.connected && account.owner && account.node
      ? { owner: account.owner, node: account.node } : null,
    message: kind => kind,
    formatError: message => message,
  })
  disposers.push(state.dispose)
  const socket = MockWebSocket.instances[0]
  socket.open()
  await nextTick()
  return { account, state, socket }
}

describe('current futures positions subscription', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetModules()
    vi.unstubAllGlobals()
    MockWebSocket.instances = []
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {} })
    vi.stubGlobal('location', { protocol: 'http:', host: 'localhost:5173' })
    vi.stubGlobal('window', globalThis)
    vi.stubGlobal('WebSocket', MockWebSocket)
  })
  afterEach(() => {
    disposers.splice(0).forEach(dispose => dispose())
    vi.clearAllTimers()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('finishes empty results and sends an actual request on same-owner refresh', async () => {
    const { state, socket } = await setup()
    const initial = socket.latestID()
    socket.reply(initial, { positions: [] })
    expect(state.loading.value).toBe(false)
    expect(state.positions.value).toEqual([])
    expect(state.error.value).toBe('')

    state.refresh()
    const refreshed = socket.latestID()
    expect(refreshed).not.toBe(initial)
    expect(socket.requests()).toHaveLength(2)
    expect(state.loading.value).toBe(true)
    socket.reply(initial, { positions: [] })
    expect(state.loading.value).toBe(true)
    socket.reply(refreshed, { positions: [] })
    expect(state.loading.value).toBe(false)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('ends loading after 15 seconds, allows live recovery, and rejects an older response', async () => {
    const { state, socket } = await setup()
    const original = socket.latestID()
    await vi.advanceTimersByTimeAsync(15_000)
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('timeout')
    socket.reply(original, { positions: [{ position_id: 'recovered', status: 'OPEN' }] })
    expect(state.positions.value[0].position_id).toBe('recovered')
    expect(state.error.value).toBe('')

    state.refresh()
    socket.reply(original, { error: 'late failure' })
    expect(state.loading.value).toBe(true)
    expect(state.error.value).toBe('')
    socket.reply(socket.latestID(), { error: 'node unavailable' })
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('node unavailable')
  })

  it.each([{ positions: null }, {}, { positions: [null] }])('reports malformed responses rather than a successful empty list: %j', async data => {
    const { state, socket } = await setup()
    socket.reply(socket.latestID(), data)
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('invalid')
  })

  it('invalidates owner and node immediately without waiting for market discovery', async () => {
    const { account, state, socket } = await setup()
    const alice = socket.latestID()
    socket.reply(alice, { positions: [{ position_id: 'alice-position', status: 'OPEN' }] })
    account.owner = 'bob'
    expect(state.positions.value).toEqual([])
    expect(state.loading.value).toBe(true)
    expect(socket.latestRequest().params.address).toBe('bob')
    const bobOldNode = socket.latestID()
    socket.reply(alice, { positions: [{ position_id: 'stale', status: 'OPEN' }] })
    expect(state.positions.value).toEqual([])
    account.node = 'node-2'
    const bobNewNode = socket.latestID()
    expect(socket.latestRequest().params.node).toBe('node-2')
    socket.reply(bobOldNode, { error: 'old node failed' })
    expect(state.error.value).toBe('')
    expect(state.loading.value).toBe(true)
    socket.reply(bobNewNode, { positions: [{ position_id: 'current', status: 'OPEN' }, { position_id: 'closed', status: 'CLOSED' }] })
    expect(state.positions.value.map(position => position.position_id)).toEqual(['current'])
    account.connected = false
    socket.reply(bobNewNode, { positions: [{ position_id: 'after-logout', status: 'OPEN' }] })
    expect(state.positions.value).toEqual([])
    expect(state.loading.value).toBe(false)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('starts a fresh request after reconnect and ignores replayed stale replies', async () => {
    const { state, socket } = await setup()
    const initial = socket.latestID()
    socket.close()
    await nextTick()
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('disconnected')
    await vi.advanceTimersByTimeAsync(1500)
    const reconnected = MockWebSocket.instances[1]
    reconnected.open()
    await nextTick()
    expect(state.loading.value).toBe(true)
    expect(reconnected.latestID()).not.toBe(initial)
    reconnected.reply(initial, { positions: [] })
    expect(state.loading.value).toBe(true)
    reconnected.reply(reconnected.latestID(), { positions: [] })
    expect(state.loading.value).toBe(false)
    expect(state.error.value).toBe('')
  })

  it('keeps one timer under repeated refresh and cancels it on disposal', async () => {
    const { state, socket } = await setup()
    for (let index = 0; index < 200; index++) state.refresh()
    expect(vi.getTimerCount()).toBe(1)
    const last = socket.latestID()
    state.dispose()
    expect(vi.getTimerCount()).toBe(0)
    socket.reply(last, { positions: [{ position_id: 'late', status: 'OPEN' }] })
    state.refresh()
    expect(state.loading.value).toBe(false)
    expect(state.positions.value).toEqual([])
    expect(socket.requests()).toHaveLength(201)
  })
})
