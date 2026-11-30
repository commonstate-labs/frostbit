// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { ZeroAddress } from 'ethers'
import en from './locales/en'
import zh from './locales/zh'
import type { FBExchangeAssetConfig, FBExchangeChainConfig, FBExchangeConfig } from './types'
import {
  buildBTCExchangeOrder,
  buildEVMNativeExchangeTx,
  buildTRONExchangeIntent,
  encodeFBExchangeMemo,
  estimateFBRawFromExternal,
  FB_EXCHANGE_MIN_RAW,
  formatScaledDecimal,
  matchFBExchangeAsset,
  parseDecimalToScaled,
  parseTargetFBRaw,
  quoteRequiredExternalAmount,
} from './fbExchange'
import { sendEVMExchangeTransfer, sendTRONExchangeTransfer, type ExternalWalletConnection } from './externalWallet'
import { claimTronBase58 } from './withdrawClaim'
import FbExchangeOrderBox from './components/FbExchangeOrderBox.vue'

const mocks = vi.hoisted(() => ({
  fetchConfig: vi.fn(),
  connect: vi.fn(),
  sendEVM: vi.fn(),
  sendTRON: vi.fn(),
}))

vi.mock('./api', async importOriginal => {
  const original = await importOriginal<typeof import('./api')>()
  return { ...original, fetchFBExchangeConfig: mocks.fetchConfig }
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
    mocks.connect.mockReset()
    mocks.sendEVM.mockReset()
    mocks.sendTRON.mockReset()
  })

  afterEach(() => {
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
})
