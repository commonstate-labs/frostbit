// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import AssetDetail from './components/AssetDetail.vue'
import AssetTransactionsPanel from './components/AssetTransactionsPanel.vue'
import { validateAssetTransactionsPage, type AssetTransactionsPage } from './assetTransactions'
import { APIRequestError } from './api'
const mocks = vi.hoisted(() => ({ transactions: vi.fn(), holders: vi.fn(), token: vi.fn() }))
vi.mock('./api', async original => ({ ...await original<object>(), fetchAssetTransactions: mocks.transactions, fetchTokenHolders: mocks.holders, fetchToken: mocks.token }))
const txID = `0x${'ab'.repeat(32)}`
const otherID = `0x${'cd'.repeat(32)}`
function page(overrides: Partial<AssetTransactionsPage> = {}): AssetTransactionsPage {
  return { version: 1, asset_id: 'FB', retention_limit: 1000, retained_count: 2, first_height: 10, indexed_height: 100, sync_height: 100, source_node: 'node-1', unresolved_transactions: 0,
    items: [{ tx_id: txID, tx_type: 'Transaction', status: 'SUCCEED', height: 90, tx_index: 1, amount: '300000000' }], has_more: false, next_cursor: '', ...overrides }
}
let app: App | undefined, root: HTMLElement
async function flush() { for (let i = 0; i < 20; i++) { await Promise.resolve(); await nextTick() } }
function mount(detail = false) {
  const props = reactive({ node: 'node-1', assetId: 'FB' })
  root = document.createElement('div'); document.body.append(root)
  app = createApp({ render: () => h(detail ? AssetDetail : AssetTransactionsPanel, props) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en: {} } })); app.mount(root)
  return props
}
beforeEach(() => {
  Object.values(mocks).forEach(m => m.mockReset())
  mocks.transactions.mockResolvedValue(page())
  mocks.holders.mockResolvedValue({ version: 1, asset_id: 'FB', indexed_height: 100, baseline_height: 10, source_node: 'node-1', items: [], has_more: false, next_cursor: '' })
  mocks.token.mockImplementation(async (_node, asset) => ({ token: { address: asset, symbol: asset, decimals: 8 } }))
})
afterEach(() => { app?.unmount(); root?.remove() })
it('validates bounded, exact and descending summaries', () => {
  expect(validateAssetTransactionsPage(page(), 'FB', 50).items).toHaveLength(1)
  for (const invalid of [page({ retained_count: 1001 }), page({ asset_id: 'other' }), page({ items: [page().items[0]!, page().items[0]!] }), page({ items: [{ ...page().items[0]!, amount: '3.1' }] })]) {
    expect(() => validateAssetTransactionsPage(invalid, 'FB', 50)).toThrow()
  }
})
it('loads only the selected tab and aborts recent transactions when leaving it', async () => {
  mount(true); await flush()
  await vi.waitFor(() => expect(mocks.holders).toHaveBeenCalledTimes(1))
  expect(mocks.transactions).not.toHaveBeenCalled()
  root.querySelector<HTMLButtonElement>('#asset-transactions-tab')!.click(); await flush()
  await vi.waitFor(() => expect(mocks.transactions).toHaveBeenCalledTimes(1))
  const signal = mocks.transactions.mock.calls[0]![1].signal as AbortSignal
  expect(root.querySelector('[data-testid="token-holders"]')).toBeNull()
  root.querySelector<HTMLButtonElement>('#asset-holders-tab')!.click(); await flush()
  expect(signal.aborted).toBe(true)
  expect(root.querySelector('[data-testid="asset-transactions"]')).toBeNull()
})
it('paginates with a cursor and renders exact asset amounts, history coverage and tx links', async () => {
  mocks.transactions.mockResolvedValueOnce(page({ has_more: true, next_cursor: 'opaque' }))
    .mockResolvedValueOnce(page({ items: [{ ...page().items[0]!, tx_id: otherID, height: 89, status: 'FAILED' }] }))
  mount(); await flush()
  expect(root.querySelector('.amount')?.textContent).toBe('3')
  expect(root.querySelector(`a[href="#tx/${txID}?node=node-1"]`)).not.toBeNull()
  root.querySelector<HTMLButtonElement>('button[aria-label="Next page"]')!.click(); await flush()
  expect(mocks.transactions.mock.calls[1]![1].cursor).toBe('opaque')
  expect(root.querySelector(`a[href="#tx/${txID}?node=node-1"]`)).toBeNull()
  expect(root.textContent).toContain('Page 2')
  expect(root.textContent).toContain('Failed')
  expect(root.textContent).toContain('History coverage #10–#100')
  expect(mocks.token).toHaveBeenCalledTimes(1)
})
it('rejects stale responses on asset changes and offers refresh for evicted cursors', async () => {
  let resolve!: (value: AssetTransactionsPage) => void
  mocks.transactions.mockReturnValueOnce(new Promise<AssetTransactionsPage>(r => { resolve = r }))
    .mockResolvedValueOnce(page({ asset_id: 'BTC', items: [], retained_count: 0 }))
  const props = mount(); await flush(); const oldSignal = mocks.transactions.mock.calls[0]![1].signal
  props.assetId = 'BTC'; await flush(); resolve(page()); await flush()
  expect(oldSignal.aborted).toBe(true)
  expect(root.querySelectorAll('[data-testid="asset-transaction-row"]')).toHaveLength(0)
  mocks.transactions.mockRejectedValueOnce(new APIRequestError(409, 'expired'))
  root.querySelector<HTMLButtonElement>('button[aria-label="Refresh recent transactions"]')!.click(); await flush()
  expect(root.textContent).toContain('Refresh the first page')
})
