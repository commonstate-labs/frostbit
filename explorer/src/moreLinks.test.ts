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
vi.mock('./components/Local20WalletConnector.vue', () => ({ __esModule: true, default: { template: '<span />' } }))
vi.mock('./components/NetworkStatusPanel.vue', () => ({ __esModule: true, default: { template: '<div />' } }))
vi.mock('./components/BridgeProgressCapsule.vue', () => ({ __esModule: true, default: { template: '<span />' } }))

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
  vi.unstubAllGlobals()
})

it('shows locale-matched whitepaper video links in More menu and closes popover on click', async () => {
  await flush()
  const openMore = async () => {
    root.querySelector<HTMLButtonElement>('.nav-more-btn')!.click()
    await flush()
  }
  const resourceLinks = () => Array.from(root.querySelectorAll<HTMLAnchorElement>('.more-section:first-child .more-item'))

  await openMore()
  const zhLinks = resourceLinks()
  expect(zhLinks.map(a => a.textContent?.trim())).toEqual(['文档中心', '官方博客', '技术白皮书', '白皮书解读视频', 'GitHub 仓库'])
  expect(zhLinks[0].getAttribute('href')).toBe('/docs_center')
  expect(zhLinks[0].getAttribute('target')).toBeNull()
  const zhVideo = zhLinks[3]
  expect(zhVideo.getAttribute('href')).toBe('https://www.youtube.com/watch?v=N6YDcq_SE0Y')
  expect(zhVideo.getAttribute('target')).toBe('_blank')
  expect(zhVideo.getAttribute('rel')).toBe('noopener noreferrer')
  expect(zhVideo.getAttribute('role')).toBe('menuitem')

  root.querySelector<HTMLButtonElement>('.lang-toggle')!.click()
  await flush()
  if (!root.querySelector('.more-pop')) await openMore()
  const enLinks = resourceLinks()
  expect(enLinks.map(a => a.textContent?.trim())).toEqual(['Docs', 'Blog', 'Whitepaper', 'Whitepaper Video', 'GitHub'])
  const enVideo = enLinks[3]
  expect(enVideo.getAttribute('href')).toBe('https://www.youtube.com/watch?v=mDWFXoIRVmU')

  enVideo.addEventListener('click', e => e.preventDefault())
  enVideo.click()
  await flush()
  expect(root.querySelector('.more-pop')).toBeNull()
  expect(mocks.unexpectedFetch).not.toHaveBeenCalled()
})
