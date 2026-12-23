import { afterEach, beforeEach, expect, it, vi } from 'vitest'

const origin = 'http://192.168.1.34:22558'
const walletNode = '192.168.1.34:6000'
const config = {
  enabled: true, chain_id: 50120, public_origin: origin, rpc_url: `${origin}/rpc`,
  wallet_node: walletNode, expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732',
}

function browser(at = origin) {
  vi.stubGlobal('window', Object.assign(new EventTarget(), { location: { origin: at } }))
}

beforeEach(() => { vi.resetModules(); browser() })
afterEach(() => { vi.unstubAllGlobals() })

it('loads a bounded same-origin profile once and keeps observation nodes separate from the writer', async () => {
  const fetcher = vi.fn(async () => Response.json(config))
  vi.stubGlobal('fetch', fetcher)
  const network = await import('./local20Network')
  expect(network.local20NetworkConfigured).toBe(false)
  await Promise.all([network.loadLocal20Network(), network.loadLocal20Network()])
  expect(fetcher).toHaveBeenCalledExactlyOnceWith('/api/wallet/network', expect.objectContaining({
    credentials: 'same-origin', redirect: 'error', cache: 'no-store', signal: expect.any(AbortSignal),
  }))
  expect(network.local20Network).toMatchObject({ rpcOrigin: config.rpc_url, walletNode, expectedNodeAddress: config.expected_node_address })
  network.setLocal20ObservationNodes(['192.168.1.9:6000', '192.168.1.41:6000', 'https://evil.invalid/'], true)
  expect(network.isLocal20Node('192.168.1.9:6000')).toBe(true)
  expect(network.isLocal20Node('https://evil.invalid/')).toBe(false)
  expect(network.local20WalletNode('192.168.1.9:6000')).toBe(walletNode)
  expect(network.local20WalletNode('192.168.1.41:6000')).toBe(walletNode)
  network.setLocal20ObservationNodes(['192.168.1.39:6000'], false)
  expect(network.isLocal20Node('192.168.1.39:6000')).toBe(false)
  expect(network.isLocal20Node(walletNode)).toBe(true)
})

it.each([
  { enabled: false }, { enabled: 'true' }, { enabled: true },
  { ...config, chain_id: 51016 }, { ...config, chain_id: '50120' },
  { ...config, public_origin: 'http://192.168.1.9:22558' },
  { ...config, public_origin: `${origin}/` },
  { ...config, rpc_url: 'http://evil.invalid/rpc' },
  { ...config, rpc_url: `${origin}/rpc?token=public` },
  { ...config, rpc_url: `${origin}/rpc#ignored` },
  { ...config, rpc_url: `${origin}/rpc/../rpc` },
  { ...config, rpc_url: 'http://name@192.168.1.34:22558/rpc' },
  { ...config, rpc_url: `${origin}/unexpected` },
  { ...config, wallet_node: 'https://192.168.1.34:6000' },
  { ...config, wallet_node: '192.168.1.34:06000' },
  { ...config, wallet_node: '192.168.1.34:6000@evil.invalid:6000' },
  { ...config, expected_node_address: 'fbc1legacy' },
  { ...config, expected_node_address: '0x' + '0'.repeat(40) },
  null, [],
])('keeps LAN wallets disabled for an invalid or disabled profile %#', async invalid => {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json(invalid)))
  const network = await import('./local20Network')
  await network.loadLocal20Network()
  expect(network.local20NetworkConfigured).toBe(false)
  expect(network.local20Network).toBeUndefined()
})

it.each(['network', 'http', 'json', 'oversized'])('fails closed on %s configuration failure', async failure => {
  vi.stubGlobal('fetch', vi.fn(async () => {
    if (failure === 'network') throw new Error('offline')
    return failure === 'http' ? new Response('', { status: 503 })
      : new Response(failure === 'json' ? '{' : ' '.repeat(8_193))
  }))
  const network = await import('./local20Network')
  await network.loadLocal20Network()
  expect(network.local20NetworkConfigured).toBe(false)
})

it('does not enable signing while configuration is loading, including a legacy origin', async () => {
  browser('http://127.0.0.1:22558')
  let finish!: (response: Response) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(resolve => { finish = resolve })))
  const network = await import('./local20Network')
  const loading = network.loadLocal20Network()
  expect(network.local20NetworkConfigured).toBe(false)
  finish(Response.json({ ...config, public_origin: 'http://evil.invalid' }))
  await loading
  expect(network.local20NetworkConfigured).toBe(false)
})

it.each([
  ['http://127.0.0.1:18548', '127.0.0.1:16000'],
  ['http://localhost:22548', '127.0.0.1:22600'],
  ['http://127.0.0.1:22558', '192.168.1.4:24600'],
])('retains the single-machine fixture when %s has no deployment profile', async (at, node) => {
  browser(at)
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({ enabled: false })))
  const network = await import('./local20Network')
  await network.loadLocal20Network()
  expect(network.local20NetworkConfigured).toBe(true)
  expect(network.isLocal20Node(node)).toBe(true)
  expect(network.isLocal20Node('192.168.1.34:6000')).toBe(false)
})

it('supports mainnet 51025 public HTTPS origin with FrostBit domain and 0xc751 chainHex', async () => {
  const prodOrigin = 'https://explorer.frostbit.org'
  browser(prodOrigin)
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({
    enabled: true, chain_id: 51025, network_name: 'FrostBit',
    public_origin: prodOrigin, rpc_url: `${prodOrigin}/rpc`,
    wallet_node: '203.0.113.10:6000', expected_node_address: config.expected_node_address,
  })))
  const network = await import('./local20Network')
  await network.loadLocal20Network()
  expect(network.local20NetworkConfigured).toBe(true)
  expect(network.local20ChainId).toBe('0xc751')
  expect(network.activeWalletChainId()).toBe(51025)
  expect(network.activeWalletNetworkName()).toBe('FrostBit')
  expect(network.local20Network?.explorerPort).toBe(443)
  const actions = await import('./local20WalletActions')
  const td = actions.local20WalletActionTypedData({
    account: config.expected_node_address, action: 'transfer',
    fields: { to: config.expected_node_address, asset: '0x0000000000000000000000000000000000000000000000000000000000000001', amount: '100' },
    nonce: '0', valid_until_height: '100',
  })
  expect(td.domain).toEqual({ name: 'FrostBit', version: '1', chainId: 51025 })
})

it('replays observation nodes received before /api/wallet/network settles and notifies reactive readers', async () => {
  const { computed } = await import('vue')
  let finish!: (response: Response) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(resolve => { finish = resolve })))
  const network = await import('./local20Network')
  const configured = computed(() => network.isLocal20NetworkConfigured())
  const observed = computed(() => network.isLocal20Node('192.168.1.9:6000'))
  const chainHex = computed(() => network.activeWalletChainHex())

  const loading = network.loadLocal20Network()
  network.setLocal20ObservationNodes(['192.168.1.9:6000', 'https://evil.invalid/'], true)
  expect(configured.value).toBe(false)
  expect(observed.value).toBe(false)

  finish(Response.json({
    ...config, chain_id: 51025, network_name: 'FrostBit',
  }))
  await loading
  expect(configured.value).toBe(true)
  expect(chainHex.value).toBe('0xc751')
  expect(observed.value).toBe(true)
  expect(network.isLocal20Node('https://evil.invalid/')).toBe(false)
  expect(network.local20WalletNode('192.168.1.9:6000')).toBe(walletNode)
})
