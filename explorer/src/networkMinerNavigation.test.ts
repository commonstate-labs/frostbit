// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import ExplorerApp from './App.vue'
import en from './locales/en'

const mocks = vi.hoisted(() => ({ nodes: vi.fn(), preconnect: vi.fn(), subscribe: vi.fn(), unsubscribe: vi.fn(), status: vi.fn(), list: vi.fn(), unexpectedFetch: vi.fn() }))
vi.mock('./api', async original => ({ ...(await original<object>()), fetchNodes: mocks.nodes }))
vi.mock('./minerLifecycle', async original => ({ ...(await original<object>()), fetchMinerLifecycle: mocks.status, fetchMinerList: mocks.list }))
vi.mock('./useWebSocket', () => ({ preconnect: mocks.preconnect, subscribe: mocks.subscribe, unsubscribe: mocks.unsubscribe }))
vi.mock('./components/Local20WalletConnector.vue', () => ({ __esModule: true, default: { template: '<span />' } }))
vi.mock('./components/DocsCenterPanel.vue', () => ({
  __esModule: true,
  default: {
    emits: ['doc-title'],
    mounted() { (this as any).$emit('doc-title', window.location.hash === '#docs_center/wallet-setup' ? 'Wallet Setup & Connection' : 'Introduction') },
    template: '<div data-testid="docs-center" />',
  },
}))

let app: App | undefined
let root: HTMLDivElement
async function flush() { for (let i = 0; i < 15; i++) { await Promise.resolve(); await nextTick() } }
function route(hash: string) { history.replaceState(null, '', '/' + hash); window.dispatchEvent(new Event('hashchange')) }
async function mount(hash: string) {
  route(hash); root = document.createElement('div'); document.body.append(root)
  app = createApp(ExplorerApp); app.use(createI18n({ legacy: false, locale: 'en', messages: { en }, missingWarn: false, fallbackWarn: false })); app.mount(root); await flush()
}
beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset()
  localStorage.clear()
  mocks.nodes.mockResolvedValue({ nodes: Array.from({ length: 22 }, (_, i) => `node-${i}:6000`), count: 22, base_port: 6000 })
  mocks.status.mockRejectedValue(new Error('status fixture unavailable'))
  mocks.list.mockResolvedValue({ schema_version: 1, chain_id: '50120', node_address: `0x${'1'.repeat(40)}`, observed_height: '10', observed_block_id: 'b-10', consistent: true, state: 'all', items: [], has_more: false, scan_truncated: false })
  mocks.unexpectedFetch.mockRejectedValue(new Error('Unexpected extra request'))
  vi.stubGlobal('fetch', mocks.unexpectedFetch)
})
afterEach(() => { app?.unmount(); app = undefined; root?.remove(); route('#search'); vi.unstubAllGlobals() })

describe('public network and miner navigation', () => {
  it('keeps one bounded public network feed and exposes no operator controls', async () => {
    await mount('#overview')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="network-status"]')).not.toBeNull())
    await flush()
    const calls = mocks.subscribe.mock.calls.filter(call => call[0] === 'summary')
    expect(mocks.preconnect).toHaveBeenCalledTimes(1)
    expect(calls).toHaveLength(1)
    expect(calls[0][1].nodes).toHaveLength(6)
    expect(calls[0][1].include_block).toBe(false)
    expect(root.textContent).toContain('View miners')
    const minerNav = root.querySelector('.nav-btn[aria-label="Miners & validator status"]')
    expect(minerNav?.textContent?.trim()).toBe('Miners')
    expect(minerNav?.getAttribute('title')).toBe('Miners & validator status')
    expect(root.textContent).not.toMatch(/Private cluster|Authorize operator|Pause node|Stop Miner/)
    expect(mocks.unexpectedFetch).not.toHaveBeenCalled()
  })

  it('opens anonymous miners directory without login or control traffic', async () => {
    await mount('#miner_status')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="miner-status"]')).not.toBeNull())
    await flush()
    expect(mocks.list).toHaveBeenCalledTimes(1)
    expect(mocks.preconnect).not.toHaveBeenCalled()
    expect(mocks.subscribe).not.toHaveBeenCalled()
    expect(mocks.unexpectedFetch).not.toHaveBeenCalled()
    expect(root.querySelector('[data-testid="become-miner-link"]')?.getAttribute('href')).toBe('#docs_center/node-mining-deploy-join')
    expect(root.querySelector('[data-testid="miner-cli-guide"]')).toBeNull()
    expect(root.querySelector('[data-testid="private-operations"]')).toBeNull()
    expect(root.textContent).not.toMatch(/Authorize operator|Open operations/)
    route('#overview')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="network-status"]')).not.toBeNull())
    route('#miner_status')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="miner-status"]')).not.toBeNull())
    expect(mocks.unsubscribe).toHaveBeenCalledWith('summary', expect.any(Function))
    expect(mocks.unexpectedFetch).not.toHaveBeenCalled()
  })

  it.each(['', '#', '#unknown'])('defaults bare or invalid root entry (%s) to docs_center even with legacy localStorage tab', async initialHash => {
    localStorage.setItem('dex_explorer_active_tab', 'assets')
    await mount(initialHash)
    await vi.waitFor(() => expect(root.querySelector('[data-testid="docs-center"]')).not.toBeNull())
    await flush()
    expect(window.location.hash).toBe('#docs_center')
    expect(document.title).toBe('Introduction · Docs · FrostBit')
    expect(mocks.preconnect).not.toHaveBeenCalled()
    expect(mocks.subscribe).not.toHaveBeenCalled()
    expect(mocks.unexpectedFetch).not.toHaveBeenCalled()
  })

  it('preserves docs subpath on load and resets to docs_center when hash is cleared in-page without persisting tab', async () => {
    await mount('#docs_center/wallet-setup')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="docs-center"]')).not.toBeNull())
    await flush()
    expect(window.location.hash).toBe('#docs_center/wallet-setup')
    expect(document.title).toBe('Wallet Setup & Connection · Docs · FrostBit')

    const assetsNav = Array.from(root.querySelectorAll<HTMLButtonElement>('.nav-btn')).find(b => b.textContent?.includes('My assets'))!
    assetsNav.click()
    await flush()
    expect(window.location.hash).toBe('#assets')
    expect(localStorage.getItem('dex_explorer_active_tab')).toBeNull()

    route('')
    await vi.waitFor(() => expect(root.querySelector('[data-testid="docs-center"]')).not.toBeNull())
    expect(window.location.hash).toBe('#docs_center')
  })
})
