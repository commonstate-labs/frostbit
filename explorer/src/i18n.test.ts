// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'

describe('i18n lazy locale loading', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
  })

  it('loads only the requested locale on demand, deduplicates inflight loads, and avoids raw keys on switch', async () => {
    localStorage.setItem('dex_explorer_lang', 'en')
    const { default: i18n, initialLocale, ensureLocaleLoaded } = await import('./i18n')
    expect(initialLocale).toBe('en')
    expect(Object.keys(i18n.global.getLocaleMessage('en'))).toHaveLength(0)
    expect(Object.keys(i18n.global.getLocaleMessage('zh'))).toHaveLength(0)

    await Promise.all([ensureLocaleLoaded('en'), ensureLocaleLoaded('en')])
    expect(Object.keys(i18n.global.getLocaleMessage('en')).length).toBeGreaterThan(0)
    expect(Object.keys(i18n.global.getLocaleMessage('zh'))).toHaveLength(0)
    expect(i18n.global.t('hero.title')).toBe('FrostBit')

    await ensureLocaleLoaded('zh')
    i18n.global.locale.value = 'zh'
    expect(Object.keys(i18n.global.getLocaleMessage('zh')).length).toBeGreaterThan(0)
    expect(i18n.global.t('nav.docs_center')).toBe('文档中心')
    expect(i18n.global.t('nav.docs_center')).not.toBe('nav.docs_center')
  })
})
