// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import TxDetail from './components/TxDetail.vue'
import { setDetailNodeContext } from './detailRoutes'
import en from './locales/en'
import zh from './locales/zh'

const txId = `0x${'ab'.repeat(32)}`
let app: App | undefined
let root: HTMLDivElement

async function flush() { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }

async function mountTx(props: Record<string, unknown>, locale: 'zh' | 'en' = 'zh') {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp(TxDetail, props)
  app.use(createI18n({ legacy: false, locale, messages: { zh, en } }))
  app.mount(root)
  await flush()
}

beforeEach(() => {
  vi.useFakeTimers()
  history.replaceState(null, '', '/?from=home#trading')
  setDetailNodeContext('auto')
})
afterEach(() => {
  app?.unmount(); app = undefined
  root?.remove()
  setDetailNodeContext('')
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('TxDetail copy hash and copy full URL buttons', () => {
  it('copies raw tx hash and full shareable tx URL independently with timed feedback reset', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

    await mountTx({
      tx: { tx_id: txId, tx_type: 'Transfer', status: 'SUCCEED', executed_height: 42 },
      node: 'auto',
      presentation: 'page',
    }, 'zh')

                                                                           
    root.querySelector('h1')!.click()
    await flush()
    expect(writeText).not.toHaveBeenCalled()

    const hashBtn = root.querySelector<HTMLButtonElement>('[data-testid="tx-copy-hash"]')!
    const urlBtn = root.querySelector<HTMLButtonElement>('[data-testid="tx-copy-url"]')!
    expect(hashBtn.textContent).toContain('复制哈希')
    expect(urlBtn.textContent).toContain('复制链接')

    hashBtn.click()
    await flush()
    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText).toHaveBeenLastCalledWith(txId)
    expect(hashBtn.textContent).toContain('已复制哈希')

    urlBtn.click()
    await flush()
    expect(writeText).toHaveBeenCalledTimes(2)
    expect(writeText).toHaveBeenLastCalledWith(`${window.location.origin}/#tx/${txId}`)
    expect(urlBtn.textContent).toContain('已复制链接')

    await vi.advanceTimersByTimeAsync(1800)
    await flush()
    expect(urlBtn.textContent).toContain('复制链接')
  })

  it('includes explicit non-auto node in copied URL and hides URL button for invalid tx IDs', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

    await mountTx({
      tx: { tx_id: txId, tx_type: 'Transfer', status: 'SUCCEED' },
      node: '192.168.1.34:6000',
      presentation: 'inline',
    }, 'en')
    root.querySelector<HTMLButtonElement>('[data-testid="tx-copy-url"]')!.click()
    await flush()
    expect(writeText).toHaveBeenLastCalledWith(`${window.location.origin}/#tx/${txId}?node=192.168.1.34%3A6000`)

    app!.unmount(); root.remove()
    await mountTx({
      tx: { tx_id: 'invalid-tx-id', tx_type: 'Transfer', status: 'SUCCEED' },
      node: 'auto',
      presentation: 'inline',
    }, 'en')
    expect(root.querySelector('[data-testid="tx-copy-hash"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="tx-copy-url"]')).toBeNull()
  })

  it('falls back cleanly when clipboard API fails without unhandled rejections', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const execMock = vi.fn().mockReturnValue(false)
    ;(document as Document & { execCommand?: (cmd: string) => boolean }).execCommand = execMock

    await mountTx({
      tx: { tx_id: txId, tx_type: 'Transfer', status: 'SUCCEED' },
      node: 'auto',
      presentation: 'page',
    }, 'en')
    const urlBtn = root.querySelector<HTMLButtonElement>('[data-testid="tx-copy-url"]')!
    urlBtn.click()
    await flush()
    expect(execMock).toHaveBeenCalledWith('copy')
    expect(urlBtn.textContent).toContain('Copy Failed')
    expect(document.querySelector('textarea')).toBeNull()
  })
})
