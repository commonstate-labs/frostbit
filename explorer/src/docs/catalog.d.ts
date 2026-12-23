import type { DocPage } from './meta'

export * from './meta'
export declare const zhDocs: DocPage[]
export declare const englishDocs: DocPage[]
export declare function getLocalizedDocs(lang: string): DocPage[]
