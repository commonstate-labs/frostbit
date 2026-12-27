// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import ExplorerApp from './App.vue'
import en from './locales/en'
import zh from './locales/zh'

const mocks = vi.hoisted(() => ({ nodes: vi.fn(), preconnect: vi.fn(), subscribe: vi.fn(), unsubscribe: vi.fn(), unexpectedFetch: vi.fn() }))
vi.mock('./api', async original => ({ ...(await original<object>()), fetchNodes: mocks.nodes }))
vi.mock('./useWebSocket', () => ({ preconnect: mocks.preconnect, subscribe: mocks.subscribe, unsubscribe: mocks.unsubscribe }))
vi.mock('./components/Local20WalletConnector.vue', () => ({ __esModule: true, default: { template: '<span data-testid="third-party-wallet" />' } }))
vi.mock('./components/NetworkStatusPanel.vue', () => ({ __esModule: true, default: { template: '<div />' } }))
vi.mock('./components/BridgeProgressCapsule.vue', () => ({ __esModule: true, default: { template: '<span />' } }))
vi.mock('./components/TradingPanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="trading-stub" />' } }))
vi.mock('./components/FuturesPanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="futures-stub" />' } }))
vi.mock('./components/BridgePanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="bridge-stub" />' } }))
vi.mock('./components/MyAssetsPanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="assets-stub" />' } }))
vi.mock('./components/SearchPanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="search-stub" />' } }))
vi.mock('./components/CampaignsPanel.vue', () => ({ __esModule: true, default: { template: '<div data-testid="campaigns-stub" />' } }))

let app: App | undefined
let root: HTMLDivElement
async function flush() { for (let i = 0; i < 10; i++) { await Promise.resolve(); await nextTick() } }

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset()
  localStorage.clear()
  mocks.nodes.mockResolvedValue({ nodes: ['node-0:6000'], count: 1, base_port: 6000 })
  mocks.unexpectedFetch.mockRejectedValue(new Error('Unexpected extra request'))
  vi.stubGlobal('fetch', mocks.unexpectedFetch)
  history.replaceState(null, '', '/overview')
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(ExplorerApp)
  app.use(createI18n({ legacy: false, locale: 'zh', messages: { en, zh }, missingWarn: false, fallbackWarn: false }))
  app.mount(root)
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  document.body.classList.remove('m-scroll-lock')
  vi.unstubAllGlobals()
})

it('navigates primary tabs via mobile tabbar and opens full drawer without polluting desktop selectors', async () => {
  await flush()

  const tabBtns = Array.from(root.querySelectorAll<HTMLButtonElement>('.m-tab-btn'))
  expect(tabBtns.map(b => b.textContent?.trim())).toEqual(['交易', '跨链', '资产', '浏览器', '更多'])
  expect(root.querySelector('#m-nav-drawer')).toBeNull()
                                                                 
  expect(tabBtns[4].classList.contains('has-secondary')).toBe(true)

                             
  tabBtns[0].click()
  await flush()
  expect(location.pathname).toBe('/trading')
  expect(tabBtns[0].classList.contains('active')).toBe(true)
  expect(tabBtns[4].classList.contains('has-secondary')).toBe(false)

                                       
  root.querySelector<HTMLButtonElement>('.m-menu-btn')!.click()
  await flush()
  expect(root.querySelector('#m-nav-drawer')).not.toBeNull()
  expect(document.body.classList.contains('m-scroll-lock')).toBe(true)

                                                               
  const drawerTabs = Array.from(root.querySelectorAll<HTMLButtonElement>('.m-drawer-tab'))
  expect(drawerTabs.length).toBe(16)
  expect(root.querySelectorAll('.m-drawer-panel .nav-btn').length).toBe(0)
  expect(root.querySelectorAll('.m-drawer-panel .lang-toggle').length).toBe(0)
  expect(root.querySelectorAll('.m-drawer-panel .more-item').length).toBe(0)

                                
  root.querySelector<HTMLButtonElement>('.m-drawer-lang-btn')!.click()
  await flush()
  expect(Array.from(root.querySelectorAll<HTMLButtonElement>('.m-tab-btn')).map(b => b.textContent?.trim()))
    .toEqual(['Trade', 'Bridge', 'Assets', 'Explore', 'More'])

                                                                           
  const campaignsBtn = drawerTabs.find(b => b.textContent?.trim() === 'Campaigns')!
  campaignsBtn.click()
  await flush()
  expect(location.pathname).toBe('/campaigns')
  expect(root.querySelector('.m-menu-btn')?.getAttribute('aria-expanded')).toBe('false')
  expect(document.body.classList.contains('m-scroll-lock')).toBe(false)
  await new Promise(resolve => setTimeout(resolve, 260))
  expect(root.querySelector('#m-nav-drawer')).toBeNull()

                         
  tabBtns[4].click()
  await flush()
  expect(root.querySelector('#m-nav-drawer')).not.toBeNull()
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  await flush()
  expect(root.querySelector('.m-menu-btn')?.getAttribute('aria-expanded')).toBe('false')
  expect(document.body.classList.contains('m-scroll-lock')).toBe(false)
  await new Promise(resolve => setTimeout(resolve, 260))
  expect(root.querySelector('#m-nav-drawer')).toBeNull()
})
