// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import NetworkStatusPanel from './components/NetworkStatusPanel.vue'
import { explorerStore } from './explorerStore'
const mocks = vi.hoisted(() => ({ subscribe: vi.fn(), unsubscribe: vi.fn(), status: vi.fn(), distribution: vi.fn() }))
vi.mock('./useWebSocket', () => ({ subscribe: mocks.subscribe, unsubscribe: mocks.unsubscribe }))
vi.mock('./minerLifecycle', () => ({ fetchMinerLifecycle: mocks.status, fetchMinerDistribution: mocks.distribution }))
vi.mock('./components/MinerDistributionMap.vue', () => ({ default: {
  props: ['distribution', 'loading'],
  template: '<div data-testid="distribution" :data-loading="loading">{{ distribution?.total }}</div>',
} }))
let app: App | undefined
let root: HTMLDivElement
const props = reactive({ nodes: [] as string[], loading: false })
const status = (active = 18) => ({ consistent: true, observed_height: '9007199254740993', network: { active_count: active, probation_count: 1, exiting_count: 3 as number | undefined, processed_height: '9007199254740993' } })
async function flush() { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }
async function mount(count: number) {
  props.nodes = Array.from({ length: count }, (_, i) => `node-${i}:6000`)
  root = document.createElement('div'); document.body.append(root)
  app = createApp({ render: () => h(NetworkStatusPanel, props) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: {} }))
  app.mount(root); await flush()
}
beforeEach(() => {
  vi.useFakeTimers()
  mocks.subscribe.mockReset(); mocks.unsubscribe.mockReset(); mocks.status.mockReset().mockResolvedValue(status())
  mocks.distribution.mockReset().mockResolvedValue({ observed_height: '100', total: 20, unknown: 1, countries: { DE: 19 } })
  explorerStore.current = ''
})
afterEach(() => { app?.unmount(); app = undefined; root?.remove(); vi.useRealTimers(); vi.restoreAllMocks() })

describe('public network status', () => {
  it.each([5, 6, 7])('limits subscriptions to one six-source page (%i sources)', async count => {
    await mount(count)
    expect(mocks.subscribe).toHaveBeenCalledTimes(1)
    expect(mocks.subscribe.mock.calls[0][1].nodes).toHaveLength(Math.min(6, count))
    expect(mocks.subscribe.mock.calls[0][1].include_block).toBe(false)
    expect(root.querySelectorAll('[data-testid="network-node-row"]')).toHaveLength(Math.min(6, count))
    if (count === 7) {
      ;(root.querySelector('[data-testid="network-next"]') as HTMLButtonElement).click(); await flush()
      expect(mocks.unsubscribe).toHaveBeenCalledWith('summary', expect.any(Function))
      expect(mocks.subscribe.mock.calls[mocks.subscribe.mock.calls.length - 1]?.[1].nodes).toEqual(['node-6:6000'])
      expect(root.querySelectorAll('[data-testid="network-node-row"]')).toHaveLength(1)
      expect(mocks.status).toHaveBeenCalledTimes(1)                                                          
      expect(mocks.distribution).toHaveBeenCalledTimes(1)
      expect(root.querySelector('[data-testid="network-exiting"]')?.textContent).toBe('3')
    }
  })
  it('loads the map once per three minutes independently of status polls and non-reference nodes', async () => {
    await mount(0)
    expect(mocks.distribution).not.toHaveBeenCalled()
    props.nodes = ['first', 'second']; await flush()
    expect(mocks.distribution).toHaveBeenCalledExactlyOnceWith('first', { signal: expect.any(AbortSignal) })
    expect(root.querySelector('.network-metrics + .network-distribution + .sources-panel')).not.toBeNull()
    props.nodes = ['first', 'third']; await flush()
    await vi.advanceTimersByTimeAsync(179_999)
    expect(mocks.distribution).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(mocks.distribution).toHaveBeenCalledTimes(2)
    app!.unmount(); app = undefined
    await vi.advanceTimersByTimeAsync(180_000)
    expect(mocks.distribution).toHaveBeenCalledTimes(2)
  })
  it('retries the map independently after 30 seconds while keeping metrics and sources visible', async () => {
    mocks.distribution.mockRejectedValueOnce(new Error('No distribution'))
    await mount(7)
    const map = root.querySelector('[data-testid="distribution"]')!
    expect(map.getAttribute('data-loading')).toBe('false')
    expect(map.textContent).toBe('')
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    expect(root.querySelectorAll('[data-testid="network-node-row"]')).toHaveLength(6)
    expect(root.querySelector('.network-notice')).toBeNull()
    await vi.advanceTimersByTimeAsync(29_999)
    expect(mocks.distribution).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(map.textContent).toBe('20')
  })
  it('cancels in-flight map requests on source changes, hiding and disposal, ignoring stale results', async () => {
    const pending: Array<{ signal: AbortSignal; resolve: (data: unknown) => void }> = []
    mocks.distribution.mockImplementation((_node, { signal }) => new Promise(resolve => pending.push({ signal, resolve })))
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    await mount(7)
    const map = root.querySelector('[data-testid="distribution"]')!
    expect(map.getAttribute('data-loading')).toBe('true')
    props.nodes = ['replacement']; await flush()
    expect(pending[0].signal.aborted).toBe(true)
    expect(mocks.distribution).toHaveBeenLastCalledWith('replacement', { signal: pending[1].signal })
    explorerStore.current = 'https://another.example'; await flush()
    expect(pending[1].signal.aborted).toBe(true)
    visibility.mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange')); await flush()
    expect(pending[2].signal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(190_000)
    expect(mocks.distribution).toHaveBeenCalledTimes(3)
    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange')); await flush()
    pending[3].resolve({ total: 12 })
    pending[0].resolve({ total: 99 })
    await flush()
    expect(map.textContent).toBe('12')
    await vi.advanceTimersByTimeAsync(180_000)
    app!.unmount(); app = undefined
    expect(pending[4].signal.aborted).toBe(true)
  })
  it('keeps chain miner counts distinct from data sources and preserves large heights', async () => {
    await mount(20)
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    expect(root.querySelector('[data-testid="network-height"]')?.textContent).toBe('9007199254740993')
    expect(root.querySelector('[data-testid="network-exiting"]')?.textContent).toBe('3')
    expect(root.textContent).not.toContain('Configured data sources')
    expect(root.textContent).not.toContain('Explorer scope, not the miner count')
    expect(mocks.status).toHaveBeenCalledExactlyOnceWith('node-0:6000', '', { signal: expect.any(AbortSignal) })
    await vi.advanceTimersByTimeAsync(5000)
    expect(mocks.status).toHaveBeenCalledTimes(2)
    app!.unmount(); app = undefined
    const count = mocks.status.mock.calls.length
    await vi.advanceTimersByTimeAsync(20000)
    expect(mocks.status).toHaveBeenCalledTimes(count)
    expect(mocks.unsubscribe).toHaveBeenLastCalledWith('summary', expect.any(Function))
  })
  it.each([0, 4, undefined])('shows exiting count %s without substituting configured sources', async exiting => {
    const response = status()
    response.network.exiting_count = exiting
    mocks.status.mockResolvedValue(response)
    await mount(20)
    expect(root.querySelector('[data-testid="network-exiting"]')?.textContent).toBe(exiting === undefined ? '—' : String(exiting))
  })
  it('hides exiting count when the network snapshot height does not match', async () => {
    const response = status()
    response.network.processed_height = '9007199254740992'
    mocks.status.mockResolvedValue(response)
    await mount(20)
    expect(root.querySelector('[data-testid="network-exiting"]')?.textContent).toBe('—')
  })
  it('discards stale status after backend changes and clears unconfirmed counts', async () => {
    let resolveOld!: (value: unknown) => void
    mocks.status.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    await mount(7)
    const oldSignal = mocks.status.mock.calls[0][2].signal as AbortSignal
    explorerStore.current = 'https://next.example'
    await flush()
    expect(oldSignal.aborted).toBe(true)
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    resolveOld(status(99)); await flush()
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    mocks.status.mockResolvedValue({ ...status(50), consistent: false })
    await vi.advanceTimersByTimeAsync(5000); await flush()
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('—')
    expect(root.querySelector('[data-testid="network-exiting"]')?.textContent).toBe('—')
    expect(root.textContent).toContain('waiting for a consistent observation')
  })
  it('releases subscriptions and stops status polling while hidden without flashing empty', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    await mount(22)
    const callback = mocks.subscribe.mock.calls[0][2]
    callback({ nodes: [{ address: 'node-0:6000', current_height: 100, last_accepted_height: 98, is_miner: true, liveness_state: 1 }] })
    await flush()
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    expect(root.querySelector('tbody a')?.getAttribute('href')).toContain('/block/98?')
    const signal = mocks.status.mock.calls[0][2].signal as AbortSignal
    visibility.mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange')); await flush()
    expect(signal.aborted).toBe(true)
    expect(mocks.unsubscribe).toHaveBeenLastCalledWith('summary', expect.any(Function))
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    expect(root.querySelector('tbody a')?.getAttribute('href')).toContain('/block/98?')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(mocks.status).toHaveBeenCalledTimes(1)
    expect(mocks.subscribe).toHaveBeenCalledTimes(1)
    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange')); await flush()
    expect(root.querySelector('[data-testid="network-active"]')?.textContent).toBe('18')
    expect(root.querySelector('tbody a')?.getAttribute('href')).toContain('/block/98?')
    expect(mocks.status).toHaveBeenCalledTimes(2)
    expect(mocks.subscribe).toHaveBeenCalledTimes(2)
    expect(mocks.distribution).toHaveBeenCalledTimes(1)
    expect(mocks.subscribe.mock.calls[1][1].nodes).toHaveLength(6)
    expect(mocks.subscribe.mock.calls[1][1].include_block).toBe(false)
  })
  it('filters previous-page summary rows and links only finalized heights', async () => {
    await mount(7)
    const callback = mocks.subscribe.mock.calls[0][2]
    callback({ nodes: [{ address: 'node-0:6000', current_height: 100, last_accepted_height: 98, is_miner: true, liveness_state: 1 }] })
    await flush()
    expect(root.querySelector('tbody a')?.getAttribute('href')).toContain('/block/98?')
    ;(root.querySelector('[data-testid="network-next"]') as HTMLButtonElement).click(); await flush()
    callback({ nodes: [{ address: 'node-0:6000', last_accepted_height: 100 }] }); await flush()
    expect(root.querySelector('tbody a')).toBeNull()
    expect(root.querySelector('tbody')?.textContent).not.toContain('node-0:6000')
  })
})
