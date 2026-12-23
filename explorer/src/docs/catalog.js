import { zhDocs } from './zh.js'
import { englishDocs } from './en.js'

export * from './meta.js'
export { zhDocs, englishDocs }

export function getLocalizedDocs(lang) {
  return lang === 'en' ? englishDocs : zhDocs
}
