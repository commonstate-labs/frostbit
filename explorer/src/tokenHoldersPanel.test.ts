// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import TokenHoldersPanel from './components/TokenHoldersPanel.vue'
import { APIRequestError } from './api'
import { explorerStore } from './explorerStore'
import { TOKEN_HOLDER_FIELDS, type TokenHolder, type TokenHoldersPage } from './tokenHolders'

const mocks = vi.hoisted(() => ({ holders: vi.fn(), token: vi.fn() }))
vi.mock('./api', async original => ({ ...await original<object>(), fetchTokenHolders: mocks.holders, fetchToken: mocks.token }))
vi.mock('./explorerStore', async () => {
  const { reactive } = await import('vue')
  const explorerStore = reactive({ current: '' })
  return { explorerStore, baseHttp: () => explorerStore.current }
})
const alice = '0x1111111111111111111111111111111111111111'
const bob = '0x2222222222222222222222222222222222222222'
function holder(address: string, values: Partial<TokenHolder>): TokenHolder {
  const row = { address, ...Object.fromEntries(TOKEN_HOLDER_FIELDS.map(field => [field, '0'])), ...values } as TokenHolder
  row.total = TOKEN_HOLDER_FIELDS.reduce((sum, field) => sum + BigInt(row[field]), 0n).toString()
  return row
}
function page(items: TokenHolder[] = [], overrides: Partial<TokenHoldersPage> = {}): TokenHoldersPage {
  return { version: 1, asset_id: 'FB', indexed_height: 200, baseline_height: 100, source_node: 'index-node', items, has_more: false, next_cursor: '', ...overrides }
}
function deferred<T>() {
  let resolve!: (value: T) => void, reject!: (error: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
let app: App | undefined
let root: HTMLElement
const props = () => reactive({ node: 'node:19000', assetId: 'FB' })
async function flush() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
function mount(input = props()) {
  root = document.createElement('div'); document.body.append(root)
  app = createApp({ render: () => h(TokenHoldersPanel, input) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en: {} } }))
  app.mount(root)
  return input
}
function click(label: string) { root.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!.click() }
beforeEach(() => {
  mocks.holders.mockReset(); mocks.token.mockReset(); explorerStore.current = ''
  mocks.holders.mockResolvedValue(page())
  mocks.token.mockImplementation(async (_node, assetId) => ({ token: { address: assetId, symbol: 'FB', decimals: 8 } }))
})
afterEach(() => { app?.unmount(); app = undefined; root?.remove(); vi.useRealTimers() })

describe('bounded token holder page', () => {
  it('shows locked-only and claims-only holdings and exact large quantities, including protocol accounts', async () => {
    mocks.holders.mockResolvedValue(page([
      holder(alice, { miner_locked_balance: '100000000', witness_locked_balance: '200000000', order_frozen_balance: '300000000' }),
      holder(bob, { claim_total: '900719925474099312345678901' }),
      holder('__runtime_fee_pool__', { balance: '100' }),
    ]))
    mount(); await flush()
    const rows = root.querySelectorAll('[data-testid="holder-row"]')
    expect(rows).toHaveLength(3)
    expect(rows[0].querySelector('.holder-total')?.textContent).toBe('6')
    expect(rows[0].querySelectorAll('.holder-amount')[1].textContent).toBe('0')
    expect(rows[0].querySelector('details')?.textContent).toContain('Witness stake')
    expect(rows[1].querySelector('.holder-total')?.textContent).toBe('9,007,199,254,740,993,123.45678901')
    expect(rows[1].querySelector('.holder-total')?.getAttribute('title')).toBe('900719925474099312345678901')
    expect(rows[2].textContent).toContain('Protocol account')
    expect(rows[2].querySelector('a')).toBeNull()
    expect(rows[0].querySelector('a')?.getAttribute('href')).toBe(`#address/${alice}?node=node%3A19000`)
    expect(root.textContent).toContain('Indexed height #200')
    expect(root.textContent).toContain('challenge contributions')
    expect(mocks.token).toHaveBeenCalledExactlyOnceWith('node:19000', 'FB', { signal: expect.any(AbortSignal) })
  })

  it('holds one page and navigates with opaque cursors without reloading metadata or polling', async () => {
    vi.useFakeTimers()
    mocks.holders.mockResolvedValueOnce(page([holder(alice, { balance: '1' })], { has_more: true, next_cursor: 'opaque' }))
      .mockResolvedValueOnce(page([holder(bob, { balance: '2' })], { indexed_height: 201 }))
      .mockResolvedValueOnce(page([holder(alice, { balance: '3' })], { indexed_height: 202, has_more: true, next_cursor: 'new-opaque' }))
    mount(); await flush()
    click('Next page'); await flush()
    expect(mocks.holders.mock.calls[1]).toEqual(['FB', { limit: 50, cursor: 'opaque', signal: expect.any(AbortSignal) }])
    expect(root.textContent).not.toContain(alice)
    expect(root.textContent).toContain(bob)
    expect(root.textContent).toContain('Page 2')
    click('Previous page'); await flush()
    expect(mocks.holders.mock.calls[2][1].cursor).toBe('')
    expect(root.textContent).toContain('Page 1')
    expect(root.textContent).toContain('Indexed height #202')
    await vi.advanceTimersByTimeAsync(120_000)
    expect(mocks.holders).toHaveBeenCalledTimes(3)
    expect(mocks.token).toHaveBeenCalledTimes(1)
  })

  it('resets to a bounded first page when page size changes', async () => {
    mount(); await flush()
    const select = root.querySelector('select')!
    select.value = '200'; select.dispatchEvent(new Event('change')); await flush()
    expect(mocks.holders.mock.calls[1][1]).toMatchObject({ limit: 200, cursor: '' })
    expect(mocks.token).toHaveBeenCalledTimes(1)
  })

  it('distinguishes unavailable from an empty successful page and keeps refresh busy until completion', async () => {
    mocks.holders.mockRejectedValueOnce(new APIRequestError(503, 'HOLDERS_NOT_READY'))
    mount(); await flush()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('index is unavailable')
    expect(root.textContent).not.toContain('There are no holders')
    const pending = deferred<TokenHoldersPage>(); mocks.holders.mockReturnValueOnce(pending.promise)
    click('Refresh holders'); await flush()
    const refresh = root.querySelector<HTMLButtonElement>('[aria-label="Refresh holders"]')!
    expect(refresh.disabled).toBe(true)
    expect(refresh.getAttribute('aria-busy')).toBe('true')
    expect(refresh.querySelector('.spinning')).not.toBeNull()
    pending.resolve(page()); await flush()
    expect(refresh.disabled).toBe(false)
    expect(root.textContent).toContain('There are no holders')
    expect(root.querySelector('[role="alert"]')).toBeNull()
  })

  it('recovers from an invalid cursor by querying the first page', async () => {
    mocks.holders.mockResolvedValueOnce(page([holder(alice, { balance: '1' })], { has_more: true, next_cursor: 'old-generation' }))
      .mockRejectedValueOnce(new APIRequestError(409, 'INVALID_CURSOR'))
      .mockResolvedValueOnce(page([holder(bob, { balance: '1' })]))
    mount(); await flush(); click('Next page'); await flush()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('Refresh the first page')
    root.querySelector<HTMLButtonElement>('[role="alert"] button')!.click(); await flush()
    expect(mocks.holders.mock.calls[2][1].cursor).toBe('')
    expect(root.textContent).toContain('Page 1')
    expect(root.textContent).toContain(bob)
  })

  it('cancels asset, node, backend and unmount requests and ignores late pages and metadata', async () => {
    const stalePage = deferred<TokenHoldersPage>(), staleToken = deferred<any>()
    mocks.holders.mockReturnValueOnce(stalePage.promise)
    mocks.token.mockReturnValueOnce(staleToken.promise)
    const input = mount()
    const oldPageSignal = mocks.holders.mock.calls[0][1].signal as AbortSignal
    const oldMetadataSignal = mocks.token.mock.calls[0][2].signal as AbortSignal
    input.assetId = `0x${'ab'.repeat(32)}`
    mocks.holders.mockResolvedValue(page([holder(bob, { balance: '123' })], { asset_id: input.assetId }))
    await flush()
    expect(oldPageSignal.aborted).toBe(true); expect(oldMetadataSignal.aborted).toBe(true)
    stalePage.resolve(page([holder(alice, { balance: '999' })]))
    staleToken.resolve({ token: { address: 'FB', symbol: 'STALE', decimals: 0 } }); await flush()
    expect(root.textContent).not.toContain('STALE'); expect(root.textContent).not.toContain(alice)
    expect(root.textContent).toContain('0.00000123')
    input.node = 'node:19001'; await flush()
    expect(mocks.holders.mock.calls[1][1].signal.aborted).toBe(true)
    expect(mocks.token.mock.calls[2].slice(0, 2)).toEqual(['node:19001', input.assetId])
    explorerStore.current = 'https://other.example'; await flush()
    expect(mocks.holders.mock.calls[2][1].signal.aborted).toBe(true)
    expect(mocks.holders).toHaveBeenCalledTimes(4)
    expect(mocks.token).toHaveBeenCalledTimes(4)
    const lastPageSignal = mocks.holders.mock.calls[3][1].signal
    const lastMetadataSignal = mocks.token.mock.calls[3][2].signal
    app!.unmount(); app = undefined
    expect(lastPageSignal.aborted).toBe(true); expect(lastMetadataSignal.aborted).toBe(true)
  })

  it('shows raw units when precise asset metadata is unavailable', async () => {
    mocks.holders.mockResolvedValue(page([holder(alice, { balance: '9007199254740993' })]))
    mocks.token.mockRejectedValue(new Error('offline'))
    mount(); await flush()
    expect(root.textContent).toContain('9007199254740993 raw')
    expect(root.textContent).toContain('precision is unavailable')
  })
})
