// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { ZeroAddress } from 'ethers'
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import en from './locales/en'
import zh from './locales/zh'
import type { AddressResponse, FBExchangeAssetConfig, FBExchangeChainConfig, FBExchangeConfig } from './types'
import {
  buildBTCExchangeOrder,
  buildEVMNativeExchangeTx,
  buildTRONExchangeIntent,
  classifyAvailableFB,
  encodeFBExchangeMemo,
  estimateFBRawFromExternal,
  FB_EXCHANGE_MIN_RAW,
  formatScaledDecimal,
  matchFBExchangeAsset,
  parseDecimalToScaled,
  parsePendingFBExchange,
  parseTargetFBRaw,
  quoteRequiredExternalAmount,
  resolveSameChainFBPlan,
} from './fbExchange'
import { sendEVMExchangeTransfer, sendTRONExchangeTransfer, type ExternalWalletConnection } from './externalWallet'
import { claimTronBase58 } from './withdrawClaim'
import FbExchangeOrderBox from './components/FbExchangeOrderBox.vue'

const mocks = vi.hoisted(() => ({
  fetchConfig: vi.fn(),
  fetchAddress: vi.fn(),
  connect: vi.fn(),
  sendEVM: vi.fn(),
  sendTRON: vi.fn(),
}))

vi.mock('./api', async importOriginal => {
  const original = await importOriginal<typeof import('./api')>()
  return { ...original, fetchFBExchangeConfig: mocks.fetchConfig, fetchAddress: mocks.fetchAddress }
})

vi.mock('./explorerStore', () => ({ baseHttp: () => 'http://test' }))

vi.mock('./externalWalletGateway', async importOriginal => {
  const original = await importOriginal<typeof import('./externalWalletGateway')>()
  return {
    ...original,
    externalWalletGateway: {
      ...original.externalWalletGateway,
      wallets: { ...original.externalWalletGateway.wallets, connect: mocks.connect },
      exchange: { sendEVM: mocks.sendEVM, sendTRON: mocks.sendTRON },
    },
  }
})

const RECEIVER = '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf'
const EVM_RECEIVE = '0x1111111111111111111111111111111111111111'
const USDT_ETH_CONTRACT = '0xdac17f958d2ee523a2206206994597c13d831ec7'
const TRON_RECEIVE_HEX = '0x2222222222222222222222222222222222222222'
const TRON_RECEIVE_B58 = claimTronBase58(TRON_RECEIVE_HEX)
const TRON_USDT_B58 = claimTronBase58('0x3333333333333333333333333333333333333333')
const TRON_ACCOUNT_B58 = claimTronBase58('0x4444444444444444444444444444444444444444')

const NATIVE_ASSETS: FBExchangeAssetConfig[] = [
  { chain: 'btc', symbol: 'BTC', asset_id: 'br_btc', decimals: 8, price_usd: '60500' },
  { chain: 'eth', symbol: 'ETH', asset_id: 'br_eth', decimals: 18, price_usd: '1685' },
  { chain: 'bnb', symbol: 'BNB', asset_id: 'br_bnb', decimals: 18, price_usd: '550' },
  { chain: 'base', symbol: 'ETH', asset_id: 'br_base_eth', decimals: 18, price_usd: '1685' },
  { chain: 'arb', symbol: 'ETH', asset_id: 'br_arb_eth', decimals: 18, price_usd: '1685' },
  { chain: 'trx', symbol: 'TRX', asset_id: 'br_trx', decimals: 6, price_usd: '0.30' },
]

                                                                                    
const SAMPLE_CONFIG: FBExchangeConfig = {
  enabled: true,
  version: 1,
  chain_id: '51025',
  min_fb: '100000000',
  memo_prefix: 'FB:',
  fb_asset_id: 'FB',
  fb_decimals: 8,
  chains: {
    btc: { receive_address: 'bc1qfbexchangereceiveaddress000000000000000', network: 'mainnet' },
    eth: { receive_address: EVM_RECEIVE, evm_chain_id: '1' },
    trx: { receive_address: TRON_RECEIVE_B58, tron_network: 'mainnet' },
  },
  assets: [NATIVE_ASSETS[0]!, NATIVE_ASSETS[1]!, NATIVE_ASSETS[5]!],
}

describe('fbExchange pure BigInt math & memo encoding', () => {
  it('matches ceiling quote against backend floor across all 6 fixed-price native coins for 1 FB and 1000000 FB', () => {
    for (const targetFB of ['1', '12.34567891', '1000000']) {
      const targetRaw = parseTargetFBRaw(targetFB, FB_EXCHANGE_MIN_RAW)
      for (const asset of NATIVE_ASSETS) {
        const requiredRaw = quoteRequiredExternalAmount(targetRaw, asset)
        expect(requiredRaw).toBeGreaterThan(0n)
        expect(estimateFBRawFromExternal(requiredRaw, asset)).toBeGreaterThanOrEqual(targetRaw)
        expect(estimateFBRawFromExternal(requiredRaw - 1n, asset)).toBeLessThan(targetRaw)
      }
    }

                                             
    expect(quoteRequiredExternalAmount(100_000_000n, NATIVE_ASSETS[0]!)).toBe(1653n)                
    expect(quoteRequiredExternalAmount(100_000_000n, NATIVE_ASSETS[1]!)).toBe(593_471_810_089_021n)               
    expect(quoteRequiredExternalAmount(100_000_000n, NATIVE_ASSETS[2]!)).toBe(1_818_181_818_181_819n)              
    expect(quoteRequiredExternalAmount(100_000_000n, NATIVE_ASSETS[5]!)).toBe(3_333_334n)               
    expect(matchFBExchangeAsset(NATIVE_ASSETS, 'ETH')?.chain).toBe('eth')
    expect(matchFBExchangeAsset(SAMPLE_CONFIG.assets!, 'ARB')).toBeUndefined()
  })

  it('rejects below-minimum FB, non-positive numbers, scientific notation, and excessive decimals', () => {
    expect(() => parseTargetFBRaw('0.99999999', FB_EXCHANGE_MIN_RAW)).toThrow()
    expect(() => parseTargetFBRaw('0', FB_EXCHANGE_MIN_RAW)).toThrow()
    expect(() => parseTargetFBRaw('-5', FB_EXCHANGE_MIN_RAW)).toThrow()
    expect(() => parseTargetFBRaw('1e2', FB_EXCHANGE_MIN_RAW)).toThrow()
    expect(() => parseTargetFBRaw('1.000000001', FB_EXCHANGE_MIN_RAW)).toThrow()
    expect(() => parseDecimalToScaled('+1', 8)).toThrow()
    expect(() => parseDecimalToScaled('', 8)).toThrow()
    expect(() => parseDecimalToScaled('0.00000000', 8)).toThrow()
    expect(parseTargetFBRaw('1000000', FB_EXCHANGE_MIN_RAW)).toBe(100_000_000_000_000n)
    expect(formatScaledDecimal(1653n, 8)).toBe('0.00001653')
    expect(formatScaledDecimal(3_333_334n, 6)).toBe('3.333334')
  })

  it('encodes canonical 45-byte ASCII memo and rejects invalid or zero addresses', () => {
    const memo = encodeFBExchangeMemo(RECEIVER)
    expect(memo.memoText).toBe(`FB:${RECEIVER}`)
    expect(memo.memoText.length).toBe(45)
    expect(memo.memoRawHex).toHaveLength(90)
    expect(memo.memoHex).toBe(`0x${memo.memoRawHex}`)
    expect(memo.memoHex).toHaveLength(92)
    expect(memo.memoRawHex.startsWith('46423a3078')).toBe(true)

    expect(() => encodeFBExchangeMemo(ZeroAddress)).toThrow()
    expect(() => encodeFBExchangeMemo('0x7E5F4552091A69125d5DfCb7b8C2659029395Bdf')).toThrow()
    expect(() => encodeFBExchangeMemo('0x1234')).toThrow()
    expect(() => encodeFBExchangeMemo(` ${RECEIVER}`)).toThrow()
    expect(() => encodeFBExchangeMemo(RECEIVER, 'LONG:')).toThrow()
  })

  it('builds exact 45B EVM native tx, BTC OP_RETURN 6a2d<90hex> order, and TRON native intent', () => {
    const memo = encodeFBExchangeMemo(RECEIVER)
    const chainCfg: FBExchangeChainConfig = { receive_address: EVM_RECEIVE, evm_chain_id: '1' }

    const nativeTx = buildEVMNativeExchangeTx(chainCfg, 593_471_810_089_021n, memo.memoHex)
    expect(nativeTx).toEqual({
      chainID: '1',
      to: EVM_RECEIVE,
      value: '593471810089021',
      data: memo.memoHex,
    })
    expect((nativeTx.data.length - 2) / 2).toBe(45)

    const btcOrder = buildBTCExchangeOrder(SAMPLE_CONFIG.chains!.btc!, NATIVE_ASSETS[0]!, 1653n, RECEIVER)
    expect(btcOrder.receiveAddress).toBe(SAMPLE_CONFIG.chains!.btc!.receive_address)
    expect(btcOrder.amountDisplay).toBe('0.00001653')
    expect(btcOrder.memoText).toBe(memo.memoText)
    expect(btcOrder.opReturnScriptHex).toBe(`6a2d${memo.memoRawHex}`)
    expect(btcOrder.opReturnScriptHex).toHaveLength(94)

    const trxIntent = buildTRONExchangeIntent(SAMPLE_CONFIG.chains!.trx!, NATIVE_ASSETS[5]!, 3_333_334n, memo.memoText)
    expect(trxIntent).toEqual({
      chain: 'trx',
      chainID: '728126428',
      network: 'mainnet',
      to: TRON_RECEIVE_B58,
      amountRaw: '3333334',
      amountDisplay: '3.333334',
      symbol: 'TRX',
      memoText: memo.memoText,
    })
  })
})

describe('externalWallet native-only FB exchange transfers', () => {
  it('allows only 45B EVM native transfers with value > 0 and rejects 113B calldata or value === 0', async () => {
    const memo = encodeFBExchangeMemo(RECEIVER)
    const txHash = `0x${'ab'.repeat(32)}`
    const payer = `0x${'55'.repeat(20)}`
    let chain = '0x5'
    const request = vi.fn(async ({ method, params }) => {
      if (method === 'eth_chainId') return chain
      if (method === 'wallet_switchEthereumChain') { chain = params[0].chainId; return null }
      if (method === 'eth_requestAccounts') return [payer]
      if (method === 'eth_sendTransaction') return txHash
      throw new Error(`Unexpected ${method}`)
    })
    const conn: ExternalWalletConnection = { kind: 'evm', provider: { request }, account: payer, legacy: false }

    const nativeHash = await sendEVMExchangeTransfer(conn, { chainID: '1', to: EVM_RECEIVE, valueRaw: 1000n, dataHex: memo.memoHex })
    expect(nativeHash).toBe(txHash)
    expect(request).toHaveBeenCalledWith({
      method: 'eth_sendTransaction',
      params: [{ from: payer, to: EVM_RECEIVE, value: '0x3e8', data: memo.memoHex, chainId: '0x1' }],
    })

    const fakeERC20Calldata = `0xa9059cbb${'00'.repeat(64)}${memo.memoRawHex}`
    expect((fakeERC20Calldata.length - 2) / 2).toBe(113)
    await expect(sendEVMExchangeTransfer(conn, { chainID: '1', to: USDT_ETH_CONTRACT, valueRaw: 0n, dataHex: fakeERC20Calldata })).rejects.toThrow()
    await expect(sendEVMExchangeTransfer(conn, { chainID: '1', to: EVM_RECEIVE, valueRaw: 1000n, dataHex: fakeERC20Calldata })).rejects.toThrow()
    await expect(sendEVMExchangeTransfer(conn, { chainID: '1', to: EVM_RECEIVE, valueRaw: 0n, dataHex: memo.memoHex })).rejects.toThrow()
    await expect(sendEVMExchangeTransfer(conn, { chainID: '1', to: EVM_RECEIVE, valueRaw: 1000n, dataHex: '0x1234' })).rejects.toThrow()
  })

  it('sends TRON native TRX via sendTrx + addUpdateData without calling triggerSmartContract', async () => {
    const memo = encodeFBExchangeMemo(RECEIVER)
    const txID = 'cd'.repeat(32)
    const sendTrx = vi.fn(async () => ({ txID: '00'.repeat(32), raw_data_hex: 'aa' }))
    const triggerSmartContract = vi.fn()
    const addUpdateData = vi.fn(async (tx, data, encoding) => {
      expect(data).toBe(memo.memoText)
      expect(encoding).toBe('utf8')
      return { ...tx, txID, raw_data_hex: `${tx.raw_data_hex}cc` }
    })
    const sign = vi.fn(async tx => ({ ...tx, signature: ['sig'] }))
    const sendRawTransaction = vi.fn(async () => ({ result: true, txid: txID }))
    const tronWeb = {
      defaultAddress: { base58: TRON_ACCOUNT_B58 },
      transactionBuilder: { sendTrx, triggerSmartContract, addUpdateData },
      trx: { sign, sendRawTransaction },
    }
    const provider = {
      request: vi.fn(async ({ method }) => method === 'tron_requestAccounts' ? { code: 200 } : null),
      tronWeb,
    }
    const conn: ExternalWalletConnection = { kind: 'tron', provider, account: TRON_ACCOUNT_B58, legacy: true, walletID: 'okx' }

    const nativeID = await sendTRONExchangeTransfer(conn, { to: TRON_RECEIVE_B58, amountRaw: 3_333_334n, memoText: memo.memoText })
    expect(nativeID).toBe(txID)
    expect(sendTrx).toHaveBeenCalledWith(TRON_RECEIVE_B58, 3_333_334, TRON_ACCOUNT_B58)
    expect(addUpdateData).toHaveBeenCalledTimes(1)
    expect(triggerSmartContract).not.toHaveBeenCalled()
  })
})

describe('FbExchangeOrderBox.vue interactions', () => {
  let app: App<Element> | undefined
  let root: HTMLElement | undefined

  async function flush() {
    for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() }
  }

  function mountBox(props: { chain: string; contract: string; receiver: string }, locale: 'en' | 'zh' = 'zh') {
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(FbExchangeOrderBox, props) })
    app.use(createI18n({ legacy: false, locale, messages: { en, zh } }))
    app.mount(root)
    return root
  }

  beforeEach(() => {
    mocks.fetchConfig.mockReset()
    mocks.fetchAddress.mockReset()
    mocks.fetchAddress.mockResolvedValue({ account: { address: RECEIVER, exists: true, nonce: 0, is_miner: false, balances: { [FB_ASSET_ID]: { balance: '100000000' } } } })
    mocks.connect.mockReset()
    mocks.sendEVM.mockReset()
    mocks.sendTRON.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
    app?.unmount()
    root?.remove()
    app = undefined
    root = undefined
  })

  it('does not render anything when disabled', async () => {
    mocks.fetchConfig.mockResolvedValue({ enabled: false })
    const el = mountBox({ chain: 'ETH', contract: '', receiver: RECEIVER })
    await flush()
    expect(el.querySelector('[data-testid="fb-exchange-box"]')).toBeNull()
    expect(el.textContent?.trim()).toBe('')
  })

  it('auto-selects ETH native coin when depositing ETH.USDT, shows gentle native hint without ERC20 warn, and sends native 45B tx', async () => {
    mocks.fetchConfig.mockResolvedValue(SAMPLE_CONFIG)
    const el = mountBox({ chain: 'ETH', contract: USDT_ETH_CONTRACT, receiver: RECEIVER })
    await flush()

    const toggle = el.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    toggle.checked = true
    toggle.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    const select = el.querySelector<HTMLSelectElement>('[data-testid="fb-exchange-asset"]')!
    expect(select.value).toBe('eth')
    expect(select.selectedOptions[0]?.textContent?.trim()).toBe('ETH · ETH')
    expect(el.querySelector('[data-testid="fb-exchange-native-hint"]')).not.toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-fallback"]')).toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-erc20-warn"]')).toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-required"]')?.textContent).toBe('0.000593471810089021 ETH')

                                          
    const amountInput = el.querySelector<HTMLInputElement>('[data-testid="fb-exchange-amount"]')!
    amountInput.value = '1000000'
    amountInput.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(el.querySelector('[data-testid="fb-exchange-required"]')?.textContent).toBe('593.471810089020771514 ETH')
    expect(el.querySelector('[data-testid="fb-exchange-estimated"]')?.textContent).toBe('1000000 FB')

                                     
    amountInput.value = '0.5'
    amountInput.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(el.querySelector('[data-testid="fb-exchange-quote"]')).toBeNull()
    expect(el.querySelector<HTMLButtonElement>('[data-testid="fb-exchange-pay-btn"]')?.disabled).toBe(true)

                                                                
    amountInput.value = '1'
    amountInput.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    const txHash = `0x${'ef'.repeat(32)}`
    mocks.connect.mockResolvedValue({ kind: 'evm', account: `0x${'66'.repeat(20)}`, provider: {}, legacy: false })
    mocks.sendEVM.mockResolvedValue(txHash)
    el.querySelector<HTMLButtonElement>('[data-testid="fb-exchange-pay-btn"]')!.click()
    await flush()

    expect(mocks.sendEVM).toHaveBeenCalledTimes(1)
    expect(mocks.sendEVM.mock.calls[0]![1]).toMatchObject({
      chainID: '1',
      to: EVM_RECEIVE,
      valueRaw: '593471810089021',
    })
    expect((mocks.sendEVM.mock.calls[0]![1].dataHex.length - 2) / 2).toBe(45)
    expect(el.querySelector('[data-testid="fb-exchange-success"]')?.textContent).toContain(txHash)
  })

  it('auto-selects TRX native coin when depositing TRX.USDT, shows native hint, and sends native TRX tx', async () => {
    mocks.fetchConfig.mockResolvedValue(SAMPLE_CONFIG)
    const el = mountBox({ chain: 'TRX', contract: TRON_USDT_B58, receiver: RECEIVER }, 'en')
    await flush()

    const toggle = el.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    toggle.checked = true
    toggle.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    const select = el.querySelector<HTMLSelectElement>('[data-testid="fb-exchange-asset"]')!
    expect(select.value).toBe('trx')
    expect(select.selectedOptions[0]?.textContent?.trim()).toBe('TRX · TRX')
    expect(el.querySelector('[data-testid="fb-exchange-native-hint"]')).not.toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-erc20-warn"]')).toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-required"]')?.textContent).toBe('3.333334 TRX')

    const txID = 'aa'.repeat(32)
    mocks.connect.mockResolvedValue({ kind: 'tron', account: TRON_ACCOUNT_B58, provider: {}, legacy: true })
    mocks.sendTRON.mockResolvedValue(txID)
    el.querySelector<HTMLButtonElement>('[data-testid="fb-exchange-pay-btn"]')!.click()
    await flush()

    expect(mocks.sendTRON).toHaveBeenCalledTimes(1)
    expect(mocks.sendTRON.mock.calls[0]![1]).toEqual({
      to: TRON_RECEIVE_B58,
      amountRaw: '3333334',
      memoText: `FB:${RECEIVER}`,
      chainID: '728126428',
    })
    expect(el.querySelector('[data-testid="fb-exchange-success"]')?.textContent).toContain(txID)
  })

  it('shows BTC OP_RETURN guide with no hint banners, and shows fallback warning for an unconfigured chain', async () => {
    mocks.fetchConfig.mockResolvedValue(SAMPLE_CONFIG)
    const el = mountBox({ chain: 'BTC', contract: '', receiver: RECEIVER }, 'en')
    await flush()

    const toggle = el.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    toggle.checked = true
    toggle.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    const expectedMemo = encodeFBExchangeMemo(RECEIVER)
    expect(el.querySelector('[data-testid="fb-exchange-required"]')?.textContent).toBe('0.00001653 BTC')
    expect(el.querySelector('[data-testid="fb-exchange-opreturn"]')?.textContent).toBe(`6a2d${expectedMemo.memoRawHex}`)
    expect(el.querySelector('[data-testid="fb-exchange-btc-guide"]')).not.toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-native-hint"]')).toBeNull()
    expect(el.querySelector('[data-testid="fb-exchange-fallback"]')).toBeNull()

                                                                                    
    app?.unmount()
    root?.remove()
    const el2 = mountBox({ chain: 'ARB', contract: '', receiver: RECEIVER }, 'en')
    await flush()
    const toggle2 = el2.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    toggle2.checked = true
    toggle2.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    expect(el2.querySelector('[data-testid="fb-exchange-fallback"]')).not.toBeNull()
    expect(el2.querySelector('[data-testid="fb-exchange-native-hint"]')).toBeNull()
    expect(el2.querySelector<HTMLSelectElement>('[data-testid="fb-exchange-asset"]')?.value).toBe('btc')
  })

  it('classifyAvailableFB handles all fail-safe, zero, positive, and truncated balance cases', () => {
    const addr = RECEIVER
    const mk = (account: Partial<NonNullable<AddressResponse['account']>>): AddressResponse => ({
      account: { address: addr, nonce: 0, is_miner: false, ...account },
    })
    expect(classifyAvailableFB(null, addr)).toBe('unknown')
    expect(classifyAvailableFB({ error: 'boom' }, addr)).toBe('unknown')
    expect(classifyAvailableFB(mk({ address: '0x000000000000000000000000000000000000dead' }), addr)).toBe('unknown')
    expect(classifyAvailableFB(mk({ exists: false }), addr)).toBe('zero')
    expect(classifyAvailableFB(mk({ exists: true, balances: {} }), addr)).toBe('zero')
    expect(classifyAvailableFB(mk({ exists: true, balances: { [FB_ASSET_ID]: { balance: '0' } } }), addr)).toBe('zero')
    expect(classifyAvailableFB(mk({ exists: true, balances: { [FB_ASSET_ID]: { balance: '' } } }), addr)).toBe('zero')
    expect(classifyAvailableFB(mk({ exists: true, balances: { [FB_ASSET_ID]: { balance: '1' } } }), addr)).toBe('positive')
    expect(classifyAvailableFB(mk({ exists: true, balances: { [FB_ASSET_ID]: { balance: '1' } } }), addr, 'FB')).toBe('positive')
    expect(classifyAvailableFB(mk({ exists: true, balances: { [FB_ASSET_ID]: { balance: 'not-a-num' } } }), addr)).toBe('unknown')
    expect(classifyAvailableFB(mk({ exists: true, balances_complete: false, balances: {} }), addr)).toBe('unknown')
    expect(classifyAvailableFB(mk({ exists: true, balances_complete: false, balances: {}, rent_status: { available_fb: '0' } as any }), addr)).toBe('zero')
    expect(classifyAvailableFB(mk({ exists: true, balances_complete: false, balances: {}, rent_status: { available_fb: '50' } as any }), addr)).toBe('positive')
  })

  it('auto-checks 1 FB when receiver has 0 available FB, respects manual uncheck and fails safe on errors', async () => {
    vi.useFakeTimers()
    const RECEIVER_B = '0x2222222222222222222222222222222222222222'
    const RECEIVER_C = '0x3333333333333333333333333333333333333333'
    const cfg: FBExchangeConfig = { ...SAMPLE_CONFIG, fb_asset_id: FB_ASSET_ID }
    mocks.fetchConfig.mockResolvedValue(cfg)
    mocks.fetchAddress.mockImplementation(async ({ address }: { address: string }) => {
      if (address === RECEIVER) return { account: { address, exists: false, nonce: 0, is_miner: false } }
      if (address === RECEIVER_B) return { account: { address, exists: true, nonce: 1, is_miner: false, balances: { [FB_ASSET_ID]: { balance: '0' } } } }
      return { account: { address, exists: true, nonce: 2, is_miner: false, balances: { [FB_ASSET_ID]: { balance: '100000000' } } } }
    })

    const state = reactive({ chain: 'ETH', contract: USDT_ETH_CONTRACT, receiver: RECEIVER, node: 'node-1' })
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(FbExchangeOrderBox, state) })
    app.use(createI18n({ legacy: false, locale: 'zh', messages: { en, zh } }))
    app.mount(root)
    await flush()

                                                                        
    await vi.advanceTimersByTimeAsync(200)
    await flush()
    expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)
    expect(mocks.fetchAddress.mock.calls[0]![0]).toEqual({ node: 'node-1', address: RECEIVER })
    const toggle = root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    expect(toggle.checked).toBe(true)
    expect(root.querySelector('[data-testid="fb-exchange-auto-checked-hint"]')).not.toBeNull()

                                                                  
    state.chain = 'TRX'
    state.contract = TRON_USDT_B58
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)

                                                                                       
    toggle.checked = false
    toggle.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    expect(toggle.checked).toBe(false)
    expect(root.querySelector('[data-testid="fb-exchange-auto-checked-hint"]')).toBeNull()

    state.node = 'node-2'
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(toggle.checked).toBe(false)
    expect(mocks.fetchAddress).toHaveBeenCalledTimes(1)

    state.receiver = ''
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    state.receiver = RECEIVER
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(toggle.checked).toBe(false)

                                                                    
    state.receiver = RECEIVER_B
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(mocks.fetchAddress).toHaveBeenCalledTimes(2)
    expect(toggle.checked).toBe(true)
    expect(root.querySelector('[data-testid="fb-exchange-auto-checked-hint"]')).not.toBeNull()

                                                                        
    state.receiver = RECEIVER_C
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(toggle.checked).toBe(false)

                                                                                                              
    state.receiver = RECEIVER_B
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(toggle.checked).toBe(true)
    const input = root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-receiver"]')!
    input.value = RECEIVER_C
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(toggle.checked).toBe(true)
    expect(root.querySelector('[data-testid="fb-exchange-auto-checked-hint"]')).toBeNull()
  })

  it('ignores stale/out-of-order responses, late responses after manual toggle, disabled config, and fetch errors', async () => {
    vi.useFakeTimers()
    const RECEIVER_B = '0x4444444444444444444444444444444444444444'

                                                 
    mocks.fetchConfig.mockResolvedValue({ enabled: false })
    mountBox({ chain: 'ETH', contract: '', receiver: RECEIVER })
    await vi.advanceTimersByTimeAsync(300)
    await flush()
    expect(mocks.fetchAddress).not.toHaveBeenCalled()
    app?.unmount(); root?.remove()

                                               
    mocks.fetchConfig.mockResolvedValue({ ...SAMPLE_CONFIG, fb_asset_id: FB_ASSET_ID })
    mocks.fetchAddress.mockRejectedValueOnce(new Error('network down'))
    const elErr = mountBox({ chain: 'ETH', contract: '', receiver: RECEIVER })
    await vi.advanceTimersByTimeAsync(250)
    await flush()
    expect(elErr.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!.checked).toBe(false)
    app?.unmount(); root?.remove()

                                                                                                         
    let resolveSlow!: (v: AddressResponse) => void
    mocks.fetchAddress.mockReset()
    mocks.fetchAddress.mockImplementationOnce(() => new Promise<AddressResponse>(r => { resolveSlow = r }))
    mocks.fetchAddress.mockResolvedValueOnce({ account: { address: RECEIVER_B, exists: true, nonce: 1, is_miner: false, balances: { [FB_ASSET_ID]: { balance: '500' } } } })
    const state = reactive({ chain: 'ETH', contract: '', receiver: RECEIVER })
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(FbExchangeOrderBox, state) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en, zh } }))
    app.mount(root)
    await vi.advanceTimersByTimeAsync(200)
    await flush()
    state.receiver = RECEIVER_B
    await vi.advanceTimersByTimeAsync(200)
    await flush()
    resolveSlow({ account: { address: RECEIVER, exists: false, nonce: 0, is_miner: false } })
    await flush()
    expect(root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!.checked).toBe(false)

                                                                                                      
    let resolveLate!: (v: AddressResponse) => void
    mocks.fetchAddress.mockImplementationOnce(() => new Promise<AddressResponse>(r => { resolveLate = r }))
    state.receiver = RECEIVER
    await vi.advanceTimersByTimeAsync(200)
    await flush()
    const toggle = root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!
    toggle.checked = false
    toggle.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    resolveLate({ account: { address: RECEIVER, exists: false, nonce: 0, is_miner: false } })
    await flush()
    expect(toggle.checked).toBe(false)
  })
})

describe('resolveSameChainFBPlan & parsePendingFBExchange', () => {
  const ethAsset: FBExchangeAssetConfig = { chain: 'eth', symbol: 'ETH', asset_id: '0x2', decimals: 18, price_usd: '2000' }
  const cfg: FBExchangeConfig = {
    version: 1,
    chain_id: '50120',
    enabled: true,
    fb_asset_id: FB_ASSET_ID,
    fb_decimals: 8,
    min_fb: '100000000',
    memo_prefix: 'FB:',
    chains: { eth: { receive_address: `0x${'33'.repeat(20)}`, evm_chain_id: '1' } },
    assets: [ethAsset],
  }

  it('splits native deposit strictly when input > fbCost and rejects <= fbCost, missing chain, or invalid pending records', () => {
                                                           
    const ok = resolveSameChainFBPlan(cfg, 'ETH', '', RECEIVER, '0.001', 18)!
    expect(ok.enough).toBe(true)
    expect(ok.fbCostRaw).toBe(500_000_000_000_000n)
    expect(ok.depositAmountRaw).toBe(500_000_000_000_000n)
    expect(ok.evmTx?.value).toBe('500000000000000')

    expect(resolveSameChainFBPlan(cfg, 'ETH', '', RECEIVER, '0.0005', 18)!.enough).toBe(false)
    expect(resolveSameChainFBPlan(cfg, 'ETH', '', RECEIVER, '0.0004', 18)!.enough).toBe(false)
    expect(resolveSameChainFBPlan(cfg, 'ETH', '', RECEIVER, '', 18)!.enough).toBe(false)
    expect(resolveSameChainFBPlan(cfg, 'ETH', `0x${'44'.repeat(20)}`, RECEIVER, '100', 6)!.depositAmountRaw).toBe(100_000_000n)
    expect(resolveSameChainFBPlan(cfg, 'ETH', `0x${'44'.repeat(20)}`, RECEIVER, '100', 6)!.isToken).toBe(true)
    expect(resolveSameChainFBPlan(cfg, 'ARB', '', RECEIVER, '1', 18)).toBeNull()
    expect(resolveSameChainFBPlan({ ...cfg, enabled: false }, 'ETH', '', RECEIVER, '1', 18)).toBeNull()
    expect(resolveSameChainFBPlan({ ...cfg, chains: { eth: { receive_address: '', evm_chain_id: '1' } } }, 'ETH', '', RECEIVER, '1', 18)).toBeNull()

    const valid = JSON.stringify({
      version: 1, chain: 'ETH', chainID: '1', receiver: RECEIVER, token: ZeroAddress,
      fbTo: `0x${'33'.repeat(20)}`, fbCostRaw: '500000000000000', minFBRaw: '100000000',
      depositAmountRaw: '500000000000000', vault: `0x${'22'.repeat(20)}`, vaultID: 7, hash: `0x${'ab'.repeat(32)}`,
    })
    expect(parsePendingFBExchange(valid, 'ETH').depositAmountRaw).toBe('500000000000000')
    expect(() => parsePendingFBExchange('{', 'ETH')).toThrow()
    expect(() => parsePendingFBExchange('x'.repeat(2049), 'ETH')).toThrow()
    expect(() => parsePendingFBExchange(valid.replace('500000000000000', '0'), 'ETH')).toThrow()
    expect(() => parsePendingFBExchange(valid.replace(`0x${'ab'.repeat(32)}`, 'bad'), 'ETH')).toThrow()
  })

  it('rejects pq1 addresses explicitly in FbExchangeOrderBox', async () => {
    mocks.fetchConfig.mockResolvedValue(SAMPLE_CONFIG)
    mocks.fetchAddress.mockResolvedValue({ address: RECEIVER, balances: {} })
    const root = document.createElement('div')
    document.body.appendChild(root)
    const app = createApp({ render: () => h(FbExchangeOrderBox, { chain: 'ETH', contract: '', receiver: '' }) })
    app.use(createI18n({ legacy: false, locale: 'zh', messages: { en, zh } }))
    app.mount(root)
    try {
      for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() }
      root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-toggle"]')!.click()
      await nextTick()
      const input = root.querySelector<HTMLInputElement>('[data-testid="fb-exchange-receiver"]')!
      input.value = 'pq1qqypqxpq9qcrsszg2pvxq6rs0zqg3yyc5z5tpwxqergd3c8g7rusq35ne53'
      input.dispatchEvent(new Event('input'))
      await nextTick()
      expect(root.querySelector('[data-testid="fb-exchange-pq-unsupported"]')?.textContent).toContain('0x')
      expect(root.querySelector<HTMLButtonElement>('[data-testid="fb-exchange-pay-btn"]')?.disabled).toBe(true)
    } finally {
      app.unmount()
      root.remove()
    }
  })
})
