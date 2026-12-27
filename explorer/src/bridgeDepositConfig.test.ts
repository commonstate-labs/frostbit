// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import BridgePanel from './components/BridgePanel.vue'

const mocks = vi.hoisted(() => ({
  address: '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf',
  connected: true,
  policy: vi.fn(),
  availability: vi.fn(),
  fbExchange: vi.fn(),
  fetch: vi.fn(),
  directory: vi.fn(),
  token: vi.fn(),
  rewards: vi.fn(),
  history: vi.fn(),
  requests: vi.fn(),
  send: vi.fn(),
  emitProof: null as null | ((proof: unknown) => void),
  emitTracked: null as null | ((state: unknown) => void),
}))
vi.mock('./api', () => ({ fetchFBExchangeConfig: mocks.fbExchange, fetchBTCIsolationPolicy: mocks.policy, fetchDepositAddress: mocks.fetch, fetchFrostWithdrawAvailability: mocks.availability, fetchTokens: mocks.directory, fetchToken: mocks.token, fetchWithdrawResult: vi.fn(), fetchTxHistory: mocks.history, fetchWitnessRequests: mocks.requests, fetchRechargeRewards: mocks.rewards }))
vi.mock('./walletStore', () => ({ wallet: { get address() { return mocks.address }, get connected() { return mocks.connected } }, sendWalletTransaction: mocks.send, walletAvailable: () => true }))
vi.mock('./local20Wallet', () => ({ local20ChainId: '0xc3c8' }))
vi.mock('./explorerStore', () => ({ baseHttp: () => 'http://test' }))
vi.mock('./components/frost/WithdrawClaimPanel.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./components/frost/WithdrawAvailableBalance.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./components/frost/AccountDepositPanel.vue', () => ({
  default: {
    props: ['info', 'chain', 'receiver', 'token', 'amount', 'node', 'submittedId'],
    emits: ['proof', 'tracked'],
    setup(_props: unknown, { emit }: { emit: (e: string, v: unknown) => void }) {
      mocks.emitProof = (v: unknown) => emit('proof', v)
      mocks.emitTracked = (v: unknown) => emit('tracked', v)
      return () => h('div', { 'data-testid': 'mock-account-deposit' })
    },
  },
}))
let app: App<Element> | undefined
async function flush() { for (let i = 0; i < 10; i++) { await Promise.resolve(); await nextTick() } }
function mount(route: { node: string; initialRechargeAsset?: string } = { node: 'node-1' }) {
  const root = document.createElement('div')
  app = createApp({ render: () => h(BridgePanel, { ...route }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } })); app.mount(root)
  return root
}
function fetchButton(root: HTMLElement): HTMLButtonElement { return root.querySelector('.fetch-btn')! }
async function openReceiverInput(root: HTMLElement): Promise<HTMLInputElement> {
  const edit = root.querySelector<HTMLButtonElement>('[data-testid="edit-receiver-btn"]')
  if (edit) { edit.click(); await flush() }
  return root.querySelector<HTMLInputElement>('[data-testid="recharge-receiver-input"]')!
}
const oldResponse = { vault_id: 77, vault_pubkey: 'old-key', deposit_address: 'old-btc-address', script_pubkey: '' }
const ethNative = { address: 'ETH', type: 'bridged', symbol: 'ETH', decimals: 18, native_chain: 'ETH', native_contract: '' }
const ethUSDT = {
  address: '0x' + '1'.repeat(64), type: 'bridged', symbol: 'USDT', decimals: 6,
  native_chain: 'ETH', native_contract: '0x' + '1'.repeat(40),
}
const bnbUSDT = {
  ...ethUSDT, address: '0x' + '2'.repeat(64), native_chain: 'BNB',
  native_contract: '0x' + '2'.repeat(40),
}

describe('deposit configuration selection isolation', () => {
  beforeEach(() => {
    mocks.address = '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf'
    mocks.connected = true
    mocks.emitProof = null
    mocks.emitTracked = null
    mocks.policy.mockResolvedValue({ protocol_version: '1', active: false, index_ready: false, min_recharge_sats: '0', max_parts: 4096 })
    mocks.availability.mockReset().mockResolvedValue({ current_height: 0, estimated_block_seconds: 5, chains: [] })
    mocks.fbExchange.mockReset().mockResolvedValue({ enabled: false })
    mocks.fetch.mockReset()
    mocks.directory.mockReset().mockResolvedValue({ tokens: [] })
    mocks.token.mockReset()
    mocks.send.mockReset()
    localStorage.clear()
  })
  afterEach(() => { app?.unmount(); vi.useRealTimers(); vi.unstubAllGlobals() })

  it('preselects the exact ID from the directory and silently prepares its account-chain Vault once', async () => {
    mocks.directory.mockResolvedValue({ tokens: [ethUSDT, bnbUSDT] })
    mocks.fetch.mockResolvedValue({ ...oldResponse, vault_id: 3, vault_address: '0x' + '9'.repeat(40), deposit_version: 2 })
    const root = mount({ node: 'node-1', initialRechargeAsset: bnbUSDT.address })
    expect(root.querySelector('.fetch-btn')).toBeNull()
    expect(root.querySelector('[data-testid="btc-min-recharge"]')).toBeNull()
    expect(mocks.fetch).not.toHaveBeenCalled()
    await flush()
    expect(root.querySelector('select')?.value).toBe(bnbUSDT.address)
    expect(root.querySelector('.asset-current')?.textContent).toContain('BNB')
    expect(mocks.token).not.toHaveBeenCalled()
    expect(mocks.fetch).toHaveBeenCalledExactlyOnceWith('node-1', 'BNB', mocks.address)
    expect(root.querySelector('[data-testid="mock-account-deposit"]')).toBeTruthy()
    expect(root.querySelector<HTMLDetailsElement>('[data-testid="recharge-advanced"]')?.open).toBe(false)
  })

  it('loads one missing token by exact ID without premature Vault fetch and reuses cache across tab switches', async () => {
    mocks.directory.mockResolvedValue({ tokens: [ethUSDT] })
    let finish!: (value: unknown) => void
    mocks.token.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    mocks.fetch.mockResolvedValue({ ...oldResponse, vault_id: 4, vault_address: '0x' + '8'.repeat(40), deposit_version: 2 })
    const root = mount({ node: 'node-1', initialRechargeAsset: bnbUSDT.address })
    await flush()
    expect(mocks.token).toHaveBeenCalledExactlyOnceWith('node-1', bnbUSDT.address, { includeNetwork: false, signal: expect.any(AbortSignal) })
    expect(root.textContent).toContain(en.bridge.rechargeAssetLoading)
    expect(mocks.fetch).not.toHaveBeenCalled()
    finish({ token: bnbUSDT }); await flush()
    expect(root.querySelector('select')?.value).toBe(bnbUSDT.address)
    expect(mocks.fetch).toHaveBeenCalledExactlyOnceWith('node-1', 'BNB', mocks.address)
    const tabs = root.querySelectorAll<HTMLButtonElement>('.mode-btn')
    tabs[1].click(); await flush()
    tabs[0].click(); await flush()
    expect(root.querySelector('select')?.value).toBe(bnbUSDT.address)
    expect(mocks.token).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
  })

  it('fails closed for an unavailable asset and allows explicit manual selection', async () => {
    mocks.directory.mockRejectedValue(new Error('Directory unavailable'))
    mocks.token.mockResolvedValue({ token: ethUSDT })
    const route = reactive({ node: 'node-1', initialRechargeAsset: bnbUSDT.address })
    const root = mount(route); await flush()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain(en.bridge.rechargeAssetUnavailable)
    expect(root.querySelector('a[href="/bridge"]')?.textContent).toBe(en.bridge.rechargeChooseAsset)
    expect(root.querySelector('.fetch-btn')).toBeNull()
    expect(root.querySelector('[data-testid="btc-min-recharge"]')).toBeNull()
    expect(mocks.fetch).not.toHaveBeenCalled()
    route.initialRechargeAsset = ''; await flush()
    expect(fetchButton(root)).toBeTruthy()
  })

  it('uses a verified point lookup when the directory is unavailable and auto-prepares the account Vault', async () => {
    mocks.directory.mockRejectedValue(new Error('Directory unavailable'))
    mocks.token.mockResolvedValue({ token: bnbUSDT })
    mocks.fetch.mockResolvedValue({ ...oldResponse, vault_id: 5, vault_address: '0x' + '7'.repeat(40), deposit_version: 2 })
    const root = mount({ node: 'node-1', initialRechargeAsset: bnbUSDT.address }); await flush()
    expect(root.querySelector('select')?.value).toBe(bnbUSDT.address)
    expect(mocks.token).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).toHaveBeenCalledExactlyOnceWith('node-1', 'BNB', mocks.address)
    expect(root.querySelector('[data-testid="mock-account-deposit"]')).toBeTruthy()
  })

  it('ignores a token lookup that returns after the selected node and route change', async () => {
    let finish!: (value: unknown) => void
    mocks.directory.mockResolvedValueOnce({ tokens: [] }).mockResolvedValueOnce({ tokens: [ethUSDT] })
    mocks.token.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    mocks.fetch.mockResolvedValue({ ...oldResponse, vault_id: 6, vault_address: '0x' + '6'.repeat(40), deposit_version: 2 })
    const route = reactive({ node: 'node-1', initialRechargeAsset: bnbUSDT.address })
    const root = mount(route); await flush()
    const oldSignal = mocks.token.mock.calls[0][2].signal as AbortSignal
    route.node = 'node-2'
    route.initialRechargeAsset = ethUSDT.address
    await flush()
    expect(oldSignal.aborted).toBe(true)
    finish({ token: bnbUSDT }); await flush()
    expect(root.querySelector('select')?.value).toBe(ethUSDT.address)
    expect(mocks.token).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).toHaveBeenCalledExactlyOnceWith('node-2', 'ETH', mocks.address)
  })

  it('never auto-fetches BTC or when wallet is disconnected', async () => {
    mocks.directory.mockResolvedValue({ tokens: [ethNative, bnbUSDT] })
    mocks.connected = false
    const root = mount(); await flush()
    expect(mocks.fetch).not.toHaveBeenCalled()
    expect(root.querySelector('[data-testid="mock-account-deposit"]')).toBeNull()
    app?.unmount()

    mocks.connected = true
    mocks.directory.mockResolvedValue({ tokens: [] })
    const btcRoot = mount(); await flush()
    expect(mocks.fetch).not.toHaveBeenCalled()
    expect(fetchButton(btcRoot)).toBeTruthy()
  })

  it('reuses account Vault across same-chain tokens, amount/receiver edits, and 15s cross-chain cache', async () => {
    vi.useFakeTimers()
    mocks.directory.mockResolvedValue({ tokens: [ethNative, ethUSDT, bnbUSDT] })
    mocks.fetch
      .mockResolvedValueOnce({ ...oldResponse, vault_id: 1, vault_address: '0x' + 'a'.repeat(40), deposit_version: 2 })
      .mockResolvedValueOnce({ ...oldResponse, vault_id: 2, vault_address: '0x' + 'b'.repeat(40), deposit_version: 2 })
    const root = mount(); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).toHaveBeenLastCalledWith('node-1', 'ETH', mocks.address)

                                                       
    const select = root.querySelector('select')!
    select.value = ethUSDT.address; select.dispatchEvent(new Event('change')); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(1)

                                                                                                  
    const amount = root.querySelector<HTMLInputElement>('#bridge-recharge-amount')!
    amount.value = '1'; amount.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    expect(root.querySelector('[data-testid="recharge-auto-summary"]')?.textContent).toContain('0.9998')
    const receiverInput = await openReceiverInput(root)
    receiverInput.value = 'not-a-valid-address'; receiverInput.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    expect(root.textContent).toContain(en.bridge.invalidReceiver)
    expect(root.querySelector('[data-testid="mock-account-deposit"]')).toBeTruthy()
    expect(mocks.fetch).toHaveBeenCalledTimes(1)

                                                                                  
    select.value = bnbUSDT.address; select.dispatchEvent(new Event('change')); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
    select.value = ethNative.address; select.dispatchEvent(new Event('change')); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
    expect(root.querySelector('[data-testid="recharge-advanced"]')?.textContent).toContain('Vault #1')
  })

  it('ignores an old-chain response and keeps the newer account-chain request loading', async () => {
    let old!: (value: unknown) => void, fresh!: (value: unknown) => void
    mocks.fetch.mockImplementationOnce(() => new Promise(resolve => { old = resolve })).mockImplementationOnce(() => new Promise(resolve => { fresh = resolve }))
    const root = mount(); await flush()
    fetchButton(root).click(); await flush()
    const select = root.querySelector('select')!
    select.value = 'ETH'; select.dispatchEvent(new Event('change')); await flush()
    old(oldResponse); await flush()
    expect(root.textContent).not.toContain('old-btc-address')
    expect(root.textContent).not.toContain('Vault #77')
    expect(root.textContent).toContain(en.bridge.vaultPreparing)
    fresh({ ...oldResponse, vault_id: 2, vault_pubkey: 'new-key', deposit_address: '', vault_address: 'new-vault', deposit_version: 2 }); await flush()
    const advanced = root.querySelector<HTMLDetailsElement>('[data-testid="recharge-advanced"]')!
    expect(advanced.open).toBe(false)
    expect(advanced.textContent).toContain('Vault #2')
    expect(advanced.textContent).toContain('Deposit and withdrawal vault')
    expect(advanced.textContent).toContain('new-vault')
    expect(root.textContent).not.toContain('Deposit entry')
  })

  it('disables manual account fallback when automatic tracking already discovered a DEX request', async () => {
    mocks.directory.mockResolvedValue({ tokens: [ethNative] })
    mocks.fetch.mockResolvedValue({ ...oldResponse, vault_id: 1, vault_address: '0x' + 'a'.repeat(40), deposit_version: 2 })
    const root = mount(); await flush()
    mocks.emitProof?.({ intent: { protocol: 2, chain: 'ETH', chainID: '1', dexChainID: '51025', vault: '0x' + 'a'.repeat(40), vaultID: 1, token: '0x' + '0'.repeat(40), receiver: mocks.address, amount: '1000000000000000000' }, hash: '0x' + 'aa'.repeat(32), eventIndex: 0, amount: '1000000000000000000' })
    await flush()
    const manualBtn = root.querySelector<HTMLButtonElement>('[data-testid="recharge-advanced"] button.submit-btn.green')!
    expect(manualBtn.disabled).toBe(false)
    mocks.emitTracked?.({ requestID: 'auto-req-1', status: 'RECHARGE_VOTING', credited: false })
    await flush()
    expect(manualBtn.disabled).toBe(true)
    expect(root.querySelector('[data-testid="manual-already-submitted"]')?.textContent).toContain('auto-req-1')
  })

  it('drops a BTC request when the receiver is edited before it returns', async () => {
    let finish!: (value: unknown) => void
    mocks.fetch.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const root = mount(); await flush()
    fetchButton(root).click(); await flush()
    const receiverInput = await openReceiverInput(root)
    receiverInput.value = 'another-receiver'; receiverInput.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    finish(oldResponse); await flush()
    expect(root.querySelector('.vault-card')).toBeNull()
  })

  it('shows the custom contract before Vault preparation without editable symbol or decimals fields', async () => {
    mocks.connected = false
    const root = mount(); await flush()
    const select = root.querySelector('select')!
    select.value = 'ETH'; select.dispatchEvent(new Event('change')); await flush()
    const labels = Array.from(root.querySelectorAll('label')).map(label => label.textContent?.trim())
    expect(labels.some(label => label?.startsWith('Contract address'))).toBe(true)
    expect(labels).not.toContain('Symbol')
    expect(labels).not.toContain('Decimals')
    expect(root.querySelector('.vault-card')).toBeNull()
  })

  it('preloads the launch witness fee and rejects a request below 0.01 FB', async () => {
    mocks.send.mockResolvedValue({ txId: 'request-1' })
    const alert = vi.fn()
    vi.stubGlobal('alert', alert)
    mocks.fetch.mockResolvedValue({ ...oldResponse, watch_registered: false })
    const root = mount(); await flush()
    fetchButton(root).click(); await flush()
    expect(root.querySelector<HTMLDetailsElement>('[data-testid="btc-manual-fallback"]')?.open).toBe(true)
    expect(root.querySelector<HTMLDetailsElement>('[data-testid="btc-verify-advanced"]')?.open).toBe(false)
    const fee = root.querySelector<HTMLInputElement>('input[placeholder="0.01"]')!
    expect(fee.value).toBe('0.01')
    expect(root.textContent).toContain('10 FB bond')
    expect(root.textContent).toContain('receiver gets gross minus both rewards')
    const fields = root.querySelectorAll<HTMLInputElement>('.field-row input')
    const hash = Array.from(fields).find(field => field.placeholder.includes('txid'))!
    hash.value = '1'.repeat(64); hash.dispatchEvent(new Event('input', { bubbles: true }))
    const amount = root.querySelector<HTMLInputElement>('input[placeholder="0.001"]')!
    amount.value = '1'; amount.dispatchEvent(new Event('input', { bubbles: true }))
    fee.value = '0.00999999'; fee.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    root.querySelector<HTMLButtonElement>('button.submit-btn.green')!.click(); await flush()
    expect(mocks.send).not.toHaveBeenCalled()
    expect(alert).toHaveBeenCalledWith(expect.stringContaining('at least 0.01 FB'))

    fee.value = '0.01'; fee.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    root.querySelector<HTMLButtonElement>('button.submit-btn.green')!.click(); await flush()
    expect(mocks.send).toHaveBeenCalledWith('node-1', expect.objectContaining({ rechargeFee: '1000000' }))
    expect(root.textContent).toContain('receiver net 0.9998 BTC')
  })

  it('keeps BTC verification and manual fallback collapsed for a watched BTC deposit', async () => {
    mocks.fetch.mockResolvedValue({ ...oldResponse, watch_registered: true })
    const root = mount(); await flush()
    fetchButton(root).click(); await flush()
    expect(root.querySelector<HTMLDetailsElement>('[data-testid="btc-verify-advanced"]')?.open).toBe(false)
    expect(root.querySelector<HTMLDetailsElement>('[data-testid="btc-manual-fallback"]')?.open).toBe(false)
    expect(root.textContent).toContain('reward goes to the operator')
  })

  it('warns before a BTC transfer and blocks a below-minimum per-output recharge after v3 activation', async () => {
    mocks.policy.mockResolvedValue({ protocol_version: '3', active: true, index_ready: true, min_recharge_sats: '100000', max_parts: 4096 })
    mocks.fetch.mockResolvedValue({ ...oldResponse, watch_registered: false })
    vi.stubGlobal('alert', vi.fn())
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="btc-min-recharge"]')?.textContent).toContain('Check before sending BTC')
    expect(root.querySelector('.vault-card')).toBeNull()
    fetchButton(root).click(); await flush()
    const amount = root.querySelector<HTMLInputElement>('input[placeholder="0.001"]')!
    const hash = Array.from(root.querySelectorAll<HTMLInputElement>('input')).find(field => field.placeholder.includes('txid'))!
    hash.value = '1'.repeat(64); hash.dispatchEvent(new Event('input', { bubbles: true }))
    amount.value = '0.00099999'; amount.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    root.querySelector<HTMLButtonElement>('button.submit-btn.green')!.click(); await flush()
    expect(mocks.send).not.toHaveBeenCalled()
    expect(root.textContent).toContain('Minimum 0.001 BTC per output')
  })

  it('uses the selected 0x account as the Local20 BTC deposit receiver', async () => {
    mocks.address = `0x${'ab'.repeat(20)}`
    mocks.fetch.mockResolvedValue(oldResponse)
    const root = mount(); await flush()
    fetchButton(root).click(); await flush()
    expect(mocks.fetch).toHaveBeenCalledExactlyOnceWith('node-1', 'BTC', mocks.address)
    const receiver = await openReceiverInput(root)
    receiver.value = mocks.address.replace('ab', 'AB')
    receiver.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    fetchButton(root).click(); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
    expect(root.textContent).toContain(en.bridge.invalidReceiver)
    receiver.value = '0x7E5F4552091A69125d5DfCb7b8C2659029395Bdf'
    receiver.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    fetchButton(root).click(); await flush()
    expect(mocks.fetch).toHaveBeenLastCalledWith('node-1', 'BTC', '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf')
  })

  it('loads 20 history rewards in one batch and sums all roles for this account', async () => {
    const ids = Array.from({ length: 20 }, (_, i) => `request-${i}`)
    mocks.history.mockResolvedValue({ total_count: 20, txs: ids.map(tx_id => ({ tx_id, tx_type: 'WitnessRequest', status: 'SUCCESS', height: 10 })) })
    mocks.requests.mockResolvedValue([{ request_id: 'request-0', status: 'RECHARGE_FINALIZED', economics_policy: 1, amount: '100000000', gross_amount: '100000000', token_address: 'BTC', receiver_address: '0x631592fc1e9fe6cdee46741cc8699138b518e3a5' }])
    mocks.rewards.mockResolvedValue({ owner: '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf', items: [{ request_id: 'request-0', token_address: 'BTC', receiver_net_amount: '99980000', requester_reward_amount: '10000', witness_reward_amount: '10000', finalize_height: 20 }], missing_request_ids: ids.slice(1) })
    const root = mount(); await flush()
    Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('History'))!.click()
    await flush()
    expect(mocks.rewards).toHaveBeenCalledTimes(1)
    expect(mocks.rewards).toHaveBeenCalledWith('node-1', '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf', { requestIDs: ids })
    expect(root.textContent).toContain('Receiver net credit')
    expect(root.textContent).toContain('Request submitter reward')
    expect(root.textContent).toContain('Eligible witness reward')
    expect(root.textContent).toContain('Total credited to this account')
    expect(root.textContent).toContain('missing records do not mean zero rewards')
  })

  it('shows canonical zero only for a finalized tiny submitter payout and keeps other missing records unknown', async () => {
    const owner = '0x7e5f4552091a69125d5dfcb7b8c2659029395bdf'
    const ids = ['tiny-pass', 'large-pass', 'failed']
    mocks.history.mockResolvedValue({ total_count: 3, txs: ids.map(tx_id => ({ tx_id, tx_type: 'WitnessRequest', status: 'SUCCESS', height: 10 })) })
    mocks.requests.mockResolvedValue([
      { request_id: 'tiny-pass', native_chain: 'BTC', status: 'RECHARGE_FINALIZED', economics_policy: 1, amount: '9999', gross_amount: '9999', requester_reward_amount: '0', token_address: 'BTC', requester_address: owner, receiver_address: '0x631592fc1e9fe6cdee46741cc8699138b518e3a5' },
      { request_id: 'large-pass', native_chain: 'BTC', status: 'RECHARGE_FINALIZED', economics_policy: 1, amount: '100000', gross_amount: '100000', requester_reward_amount: '10', token_address: 'BTC', requester_address: owner, receiver_address: '0x631592fc1e9fe6cdee46741cc8699138b518e3a5' },
      { request_id: 'failed', native_chain: 'BTC', status: 'RECHARGE_REJECTED', economics_policy: 1, amount: '9999', gross_amount: '9999', requester_reward_amount: '0', token_address: 'BTC', requester_address: owner, receiver_address: '0x631592fc1e9fe6cdee46741cc8699138b518e3a5' },
    ])
    mocks.rewards.mockResolvedValue({ owner, items: [], missing_request_ids: ids })
    const root = mount(); await flush()
    Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('History'))!.click()
    await flush()
    expect(root.textContent).toContain('submitter reward 0; zero payout has no owner attribution record')
    expect(root.textContent).toContain('missing records do not mean zero rewards')
    expect(root.textContent).toContain('Final FAIL: no successful-deposit reward')

    mocks.rewards.mockRejectedValue(new Error('cold KV unavailable'))
    Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('Refresh'))!.click()
    await flush()
    expect(root.textContent).toContain('Final FAIL: no successful-deposit reward')
    expect(root.textContent).toContain('Reward attribution lookup failed')
    expect(root.textContent).not.toContain('zero payout has no owner attribution record')
  })

  it('shows expected witness draw height and remaining blocks in history for pending selection and hides it on finalized requests', async () => {
    mocks.availability.mockResolvedValue({ current_height: 5146, estimated_block_seconds: 5, chains: [] })
    mocks.history.mockResolvedValue({
      total_count: 2,
      txs: [
        { tx_id: 'req-pending', tx_type: 'WitnessRequest', status: 'SUCCESS', height: 5144 },
        { tx_id: 'req-done', tx_type: 'WitnessRequest', status: 'SUCCESS', height: 5100 },
      ],
    })
    mocks.requests.mockResolvedValue([
      { request_id: 'req-pending', native_chain: 'ETH', status: 'RECHARGE_PENDING_SELECTION', amount: '1000', gross_amount: '1000', token_address: 'ETH', selection_height: 5150, selection_ready_height: 5152, receiver_address: mocks.address },
      { request_id: 'req-done', native_chain: 'ETH', status: 'RECHARGE_FINALIZED', amount: '1000', gross_amount: '1000', token_address: 'ETH', selection_height: 5106, selection_ready_height: 5108, receiver_address: mocks.address },
    ])
    mocks.rewards.mockResolvedValue({ owner: mocks.address, items: [], missing_request_ids: ['req-pending', 'req-done'] })
    const root = mount(); await flush()
    Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('History'))!.click()
    await flush()
    const stages = root.querySelectorAll('[data-testid="history-recharge-stage"]')
    expect(stages.length).toBe(1)
    expect(stages[0]?.textContent).toContain('Witnesses scheduled at block #5152 (current #5146, 6 blocks left)')
    expect(root.textContent).toContain(en.bridge.rewardPending)
  })

  it('opens deposit status page on history WitnessRequest row click and opens tx modal from the witness tx button', async () => {
    const selected: string[] = []
    mocks.history.mockResolvedValue({
      total_count: 1,
      txs: [{ tx_id: 'req-click-1', tx_type: 'WitnessRequest', status: 'SUCCESS', height: 100 }],
    })
    mocks.requests.mockResolvedValue([{ request_id: 'req-click-1', native_chain: 'ETH', status: 'RECHARGE_VOTING', amount: '1000', gross_amount: '1000', token_address: 'ETH', receiver_address: mocks.address }])
    mocks.rewards.mockResolvedValue({ owner: mocks.address, items: [], missing_request_ids: ['req-click-1'] })
    history.replaceState(null, '', '/bridge')
    const root = document.createElement('div')
    app = createApp({ render: () => h(BridgePanel, { node: 'node-1', onSelectTx: (id: string) => selected.push(id) }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } })); app.mount(root)
    await flush()
    Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('History'))!.click()
    await flush()

    const witnessBtn = root.querySelector<HTMLButtonElement>('[data-testid="history-witness-tx-btn"]')!
    expect(witnessBtn.textContent?.trim()).toBe('View witness request tx')
    witnessBtn.click(); await flush()
    expect(selected).toEqual(['req-click-1'])
    expect(window.location.pathname).toBe('/bridge')

    root.querySelector<HTMLElement>('.history-row')!.click(); await flush()
    expect(window.location.pathname + window.location.search).toBe('/bridge/deposit?request_id=req-click-1&node=node-1')
    expect(selected).toEqual(['req-click-1'])
  })
})
