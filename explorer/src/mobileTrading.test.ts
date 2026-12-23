// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import zh from './locales/zh'

const chartMocks = vi.hoisted(() => ({
  constructed: vi.fn(),
  resize: vi.fn(),
  dispose: vi.fn(),
  setLocale: vi.fn(),
  setSymbol: vi.fn(),
  setCustomApi: vi.fn(),
  setPaneOptions: vi.fn(),
  setStyles: vi.fn(),
  setOffsetRightDistance: vi.fn(),
  subscribeAction: vi.fn(),
  applyNewData: vi.fn(),
  updateData: vi.fn(),
  setBarSpace: vi.fn(),
  scrollToRealTime: vi.fn(),
  scrollToTimestamp: vi.fn(),
  getVisibleRange: vi.fn(() => ({ from: 0, to: 0 })),
  removeOverlay: vi.fn(),
  createOverlay: vi.fn(),
  overrideOverlay: vi.fn(),
}))

vi.mock('klinecharts', () => ({
  ActionType: { OnVisibleRangeChange: 'onVisibleRangeChange' },
  FormatDateType: { XAxis: 'xAxis', Crosshair: 'crosshair' },
  TooltipShowRule: { FollowCross: 'follow_cross', Always: 'always' },
  registerOverlay: vi.fn(),
  registerXAxis: vi.fn(),
  utils: { calcTextWidth: () => 40 },
}))
vi.mock('@klinecharts/pro', () => ({
  KLineChartPro: class {
    constructor(opts: unknown) { chartMocks.constructed(opts) }
    setLocale = chartMocks.setLocale
    setSymbol = chartMocks.setSymbol
    dispose = chartMocks.dispose
    getChart() { return chartMocks }
  },
}))
vi.mock('@klinecharts/pro/dist/klinecharts-pro.css', () => ({ default: '' }))

import KLineChart from './components/KLineChart.vue'

class FakeResizeObserver {
  static instances: FakeResizeObserver[] = []
  cb: ResizeObserverCallback
  targets: Element[] = []
  constructor(cb: ResizeObserverCallback) {
    this.cb = cb
    FakeResizeObserver.instances.push(this)
  }
  observe(el: Element) { this.targets.push(el) }
  unobserve() {}
  disconnect() {}
  trigger(width: number, height: number) {
    this.cb([{ contentRect: { width, height } } as ResizeObserverEntry], this as unknown as ResizeObserver)
  }
}

describe('KLineChart hidden-tab lazy mount & resize recovery', () => {
  let app: App | undefined
  let root: HTMLDivElement
  const origRO = globalThis.ResizeObserver
  const origRAF = globalThis.requestAnimationFrame

  async function flush() {
    for (let i = 0; i < 10; i++) { await Promise.resolve(); await nextTick() }
  }

  beforeEach(() => {
    FakeResizeObserver.instances = []
    Object.values(chartMocks).forEach(fn => fn.mockClear())
    vi.stubGlobal('ResizeObserver', FakeResizeObserver)
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => { cb(0); return 1 })
    root = document.createElement('div')
    document.body.append(root)
  })

  afterEach(() => {
    app?.unmount()
    app = undefined
    root?.remove()
    vi.stubGlobal('ResizeObserver', origRO)
    vi.stubGlobal('requestAnimationFrame', origRAF)
  })

  it('defers mounting while hidden (0 width) and mounts/resizes cleanly when tab becomes visible', async () => {
    app = createApp(KLineChart, {
      marketKey: 'spot:FB_ETH.USDT',
      trades: [],
      title: 'Test Chart',
      emptyText: 'Empty',
    })
    app.use(createI18n({ legacy: false, locale: 'zh', messages: { en, zh }, missingWarn: false, fallbackWarn: false }))
    app.mount(root)
    await flush()

                                                                                               
    expect(chartMocks.constructed).not.toHaveBeenCalled()
    expect(FakeResizeObserver.instances.length).toBe(1)

                                                                    
    const host = root.querySelector<HTMLElement>('.pro-chart')!
    vi.spyOn(host, 'clientWidth', 'get').mockReturnValue(374)
    vi.spyOn(host, 'clientHeight', 'get').mockReturnValue(340)
    FakeResizeObserver.instances[0].trigger(374, 340)
    await vi.waitFor(() => {
      expect(chartMocks.constructed).toHaveBeenCalledTimes(1)
    }, { timeout: 2000 })
    expect(chartMocks.constructed.mock.calls[0][0]).toMatchObject({ drawingBarVisible: false })

                                                                   
    FakeResizeObserver.instances[0].trigger(0, 0)
    FakeResizeObserver.instances[0].trigger(374, 340)
    await flush()
    expect(chartMocks.constructed).toHaveBeenCalledTimes(1)
    expect(chartMocks.resize).toHaveBeenCalled()
  })
})
