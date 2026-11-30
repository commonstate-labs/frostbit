// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18548"}

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import WitnessMinerPanel from './components/WitnessMinerPanel.vue'
import { setExplorer } from './explorerStore'
import { local20ChainId, local20Wallet } from './local20Wallet'
import { wallet as sharedWallet } from './walletStore'
import zh from './locales/zh'
import type { WitnessInfo, WitnessRequest, WitnessVote } from './types'

const mocks = vi.hoisted(() => ({
  subscribe: vi.fn(),
  refreshSubscription: vi.fn(),
  unsubscribe: vi.fn(),
  createSubscriptionTimeout: vi.fn((_onTimeout: () => void) => ({ clear: vi.fn(), restart: vi.fn() })),
  sendTransaction: vi.fn(),
  rewardPage: vi.fn(),
  registerWitness: vi.fn(),
  receipt: vi.fn(),
  fresh: vi.fn(),
  historyPage: vi.fn(),
  historyDetail: vi.fn(),
  useRealTaskTable: false,
  setRequests: (_items: WitnessRequest[]) => {},
}))
vi.mock('./useWebSocket', () => ({
  subscribe: mocks.subscribe,
  refreshSubscription: mocks.refreshSubscription,
  unsubscribe: mocks.unsubscribe,
  createSubscriptionTimeout: mocks.createSubscriptionTimeout,
}))
vi.mock('./api', async importOriginal => ({
  ...(await importOriginal<object>()),
  fetchRechargeRewards: mocks.rewardPage,
  fetchWalletTransactionReceipt: mocks.receipt,
  fetchWitnessRequests: mocks.fresh,
  fetchWitnessHistory: mocks.historyPage,
  fetchWitnessHistoryDetail: mocks.historyDetail,
}))
                                                                              
                                                                               
vi.mock('./components/WitnessTaskTable.vue', async () => {
  const { defineComponent, ref, watch, h } = await import('vue')
  const actual = await vi.importActual<{ default: any }>('./components/WitnessTaskTable.vue')
  return { default: defineComponent({
    props: ['owner','node','height','refresh'],
    setup(props, { slots }) {
      const items = ref<WitnessRequest[]>([])
      mocks.setRequests = value => { items.value = value }
      watch(() => props.owner, () => { items.value = [] })
      return () => mocks.useRealTaskTable
        ? h(actual.default, props, slots)
        : h('div', [h('div', { class: 'req-list' }, items.value.map(request => h('div', { class: 'req-card' }, [request.request_id, slots.vote?.({ request })]))), slots.rewards?.()])
    },
  }) }
})
vi.mock('./local20Wallet', async () => {
  const { reactive } = await import('vue')
  return {
    local20ChainId: '0xc3c8',
    local20Wallet: reactive({ address: '', chainId: '', walletId: '', busy: false }),
    registerLocal20Witness: mocks.registerWitness,
    local20WalletErrorMessage: (cause: Error) => cause.message,
  }
})
vi.mock('./walletStore', async () => {
  const { reactive } = await import('vue')
  return {
    wallet: reactive({ connected: true, address: '0x6f1a2f2a2685dcc46bb0fa335bc834130627e3a2' }),
    walletAvailable: () => true,
    sendWalletTransaction: mocks.sendTransaction,
  }
})

let app: App<Element> | undefined
let root: HTMLDivElement | undefined
const wallet = sharedWallet as { address: string; connected: boolean }
const localNode = '127.0.0.1:16000'
const alice = '0x1111111111111111111111111111111111111111'
const bob = '0x2222222222222222222222222222222222222222'

async function flush() { for (let i = 0; i < 4; i++) { await Promise.resolve(); await nextTick() } }
function mount(node = localNode) {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(WitnessMinerPanel, { node }) })
  app.use(createI18n({ legacy: false, locale: 'zh', messages: { zh } }))
  app.mount(root)
  return root
}
function lastCallback(): (data: unknown) => void {
  const call = mocks.subscribe.mock.calls[mocks.subscribe.mock.calls.length - 1]
  if (!call) throw new Error('Expected a witness_my subscription')
  return call[2]
}
async function push(data: unknown) {
  const value = { address: wallet.address, node: localNode, witnesses: [], my_requests: [], ...(data as Record<string, any>) }
  lastCallback()(value)
  if (value.address === wallet.address && value.node === localNode) {
    if ('my_requests' in (data as object)) { mocks.setRequests(value.my_requests); mocks.fresh.mockResolvedValue(value.my_requests) }
  }
  await flush()
}
function button(element: HTMLElement, text: string): HTMLButtonElement {
  const found = Array.from(element.querySelectorAll('button')).find(value => value.textContent?.trim() === text)
  if (!found) throw new Error(`Missing button ${text}`)
  return found
}
function witnessInfo(patch: Partial<WitnessInfo> = {}): WitnessInfo {
  return {
    address: wallet.address, stake_amount: '3200000000', pending_reward: '12300000000', status: 'WITNESS_UNSTAKING',
    unstake_height: 100, total_witness_count: 1, pass_count: 1, fail_count: 0, abstain_count: 0,
    slashed_count: 0, pending_tasks: [], total_reward: '0', active_case_count: 0, reserved_stake_amount: '0', ...patch,
  }
}
function request(patch: Partial<WitnessRequest> = {}): WitnessRequest {
  return {
    request_id: 'recharge-case', native_chain: 'eth', native_tx_hash: '0xdeposit', token_address: 'FB',
    amount: '100000000', deadline_height: 10000, receiver_address: '0xd2285e8cf9eb8514102171c235c3339dbfa1bd38', status: 'RECHARGE_ARBITRATION',
    challenge_id: 'challenge-case', challenge_status: 'CHALLENGE_ACTIVE', challenge_deadline_height: 10000,
    arbitration_stage: 'ARBITRATION_FINAL_COURT', arbitration_round: 3, ballot_round: '9007199254740993',
    arbitrators: [wallet.address, 'b', 'c', 'd'], ...patch,
  }
}
function oldVote(round = '9007199254740992'): WitnessVote {
  return { request_id: 'recharge-case', witness_address: wallet.address, vote_type: 0, status: 'VOTE_PASS', ballot_round: round }
}

function selectLocalWallet(address = alice, chainId = local20ChainId) {
  Object.assign(local20Wallet, { address, chainId, walletId: address ? 'metamask' : '' })
  Object.assign(wallet, { address, connected: !!address })
}

beforeEach(() => {
  vi.useFakeTimers()
  mocks.subscribe.mockReset()
  mocks.refreshSubscription.mockReset()
  mocks.unsubscribe.mockReset()
  mocks.createSubscriptionTimeout.mockClear()
  mocks.sendTransaction.mockReset()
  mocks.rewardPage.mockReset()
  mocks.registerWitness.mockReset()
  mocks.receipt.mockReset()
  mocks.fresh.mockReset()
  mocks.historyPage.mockReset()
  mocks.historyDetail.mockReset()
  mocks.useRealTaskTable = false
  mocks.fresh.mockResolvedValue([])
  wallet.connected = true
  wallet.address = '0x6f1a2f2a2685dcc46bb0fa335bc834130627e3a2'
  selectLocalWallet(wallet.address)
  setExplorer('')
  mocks.rewardPage.mockResolvedValue({ owner: wallet.address, items: [] })
  mocks.sendTransaction.mockResolvedValue({ txId: 'signed-tx' })
  vi.stubGlobal('alert', vi.fn())
})

afterEach(() => {
  app?.unmount(); app = undefined
  root?.remove(); root = undefined
  vi.clearAllTimers(); vi.useRealTimers(); vi.unstubAllGlobals()
})

describe('witness arbitration operator panel', () => {
  it('refuses signing when canonical state advances beyond the displayed ballot', async () => {
    const element = mount()
    await push({ current_height: 200, my_requests: [request()] })
    mocks.fresh.mockResolvedValue([request({ ballot_round: '9007199254740994' })])
    button(element, '充值有效').click()
    await flush()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
    expect(element.textContent).toContain('任务或轮次已变化')
  })

  it('ignores a fresh-detail response after the selected wallet changes', async () => {
    let finish!: (items: WitnessRequest[]) => void
    const element = mount()
    const displayed = request()
    await push({ current_height: 200, my_requests: [displayed] })
    mocks.fresh.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    button(element, '充值有效').click()
    await flush()
    selectLocalWallet(bob)
    await flush()
    finish([displayed]); await flush()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
  })

  it('pages personal credit attribution by request ID and combines receiver, requester, and witness roles', async () => {
    mocks.rewardPage
      .mockResolvedValueOnce({ owner: wallet.address, items: [{ request_id: 'a', token_address: 'BTC', receiver_net_amount: '99980000', requester_reward_amount: '10000', witness_reward_amount: '10000', finalize_height: 20 }], next_after: 'a' })
      .mockResolvedValueOnce({ owner: wallet.address, items: [{ request_id: 'b', token_address: 'BTC', witness_reward_amount: '1', finalize_height: 21 }] })
    const element = mount()
    await flush()
    expect(mocks.rewardPage).toHaveBeenCalledWith(localNode, wallet.address, { after: '', limit: 20 })
    expect(element.textContent).toContain('按请求 ID 字典序')
    expect(element.textContent).toContain('接收人净入账')
    expect(element.textContent).toContain('本账户合计入账')
    button(element, '下一页').click()
    await flush()
    expect(mocks.rewardPage).toHaveBeenCalledWith(localNode, wallet.address, { after: 'a', limit: 20 })
    expect(element.querySelectorAll('.credit-rewards .req-card')).toHaveLength(1)
    expect(element.querySelector('.credit-rewards')?.textContent).toContain('b')
    button(element, '上一页').click()
    await flush()
    expect(mocks.rewardPage).toHaveBeenLastCalledWith(localNode, wallet.address, { after: '', limit: 20 })
  })

  it('blocks stake withdrawal after the lock period until all old duties finish, and never offers reward claiming', async () => {
    const element = mount()
    expect(mocks.subscribe).toHaveBeenCalledWith('witness_my', { node: localNode, address: wallet.address, summary_only: '1' }, expect.any(Function))
    await push({ witnesses: [witnessInfo({ active_case_count: 1 })], witness_config: { unstake_lock_blocks: 20 }, current_height: 200, my_requests: [] })
    expect(button(element, '领回质押').disabled).toBe(true)
    expect(element.textContent).toContain('需等全部旧案结束后才可领回质押')
    expect(element.textContent).toContain('奖励自动发至余额')
    expect(Array.from(element.querySelectorAll('button')).some(b => /领取奖励|Claim Reward/i.test(b.textContent || ''))).toBe(false)
    button(element, '领回质押').click()
    await flush()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()

    await push({ witnesses: [witnessInfo()], current_height: 200 })
    expect(button(element, '领回质押').disabled).toBe(false)
    button(element, '领回质押').click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, { type: 'witness_claim_stake' })
  })

  it.each<Partial<WitnessInfo>>([{ reserved_stake_amount: '1' }, { active_case_count: undefined }, { reserved_stake_amount: undefined }])('keeps the claim disabled when reservation/duty evidence is incomplete: %j', async patch => {
    const element = mount()
    await push({ witnesses: [witnessInfo(patch)], witness_config: { unstake_lock_blocks: 20 }, current_height: 200 })
    expect(button(element, '领回质押').disabled).toBe(true)
  })

  it.each([['PASS', '充值有效'], ['FAIL', '充值无效']] as const)('submits %s as the evidence direction with the exact uint64 ballot round', async (direction, label) => {
    const element = mount()
    await push({ witnesses: [witnessInfo({ status: 'WITNESS_ACTIVE' })], current_height: 200, my_requests: [request({ arbitration_votes: [oldVote()] })] })
    expect(element.querySelector('.evidence-box')).toBeNull()
    expect(element.querySelectorAll('[data-evidence-field]')).toHaveLength(0)
    const actions = element.querySelector('.req-card .vote-actions') as HTMLElement
    expect(actions).not.toBeNull()
    expect(actions.textContent).toContain('充值有效')
    expect(actions.textContent).toContain('充值无效')
    button(actions, label).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, { type: 'arbitration_vote', challengeId: 'challenge-case', requestId: 'recharge-case', ballotRound: '9007199254740993', vote: direction })
  })

  it('moves a voted case to history and exposes voting again when a fresh round arrives', async () => {
    const element = mount()
    await push({ current_height: 200, my_requests: [request({ arbitration_votes: [oldVote('9007199254740993')] })] })
    expect(element.querySelector('.req-list .vote-actions')).toBeNull()
    await push({ my_requests: [request({ ballot_round: '9007199254740994', arbitration_votes: [oldVote('9007199254740993')] })] })
    expect(element.querySelector('.req-list .vote-actions')).not.toBeNull()
    await push({ current_height: 10001 })
    expect(element.querySelector('.req-list .vote-actions')).toBeNull()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
  })

  it('does not offer arbitration actions before selection or for a foreign assignment', async () => {
    const element = mount()
    await push({ current_height: 200, my_requests: [
      request({ challenge_status: 'CHALLENGE_PENDING_SELECTION' }),
      request({ request_id: 'foreign-case', arbitrators: ['a', 'b', 'c', 'd'] }),
    ] })
    expect(element.querySelector('.req-list .vote-actions')).toBeNull()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
    const callback = lastCallback()
    app?.unmount(); app = undefined
    expect(mocks.unsubscribe).toHaveBeenCalledWith('witness_my', callback)
  })

  it('shows read-only original-witness PASS evidence inside the arbitration/final-court drawer without rendering the 4 submission inputs', async () => {
    mocks.useRealTaskTable = true
    const rechargeHash = 'a'.repeat(64)
    const referenceHash = 'b'.repeat(64)
    const courtCase = request({
      request_id: 'court-evidence-case',
      native_chain: 'btc',
      status: 'RECHARGE_ARBITRATION',
      arbitration_stage: 'ARBITRATION_FINAL_COURT',
      ballot_round: '9007199254740993',
      arbitrators: [wallet.address, 'b', 'c', 'd'],
      original_votes: [
        {
          request_id: 'court-evidence-case',
          witness_address: '0x1111111111111111111111111111111111111111',
          vote_type: 0,
          status: 'VOTE_PASS',
          recharge_block_height: '850000',
          recharge_block_hash: rechargeHash,
          reference_block_height: '850002',
          reference_block_hash: referenceHash,
        },
      ],
    })
    mocks.historyPage.mockResolvedValue({
      items: [{
        owner: wallet.address,
        request_id: 'court-evidence-case',
        native_chain: 'btc',
        native_tx_hash: '0xdeposit',
        token_address: 'BTC',
        amount: '100000000',
        create_height: 100,
        finalize_height: 0,
        roles: ['court'],
        stage: 'court',
        mine: 'todo',
        deadline_height: 10000,
      }],
      next_cursor: '',
      has_more: false,
      coverage: { version: 1, partial: false, complete_from_height: 1, generation: 1 },
    })
    mocks.historyDetail.mockResolvedValue(courtCase)
    mocks.fresh.mockResolvedValue([courtCase])

    const element = mount()
    await push({ witnesses: [witnessInfo({ status: 'WITNESS_ACTIVE' })], current_height: 200 })
    button(element, '查看详情').click()
    await flush()

    const drawer = element.querySelector('[role="dialog"]') as HTMLElement
    expect(drawer).not.toBeNull()
    const evidenceCard = drawer.querySelector('[data-testid="witness-pass-evidence"]') as HTMLElement
    expect(evidenceCard).not.toBeNull()
    expect(evidenceCard.textContent).toContain('原见证 PASS 外链证据')
    expect(evidenceCard.textContent).toContain('BTC · 目标 K=2')
    expect(evidenceCard.textContent).toContain('埋深 3 ≥ K=2')
    expect(evidenceCard.textContent).toContain('#850000')
    expect(evidenceCard.textContent).toContain('#850002')
    expect(evidenceCard.querySelector(`[title="${rechargeHash}"]`)).not.toBeNull()
    expect(evidenceCard.querySelector(`[title="${referenceHash}"]`)).not.toBeNull()

                                                                                          
    expect(drawer.querySelector('.evidence-box')).toBeNull()
    expect(drawer.querySelectorAll('[data-evidence-field]')).toHaveLength(0)

                                                                          
    button(drawer, '充值有效').click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, {
      type: 'arbitration_vote',
      challengeId: 'challenge-case',
      requestId: 'court-evidence-case',
      ballotRound: '9007199254740993',
      vote: 'PASS',
    })
  })
})

describe('Local20 witness miner panel', () => {
  beforeEach(() => {
    selectLocalWallet()
    mocks.rewardPage.mockResolvedValue({ owner: alice, items: [] })
  })

  it('shows the MetaMask registration form when the wallet address has no witness record', async () => {
    const element = mount(localNode)
    expect(mocks.subscribe).toHaveBeenCalledExactlyOnceWith('witness_my', { node: localNode, address: alice, summary_only: '1' }, expect.any(Function))
    expect(mocks.rewardPage).toHaveBeenCalledExactlyOnceWith(localNode, alice, { after: '', limit: 20 })
    await push({ address: alice, node: localNode, my_requests: [], witnesses: [], current_height: 200 })

    expect(element.textContent).not.toContain(zh.witnessMiner.connectFirst)
    expect(element.textContent).toContain(zh.witnessMiner.notRegistered)
    expect(element.textContent).toContain(zh.witnessMiner.registerTitle)
    expect(element.textContent).toContain(zh.witnessMiner.registerDesc)
    expect(element.querySelector<HTMLInputElement>('.stake-form .stake-input')?.disabled).toBe(false)
    const register = button(element, zh.witnessMiner.stakeRegister)
    expect(register.disabled).toBe(false)
    const hintId = register.getAttribute('aria-describedby')
    expect(hintId).toBeTruthy()
    expect(document.getElementById(hintId || '')?.textContent).toContain(zh.witnessMiner.localRegisterNote)
    expect(mocks.sendTransaction).not.toHaveBeenCalled()

    button(element, zh.witnessMiner.refresh).click()
    expect(mocks.refreshSubscription).toHaveBeenCalledExactlyOnceWith('witness_my', { node: localNode, address: alice, summary_only: '1' }, expect.any(Function))
  })

  it('shows admission while polling and announces registration only after a final successful receipt', async () => {
    const txID = '0x' + 'a'.repeat(64)
    mocks.registerWitness.mockResolvedValue({ txID, validUntilHeight: 260n })
    mocks.receipt.mockResolvedValueOnce({ tx_id: txID, error: 'receipt not found' })
      .mockResolvedValueOnce({ tx_id: txID, block_height: 201, status: 'SUCCEED' })
    const element = mount(localNode)
    await push({ address: alice, node: localNode, my_requests: [], witnesses: [], current_height: 200 })
    button(element, zh.witnessMiner.stakeRegister).click()
    await flush()
    expect(mocks.registerWitness).toHaveBeenCalledExactlyOnceWith(localNode, alice, '3200000000', expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
    expect(element.textContent).toContain(zh.witnessMiner.stakeAdmitted)
    expect(element.textContent).not.toContain(zh.witnessMiner.stakeConfirmed)
    expect(button(element, zh.witnessMiner.stakeRegister).disabled).toBe(true)
    await vi.advanceTimersByTimeAsync(2_000)
    await flush()
    expect(element.textContent).toContain(zh.witnessMiner.stakeConfirmed)
    expect(mocks.refreshSubscription).toHaveBeenCalledExactlyOnceWith('witness_my', { node: localNode, address: alice, summary_only: '1' }, expect.any(Function))
  })

  it('reports the failed execution of an admitted stake transaction', async () => {
    const txID = '0x' + 'b'.repeat(64)
    mocks.registerWitness.mockResolvedValue({ txID, validUntilHeight: 260n })
    mocks.receipt.mockResolvedValue({ tx_id: txID, block_height: 201, status: 'FAILED', error: 'insufficient available FB' })
    const element = mount(localNode)
    await push({ address: alice, node: localNode, my_requests: [], witnesses: [], current_height: 200 })
    button(element, zh.witnessMiner.stakeRegister).click()
    await flush()
    expect(element.textContent).toContain('insufficient available FB')
    expect(element.textContent).not.toContain(zh.witnessMiner.stakeConfirmed)
    expect(button(element, zh.witnessMiner.stakeRegister).disabled).toBe(false)
    expect(mocks.refreshSubscription).not.toHaveBeenCalled()
  })

  it('routes registered stake actions and exact-round votes through the connected wallet', async () => {
    mocks.rewardPage.mockResolvedValue({ owner: alice, items: [{ request_id: 'alice-credit', token_address: 'BTC', witness_reward_amount: '1', finalize_height: 200 }] })
    mocks.receipt.mockResolvedValue({ tx_id: 'signed-tx', block_height: 201, status: 'SUCCEED' })
    const element = mount(localNode)
    await push({
      address: alice, node: localNode, current_height: 200,
      witness_config: { unstake_lock_blocks: 20, min_stake_amount: '3200000000' },
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })],
      my_requests: [request({ arbitrators: [alice] })],
    })
    const statusCard = element.querySelector('.stake-card.registered')
    expect(element.querySelector('.notice.amber')).toBeNull()
    expect(statusCard?.textContent).toContain('ACTIVE')
    expect(statusCard?.textContent).toContain('32 FB')
    expect(element.querySelector('.req-list .req-card')?.textContent).toContain('recharge-case')
    expect(element.querySelector('.credit-rewards .req-card')?.textContent).toContain('alice-credit')
    const amount = element.querySelector<HTMLInputElement>('.stake-card.registered .stake-input')!
    amount.value = '33.12345678'
    amount.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    button(element, zh.witnessMiner.addStake).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenNthCalledWith(1, localNode, { type: 'witness_stake', op: 'ADD', amount: '3312345678' })
    expect(mocks.registerWitness).not.toHaveBeenCalled()

    button(element, zh.witnessMiner.arbApprove).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenNthCalledWith(2, localNode, { type: 'arbitration_vote', challengeId: 'challenge-case', requestId: 'recharge-case', ballotRound: '9007199254740993', vote: 'PASS' })

    button(element, zh.witnessMiner.unstake).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenNthCalledWith(3, localNode, { type: 'witness_stake', op: 'REMOVE', amount: '3200000000' })

    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice, active_case_count: 1 })],
      my_requests: [],
    })
    expect(element.querySelector('.stake-card.registered')?.textContent).toContain('UNSTAKING')
    expect(button(element, zh.witnessMiner.claimStake).disabled).toBe(true)
    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice })], my_requests: [],
    })
    expect(button(element, zh.witnessMiner.claimStake).disabled).toBe(false)
    button(element, zh.witnessMiner.claimStake).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenNthCalledWith(4, localNode, { type: 'witness_claim_stake' })
  })

  it('enforces the live per-addition minimum and separates admission from the final stake receipt', async () => {
    const element = mount(localNode)
    await push({
      address: alice, node: localNode, current_height: 200,
      witness_config: { min_stake_amount: '4050000000' },
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })], my_requests: [],
    })
    const input = element.querySelector<HTMLInputElement>('.stake-card.registered .stake-input')!
    expect(input.placeholder).toContain('40.5 FB')
    async function add(value: string) {
      input.value = value
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await flush()
      button(element, zh.witnessMiner.addStake).click()
      await flush()
    }
    await add('40.49')
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
    expect(element.querySelector('.tx-result.error')?.textContent).toContain('40.5 FB')

    mocks.receipt.mockResolvedValueOnce({ tx_id: 'signed-tx', error: 'receipt not found' })
      .mockResolvedValueOnce({ tx_id: 'signed-tx', block_height: 201, status: 'FAILED', error: 'insufficient available FB' })
    await add('40.5')
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, { type: 'witness_stake', op: 'ADD', amount: '4050000000' })
    expect(element.textContent).toContain(zh.witnessMiner.stakeAdmitted)
    expect(button(element, zh.witnessMiner.addStake).disabled).toBe(true)
    await vi.advanceTimersByTimeAsync(2_000)
    await flush()
    expect(element.querySelector('.tx-result.error')?.textContent).toContain('insufficient available FB')
    expect(element.textContent).not.toContain(zh.witnessMiner.stakeOperationConfirmed)
    expect(button(element, zh.witnessMiner.addStake).disabled).toBe(false)

    mocks.receipt.mockResolvedValueOnce({ tx_id: 'signed-tx', block_height: 202, status: 'SUCCEED' })
    await add('40.5')
    expect(element.textContent).toContain(zh.witnessMiner.stakeOperationConfirmed)
    expect(mocks.refreshSubscription).toHaveBeenCalledExactlyOnceWith('witness_my', { node: localNode, address: alice, summary_only: '1' }, expect.any(Function))
  })

  function fillEvidence(container: Element, fields: Partial<Record<'rechargeBlockHeight' | 'rechargeBlockHash' | 'referenceBlockHeight' | 'referenceBlockHash', string>>) {
    for (const [key, value] of Object.entries(fields)) {
      const input = container.querySelector<HTMLInputElement>(`[data-evidence-field="${key}"]`)
      if (!input) throw new Error(`Missing evidence input ${key}`)
      input.value = value ?? ''
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }
  }

  it('renders BTC evidence inputs and hints, blocks invalid PASS locally, and still lets FAIL submit with zero evidence', async () => {
    const element = mount(localNode)
    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })],
      my_requests: [request({ native_chain: 'btc', status: 'RECHARGE_VOTING', selected_witnesses: [alice], round: 3 })],
    })
    expect(element.querySelectorAll('[data-evidence-field]')).toHaveLength(4)
    expect(element.textContent).toContain('K = 2')
    expect(element.textContent).toContain('tip - 1')
    expect(element.textContent).toContain('10 FB')

                                                                            
    button(element, zh.witnessMiner.approve).click()
    await flush()
    expect(mocks.fresh).not.toHaveBeenCalled()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()
    expect(element.querySelector('.tx-result.error')?.textContent).toContain(zh.witnessMiner.evidenceErrMissing)

                                                                                    
    fillEvidence(element, {
      rechargeBlockHeight: '850000',
      rechargeBlockHash: 'A'.repeat(64),
      referenceBlockHeight: '850000',
      referenceBlockHash: 'b'.repeat(64),
    })
    await flush()
    expect(element.querySelector('.evidence-depth.warn')?.textContent).toContain('1')
    button(element, zh.witnessMiner.approve).click()
    await flush()
    expect(mocks.fresh).not.toHaveBeenCalled()
    expect(mocks.sendTransaction).not.toHaveBeenCalled()

                                                                                         
    button(element, zh.witnessMiner.reject).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, { type: 'witness_vote', requestId: 'recharge-case', round: 3, vote: 'FAIL' })
  })

  it('submits original-witness PASS with normalized 4 evidence fields, isolates drafts by request_id, and clears draft on success', async () => {
    const element = mount(localNode)
    const btcReq = request({ request_id: 'case-btc', native_chain: 'btc', status: 'RECHARGE_VOTING', selected_witnesses: [alice], round: 3 })
    const ethReq = request({ request_id: 'case-eth', native_chain: 'eth', status: 'RECHARGE_VOTING', selected_witnesses: [alice], round: 4 })
    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })],
      my_requests: [btcReq, ethReq],
    })
    const cards = element.querySelectorAll('.req-list .req-card')
    expect(cards).toHaveLength(2)
    const btcHash1 = '1'.repeat(64)
    const btcHash2 = '2'.repeat(64)
    fillEvidence(cards[0], {
      rechargeBlockHeight: ' 850000 ',
      rechargeBlockHash: ` ${btcHash1} `,
      referenceBlockHeight: ' 850001 ',
      referenceBlockHash: ` ${btcHash2} `,
    })
    fillEvidence(cards[1], { rechargeBlockHeight: '20000000' })
    await flush()

    expect(cards[0].querySelector('.evidence-depth.ok')?.textContent).toContain('2')
    expect(cards[1].querySelector<HTMLInputElement>('[data-evidence-field="rechargeBlockHeight"]')?.value).toBe('20000000')

    button(cards[0] as HTMLElement, zh.witnessMiner.approve).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, {
      type: 'witness_vote',
      requestId: 'case-btc',
      round: 3,
      vote: 'PASS',
      rechargeBlockHeight: '850000',
      rechargeBlockHash: btcHash1,
      referenceBlockHeight: '850001',
      referenceBlockHash: btcHash2,
    })
                                                                              
    expect(cards[0].querySelector<HTMLInputElement>('[data-evidence-field="rechargeBlockHeight"]')?.value).toBe('')
    expect(cards[1].querySelector<HTMLInputElement>('[data-evidence-field="rechargeBlockHeight"]')?.value).toBe('20000000')

                                                    
    selectLocalWallet(bob)
    await flush()
    selectLocalWallet(alice)
    await flush()
    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })],
      my_requests: [ethReq],
    })
    expect(element.querySelector<HTMLInputElement>('[data-evidence-field="rechargeBlockHeight"]')?.value).toBe('')
  })

  it('blocks original-witness PASS on an unsupported chain while keeping FAIL available', async () => {
    const element = mount(localNode)
    await push({
      address: alice, node: localNode, current_height: 200,
      witnesses: [witnessInfo({ address: alice, status: 'WITNESS_ACTIVE' })],
      my_requests: [request({ native_chain: 'doge', status: 'RECHARGE_VOTING', selected_witnesses: [alice], round: 2 })],
    })
    expect(element.querySelector('.evidence-unsupported')?.textContent).toContain('DOGE')
    expect(element.querySelectorAll('[data-evidence-field]')).toHaveLength(0)
    expect(button(element, zh.witnessMiner.approve).disabled).toBe(true)
    expect(button(element, zh.witnessMiner.reject).disabled).toBe(false)
    button(element, zh.witnessMiner.reject).click()
    await flush()
    expect(mocks.sendTransaction).toHaveBeenCalledExactlyOnceWith(localNode, { type: 'witness_vote', requestId: 'recharge-case', round: 2, vote: 'FAIL' })
  })

  it('clears the prior account and ignores late rewards and WebSocket data from other accounts or nodes', async () => {
    let finishAliceRewards: (value: unknown) => void = () => { throw new Error('Expected the first reward request') }
    mocks.rewardPage
      .mockImplementationOnce(() => new Promise(resolve => { finishAliceRewards = resolve }))
      .mockResolvedValueOnce({ owner: bob, items: [{ request_id: 'bob-credit', token_address: 'BTC', witness_reward_amount: '1', finalize_height: 200 }] })
    const element = mount(localNode)
    const aliceState = { witnesses: [witnessInfo({ address: alice })], my_requests: [request({ request_id: 'alice-task', arbitrators: [alice] })] }
    await push({ address: alice, node: localNode, ...aliceState })
    expect(element.textContent).toContain('alice-task')

    selectLocalWallet(bob)
    await flush()
    expect(mocks.subscribe).toHaveBeenLastCalledWith('witness_my', { node: localNode, address: bob, summary_only: '1' }, expect.any(Function))
    expect(element.textContent).not.toContain('alice-task')
    await push({ address: alice, node: localNode, ...aliceState })
    await push({ address: bob, node: '127.0.0.1:16001', my_requests: [request({ request_id: 'wrong-node-task' })] })
    lastCallback()({ my_requests: [request({ request_id: 'unscoped-task' })] })
    await flush()
    finishAliceRewards({ owner: alice, items: [{ request_id: 'alice-credit', token_address: 'BTC', witness_reward_amount: '1', finalize_height: 200 }] })
    await flush()
    expect(element.textContent).not.toContain('alice-task')
    expect(element.textContent).not.toContain('wrong-node-task')
    expect(element.textContent).not.toContain('unscoped-task')
    expect(element.textContent).not.toContain('alice-credit')

    await push({ address: bob, node: localNode, my_requests: [request({ request_id: 'bob-task', arbitrators: [bob] })], witnesses: [] })
    expect(element.textContent).toContain('bob-task')
    expect(element.textContent).toContain('bob-credit')
  })

  it.each(['wrong chain', 'non-Local20 node', 'remote backend'] as const)('does not request wallet data on a %s', async context => {
    if (context === 'wrong chain') selectLocalWallet(alice, '0x1')
    if (context === 'remote backend') setExplorer('https://remote.example')
    const element = mount(context === 'non-Local20 node' ? '127.0.0.1:16020' : localNode)
    await flush()
    expect(element.textContent).toContain(context === 'wrong chain' ? zh.witnessMiner.switchLocalNetwork : zh.witnessMiner.selectLocalNode)
    expect(mocks.subscribe).not.toHaveBeenCalled()
    expect(mocks.refreshSubscription).not.toHaveBeenCalled()
    expect(mocks.rewardPage).not.toHaveBeenCalled()
  })

  it('unsubscribes and clears wallet data when switching to a remote backend', async () => {
    const element = mount(localNode)
    const callback = lastCallback()
    const data = { address: alice, node: localNode, my_requests: [request({ arbitrators: [alice] })], witnesses: [] }
    await push(data)
    expect(element.textContent).toContain('recharge-case')

    setExplorer('https://remote.example')
    await flush()
    expect(mocks.unsubscribe).toHaveBeenCalledWith('witness_my', callback)
    expect(mocks.subscribe).toHaveBeenCalledTimes(1)
    expect(mocks.rewardPage).toHaveBeenCalledTimes(1)
    await push(data)
    expect(element.textContent).not.toContain('recharge-case')
  })

  it('lets the user refresh after a subscription times out', async () => {
    const element = mount(localNode)
    const refresh = button(element, zh.witnessMiner.refresh)
    expect(refresh.disabled).toBe(true)
    expect(mocks.createSubscriptionTimeout.mock.lastCall).toBeDefined()
    mocks.createSubscriptionTimeout.mock.lastCall![0]()
    await flush()
    expect(element.textContent).toContain(zh.witnessMiner.loadTimeout)
    expect(refresh.disabled).toBe(false)

    refresh.click()
    expect(mocks.refreshSubscription).toHaveBeenCalledExactlyOnceWith('witness_my', { node: localNode, address: alice, summary_only: '1' }, expect.any(Function))
    await push({ address: alice, node: localNode, my_requests: [], witnesses: [] })
    expect(element.textContent).toContain(zh.witnessMiner.notRegistered)
    expect(element.textContent).not.toContain(zh.witnessMiner.loadTimeout)
  })
})
