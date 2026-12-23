// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import AssetIcon from './components/AssetIcon.vue'
import { assetMetadataForAddress, enrichAsset } from './assetMetadata'
import { getKnownDecimals } from './utils'
import { hexToBase64 } from './tokenMetadata'

const mocks = vi.hoisted(() => ({ acquire: vi.fn() }))
vi.mock('./safeTokenIcon', () => ({ acquireTokenIcon: mocks.acquire }))
afterEach(() => { vi.unstubAllGlobals(); mocks.acquire.mockReset() })

it('loads a native icon only while visible and renders only the verified blob URL', async () => {
  let intersect: ((entries: Array<{ isIntersecting: boolean }>) => void) | undefined
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof intersect) { intersect = callback }
    observe() {} disconnect() {}
  })
  const release = vi.fn()
  mocks.acquire.mockResolvedValue({ url: 'blob:verified-only', release })
  const address = '0x' + 'e'.repeat(64)
  enrichAsset({ address, type: 'native', metadata: {
    version: 1, name: '<img src=x onerror=alert(1)>', symbol: 'FB', decimals: 8,
    icon_uri: 'https://example.invalid/token.png', icon_sha256: hexToBase64('0x' + '11'.repeat(32)),
  } })
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp({ render: () => h(AssetIcon, { asset: address }) })
  app.mount(root)
  expect(mocks.acquire).not.toHaveBeenCalled()
  expect(root.querySelector('img')).toBeNull()
  intersect!([{ isIntersecting: true }])
  await nextTick(); await Promise.resolve(); await nextTick()
  expect(mocks.acquire).toHaveBeenCalledExactlyOnceWith('https://example.invalid/token.png', '0x' + '11'.repeat(32), { signal: expect.any(AbortSignal) })
  expect(root.querySelector('.asset-icon-img')?.getAttribute('src')).toBe('blob:verified-only')
  expect(root.querySelector('.asset-chain-badge')).toBeNull()
  intersect!([{ isIntersecting: false }])
  await nextTick()
  expect(release).toHaveBeenCalledOnce()
  expect(root.querySelector('img')).toBeNull()
  app.unmount(); root.remove()
})

it('cannot borrow an official icon or chain badge through a native token symbol or extra metadata keys', () => {
  const address = '0x' + 'f'.repeat(64)
  enrichAsset({ address, type: 'native', metadata: {
    version: 1, name: 'Pretend Bitcoin', symbol: 'BTC', decimals: 8,
    ...{ icon_asset: 'BTC', icon_url: 'javascript:alert(1)', native_token: false },
  } })
  const root = document.createElement('div')
  const app = createApp({ render: () => h(AssetIcon, { asset: address }) })
  app.mount(root)
  expect(root.querySelector('img')).toBeNull()
  expect(mocks.acquire).not.toHaveBeenCalled()
  app.unmount()
})

it('keeps confirmed metadata and arithmetic when icon download or decoding fails', async () => {
  let visible!: (entries: Array<{ isIntersecting: boolean }>) => void
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof visible) { visible = callback }
    observe() {} disconnect() {}
  })
  mocks.acquire.mockRejectedValue(new Error('Invalid image dimensions'))
  const address = '0x' + '9'.repeat(64)
  enrichAsset({ address, type: 'native', metadata: { version: 1, name: 'Retained', symbol: 'KEEP', decimals: 6,
    icon_uri: 'https://example.invalid/invalid.png', icon_sha256: hexToBase64('0x' + '11'.repeat(32)) } })
  const root = document.createElement('div')
  const app = createApp({ render: () => h(AssetIcon, { asset: address }) })
  app.mount(root)
  visible([{ isIntersecting: true }])
  await nextTick(); await Promise.resolve(); await nextTick()
  expect(root.querySelector('img')).toBeNull()
  expect(root.querySelector('.asset-icon')?.getAttribute('title')).toContain('Invalid image dimensions')
  expect(assetMetadataForAddress(address)).toMatchObject({ name: 'Retained', symbol: 'KEEP', source: 'chain' })
  expect(getKnownDecimals(address)).toBe(6)
  app.unmount()
})

it('renders bundled stock/metal/crypto logos for canonical Oracle codes while still blocking 0x spoof tokens', () => {
  for (const code of ['NVDA', 'AAPL', 'TSLA', 'MSFT', 'GOOG', 'BRK.B', 'XAU', 'XAG', 'SOL', 'SPY']) {
    const root = document.createElement('div')
    const app = createApp({ render: () => h(AssetIcon, { asset: code }) })
    app.mount(root)
    expect(root.querySelector('.asset-icon-img')?.getAttribute('src'), `missing bundled icon for ${code}`).toBeTruthy()
    app.unmount()
  }
  const spoof = '0x' + 'a'.repeat(64)
  enrichAsset({ address: spoof, type: 'native', metadata: { version: 1, name: 'Fake Nvidia', symbol: 'NVDA', decimals: 8 } })
  const root = document.createElement('div')
  const app = createApp({ render: () => h(AssetIcon, { asset: spoof }) })
  app.mount(root)
  expect(root.querySelector('img')).toBeNull()
  app.unmount()
})
