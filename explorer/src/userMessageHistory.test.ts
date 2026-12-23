// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:22548"}
import 'fake-indexeddb/auto'
import { createApp, h, ref } from 'vue'
import { expect, it, vi } from 'vitest'

vi.mock('./walletStore', async () => {
  const { reactive } = await import('vue')
  return { wallet: reactive({ connected: true, address: 'background-owner' }) }
})
vi.mock('./local20Wallet', () => ({ local20ChainId: '0xc3c8', local20Wallet: { chainId: '0xc3c8' } }))
vi.mock('./local20Network', () => ({ isLocal20Node: () => true, activeWalletChainHex: () => '0xc3c8' }))
vi.mock('./explorerStore', () => ({ baseHttp: () => '' }))

it('automatically caches outside the message tab, restores offline and isolates a reset chain', async () => {
  const { useMessageHistory, messageHistory } = await import('./userMessageHistory')
  const { readCachedMessages, messageScope } = await import('./userMessageCache')
  let network = 'background-chain-a'
  let first = 1
  let last = 100
  let offline = false
  const fetchMock = vi.fn(async (url: string) => {
    if (offline) throw new Error('offline')
    const catalog = new URL(url, window.location.origin).searchParams.get('catalog') === '1'
    return { ok: true, json: async () => ({ address: 'background-owner', network_id: network, indexed_height: last, partial: false,
      groups: [{ kind: 'TRANSFER_IN', first, last }], items: catalog ? [] : Array.from({ length: last - first + 1 }, (_, i) => ({ key: `m-${first + i}`, seq: first + i, record: { kind: 'TRANSFER_IN', height: first + i, owner: 'background-owner' } })) }) }
  })
  vi.stubGlobal('fetch', fetchMock)
  const mount = () => {
    const app = createApp({ setup() { useMessageHistory(ref('127.0.0.1:22600')); return () => h('div', 'Overview') } })
    app.mount(document.createElement('div')); return app
  }
  let app = mount()
  try {
    await vi.waitFor(() => { expect(messageHistory.syncing).toBe(false); expect(messageHistory.error).toBe('') })
    expect((await readCachedMessages(messageScope(network, 'background-owner'), '', 0, 50)).total).toBe(100)
    app.unmount(); first = 51; last = 150; app = mount()
    await vi.waitFor(() => { expect(messageHistory.syncing).toBe(false); expect(messageHistory.error).toBe('') })
    expect((await readCachedMessages(messageScope(network, 'background-owner'), '', 100, 50)).items[49].seq).toBe(1)
    app.unmount(); offline = true; app = mount()
    await vi.waitFor(() => expect(messageHistory.error).toBe('userActivity.cacheUnavailable'))
    expect(messageHistory.network).toBe(network)
    expect((await readCachedMessages(messageScope(messageHistory.network, 'background-owner'), '', 0, 50)).total).toBe(150)
    app.unmount(); offline = false; network = 'background-chain-b'; first = 1; last = 2; app = mount()
    await vi.waitFor(() => { expect(messageHistory.syncing).toBe(false); expect(messageHistory.error).toBe('') })
    expect(messageHistory.network).toBe('background-chain-b')
    expect((await readCachedMessages(messageScope(network, 'background-owner'), '', 0, 50)).total).toBe(2)
    expect(messageHistory.gap).toBe(false)
  } finally { app.unmount(); vi.unstubAllGlobals() }
})
