// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { SigningKey, sha256, toUtf8Bytes } from 'ethers'
import AddressDetail from './components/AddressDetail.vue'
import BuybackOraclePanel from './components/BuybackOraclePanel.vue'
import FuturesPanel from './components/FuturesPanel.vue'
import SessionKeyPanel from './components/SessionKeyPanel.vue'
import TradingPanel from './components/TradingPanel.vue'
import en from './locales/en'
import { local20WalletActionTypedData, walletActionFields } from './local20WalletActions'
import {
  buildSignedSessionTx,
  clearLocalSessionKeys,
  deriveSessionId,
  findLocalSessionByAddress,
  findLocalSessionForPair,
  reconcileLocalSessionKeys,
  removeLocalSessionKey,
  saveLocalSessionKey,
  sendSessionKeyTransaction,
  SESSION_PENDING_GRACE_MS,
  sessionKeyStore,
} from './sessionKeyStore'

const localEntries = (owner: string) =>
  sessionKeyStore.entries.filter(e => e.owner.toLowerCase() === owner.toLowerCase())

const mocks = vi.hoisted(() => ({
  sendWalletTransaction: vi.fn(),
  fetchTxHistory: vi.fn(),
  fetchTokens: vi.fn(),
  fetchTx: vi.fn(),
  subscribe: vi.fn(),
  refreshSubscription: vi.fn(),
  unsubscribe: vi.fn(),
}))

vi.mock('./walletStore', () => ({
  wallet: { address: '0x1111111111111111111111111111111111111111', connected: true },
  walletAvailable: () => true,
  sendWalletTransaction: mocks.sendWalletTransaction,
}))

vi.mock('./api', async importOriginal => ({
  ...await importOriginal<typeof import('./api')>(),
  fetchTxHistory: mocks.fetchTxHistory,
  fetchTokens: mocks.fetchTokens,
  fetchTx: mocks.fetchTx,
  fetchAddress: vi.fn(async () => ({
    account: {
      address: '0x1111111111111111111111111111111111111111',
      balances: {
        '0x0000000000000000000000000000000000000000000000000000000000000001': { balance: '1000000000', order_frozen_balance: '0' },
        '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f': { balance: '10000000000000000000', order_frozen_balance: '0' },
      },
    },
  })),
  fetchKLines: vi.fn(async () => ({ buckets: {} })),
  fetchClosedFuturePositionsPage: vi.fn(async () => ({ positions: [], has_more: false, next_cursor: '' })),
  fetchMarketDepth: vi.fn(async (kind: string) => (
    kind === 'spot'
      ? {
          pairs: [{
            pair: `0x0000000000000000000000000000000000000000000000000000000000000001_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f`,
            base_token: '0x0000000000000000000000000000000000000000000000000000000000000001',
            quote_token: '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f',
            base_symbol: 'FB',
          }],
          tokens: [
            { address: '0x0000000000000000000000000000000000000000000000000000000000000001', symbol: 'FB', name: 'FrostBit', decimals: 8 },
            { address: '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f', symbol: 'ETH.DAI', name: 'DAI', decimals: 18 },
          ],
          group: 'ETH.DAI',
          assets: [],
          coverage: 'full',
          sample_minutes: 1,
        }
      : {
          pairs: [{ pair: `BTC_0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f`, base_token: 'BTC', quote_token: '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f', base_symbol: 'BTC' }],
          tokens: [],
          group: 'ETH.DAI',
          assets: [],
          coverage: 'full',
          sample_minutes: 1,
        }
  )),
  fetchMarketSearch: vi.fn(async () => ({ pairs: [], tokens: [] })),
  fetchMarketOrientation: vi.fn(async () => ({ pair: '', base_token: '', quote_token: '', tokens: [] })),
}))
vi.mock('./useWebSocket', async () => {
  const { ref } = await import('vue')
  return {
    useWebSocket: () => ({ connected: ref(true) }),
    subscribe: mocks.subscribe,
    refreshSubscription: mocks.refreshSubscription,
    unsubscribe: mocks.unsubscribe,
    createSubscriptionTimeout: () => ({ restart: vi.fn(), clear: vi.fn() }),
  }
})
vi.mock('./components/KLineChart.vue', () => ({ default: { render: () => null } }))

const ETH_DAI = '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f'
const GOLDEN_PQ = 'pq1qqypqxpq9qcrsszg2pvxq6rs0zqg3yyc5z5tpwxqergd3c8g7rusq35ne53'
const OWNER = '0x1111111111111111111111111111111111111111'
const PRIV_1 = '0x' + '0'.repeat(63) + '1'
const PUB_1 = '0x0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798'
const GOLDEN_SID = '9e3d7d06db38eb8e889ad3aa60e63de9'
const GOLDEN_SESSION_ADDR = `session:${GOLDEN_SID}`

let app: App<Element> | undefined
let root: HTMLDivElement | undefined

async function flush() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

beforeEach(() => {
  sessionStorage.clear()
  localStorage.clear()
  clearLocalSessionKeys()
  sessionKeyStore.quickTradeEnabled = true
  mocks.sendWalletTransaction.mockReset().mockResolvedValue({ txId: '0x' + 'a'.repeat(64) })
  mocks.fetchTxHistory.mockReset().mockResolvedValue({ txs: [], total_count: 0 })
  mocks.fetchTokens.mockReset().mockResolvedValue({ tokens: [] })
  mocks.fetchTx.mockReset().mockResolvedValue({ transaction: { status: 'PENDING' } })
  mocks.subscribe.mockReset()
  mocks.refreshSubscription.mockReset()
  mocks.unsubscribe.mockReset()
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  root = undefined
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('Session Key cryptography, protobuf wire format & storage isolation', () => {
  it('matches Go protocol.DeriveSessionID and pb.AnyTx.GenerateTxID golden vectors byte-for-byte', () => {
    expect(deriveSessionId(50120, OWNER, 7, PUB_1)).toBe(GOLDEN_SID)

    const signedOrder = buildSignedSessionTx({
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      chainId: 50120,
      nonce: 3,
      fee: '1000',
      payload: {
        kind: 'order',
        baseToken: FB_ASSET_ID,
        quoteToken: ETH_DAI,
        op: 'ADD',
        side: 'SELL',
        amount: '100000000',
        price: '2500000000000000000',
      },
    })
    expect(signedOrder.txId).toBe('0x8671421584d52872e4dc49c436e176f0a9ebd693853d11472be9f9f7c4a6ce95')
    expect(signedOrder.publicKeyHex).toBe(PUB_1)
    expect(signedOrder.rawBase64.length).toBeGreaterThan(80)

    const signedFuture = buildSignedSessionTx({
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      chainId: 51025,
      nonce: 9,
      fee: '1000',
      payload: {
        kind: 'future_order',
        pair: `BTC_${ETH_DAI}`,
        side: 'BUY',
        quantity: '50000000',
        price: '9000000000000',
        leverage: 10,
      },
    })
    expect(signedFuture.txId).toBe('0x5cfb23c0da44f2ba6d108b5cfe5bdb9d632c284a56a93f58a645e63cd92b1c7f')

                                                                   
    for (const payload of [
      { kind: 'future_order_cancel' as const, orderId: '0x' + 'b'.repeat(64) },
      { kind: 'future_add_margin' as const, positionId: 'pos-1', amount: '1000000000000000000' },
      { kind: 'future_remove_margin' as const, positionId: 'pos-1', amount: '500000000000000000' },
    ]) {
      const signed = buildSignedSessionTx({
        sessionAddress: GOLDEN_SESSION_ADDR,
        privateKeyHex: PRIV_1,
        chainId: 50120,
        nonce: 1,
        payload,
      })
      expect(signed.txId).toMatch(/^0x[0-9a-f]{64}$/)
                                            
      const digest = sha256(toUtf8Bytes(signed.txId))
      const k = new SigningKey(PRIV_1)
      expect(k.compressedPublicKey.toLowerCase()).toBe(signed.publicKeyHex)
      expect(digest).toMatch(/^0x[0-9a-f]{64}$/)
    }
  })

  it('stores ephemeral keys in sessionStorage only and never touches localStorage', () => {
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 10,
      expiresAtHeight: 5000,
      createdAt: Date.now(),
    })
    expect(sessionStorage.getItem('frostbit.session_keys.v1')).toContain(GOLDEN_SID)
    expect(localStorage.length).toBe(0)
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true)?.sessionId).toBe(GOLDEN_SID)
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true, 4999)?.sessionId).toBe(GOLDEN_SID)
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true, 5000)).toBeUndefined()
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true, 5001)).toBeUndefined()
    expect(findLocalSessionForPair(OWNER, `ETH_${ETH_DAI}`, true)).toBeUndefined()

    removeLocalSessionKey(GOLDEN_SID)
    expect(sessionStorage.getItem('frostbit.session_keys.v1')).toBeNull()
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true)).toBeUndefined()
  })

  it('builds EIP-712 typed data for all 4 session management actions', () => {
    const createFields = walletActionFields({
      type: 'session_create',
      sessionAlgo: 'SIGN_ALGO_ECDSA_SECP256K1_DEX',
      sessionPubKey: PUB_1,
      allowedPairs: `BTC_${ETH_DAI}`,
      maxLeverage: 10,
      expiresAtHeight: 5000,
      initialFunds: `${FB_ASSET_ID}:10000000`,
    })
    const typed = local20WalletActionTypedData({
      account: OWNER,
      action: 'session_create',
      fields: createFields,
      nonce: '1',
      valid_until_height: '200',
    })
    expect(typed.primaryType).toBe('CreateSession')
    expect(typed.message.sessionPubKey).toBe(PUB_1)
    expect(typed.message.initialFunds).toBe(`${FB_ASSET_ID}:10000000`)

    for (const [type, primaryType, extra] of [
      ['session_fund', 'FundSession', { sessionId: GOLDEN_SID, funds: `${ETH_DAI}:1000` }],
      ['session_withdraw', 'WithdrawSession', { sessionId: GOLDEN_SID, funds: '' }],
      ['session_revoke', 'RevokeSession', { sessionId: GOLDEN_SID }],
    ] as const) {
      const f = walletActionFields({ type, ...extra })
      const td = local20WalletActionTypedData({ account: OWNER, action: type, fields: f, nonce: '2', valid_until_height: '200' })
      expect(td.primaryType).toBe(primaryType)
      expect(td.message.sessionId).toBe(GOLDEN_SID)
    }
  })
})

describe('v1.1 UI Components (PQ badge, SessionKeyPanel, BuybackOraclePanel)', () => {
  it('renders PQ · ML-DSA-65 badge on AddressDetail for pq1 addresses and Session badge for session addresses', async () => {
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(AddressDetail, {
        node: 'node-1:6000',
        account: { address: GOLDEN_PQ, account_type: 'pq', exists: true, nonce: 2, is_miner: false, balances: {} },
      }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()
    expect(root.querySelector('[data-testid="pq-account-badge"]')?.textContent).toContain('PQ · ML-DSA-65')

    app.unmount()
    app = createApp({
      render: () => h(AddressDetail, {
        node: 'node-1:6000',
        account: { address: GOLDEN_SESSION_ADDR, account_type: 'session', exists: true, nonce: 1, is_miner: false, balances: {} },
      }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()
    expect(root.querySelector('[data-testid="session-account-badge"]')?.textContent).toContain('Session Sub-ledger')
  })

  it('renders SessionKeyPanel smart-collapsed with locked-margin hint, CLOSING go-to-futures CTA, duration/leverage presets, and revoke action', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/gov/params')) return Response.json({ height: 1000 })
      if (url.includes('/api/session/list')) {
        return Response.json({
          owner: OWNER,
          sessions: [
            {
              session_id: GOLDEN_SID,
              session_address: GOLDEN_SESSION_ADDR,
              owner: OWNER,
              session_algo: 'secp256k1',
              session_public_key: PUB_1,
              allowed_pairs: [`BTC_${ETH_DAI}`],
              max_leverage: 10,
              create_height: 100,
              expires_at_height: 5000,
              status: 'active',
              nonce: 2,
              balances: [{ token: FB_ASSET_ID, balance: '50000000', order_frozen: '0' }],
              open_positions: 0,
            },
            {
              session_id: 'f'.repeat(32),
              session_address: 'session:' + 'f'.repeat(32),
              owner: OWNER,
              session_algo: 'secp256k1',
              session_public_key: PUB_1,
              allowed_pairs: [`ETH_${ETH_DAI}`],
              max_leverage: 5,
              create_height: 50,
              expires_at_height: 1200,
              status: 'closing',
              nonce: 4,
              balances: [],
              open_positions: 2,
            },
          ],
        })
      }
      if (url.includes('/api/oracle/markets')) return Response.json({ markets: [{ pair: `BTC_${ETH_DAI}` }] })
      return Response.json({})
    }))

    const onOpenFutures = vi.fn()
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(SessionKeyPanel, { node: 'node-1:6000', owner: OWNER, defaultOpen: true, onOpenFutures }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

                                                                                                        
    expect(root.querySelector('.session-create-form')).toBeNull()
    expect(root.textContent).toContain('10 FB')
    expect(root.textContent).toContain('One-Click · BTC/ETH.DAI')
    expect(root.textContent).toContain('~6h left')
                                                                                                   
    expect(root.querySelector('[data-testid="session-locked-margin-hint"]')?.textContent).toContain('Idle balance 0 (margin locked in 2 open position(s))')
    expect(root.textContent).toContain('2 open perpetual position(s) remain')

                                                               
    root.querySelector<HTMLButtonElement>('[data-testid="session-go-futures-btn"]')!.click()
    await flush()
    expect(onOpenFutures).toHaveBeenCalledTimes(1)

                                                                                                                       
    root.querySelector<HTMLButtonElement>('[data-testid="session-open-create-btn"]')!.click()
    await flush()
    expect(root.querySelector('.session-create-form')).not.toBeNull()
    expect(root.querySelector('.session-create-form')?.textContent).toContain('Spot only')
    expect(root.querySelector('.session-create-form')?.textContent).toContain('3 hrs')
    expect(root.querySelector('.session-create-form')?.textContent).toContain('~2000 blocks')
    const sevenHrBtn = Array.from(root.querySelectorAll<HTMLButtonElement>('.preset-btn')).find(b => b.textContent?.includes('7 hrs'))!
    sevenHrBtn.click()
    await flush()
    expect(root.querySelector('.session-create-form')?.textContent).toContain('~5000 blocks')

                                              
    root.querySelector<HTMLButtonElement>('[data-testid="session-revoke-btn"]')!.click()
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenCalledWith('node-1:6000', { type: 'session_revoke', sessionId: GOLDEN_SID })
  })

  it('renders BuybackOraclePanel with human-readable skip reasons, no (WAD), and readable oracle/gov statuses', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/buyback/summary')) {
        return Response.json({
          pool_account: '__fb_buyback_pool__',
          pool_eth_dai_balance: '150000000000000000000',           
          fb_total_supply: '99990000000000',
          spot_ref_ema_wad: '2500000000000000000',       
          last_anchor_height: 150100,
          anchor_sample_count: 12,
          last_exec_height: 150060,
          total_dai_spent: '50000000000000000000',          
          total_fb_burned_buyback: '2000000000',         
          total_fb_burned_rent: '500000000',        
          total_dai_from_future: '180000000000000000000',
          total_dai_from_rent: '20000000000000000000',
        })
      }
      if (url.includes('/api/buyback/history')) {
        return Response.json({
          records: [
            { height: 150060, kind: 'buyback_ioc', dai_spent: '50000000000000000000', fb_burned: '2000000000', avg_exec_price_wad: '2500000000000000000' },
            { height: 150050, kind: 'rent_sweep', dai_spent: '0', fb_burned: '0', skip_reason: 'no_liquidity_within_limit' },
            { height: 150040, kind: 'buyback_ioc', dai_spent: '0', fb_burned: '0', skip_reason: 'ioc_failed:depth' },
          ],
        })
      }
      if (url.includes('/api/oracle/feeds')) {
        return Response.json({
          feeds: [
            {
              feed_id: 'CRYPTO_BTC_USDT', asset_class: 'ORACLE_ASSET_CRYPTO', price_wad: '95000000000000000000000',
              valid: true, source_count: 7, min_sources: 3, participating_weight: 28, total_active_weight: 30, updated_round: 12,
            },
            {
              feed_id: 'METAL_XAU_USD', asset_class: 'ORACLE_ASSET_METAL', price_wad: '2600000000000000000000',
              valid: false, last_issue: 'ORACLE_PROTECT_FEED_STALE', source_count: 4, min_sources: 3, participating_weight: 20, total_active_weight: 30, updated_round: 10,
            },
          ],
        })
      }
      if (url.includes('/api/oracle/markets')) {
        return Response.json({
          markets: [{
            pair: `BTC_${ETH_DAI}`, base_code: 'BTC', quote_token: ETH_DAI, status: 'ORACLE_MARKET_ACTIVE',
            session_mode: 'ORACLE_SESSION_NORMAL', protection: 'ORACLE_PROTECT_NONE', max_leverage: 20, insurance_balance: '1000000000000000000000', halted_by_gov: false, is_24x7: true,
          }],
        })
      }
      if (url.includes('/api/gov/params')) {
        return Response.json({ height: 150120, voting_window_blocks: 17280, execution_delay_blocks: 100, active: true })
      }
      if (url.includes('/api/gov/proposals')) {
        return Response.json({
          proposals: [{
            proposal_id: 7,
            proposer: GOLDEN_PQ,
            title: 'Delist NVDA market',
            status: 'locked',
            create_height: 150010,
            voting_end_height: 150090,
            execute_height: 167370,
            exec_delay_blocks: 17280,
            yes_voter_count: 8,
            no_voter_count: 1,
            total_matured_stake: '1000',
            yes_stake: '900',
            no_stake: '100',
            snapshot_voter_count: 10,
            oracle_actions: [{ kind: 8, target_pair: `NVDA_${ETH_DAI}` }],
          }],
          next_after: 0,
        })
      }
      return Response.json({})
    })
    vi.stubGlobal('fetch', fetchMock)

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(BuybackOraclePanel, { node: 'node-1:6000' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

                                                                                            
    expect(root.querySelector('details')).toBeNull()
    expect(fetchMock).toHaveBeenCalledTimes(2)

                                                                                               
    expect(root.querySelector('[data-testid="buyback-pool-dai"]')?.textContent).toContain('150.000')
    expect(root.querySelector('[data-testid="buyback-total-burned"]')?.textContent).toContain('25.000')
    expect(root.querySelector('[data-testid="buyback-dai-spent"]')?.textContent).toContain('50.000')
    expect(root.querySelector('[data-testid="buyback-fb-supply"]')?.textContent).toContain('999,900.000 FB')
    expect(root.querySelector('[data-testid="buyback-ref-ema"]')?.textContent).toContain('2.500')
    const buybackText = root.querySelector('[data-testid="buyback-pane"]')?.textContent || ''
    expect(buybackText).toContain('Auto Buyback')
    expect(buybackText).toContain('Rent Recycle')
    expect(buybackText).toContain('No sell depth within slippage cap')
    expect(buybackText).toContain('IOC order unfilled')
    expect(root.querySelector('td[title="no_liquidity_within_limit"]')).not.toBeNull()

                                                                                                               
    const tabs = root.querySelectorAll<HTMLButtonElement>('[role="tab"]')
    tabs[1]!.click()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(4)
    const oracleText = root.querySelector('[data-testid="oracle-pane"]')?.textContent || ''
    expect(oracleText).not.toContain('(WAD)')
    expect(oracleText).toContain('Latest Price (USD)')
    expect(oracleText).toContain('CRYPTO_BTC_USDT')
    expect(oracleText).toContain('Crypto')
    expect(oracleText).toContain('Metals')
    expect(oracleText).toContain('Healthy')
    expect(oracleText).toContain('Feed Stale')
    expect(oracleText).toContain('BTC/ETH.DAI')
    expect(oracleText).toContain('Active')
    expect(oracleText).toContain('Open')

                                                                                                                         
    tabs[2]!.click()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(6)
    expect(root.querySelector('[data-testid="governance-pane"]')?.textContent).toContain('Passed · Pending')
    expect(root.querySelector('[data-testid="proposal-exec-delay"]')?.textContent).toContain('17280')
    expect(root.querySelector('[data-testid="proposal-oracle-actions"]')?.textContent).toContain('TRANSITION_DELIST')
    expect(root.querySelector('[data-testid="proposal-oracle-actions"]')?.textContent).toContain('NVDA/ETH.DAI')

                                                                                                  
    tabs[0]!.click()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(6)
    root.querySelector<HTMLButtonElement>('.refresh-btn')!.click()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(8)
  })

  it('surfaces load error in BuybackOraclePanel without caching failed section', async () => {
    let fail = true
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/oracle/feeds') && fail) return new Response('boom', { status: 500 })
      return Response.json(url.includes('/api/oracle/feeds') ? { feeds: [] } : { markets: [] })
    })
    vi.stubGlobal('fetch', fetchMock)

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(BuybackOraclePanel, { node: 'node-1:6000', initialSection: 'oracle' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

    expect(root.querySelector('[role="alert"]')?.textContent).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(2)

    fail = false
    const tabs = root.querySelectorAll<HTMLButtonElement>('[role="tab"]')
    tabs[0]!.click()
    await flush()
    tabs[1]!.click()
    await flush()
    expect(root.querySelector('[role="alert"]')).toBeNull()
    expect(fetchMock).toHaveBeenCalledTimes(6)
  })

  it('renders market protection badges and Session quick-trade bar in FuturesPanel', async () => {
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 15,
      expiresAtHeight: 9000,
      createdAt: Date.now(),
    })

    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/oracle/markets')) {
        return Response.json({
          markets: [{
            pair: `BTC_${ETH_DAI}`,
            base_code: 'BTC',
            quote_token: ETH_DAI,
            status: 'ORACLE_MARKET_REDUCE_ONLY',
            session_mode: 'ORACLE_SESSION_SCHEDULED_CLOSED',
            protection: 'ORACLE_PROTECT_FEED_STALE',
            max_leverage: 20,
            mm_rate_bps: 500,
            oi_cap: '0',
            long_oi: '0',
            short_oi: '0',
            insurance_floor: '0',
            insurance_oi_bps: 0,
            insurance_balance: '0',
            mark_price: '0',
            halted_by_gov: false,
            is_24x7: false,
          }],
        })
      }
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(FuturesPanel, { nodes: ['node-1:6000'], defaultNode: 'node-1:6000' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(root)
    await flush()

    expect(root.querySelector('[data-testid="dai-peg-badge"]')).toBeNull()
    expect(root.querySelector('[data-testid="eth-dai-settlement-badge"]')?.textContent).toContain('ETH.DAI')
    expect(root.querySelector('[data-testid="oracle-market-status-badge"]')?.textContent).toContain('REDUCE_ONLY')
    expect(root.querySelector('[data-testid="oracle-session-mode-badge"]')?.textContent).toContain('Closed')
    expect(root.querySelector('[data-testid="oracle-protection-badge"]')?.textContent).toContain('Oracle feed stale')
    expect(root.querySelector('[data-testid="future-session-bar"]')?.textContent).toContain('One-Click Trading (≤15x)')
  })
})

describe('WF-4 P2 #1: pending/active session key protection & backoff polling', () => {
  it('preserves pending key on 1.5s empty refresh, promotes on chain confirm (with pubkey fallback), and prunes on fail/timeout/closing', () => {
    const now = 1_700_000_000_000
    const pendingTxId = '0x' + '1'.repeat(64)
    const shiftedSid = '9'.repeat(32)
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 10,
      expiresAtHeight: 5000,
      createdAt: now,
      status: 'pending',
      createTxId: pendingTxId,
    })

                                                                                             
    const r1 = reconcileLocalSessionKeys(OWNER, [], undefined, now + 1500)
    expect(r1.failedEntries).toHaveLength(0)
    expect(r1.expiredEntries).toHaveLength(0)
    expect(localEntries(OWNER)).toHaveLength(1)
    expect(localEntries(OWNER)[0]?.status).toBe('pending')
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true)).toBeUndefined()

                                                                                                                   
    reconcileLocalSessionKeys(OWNER, [{
      session_id: shiftedSid,
      session_address: `session:${shiftedSid}`,
      owner: OWNER,
      session_algo: 'secp256k1',
      session_public_key: PUB_1,
      allowed_pairs: [`BTC_${ETH_DAI}`],
      max_leverage: 15,
      create_height: 101,
      expires_at_height: 6000,
      status: 'active',
      nonce: 0,
      open_positions: 0,
    }], undefined, now + 5000)
    const promoted = localEntries(OWNER)[0]
    expect(promoted?.status).toBe('active')
    expect(promoted?.sessionId).toBe(shiftedSid)
    expect(promoted?.sessionAddress).toBe(`session:${shiftedSid}`)
    expect(promoted?.maxLeverage).toBe(15)
    expect(findLocalSessionForPair(OWNER, `BTC_${ETH_DAI}`, true)?.sessionId).toBe(shiftedSid)
    expect(findLocalSessionByAddress(OWNER, `session:${shiftedSid}`)?.sessionId).toBe(shiftedSid)

                                                         
    reconcileLocalSessionKeys(OWNER, [{
      session_id: shiftedSid,
      session_address: `session:${shiftedSid}`,
      owner: OWNER,
      session_algo: 'secp256k1',
      session_public_key: PUB_1,
      allowed_pairs: [`BTC_${ETH_DAI}`],
      max_leverage: 15,
      create_height: 101,
      expires_at_height: 6000,
      status: 'closing',
      nonce: 1,
      open_positions: 1,
    }], undefined, now + 8000)
    expect(localEntries(OWNER)).toHaveLength(0)

                                                                                      
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 10,
      expiresAtHeight: 5000,
      createdAt: now,
      status: 'pending',
      createTxId: pendingTxId,
    })
    const rFail = reconcileLocalSessionKeys(OWNER, [], new Set([pendingTxId]), now + 3000)
    expect(rFail.failedEntries).toHaveLength(1)
    expect(localEntries(OWNER)).toHaveLength(0)

                                                                                  
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 10,
      expiresAtHeight: 5000,
      createdAt: now,
      status: 'pending',
      createTxId: pendingTxId,
    })
    const rExp = reconcileLocalSessionKeys(OWNER, [], undefined, now + SESSION_PENDING_GRACE_MS + 1)
    expect(rExp.expiredEntries).toHaveLength(1)
    expect(localEntries(OWNER)).toHaveLength(0)
  })

  it('SessionKeyPanel shows pending badge after create and promotes via bounded backoff polling', async () => {
    vi.useFakeTimers()
    let sessionListCalls = 0
    let createdPubKey = ''
    mocks.sendWalletTransaction.mockImplementation(async (_node: string, req: any) => {
      createdPubKey = req.sessionPubKey || ''
      return { txId: '0x' + 'c'.repeat(64) }
    })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/wallet/nonce')) return Response.json({ address: OWNER, nonce: 1, chain_id: 50120 })
      if (url.includes('/api/wallet/network')) return Response.json({ chain_id: 50120 })
      if (url.includes('/api/gov/params')) return Response.json({ height: 100 })
      if (url.includes('/api/summary')) return Response.json({ nodes: [{ height: 100 }] })
      if (url.includes('/api/oracle/markets')) return Response.json({ markets: [{ pair: `BTC_${ETH_DAI}` }] })
      if (url.includes('/api/session/list')) {
        sessionListCalls++
                                                                                                               
        if (sessionListCalls >= 3 && createdPubKey) {
          return Response.json({
            owner: OWNER,
            sessions: [{
              session_id: 'e'.repeat(32),
              session_address: 'session:' + 'e'.repeat(32),
              owner: OWNER,
              session_algo: 'secp256k1',
              session_public_key: createdPubKey,
              allowed_pairs: [`BTC_${ETH_DAI}`],
              max_leverage: 10,
              create_height: 101,
              expires_at_height: 1100,
              status: 'active',
              nonce: 0,
              open_positions: 0,
            }],
          })
        }
        return Response.json({ owner: OWNER, sessions: [] })
      }
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(SessionKeyPanel, { node: 'node-1:6000', owner: OWNER, defaultOpen: true }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

    const form = root.querySelector<HTMLFormElement>('.session-create-form')!
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await flush()

                                                                
    expect(localEntries(OWNER)).toHaveLength(1)
    expect(localEntries(OWNER)[0]?.status).toBe('pending')
    expect(root.querySelector('[data-testid="session-pending-badge"]')?.textContent).toContain('Confirming on-chain')

                                                                     
    await vi.advanceTimersByTimeAsync(2000)
    await flush()
    expect(localEntries(OWNER)).toHaveLength(1)
    expect(localEntries(OWNER)[0]?.status).toBe('pending')

                                                                                               
    await vi.advanceTimersByTimeAsync(3000)
    await flush()
    expect(localEntries(OWNER)[0]?.status).toBe('active')
    expect(root.querySelector('[data-testid="session-pending-badge"]')).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('SessionKeyPanel cleans pending key and shows error immediately when create tx receipt is FAILED', async () => {
    vi.useFakeTimers()
    mocks.fetchTx.mockResolvedValue({ transaction: { status: 'FAILED', error: 'insufficient balance' } })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/wallet/nonce')) return Response.json({ address: OWNER, nonce: 1, chain_id: 50120 })
      if (url.includes('/api/gov/params')) return Response.json({ height: 100 })
      if (url.includes('/api/oracle/markets')) return Response.json({ markets: [{ pair: `BTC_${ETH_DAI}` }] })
      if (url.includes('/api/session/list')) return Response.json({ owner: OWNER, sessions: [] })
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(SessionKeyPanel, { node: 'node-1:6000', owner: OWNER, defaultOpen: true }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

    root.querySelector<HTMLFormElement>('.session-create-form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await flush()
    expect(localEntries(OWNER)).toHaveLength(1)

    await vi.advanceTimersByTimeAsync(2000)
    await flush()
    expect(localEntries(OWNER)).toHaveLength(0)
    expect(root.querySelector('.s-status.err')?.textContent).toContain('failed')
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('WF-4 P1 #6: Spot & Futures Session balances, cancel routing & CLOSING takeover', () => {
  it('TradingPanel switches to Session balance and strictly routes cancel by order.owner', async () => {
    const spotPair = `${FB_ASSET_ID}_${ETH_DAI}`
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [spotPair],
      maxLeverage: 1,
      expiresAtHeight: 9000,
      createdAt: Date.now(),
      status: 'active',
    })

    const subCallbacks = new Map<string, (data: any) => void>()
    mocks.subscribe.mockImplementation((topic: string, _params: any, cb: (data: any) => void) => {
      subCallbacks.set(topic, cb)
    })

    const sessionSubmits: any[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/api/session/list')) {
        return Response.json({
          owner: OWNER,
          sessions: [{
            session_id: GOLDEN_SID,
            session_address: GOLDEN_SESSION_ADDR,
            owner: OWNER,
            session_algo: 'secp256k1',
            session_public_key: PUB_1,
            allowed_pairs: [spotPair],
            max_leverage: 1,
            create_height: 100,
            expires_at_height: 9000,
            status: 'active',
            nonce: 3,
            balances: [
              { token: ETH_DAI, balance: '500000000000000000000', order_frozen: '0' },               
              { token: FB_ASSET_ID, balance: '50000000', order_frozen: '0' },          
            ],
            open_positions: 0,
          }],
        })
      }
      if (url.includes('/api/wallet/nonce')) {
        return Response.json({ address: GOLDEN_SESSION_ADDR, nonce: 3, chain_id: 50120 })
      }
      if (url.includes('/api/session/get')) {
        return Response.json({ session_id: GOLDEN_SID, session_address: GOLDEN_SESSION_ADDR, status: 'active', nonce: 3 })
      }
      if (url.includes('/api/wallet/network')) return Response.json({ chain_id: 50120 })
      if (url.includes('/api/session/submittx')) {
        sessionSubmits.push(JSON.parse(String(init?.body || '{}')))
        return Response.json({ ok: true, tx_id: '0x' + 'd'.repeat(64) })
      }
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(TradingPanel, { nodes: ['node-1:6000'], defaultNode: 'node-1:6000' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(root)
    await flush()

                                                     
    const myOrderSub = mocks.subscribe.mock.calls.find(c => c[0] === 'my_orders')
    expect(myOrderSub?.[1]?.include_sessions).toBe('1')

                                                                                                                                               
    expect(root.querySelector('[data-testid="spot-available-balance"]')?.textContent).toContain('500')
    expect(root.querySelector('[data-testid="spot-session-fb-balance"]')?.textContent).toContain('0.5')

                                                                                                     
    subCallbacks.get('my_orders')?.({
      orders: [
        { order_id: 'spot-main-1', pair: spotPair, base_token: FB_ASSET_ID, quote_token: ETH_DAI, side: 'buy', price: '100000000', amount: '100000000', filled_base: '0', filled_quote: '0', is_filled: false, status: 'open', owner: OWNER, create_height: 10 },
        { order_id: 'spot-sess-1', pair: spotPair, base_token: FB_ASSET_ID, quote_token: ETH_DAI, side: 'sell', price: '100000000', amount: '100000000', filled_base: '0', filled_quote: '0', is_filled: false, status: 'open', owner: GOLDEN_SESSION_ADDR, create_height: 12 },
      ],
    })
    await flush()

    const badges = Array.from(root.querySelectorAll('[data-testid="spot-order-owner-badge"]')).map(el => el.textContent?.trim())
    expect(badges).toEqual(['One-Click ⚡', 'Main Wallet'])

    const cancelBtns = Array.from(root.querySelectorAll<HTMLButtonElement>('.mo-row .cancel-btn'))
    expect(cancelBtns).toHaveLength(2)

                                                                                                
    cancelBtns[0]!.click()
    await flush()
    expect(sessionSubmits).toHaveLength(1)
    expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()

                                                                                                  
    cancelBtns[1]!.click()
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
    expect(mocks.sendWalletTransaction).toHaveBeenCalledWith('node-1:6000', expect.objectContaining({
      type: 'order',
      op: 'REMOVE',
      opTargetId: 'spot-main-1',
    }))
    expect(sessionSubmits).toHaveLength(1)
  })

  it('FuturesPanel switches to Session margin, enforces CLOSING takeover via main wallet (no remove margin), and blocks remote active Session', async () => {
    const btcPair = `BTC_${ETH_DAI}`
    const remoteSessionAddr = 'session:' + '2'.repeat(32)
    const closingSessionAddr = 'session:' + '3'.repeat(32)
    saveLocalSessionKey({
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [btcPair],
      maxLeverage: 20,
      expiresAtHeight: 9000,
      createdAt: Date.now(),
      status: 'active',
    })

    const subCallbacks = new Map<string, (data: any) => void>()
    let positionsCb: ((data: any) => void) | undefined
    let positionsReqId = ''
    mocks.subscribe.mockImplementation((topic: string, _params: any, cb: (data: any) => void) => {
      subCallbacks.set(topic, cb)
    })
    mocks.refreshSubscription.mockImplementation((topic: string, params: any, cb: (data: any) => void) => {
      if (topic === 'my_positions') {
        positionsCb = cb
        positionsReqId = params.request_id
      }
    })

    const sessionSubmits: any[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/api/oracle/markets')) {
        return Response.json({
          markets: [{
            pair: btcPair, base_code: 'BTC', quote_token: ETH_DAI,
            status: 'ORACLE_MARKET_ACTIVE', session_mode: 'ORACLE_SESSION_NORMAL', protection: 'ORACLE_PROTECT_NONE',
            max_leverage: 20, mm_rate_bps: 500, oi_cap: '0', long_oi: '0', short_oi: '0',
            insurance_floor: '0', insurance_oi_bps: 0, insurance_balance: '0', mark_price: '10000000000000',
            halted_by_gov: false, is_24x7: true,
          }],
        })
      }
      if (url.includes('/api/session/list')) {
        return Response.json({
          owner: OWNER,
          sessions: [
            {
              session_id: GOLDEN_SID,
              session_address: GOLDEN_SESSION_ADDR,
              owner: OWNER,
              session_algo: 'secp256k1',
              session_public_key: PUB_1,
              allowed_pairs: [btcPair],
              max_leverage: 20,
              create_height: 100,
              expires_at_height: 9000,
              status: 'active',
              nonce: 5,
              balances: [
                { token: ETH_DAI, balance: '750000000000000000000', order_frozen: '0' },               
                { token: FB_ASSET_ID, balance: '25000000', order_frozen: '0' },           
              ],
              open_positions: 1,
            },
            {
              session_id: '3'.repeat(32),
              session_address: closingSessionAddr,
              owner: OWNER,
              session_algo: 'secp256k1',
              session_public_key: PUB_1,
              allowed_pairs: [btcPair],
              max_leverage: 20,
              create_height: 80,
              expires_at_height: 200,
              status: 'closing',
              nonce: 9,
              open_positions: 1,
            },
          ],
        })
      }
      if (url.includes('/api/wallet/nonce')) {
        return Response.json({ address: GOLDEN_SESSION_ADDR, nonce: 5, chain_id: 50120 })
      }
      if (url.includes('/api/session/get')) {
        return Response.json({ session_id: GOLDEN_SID, session_address: GOLDEN_SESSION_ADDR, status: 'active', nonce: 5 })
      }
      if (url.includes('/api/wallet/network')) return Response.json({ chain_id: 50120 })
      if (url.includes('/api/session/submittx')) {
        sessionSubmits.push(JSON.parse(String(init?.body || '{}')))
        return Response.json({ ok: true, tx_id: '0x' + 'e'.repeat(64) })
      }
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(FuturesPanel, { nodes: ['node-1:6000'], defaultNode: 'node-1:6000' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(root)
    await flush()

                                                                          
    const posSub = mocks.refreshSubscription.mock.calls.find(c => c[0] === 'my_positions')
    const futOrderSub = mocks.subscribe.mock.calls.find(c => c[0] === 'my_future_orders')
    expect(posSub?.[1]?.include_sessions).toBe('1')
    expect(futOrderSub?.[1]?.include_sessions).toBe('1')

                                                                                                            
    expect(root.querySelector('[data-testid="future-available-margin"]')?.textContent).toContain('750')
    expect(root.querySelector('[data-testid="future-session-fb-balance"]')?.textContent).toContain('0.25')

                                                                                                                       
    positionsCb?.({
      request_id: positionsReqId,
      positions: [
        { position_id: 'pos-local', owner: GOLDEN_SESSION_ADDR, session_status: 'active', pair: btcPair, side: 'LONG', entry_price: '10000000000000', quantity: '100000000', margin: '100000000000000000000', status: 'OPEN', open_height: 10, adl_withheld_pnl: '0' },
        { position_id: 'pos-remote', owner: remoteSessionAddr, session_status: 'active', pair: btcPair, side: 'SHORT', entry_price: '10000000000000', quantity: '100000000', margin: '100000000000000000000', status: 'OPEN', open_height: 11, adl_withheld_pnl: '0' },
        { position_id: 'pos-closing', owner: closingSessionAddr, session_status: 'closing', pair: btcPair, side: 'LONG', entry_price: '10000000000000', quantity: '100000000', margin: '100000000000000000000', status: 'OPEN', open_height: 12, adl_withheld_pnl: '0' },
      ],
    })
    await flush()

    const cards = Array.from(root.querySelectorAll('.pos-card'))
    expect(cards).toHaveLength(3)
    expect(cards[0]!.querySelector('[data-testid="pos-owner-badge"]')?.textContent?.trim()).toBe('One-Click ⚡')
    expect(cards[1]!.querySelector('[data-testid="pos-owner-badge"]')?.textContent).toContain('Not in tab')
    expect(cards[2]!.querySelector('[data-testid="pos-owner-badge"]')?.textContent).toContain('Main Wallet Takeover')

                                                                                 
    expect(cards[1]!.querySelector<HTMLButtonElement>('.pos-action-btn.add')?.disabled).toBe(true)
    expect(cards[1]!.querySelector<HTMLButtonElement>('.pos-action-btn.remove')?.disabled).toBe(true)
    expect(cards[1]!.querySelector<HTMLButtonElement>('.pos-action-btn.close')?.disabled).toBe(true)
    expect(cards[1]!.querySelector('[data-testid="pos-remote-hint"]')).not.toBeNull()

                                                                                                
    expect(cards[2]!.querySelector('.pos-action-btn.remove')).toBeNull()
    cards[2]!.querySelector<HTMLButtonElement>('.pos-action-btn.add')!.click()
    await flush()
    const marginInput = document.body.querySelector<HTMLInputElement>('.margin-dialog .o-input')!
    marginInput.value = '50'
    marginInput.dispatchEvent(new Event('input'))
    await flush()
    document.body.querySelector<HTMLButtonElement>('.margin-dialog .submit-margin-btn')!.click()
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenCalledWith('node-1:6000', expect.objectContaining({
      type: 'future_add_margin',
      positionId: 'pos-closing',
    }))
    expect(sessionSubmits).toHaveLength(0)

                                             
    mocks.sendWalletTransaction.mockClear()
    cards[2]!.querySelector<HTMLButtonElement>('.pos-action-btn.close')!.click()
    await flush()
    cards[2]!.querySelector<HTMLButtonElement>('.pos-close-confirm-btn')!.click()
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenCalledWith('node-1:6000', expect.objectContaining({
      type: 'future_order',
      isClose: true,
      closePositionId: 'pos-closing',
    }))
    expect(sessionSubmits).toHaveLength(0)

                                                                                       
    mocks.sendWalletTransaction.mockClear()
    cards[0]!.querySelector<HTMLButtonElement>('.pos-action-btn.close')!.click()
    await flush()
    cards[0]!.querySelector<HTMLButtonElement>('.pos-close-confirm-btn')!.click()
    await flush()
    expect(sessionSubmits).toHaveLength(1)
    expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()

                                                                                                                          
    subCallbacks.get('my_future_orders')?.({
      orders: [
        { order_id: 'fo-main', pair: btcPair, side: 'buy', price: '10000000000000', amount: '100000000', filled_base: '0', leverage: 5, is_close: false, status: 'open', owner: OWNER, create_height: 20 },
        { order_id: 'fo-sess', pair: btcPair, side: 'sell', price: '10000000000000', amount: '100000000', filled_base: '0', leverage: 10, is_close: false, status: 'open', owner: GOLDEN_SESSION_ADDR, create_height: 22 },
      ],
    })
    await flush()
    const futCancelBtns = Array.from(root.querySelectorAll<HTMLButtonElement>('.mo-row .cancel-btn'))
    expect(futCancelBtns).toHaveLength(2)

    futCancelBtns[0]!.click()                  
    await flush()
    expect(sessionSubmits).toHaveLength(2)
    expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()

    futCancelBtns[1]!.click()                  
    await flush()
    expect(mocks.sendWalletTransaction).toHaveBeenCalledWith('node-1:6000', {
      type: 'future_order_cancel',
      orderId: 'fo-main',
    })
  })

  it('opens governance proposal detail modal with content-first layout, live feed/WASM cross-loading, votes pagination, and Escape close', async () => {
    const wasmB64 = btoa(String.fromCharCode(0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00))
    const wasmSha = 'ab'.repeat(32)
    const addAptProposal = {
      proposal_id: 7,
      proposer: OWNER,
      title: 'Add APT/ETH.DAI Perp Market',
      description: 'full lifecycle test',
      changes: [{ key: 'future_max_funding_rate_bps', value: '80' }],
      oracle_actions: [
        {
          kind: 2,
          source: {
            source_id: 'src_binance_apt_usdt',
            version: 1,
            canonical_upstream_id: 'binance',
            module_id: 'mod_json_quote_v1',
            allowed_hosts: ['data-api.binance.vision'],
            endpoints: [{ region_tag: 'global', url_template: 'https://data-api.binance.vision/api/v3/ticker/price?symbol=APTUSDT' }],
            parse_spec: btoa('price=price;ts=ts'),
            allow_relay: true,
            enabled: true,
          },
        },
        {
          kind: 4,
          market: {
            pair: `APT_${ETH_DAI}`,
            base_code: 'APT',
            feed_id: 'CRYPTO_APT_USDT',
            status: 2,
            max_leverage: 15,
            mm_rate_bps: 400,
            oi_cap: '8000000000000000000000000',
            insurance_floor: '1000000000000000000000',
            insurance_oi_bps: 100,
            contract_multiplier_num: '2',
            contract_multiplier_den: '1',
            halted_by_gov: false,
          },
        },
      ],
      exec_delay_blocks: 20,
      status: 'executed',
      create_height: 20,
      voting_end_height: 70,
      lock_height: 24,
      execute_height: 44,
      finalized_height: 44,
      total_matured_stake: '10000000000',
      yes_stake: '8000000000',
      no_stake: '0',
      snapshot_voter_count: 10,
      yes_voter_count: 8,
      no_voter_count: 0,
    }
    const delistAaplProposal = {
      proposal_id: 2,
      proposer: OWNER,
      title: 'Delist AAPL/ETH.DAI',
      description: 'graceful delist US equity perp market',
      oracle_actions: [{ kind: 8, target_pair: `AAPL_${ETH_DAI}`, target_height: 100 }],
      exec_delay_blocks: 20,
      status: 'executed',
      create_height: 10,
      voting_end_height: 60,
      lock_height: 15,
      execute_height: 35,
      finalized_height: 35,
      total_matured_stake: '10000000000',
      yes_stake: '9000000000',
      no_stake: '0',
      snapshot_voter_count: 10,
      yes_voter_count: 9,
      no_voter_count: 0,
    }
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/gov/params')) return Response.json({ height: 50, voting_window_blocks: 50, execution_delay_blocks: 5, active: true })
      if (url.includes('/api/gov/proposals')) return Response.json({ proposals: [addAptProposal, delistAaplProposal], next_after: 0 })
      if (url.includes('/api/oracle/feeds')) {
        return Response.json({
          feeds: [{
            feed_id: 'USEQ_AAPL_USD',
            version: 1,
            asset_class: 'ORACLE_ASSET_US_EQUITY',
            base_symbol: 'AAPL',
            quote_symbol: 'USD',
            source_count: 1,
            min_sources: 1,
            enabled: true,
            updated_height: 2,
            price_wad: '225000000000000000000',
            valid: true,
            sources: [{
              source_id: 'src_nasdaq_aapl',
              version: 1,
              canonical_upstream_id: 'nasdaq',
              is_aggregator: false,
              underlying_upstreams: [],
              module_id: 'mod_json_quote_v1',
              allowed_hosts: ['api.nasdaq.com'],
              endpoints: [{ region_tag: 'us', url_template: 'https://api.nasdaq.com/api/quote/AAPL/info?assetclass=stocks' }],
              parse_spec: 'price=data.primaryData.lastSalePrice',
              allow_relay: true,
              enabled: true,
              updated_height: 2,
            }],
          }],
          modules: {
            mod_json_quote_v1: {
              module_id: 'mod_json_quote_v1',
              version: 1,
              abi_version: 1,
              sha256: wasmSha,
              size_bytes: 8,
              enabled: true,
              updated_height: 2,
            },
          },
        })
      }
      if (url.includes('/api/oracle/markets')) {
        return Response.json({
          markets: [{
            pair: `AAPL_${ETH_DAI}`,
            base_code: 'AAPL',
            quote_token: ETH_DAI,
            feed_id: 'USEQ_AAPL_USD',
            status: 'ORACLE_MARKET_ACTIVE',
            session_mode: 'ORACLE_SESSION_NORMAL',
            protection: 'ORACLE_PROTECT_NONE',
            max_leverage: 10,
            mm_rate_bps: 500,
            oi_cap: '5000000000000000000000000',
            long_oi: '0',
            short_oi: '0',
            insurance_floor: '0',
            insurance_oi_bps: 0,
            insurance_balance: '0',
            mark_price: '225000000000000000000',
            halted_by_gov: false,
            is_24x7: false,
          }],
        })
      }
      if (url.includes('/api/oracle/module?')) {
        return Response.json({
          module: {
            module_id: 'mod_json_quote_v1',
            version: 1,
            abi_version: 1,
            sha256: wasmSha,
            size_bytes: 8,
            enabled: true,
            updated_height: 2,
            wasm_base64: wasmB64,
          },
        })
      }
      if (url.includes('/api/gov/proposal?')) {
        if (url.includes('id=2')) {
          return Response.json({ proposal: delistAaplProposal, votes: [], next_vote_after: '' })
        }
        if (url.includes('vote_after=0x2222')) {
          return Response.json({
            proposal: addAptProposal,
            votes: [{ proposal_id: 7, voter: '0x3333333333333333333333333333333333333333', option: 'no', matured_stake: '1000000000', vote_height: 23, tx_id: '0x' + '3'.repeat(64) }],
            next_vote_after: '',
          })
        }
        return Response.json({
          proposal: addAptProposal,
          votes: [{ proposal_id: 7, voter: '0x2222222222222222222222222222222222222222', option: 'yes', matured_stake: '8000000000', vote_height: 22, tx_id: '0x' + '2'.repeat(64) }],
          next_vote_after: '0x2222222222222222222222222222222222222222',
        })
      }
      return Response.json({})
    })
    vi.stubGlobal('fetch', fetchMock)

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(BuybackOraclePanel, { node: 'node-1:6000', initialSection: 'governance' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

                                                    
    root.querySelector<HTMLAnchorElement>('.prop-meta a')!.addEventListener('click', e => e.preventDefault())
    root.querySelector<HTMLAnchorElement>('.prop-meta a')!.click()
    await flush()
    expect(document.body.querySelector('[data-testid="gov-proposal-modal"]')).toBeNull()

                                                                                                            
    const cards = root.querySelectorAll<HTMLElement>('[data-testid="gov-proposal-card"]')
    cards[0]!.click()
    await flush()
    let modal = document.body.querySelector('[data-testid="gov-proposal-modal"]')!
    expect(modal).not.toBeNull()
    const subjectEl = modal.querySelector('[data-testid="gov-detail-subject"]')!
    const sourcesEl = modal.querySelector('[data-testid="gov-detail-sources"]')!
    const wasmEl = modal.querySelector('[data-testid="gov-detail-wasm"]')!
    const overviewEl = modal.querySelector('[data-testid="gov-detail-overview"]')!
    const tallyEl = modal.querySelector('[data-testid="gov-detail-tally"]')!
    expect(subjectEl.compareDocumentPosition(overviewEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(sourcesEl.compareDocumentPosition(overviewEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(wasmEl.compareDocumentPosition(tallyEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
                                                    
    for (const key of ['sources', 'wasm', 'actions', 'changes', 'overview', 'tally', 'votes']) {
      const btn = modal.querySelector<HTMLButtonElement>(`[data-testid="gov-fold-${key}"]`)!
      expect(btn.getAttribute('aria-expanded')).toBe('false')
      btn.click()
    }
    await flush()
    for (const key of ['sources', 'wasm', 'actions', 'changes', 'overview', 'tally', 'votes']) {
      expect(modal.querySelector<HTMLButtonElement>(`[data-testid="gov-fold-${key}"]`)!.getAttribute('aria-expanded')).toBe('true')
    }
    expect(subjectEl.textContent).toContain('Crypto')
    expect(subjectEl.textContent).toContain('APT/ETH.DAI')
    expect(sourcesEl.textContent).toContain('https://data-api.binance.vision/api/v3/ticker/price?symbol=APTUSDT')
    expect(sourcesEl.textContent).toContain('price=price')
    expect(wasmEl.textContent).toContain(wasmSha)
    expect(wasmEl.textContent).toContain('0 imports')
    expect(wasmEl.textContent).toContain('00 61 73 6d 01 00 00 00')
    expect(wasmEl.querySelector('[data-testid="gov-wasm-download"]')).not.toBeNull()
    expect(modal.textContent).toContain('80.00%')
    expect(modal.textContent).toContain('future_max_funding_rate_bps')
    expect(modal.textContent).toContain('15x / 400 bps')
    expect(modal.textContent).toContain('0x2222222222')
    expect(modal.querySelector(`a[href*="tx/0x${'2'.repeat(64)}"]`)).not.toBeNull()

                         
    modal.querySelector<HTMLButtonElement>('[data-testid="gov-votes-load-more"]')!.click()
    await flush()
    expect(modal.textContent).toContain('0x3333333333')
    expect(modal.querySelector('[data-testid="gov-votes-load-more"]')).toBeNull()

                                                                                                                           
    modal.querySelector<HTMLButtonElement>('[data-testid="tip-btn-oi-cap"]')!.click()
    await flush()
    expect(document.body.querySelector('[data-testid="concept-tip-popover"]')?.textContent).toContain('Open Interest Cap')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flush()
    expect(document.body.querySelector('[data-testid="concept-tip-popover"]')).toBeNull()
    expect(document.body.querySelector('[data-testid="gov-proposal-modal"]')).not.toBeNull()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flush()
    expect(document.body.querySelector('[data-testid="gov-proposal-modal"]')).toBeNull()

                                                                                                                                    
    cards[1]!.click()
    await flush()
    modal = document.body.querySelector('[data-testid="gov-proposal-modal"]')!
    expect(modal.querySelector('[data-testid="gov-detail-asset-class"]')?.textContent).toContain('US Stocks')
    expect(modal.querySelector('[data-testid="gov-detail-pair"]')?.textContent).toContain('AAPL/ETH.DAI')
    expect(modal.querySelector('[data-testid="gov-detail-subject"]')?.textContent).toContain('5,000,000.000 DAI')
    expect(modal.querySelector('[data-testid="gov-detail-sources"]')?.textContent).toContain('https://api.nasdaq.com/api/quote/AAPL/info?assetclass=stocks')
    expect(modal.querySelector('[data-testid="gov-detail-sources"]')?.textContent).toContain('Live Feed')
    expect(modal.querySelector('[data-testid="gov-detail-wasm"]')?.textContent).toContain(wasmSha)
    expect(modal.querySelector('[data-testid="gov-detail-wasm"]')?.textContent).toContain('0 imports')

                                                                                                         
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flush()
    const clearOiProposal = {
      ...delistAaplProposal,
      proposal_id: 9,
      title: 'Clear AAPL OI Cap',
      oracle_actions: [{ kind: 7, market: { pair: `AAPL_${ETH_DAI}`, base_code: 'AAPL', feed_id: 'USEQ_AAPL_USD', status: 2, max_leverage: 10, mm_rate_bps: 500, oi_cap: '' } }],
    }
    fetchMock.mockImplementation(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/gov/params')) return Response.json({ height: 50, voting_window_blocks: 50, execution_delay_blocks: 5, active: true })
      if (url.includes('/api/gov/proposals')) return Response.json({ proposals: [clearOiProposal], next_after: 0 })
      if (url.includes('/api/gov/proposal?')) return Response.json({ proposal: clearOiProposal, votes: [], next_vote_after: '' })
      return Response.json({})
    })
    root.querySelector<HTMLButtonElement>('.refresh-btn')!.click()
    await flush()
    root.querySelector<HTMLElement>('[data-testid="gov-proposal-card"]')!.click()
    await flush()
    modal = document.body.querySelector('[data-testid="gov-proposal-modal"]')!
    expect(modal.querySelector('[data-testid="gov-detail-subject"]')?.textContent).toContain('Unlimited')
    expect(modal.querySelector('[data-testid="gov-detail-subject"]')?.textContent).not.toContain('5,000,000.000 DAI')
    expect(modal.querySelector('[data-testid="gov-detail-actions"]')?.textContent).toContain('Unlimited')
  })

  it('renders Chinese action labels and short pair names in governance zh locale', async () => {
    const p = {
      proposal_id: 2,
      proposer: OWNER,
      title: 'Delist AAPL',
      oracle_actions: [{ kind: 8, target_pair: `AAPL_${ETH_DAI}` }],
      exec_delay_blocks: 20,
      status: 'executed',
      create_height: 10,
      voting_end_height: 60,
      total_matured_stake: '1000',
      yes_stake: '1000',
      no_stake: '0',
      snapshot_voter_count: 1,
      yes_voter_count: 1,
      no_voter_count: 0,
    }
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/gov/params')) return Response.json({ height: 50, voting_window_blocks: 50, execution_delay_blocks: 5, active: true })
      if (url.includes('/api/gov/proposals')) return Response.json({ proposals: [p], next_after: 0 })
      if (url.includes('/api/gov/proposal?')) return Response.json({ proposal: p, votes: [], next_vote_after: '' })
      return Response.json({})
    }))
    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(BuybackOraclePanel, { node: 'node-1:6000', initialSection: 'governance' }) })
    app.use(createI18n({ legacy: false, locale: 'zh' }))
    app.mount(root)
    await flush()

    const tagText = root.querySelector('[data-testid="proposal-oracle-actions"]')?.textContent || ''
    expect(tagText).toContain('平滑下架')
    expect(tagText).toContain('AAPL/ETH.DAI')
    expect(tagText).not.toContain('TRANSITION_DELIST')
    expect(tagText).not.toContain('0x000000')
    root.querySelector<HTMLElement>('[data-testid="gov-proposal-card"]')!.click()
    await flush()
    const modal = document.body.querySelector('[data-testid="gov-proposal-modal"]')!
    expect(modal.querySelector('[data-testid="gov-detail-subject"]')?.textContent).toContain('平滑下架')
    expect(modal.querySelector('[data-testid="gov-detail-subject"]')?.textContent).not.toContain('TRANSITION_DELIST')
  })
})

describe('sendSessionKeyTransaction local nonce tracking', () => {
  it('increments nonce across consecutive submits when confirmed nonce lags and resets on nonce errors or catch-up', async () => {
    let confirmedNonce = 5
    let failNextWith = ''
    const submittedRaw: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/api/wallet/nonce')) {
        return Response.json({ address: GOLDEN_SESSION_ADDR, nonce: confirmedNonce, chain_id: 50120 })
      }
      if (url.includes('/api/session/submittx')) {
        if (failNextWith) {
          const msg = failNextWith
          failNextWith = ''
          return Response.json({ ok: false, error: msg })
        }
        const body = JSON.parse(String(init?.body || '{}')) as { tx: string }
        submittedRaw.push(body.tx)
        return Response.json({ ok: true, tx_id: '0x' + String(submittedRaw.length).padStart(64, '0') })
      }
      return Response.json({})
    }))

    const entry = {
      owner: OWNER,
      sessionId: GOLDEN_SID,
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      publicKeyHex: PUB_1,
      allowedPairs: [`BTC_${ETH_DAI}`],
      maxLeverage: 10,
      expiresAtHeight: 1000,
      createdAt: Date.now(),
      status: 'active' as const,
    }
    const payload = { kind: 'future_order_cancel' as const, orderId: 'order-1' }
    const expectedTxId = (nonce: number) => buildSignedSessionTx({
      sessionAddress: GOLDEN_SESSION_ADDR,
      privateKeyHex: PRIV_1,
      chainId: 50120,
      nonce,
      payload,
    }).txId

    const r1 = await sendSessionKeyTransaction('node-nonce-test:6000', entry, payload)
    const r2 = await sendSessionKeyTransaction('node-nonce-test:6000', entry, payload)
    expect(r1.txId).toBe(expectedTxId(5))
    expect(r2.txId).toBe(expectedTxId(6))

                                                         
    confirmedNonce = 10
    const r3 = await sendSessionKeyTransaction('node-nonce-test:6000', entry, payload)
    expect(r3.txId).toBe(expectedTxId(10))

                                                               
    failNextWith = 'txpool nonce outside pending window'
    await expect(sendSessionKeyTransaction('node-nonce-test:6000', entry, payload)).rejects.toThrow(/nonce/i)
    const r4 = await sendSessionKeyTransaction('node-nonce-test:6000', entry, payload)
    expect(r4.txId).toBe(expectedTxId(10))
  })
})
