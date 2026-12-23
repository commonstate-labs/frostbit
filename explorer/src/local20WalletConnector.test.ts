// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18548"}
import { expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'

const alice = '0x1111111111111111111111111111111111111111'
const bob = '0x2222222222222222222222222222222222222222'
const carol = '0x3333333333333333333333333333333333333333'

function mockProvider(initialAddress: string, chain = '0xc3c8') {
  let address = initialAddress
  const listeners = new Map<string, (value: unknown) => void>()
  return {
    request: vi.fn(async ({ method }: { method: string }): Promise<unknown> => {
      if (method === 'eth_chainId') return chain
      if (method === 'eth_requestAccounts' || method === 'eth_accounts') return [address]
      throw new Error(method)
    }),
    on: (event: string, listener: (value: unknown) => void) => listeners.set(event, listener),
    removeListener: (event: string) => listeners.delete(event),
    changeAccount(next: string) {
      address = next
      listeners.get('accountsChanged')?.([address])
    },
  }
}

it('shows the active wallet address and updates it when the account changes or disconnects', async () => {

  const metamask = Object.assign(mockProvider(alice), { isMetaMask: true })
  const okx = mockProvider(carol)
  window.ethereum = metamask
  window.okxwallet = okx
  const { default: Connector } = await import('./components/Local20WalletConnector.vue')
  const app = createApp(Connector)
  app.use(createI18n({ legacy: false, locale: 'en' }))
  const root = document.createElement('div')
  document.body.appendChild(root)
  app.mount(root)
  const trigger = root.querySelector<HTMLButtonElement>('.icon-menu-trigger')!
  const address = () => trigger.querySelector('.local-wallet-address')?.textContent

  try {
    expect(trigger.getAttribute('aria-label')).toBe('Connect wallet')
    expect(address()).toBeUndefined()
    trigger.click()
    await nextTick()
    root.querySelector<HTMLButtonElement>('[aria-label="Connect MetaMask"]')!.click()
    await vi.waitFor(() => expect(address()).toBe('0x111111…111111'))
    expect(trigger.getAttribute('aria-label')).toBe(`MetaMask · ${alice}`)

    trigger.click()
    await nextTick()
    expect(root.querySelector('.local-wallet-full-address')?.textContent).toBe(alice)
    const requestCount = metamask.request.mock.calls.length
    metamask.changeAccount(bob)
    await nextTick()
    expect(address()).toBe('0x222222…222222')
    expect(trigger.getAttribute('aria-label')).toBe(`MetaMask · ${bob}`)
    expect(root.querySelector('.local-wallet-full-address')?.textContent).toBe(bob)
    expect(metamask.request).toHaveBeenCalledTimes(requestCount)

    root.querySelector<HTMLButtonElement>('[aria-label="Connect OKX Wallet"]')!.click()
    await vi.waitFor(() => expect(address()).toBe('0x333333…333333'))
    expect(trigger.getAttribute('aria-label')).toBe(`OKX Wallet · ${carol}`)
    trigger.click()
    await nextTick()
    root.querySelector<HTMLButtonElement>('[aria-label="Disconnect wallet"]')!.click()
    await nextTick()
    expect(address()).toBeUndefined()
    expect(trigger.getAttribute('aria-label')).toBe('Connect wallet')
    expect(root.querySelector('.local-wallet-full-address')).toBeNull()
  } finally {
    app.unmount()
    root.remove()
    localStorage.clear()
    delete window.ethereum
    delete window.okxwallet
    vi.unstubAllEnvs()
  }
})

it('silently restores saved wallet on mount, shows switch button on wrong chain, and cleans up wake listeners on unmount', async () => {
  vi.resetModules()
  localStorage.setItem('dex_local20_wallet_id', 'okx')
  const okx = mockProvider(carol, '0x1')
  window.okxwallet = okx
  const { default: Connector } = await import('./components/Local20WalletConnector.vue')
  const { disconnectLocal20Wallet } = await import('./local20Wallet')
  const app = createApp(Connector)
  app.use(createI18n({ legacy: false, locale: 'en' }))
  const root = document.createElement('div')
  document.body.appendChild(root)
  app.mount(root)
  const trigger = root.querySelector<HTMLButtonElement>('.icon-menu-trigger')!
  try {
    await vi.waitFor(() => expect(trigger.querySelector('.local-wallet-address')?.textContent).toBe('0x333333…333333'))
    expect(okx.request.mock.calls.map(c => c[0].method)).toEqual(['eth_accounts', 'eth_chainId'])
    trigger.click()
    await nextTick()
    expect(root.querySelector('[aria-label="Switch to Local20"]')).not.toBeNull()

    app.unmount()
    const callsAfterUnmount = okx.request.mock.calls.length
    window.dispatchEvent(new Event('focus'))
    await nextTick()
    expect(okx.request).toHaveBeenCalledTimes(callsAfterUnmount)
  } finally {
    disconnectLocal20Wallet()
    root.remove()
    localStorage.clear()
    delete window.okxwallet
    vi.unstubAllEnvs()
  }
})

it('discovers third-party EIP-6963 wallets, blocks unsafe SVG/HTTP icons, and connects Rabby', async () => {
  vi.resetModules()
  const rabby = mockProvider(alice)
  const announce = () => {
    window.dispatchEvent(new CustomEvent('eip6963:announceProvider', {
      detail: {
        info: { rdns: 'io.rabby', name: 'Rabby Wallet', icon: 'https://evil.example/logo.png' },
        provider: rabby,
      },
    }))
  }
  window.addEventListener('eip6963:requestProvider', announce)
  const { default: Connector } = await import('./components/Local20WalletConnector.vue')
  const { disconnectLocal20Wallet, sanitizeWalletIconDataUri } = await import('./local20Wallet')

  expect(sanitizeWalletIconDataUri('https://evil.example/logo.png')).toBeUndefined()
  expect(sanitizeWalletIconDataUri('javascript:alert(1)')).toBeUndefined()
  expect(sanitizeWalletIconDataUri(`data:image/svg+xml;base64,${btoa('<svg><script>alert(1)</script></svg>')}`)).toBeUndefined()
  expect(sanitizeWalletIconDataUri(`data:image/svg+xml;base64,${btoa('<svg onload="alert(1)"></svg>')}`)).toBeUndefined()
  const validPng = 'data:image/png;base64,iVBORw0KGgo='
  expect(sanitizeWalletIconDataUri(validPng)).toBe(validPng)

  const app = createApp(Connector)
  app.use(createI18n({ legacy: false, locale: 'en' }))
  const root = document.createElement('div')
  document.body.appendChild(root)
  app.mount(root)
  const trigger = root.querySelector<HTMLButtonElement>('.icon-menu-trigger')!
  try {
    trigger.click()
    await nextTick()
    const rabbyBtn = root.querySelector<HTMLButtonElement>('[aria-label="Connect Rabby Wallet"]')
    expect(rabbyBtn).not.toBeNull()
    expect(rabbyBtn!.querySelector('img')).toBeNull()
    expect(rabbyBtn!.querySelector('.wallet-logo-badge')?.textContent).toBe('R')
    rabbyBtn!.click()
    await vi.waitFor(() => expect(trigger.querySelector('.local-wallet-address')?.textContent).toBe('0x111111…111111'))
    expect(trigger.getAttribute('aria-label')).toBe(`Rabby Wallet · ${alice}`)
  } finally {
    window.removeEventListener('eip6963:requestProvider', announce)
    disconnectLocal20Wallet()
    app.unmount()
    root.remove()
    localStorage.clear()
  }
})

it('stays fail-closed before /api/wallet/network resolves, then restores once without duplicate session mounts', async () => {
  vi.resetModules()
  const prodOrigin = window.location.origin
  localStorage.setItem('dex_local20_wallet_id', 'okx')
  const okx = mockProvider(carol, '0x1')
  window.okxwallet = okx
  let finishNetwork!: (response: Response) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(resolve => { finishNetwork = resolve })))

  const network = await import('./local20Network')
  const wallet = await import('./local20Wallet')
  const { default: Connector } = await import('./components/Local20WalletConnector.vue')
  const loading = network.loadLocal20Network()

  const app = createApp(Connector)
  app.use(createI18n({ legacy: false, locale: 'en' }))
  const root = document.createElement('div')
  document.body.appendChild(root)
  app.mount(root)
  const trigger = root.querySelector<HTMLButtonElement>('.icon-menu-trigger')!

  try {
                                                                                                             
    await nextTick()
    expect(okx.request).not.toHaveBeenCalled()
    trigger.click()
    await nextTick()
    root.querySelector<HTMLButtonElement>('[aria-label="Connect OKX Wallet"]')!.click()
    await vi.waitFor(() => expect(root.querySelector('.local-wallet-error')?.textContent).toContain('not configured'))
    expect(okx.request).not.toHaveBeenCalled()

                                                                                                                   
    finishNetwork(Response.json({
      enabled: true, chain_id: 51025, network_name: 'FrostBit',
      public_origin: prodOrigin, rpc_url: `${prodOrigin}/rpc`,
      wallet_node: '203.0.113.10:6000', expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732',
    }))
    await loading
    await vi.waitFor(() => expect(trigger.querySelector('.local-wallet-address')?.textContent).toBe('0x333333…333333'))
    expect(okx.request.mock.calls.map(c => c[0].method)).toEqual(['eth_accounts', 'eth_chainId'])
    expect(root.querySelector('.local-wallet-error')).toBeNull()

                                                                                
    const callsBeforeObs = okx.request.mock.calls.length
    network.setLocal20ObservationNodes(['203.0.113.11:6000'], true)
    await nextTick()
    expect(okx.request).toHaveBeenCalledTimes(callsBeforeObs)

                                                                      
    trigger.click()
    await nextTick()
    expect(root.querySelector('[aria-label="Switch to FrostBit"]')).not.toBeNull()
  } finally {
    wallet.disconnectLocal20Wallet()
    app.unmount()
    root.remove()
    localStorage.clear()
    delete window.okxwallet
    vi.unstubAllGlobals()
  }
})
