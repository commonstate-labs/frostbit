// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App, type Component } from 'vue'
import { createI18n } from 'vue-i18n'
import TxDetail from './components/TxDetail.vue'
import BlockDetail from './components/BlockDetail.vue'
import SearchPanel from './components/SearchPanel.vue'
import WithdrawDetail from './components/frost/WithdrawDetailModal.vue'
import MigrationDetail from './components/frost/MigrationTransactionDialog.vue'
import en from './locales/en'
import zh from './locales/zh'
import { setDetailNodeContext } from './detailRoutes'
import { clearDecimals } from './utils'

const mocks = vi.hoisted(() => ({ tx: vi.fn(), withdraw: vi.fn(), migration: vi.fn(), tokens: vi.fn(), subscribe: vi.fn(), unsubscribe: vi.fn(), mermaidRender: vi.fn(async (_id: string, _flow: string) => ({ svg: '<svg />' })), claimEmit: { value: { withdraw_id: 'withdraw-1', asset: 'custom-asset', vault_id: 7 } as Record<string, any> } }))
vi.mock('./api', async importOriginal => ({ ...await importOriginal<any>(), fetchTx: mocks.tx, fetchFrostWithdrawDetail: mocks.withdraw, fetchFrostMigrationDetail: mocks.migration, fetchTokens: mocks.tokens }))
vi.mock('./useWebSocket', () => ({ subscribe: mocks.subscribe, unsubscribe: mocks.unsubscribe }))
vi.mock('./components/frost/WithdrawClaimPanel.vue', () => ({ default: { props: ['detailManaged', 'detail', 'detailLoading', 'detailError'], emits: ['result'], setup(_props: any, { emit }: any) { return { emitClaim: () => emit('result', mocks.claimEmit.value) } }, template: `<button data-claim-panel :data-detail-managed="String(!!detailManaged)" @click="emitClaim" />` } }))
vi.mock('mermaid', () => ({ default: { initialize: vi.fn(), render: mocks.mermaidRender } }))

let app: App<Element> | undefined
let root: HTMLDivElement
async function flush() { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }
function mount(component: Component, props: Record<string, any>, locale: 'en' | 'zh' = 'en') {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(component, props) })
  app.use(createI18n({ legacy: false, locale, messages: { en, zh } }))
  app.mount(root)
}
function delayed<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(res => { resolve = res }); return { promise, resolve } }
beforeEach(() => { vi.clearAllMocks(); mocks.claimEmit.value = { withdraw_id: 'withdraw-1', asset: 'custom-asset', vault_id: 7 }; mocks.tokens.mockResolvedValue({ tokens: [] }); history.replaceState(null, '', '/search') })
afterEach(() => { app?.unmount(); app = undefined; document.body.innerHTML = ''; setDetailNodeContext('') })

describe('independent detail content', () => {
  const diagnostic = (overrides: Record<string, unknown> = {}) => ({
    state: 'waiting_previous', node: 'node-1', tx_nonce: '3', finalized_nonce: '0', pending_first_gap_nonce: '0', observed_height: '100', ...overrides,
  })
  const pendingTx = (overrides: Record<string, unknown> = {}) => ({
    tx_id: 'pending-gap', tx_type: 'Transaction', status: 'PENDING', nonce: 3, details: { token_address: 'FB' }, pending_diagnostics: diagnostic(), ...overrides,
  })

  it('explains a nonce gap without claiming success or asking for another payment', async () => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx() })
    mount(TxDetail, { txId: 'pending-gap', node: 'node-1', presentation: 'page' }); await flush()
    expect(root.querySelector('.status-badge')?.textContent).toContain('Waiting for earlier transactions')
    const notice = root.querySelector('[data-testid="tx-pending-diagnostics"]')
    expect(notice?.textContent).toContain('nonce 3')
    expect(notice?.textContent).toContain('earliest missing nonce is 0')
    expect(notice?.textContent).toContain('has not succeeded')
    expect(notice?.textContent).toContain('before sending the same payment again')
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    expect(mocks.subscribe).not.toHaveBeenCalled()
  })

  it.each([
    ['pending', diagnostic({ state: 'pending', pending_first_gap_nonce: '4' }), 'Awaiting block inclusion'],
    ['unknown', { state: 'unknown', node: 'node-1' }, 'Status unavailable'],
    ['legacy', undefined, 'Pending'],
    ['invalid', diagnostic({ tx_nonce: 'not-a-number' }), 'Status unavailable'],
    ['missing node', diagnostic({ node: '' }), 'Status unavailable'],
  ])('shows conservative pending state for %s observations', async (_name, pending_diagnostics, label) => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx({ pending_diagnostics }) })
    mount(TxDetail, { txId: 'pending-gap', node: 'node-1', presentation: 'page' }); await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe(label)
    expect(root.textContent).not.toContain('earliest missing nonce')
  })

  it.each([
    ['SUCCEED', 100, 'Confirmed'], ['FAILED', 100, 'Reverted'], ['PENDING', 100, 'Executed'],
  ])('gives executed status %s priority over an old gap observation', async (status, executed_height, label) => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx({ status, executed_height }) })
    mount(TxDetail, { txId: 'pending-gap', node: 'node-1', presentation: 'page' }); await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe(label)
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
  })

  it('renders uint64 nonce strings exactly even when the legacy numeric field is rounded', async () => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx({ nonce: 9007199254740992, pending_diagnostics: diagnostic({ tx_nonce: '9007199254740993', finalized_nonce: '9007199254740990', pending_first_gap_nonce: '9007199254740991' }) }) })
    mount(TxDetail, { txId: 'pending-gap', node: 'node-1', presentation: 'page' }); await flush()
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')?.textContent).toContain('nonce 9007199254740993')
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')?.textContent).toContain('missing nonce is 9007199254740991')
    expect(root.querySelector('.summary-card')?.textContent).toContain('9007199254740993')
  })

  it('refreshes exactly one detail request and clears an obsolete gap when the node no longer finds it', async () => {
    mocks.tx.mockResolvedValueOnce({ transaction: pendingTx() }).mockResolvedValueOnce({ error: 'upstream private details', error_code: 'transaction_not_found' })
    mount(TxDetail, { txId: 'pending-gap', node: 'node-1', presentation: 'page' }); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    expect(mocks.tx).toHaveBeenCalledTimes(2)
    expect(mocks.tx.mock.calls[1]![0]).toEqual({ node: 'node-1', tx_id: 'pending-gap' })
    expect(root.textContent).toContain('has not necessarily been cancelled')
    expect(root.textContent).not.toContain('upstream private details')
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(root.querySelector('[data-testid="tx-refresh"]')).not.toBeNull()
    expect(mocks.subscribe).not.toHaveBeenCalled()
  })

  it('does not refetch an inline transaction until refresh is requested', async () => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx({ pending_diagnostics: { state: 'unknown', node: 'node-1' } }) })
    mount(TxDetail, { tx: pendingTx(), node: 'node-1', presentation: 'inline' }); await flush()
    expect(mocks.tx).not.toHaveBeenCalled()
    expect(root.textContent).toContain('earliest missing nonce is 0')
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    expect(root.querySelector('.status-badge')?.textContent).toContain('Status unavailable')
  })

  it('keeps an inline not-found observation across same-ID pending props and releases it on identity changes', async () => {
    mocks.tx.mockResolvedValue({ error: 'payload missing', error_code: 'transaction_not_found' })
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline' })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    expect(root.textContent).toContain('has not necessarily been cancelled')
    props.tx = pendingTx(); await flush()
    expect(root.textContent).toContain('has not necessarily been cancelled')
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(mocks.tx).toHaveBeenCalledTimes(1)

    props.node = 'other-node'
    props.tx = pendingTx({ pending_diagnostics: { state: 'unknown', node: 'other-node' } }); await flush()
    expect(root.querySelector('.error-msg-box')).toBeNull()
    expect(root.querySelector('.status-badge')?.textContent).toContain('Status unavailable')
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    expect(root.textContent).toContain('has not necessarily been cancelled')
    props.tx = pendingTx({ tx_id: 'new-identity', pending_diagnostics: { state: 'unknown', node: 'other-node' } }); await flush()
    expect(root.querySelector('.error-msg-box')).toBeNull()
    expect(root.querySelector('h1')?.textContent).toBe('new-identity')
    expect(mocks.tx).toHaveBeenCalledTimes(2)
  })

  it.each([['SUCCEED', 0, 'Confirmed'], ['FAILED', 0, 'Reverted'], ['PENDING', 100, 'Executed']])('promotes matching inline terminal props %s after a failed refresh', async (status, executed_height, label) => {
    mocks.tx.mockResolvedValue({ error: 'payload missing', error_code: 'transaction_not_found' })
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline' })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    props.tx = pendingTx({ status, executed_height }); await flush()
    expect(root.querySelector('.error-msg-box')).toBeNull()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe(label)
    props.tx = pendingTx(); await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe(label)
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
  })

  it('preserves a manual inline query during same-ID pending updates and rejects its late result after terminal props', async () => {
    const query = delayed<any>()
    mocks.tx.mockReturnValue(query.promise)
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline' })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    const signal = mocks.tx.mock.calls[0]![1] as AbortSignal
    props.tx = pendingTx(); await flush()
    expect(signal.aborted).toBe(false)
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    props.tx = pendingTx({ status: 'SUCCEED', executed_height: 101 }); await flush()
    expect(signal.aborted).toBe(true)
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe('Confirmed')
    query.resolve({ error: 'payload missing', error_code: 'transaction_not_found' }); await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe('Confirmed')
    expect(root.querySelector('.error-msg-box')).toBeNull()
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
  })

  it('retains a not-found observation through presentation changes and modal close/reopen', async () => {
    mocks.tx.mockResolvedValue({ error: 'payload missing', error_code: 'transaction_not_found' })
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline', show: true })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    props.presentation = 'modal'; await flush()
    expect(document.body.textContent).toContain('has not necessarily been cancelled')
    props.show = false; await flush()
    props.show = true; await flush()
    expect(document.body.textContent).toContain('has not necessarily been cancelled')
    expect(document.body.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
  })

  it('does not erase the last failed observation when a manual retry is cancelled by a presentation change', async () => {
    const retry = delayed<any>()
    mocks.tx.mockResolvedValueOnce({ error: 'payload missing', error_code: 'transaction_not_found' }).mockReturnValueOnce(retry.promise)
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline' })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    const signal = mocks.tx.mock.calls[1]![1] as AbortSignal
    props.presentation = 'page'; await flush()
    expect(signal.aborted).toBe(true)
    expect(root.textContent).toContain('has not necessarily been cancelled')
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    retry.resolve({ transaction: pendingTx() }); await flush()
    expect(root.textContent).toContain('has not necessarily been cancelled')
    expect(mocks.tx).toHaveBeenCalledTimes(2)
  })

  it('loads a modal first opened after mounting closed', async () => {
    mocks.tx.mockResolvedValue({ transaction: pendingTx() })
    const props = reactive({ txId: 'pending-gap', node: 'node-1', presentation: 'modal', show: false })
    mount(TxDetail, props); await flush()
    expect(mocks.tx).not.toHaveBeenCalled()
    props.show = true; await flush()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    expect(document.body.querySelector('.status-badge')?.textContent).toContain('Waiting for earlier transactions')
  })

  it('copies terminal prop scalars so an in-place pending regression cannot revive a gap', async () => {
    mocks.tx.mockResolvedValue({ error: 'payload missing', error_code: 'transaction_not_found' })
    const props = reactive({ tx: pendingTx(), node: 'node-1', presentation: 'inline' })
    mount(TxDetail, props); await flush()
    root.querySelector<HTMLButtonElement>('[data-testid="tx-refresh"]')!.click(); await flush()
    props.tx.status = 'SUCCEED'; await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe('Confirmed')
    props.tx.status = 'PENDING'; await flush()
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe('Confirmed')
    expect(root.querySelector('[data-testid="tx-pending-diagnostics"]')).toBeNull()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
  })

  it('ignores a gap observation from an old node after switching the selected node', async () => {
    const old = delayed<any>(), current = delayed<any>()
    mocks.tx.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const props = reactive({ txId: 'pending-gap', node: 'first-node', presentation: 'page' })
    mount(TxDetail, props)
    const signal = mocks.tx.mock.calls[0]![1] as AbortSignal
    props.node = 'second-node'; await flush()
    expect(signal.aborted).toBe(true)
    current.resolve({ transaction: pendingTx({ pending_diagnostics: diagnostic({ node: 'second-node', state: 'pending', pending_first_gap_nonce: '4' }) }) }); await flush()
    old.resolve({ transaction: pendingTx({ pending_diagnostics: diagnostic({ node: 'first-node' }) }) }); await flush()
    expect(root.querySelector('.status-badge')?.textContent).toContain('Awaiting block inclusion')
    expect(root.textContent).not.toContain('earliest missing nonce')
  })

  it.each([false, true])('links a successful issuance to its exact AssetID, including indexed summaries (%s)', async indexed_summary => {
    const txID = `0x${'ab'.repeat(32)}`
    mocks.tx.mockResolvedValue({ transaction: { tx_id: txID, tx_type: 'IssueToken', status: 'SUCCEED', indexed_summary, details: { symbol: 'USDT' } } })
    mount(TxDetail, { txId: txID, node: 'node:19000', presentation: 'page' }); await flush()
    expect(root.querySelector('.holder-entry-link')?.getAttribute('href')).toBe(`/asset/${txID}?node=node%3A19000`)
  })
  it.each([['IssueToken', 'FAILED'], ['IssueToken', 'PENDING'], ['Transaction', 'SUCCEED']])('omits holder entry for %s %s', async (tx_type, status) => {
    const txID = `0x${'ab'.repeat(32)}`
    mocks.tx.mockResolvedValue({ transaction: { tx_id: txID, tx_type, status } })
    mount(TxDetail, { txId: txID, node: 'node-1', presentation: 'page' }); await flush()
    expect(root.querySelector('.holder-entry-link')).toBeNull()
  })
  it('keeps the chosen query node in transaction address and block links', async () => {
    setDetailNodeContext('old-node')
    mocks.tx.mockResolvedValue({ transaction: { tx_id: 'linked', tx_type: 'Transaction', executed_height: 12, fee: '1000', from_address: '0xc3fafdd19991fe843bd9e577d0fab8c319dd1f6d', to_address: '0xab38d36573d597d012cb651c1889161f5a16dbe6', details: {} } })
    mount(TxDetail, { txId: 'linked', node: 'chosen-node', presentation: 'page' }); await flush()
    const hrefs = Array.from(root.querySelectorAll('a')).map(a => a.getAttribute('href'))
    expect(hrefs).toContain('/block/12?node=chosen-node')
    expect(hrefs).toContain('/address/0xc3fafdd19991fe843bd9e577d0fab8c319dd1f6d?node=chosen-node')
    expect(hrefs).toContain('/address/0xab38d36573d597d012cb651c1889161f5a16dbe6?node=chosen-node')
    expect(root.querySelector('.summary-card')?.textContent).toContain('0.00001 FB')
    expect(root.querySelector('.summary-card')?.textContent).not.toContain('GAS')
  })
  it('loads one transaction in page mode, ignores superseded responses and aborts on exit', async () => {
    const first = delayed<any>(), second = delayed<any>()
    mocks.tx.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const props = reactive({ txId: 'old', node: 'node-1', presentation: 'page' })
    mount(TxDetail, props)
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    const firstSignal = mocks.tx.mock.calls[0]![1] as AbortSignal
    props.txId = 'new'; await flush()
    expect(firstSignal.aborted).toBe(true)
    second.resolve({ transaction: { tx_id: 'new', tx_type: 'Transfer', status: 'SUCCEED' } }); await flush()
    first.resolve({ transaction: { tx_id: 'old', tx_type: 'Transfer', status: 'FAILED' } }); await flush()
    expect(root.querySelector('h1')?.textContent).toBe('new')
    expect(root.querySelector('.modal-root')).toBeNull()
    expect(root.querySelector('.close-action')).toBeNull()
    expect(document.body.querySelector('.tx-view')).toBe(root.querySelector('.tx-view'))
    props.txId = 'pending'; mocks.tx.mockReturnValue(new Promise(() => {})); await flush()
    const pendingSignal = mocks.tx.mock.calls[mocks.tx.mock.calls.length - 1]![1] as AbortSignal
    app!.unmount(); app = undefined
    expect(pendingSignal.aborted).toBe(true)
  })

  it('loads a withdrawal by ID without a queue item and discards old node responses', async () => {
    const first = delayed<any>(), second = delayed<any>()
    mocks.withdraw.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const props = reactive({ withdrawId: 'withdraw-1', node: 'node-1', presentation: 'page', show: true })
    mount(WithdrawDetail, props)
    expect(mocks.withdraw.mock.calls[0]!.slice(0, 2)).toEqual(['node-1', 'withdraw-1'])
    const signal = mocks.withdraw.mock.calls[0]![2] as AbortSignal
    props.node = 'node-2'; await flush()
    expect(signal.aborted).toBe(true)
    second.resolve({ withdraw_id: 'withdraw-1', chain: 'ETH', asset: 'ETH', status: 'SIGNED', amount: '123', receiver: 'receiver-new', height: 10 }); await flush()
    first.resolve({ withdraw_id: 'withdraw-1', chain: 'BTC', status: 'CANCELLED', amount: '123', receiver: 'receiver-old', height: 9 }); await flush()
    expect(root.textContent).toContain('receiver-new')
    expect(root.textContent).not.toContain('receiver-old')
    expect(root.querySelector('.modal-root')).toBeNull()
    expect(root.querySelector('.close-btn')).toBeNull()
    root.querySelector<HTMLButtonElement>('[data-claim-panel]')!.click(); await flush()
    expect(mocks.tokens).toHaveBeenCalledExactlyOnceWith('node-2', { addresses: ['custom-asset'] }, expect.any(AbortSignal))
    expect(root.textContent).toContain('123 raw')
    expect(root.querySelectorAll('.info-card')[5]?.textContent).toContain('7')
  })

  it('resolves only deduplicated transaction assets and keeps unknown precision raw', async () => {
    mocks.tx.mockResolvedValue({ transaction: { tx_id: 'asset-tx', tx_type: 'Transaction', value: '123', details: { token_address: 'custom-asset', asset: 'custom-asset' } } })
    mount(TxDetail, { txId: 'asset-tx', node: 'node-1', presentation: 'page' }); await flush()
    expect(mocks.tokens).toHaveBeenCalledExactlyOnceWith('node-1', { addresses: ['custom-asset'] }, expect.any(AbortSignal))
    expect(root.textContent).toContain('123 raw')
  })

  it('renders an indexed transaction after its node payload is unavailable', async () => {
    const from = '0xcb73fffab80793641be51b39e5cb8cadf7d192bf'
    const to = '0xb97795ad51a8102b1f11df86fe765a45b9e3adf5'
    const txId = '0x31bd85fbd5d1b0a5966589464be8e0b80ec4bc7a4f3db284f01cd870a85df760'
    mocks.tx.mockResolvedValue({ transaction: {
      tx_id: txId, tx_type: 'Transaction', indexed_summary: true, executed_height: 32,
      status: 'SUCCEED', from_address: from, to_address: to, index: 0, nonce: 0,
      value: '100000000', fee: '1008',
    } })

    mount(TxDetail, { txId, node: 'chosen-node', presentation: 'page' }); await flush()

    expect(root.querySelector('h1')?.textContent).toBe(txId)
    expect(root.querySelector('.status-badge')?.textContent?.trim()).toBe('Confirmed')
    expect(root.querySelector('.indexed-summary-notice')?.textContent).toContain('Explorer index')
    expect(Array.from(root.querySelectorAll('.summary-card .v'), value => value.textContent?.trim()))
      .toEqual(['# 32', '0', '0', '0.00001008 FB'])
    expect(root.querySelector('a[href^="/block/"]')).toBeNull()
    expect(root.querySelector(`a[href="/address/${from}?node=chosen-node"]`)).not.toBeNull()
    expect(root.querySelector(`a[href="/address/${to}?node=chosen-node"]`)).not.toBeNull()
    expect(root.querySelector('.value-tag')?.textContent).toContain('100000000')
    expect(root.querySelector('.value-tag')?.textContent).toContain('Asset unavailable')
    expect(root.querySelector('.value-tag')?.textContent).not.toContain('FB')
    expect(root.querySelector('.raw-data-card')).toBeNull()
    expect(root.querySelector('.signature-card')).toBeNull()
    expect(mocks.tokens).not.toHaveBeenCalled()
  })

  it('keeps full-payload cards out of a signed-withdrawal summary', async () => {
    mocks.tx.mockResolvedValue({ transaction: {
      tx_id: 'withdraw-summary', tx_type: 'FrostWithdrawSigned', indexed_summary: true,
      executed_height: 32, status: 'SUCCEED',
    } })

    mount(TxDetail, { txId: 'withdraw-summary', node: 'node-1', presentation: 'page' }); await flush()

    expect(root.querySelector('.indexed-summary-notice')).not.toBeNull()
    expect(root.querySelector('.summary-card .text-orange-400')?.textContent).toBe('-')
    expect(root.querySelector('.signed-result-card')).toBeNull()
    expect(root.querySelector('.template-card')).toBeNull()
  })

  it('loads a migration page with no DKG list and cancels when hidden', async () => {
    const response = delayed<any>()
    mocks.migration.mockReturnValue(response.promise)
    const props = reactive({ migrationId: 'migration-btc-0-2', node: 'node-1', presentation: 'page', show: true })
    mount(MigrationDetail, props)
    expect(mocks.migration.mock.calls[0]!.slice(0, 2)).toEqual(['node-1', props.migrationId])
    expect(mocks.subscribe).not.toHaveBeenCalled()
    response.resolve({ migration_id: props.migrationId, chain: 'BTC', no_funds: true, old_epoch: 1, new_epoch: 2, raw_size_bytes: 0 }); await flush()
    expect(root.textContent).toContain(props.migrationId)
    expect(root.querySelector('.migration-modal')).toBeNull()
    expect(root.querySelector('.migration-close')).toBeNull()
    props.migrationId = 'pending'; mocks.migration.mockReturnValue(new Promise(() => {})); await flush()
    const signal = mocks.migration.mock.calls[mocks.migration.mock.calls.length - 1]![2] as AbortSignal
    props.show = false; await flush()
    expect(signal.aborted).toBe(true)
  })
})

describe('search navigation', () => {
  it.each([
    ['123', '/block/123'],
    ['block-123-hash', '/block/block-123-hash'],
    ['0x80773f3400667f1ea1bb1fb2f06a2adf4c8f77fa', '/address/0x80773f3400667f1ea1bb1fb2f06a2adf4c8f77fa'],
    ['bc1' + 'a'.repeat(61), '/address/bc1' + 'a'.repeat(61)],
    ['A'.repeat(64), '/tx/0x' + 'a'.repeat(64)],
    [FB_ASSET_ID, '/asset/' + FB_ASSET_ID],
    ['tx:' + FB_ASSET_ID, '/tx/' + FB_ASSET_ID],
    ['asset:0x' + 'a'.repeat(64), '/asset/0x' + 'a'.repeat(64)],
    ['0x' + '0'.repeat(20) + 'c'.repeat(44), '/tx/0x' + '0'.repeat(20) + 'c'.repeat(44)],
  ])('routes %s directly without prefetching the detail', async (query, expected) => {
    mount(SearchPanel, { nodes: ['node-1'], defaultNode: 'node-1' })
    const input = root.querySelector('input')!
    input.value = query; input.dispatchEvent(new Event('input')); await flush()
    root.querySelector<HTMLButtonElement>('.search-btn')!.click(); await flush()
    expect(window.location.pathname + window.location.search).toBe(expected)
    expect(mocks.tx).not.toHaveBeenCalled()
    expect(mocks.withdraw).not.toHaveBeenCalled()
    app!.unmount(); app = undefined
    expect(mocks.unsubscribe).toHaveBeenCalledWith('recent_blocks', expect.any(Function))
  })

  it('offers height, block hash, and miner URLs with the current node', async () => {
    setDetailNodeContext('node-1')
    mount(SearchPanel, { nodes: ['node-1'], defaultNode: 'node-1' })
    mocks.subscribe.mock.calls[0]![2]({ blocks: [{ height: 42, block_hash: 'block-42-hash', miner: '0x2d11dbd87a0b7f20b9dfe4215ab3b18e37d089b2' }] }); await flush()
    expect(root.querySelector('.block-hash')?.getAttribute('href')).toBe('/block/block-42-hash?node=node-1')
    expect(root.querySelector('.block-height')?.getAttribute('href')).toBe('/block/42?node=node-1')
    expect(root.querySelector('.miner-cell a')?.getAttribute('href')).toBe('/address/0x2d11dbd87a0b7f20b9dfe4215ab3b18e37d089b2?node=node-1')
  })

  it('renders precise FB rewards with no token catalog, including legacy and zero rewards', async () => {
    clearDecimals()
    mount(SearchPanel, { nodes: ['node-1'], defaultNode: 'node-1' })
    expect(mocks.subscribe).toHaveBeenCalledExactlyOnceWith('recent_blocks', { node: 'node-1', count: 100 }, expect.any(Function))
    mocks.subscribe.mock.calls[0]![2]({ blocks: [
      { height: 42, block_reward: '125000001', accumulated_reward: '1', tx_count: 2 },
      { height: 41, accumulated_reward: '1', tx_count: 1 },
      { height: 40, block_reward: '0', accumulated_reward: '125000001', tx_count: 0 },
      { height: 39, block_reward: '9007199254740993', tx_count: 1 },
    ] })
    await flush()
    expect(Array.from(root.querySelectorAll('.reward-val'), value => value.textContent)).toEqual([
      '1.25000001 FB', '0.00000001 FB', '0 FB', '90,071,992.54740993 FB',
    ])
  })

  it('marks tx_count === 0 blocks as Eco Mode with a body-teleported popover that does not navigate the row', async () => {
    vi.useFakeTimers()
    try {
      const props = reactive({ nodes: ['node-1', 'node-2'], defaultNode: 'node-1' })
      mount(SearchPanel, props, 'zh')
      const push = mocks.subscribe.mock.calls[0]![2]
      push({ blocks: [
        { height: 52, tx_count: 3, block_reward: '0' },
        { height: 51, tx_count: 0, block_reward: '0' },
        { height: 50, block_reward: '0' },
      ] })
      await flush()

      const badges = root.querySelectorAll<HTMLButtonElement>('[data-testid="eco-mode-badge"]')
      expect(badges).toHaveLength(1)
      const badge = badges[0]!
      expect(badge.textContent).toContain('节能模式')
      expect(badge.hasAttribute('title')).toBe(false)
      expect(badge.hasAttribute('data-tip')).toBe(false)

                                                                                
      badge.click(); await flush()
      expect(window.location.pathname).toBe('/search')
      const pop = document.body.querySelector('[data-testid="eco-mode-popover"]')
      expect(pop).not.toBeNull()
      expect(root.querySelector('.blocks-dashboard')?.contains(pop)).toBe(false)
      expect(pop?.textContent).toContain('保护节点磁盘')
      expect(badge.getAttribute('aria-expanded')).toBe('true')

                                   
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' })); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).toBeNull()

                                                                                            
      badge.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' })); await flush()
      const hoveredPop = document.body.querySelector('[data-testid="eco-mode-popover"]')!
      expect(hoveredPop).not.toBeNull()
      badge.dispatchEvent(new PointerEvent('pointerleave', { pointerType: 'mouse' }))
      await vi.advanceTimersByTimeAsync(100)
      hoveredPop.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' }))
      await vi.advanceTimersByTimeAsync(200)
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).not.toBeNull()
      hoveredPop.dispatchEvent(new PointerEvent('pointerleave', { pointerType: 'mouse' }))
      await vi.advanceTimersByTimeAsync(160); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).toBeNull()

                                                           
      badge.click(); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).not.toBeNull()
      document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true })); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).toBeNull()

                                                                     
      badge.click(); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).not.toBeNull()
      push({ blocks: [{ height: 53, tx_count: 1, block_reward: '0' }] }); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).toBeNull()

                                                      
      push({ blocks: [{ height: 54, tx_count: 0, block_reward: '0' }] }); await flush()
      root.querySelector<HTMLButtonElement>('[data-testid="eco-mode-badge"]')!.click(); await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).not.toBeNull()
      props.defaultNode = 'node-2'; await flush()
      expect(document.body.querySelector('[data-testid="eco-mode-popover"]')).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows lightweight Eco Mode badge and explanation in BlockDetail only when tx_count === 0', async () => {
    mount(BlockDetail, { block: { height: 70, block_hash: 'h70', tx_count: 0, transactions: [] } })
    await flush()
    expect(root.querySelector('[data-testid="block-detail-eco-badge"]')?.textContent).toBe('Eco Mode')
    expect(root.querySelector('[data-testid="block-detail-eco-note"]')?.textContent).toContain('protect node storage')

    app?.unmount(); app = undefined; document.body.innerHTML = ''
    mount(BlockDetail, { block: { height: 71, block_hash: 'h71', tx_count: 1, transactions: [] } })
    await flush()
    expect(root.querySelector('[data-testid="block-detail-eco-badge"]')).toBeNull()
    expect(root.querySelector('[data-testid="block-detail-eco-note"]')).toBeNull()
  })

  it('renders resolved offline report addresses with click navigation and friendly localized fallback without internal flags', async () => {
    const clicked: string[] = []
    const addr4 = '0x0000000000000000000000000000000000000004'
    mount(BlockDetail, {
      block: {
        height: 72,
        block_hash: 'h72',
        tx_count: 1,
        transactions: [],
        offline_reports: [
          { index: 4, address: addr4 },
          { index: 8 },
        ],
      },
      onAddressClick: (addr: string) => clicked.push(addr),
    }, 'zh')
    await flush()

    const addrEl = root.querySelector<HTMLElement>('.or-addr')
    expect(addrEl?.textContent?.trim()).toBe(addr4)
    addrEl!.click()
    expect(clicked).toEqual([addr4])

    const unresolved = root.querySelector('[data-testid="offline-report-unresolved"]')
    expect(unresolved?.textContent?.trim()).toBe('矿工地址暂不可解析')
    expect(root.textContent).not.toContain('--node-data-dir')

    app?.unmount(); app = undefined; document.body.innerHTML = ''
    mount(BlockDetail, {
      block: { height: 73, block_hash: 'h73', tx_count: 1, transactions: [], offline_reports: [{ index: 9 }] },
    }, 'en')
    await flush()
    expect(root.querySelector('[data-testid="offline-report-unresolved"]')?.textContent?.trim()).toBe('Address unavailable')
    expect(root.textContent).not.toContain('--node-data-dir')
  })

  it('splits operator and guardian signing nodes in WithdrawDetail without rendering execution trace logs', async () => {
    mocks.withdraw.mockResolvedValue({
      withdraw_id: 'withdraw-guard-1', chain: 'btc', status: 'SIGNING', amount: '100000', receiver: 'tb1pdest', height: 100,
      derived_status: 'WAIT_GUARDIAN',
      signing_progress: {
        scope: 'single', chain_status: 'SIGNING', authority_basis: 'runtime_observed',
        operator: { state: 'OBSERVED_DONE', timestamp: 2000 },
        guardian: { state: 'BLOCKED', timestamp: 2000 },
      },
    })
    mount(WithdrawDetail, { withdrawId: 'withdraw-guard-1', node: 'node-1', presentation: 'page', show: true })
    await flush()
    expect(mocks.withdraw).toHaveBeenCalledTimes(1)
    expect(root.querySelector('[data-claim-panel]')?.getAttribute('data-detail-managed')).toBe('true')
    expect(root.querySelector('.status-val')?.textContent).toContain('Waiting Guardian')
    expect(root.querySelector('.logs-section')).toBeNull()
    expect(root.querySelector('.log-timeline')).toBeNull()
    expect(root.textContent).not.toContain('Execution Trace')
    expect(root.textContent).not.toContain('Logs from')
    const flowCalls = mocks.mermaidRender.mock.calls.map(args => String(args[1] || ''))
    const latestFlow = flowCalls[flowCalls.length - 1] || ''
    expect(latestFlow).toContain('Operator Threshold Sign')
    expect(latestFlow).toContain('Guardian Sign')
    expect(latestFlow).toContain('Waiting Guardian')
    expect(latestFlow).toContain('style E1 fill:#059669')
    expect(latestFlow).toContain('style M fill:#d97706')
  })

  it('links BTC receiver in WithdrawDetailModal to mempool.space only with valid btc_network', async () => {
    const addr = 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc'
    mocks.withdraw.mockResolvedValue({
      withdraw_id: 'wd-btc-1', chain: 'btc', status: 'SIGNED', amount: '10000', receiver: addr, height: 2727,
    })
    mocks.claimEmit.value = { withdraw_id: 'wd-btc-1', chain: 'BTC', asset: 'btc', receiver: addr, btc_network: 'mainnet', status: 'SIGNED' }
    mount(WithdrawDetail, { withdrawId: 'wd-btc-1', node: 'node-1', presentation: 'page', show: true })
    await flush()
    expect(root.querySelector('a.receiver-link')).toBeNull()
    root.querySelector<HTMLButtonElement>('[data-claim-panel]')!.click()
    await flush()
    const link = root.querySelector<HTMLAnchorElement>('a.receiver-link')
    expect(link?.getAttribute('href')).toBe(`https://mempool.space/address/${addr}`)
    expect(link?.getAttribute('target')).toBe('_blank')
    expect(link?.getAttribute('rel')).toBe('noopener noreferrer')
    expect(link?.textContent?.trim()).toBe(addr)

                                                        
    app?.unmount(); app = undefined; document.body.innerHTML = ''
    mocks.withdraw.mockResolvedValue({
      withdraw_id: 'wd-eth-1', chain: 'eth', status: 'SIGNED', amount: '10000', receiver: '0x2222222222222222222222222222222222222222', height: 2727,
    })
    mocks.claimEmit.value = { withdraw_id: 'wd-eth-1', chain: 'ETH', asset: 'eth', receiver: '0x2222222222222222222222222222222222222222', btc_network: 'mainnet', status: 'SIGNED' }
    mount(WithdrawDetail, { withdrawId: 'wd-eth-1', node: 'node-1', presentation: 'page', show: true })
    await flush()
    root.querySelector<HTMLButtonElement>('[data-claim-panel]')!.click()
    await flush()
    expect(root.querySelector('a.receiver-link')).toBeNull()
  })

  it('links BTC signed template output and change addresses in TxDetail once btc_network is known', async () => {
    const outAddr = 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc'
    const changeAddr = 'bc1p4vj5h0xyxrq5g0809625l0ryesup2tww643g0zn5u4wvvmp0nrssl20r9s'
    const tpl = JSON.stringify({
      inputs: [{ txid: 'aa'.repeat(32), vout: 0, amount: '20000' }],
      outputs: [{ address: outAddr, amount: '7313' }, { address: changeAddr, amount: '10000' }],
      fee: '2687', change: '10000', change_address: changeAddr,
    })
    mocks.tx.mockResolvedValue({
      transaction: {
        tx_id: 'tx-signed-btc', tx_type: 'FrostWithdrawSigned', status: 'SUCCEED',
        details: { chain: 'btc', signed_result_kind: 'btc_raw_tx', withdraw_ids: ['wd-btc-signed'], template_data: tpl },
      },
    })
    mocks.claimEmit.value = { withdraw_id: 'wd-btc-signed', chain: 'BTC', btc_network: 'mainnet', status: 'SIGNED' }
    mount(TxDetail, { txId: 'tx-signed-btc', node: 'node-1', presentation: 'page' })
    await flush()
    root.querySelector<HTMLButtonElement>('.expand-btn')!.click()
    await flush()
    expect(root.querySelector('a.tf-v-link')).toBeNull()

    root.querySelector<HTMLButtonElement>('[data-claim-panel]')!.click()
    await flush()
    expect(root.querySelector(`a.tf-v-link[href="https://mempool.space/address/${outAddr}"]`)).not.toBeNull()
    expect(root.querySelectorAll(`a.tf-v-link[href="https://mempool.space/address/${changeAddr}"]`).length).toBe(2)
  })
})
