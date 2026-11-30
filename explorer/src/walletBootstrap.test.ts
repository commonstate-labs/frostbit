// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://192.168.1.34:22558"}
import { afterEach, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({ mount: vi.fn(), createApp: vi.fn(), appLoaded: vi.fn() }))
vi.mock('vue', () => ({ createApp: mocks.createApp }))
vi.mock('./i18n', () => ({ default: {} }))
vi.mock('./tooltip', () => ({ installTooltip: () => {} }))
vi.mock('./App.vue', () => { mocks.appLoaded(); return { default: {} } })
afterEach(() => { vi.unstubAllGlobals() })

it('imports and mounts wallet consumers only after the deployment configuration has settled', async () => {
  let finish!: (response: Response) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(resolve => { finish = resolve })))
  mocks.createApp.mockReturnValue({ use: () => ({ mount: mocks.mount }) })
  await import('./main')
  expect(mocks.appLoaded).not.toHaveBeenCalled()
  expect(mocks.mount).not.toHaveBeenCalled()
  finish(Response.json({ enabled: true, chain_id: 50120, public_origin: window.location.origin,
    rpc_url: `${window.location.origin}/rpc`, wallet_node: '192.168.1.34:6000',
    expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732' }))
  await vi.waitFor(() => expect(mocks.mount).toHaveBeenCalledWith('#app'))
  expect((await import('./local20Network')).local20NetworkConfigured).toBe(true)
})
