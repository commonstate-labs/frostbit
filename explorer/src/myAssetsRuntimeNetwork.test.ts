// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://192.168.1.34:22558"}
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import MyAssetsPanel from './components/MyAssetsPanel.vue'
import { loadLocal20Network, setLocal20ObservationNodes } from './local20Network'

const mocks = vi.hoisted(() => ({ fetchAddress: vi.fn(), importLocal20Assets: vi.fn() }))
vi.mock('./api', () => ({ fetchAddress: mocks.fetchAddress }))
vi.mock('./walletStore', () => ({ sendWalletTransaction: vi.fn() }))
vi.mock('./explorerStore', () => ({ baseHttp: () => '' }))
vi.mock('./local20Wallet', async () => {
  const { reactive } = await import('vue')
  return { local20ChainId: '0xc3c8', local20Wallet: reactive({
    address: '0x1111111111111111111111111111111111111111', chainId: '0xc3c8', walletId: 'metamask',
  }), getLocal20WalletName: (id: string) => id === 'metamask' ? 'MetaMask' : id, importLocal20Assets: mocks.importLocal20Assets, local20WalletErrorMessage: (error: Error) => error.message }
})
afterEach(() => { vi.unstubAllGlobals() })

it('loads the same-origin RPC registry while balances follow another approved observation node', async () => {
  const origin = 'http://192.168.1.34:22558'
  const asset = { assetId: '0x0000000000000000000000000000000000000000000000000000000000000003',
    address: '0x4944f4d56d5ec42704c4411b8cb20a792b6b24a7', name: 'FrostBit BTC', symbol: 'FBTC', decimals: 8,
    sourceChain: 'btc', image: `${origin}/rpc/assets/token-icons/btc.svg` }
  const fetcher = vi.fn(async (path: string) => Response.json(path === '/api/wallet/network' ? {
    enabled: true, chain_id: 50120, public_origin: origin, rpc_url: `${origin}/rpc`,
    wallet_node: '192.168.1.34:6000', expected_node_address: '0x18e543e347cf217dc43efda22667e40c22e56732',
  } : { chainId: 50120, assets: [asset] }))
  vi.stubGlobal('fetch', fetcher)
  await loadLocal20Network()
  setLocal20ObservationNodes(['192.168.1.9:6000'], true)
  mocks.fetchAddress.mockResolvedValue({ account: { address: '0x1111111111111111111111111111111111111111',
    exists: true, balances: { [FB_ASSET_ID]: { balance: '100000000' } }, is_miner: false } })
  mocks.importLocal20Assets.mockResolvedValue({ accepted: 1, failed: 0, completed: 1, total: 1, stopped: false })
  const root = document.createElement('div')
  document.body.appendChild(root)
  const app = createApp({ render: () => h(MyAssetsPanel, { node: '192.168.1.9:6000' }) })
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount(root)
  try {
    await vi.waitFor(() => expect(root.querySelector<HTMLButtonElement>('button[aria-label="Import all assets"]')?.disabled).toBe(false))
    expect(fetcher).toHaveBeenCalledWith(`${origin}/rpc/api/local-assets`, expect.objectContaining({ credentials: 'omit' }))
    expect(mocks.fetchAddress.mock.calls[0]?.[0]).toMatchObject({ node: '192.168.1.9:6000' })
    root.querySelector<HTMLButtonElement>('button[aria-label="Import all assets"]')!.click()
    await nextTick()
    expect(mocks.importLocal20Assets).toHaveBeenCalledWith('metamask', [expect.objectContaining({ image: asset.image })], expect.anything())
  } finally { app.unmount(); root.remove() }
})
