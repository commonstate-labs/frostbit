import { createI18n } from 'vue-i18n'

type Locale = 'en' | 'zh'
const normalizeLocale = (lang: string): Locale => (lang.toLowerCase().startsWith('zh') ? 'zh' : 'en')

const savedLang = typeof localStorage !== 'undefined' ? localStorage.getItem('dex_explorer_lang') : null
const navLang = typeof navigator !== 'undefined' ? navigator.language : ''
export const initialLocale: Locale = normalizeLocale(savedLang || navLang || 'en')

const loaded = new Set<Locale>()
const inflight = new Map<Locale, Promise<void>>()

const i18n = createI18n({
  legacy: false,
  locale: initialLocale,
  fallbackLocale: 'en',
  messages: {},
})

export function ensureLocaleLoaded(lang: string): Promise<void> {
  const target = normalizeLocale(lang)
  if (loaded.has(target)) return Promise.resolve()
  const existing = inflight.get(target)
  if (existing) return existing
  const promise = (target === 'zh' ? import('./locales/zh') : import('./locales/en'))
    .then(mod => {
      i18n.global.setLocaleMessage(target, mod.default)
      loaded.add(target)
    })
    .finally(() => inflight.delete(target))
  inflight.set(target, promise)
  return promise
}

export default i18n
