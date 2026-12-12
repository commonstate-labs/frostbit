import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const localOrigin = 'http://127.0.0.1:18548'
const freshOrigin = 'http://127.0.0.1:22548'
const freshRPC = 'http://127.0.0.1:22546'
const earningsOrigin = 'http://127.0.0.1:22558'
const earningsRPC = 'http://127.0.0.1:22556'
const verifiedProfiles = [
  { explorer: freshOrigin, rpc: freshRPC, firstNode: '127.0.0.1:22600', lastNode: '127.0.0.1:22603', outsideNode: '127.0.0.1:22604' },
  { explorer: earningsOrigin, rpc: earningsRPC, firstNode: '192.168.1.4:24600', lastNode: '192.168.1.4:24621', outsideNode: '192.168.1.4:24622' },
] as const
const freshBlock = { number: '0x39', hash: '0x' + 'cd'.repeat(32) }
const firstAccount = '0xC1EFaBCa6d2B10CdE8872ffca15bD1246aDCd0CA'
const secondAccount = '0x314B2431dF8013E2f9b0cFfFb3a02Cb71d2a654f'
const fbtc = { address: '0x4944f4d56d5ec42704c4411b8cb20a792b6b24a7', symbol: 'FBTC', decimals: 8 }
const feth = { address: '0x0000000000000000000000000000000000000001', symbol: 'FETH', decimals: 18 }

function mockProvider(options: {
  chain?: string
  knownNetwork?: boolean
  block?: object | null
  watchAsset?: (params: unknown) => Promise<boolean> | boolean
  signTypedData?: (params: unknown) => Promise<string> | string
} = {}) {
  let chain = options.chain || '0xc3c8'
  let knownNetwork = options.knownNetwork ?? true
  let account = firstAccount
  const listeners = new Map<string, Set<(value?: unknown) => void>>()
  const emit = (event: string, value: unknown) => {
    for (const listener of listeners.get(event) ?? []) listener(value)
  }
  return {
    request: vi.fn(async ({ method, params }: { method: string; params?: unknown }) => {
      if (method === 'eth_requestAccounts' || method === 'eth_accounts') return [account]
      if (method === 'eth_chainId') return chain
      if (method === 'eth_getBlockByNumber') return options.block
      if (method === 'wallet_switchEthereumChain') {
        if (!knownNetwork) throw Object.assign(new Error('unknown chain'), { code: 4902 })
        chain = (params as [{ chainId: string }])[0].chainId
        return null
      }
      if (method === 'wallet_addEthereumChain') {
        knownNetwork = true
        return null
      }
      if (method === 'wallet_watchAsset') return options.watchAsset ? options.watchAsset(params) : true
      if (method === 'eth_signTypedData_v4' && options.signTypedData) return options.signTypedData(params)
      throw new Error(method)
    }),
    on(name: string, listener: (value?: unknown) => void) {
      const handlers = listeners.get(name) ?? new Set()
      handlers.add(listener)
      listeners.set(name, handlers)
    },
    removeListener: (name: string, listener: (value?: unknown) => void) => listeners.get(name)?.delete(listener),
    listenerCount: () => [...listeners.values()].reduce((count, handlers) => count + handlers.size, 0),
    changeAccount(value: string) {
      account = value
      emit('accountsChanged', value ? [value] : [])
    },
    changeChain(value: string) {
      chain = value
      emit('chainChanged', value)
    },
  }
}

const node = '127.0.0.1:16000'
const account = firstAccount.toLowerCase()
const stake = '3200000000'
const walletSignature = '0x' + 'ab'.repeat(64) + '1b'
const txID = '0x' + 'ab'.repeat(32)

function preparedWitness() {
  const intent = { account, amount: stake, fee: '1000', nonce: '9007199254740993', valid_until_height: '130' }
  return {
    intent,
    typed_data: {
      domain: { name: 'FrostBit Local20', version: '1', chainId: 50120 }, primaryType: 'RegisterWitness',
      types: {
        EIP712Domain: [{ name: 'name', type: 'string' }, { name: 'version', type: 'string' }, { name: 'chainId', type: 'uint256' }],
        RegisterWitness: [
          { name: 'account', type: 'address' }, { name: 'stakeFB', type: 'string' }, { name: 'feeFB', type: 'string' },
          { name: 'nonce', type: 'uint64' }, { name: 'validUntilHeight', type: 'uint64' },
        ],
      },
      message: { account, stakeFB: '32.00000000', feeFB: '0.00001000', nonce: intent.nonce, validUntilHeight: intent.valid_until_height },
    },
  }
}

function mockWindow(origin = localOrigin) {
  const browser = Object.assign(new EventTarget(), { location: { origin } })
  vi.stubGlobal('window', browser)
  return browser
}

describe('local20 wallet selection and imports', () => {
  beforeEach(() => {
    vi.resetModules()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.unstubAllEnvs()
  })

  it('uses the announced MetaMask and explicit OKX providers without crossing requests', async () => {
    const browser = mockWindow()
    const metaMask = mockProvider()
    const okx = Object.assign(mockProvider(), { isMetaMask: true, isOkxWallet: true })
    Object.assign(browser, { ethereum: okx, okxwallet: okx })
    browser.addEventListener('eip6963:requestProvider', () => {
      browser.dispatchEvent(new CustomEvent('eip6963:announceProvider', {
        detail: { info: { rdns: 'io.metamask' }, provider: metaMask },
      }))
    })

    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    expect(wallet.local20Wallet.address).toBe(firstAccount.toLowerCase())
    await expect(wallet.importLocal20Assets('okx', [fbtc])).resolves.toMatchObject({ accepted: 1, stopped: false })
    expect(okx.request).toHaveBeenCalledWith({
      method: 'wallet_watchAsset',
      params: { type: 'ERC20', options: fbtc },
    })
    expect(metaMask.request.mock.calls.every(([request]) => request.method !== 'wallet_watchAsset')).toBe(true)
    expect(wallet.local20Wallet.walletId).toBe('metamask')

    metaMask.changeAccount(secondAccount)
    expect(wallet.local20Wallet.address).toBe(secondAccount.toLowerCase())
    metaMask.changeChain('0x1')
    expect(wallet.local20Wallet.chainId).toBe('0x1')
    wallet.disconnectLocal20Wallet()
    metaMask.changeAccount(firstAccount)
    expect(wallet.local20Wallet.address).toBe('')
  })

  it('adds and selects FrostBit Local20 before displaying native FB without an ERC-20 request', async () => {
    const browser = mockWindow()
    const metamask = Object.assign(mockProvider({ chain: '0x1', knownNetwork: false }), { isMetaMask: true })
    Object.assign(browser, { ethereum: metamask })
    const { connectLocal20Wallet } = await import('./local20Wallet')
    await connectLocal20Wallet('metamask')
    expect(metamask.request).toHaveBeenCalledWith({
      method: 'wallet_addEthereumChain',
      params: [expect.objectContaining({ chainId: '0xc3c8', rpcUrls: ['http://127.0.0.1:18546'] })],
    })
    expect(metamask.request.mock.calls.every(([request]) => request.method !== 'wallet_watchAsset')).toBe(true)
  })

  it('keeps one provider listener set across reconnects and releases it on a wallet switch', async () => {
    const browser = mockWindow()
    const metamask = Object.assign(mockProvider(), { isMetaMask: true })
    const okx = mockProvider()
    Object.assign(browser, { ethereum: metamask, okxwallet: okx })
    const addListener = vi.spyOn(browser, 'addEventListener')
    const wallet = await import('./local20Wallet')

    for (let i = 0; i < 20; i++) await wallet.connectLocal20Wallet('metamask')
    expect(metamask.listenerCount()).toBe(3)
    expect(addListener.mock.calls.filter(([name]) => name === 'eip6963:announceProvider')).toHaveLength(1)
    await wallet.connectLocal20Wallet('okx')
    expect(metamask.listenerCount()).toBe(0)
    expect(okx.listenerCount()).toBe(3)
    metamask.changeAccount(secondAccount)
    expect(wallet.local20Wallet.address).toBe(account)
    okx.changeAccount(secondAccount)
    expect(wallet.local20Wallet.address).toBe(secondAccount.toLowerCase())
    wallet.disconnectLocal20Wallet()
    expect(okx.listenerCount()).toBe(0)
  })

  it('keeps the connected identity when switching wallets is rejected', async () => {
    const browser = mockWindow()
    const metamask = Object.assign(mockProvider(), { isMetaMask: true })
    const rejected = Object.assign(new Error('rejected'), { code: 4001 })
    const okx = { request: vi.fn().mockRejectedValue(rejected) }
    Object.assign(browser, { ethereum: metamask, okxwallet: okx })
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    await expect(wallet.connectLocal20Wallet('okx')).rejects.toBe(rejected)
    expect(wallet.local20Wallet).toMatchObject({ address: account, walletId: 'metamask', busy: false })
    expect(metamask.listenerCount()).toBe(3)
    wallet.disconnectLocal20Wallet()
  })

  it.each(verifiedProfiles.flatMap(profile => [profile, { ...profile, alias: profile.explorer.replace('127.0.0.1', 'localhost') }]))('uses the verified Local20 RPC and exact node range for $explorer', async profile => {
    const browser = mockWindow('alias' in profile ? profile.alias as string : profile.explorer)
    const okx = mockProvider({ chain: '0x1', knownNetwork: false, block: freshBlock })
    Object.assign(browser, { okxwallet: okx })
    const fetchBlock = vi.fn(async () => ({ ok: true, json: async () => ({ result: freshBlock }) }))
    vi.stubGlobal('fetch', fetchBlock)
    const wallet = await import('./local20Wallet')
    const { isLocal20Node } = await import('./local20Network')

    await wallet.connectLocal20Wallet('okx')
    expect(wallet.local20NetworkConfigured).toBe(true)
    expect(wallet.local20Wallet.address).toBe(account)
    expect(isLocal20Node(profile.firstNode)).toBe(true)
    expect(isLocal20Node(profile.lastNode)).toBe(true)
    expect(isLocal20Node(profile.outsideNode)).toBe(false)
    expect(isLocal20Node('127.0.0.1:16000')).toBe(false)
    expect(okx.request).toHaveBeenCalledWith({
      method: 'wallet_addEthereumChain',
      params: [expect.objectContaining({ chainId: '0xc3c8', rpcUrls: [profile.rpc], blockExplorerUrls: [profile.explorer] })],
    })
    expect(fetchBlock).toHaveBeenCalledExactlyOnceWith(profile.rpc, expect.objectContaining({
      method: 'POST',
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'eth_getBlockByNumber', params: ['latest', false] }),
    }))
    expect(okx.request).toHaveBeenCalledWith({ method: 'eth_getBlockByNumber', params: [freshBlock.number, false] })
    expect(okx.request.mock.calls.filter(([request]) => request.method === 'eth_getBlockByNumber')).toHaveLength(1)
  })

  it.each(verifiedProfiles.flatMap(profile => [{ ...profile, block: { ...freshBlock, hash: '0x' + 'ef'.repeat(32) } }, { ...profile, block: null }]))('rejects an unverified wallet block on the same chain ID at $explorer', async profile => {
    const browser = mockWindow(profile.explorer)
    const block = profile.block
    const okx = mockProvider({ block })
    Object.assign(browser, { okxwallet: okx })
    const fetchBlock = vi.fn(async () => ({ ok: true, json: async () => ({ result: freshBlock }) }))
    vi.stubGlobal('fetch', fetchBlock)
    const wallet = await import('./local20Wallet')

    const error = await wallet.connectLocal20Wallet('okx').catch(error => error)
    expect(wallet.local20WalletErrorMessage(error, false)).toContain(profile.rpc)
    expect(wallet.local20Wallet.address).toBe('')
    expect(okx.request.mock.calls.some(([request]) => request.method === 'wallet_addEthereumChain')).toBe(false)
    const batch = await wallet.importLocal20Assets('okx', [fbtc, feth])
    expect(batch).toMatchObject({ stopped: true, completed: 0 })
    expect(wallet.local20WalletErrorMessage(batch.error, false)).toContain(profile.rpc)
    expect(okx.request.mock.calls.some(([request]) => request.method === 'wallet_watchAsset')).toBe(false)
    expect(fetchBlock).toHaveBeenCalledTimes(2)
  })

  it.each(verifiedProfiles)('rechecks the ledger before signing and rejects the old node range at $explorer', async profile => {
    const browser = mockWindow(profile.explorer)
    const settings = { block: freshBlock }
    const okx = mockProvider(settings)
    Object.assign(browser, { okxwallet: okx })
    const fetchBlock = vi.fn(async () => ({ ok: true, json: async () => ({ result: freshBlock }) }))
    vi.stubGlobal('fetch', fetchBlock)
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('okx')

    const options = { signal: new AbortController().signal }
    await expect(wallet.registerLocal20Witness(node, account, stake, options)).rejects.toThrow('disabled')
    expect(fetchBlock).toHaveBeenCalledTimes(1)
    settings.block = { ...freshBlock, hash: '0x' + 'ef'.repeat(32) }
    await expect(wallet.registerLocal20Witness(profile.firstNode, account, stake, options)).rejects.toThrow('ledger')
    expect(fetchBlock).toHaveBeenCalledTimes(2)
    expect(fetchBlock).toHaveBeenNthCalledWith(2, profile.rpc, expect.anything())
    expect(okx.request.mock.calls.some(([request]) => request.method === 'eth_signTypedData_v4')).toBe(false)
  })

  it('keeps the Windows earnings fixture without enabling physical Mac wallet routes', async () => {
    mockWindow(earningsOrigin)
    const { isLocal20Node, local20Network } = await import('./local20Network')
    expect(local20Network).toMatchObject({ explorerPort: 22558, rpcOrigin: earningsRPC, explorerOrigin: earningsOrigin, verifyLedger: true })
    for (let port = 24600; port <= 24621; port++) expect(isLocal20Node(`192.168.1.4:${port}`)).toBe(true)
    for (const host of [9, 34, 39, 40, 38, 41, 10, 28, 36, 27, 25, 31, 33, 35, 30, 23, 24, 37, 29, 32]) {
      expect(isLocal20Node(`192.168.1.${host}:6000`)).toBe(false)
    }
    for (const invalid of [
      '192.168.1.4:24599', '192.168.1.4:24622', '192.168.1.5:24600', '127.0.0.1:24600', 'localhost:24600',
      '192.168.1.4:024600', '192.168.1.4:024621', '192.168.001.4:24600', '192.168.1.4:23600',
      '127.0.0.1:22600', '127.0.0.1:16000', 'https://192.168.1.4:24600', '192.168.1.4:24600/',
      '192.168.1.4:24600.evil', ' 192.168.1.4:24600', '192.168.1.4:24600 ',
      '192.168.1.26:6000', '192.168.1.9:6001', '192.168.1.9:06000', '127.0.0.1:25600',
      '192.168.001.9:6000', 'https://192.168.1.9:6000', '192.168.1.9:6000/', '192.168.1.9:6000 ',
    ]) expect(isLocal20Node(invalid), invalid).toBe(false)
  })

  it.each(['witness', 'action'] as const)('uses the configured Mac for %s even when the observation source changes during signing', async kind => {
    const origin = 'http://192.168.1.34:22558'
    const writer = '192.168.1.34:6000'
    const browser = mockWindow(origin)
    const config = { enabled: true, chain_id: 50120, public_origin: origin, rpc_url: `${origin}/rpc`,
      wallet_node: writer, expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732' }
    const fetcher = vi.fn(async (path: string) => {
      if (path === '/api/wallet/network') return Response.json(config)
      if (path === config.rpc_url) return Response.json({ result: freshBlock })
      if (path === '/api/wallet/witness/prepare') return Response.json(preparedWitness())
      if (path === '/api/wallet/action/prepare') return Response.json({ nonce: '1', valid_until_height: '130' })
      return Response.json({ tx_id: txID })
    })
    vi.stubGlobal('fetch', fetcher)
    const network = await import('./local20Network')
    await network.loadLocal20Network()
    network.setLocal20ObservationNodes([writer, '192.168.1.9:6000'], true)
    const provider = Object.assign(mockProvider({ block: freshBlock, signTypedData: () => {
      network.setLocal20ObservationNodes([writer, '192.168.1.41:6000'], true)
      return walletSignature
    } }), { isMetaMask: true })
    Object.assign(browser, { ethereum: provider })
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    if (kind === 'witness') await wallet.registerLocal20Witness('192.168.1.9:6000', account, stake, { signal: new AbortController().signal })
    else await wallet.sendLocal20WalletTransaction('192.168.1.9:6000', { type: 'order', op: 'CANCEL', opTargetId: 'existing-order' })
    const writes = fetcher.mock.calls.filter(([path]) => path.startsWith('/api/wallet/') && path !== '/api/wallet/network')
    expect(writes).toHaveLength(2)
                                                                             
                                                                                     
    for (const [, request] of writes as unknown as [string, RequestInit][]) {
      expect(JSON.parse(String(request.body)).node).toBe(writer)
    }
    expect(network.isLocal20Node('192.168.1.41:6000')).toBe(true)
  })

  it('adds the deployment RPC and uses it to verify the ledger before asset import', async () => {
    const origin = 'http://192.168.1.34:22558'
    const browser = mockWindow(origin)
    const config = { enabled: true, chain_id: 50120, public_origin: origin, rpc_url: `${origin}/rpc`,
      wallet_node: '192.168.1.34:6000', expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732' }
    const fetcher = vi.fn(async (path: string) => Response.json(path === '/api/wallet/network' ? config : { result: freshBlock }))
    vi.stubGlobal('fetch', fetcher)
    await (await import('./local20Network')).loadLocal20Network()
    const provider = mockProvider({ chain: '0x1', knownNetwork: false, block: freshBlock, watchAsset: () => true })
    Object.assign(browser, { okxwallet: provider })
    const wallet = await import('./local20Wallet')
    await expect(wallet.importLocal20Assets('okx', [fbtc])).resolves.toMatchObject({ accepted: 1, stopped: false })
    expect(provider.request).toHaveBeenCalledWith({ method: 'wallet_addEthereumChain', params: [expect.objectContaining({
      rpcUrls: [config.rpc_url], blockExplorerUrls: [origin], chainId: '0xc3c8',
    })] })
    expect(fetcher).toHaveBeenCalledWith(config.rpc_url, expect.anything())
    expect(provider.request).toHaveBeenCalledWith(expect.objectContaining({ method: 'wallet_watchAsset' }))
  })

  it.each(['rejected', 'http error', 'RPC error', 'missing result'] as const)('fails closed when the earnings RPC returns %s', async reason => {
    const browser = mockWindow(earningsOrigin)
    const okx = mockProvider({ block: freshBlock })
    Object.assign(browser, { okxwallet: okx })
    const fetcher = vi.fn(async () => {
      if (reason === 'rejected') throw new Error('connection refused')
      return { ok: reason !== 'http error', json: async () => reason === 'RPC error' ? { error: { code: -32000, message: 'unavailable' } } : {} }
    })
    vi.stubGlobal('fetch', fetcher)
    const wallet = await import('./local20Wallet')
    await expect(wallet.connectLocal20Wallet('okx')).rejects.toThrow('rpc')
    expect(wallet.local20Wallet.address).toBe('')
    expect(fetcher).toHaveBeenCalledExactlyOnceWith(earningsRPC, expect.objectContaining({ credentials: 'omit', redirect: 'error' }))
    expect(okx.request.mock.calls.some(([request]) => ['eth_getBlockByNumber', 'eth_signTypedData_v4', 'wallet_watchAsset'].includes(request.method))).toBe(false)
  })

  it.each([localOrigin, 'http://localhost:18548'])('preserves the original simulator network at %s', async origin => {
    const browser = mockWindow(origin)
    Object.assign(browser, { okxwallet: mockProvider() })
    const fetcher = vi.fn(); vi.stubGlobal('fetch', fetcher)
    const { isLocal20Node, local20Network } = await import('./local20Network')
    expect(local20Network).toMatchObject({ explorerPort: 18548, rpcOrigin: 'http://127.0.0.1:18546', verifyLedger: false })
    expect(isLocal20Node('127.0.0.1:16000')).toBe(true)
    expect(isLocal20Node('127.0.0.1:16019')).toBe(true)
    expect(isLocal20Node('127.0.0.1:16020')).toBe(false)
    expect(isLocal20Node('192.168.1.4:24600')).toBe(false)
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('okx')
    expect(wallet.local20Wallet.address).toBe(account)
    expect(fetcher).not.toHaveBeenCalled()
  })

  it.each(['http://127.0.0.1:22559', 'http://localhost:22559', 'http://192.168.1.4:22558', 'https://127.0.0.1:22558', 'http://127.0.0.1.evil:22558'])('keeps unknown origin %s disabled without wallet or network requests', async origin => {
    const browser = mockWindow(origin)
    const okx = mockProvider({ block: freshBlock })
    Object.assign(browser, { okxwallet: okx })
    const fetcher = vi.fn(); vi.stubGlobal('fetch', fetcher)
    const wallet = await import('./local20Wallet')
    const { isLocal20Node } = await import('./local20Network')
    expect(wallet.local20NetworkConfigured).toBe(false)
    expect(isLocal20Node('192.168.1.4:24600')).toBe(false)
    await expect(wallet.connectLocal20Wallet('okx')).rejects.toThrow('disabled')
    expect(okx.request).not.toHaveBeenCalled()
    expect(fetcher).not.toHaveBeenCalled()
  })

  it('rejects unconfigured networks and never falls back to the retired provider', async () => {
    const browser = mockWindow('http://127.0.0.1:18549')
    const provider = mockProvider()
    const legacy = { getAccounts: vi.fn(), requestAccounts: vi.fn() }
    Object.assign(browser, { okxwallet: provider, frostbit: legacy })
    const outside = await import('./local20Wallet')
    await expect(outside.connectLocal20Wallet('okx')).rejects.toThrow('disabled')
    expect(provider.request).not.toHaveBeenCalled()

    vi.resetModules()
    Object.assign(mockWindow(), { frostbit: legacy })
    const store = await import('./walletStore')
    await expect(store.connectWallet('metamask')).rejects.toThrow('missing')
    await expect(store.refreshWalletAccount()).resolves.toBe('')
    expect(legacy.requestAccounts).not.toHaveBeenCalled()
    expect(legacy.getAccounts).not.toHaveBeenCalled()
  })

  it('uses the originally connected MetaMask to sign the verified stake and submits only the signed fields', async () => {
    const sign = vi.fn(() => walletSignature)
    const metamask = Object.assign(mockProvider({ signTypedData: sign }), { isMetaMask: true })
    const browser = Object.assign(mockWindow(), { ethereum: metamask })
    const prepared = preparedWitness()
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json(prepared)).mockResolvedValueOnce(Response.json({ tx_id: txID }))
    vi.stubGlobal('fetch', fetcher)
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    const replacement = mockProvider()
    Object.assign(browser, { ethereum: replacement })

    await expect(wallet.registerLocal20Witness(node, account, stake, { signal: new AbortController().signal }))
      .resolves.toEqual({ txID, validUntilHeight: 130n })
    expect(sign).toHaveBeenCalledExactlyOnceWith([account, JSON.stringify(prepared.typed_data)])
    expect(replacement.request).not.toHaveBeenCalled()
    expect(fetcher.mock.calls.map(([path, request]) => [path, JSON.parse(request.body)])).toEqual([
      ['/api/wallet/witness/prepare', { node, address: account, amount: stake }],
      ['/api/wallet/witness/submit', { node, intent: prepared.intent, signature: walletSignature }],
    ])
  })

  it.each([
    { reason: 'insufficient balance', prepare: () => Response.json({ error: 'insufficient balance' }, { status: 422 }) },
    {
      reason: 'Unexpected witness registration signature request', prepare: () => {
        const prepared = preparedWitness()
        prepared.typed_data.message.stakeFB = '33.00000000'
        return Response.json(prepared)
      },
    },
  ])('does not prompt the wallet on $reason', async ({ reason, prepare }) => {
    const sign = vi.fn(() => walletSignature)
    Object.assign(mockWindow(), { ethereum: Object.assign(mockProvider({ signTypedData: sign }), { isMetaMask: true }) })
    const fetcher = vi.fn().mockResolvedValueOnce(prepare())
    vi.stubGlobal('fetch', fetcher)
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    await expect(wallet.registerLocal20Witness(node, account, stake, { signal: new AbortController().signal })).rejects.toThrow(reason)
    expect(sign).not.toHaveBeenCalled()
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it.each(['rejected', 'switched account'] as const)('does not submit if the wallet %s during signing', async mode => {
    const sign = vi.fn(() => {
      if (mode === 'rejected') throw Object.assign(new Error('rejected'), { code: 4001 })
      metamask.changeAccount(secondAccount)
      metamask.changeAccount(firstAccount)
      return walletSignature
    })
    const metamask = Object.assign(mockProvider({ signTypedData: sign }), { isMetaMask: true })
    Object.assign(mockWindow(), { ethereum: metamask })
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json(preparedWitness()))
    vi.stubGlobal('fetch', fetcher)
    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('metamask')
    await expect(wallet.registerLocal20Witness(node, account, stake, { signal: new AbortController().signal }))
      .rejects.toThrow(mode === 'rejected' ? 'rejected' : 'changed')
    expect(sign).toHaveBeenCalledTimes(1)
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it.each(['preparing', 'signing'] as const)('does not submit a cancelled token creation while %s and keeps the outstanding wallet request locked', async stage => {
    let finishPrepare!: (response: Response) => void
    let finishSign!: (signature: string) => void
    const sign = vi.fn(() => new Promise<string>(resolve => { finishSign = resolve }))
    const metamask = Object.assign(mockProvider({ signTypedData: sign }), { isMetaMask: true })
    Object.assign(mockWindow(), { ethereum: metamask })
    const fetcher = vi.fn(() => stage === 'preparing'
      ? new Promise<Response>(resolve => { finishPrepare = resolve })
      : Promise.resolve(Response.json({ nonce: '1', valid_until_height: '130' })))
    vi.stubGlobal('fetch', fetcher)
    const store = await import('./walletStore')
    const { local20Wallet } = await import('./local20Wallet')
    await store.connectWallet('metamask')
    const controller = new AbortController()
    const onSubmitting = vi.fn()
    const description = { type: 'issue_token', name: 'Token', symbol: 'TOK', decimals: 8, totalSupply: '100000000' }
    const result = store.sendWalletTransaction(node, description, { signal: controller.signal, onSubmitting })
    const rejection = expect(result).rejects.toMatchObject({ name: 'AbortError' })
    await vi.waitFor(() => expect(stage === 'preparing' ? fetcher : sign).toHaveBeenCalledTimes(1))
    controller.abort()
    expect(local20Wallet.busy).toBe(true)
    await expect(store.sendWalletTransaction(node, description)).rejects.toThrow('busy')
    if (stage === 'preparing') finishPrepare(Response.json({ nonce: '1', valid_until_height: '130' }))
    else finishSign(walletSignature)
    await rejection
    expect(sign).toHaveBeenCalledTimes(stage === 'signing' ? 1 : 0)
    expect(onSubmitting).not.toHaveBeenCalled()
    expect(fetcher).toHaveBeenCalledExactlyOnceWith('/api/wallet/action/prepare', expect.any(Object))
    expect(local20Wallet.busy).toBe(false)
    expect(metamask.listenerCount()).toBe(3)
  })

  it.each(['invalid signature', 'abort at submission boundary'] as const)('does not post a token creation on %s', async reason => {
    const metamask = Object.assign(mockProvider({ signTypedData: () => reason === 'invalid signature' ? 'invalid' : walletSignature }), { isMetaMask: true })
    Object.assign(mockWindow(), { ethereum: metamask })
    const fetcher = vi.fn().mockResolvedValue(Response.json({ nonce: '1', valid_until_height: '130' }))
    vi.stubGlobal('fetch', fetcher)
    const store = await import('./walletStore')
    await store.connectWallet('metamask')
    const controller = new AbortController()
    const onSubmitting = vi.fn(() => controller.abort())
    await expect(store.sendWalletTransaction(node, { type: 'issue_token', name: 'Token', symbol: 'TOK', decimals: 8, totalSupply: '100000000' }, { signal: controller.signal, onSubmitting }))
      .rejects.toThrow(reason === 'invalid signature' ? 'Invalid wallet signature' : 'abort')
    expect(onSubmitting).toHaveBeenCalledTimes(reason === 'invalid signature' ? 0 : 1)
    expect(fetcher).toHaveBeenCalledExactlyOnceWith('/api/wallet/action/prepare', expect.any(Object))
  })

  it('retains the transaction result after cancellation once the POST was dispatched', async () => {
    const metamask = Object.assign(mockProvider({ signTypedData: () => walletSignature }), { isMetaMask: true })
    Object.assign(mockWindow(), { ethereum: metamask })
    let finishSubmit!: (value: Response) => void
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json({ nonce: '1', valid_until_height: '130' }))
      .mockImplementationOnce(() => new Promise<Response>(resolve => { finishSubmit = resolve }))
    vi.stubGlobal('fetch', fetcher)
    const store = await import('./walletStore')
    const { local20Wallet } = await import('./local20Wallet')
    await store.connectWallet('metamask')
    const controller = new AbortController()
    const onSubmitting = vi.fn(() => { expect(fetcher).toHaveBeenCalledTimes(1) })
    const result = store.sendWalletTransaction(node, { type: 'issue_token', name: 'Token', symbol: 'TOK', decimals: 8, totalSupply: '100000000' }, { signal: controller.signal, onSubmitting })
    await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2))
    controller.abort()
    metamask.changeAccount(secondAccount)
    expect(local20Wallet.busy).toBe(true)
    finishSubmit(Response.json({ tx_id: txID }))
    await expect(result).resolves.toEqual({ txId: txID, tx_id: txID })
    expect(onSubmitting).toHaveBeenCalledOnce()
    expect(fetcher.mock.calls.map(([path]) => path)).toEqual(['/api/wallet/action/prepare', '/api/wallet/action/submit'])
    expect(local20Wallet.busy).toBe(false)
  })

  it('sends all unique MetaMask approvals together and holds the wallet lock until they settle', async () => {
    const browser = mockWindow()
    const approvals: Array<(accepted: boolean) => void> = []
    const watchAsset = vi.fn(() => new Promise<boolean>(resolve => approvals.push(resolve)))
    const metamask = Object.assign(mockProvider({ chain: '0x1', watchAsset }), { isMetaMask: true })
    Object.assign(browser, { ethereum: metamask })
    const { importLocal20Assets, local20Wallet } = await import('./local20Wallet')
    const onProgress = vi.fn()
    const duplicate = { ...fbtc, address: fbtc.address.toUpperCase().replace('0X', '0x') }
    const result = importLocal20Assets('metamask', [fbtc, duplicate, feth], { onProgress })
    await vi.waitFor(() => expect(watchAsset).toHaveBeenCalledTimes(2))
    expect(local20Wallet.busy).toBe(true)
    await expect(importLocal20Assets('metamask', [fbtc])).rejects.toThrow('busy')
    approvals[0](true)
    await vi.waitFor(() => expect(onProgress).toHaveBeenCalledTimes(1))
    expect(local20Wallet.busy).toBe(true)
    approvals[1](false)
    await expect(result).resolves.toMatchObject({ total: 2, completed: 2, accepted: 1, failed: 1, stopped: true, error: { code: 4001 } })
    expect(metamask.request.mock.calls.filter(([request]) => request.method === 'wallet_switchEthereumChain')).toHaveLength(1)
    expect(onProgress.mock.calls.map(([value]) => value)).toEqual([
      { total: 2, completed: 1, accepted: 1, failed: 0 },
      { total: 2, completed: 2, accepted: 1, failed: 1 },
    ])
    expect(local20Wallet.busy).toBe(false)
  })

  it('prompts OKX sequentially and stops remaining requests when a prompt is rejected', async () => {
    const browser = mockWindow()
    const approvals: Array<(accepted: boolean) => void> = []
    const watchAsset = vi.fn(() => new Promise<boolean>(resolve => approvals.push(resolve)))
    const okx = mockProvider({ watchAsset })
    Object.assign(browser, { okxwallet: okx })
    const { importLocal20Assets } = await import('./local20Wallet')
    const result = importLocal20Assets('okx', [fbtc, feth])
    await vi.waitFor(() => expect(watchAsset).toHaveBeenCalledTimes(1))
    approvals[0](false)
    await expect(result).resolves.toMatchObject({ total: 2, completed: 1, accepted: 0, failed: 1, stopped: true })
    expect(watchAsset).toHaveBeenCalledTimes(1)
  })

  it('does not send the next OKX request after the account changes', async () => {
    const browser = mockWindow()
    const watchAsset = vi.fn(() => {
      okx.changeAccount(secondAccount)
      return true
    })
    const okx = mockProvider({ watchAsset })
    Object.assign(browser, { okxwallet: okx })
    const { importLocal20Assets } = await import('./local20Wallet')
    await expect(importLocal20Assets('okx', [fbtc, feth])).resolves.toMatchObject({
      total: 2, completed: 1, accepted: 1, failed: 0, stopped: true, error: { kind: 'changed' },
    })
    expect(watchAsset).toHaveBeenCalledTimes(1)
  })

  it('keeps an outstanding OKX prompt locked after abort and does not open a second prompt', async () => {
    const browser = mockWindow()
    const approvals: Array<(accepted: boolean) => void> = []
    const watchAsset = vi.fn(() => new Promise<boolean>(resolve => approvals.push(resolve)))
    Object.assign(browser, { okxwallet: mockProvider({ watchAsset }) })
    const { importLocal20Assets, local20Wallet } = await import('./local20Wallet')
    const controller = new AbortController()
    const result = importLocal20Assets('okx', [fbtc, feth], { signal: controller.signal })
    await vi.waitFor(() => expect(watchAsset).toHaveBeenCalledTimes(1))
    controller.abort()
    expect(local20Wallet.busy).toBe(true)
    approvals[0](true)
    await expect(result).resolves.toEqual({ total: 2, completed: 1, accepted: 1, failed: 0, stopped: true })
    expect(watchAsset).toHaveBeenCalledTimes(1)
    expect(local20Wallet.busy).toBe(false)
  })

  it('continues OKX after a token-specific failure and stops on unsupported wallet methods', async () => {
    const browser = mockWindow()
    const failure = Object.assign(new Error('token rejected by validation'), { code: -32602 })
    const watchAsset = vi.fn<() => boolean>()
      .mockImplementationOnce(() => { throw failure })
      .mockReturnValueOnce(true)
    Object.assign(browser, { okxwallet: mockProvider({ watchAsset }) })
    const { importLocal20Assets } = await import('./local20Wallet')
    await expect(importLocal20Assets('okx', [fbtc, feth])).resolves.toEqual({
      total: 2, completed: 2, accepted: 1, failed: 1, stopped: false, error: failure,
    })

    const unsupported = Object.assign(new Error('unsupported method'), { code: -32601 })
    watchAsset.mockClear().mockImplementation(() => { throw unsupported })
    await expect(importLocal20Assets('okx', [fbtc, feth])).resolves.toEqual({
      total: 2, completed: 1, accepted: 0, failed: 1, stopped: true, error: unsupported,
    })
    expect(watchAsset).toHaveBeenCalledTimes(1)
  })

  it('builds WitnessVote EIP-712 typed data with 4 evidence fields for PASS and zero defaults for FAIL/ABSTAIN', async () => {
    const browser = mockWindow()
    let signedPayload = ''
    const metamask = Object.assign(mockProvider({
      signTypedData: params => { signedPayload = (params as [string, string])[1]; return walletSignature },
    }), { isMetaMask: true })
    Object.assign(browser, { ethereum: metamask })
    const fetcher = vi.fn(async (path: string, _init?: RequestInit) => Response.json(
      path === '/api/wallet/action/prepare' ? { nonce: '0', valid_until_height: '250' } : { tx_id: txID },
    ))
    vi.stubGlobal('fetch', fetcher)

    const { walletActionFields, local20WalletActionTypedData } = await import('./local20WalletActions')
    const failFields = walletActionFields({
      type: 'witness_vote', requestId: 'req-fail', round: 2, vote: 'FAIL',
      rechargeBlockHeight: '100', rechargeBlockHash: '0x' + 'a'.repeat(64),
      referenceBlockHeight: '163', referenceBlockHash: '0x' + 'b'.repeat(64),
    })
    expect(failFields).toEqual({
      requestId: 'req-fail', round: '2', vote: 'FAIL', reason: '',
      rechargeBlockHeight: '0', rechargeBlockHash: '', referenceBlockHeight: '0', referenceBlockHash: '',
    })
    expect(walletActionFields({ type: 'witness_vote', requestId: 'req-abs', round: 1, vote: 'ABSTAIN' })).toEqual({
      requestId: 'req-abs', round: '1', vote: 'ABSTAIN', reason: '',
      rechargeBlockHeight: '0', rechargeBlockHash: '', referenceBlockHeight: '0', referenceBlockHash: '',
    })

    const rechargeHash = '0x' + '1'.repeat(64)
    const referenceHash = '0x' + '2'.repeat(64)
    const store = await import('./walletStore')
    await store.connectWallet('metamask')
    await expect(store.sendWalletTransaction(node, {
      type: 'witness_vote', requestId: 'req-pass', round: 3, vote: 'PASS',
      rechargeBlockHeight: '1000', rechargeBlockHash: rechargeHash,
      referenceBlockHeight: '1063', referenceBlockHash: referenceHash,
    })).resolves.toEqual({ txId: txID, tx_id: txID })

    const typed = JSON.parse(signedPayload)
    expect(typed).toEqual(local20WalletActionTypedData({
      account, action: 'witness_vote', nonce: '0', valid_until_height: '250',
      fields: {
        requestId: 'req-pass', round: '3', vote: 'PASS', reason: '',
        rechargeBlockHeight: '1000', rechargeBlockHash: rechargeHash,
        referenceBlockHeight: '1063', referenceBlockHash: referenceHash,
      },
    }))
    expect(typed.primaryType).toBe('WitnessVote')
    expect(typed.types.WitnessVote.map((f: { name: string }) => f.name)).toEqual([
      'account', 'feeFB', 'nonce', 'validUntilHeight',
      'requestId', 'round', 'vote', 'reason',
      'rechargeBlockHeight', 'rechargeBlockHash', 'referenceBlockHeight', 'referenceBlockHash',
    ])
    expect(JSON.parse(String(fetcher.mock.calls[0][1]?.body)).fields).toMatchObject({
      vote: 'PASS',
      rechargeBlockHeight: '1000',
      rechargeBlockHash: rechargeHash,
      referenceBlockHeight: '1063',
      referenceBlockHash: referenceHash,
    })
  })
})

describe('local20 wallet silent auto-restore and transient disconnect recovery', () => {
  function mockStorage() {
    const store = new Map<string, string>()
    const storage = {
      getItem: vi.fn((k: string) => store.get(k) ?? null),
      setItem: vi.fn((k: string, v: string) => { store.set(k, v) }),
      removeItem: vi.fn((k: string) => { store.delete(k) }),
      clear: vi.fn(() => { store.clear() }),
    }
    vi.stubGlobal('localStorage', storage)
    return storage
  }

  function controllableProvider(options: { chain?: string; accounts?: string[] } = {}) {
    let chain = options.chain ?? '0xc3c8'
    let accounts = options.accounts ?? [firstAccount]
    let failAccounts = false
    const listeners = new Map<string, Set<(value?: unknown) => void>>()
    const emit = (event: string, value?: unknown) => {
      for (const listener of [...(listeners.get(event) ?? [])]) listener(value)
    }
    return {
      request: vi.fn(async ({ method, params }: { method: string; params?: unknown }) => {
        if (method === 'eth_accounts') {
          if (failAccounts) throw new Error('provider restarting')
          return accounts
        }
        if (method === 'eth_requestAccounts') return accounts
        if (method === 'eth_chainId') return chain
        if (method === 'wallet_switchEthereumChain') {
          chain = (params as [{ chainId: string }])[0].chainId
          return null
        }
        if (method === 'eth_signTypedData_v4') return walletSignature
        throw new Error(method)
      }),
      on(name: string, listener: (value?: unknown) => void) {
        const set = listeners.get(name) ?? new Set()
        set.add(listener)
        listeners.set(name, set)
      },
      removeListener: (name: string, listener: (value?: unknown) => void) => listeners.get(name)?.delete(listener),
      listenerCount: () => [...listeners.values()].reduce((n, s) => n + s.size, 0),
      emit,
      setAccounts: (next: string[]) => { accounts = next },
      setChain: (next: string) => { chain = next },
      setFailAccounts: (v: boolean) => { failAccounts = v },
    }
  }

  beforeEach(() => {
    vi.resetModules()
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.unstubAllEnvs()
  })

  it('silently restores persisted wallet on reload using only eth_accounts and eth_chainId without popups or ledger fetch', async () => {
    const browser = mockWindow()
    const storage = mockStorage()
    const fetcher = vi.fn()
    vi.stubGlobal('fetch', fetcher)
    const okx = controllableProvider({ chain: '0x1' })
    Object.assign(browser, { okxwallet: okx })
    storage.setItem('dex_local20_wallet_id', 'okx')

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    await vi.waitFor(() => expect(wallet.local20Wallet.address).toBe(account))
    expect(wallet.local20Wallet.walletId).toBe('okx')
    expect(wallet.local20Wallet.chainId).toBe('0x1')
    expect(okx.listenerCount()).toBe(3)
    expect(okx.request.mock.calls.map(c => c[0].method)).toEqual(['eth_accounts', 'eth_chainId'])
    expect(fetcher).not.toHaveBeenCalled()

                                                                             
    await expect(wallet.registerLocal20Witness(node, account, stake, { signal: new AbortController().signal })).rejects.toThrow('changed')

    stop()
    wallet.disconnectLocal20Wallet()
  })

  it('does nothing when Local20 network is not configured even if storage has a wallet preference', async () => {
    const browser = mockWindow('https://unconfigured.example')
    const storage = mockStorage()
    const fetcher = vi.fn()
    vi.stubGlobal('fetch', fetcher)
    const okx = controllableProvider()
    Object.assign(browser, { okxwallet: okx })
    storage.setItem('dex_local20_wallet_id', 'okx')

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    expect(await wallet.restoreLocal20Wallet()).toBe(false)
    expect(wallet.local20Wallet.address).toBe('')
    expect(okx.request).not.toHaveBeenCalled()
    expect(okx.listenerCount()).toBe(0)
    expect(fetcher).not.toHaveBeenCalled()
    stop()
  })

  it('never auto-reconnects after explicit disconnectLocal20Wallet()', async () => {
    const browser = mockWindow()
    const storage = mockStorage()
    const okx = controllableProvider()
    Object.assign(browser, { okxwallet: okx })

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    await wallet.connectLocal20Wallet('okx')
    expect(storage.getItem('dex_local20_wallet_id')).toBe('okx')

    wallet.disconnectLocal20Wallet()
    expect(storage.getItem('dex_local20_wallet_id')).toBeNull()
    expect(okx.listenerCount()).toBe(0)
    const callsAfterDisconnect = okx.request.mock.calls.length

    okx.emit('connect')
    browser.dispatchEvent(new CustomEvent('eip6963:announceProvider', { detail: { info: { rdns: 'com.okx.wallet' }, provider: okx } }))
    browser.dispatchEvent(new Event('focus'))
    await Promise.resolve()
    expect(wallet.local20Wallet.address).toBe('')
    expect(okx.request).toHaveBeenCalledTimes(callsAfterDisconnect)
    stop()
  })

  it('recovers from provider disconnect via connect event, bounded backoff, and throttled wake without leaking listeners', async () => {
    vi.useFakeTimers()
    const browser = mockWindow()
    mockStorage()
    const okx = controllableProvider()
    Object.assign(browser, { okxwallet: okx })

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    await wallet.connectLocal20Wallet('okx')
    expect(okx.listenerCount()).toBe(3)

                                                                                                  
    okx.emit('disconnect')
    expect(wallet.local20Wallet.address).toBe('')
    expect(okx.listenerCount()).toBe(1)                                       
    okx.emit('connect')
    await vi.waitFor(() => expect(wallet.local20Wallet.address).toBe(account))
    expect(okx.listenerCount()).toBe(3)

                                                                          
    okx.setFailAccounts(true)
    okx.emit('disconnect')
    expect(wallet.local20Wallet.address).toBe('')
    await vi.advanceTimersByTimeAsync(300)                
    expect(wallet.local20Wallet.address).toBe('')
    okx.setFailAccounts(false)
    await vi.advanceTimersByTimeAsync(1000)                   
    expect(wallet.local20Wallet.address).toBe(account)
    expect(okx.listenerCount()).toBe(3)

                                                                                                                      
    okx.setFailAccounts(true)
    okx.emit('disconnect')
    await vi.advanceTimersByTimeAsync(300 + 1000 + 2500)
    expect(wallet.local20Wallet.address).toBe('')
    expect(okx.listenerCount()).toBe(0)

    okx.setFailAccounts(false)
    const callsBeforeWake = okx.request.mock.calls.length
    browser.dispatchEvent(new Event('focus'))
    browser.dispatchEvent(new Event('focus'))                           
    await vi.waitFor(() => expect(wallet.local20Wallet.address).toBe(account))
    expect(okx.request.mock.calls.length - callsBeforeWake).toBe(2)                                   
    expect(okx.listenerCount()).toBe(3)

    stop()
    wallet.disconnectLocal20Wallet()
  })

  it('aborts in-flight signing on disconnect and still auto-recovers once busy clears', async () => {
    vi.useFakeTimers()
    const browser = mockWindow()
    mockStorage()
    let finishSign!: (sig: string) => void
    const okx = controllableProvider()
    okx.request.mockImplementation(async ({ method }: { method: string }) => {
      if (method === 'eth_accounts' || method === 'eth_requestAccounts') return [firstAccount]
      if (method === 'eth_chainId') return '0xc3c8'
      if (method === 'eth_signTypedData_v4') return new Promise<string>(resolve => { finishSign = resolve })
      throw new Error(method)
    })
    Object.assign(browser, { okxwallet: okx })
    const fetcher = vi.fn(async (path: string) => Response.json(
      path === '/api/wallet/action/prepare' ? { nonce: '1', valid_until_height: '250' } : { tx_id: txID },
    ))
    vi.stubGlobal('fetch', fetcher)

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    await wallet.connectLocal20Wallet('okx')

    const pending = wallet.sendLocal20WalletTransaction(node, { type: 'transfer', to: secondAccount, token: feth.address, amount: '1' })
    await vi.waitFor(() => expect(finishSign).toBeTypeOf('function'))
    okx.emit('disconnect')
    expect(wallet.local20Wallet.address).toBe('')
    finishSign(walletSignature)
    await expect(pending).rejects.toThrow('changed')
    expect(fetcher).toHaveBeenCalledTimes(1)                                    

                                                                        
    await vi.advanceTimersByTimeAsync(300)
    expect(wallet.local20Wallet.address).toBe(account)
    expect(okx.listenerCount()).toBe(3)

    stop()
    wallet.disconnectLocal20Wallet()
  })

  it('handles late EIP-6963 injection, ignores stale restore after manual disconnect/connect, and isolates MetaMask from spoofed OKX', async () => {
    vi.useFakeTimers()
    const browser = mockWindow()
    const storage = mockStorage()
    storage.setItem('dex_local20_wallet_id', 'metamask')
                                                                           
    const spoofedOkx = Object.assign(controllableProvider(), { isMetaMask: true, isOkxWallet: true })
    Object.assign(browser, { ethereum: spoofedOkx, okxwallet: spoofedOkx })

    const wallet = await import('./local20Wallet')
    const stop = wallet.mountLocal20WalletSession()
    await Promise.resolve()
    expect(wallet.local20Wallet.address).toBe('')
    expect(spoofedOkx.request).not.toHaveBeenCalled()

                                                                           
    let resolveAccounts!: (v: string[]) => void
    const realMM = controllableProvider()
    realMM.request.mockImplementationOnce(() => new Promise<string[]>(resolve => { resolveAccounts = resolve }))
    browser.dispatchEvent(new CustomEvent('eip6963:announceProvider', { detail: { info: { rdns: 'io.metamask' }, provider: realMM } }))
    await vi.waitFor(() => expect(resolveAccounts).toBeTypeOf('function'))

                                                                                                              
    wallet.disconnectLocal20Wallet()
    resolveAccounts([firstAccount])
    await vi.advanceTimersByTimeAsync(50)
    expect(wallet.local20Wallet.address).toBe('')
    expect(realMM.listenerCount()).toBe(0)

                                                                                                                 
    storage.setItem('dex_local20_wallet_id', 'okx')
    spoofedOkx.setAccounts([])
    stop()
    const stop2 = wallet.mountLocal20WalletSession()
    await vi.waitFor(() => expect(spoofedOkx.request).toHaveBeenCalledWith({ method: 'eth_accounts' }))
    expect(wallet.local20Wallet.address).toBe('')
    expect(storage.getItem('dex_local20_wallet_id')).toBe('okx')
    expect(spoofedOkx.listenerCount()).toBe(0)

    spoofedOkx.setAccounts([secondAccount])
    await vi.advanceTimersByTimeAsync(1600)
    browser.dispatchEvent(new Event('focus'))
    await vi.waitFor(() => expect(wallet.local20Wallet.address).toBe(secondAccount.toLowerCase()))
    stop2()
    wallet.disconnectLocal20Wallet()
  })

  it('retries eth_signTypedData_v4 once on 4100 after same-account reauth, rejects account switch, and formats 4100 guidance', async () => {
    const browser = mockWindow()
    mockStorage()
    let signAttempt = 0
    let reauthAccount = firstAccount
    const prov = controllableProvider()
    prov.request.mockImplementation(async ({ method }: { method: string }) => {
      if (method === 'eth_accounts') return [firstAccount]
      if (method === 'eth_requestAccounts') return [reauthAccount]
      if (method === 'eth_chainId') return '0xc3c8'
      if (method === 'eth_signTypedData_v4') {
        signAttempt++
        if (signAttempt === 1) throw Object.assign(new Error('Unauthorized'), { code: 4100 })
        return walletSignature
      }
      throw new Error(method)
    })
    browser.addEventListener('eip6963:requestProvider', () => {
      browser.dispatchEvent(new CustomEvent('eip6963:announceProvider', {
        detail: { info: { rdns: 'io.rabby', name: 'Rabby' }, provider: prov },
      }))
    })
    const fetcher = vi.fn(async (path: string) => Response.json(
      path === '/api/wallet/action/prepare' ? { nonce: '1', valid_until_height: '250' } : { tx_id: txID },
    ))
    vi.stubGlobal('fetch', fetcher)

    const wallet = await import('./local20Wallet')
    await wallet.connectLocal20Wallet('io.rabby')
    expect(wallet.getLocal20WalletName('io.rabby')).toBe('Rabby')

                                                                 
    await expect(wallet.sendLocal20WalletTransaction(node, { type: 'transfer', to: secondAccount, token: feth.address, amount: '1' }))
      .resolves.toEqual({ txId: txID, tx_id: txID })
    expect(signAttempt).toBe(2)

                                                                                 
    signAttempt = 0
    reauthAccount = secondAccount
    await expect(wallet.sendLocal20WalletTransaction(node, { type: 'transfer', to: secondAccount, token: feth.address, amount: '1' }))
      .rejects.toThrow('changed')

                                                                 
    expect(wallet.local20WalletErrorMessage({ code: 4100 }, true)).toContain('not authorized')
    expect(wallet.local20WalletErrorMessage({ data: { code: 4100 } }, false)).toContain('尚未授权')
    wallet.disconnectLocal20Wallet()
  })
})
