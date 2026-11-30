// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import MinerStatusPanel from './components/MinerStatusPanel.vue'
import { explorerStore } from './explorerStore'
import { formatMinerFB, type MinerLifecycleStatus, type MinerListResponse } from './minerLifecycle'

const mocks = vi.hoisted(() => ({ fetchStatus: vi.fn(), fetchList: vi.fn(), earnings: vi.fn() }))
vi.mock('./minerLifecycle', async original => ({
  ...(await original<object>()),
  fetchMinerLifecycle: mocks.fetchStatus,
  fetchMinerList: mocks.fetchList,
}))
vi.mock('./minerEarnings', async original => ({ ...(await original<object>()), fetchMinerEarnings: mocks.earnings }))

const address = `0x${'ab'.repeat(20)}`
const other = `0x${'cd'.repeat(20)}`
const txID = `0x${'ef'.repeat(32)}`

function statusFixture(overrides: Partial<MinerLifecycleStatus> = {}): MinerLifecycleStatus {
  return {
    schema_version: 1, chain_id: '50120', address, node_address: address, observed_height: '9007199254740993123', observed_block_id: 'block-id', consistent: true,
    account: { exists: true, is_miner: false, endpoint: 'node-a', reward_address: address, finalized_nonce: '9007199254740993124', miner_locked: '3200000000' },
    liveness: { state: 'frozen', join_height: '4', exit_height: '576', kicked: false },
    exit: { phase: 'exit_pending', exit_height: '576', earliest_release_height: '676', remaining_freeze_blocks: '100', blockers: [{ code: 'freeze', message: 'freeze' }] },
    custody: { complete: true, duties: [] }, pending: { available: true, next_nonce: '9007199254740993124', finalized_nonce: '9007199254740993124', count: 0, full: false },
    mining_and_custody_clear: true, other_roles_checked: false, warnings: [], ...overrides,
  }
}

function listFixture(overrides: Partial<MinerListResponse> = {}): MinerListResponse {
  return {
    schema_version: 1, chain_id: '50120', node_address: address, observed_height: '1200', observed_block_id: 'block-1200',
    consistent: true, state: 'all', has_more: true, scan_truncated: false, next_cursor: 'cursor-2',
    network: { active_count: 18, probation_count: 2, exiting_count: 1, processed_height: '1200' },
    items: [
      { address, state: 'active', is_miner: true, miner_locked: '100000000000', join_height: '10', exit_height: '0', kicked: false, endpoint: '198.51.100.1:19001', custody_duty_count: 2, has_custody_duty: true },
      { address: other, state: 'exiting', is_miner: false, miner_locked: '3200000000', join_height: '5', exit_height: '1180', kicked: true, endpoint: '198.51.100.2:19001', custody_duty_count: 0, has_custody_duty: false },
    ],
    ...overrides,
  }
}

let app: App | undefined
let root: HTMLDivElement
async function flush() { for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() } }
function setHash(hash: string) { history.replaceState(null, '', `http://localhost:3000/${hash}`); window.dispatchEvent(new Event('hashchange')) }
async function mount(hash = '#miner_status', nodes = ['node-a', 'node-b']) {
  setHash(hash)
  root = document.createElement('div'); document.body.append(root)
  app = createApp(MinerStatusPanel, { nodes })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en: {} } }))
  app.mount(root); await flush()
}
async function input(testID: string, value: string) {
  const el = root.querySelector(`[data-testid="${testID}"]`) as HTMLInputElement
  el.value = value; el.dispatchEvent(new Event('input', { bubbles: true })); await flush()
}

beforeEach(() => {
  vi.useFakeTimers()
  mocks.fetchStatus.mockReset(); mocks.fetchStatus.mockResolvedValue(statusFixture())
  mocks.fetchList.mockReset(); mocks.fetchList.mockResolvedValue(listFixture())
  mocks.earnings.mockReset(); mocks.earnings.mockRejectedValue(new Error('Index not ready'))
  explorerStore.current = ''
})
afterEach(() => { app?.unmount(); app = undefined; root?.remove(); vi.useRealTimers(); vi.restoreAllMocks(); explorerStore.current = '' })

describe('miners directory and detail panel', () => {
  it('renders the network miner directory with filters, cursor pagination, and doc link without CLI guides', async () => {
    await mount('#miner_status')
    expect(mocks.fetchList).toHaveBeenCalledTimes(1)
    expect(mocks.fetchStatus).not.toHaveBeenCalled()
    expect(root.querySelector('[data-testid="miners-height"]')?.textContent).toBe('1200')
    expect(root.querySelector('[data-testid="miners-active"]')?.textContent).toBe('18')
    expect(root.querySelector('[data-testid="miners-probation"]')?.textContent).toBe('2')
    expect(root.querySelector('[data-testid="miners-exiting"]')?.textContent).toBe('1')
    expect(root.querySelectorAll('[data-testid="miner-list-row"]')).toHaveLength(2)
    expect(root.textContent).toContain('2 vault(s)')
    expect(root.textContent).toContain('Exiting (removed)')
    expect(root.querySelector('[data-testid="become-miner-link"]')?.getAttribute('href')).toBe('#docs_center/node-mining-deploy-join')
    expect(root.querySelector('[data-testid="miner-cli-guide"]')).toBeNull()
    expect(root.textContent).not.toContain('sudo ./frostbit-node')

                                             
    await vi.advanceTimersByTimeAsync(15_000)
    expect(mocks.fetchList).toHaveBeenCalledTimes(1)

                                                                
    mocks.fetchList.mockResolvedValueOnce(listFixture({ state: 'probation', scan_truncated: true, items: [] }))
    ;(root.querySelector('[data-testid="filter-probation"]') as HTMLButtonElement).click(); await flush()
    expect(mocks.fetchList).toHaveBeenLastCalledWith('node-a', { state: 'probation', limit: 25, cursor: undefined, signal: expect.any(AbortSignal) })
    expect(root.querySelector('[data-testid="scan-truncated-note"]')).not.toBeNull()

                                     
    mocks.fetchList.mockResolvedValueOnce(listFixture({ state: 'probation', has_more: false, next_cursor: '' }))
    ;(root.querySelector('[data-testid="miner-next"]') as HTMLButtonElement).click(); await flush()
    expect(mocks.fetchList).toHaveBeenLastCalledWith('node-a', { state: 'probation', limit: 25, cursor: 'cursor-2', signal: expect.any(AbortSignal) })
    ;(root.querySelector('[data-testid="miner-prev"]') as HTMLButtonElement).click(); await flush()
    expect(mocks.fetchList).toHaveBeenLastCalledWith('node-a', { state: 'probation', limit: 25, cursor: undefined, signal: expect.any(AbortSignal) })
  })

  it('validates direct address lookup and navigates to detail view and back', async () => {
    await mount('#miner_status')
    await input('miner-address', '0xBAD')
    ;(root.querySelector('[data-testid="miner-search-submit"]') as HTMLButtonElement).click(); await flush()
    expect(root.textContent).toContain('lowercase 0x')
    expect(mocks.fetchStatus).not.toHaveBeenCalled()

    await input('miner-address', address)
    ;(root.querySelector('[data-testid="miner-search-submit"]') as HTMLButtonElement).click()
    window.dispatchEvent(new Event('hashchange')); await flush()
    expect(window.location.hash).toBe(`#miner_status/${address}`)
    expect(mocks.fetchStatus).toHaveBeenCalledWith('node-a', address, { signal: expect.any(AbortSignal), txID: undefined })
    expect(root.querySelector('[data-testid="miner-stage"]')?.textContent).toBe('Mining exit confirmed')
    expect(root.querySelector('[data-testid="miner-locked"]')?.textContent).toContain('32')
    expect(root.querySelector('[data-testid="mining-custody-clear"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="miner-doc-footer"]')).not.toBeNull()

                                   
    ;(root.querySelector('[data-testid="back-to-list"]') as HTMLButtonElement).click()
    window.dispatchEvent(new Event('hashchange')); await flush()
    expect(window.location.hash).toBe('#miner_status')
    expect(mocks.fetchList).toHaveBeenCalledTimes(2)
  })

  it('renders custody duties, failed receipt, visibility pause, and invalid sub-route safely', async () => {
    mocks.fetchStatus.mockResolvedValueOnce(statusFixture({
      mining_and_custody_clear: false,
      custody: { complete: true, duties: [{ kind: 'current_committee', chain: 'btc', vault_id: '0', epoch_id: '1', status: 'ACTIVE', review_height: '100', blocks_exit: false, protects_stake: true }] },
      exit: { phase: 'exit_pending', exit_height: '2', remaining_freeze_blocks: '0', blockers: [{ code: 'custody', message: 'custody', chain: 'btc', vault_id: '0' }] },
      receipt: { tx_id: txID, state: 'finalized', status: 'FAILED', block_height: '576', error: 'active DKG session' },
    }))
    await mount(`#miner_status/${address}?tx_id=${txID}`)
    expect(mocks.fetchStatus).toHaveBeenCalledWith('node-a', address, { signal: expect.any(AbortSignal), txID })
    expect(root.querySelector('a[href="#dkg/btc/0"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="miner-receipt"]')?.textContent).toContain('active DKG session')

                                       
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange')); await flush()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(mocks.fetchStatus).toHaveBeenCalledTimes(1)
    visibility.mockReturnValue('visible')

                                                               
    setHash('#miner_status/not-an-address'); await flush()
    expect(root.textContent).toContain('Invalid miner address')
    expect(mocks.fetchStatus).toHaveBeenCalledTimes(1)
  })

  it('formats decimal FB strings without float precision loss', () => {
    expect(formatMinerFB('3200000000')).toBe('32')
    expect(formatMinerFB('123456789')).toBe('1.23456789')
    expect(formatMinerFB('bad')).toBe('—')
  })
})
