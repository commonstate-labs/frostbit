// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import MinerEarningsPanel from './components/MinerEarningsPanel.vue'
import { explorerStore } from './explorerStore'
import { MinerEarningsRequestError, type MinerEarningsView } from './minerEarnings'

const mocks = vi.hoisted(() => ({ fetch: vi.fn() }))
vi.mock('./minerEarnings', async original => ({ ...(await original<object>()), fetchMinerEarnings: mocks.fetch }))
const address = `0x${'ab'.repeat(20)}`, other = `0x${'cd'.repeat(20)}`, payout = `0x${'ef'.repeat(20)}`
const unknown = `0x${'ac'.repeat(32)}`
const asset = { asset_id: FB_ASSET_ID, block_proposer: '900719925474099312345678', block_active: '1', spot_fee: '2', total: '900719925474099312345681' }
const block = { height: '9007199254740993123', block_id: 'block-9007199254740993123-abc', fb_reward: '900719925474099312345678', reward_address: payout, spot_fee_asset_count: '2' }
const reward = { height: block.height, block_id: block.block_id, kind: 'BLOCK_PROPOSER', asset_id: FB_ASSET_ID, amount: block.fb_reward, reward_address: payout }
function page(view: MinerEarningsView = 'summary', changes: object = {}) {
  return { schema_version: 1, generation: 'gen-a', source_node: 'earnings-source:1234', address,
    first_height: '42', indexed_height: block.height, indexed_block_id: block.block_id, partial: true, missing_blocks: '5', produced_blocks: '9007199254740993122',
    retention_limit: 1000, detail_available: true, detail_pruned: false, retained_from_height: '0', fb: asset,
    items: view === 'summary' ? [asset, { asset_id: unknown, block_proposer: '0', block_active: '0', spot_fee: '999999999999999999999999999', total: '999999999999999999999999999' }] : view === 'blocks' ? [block] : [reward],
    has_more: false, next_cursor: '', ...changes }
}
let app: App | undefined, root: HTMLDivElement
let props: { address: string; refreshToken: number; visible: boolean }
async function flush() { for (let i = 0; i < 16; i++) { await Promise.resolve(); await nextTick() } }
async function mount(values: Partial<typeof props> = {}) {
  props = reactive({ address, refreshToken: 1, visible: true, ...values })
  root = document.createElement('div'); document.body.append(root)
  app = createApp({ render: () => h(MinerEarningsPanel, props) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en: {} } }))
  app.mount(root); await flush()
}
function get(id: string) { return root.querySelector(`[data-testid="${id}"]`) as HTMLElement | null }
async function click(id: string) { (get(id) as HTMLButtonElement).click(); await flush() }
beforeEach(() => {
  vi.useFakeTimers(); explorerStore.current = ''; mocks.fetch.mockReset()
  mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView) => page(view, { address: _address }))
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
})
afterEach(() => { app?.unmount(); app = undefined; root?.remove(); vi.restoreAllMocks(); vi.useRealTimers(); explorerStore.current = '' })

describe('miner earnings display and bounded pagination', () => {
  it('renders exact totals, distinct assets, source and historical limits without inventing timestamps', async () => {
    await mount()
    expect(get('miner-produced-count')?.textContent).toBe('9007199254740993122')
    expect(get('miner-proposer-income')?.textContent).toContain('9007199254740993.12345678')
    expect(get('miner-active-income')?.textContent).toContain('0.00000001')
    expect(get('earnings-coverage')?.textContent).toContain('#42–#9007199254740993123')
    expect(get('earnings-coverage')?.textContent).toContain('earnings-source:1234')
    expect(get('earnings-coverage')?.textContent).toContain('Uncovered blocks 5')
    const assetRows = root.querySelectorAll('[data-testid="earnings-asset-row"]')
    expect(assetRows).toHaveLength(2)
    expect(assetRows[1]?.textContent).toContain(unknown)
    expect(assetRows[1]?.textContent).toContain('999999999999999999999999999')
    expect(assetRows[1]?.textContent).toContain('raw units')
    expect(get('miner-block-row')?.textContent).toContain('9007199254740993.12345678 FB')
    expect(get('miner-block-row')?.textContent).toContain('2 assets')
    expect(get('miner-block-row')?.querySelector(`a[title="${payout}"]`)).not.toBeNull()
    expect(root.textContent).toContain('runtime fees')
    expect(root.textContent).toContain('1,000')
    expect(root.querySelector('time')).toBeNull()
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
    expect(mocks.fetch.mock.calls.map(call => call[1])).toEqual(['summary', 'blocks'])
  })

  it('uses common FB totals when the asset page excludes FB and never accumulates previous pages', async () => {
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView, options: { cursor?: string }) => {
      if (view === 'summary') return options.cursor ? page(view, { items: [{ ...asset, asset_id: 'BTC' }] }) : page(view, { has_more: true, next_cursor: 'asset-2' })
      return page(view)
    })
    await mount(); await click('asset-next')
    expect(root.querySelectorAll('[data-testid="earnings-asset-row"]')).toHaveLength(1)
    expect(get('miner-proposer-income')?.textContent).toContain('9007199254740993.12345678')
    expect(mocks.fetch.mock.calls[2]?.[2].cursor).toBe('asset-2')
    await click('asset-first')
    expect(root.querySelectorAll('[data-testid="earnings-asset-row"]')).toHaveLength(2)
  })

  it('loads only current list page, detail page on demand, and clears details across tabs', async () => {
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView, options: { cursor?: string; height?: string }) => {
      if (view === 'blocks') return options.cursor ? page(view, { items: [{ ...block, height: '55', block_id: 'block-55' }], detail_pruned: true }) : page(view, { has_more: true, next_cursor: 'blocks-2' })
      if (view === 'rewards' && options.height) return options.cursor ? page(view, { items: [{ ...reward, height: options.height, kind: 'SPOT_FEE', asset_id: unknown, amount: '1' }], detail_pruned: true }) : page(view, { has_more: true, next_cursor: 'detail-2' })
      return page(view)
    })
    await mount(); expect(mocks.fetch).toHaveBeenCalledTimes(2)
    await click('block-rewards-open')
    expect(mocks.fetch).toHaveBeenCalledTimes(3)
    expect(mocks.fetch.mock.calls[2]?.[2].height).toBe(block.height)
    expect(get('block-reward-row')?.textContent).toContain(payout)
    await click('block-rewards-next')
    expect(mocks.fetch.mock.calls[3]?.[2]).toMatchObject({ height: block.height, cursor: 'detail-2' })
    expect(root.querySelectorAll('[data-testid="block-reward-row"]')).toHaveLength(1)
    expect(get('block-rewards-partial')).not.toBeNull()
    await click('earnings-next')
    expect(get('block-reward-details')).toBeNull()
    expect(get('miner-block-row')?.textContent).toContain('#55')
    expect(root.querySelectorAll('[data-testid="miner-block-row"]')).toHaveLength(1)
    expect(get('earnings-pruned')).not.toBeNull()
    await click('earnings-tab-rewards')
    expect(get('miner-block-row')).toBeNull(); expect(get('miner-reward-row')).not.toBeNull()
    expect(mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[2].cursor).toBe('')
  })

  it('shows ready empty history separately from an index that is not ready', async () => {
    const zero = { asset_id: FB_ASSET_ID, block_proposer: '0', block_active: '0', spot_fee: '0', total: '0' }
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView) => page(view, { items: [], fb: zero, produced_blocks: '0' }))
    await mount(); expect(get('earnings-empty')).not.toBeNull(); expect(get('miner-produced-count')?.textContent).toBe('0')
    mocks.fetch.mockRejectedValue(new MinerEarningsRequestError(503, 'EARNINGS_NOT_READY', 'not ready'))
    props.refreshToken++; await flush()
    expect(get('miner-produced-count')).toBeNull()
    expect(get('earnings-error')?.textContent).toContain('not ready')
  })

  it('shows a successful zero-reward block without a fabricated recipient', async () => {
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView) => page(view, view === 'blocks' ? { items: [{ ...block, reward_address: '', fb_reward: '0', spot_fee_asset_count: '0' }] } : {}))
    await mount()
    expect(get('miner-block-row')?.textContent).toContain('No reward')
    expect(get('miner-block-row')?.textContent).toContain('0 FB')
    expect(get('miner-block-row')?.querySelector('a[href*="address"]')).toBeNull()
  })

  it('labels the list snapshot height independently when the chain advances after totals', async () => {
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView) => page(view, { indexed_height: view === 'summary' ? '9007199254740993123' : '9007199254740993124' }))
    await mount()
    expect(get('earnings-coverage')?.textContent).toContain('#9007199254740993123')
    expect(get('records-indexed-height')?.textContent).toContain('#9007199254740993124')
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
  })
})

describe('miner earnings request scope and lifecycle', () => {
  it('aborts old address and source requests and ignores their late responses even with shared payout address', async () => {
    let resolveOld!: (value: unknown) => void
    mocks.fetch.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    await mount()
    const oldSignal = mocks.fetch.mock.calls[0]?.[2].signal as AbortSignal
    props.address = other; await flush()
    expect(oldSignal.aborted).toBe(true)
    expect(mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[0]).toBe(other)
    resolveOld(page('summary', { produced_blocks: '99' })); await flush()
    expect(get('miner-produced-count')?.textContent).not.toBe('99')
    await click('block-rewards-open')
    const sourceSignal = mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[2].signal as AbortSignal
    explorerStore.current = 'https://another-explorer.example'; await flush()
    expect(sourceSignal.aborted).toBe(true)
    expect(get('block-reward-details')).toBeNull()
    expect(mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 2]?.[2].cursor).toBe('')
  })

  it('drops old cursors and details when generation or index source changes', async () => {
    let generation = 'g1', source = 'source-1'
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView, options: { cursor?: string }) => page(view, { generation, source_node: source,
      has_more: !options.cursor, next_cursor: options.cursor ? '' : `${view}-next` }))
    await mount(); await click('asset-next'); await click('earnings-next'); await click('block-rewards-open')
    generation = 'g2'; source = 'source-2'
    const before = mocks.fetch.mock.calls.length
    props.refreshToken++; await flush()
    const calls = mocks.fetch.mock.calls.slice(before)
    expect(calls.map(call => [call[1], call[2].cursor || ''])).toEqual([['summary', 'summary-next'], ['summary', ''], ['blocks', '']])
    expect(get('block-reward-details')).toBeNull()
    expect(get('earnings-coverage')?.textContent).toContain('source-2')
    expect((get('earnings-first') as HTMLButtonElement).disabled).toBe(true)
  })

  it('recovers an expired cursor once and refuses to mix a changed source between responses', async () => {
    await mount()
    mocks.fetch.mockRejectedValueOnce(new MinerEarningsRequestError(409, 'INVALID_CURSOR', 'expired'))
    const before = mocks.fetch.mock.calls.length
    props.refreshToken++; await flush()
    expect(mocks.fetch.mock.calls.length - before).toBe(3)
    mocks.fetch.mockImplementation(async (_address: string, view: MinerEarningsView) => page(view, { generation: view }))
    const changing = mocks.fetch.mock.calls.length
    props.refreshToken++; await flush()
    expect(mocks.fetch.mock.calls.length - changing).toBe(4)
    expect(get('miner-produced-count')).toBeNull()
    expect(get('earnings-error')?.textContent).toContain('source is changing')
  })

  it('ignores an aborted detail and clears old totals if the detail detects an unavailable index', async () => {
    await mount()
    let resolveDetail!: (value: unknown) => void
    mocks.fetch.mockImplementationOnce(() => new Promise(resolve => { resolveDetail = resolve }))
    await click('block-rewards-open')
    const signal = mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[2].signal as AbortSignal
    await click('block-rewards-close'); expect(signal.aborted).toBe(true)
    resolveDetail(page('rewards')); await flush(); expect(get('block-reward-details')).toBeNull()
    mocks.fetch.mockRejectedValueOnce(new MinerEarningsRequestError(503, 'EARNINGS_NOT_READY', 'switching'))
    await click('block-rewards-open')
    expect(get('miner-produced-count')).toBeNull()
    expect(get('earnings-error')?.textContent).toContain('not ready')
  })

  it('uses two requests per refresh, no timer of its own, zero hidden work and aborts on unmount', async () => {
    await mount(); expect(mocks.fetch).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(30_000); expect(mocks.fetch).toHaveBeenCalledTimes(2)
    props.refreshToken++; await flush(); expect(mocks.fetch).toHaveBeenCalledTimes(4)
    const current = mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[2].signal as AbortSignal
    props.visible = false; await flush(); expect(current.aborted).toBe(true)
    props.refreshToken++; await flush(); await vi.advanceTimersByTimeAsync(30_000)
    expect(mocks.fetch).toHaveBeenCalledTimes(4)
    expect(get('miner-produced-count')).toBeNull()
    props.visible = true; await flush(); expect(mocks.fetch).toHaveBeenCalledTimes(6)
    const latest = mocks.fetch.mock.calls[mocks.fetch.mock.calls.length - 1]?.[2].signal as AbortSignal
    app!.unmount(); app = undefined; expect(latest.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(30_000); expect(mocks.fetch).toHaveBeenCalledTimes(6)
  })

  it('never requests invalid identities or a hidden initial page', async () => {
    await mount({ visible: false }); expect(mocks.fetch).not.toHaveBeenCalled()
    props.address = 'invalid'; props.visible = true; await flush(); expect(mocks.fetch).not.toHaveBeenCalled()
  })

  it('coalesces simultaneous identity and refresh changes into a single new request sequence', async () => {
    await mount()
    props.address = other; props.refreshToken++; await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(4)
    expect(mocks.fetch.mock.calls.slice(2).map(call => call[0])).toEqual([other, other])
  })

  it('allows a slow response to finish across polling ticks while preserving identity cancellation', async () => {
    let finish!: (value: unknown) => void
    mocks.fetch.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await mount()
    const signal = mocks.fetch.mock.calls[0]?.[2].signal as AbortSignal
    await vi.advanceTimersByTimeAsync(5000); props.refreshToken++; await flush()
    await vi.advanceTimersByTimeAsync(5000); props.refreshToken++; await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
    expect(signal.aborted).toBe(false)
    finish(page()); await flush()
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
    expect(get('miner-block-row')).not.toBeNull()
    props.refreshToken++; await flush(); expect(mocks.fetch).toHaveBeenCalledTimes(4)

    mocks.fetch.mockImplementationOnce(() => new Promise(() => {}))
    props.refreshToken++; await flush()
    const pending = mocks.fetch.mock.calls[4]?.[2].signal as AbortSignal
    props.address = other; props.refreshToken++; await flush()
    expect(pending.aborted).toBe(true)
    expect(mocks.fetch.mock.calls.slice(5).map(call => call[0])).toEqual([other, other])
  })
})
