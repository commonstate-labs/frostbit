// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://192.168.1.34:22558"}
import { afterEach, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({ mount: vi.fn(), createApp: vi.fn(), appLoaded: vi.fn(), ensureLocaleLoaded: vi.fn() }))
vi.mock('vue', async importOriginal => ({
  ...(await importOriginal<typeof import('vue')>()),
  createApp: mocks.createApp,
}))
vi.mock('./i18n', () => ({ default: {}, initialLocale: 'en', ensureLocaleLoaded: mocks.ensureLocaleLoaded }))
vi.mock('./tooltip', () => ({ installTooltip: () => {} }))
vi.mock('./App.vue', () => { mocks.appLoaded(); return { default: {} } })
afterEach(() => { vi.unstubAllGlobals() })

it('mounts App in parallel with initial locale while keeping wallet config fail-closed until /api/wallet/network settles', async () => {
  let finishNetwork!: (response: Response) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(resolve => { finishNetwork = resolve })))
  mocks.ensureLocaleLoaded.mockResolvedValue(undefined)
  mocks.createApp.mockReturnValue({ use: () => ({ mount: mocks.mount }) })
  await import('./main')
  await vi.waitFor(() => expect(mocks.mount).toHaveBeenCalledWith('#app'))
  expect(mocks.ensureLocaleLoaded).toHaveBeenCalledExactlyOnceWith('en')
  expect(mocks.appLoaded).toHaveBeenCalledOnce()

  const network = await import('./local20Network')
  expect(network.local20NetworkConfigured).toBe(false)
  expect(network.isLocal20NetworkConfigured()).toBe(false)

  finishNetwork(Response.json({
    enabled: true, chain_id: 50120, public_origin: window.location.origin,
    rpc_url: `${window.location.origin}/rpc`, wallet_node: '192.168.1.34:6000',
    expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732',
  }))
  await vi.waitFor(() => expect(network.isLocal20NetworkConfigured()).toBe(true))
  expect(network.local20NetworkConfigured).toBe(true)
})
