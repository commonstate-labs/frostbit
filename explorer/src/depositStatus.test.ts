// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import zh from './locales/zh'
import { bridgeDepositStatusHref, isBridgeDepositStatusRoute, parseDepositStatusQuery } from './bridgeRechargeRoute'
import { buildDepositStatusModel, clearLiveDepositSession, formatEtaRange, getLiveDepositSession, setLiveDepositSession } from './depositStatus'
import { externalTxExplorerURL } from './withdrawClaim'
import DepositStatusPage from './components/DepositStatusPage.vue'
import type { WitnessRequest } from './types'

const mocks = vi.hoisted(() => ({
  fetchWitnessRequests: vi.fn(),
  fetchWitnessConfig: vi.fn(),
  fetchFrostWithdrawAvailability: vi.fn(),
  readProof: vi.fn(),
  readFinalityProgress: vi.fn(),
  connect: vi.fn(),
}))

vi.mock('./api', () => ({
  fetchWitnessRequests: mocks.fetchWitnessRequests,
  fetchWitnessConfig: mocks.fetchWitnessConfig,
  fetchFrostWithdrawAvailability: mocks.fetchFrostWithdrawAvailability,
}))
vi.mock('./externalWalletGateway', async importOriginal => {
  const original = await importOriginal<any>()
  return {
    ...original,
    externalWalletGateway: {
      ...original.externalWalletGateway,
      deposit: { ...original.externalWalletGateway.deposit, readProof: mocks.readProof, readFinalityProgress: mocks.readFinalityProgress },
      wallets: { ...original.externalWalletGateway.wallets, connect: mocks.connect },
    },
  }
})
vi.mock('./explorerStore', () => ({ baseHttp: () => 'http://test' }))
vi.mock('./walletStore', () => ({ wallet: { address: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', connected: true } }))

const txHash = `0x${'ab'.repeat(32)}`
const btcHash = 'cd'.repeat(32)
const prodCfg = { voting_period_blocks: 10, vote_grace_period_blocks: 1, challenge_period_blocks: 300, selection_beacon_depth: 6, beacon_mix_blocks: 3, arbitration_timing_profile: 'prod' }
const localCfg = { voting_period_blocks: 10, vote_grace_period_blocks: 1, challenge_period_blocks: 20, selection_beacon_depth: 6, beacon_mix_blocks: 3, arbitration_timing_profile: 'local20' }

function req(overrides: Partial<WitnessRequest>): WitnessRequest {
  return {
    request_id: 'req-1',
    native_chain: 'ETH',
    native_tx_hash: txHash,
    deposit_event_index: 2,
    token_address: 'ETH',
    amount: '1000000000000000000',
    receiver_address: '0x215fbd5987f71575ea8324ed91994a0a58a18de8',
    status: 'RECHARGE_PENDING_SELECTION',
    ...overrides,
  }
}

let app: App<Element> | undefined
let root: HTMLDivElement | undefined
async function flush() { for (let i = 0; i < 10; i++) { await Promise.resolve(); await nextTick() } }
function mountPage(route: string, node = 'node-1', locale: 'zh' | 'en' = 'zh') {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(DepositStatusPage, { query: parseDepositStatusQuery(route), node }) })
  app.use(createI18n({ legacy: false, locale, messages: { zh, en } }))
  app.mount(root)
  return root
}

describe('deposit status route helpers', () => {
  it('parses and builds canonical deposit status routes safely', () => {
    expect(isBridgeDepositStatusRoute('/bridge/deposit')).toBe(true)
    expect(isBridgeDepositStatusRoute('/bridge/deposit?chain=ETH')).toBe(true)
    expect(isBridgeDepositStatusRoute('/bridge/recharge/ETH.USDT')).toBe(false)

    expect(parseDepositStatusQuery('/bridge/deposit')).toEqual({ mode: 'empty', node: '' })
    expect(parseDepositStatusQuery('/bridge/deposit?chain=btc')).toEqual({ mode: 'chain', chain: 'BTC', node: '' })
    expect(parseDepositStatusQuery(`/bridge/deposit?request_id=req-1&node=n1`)).toEqual({ mode: 'request', requestId: 'req-1', node: 'n1' })
    expect(parseDepositStatusQuery(`/bridge/deposit?chain=ETH&tx=${txHash.toUpperCase()}&idx=3`)).toEqual({ mode: 'tx', chain: 'ETH', txHash, eventIndex: 3, node: '' })
    expect(parseDepositStatusQuery(`/bridge/deposit?chain=BTC&tx=0x${btcHash}&vout=1`)).toEqual({ mode: 'tx', chain: 'BTC', txHash: btcHash, vout: 1, node: '' })

    expect(parseDepositStatusQuery('/bridge/deposit?chain=DOGE&tx=' + btcHash).mode).toBe('invalid')
    expect(parseDepositStatusQuery(`/bridge/deposit?chain=BTC&tx=${btcHash}&idx=0`).mode).toBe('invalid')
    expect(parseDepositStatusQuery(`/bridge/deposit?chain=ETH&tx=${txHash}&vout=0`).mode).toBe('invalid')
    expect(parseDepositStatusQuery(`/bridge/deposit?request_id=req-1&tx=${txHash}`).mode).toBe('invalid')
    expect(parseDepositStatusQuery(`/bridge/deposit?chain=ETH&tx=bad`).mode).toBe('invalid')

    expect(bridgeDepositStatusHref({ requestId: 'req-1', node: 'auto' })).toBe('/bridge/deposit?request_id=req-1')
    expect(bridgeDepositStatusHref({ chain: 'BTC', nativeTxHash: btcHash, nativeVout: 0, node: 'n1' })).toBe(`/bridge/deposit?chain=BTC&tx=${btcHash}&vout=0&node=n1`)
    expect(bridgeDepositStatusHref({ chain: 'ETH', nativeTxHash: txHash, depositEventIndex: 2 })).toBe(`/bridge/deposit?chain=ETH&tx=${txHash}&idx=2`)
  })

  it('builds external explorer URLs only when chain network is explicit', () => {
    expect(externalTxExplorerURL('ETH', txHash, { chainId: '1' })).toBe(`https://etherscan.io/tx/${txHash}`)
    expect(externalTxExplorerURL('ETH', txHash)).toBe('')
    expect(externalTxExplorerURL('BTC', btcHash, { btcNetwork: 'mainnet' })).toBe(`https://mempool.space/tx/${btcHash}`)
    expect(externalTxExplorerURL('TRX', txHash, { chainId: '728126428' })).toBe(`https://tronscan.org/#/transaction/${txHash.slice(2)}`)
  })
})

describe('deposit status ETA & step model', () => {
  it('computes full pipeline ETA for prod vs local20 before DEX request exists', () => {
    const prod = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'pending', eventLocated: false,
      blockSeconds: 5, witnessConfig: prodCfg, startedAtMs: 1_000, nowMs: 1_000,
    })
    expect(prod.overallPhase).toBe('ext_pending')
    expect(prod.eta.kind).toBe('range')
                                                                                        
    expect(prod.eta.minSec).toBe(780 + 45 + 1500)
    expect(prod.eta.maxSec).toBe(900 + 95 + 1500)
    expect(formatEtaRange({ minSec: prod.eta.minSec!, maxSec: prod.eta.maxSec! }, true)).toContain('38')

    const local = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'pending', eventLocated: false,
      blockSeconds: 5, witnessConfig: localCfg, startedAtMs: 1_000, nowMs: 1_000,
    })
                                                                             
    expect(local.eta.minSec).toBe(780 + 45 + 100)
    expect(local.eta.maxSec).toBe(900 + 95 + 100)
  })

  it('distinguishes ext_finalizing with live block gap from awaiting_dex after finalized', () => {
    const waiting = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      externalFinality: {
        chain: 'ETH', tag: 'finalized', txBlock: 26711142, frontierBlock: 26711110, latestBlock: 26711191,
        confirmations: 50, remainingToFrontier: 32, reachedFrontier: false, checkedAtMs: 1_000,
      },
      blockSeconds: 5, witnessConfig: prodCfg, startedAtMs: 0, nowMs: 999_000,
    })
    expect(waiting.overallPhase).toBe('ext_finalizing')
    expect(waiting.eta.kind).toBe('range')
    expect(waiting.eta.breakdown.external).toEqual({ minSec: 384, maxSec: 384 })
    expect(waiting.steps[1]?.state).toBe('active')
    expect(waiting.steps[2]?.state).toBe('pending')

    const reached = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      externalFinality: {
        chain: 'ETH', tag: 'finalized', txBlock: 26711142, frontierBlock: 26711142, latestBlock: 26711210,
        confirmations: 69, remainingToFrontier: 0, reachedFrontier: true, checkedAtMs: 1_000,
      },
      blockSeconds: 5, witnessConfig: prodCfg, startedAtMs: 0, nowMs: 999_000,
    })
    expect(reached.overallPhase).toBe('awaiting_dex')
    expect(reached.steps[1]?.state).toBe('done')
    expect(reached.steps[2]?.state).toBe('active')
    expect(reached.eta.breakdown.external).toBeUndefined()
  })

  it('marks external wait as overdue without negative numbers', () => {
    const res = buildDepositStatusModel({
      chain: 'BNB', hasTxHash: true, externalState: 'complete', eventLocated: true,
      blockSeconds: 5, witnessConfig: prodCfg, startedAtMs: 0, nowMs: 300_000,
    })
    expect(res.overallPhase).toBe('ext_finalizing')
    expect(res.eta.kind).toBe('overdue')
    expect(res.eta.breakdown.external).toBeUndefined()
    expect(res.eta.breakdown.challenge).toEqual({ minSec: 1500, maxSec: 1500 })
  })

  it('computes exact block countdown in challenge period and handles dueReached', () => {
    const active = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_CHALLENGE_PERIOD', deadline_height: 200 }),
      currentHeight: 140, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(active.overallPhase).toBe('challenge_period')
    expect(active.eta.kind).toBe('range')
    expect(active.eta.targetHeight).toBe(201)
    expect(active.eta.remainingBlocks).toBe(61)
    expect(active.eta.minSec).toBe(305)
    expect(active.eta.maxSec).toBe(305)

    const due = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_CHALLENGE_PERIOD', deadline_height: 200 }),
      currentHeight: 205, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(due.eta.dueReached).toBe(true)
    expect(due.eta.minSec).toBe(0)
  })

  it('marks arbitration, shelved, finalized, and rejected honestly', () => {
    const arb = buildDepositStatusModel({
      chain: 'BTC', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ native_chain: 'BTC', status: 'RECHARGE_ARBITRATION', challenge_status: 'CHALLENGE_ACTIVE', challenge_deadline_height: 10500 }),
      currentHeight: 500, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(arb.overallPhase).toBe('arbitration')
    expect(arb.eta.kind).toBe('uncertain')

    const shelved = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_SHELVED', shelve_height: 120 }),
      currentHeight: 130, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(shelved.overallPhase).toBe('shelved')
    expect(shelved.eta.kind).toBe('uncertain')

    const done = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_FINALIZED', finalize_height: 201 }),
      currentHeight: 210, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(done.overallPhase).toBe('credited')
    expect(done.percent).toBe(100)
    expect(done.eta.kind).toBe('done')

    const rej = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_REJECTED', finalize_height: 120 }),
      currentHeight: 130, blockSeconds: 5, witnessConfig: prodCfg,
    })
    expect(rej.overallPhase).toBe('rejected')
    expect(rej.eta.kind).toBe('failed')
  })

  it('falls back to stage_only when an older node omits challenge_period_blocks', () => {
    const res = buildDepositStatusModel({
      chain: 'ETH', hasTxHash: true, externalState: 'complete', eventLocated: true,
      request: req({ status: 'RECHARGE_VOTING', deadline_height: 110, pass_count: 1, selected_witnesses: ['w1', 'w2', 'w3', 'w4'] }),
      currentHeight: 105, blockSeconds: 5, witnessConfig: {},
    })
    expect(res.overallPhase).toBe('witness_voting')
    expect(res.eta.kind).toBe('stage_only')
    expect(res.eta.remainingBlocks).toBe(5)
  })
})

describe('DepositStatusPage component', () => {
  beforeEach(() => {
    localStorage.clear()
    clearLiveDepositSession()
    vi.clearAllMocks()
    mocks.fetchWitnessConfig.mockResolvedValue(prodCfg)
    mocks.fetchFrostWithdrawAvailability.mockResolvedValue({ current_height: 140, estimated_block_seconds: 5, chains: [] })
    mocks.fetchWitnessRequests.mockResolvedValue([])
  })
  afterEach(() => {
    app?.unmount()
    app = undefined
    root?.remove()
    root = undefined
    clearLiveDepositSession()
    vi.useRealTimers()
  })

  it('renders live block countdown ETA and stops polling on finalized status', async () => {
    vi.useFakeTimers()
    mocks.fetchWitnessRequests
      .mockResolvedValueOnce([req({ status: 'RECHARGE_CHALLENGE_PERIOD', deadline_height: 200 })])
      .mockResolvedValueOnce([req({ status: 'RECHARGE_FINALIZED', finalize_height: 201 })])

    const el = mountPage('/bridge/deposit?request_id=req-1')
    await flush()
    expect(mocks.fetchWitnessRequests).toHaveBeenCalledTimes(1)
    expect(el.querySelector('[data-testid="ds-eta-value"]')?.textContent).toContain('5')
    expect(el.textContent).toContain('剩 61 块')
    expect(el.querySelectorAll('[data-testid="ds-timeline"] > li')).toHaveLength(6)

    await vi.advanceTimersByTimeAsync(10_000)
    await flush()
    expect(el.querySelector('[data-testid="ds-eta-value"]')?.textContent).toBe('已完成入账')
    await vi.advanceTimersByTimeAsync(60_000)
    await flush()
    expect(mocks.fetchWitnessRequests).toHaveBeenCalledTimes(2)
  })

  it('resumes live session receipt polling without prompting wallet again', async () => {
    const saved = {
      intent: { protocol: 2 as const, chain: 'ETH', chainID: '1', dexChainID: '51025', vault: `0x${'22'.repeat(20)}`, vaultID: 1, token: `0x${'00'.repeat(20)}`, receiver: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', amount: '1000' },
      hash: txHash,
    }
    setLiveDepositSession({ chain: 'ETH', txHash, connection: { kind: 'evm' } as any, pending: saved, assetLabel: 'ETH', amountDisplay: '0.1', startedAtMs: Date.now() })
    mocks.readProof.mockResolvedValueOnce({ intent: saved.intent, hash: txHash, eventIndex: 2, amount: '1000' })
    mocks.fetchWitnessRequests.mockResolvedValueOnce([req({ status: 'RECHARGE_VOTING', deadline_height: 150, pass_count: 2, selected_witnesses: ['w1', 'w2', 'w3', 'w4'] })])

    const el = mountPage(`/bridge/deposit?chain=ETH&tx=${txHash}`)
    await flush()
    expect(mocks.connect).not.toHaveBeenCalled()
    expect(mocks.readProof).toHaveBeenCalledTimes(1)
    expect(mocks.fetchWitnessRequests).toHaveBeenCalledWith('node-1', { chain: 'ETH', nativeTxHash: txHash, depositEventIndex: 2 }, expect.any(AbortSignal))
    expect(getLiveDepositSession('ETH', txHash)).toBeNull()
    expect(el.textContent).toContain('2/4')
  })

  it('shows live ETH finalized block gap when receipt is confirmed before finalized', async () => {
    const saved = {
      intent: { protocol: 2 as const, chain: 'ETH', chainID: '1', dexChainID: '51025', vault: `0x${'22'.repeat(20)}`, vaultID: 1, token: `0x${'00'.repeat(20)}`, receiver: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', amount: '1000' },
      hash: txHash,
      eventIndex: 2,
      blockNumber: 26711142,
    }
    localStorage.setItem('dex-pending-deposit-v1:test', JSON.stringify(saved))
    setLiveDepositSession({ chain: 'ETH', txHash, connection: { kind: 'evm' } as any, pending: saved, assetLabel: 'DAI', amountDisplay: '151.4', startedAtMs: Date.now() })
    mocks.readFinalityProgress.mockResolvedValueOnce({
      chain: 'ETH', tag: 'finalized', txBlock: 26711142, frontierBlock: 26711110, latestBlock: 26711191,
      confirmations: 50, remainingToFrontier: 32, reachedFrontier: false, checkedAtMs: Date.now(),
    })
    mocks.fetchWitnessRequests.mockResolvedValueOnce([])

    const el = mountPage(`/bridge/deposit?chain=ETH&tx=${txHash}&idx=2`)
    await flush()
    expect(el.querySelector('[data-testid="ds-external-frontier"]')?.textContent).toContain('#26711142')
    expect(el.querySelector('[data-testid="ds-external-frontier"]')?.textContent).toContain('#26711110')
    expect(el.querySelector('[data-testid="ds-external-frontier"]')?.textContent).toContain('32')
    expect(el.textContent).toContain('等待外链最终确认')
    expect(getLiveDepositSession('ETH', txHash)).not.toBeNull()
  })

  it('renders lookup form and recent local deposits without calling witness requests in empty mode', async () => {
    localStorage.setItem('dex-pending-deposit-v1:test', JSON.stringify({
      intent: { protocol: 2, chain: 'ETH', chainID: '1', dexChainID: '51025', vault: `0x${'22'.repeat(20)}`, vaultID: 1, token: `0x${'00'.repeat(20)}`, receiver: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', amount: '1000' },
      hash: txHash,
      eventIndex: 1,
    }))
    const el = mountPage('/bridge/deposit')
    await flush()
    expect(mocks.fetchWitnessRequests).not.toHaveBeenCalled()
    expect(el.querySelector('[data-testid="ds-lookup-form"]')).not.toBeNull()
    expect(el.querySelector('[data-testid="ds-recent-list"] a')?.getAttribute('href')).toBe(`/bridge/deposit?chain=ETH&tx=${txHash}&idx=1&node=node-1`)
  })

  it('fails closed on mismatched witness request response', async () => {
    mocks.fetchWitnessRequests.mockResolvedValueOnce([req({ native_tx_hash: `0x${'99'.repeat(32)}` })])
    const el = mountPage(`/bridge/deposit?chain=ETH&tx=${txHash}&idx=2`)
    await flush()
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('不匹配')
  })
})
