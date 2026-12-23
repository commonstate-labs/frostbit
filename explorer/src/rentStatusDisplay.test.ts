// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import zh from './locales/zh'
import type { AccountInfo, RentStatus } from './types'
import { enrichAsset } from './assetMetadata'
import { wallet } from './walletStore'
import AddressDetail from './components/AddressDetail.vue'
import ReferralPanel from './components/ReferralPanel.vue'

const walletState = wallet as { connected: boolean; address: string }

const mocks = vi.hoisted(() => ({
  subscribe: vi.fn(),
  unsubscribe: vi.fn(),
  fetchTxHistory: vi.fn(),
  fetchTokens: vi.fn(),
  fetchReferralHistory: vi.fn(),
}))

vi.mock('./walletStore', async () => {
  const { reactive } = await import('vue')
  return { wallet: reactive({ connected: true, address: '0xc7e29c0594b1829023ac1a2ba0fa9193e9e99aa2' }) }
})

vi.mock('./local20Wallet', () => ({
  local20WalletErrorMessage: (error: unknown) => String(error),
}))

vi.mock('./useWebSocket', () => ({
  subscribe: mocks.subscribe,
  unsubscribe: mocks.unsubscribe,
  createSubscriptionTimeout: () => ({ clear: vi.fn(), restart: vi.fn() }),
}))

vi.mock('./api', () => ({
  fetchTxHistory: mocks.fetchTxHistory,
  fetchTokens: mocks.fetchTokens,
  fetchReferralHistory: mocks.fetchReferralHistory,
}))

let app: App<Element> | undefined
let root: HTMLElement

async function flush() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

function rentStatus(overrides: Partial<RentStatus> = {}): RentStatus {
  return {
    owner: '0xc7e29c0594b1829023ac1a2ba0fa9193e9e99aa2',
    token: FB_ASSET_ID,
    managed: true,
    state: 'needs_funding',
    as_of_height: 100,
    current_height: 100,
    last_settled_height: 85,
    last_accrued_height: 90,
    expire_height: 100,
    nominal_fb: '900000000',
    effective_nominal_fb: '0',
    available_fb: '900000000',
    spendable_fb: '0',
    pending_rent_fb: '1000000000',
    unpaid_rent_fb: '100000000',
    required_funding_fb: '101000000',
    balance_buckets: '900000000',
    indexed_claims: '0',
    exempt_min: '1000000000',
    rent_per_block: '100',
    activation_fee: '1000000',
    recycle_account: '__rent_recycle_fund__',
    work: { next_action_height: 101, phase: 'funding' },
    ...overrides,
  }
}

function account(status: RentStatus): AccountInfo {
  return {
    address: '0xc7e29c0594b1829023ac1a2ba0fa9193e9e99aa2',
    exists: true,
    nonce: 3,
    balances: { [FB_ASSET_ID]: { balance: status.available_fb } },
    total_fb_asset: status.nominal_fb,
    rent_status: status,
    is_miner: false,
  }
}

function unmanagedAccount(): AccountInfo {
  const address = '0x1111111111111111111111111111111111111111'
  const status = rentStatus({
    owner: address,
    managed: false,
    state: 'unmanaged',
    nominal_fb: '0',
    available_fb: '0',
    pending_rent_fb: '0',
    unpaid_rent_fb: '0',
    required_funding_fb: '0',
    balance_buckets: '3899997992',
    last_settled_height: undefined,
    last_accrued_height: undefined,
    expire_height: undefined,
    work: undefined,
  })
  return {
    ...account(status),
    address,
    balances: { [FB_ASSET_ID]: { balance: '699997992', witness_locked_balance: '3200000000' } },
    total_fb_asset: '3899997992',
    fb_balance_buckets: '3899997992',
  }
}

function mount(component: any, props: Record<string, unknown>, locale: 'en' | 'zh' = 'en') {
  root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(component, props) })
  app.use(createI18n({ legacy: false, locale, messages: { en, zh } }))
  app.mount(root)
}

describe('lazy rent status display', () => {
  beforeEach(() => {
    mocks.subscribe.mockReset()
    mocks.unsubscribe.mockReset()
    mocks.fetchTxHistory.mockReset().mockResolvedValue({ txs: [], total_count: 0 })
    mocks.fetchTokens.mockReset()
    mocks.fetchReferralHistory.mockReset().mockResolvedValue({ records: [], has_more: false, next_cursor: '' })
    walletState.connected = true
    walletState.address = '0xc7e29c0594b1829023ac1a2ba0fa9193e9e99aa2'
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    root?.remove()
  })

  it('shows height-projected available, spendable, accrued, unpaid and required FB', async () => {
    const status = reactive(rentStatus())
    mount(AddressDetail, { account: account(status) })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Funding Deferred')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toContain('9')
    expect(root.querySelector('[data-testid="rent-spendable"]')?.textContent).toContain('0')
    expect(root.querySelector('[data-testid="rent-pending"]')?.textContent).toContain('10')
    expect(root.querySelector('[data-testid="rent-unpaid"]')?.textContent).toContain('1')
    expect(root.querySelector('[data-testid="rent-required"]')?.textContent).toContain('1.01')
    expect(root.querySelector('[data-testid="rent-as-of"]')?.textContent).toContain('#100')
    expect(root.textContent).toContain('Ledger Available FB (persisted)')
    expect(root.textContent).toContain('Projected Spendable FB (not settled)')
    expect(root.textContent).toContain('Rent Pending Settlement')
    expect(root.querySelector('[data-testid="rent-persisted-at"]')?.textContent).toContain('#90')

    status.last_accrued_height = undefined
    await flush()
    expect(root.querySelector('[data-testid="rent-persisted-at"]')?.textContent).toContain('#85')

    status.last_settled_height = undefined
    await flush()
    expect(root.querySelector('[data-testid="rent-persisted-at"]')?.textContent).toContain('Not established')

    status.state = 'renting'
    status.work = { next_action_height: 101, phase: 'sweep_claims' }
    await flush()
    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Sweeping')
  })

  it('uses the same projected amounts and bounded-work state on the referral page', async () => {
    mount(ReferralPanel, { node: 'node-1' })
    await flush()
    const call = mocks.subscribe.mock.calls.find(call => call[0] === 'referral')
    expect(call).toBeDefined()
    const push = call![2] as (data: unknown) => void
    push({ info: {}, address: { account: account(rentStatus({ state: 'renting', work: { next_action_height: 101, phase: 'sweep_balances' } })) } })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Sweeping')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toContain('9')
    expect(root.querySelector('[data-testid="rent-spendable"]')?.textContent).toContain('0')
    expect(root.querySelector('[data-testid="rent-pending"]')?.textContent).toContain('10')
    expect(root.querySelector('[data-testid="rent-unpaid"]')?.textContent).toContain('1')
    expect(root.querySelector('[data-testid="rent-required"]')?.textContent).toContain('1.01')
    expect(root.querySelector('[data-testid="rent-as-of"]')?.textContent).toContain('#100')
    expect(root.textContent).toContain('Account Rent Safety')
    expect(root.textContent).toContain('Ledger Available FB (persisted)')
    expect(root.textContent).toContain('Projected Spendable FB (as of height, not settled)')
    expect(root.textContent).toContain('Rent Pending Settlement')

    const primaryMetric = root.querySelector('.rent-metric.primary')
    expect(primaryMetric?.querySelector('[data-testid="rent-available"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="rent-available"] .flash-num')).not.toBeNull()
    expect(root.querySelector('[data-testid="rent-spendable"] .flash-num')).toBeNull()
    expect(root.querySelector('[data-testid="rent-pending"] .flash-num')).toBeNull()
    expect(root.textContent).toContain('only updates the projected spendable and pending rent amounts')
    expect(root.textContent).toContain('Pending rent settles when account funds move')
    expect(root.textContent).not.toMatch(/[\u4e00-\u9fff]/)
    expect(root.querySelector('.token-list')).toBeNull()
  })

  it('shows ledger amounts without rent projections for an unmanaged address', async () => {
    mount(AddressDetail, { account: unmanagedAccount() })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Unmanaged')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('6.99997992')
    expect(root.querySelector('[data-testid="rent-total"]')?.textContent).toBe('38.99997992')
    expect(root.querySelector('[data-testid="rent-spendable"]')).toBeNull()
    expect(root.querySelector('[data-testid="rent-pending"]')).toBeNull()
    expect(root.querySelector('[data-testid="rent-as-of"]')).toBeNull()
    expect(root.textContent).not.toContain('Rent Per Block')
    expect(root.textContent).not.toContain('Rent Exemption')
    expect(root.querySelector('.balance-grid')).not.toBeNull()
  })

  it('shows unmanaged Local20 ledger amounts and leaves token balances to My Assets', async () => {
    const info = unmanagedAccount()
    walletState.address = info.address
    mount(ReferralPanel, { node: 'node-1' })
    await flush()
    const call = mocks.subscribe.mock.calls.find(call => call[0] === 'referral')
    expect(call).toBeDefined()
    const push = call![2] as (data: unknown) => void
    push({ info: {}, address: { account: info } })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Unmanaged')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent?.trim()).toBe('6.99997992 FB')
    expect(root.querySelector('[data-testid="rent-total"]')?.textContent?.trim()).toBe('38.99997992 FB')
    expect(root.querySelector('[data-testid="rent-spendable"]')).toBeNull()
    expect(root.querySelector('[data-testid="rent-pending"]')).toBeNull()
    expect(root.querySelector('[data-testid="rent-as-of"]')).toBeNull()
    expect(root.textContent).not.toContain('Rent Per Block')
    expect(root.textContent).not.toContain('Rent Exemption')
    expect(root.textContent).not.toMatch(/[\u4e00-\u9fff]/)
    expect(root.querySelector('.token-list')).toBeNull()
  })

  it('shows an absent current account without a synthetic funding warning', async () => {
    const missing = { ...account(rentStatus()), exists: false }
    mount(AddressDetail, { account: missing })
    await flush()

    expect(root.querySelector('[data-testid="account-absent"]')?.textContent).toContain('Account Not Present')
    expect(root.textContent).toContain('Cleared / Not Present')
    expect(root.querySelector('[data-testid="rent-state"]')).toBeNull()
    expect(root.querySelector('[data-testid="rent-required"]')).toBeNull()
    expect(root.textContent).not.toContain('Needs Funding')
  })

  it('shows actual fund balances at each asset precision without user account status', async () => {
    const bridge = '0x0000000000000000000000000000000000000000000000000000000000000007'
    const issued = '0x' + '79'.repeat(32)
    const fund = unmanagedAccount()
    fund.address = '__rent_recycle_fund__'
    fund.account_kind = 'protocol'
    fund.balances = {
      ...fund.balances,
      [bridge]: { balance: '125000000000000000' },
      [issued]: { balance: '1234' },
    }
    mocks.fetchTokens.mockImplementation(async () => {
      const metadata = { version: 1, name: 'Sample', symbol: 'SMP', decimals: 3 }
      return { tokens: [enrichAsset({ address: issued, type: 'native', metadata })] }
    })
    mount(AddressDetail, { node: 'node-1', account: fund })
    await flush()

    expect(root.querySelector('h1')?.textContent).toBe('Rent recovery protocol account')
    expect(root.querySelector('[data-testid="rent-total"]')?.textContent).toBe('38.99997992 FB')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('6.99997992 FB')
    expect(mocks.fetchTokens.mock.calls.map(call => call[1].addresses)).toEqual([[issued]])
    const amounts = Array.from(root.querySelectorAll('.balance-card'), row => [
      row.querySelector('.token-name')?.textContent, row.querySelector('.b-amount')?.textContent,
    ])
    expect(amounts).toEqual([['FB', '6.99997992'], ['ARB.ETH', '0.125'], ['SMP', '1.234']])
    expect(root.textContent).not.toMatch(/Account Not Present|Cleared|Nonce|Is Miner|Rent Status/)
  })

  it('distinguishes an empty fund from missing data on older Explorer backends', async () => {
    const fund: AccountInfo = reactive({ address: '__rent_recycle_fund__', exists: false, nonce: 0, is_miner: false })
    mount(AddressDetail, { account: fund })
    await flush()
    expect(root.querySelector('[role="status"]')?.textContent).toContain('no balance data')
    expect(root.querySelector('[data-testid="rent-total"]')).toBeNull()
    expect(root.textContent).not.toContain('Account Not Present')

    Object.assign(fund, { account_kind: 'protocol', exists: true, total_fb_asset: '0' })
    await flush()
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('0 FB')
    expect(root.textContent).toContain('No token balances found')
    expect(root.querySelector('[role="status"]')).toBeNull()

    fund.balances_complete = false
    await flush()
    expect(root.querySelector('[role="status"]')?.textContent).toContain('asset list may be incomplete')
    expect(root.textContent).toContain('This query returned no asset entries')
    expect(root.textContent).not.toContain('No token balances found')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('0 FB')
    fund.total_fb_asset = '100000001'
    await flush()
    expect(root.querySelector('[data-testid="rent-total"]')?.textContent).toBe('1.00000001 FB')
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('—')

    fund.balances = { [FB_ASSET_ID]: { balance: '100000001' } }
    await flush()
    expect(root.querySelector('[data-testid="rent-available"]')?.textContent).toBe('1.00000001 FB')
    expect(root.querySelector('.balance-card .b-amount')?.textContent).toBe('1.00000001')
  })

  it('uses the same absent-state boundary on the connected-wallet page', async () => {
    mount(ReferralPanel, { node: 'node-1' })
    await flush()
    const call = mocks.subscribe.mock.calls.find(call => call[0] === 'referral')
    expect(call).toBeDefined()
    const push = call![2] as (data: unknown) => void
    push({ info: {}, address: { account: { ...account(rentStatus()), exists: false } } })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('Cleared / Not Present')
    expect(root.querySelector('[data-testid="account-absent"]')?.textContent).toContain('no live account state')
    expect(root.querySelector('[data-testid="rent-required"]')).toBeNull()
    expect(root.textContent).not.toContain('Required Funding')
    expect(root.textContent).not.toMatch(/[\u4e00-\u9fff]/)
  })

  it('renders Chinese rent copy on ReferralPanel and AddressDetail in zh locale', async () => {
    mount(ReferralPanel, { node: 'node-1' }, 'zh')
    await flush()
    const call = mocks.subscribe.mock.calls.find(call => call[0] === 'referral')
    expect(call).toBeDefined()
    ;(call![2] as (data: unknown) => void)({ info: {}, address: { account: account(rentStatus()) } })
    await flush()

    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('等待续办')
    expect(root.textContent).toContain('账户租金安全')
    expect(root.textContent).toContain('账面可用 FB（已落账）')
    expect(root.textContent).toContain('预计可花 FB（按查询高度，未落账）')
    expect(root.textContent).toContain('待结租 FB（未落账）')
    expect(root.textContent).toContain('未绑定')

    app?.unmount()
    app = undefined
    root?.remove()

    mount(AddressDetail, { account: account(rentStatus()) }, 'zh')
    await flush()
    expect(root.querySelector('[data-testid="rent-state"]')?.textContent).toContain('等待续办')
    expect(root.textContent).toContain('账面可用 FB（已落账）')
    expect(root.textContent).toContain('补租等待续办')
  })
})
