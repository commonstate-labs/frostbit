// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:22548"}
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { enrichAsset } from './assetMetadata'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import MyAssetsPanel from './components/MyAssetsPanel.vue'
import { explorerStore } from './explorerStore'
import { local20Wallet } from './local20Wallet'
import type { AddressResponse, TokenBalance } from './types'

const mocks = vi.hoisted(() => ({ fetchAddress: vi.fn(), fetchTokens: vi.fn(), importLocal20Assets: vi.fn(), sendWalletTransaction: vi.fn() }))
vi.mock('./api', () => ({ fetchAddress: mocks.fetchAddress, fetchTokens: mocks.fetchTokens }))
vi.mock('./walletStore', () => ({ sendWalletTransaction: mocks.sendWalletTransaction }))
vi.mock('./explorerStore', async () => {
  const { reactive } = await import('vue')
  const explorerStore = reactive({ current: '' })
  return { explorerStore, baseHttp: () => explorerStore.current }
})
vi.mock('./local20Wallet', async () => {
  const { reactive } = await import('vue')
  return {
    local20ChainId: '0xc3c8',
    local20Wallet: reactive({ address: '', chainId: '0xc3c8', walletId: 'metamask' }),
    getLocal20WalletName: (id: string) => ({ metamask: 'MetaMask', okx: 'OKX', 'io.rabby': 'Rabby' }[id] ?? id),
    importLocal20Assets: mocks.importLocal20Assets,
    local20WalletErrorMessage: (error: Error) => error.message,
  }
})

const alice = '0x1111111111111111111111111111111111111111'
const bob = '0x2222222222222222222222222222222222222222'
const btc = {
  assetId: '0x0000000000000000000000000000000000000000000000000000000000000003',
  address: '0x4944f4d56d5ec42704c4411b8cb20a792b6b24a7',
  name: 'FrostBit BTC', symbol: 'FBTC', decimals: 8, sourceChain: 'btc',
}
let app: App<Element> | undefined
let mountedRoot: HTMLElement | undefined

function account(address: string, balances: Record<string, TokenBalance>): AddressResponse {
  return { account: { address, exists: true, nonce: 0, balances, is_miner: false } }
}

function mount() {
  const root = document.createElement('div')
  mountedRoot = root
  document.body.appendChild(root)
  app = createApp({ render: () => h(MyAssetsPanel, { node: '127.0.0.1:22600' }) })
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount(root)
  return root
}

async function flush() {
  for (let i = 0; i < 4; i++) await nextTick()
}

beforeEach(() => {
  explorerStore.current = ''
  Object.assign(local20Wallet, { address: alice, chainId: '0xc3c8', walletId: 'metamask' })
  mocks.fetchAddress.mockReset()
  mocks.fetchTokens.mockReset().mockResolvedValue({ tokens: [] })
  mocks.importLocal20Assets.mockReset()
  mocks.sendWalletTransaction.mockReset()
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ chainId: 50120, assets: [btc] }) }))
})

afterEach(() => {
  app?.unmount()
  app = undefined
  mountedRoot?.remove()
  mountedRoot = undefined
  vi.unstubAllGlobals()
})

it('shows held balances and provides a direct recharge link for unheld BTC', async () => {
  mocks.fetchAddress.mockResolvedValue(account(alice, { [FB_ASSET_ID]: { balance: '2000000000', order_frozen_balance: '1', miner_locked_balance: '300000000' } }))
  const root = mount()
  await flush()
  expect(fetch).toHaveBeenCalledExactlyOnceWith('http://127.0.0.1:22546/api/local-assets', expect.objectContaining({ credentials: 'omit' }))
  const balances = root.querySelector('[role="table"]')
  expect(balances?.textContent).toContain('20')
  expect(balances?.textContent).toContain('0.00000001')
  expect(balances?.textContent).toContain('Mining 3')
  expect(balances?.textContent).not.toContain('FBTC')
  expect(balances?.querySelector('a[href^="#bridge/recharge/"]')).toBeNull()
  expect(balances?.querySelector('a[href="#asset/0x0000000000000000000000000000000000000000000000000000000000000001?node=127.0.0.1%3A22600"]')).not.toBeNull()
  expect(balances?.querySelector('a[href^="#bridge/withdraw/"]')).toBeNull()
  expect(balances?.querySelector('button[aria-label="Transfer FB"]')).not.toBeNull()
  const catalog = root.querySelector('[aria-labelledby="deposit-assets-title"]')
  expect(catalog?.textContent).toContain('Available to deposit')
  const link = catalog?.querySelector('a[aria-label="Deposit BTC"]')
  expect(link?.getAttribute('href')).toBe(`#bridge/recharge/${btc.assetId}`)
  expect(link?.getAttribute('title')).toBe('Deposit BTC')
  expect(link?.textContent?.trim()).toBe('')
  expect(catalog?.querySelector('a[href^="#bridge/withdraw/"], button[aria-haspopup="dialog"]')).toBeNull()
  expect(root.querySelector('button[aria-label="Import FBTC"]')).toBeNull()
})

it('routes same-symbol assets by exact ID and allows deposits for held assets outside the import registry', async () => {
  const ethID = `0x${'a'.repeat(64)}`
  const tronID = `0x${'b'.repeat(64)}`
  const outsideRegistryID = `0x${'c'.repeat(64)}`
  const nativeID = `0x${'d'.repeat(64)}`
  const usdToken = { name: 'USD Coin', symbol: 'USDC', decimals: 6 }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({
    chainId: 50120,
    assets: [
      { ...usdToken, assetId: ethID, address: `0x${'a'.repeat(40)}`, sourceChain: 'eth' },
      { ...usdToken, assetId: tronID, address: `0x${'b'.repeat(40)}`, sourceChain: 'trx' },
    ],
  }) }))
  mocks.fetchTokens.mockImplementation(async () => ({
    tokens: [[ethID, 'eth'], [tronID, 'trx'], [outsideRegistryID, 'bnb']].map(([address, chain]) =>
      enrichAsset({ address, type: 'bridged', native_chain: chain, native_contract: chain === 'trx' ? 'TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t' : '0x' + '12'.repeat(20), metadata: { version: 1, name: 'USD Coin', symbol: 'USDC', decimals: 6 } })),
  }))
  mocks.fetchAddress.mockResolvedValue(account(alice, {
    [ethID]: { balance: '1' },
    [tronID]: { balance: '1' },
    [outsideRegistryID]: { balance: '1' },
    [nativeID]: { balance: '1' },
  }))
  const root = mount()
  await flush()
  function row(assetID: string) {
    return root.querySelector(`[role="row"] > .asset-identity[title="${assetID}"]`)?.parentElement
  }
  for (const assetID of [ethID, tronID, outsideRegistryID]) {
    expect(row(assetID)?.querySelector('a')?.getAttribute('href')).toBe(`#bridge/recharge/${assetID}`)
    expect(row(assetID)?.querySelector(`a[href="#bridge/withdraw/${assetID}"]`)?.getAttribute('aria-label')).toContain('Withdraw')
  }
  expect(row(ethID)?.querySelector('a')?.getAttribute('aria-label')).toBe('Deposit USDC')
  expect(row(tronID)?.querySelector('a')?.getAttribute('aria-label')).toBe('Deposit USDC')
  expect(row(nativeID)?.querySelector('a[href^="#bridge/recharge/"]')).toBeNull()
  expect(row(nativeID)?.querySelector('a[href^="#bridge/withdraw/"]')).toBeNull()
  expect(row(FB_ASSET_ID)?.querySelector('a[href^="#bridge/recharge/"]')).toBeNull()
  for (const assetID of [ethID, tronID, outsideRegistryID, nativeID, FB_ASSET_ID]) {
    expect(row(assetID)?.querySelector('button[aria-haspopup="dialog"]')).not.toBeNull()
    const holders = row(assetID)?.querySelector(`a[href="#asset/${assetID}?node=127.0.0.1%3A22600"]`)
    expect(holders).not.toBeNull()
    expect(holders?.getAttribute('title')).toContain('asset details')
    expect(holders?.getAttribute('aria-label')).toContain('asset details')
    expect(holders?.textContent?.trim()).toBe('')
  }
})

function heldTransferButton(root: HTMLElement, assetId: string) {
  return root.querySelector(`[role="row"] > .asset-identity[title="${assetId}"]`)!
    .parentElement!.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]')!
}

function setTransferInput(root: HTMLElement, selector: string, value: string) {
  const input = root.querySelector<HTMLInputElement>(selector)!
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

function sign(root: HTMLElement) {
  root.querySelector('dialog form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
}

it('signs only the chosen same-symbol asset in its exact precision and links the accepted transfer', async () => {
  const usd6 = { ...btc, assetId: `0x${'5'.repeat(64)}`, symbol: 'USD', decimals: 6 }
  const usd18 = { ...usd6, assetId: `0x${'9'.repeat(64)}`, address: `0x${'9'.repeat(40)}`, decimals: 18 }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({ chainId: 50120, assets: [usd6, usd18] })))
  mocks.fetchAddress.mockResolvedValue(account(alice, {
    [FB_ASSET_ID]: { balance: '100000000' }, [usd6.assetId]: { balance: '1234567' }, [usd18.assetId]: { balance: '1234567000000000000' },
  }))
  const txID = '0x' + 'f'.repeat(64)
  mocks.sendWalletTransaction.mockResolvedValue({ txId: txID })
  const root = mount()
  await vi.waitFor(() => expect(heldTransferButton(root, usd6.assetId)?.disabled).toBe(false))
  for (const [asset, value] of [[usd6.assetId, '1234567'], [usd18.assetId, '1234567000000000000']] as const) {
    heldTransferButton(root, asset).click()
    await flush()
    expect(root.querySelector('dialog')?.textContent).toContain(asset)
    setTransferInput(root, '#transfer-recipient', bob)
    setTransferInput(root, '#transfer-amount', '1.234567')
    sign(root)
    sign(root)
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenLastCalledWith('127.0.0.1:22600', { type: 'transfer', to: bob, asset, amount: value }, expect.objectContaining({ signal: expect.any(AbortSignal) }))
    const link = root.querySelector<HTMLAnchorElement>('dialog a')
    expect(link?.getAttribute('href')).toBe(`#tx/${txID}?node=127.0.0.1%3A22600`)
    root.querySelector<HTMLButtonElement>('dialog button')!.click()
    await flush()
  }
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(2)
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(3)
})

it('rejects malformed recipient, excess precision, zero, frozen funds and an FB transfer that would spend its fee', async () => {
  mocks.fetchAddress.mockResolvedValue(account(alice, { [FB_ASSET_ID]: { balance: '100000000', order_frozen_balance: '200000000' } }))
  const root = mount()
  await flush()
  heldTransferButton(root, FB_ASSET_ID).click()
  await flush()
  setTransferInput(root, '#transfer-recipient', 'bc1qrecipient')
  setTransferInput(root, '#transfer-amount', '0.1')
  sign(root)
  await flush()
  expect(root.querySelector('[role="alert"]')?.textContent).toContain('FrostBit recipient')
  setTransferInput(root, '#transfer-recipient', bob)
  for (const [input, message] of [['0.000000001', '8 decimal places'], ['0', 'greater than zero'], ['2', 'Insufficient available'], ['1', '0.00001 FB']] as const) {
    setTransferInput(root, '#transfer-amount', input)
    sign(root)
    await flush()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain(message)
  }
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  const txId = '0x' + 'a'.repeat(64)
  mocks.sendWalletTransaction.mockRejectedValueOnce(new Error('Request cancelled in wallet.')).mockResolvedValueOnce({ txId })
  setTransferInput(root, '#transfer-amount', '0.99999')
  sign(root)
  await flush()
  expect(root.querySelector('dialog')?.textContent).toContain('Request cancelled in wallet.')
  expect(root.querySelector<HTMLInputElement>('#transfer-amount')?.value).toBe('0.99999')
  sign(root)
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenLastCalledWith(expect.any(String), { type: 'transfer', to: bob, asset: FB_ASSET_ID, amount: '99999000' }, expect.anything())
  expect(root.querySelector('dialog a')?.textContent).toBe(txId)
})

it('uses explicitly labeled smallest units for unregistered tokens and checks FB available for the fee', async () => {
  const id = '0x' + '7'.repeat(64)
  mocks.fetchAddress.mockResolvedValueOnce(account(alice, { [FB_ASSET_ID]: { balance: '999' }, [id]: { balance: '55' } }))
  mocks.fetchAddress.mockResolvedValue(account(alice, { [FB_ASSET_ID]: { balance: '100000000' }, [id]: { balance: '55' } }))
  mocks.sendWalletTransaction.mockResolvedValue({ txId: '0x' + '1'.repeat(64) })
  const root = mount()
  await flush()
  heldTransferButton(root, id).click()
  await flush()
  expect(root.querySelector('dialog')?.textContent).toContain('Amount (smallest units)')
  expect(root.querySelector('dialog')?.textContent).toContain('0.01 FB')
  setTransferInput(root, '#transfer-recipient', bob)
  setTransferInput(root, '#transfer-amount', '1.1')
  sign(root)
  await flush()
  expect(root.querySelector('[role="alert"]')?.textContent).toContain('whole number')
  setTransferInput(root, '#transfer-amount', '3')
  sign(root)
  await flush()
  expect(root.querySelector('[role="alert"]')?.textContent).toContain('network fee')
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  root.querySelector<HTMLButtonElement>('dialog button[type="button"]')!.click()
  root.querySelector<HTMLButtonElement>('[aria-label="Refresh balances"]')!.click()
  await flush()
  heldTransferButton(root, id).click()
  await flush()
  setTransferInput(root, '#transfer-recipient', bob)
  setTransferInput(root, '#transfer-amount', '3')
  sign(root)
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenCalledWith(expect.any(String), { type: 'transfer', to: bob, asset: id, amount: '3' }, expect.anything())
})

it.each(['cancel', 'account', 'chain', 'backend', 'unmount'])('invalidates pending signing after %s', async change => {
  mocks.fetchAddress.mockImplementation(async ({ address }) => account(address, { [FB_ASSET_ID]: { balance: '10000000' } }))
  let finish!: (result: { txId: string }) => void
  mocks.sendWalletTransaction.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const root = mount()
  await flush()
  heldTransferButton(root, FB_ASSET_ID).click()
  await flush()
  setTransferInput(root, '#transfer-recipient', bob)
  setTransferInput(root, '#transfer-amount', '.01')
  sign(root)
  await flush()
  const signal = mocks.sendWalletTransaction.mock.calls[0]![2].signal
  if (change === 'account') Object.assign(local20Wallet, { address: bob })
  if (change === 'chain') Object.assign(local20Wallet, { chainId: '0x1' })
  if (change === 'backend') explorerStore.current = 'https://another.example'
  if (change === 'cancel') root.querySelector<HTMLButtonElement>('dialog button[type="button"]')!.click()
  if (change === 'unmount') { app?.unmount(); app = undefined }
  expect(signal.aborted).toBe(true)
  finish({ txId: '0x' + 'f'.repeat(64) })
  await flush()
  expect(root.querySelector('dialog')).toBeNull()
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(change === 'account' ? 2 : 1)
})

it('keeps signing disabled after dispatch when the submission response is lost', async () => {
  mocks.fetchAddress.mockResolvedValue(account(alice, { [FB_ASSET_ID]: { balance: '100000000' } }))
  let reject!: (error: Error) => void
  mocks.sendWalletTransaction.mockImplementation((_node, _intent, options) => {
    options.onSubmitting()
    return new Promise((_resolve, fail) => { reject = fail })
  })
  const root = mount()
  await flush()
  heldTransferButton(root, FB_ASSET_ID).click()
  await flush()
  setTransferInput(root, '#transfer-recipient', bob)
  setTransferInput(root, '#transfer-amount', '.25')
  sign(root)
  await flush()
  expect(root.querySelector<HTMLButtonElement>('dialog button[type="button"]')?.disabled).toBe(true)
  reject(new Error('Connection closed'))
  await flush()
  expect(root.querySelector('dialog [role="alert"]')?.textContent).toContain('could not be confirmed')
  expect(root.querySelector('dialog')?.textContent).toContain('Connection closed')
  expect(root.querySelector('dialog a[href="#activity"]')).not.toBeNull()
  expect(root.querySelector('dialog button[type="submit"]')).toBeNull()
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)
})

it('batches metadata for a full 100-asset response and opens row actions without further requests', async () => {
  const assets = Array.from({ length: 100 }, (_, index) => '0x' + 'a'.repeat(60) + index.toString(16).padStart(4, '0'))
  mocks.fetchAddress.mockResolvedValue(account(alice, Object.fromEntries(assets.map(id => [id, { balance: '5000' }]))))
  const root = mount()
  await flush()
  expect(mocks.fetchTokens).toHaveBeenCalledExactlyOnceWith('127.0.0.1:22600', { addresses: assets }, expect.any(AbortSignal))
  expect(root.querySelectorAll('button[aria-haspopup="dialog"]')).toHaveLength(101)                                  
  for (const id of [assets[0]!, assets[99]!]) {
    heldTransferButton(root, id).click()
    await flush()
    root.querySelector<HTMLButtonElement>('dialog button[type="button"]')!.click()
    await flush()
  }
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)
  expect(mocks.fetchTokens).toHaveBeenCalledTimes(1)
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
})

it('ignores stale account responses and never submits the connected address to a remote backend', async () => {
  let resolveOld!: (response: AddressResponse) => void
  mocks.fetchAddress.mockReturnValueOnce(new Promise(resolve => { resolveOld = resolve }))
  mocks.fetchAddress.mockResolvedValueOnce(account(bob, { [FB_ASSET_ID]: { balance: '200000000' } }))
  const root = mount()
  Object.assign(local20Wallet, { address: bob, walletId: 'okx' })
  await flush()
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(2)
  expect(mocks.fetchAddress.mock.calls[0]?.[1].aborted).toBe(true)
  resolveOld(account(alice, { [FB_ASSET_ID]: { balance: '9900000000' } }))
  await flush()
  expect(root.querySelector('[role="table"]')?.textContent).not.toContain('99')
  expect(root.textContent).toContain(bob)
  explorerStore.current = 'https://remote.example'
  await flush()
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(2)
  expect(root.querySelector('[role="table"]')).toBeNull()
  expect(root.textContent).toContain('Select a local20 node')
})

it('spins the refresh icon until the balance request settles, including on error', async () => {
  let rejectRefresh!: (error: Error) => void
  mocks.fetchAddress.mockResolvedValueOnce(account(alice, { [FB_ASSET_ID]: { balance: '1' } }))
  mocks.fetchAddress.mockReturnValueOnce(new Promise((_resolve, reject) => { rejectRefresh = reject }))
  const root = mount()
  await flush()
  const button = root.querySelector<HTMLButtonElement>('button[aria-label="Refresh balances"]')
  expect(button?.textContent?.trim()).toBe('')
  expect(button?.getAttribute('aria-busy')).toBe('false')
  button?.click()
  await flush()
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(2)
  expect(button?.disabled).toBe(true)
  expect(button?.getAttribute('aria-busy')).toBe('true')
  expect(button?.querySelector('.asset-refresh-icon.is-spinning')).not.toBeNull()
  rejectRefresh(new Error('offline'))
  await flush()
  expect(button?.disabled).toBe(false)
  expect(button?.getAttribute('aria-busy')).toBe('false')
  expect(button?.querySelector('.asset-refresh-icon.is-spinning')).toBeNull()
  expect(root.textContent).toContain('Could not load balances')
})

it('imports held and unheld registry assets in one action and can stop the OKX queue', async () => {
  const eth = {
    assetId: '0x0000000000000000000000000000000000000000000000000000000000000002',
    address: '0x3333333333333333333333333333333333333333',
    name: 'FrostBit ETH', symbol: 'FETH', decimals: 18, sourceChain: 'eth',
  }
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ chainId: 50120, assets: [btc, eth] }) }))
  Object.assign(local20Wallet, { walletId: 'okx' })
  mocks.fetchAddress.mockResolvedValue(account(alice, { [FB_ASSET_ID]: { balance: '1' }, [btc.assetId]: { balance: '1' } }))
  let finish!: (value: { total: number; completed: number; accepted: number; failed: number; stopped: boolean }) => void
  mocks.importLocal20Assets.mockReturnValue(new Promise(resolve => { finish = resolve }))
  const root = mount()
  await flush()
  const trigger = root.querySelector<HTMLButtonElement>('button[aria-label="Import all assets"]')
  expect(trigger?.title).toBe('Import all assets in OKX')
  expect(mocks.importLocal20Assets).not.toHaveBeenCalled()
  trigger?.click()
  await flush()
  expect(mocks.importLocal20Assets).toHaveBeenCalledExactlyOnceWith('okx', [
    expect.objectContaining({ address: eth.address, decimals: 18 }),
    expect.objectContaining({ address: btc.address, decimals: 8 }),
  ], expect.objectContaining({ signal: expect.any(AbortSignal) }))
  const { signal } = mocks.importLocal20Assets.mock.calls[0]![2]
  root.querySelector<HTMLButtonElement>('button[aria-label="Stop batch import"]')?.click()
  expect(signal.aborted).toBe(true)
  finish({ total: 2, completed: 1, accepted: 1, failed: 0, stopped: true })
  await flush()
  expect(root.textContent).toContain('Batch import stopped.')
  expect(root.textContent).toContain('Wallet accepted 1, did not confirm 0, and was not asked about 1.')
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)
})

it('keeps real BTC balances visible after a metadata failure and hides them after a network change', async () => {
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('metadata offline')))
  mocks.fetchAddress.mockResolvedValue(account(alice, { [btc.assetId]: { balance: '12345678' } }))
  const root = mount()
  await flush()
  expect(root.querySelector('[role="table"]')?.textContent).toContain('0.12345678')
  expect(root.querySelector('a[aria-label="Deposit BTC"]')?.getAttribute('href')).toBe(`#bridge/recharge/${btc.assetId}`)
  expect(root.textContent).toContain('Token import information is unavailable')
  Object.assign(local20Wallet, { chainId: '0x1' })
  await flush()
  expect(root.querySelector('[role="table"]')).toBeNull()
  expect(root.textContent).toContain('Switch your wallet to FrostBit Local20')
  expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)
})
