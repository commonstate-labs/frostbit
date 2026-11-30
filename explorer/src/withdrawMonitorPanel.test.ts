// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { builtinAssetForNativeIdentity } from '../../shared/assetMetadata.mjs'
import { fetchFrostWithdrawMonitorPage } from './api'
import WithdrawQueue from './components/frost/WithdrawQueue.vue'
import en from './locales/en'
import type { FrostWithdrawJobItem, FrostWithdrawQueueItem } from './types'
import { subscribe } from './useWebSocket'

vi.mock('./api', async importOriginal => ({
  ...await importOriginal<typeof import('./api')>(), fetchFrostWithdrawMonitorPage: vi.fn(),
}))
vi.mock('./useWebSocket', () => ({ subscribe: vi.fn(), unsubscribe: vi.fn() }))

const ETH = builtinAssetForNativeIdentity('eth')!.address
const USDT = builtinAssetForNativeIdentity('eth', '0xdac17f958d2ee523a2206206994597c13d831ec7')!.address
const fetchPage = vi.mocked(fetchFrostWithdrawMonitorPage)
let app: App<Element>
let root: HTMLDivElement

function request(id: string, overrides: Partial<FrostWithdrawQueueItem> = {}): FrostWithdrawQueueItem {
  return { withdraw_id: id, chain: 'eth', asset: ETH, amount: '1000000000000000000', to: '0xrecipient', status: 'QUEUED', ...overrides }
}

function page<T>(items: T[], total = items.length, next?: string) {
  return { items, total, has_more: !!next, next_cursor: next }
}

async function settle() {
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

async function mount(onSelectTx = vi.fn()) {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(WithdrawQueue, { node: 'node-1', onSelectTx }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  await settle()
}

function link(id: string, scope: ParentNode = root) {
  return scope.querySelector<HTMLAnchorElement>(`a[href^="#withdraw/${id}"]`)
}

function button(label: string, scope: ParentNode) {
  const match = Array.from(scope.querySelectorAll('button')).find(el =>
    el.textContent.trim() === label || el.title === label || el.getAttribute('aria-label') === label)
  if (!match) throw new Error(`Missing button: ${label}`)
  return match
}

afterEach(() => {
  app?.unmount()
  root?.remove()
  vi.resetAllMocks()
})

describe('withdrawal monitor', () => {
  it('paginates one section while keeping the pending request actionable, and resets the cursor on a chain change', async () => {
    const pending = request('pending-id', { request_tx_id: 'ab'.repeat(32) })
    const history = Array.from({ length: 25 }, (_, i) => request(`history-${i}`, { status: i === 0 ? 'CANCELLED' : 'SIGNED' }))
    const signed = request('last-result', { status: 'SIGNED' })
    const empty = { section: 'all' as const, revision: 'r2', pending: page([]), jobs: page([]), completed: page([]) }
    fetchPage
      .mockResolvedValueOnce({ section: 'all', revision: 'r1', pending: page([pending]), jobs: page([]), completed: page(history, 26, 'after-25') })
      .mockResolvedValueOnce({ section: 'completed', revision: 'r1', completed: page([signed], 26) })
      .mockResolvedValueOnce(empty)
      .mockResolvedValueOnce(empty)
    const selectTx = vi.fn()
    await mount(selectTx)

    const results = link('history-0')!.closest('section')!
    expect(results.querySelector('header')?.textContent).toContain('26')
    expect(results.textContent).toContain(en.withdrawQueue.status.CANCELLED)
    expect(results.textContent).toContain(en.withdrawQueue.status.SIGNED)
    button(en.withdrawQueue.nextPage, results).click()
    await settle()
    expect(link('last-result')).toBeTruthy()
    expect(link('history-0')).toBeNull()
    button(en.withdrawQueue.inspectTx, link(pending.withdraw_id)!.closest('tr')!).click()
    expect(selectTx).toHaveBeenCalledExactlyOnceWith('0x' + pending.request_tx_id)

    const chain = root.querySelector('select')!
    chain.value = 'BTC'
    chain.dispatchEvent(new Event('change'))
    await settle()
    expect(link('last-result')).toBeNull()
    expect(link(pending.withdraw_id)).toBeNull()
    button(en.withdrawQueue.refresh, root).click()
    await settle()
    expect(fetchPage.mock.calls.map(args => args.slice(0, 5))).toEqual([
      ['node-1', 'all', '', '', 25], ['node-1', 'completed', '', 'after-25', 25],
      ['node-1', 'all', 'btc', '', 25], ['node-1', 'all', 'btc', '', 25],
    ])
    expect(subscribe).toHaveBeenCalledExactlyOnceWith('withdraw_monitor_v2', { node: 'node-1' }, expect.any(Function))
  })

  it('opens a signing job with a correctly denominated linked request, an off-page request and a visible queue blocker', async () => {
    const member = request('six-decimal-token', { asset: USDT, amount: '1234567', status: 'SIGNING' })
    const offPage = 'off-page-request'
    const blocked = request('blocked-request', { derived_status: 'WAIT_ACTIVE_VAULT' })
    const job: FrostWithdrawJobItem = {
      job_id: 'active-job', chain: 'eth', asset: ETH, total_amount: '12345000000000000000000',
      status: 'SIGNING', vault_id: 3, withdraw_count: 2, withdraw_ids: [member.withdraw_id, offPage],
    }
    fetchPage.mockResolvedValueOnce({
      section: 'all', revision: 'r3', pending: page([member]), completed: page([]),
      jobs: page([job]), unassigned_tasks: [blocked],
    })
    await mount()
    expect(link(blocked.withdraw_id)).toBeTruthy()
    expect(root.textContent).toContain(en.withdrawQueue.status.WAIT_ACTIVE_VAULT)
    expect(root.querySelector('.blocker-reason')).toBeNull()
    const openJob = button(job.job_id, root)
    const jobRow = openJob.closest('tr')!
    expect(jobRow.textContent).toContain(en.withdrawQueue.perRequest)
    expect(jobRow.textContent).not.toContain('12,345')
    openJob.click()
    await settle()
    const dialog = document.querySelector('dialog[open], [role="dialog"]')!
    const totalLabel = Array.from(dialog.querySelectorAll('dt')).find(label => label.textContent === en.withdrawQueue.jobTotal)!
    expect(totalLabel.nextElementSibling?.textContent?.trim()).toBe(en.withdrawQueue.perRequest)
    const memberLink = link(member.withdraw_id, dialog)
    expect(memberLink?.textContent).toContain('1.234567')
    expect(memberLink?.textContent).toContain('USDT')
    expect(link(offPage, dialog)?.getAttribute('href')).toBe(`#withdraw/${offPage}?node=node-1`)
    expect(fetchPage).toHaveBeenCalledTimes(1)
  })
})
