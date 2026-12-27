export type DocLang = 'en' | 'zh'

export type DocImage = {
  src: string
  alt: string
  caption?: string
}

export type DocSection = {
  heading: string
  level?: 2 | 3
  body?: string
  bullets?: string[]
  images?: DocImage[]
  code?: string
  codeLabel?: string
}

export type DocPage = {
  id: string
  title: string
  summary: string
  params?: { name: string; value: string }[]
  sections: DocSection[]
}

export type DocTreeNode = {
  id: string
  title: string
  docId?: string
  alias?: boolean
  children?: DocTreeNode[]
}

export type DocTrailItem = {
  id: string
  title: string
  docId?: string
}

export declare const DOCS_LAST_UPDATED: string
export declare const HOME_LAST_UPDATED: string
export declare const DOC_PUBLIC_ADDRESSES: Readonly<{
  orderbookLaunchAddress: string
  incentivePoolAddress: string
  teamPublicAddresses: readonly string[]
}>
export declare const zhDocTree: DocTreeNode[]
export declare const englishTreeTitles: Record<string, string>
export declare const validDocIds: ReadonlySet<string>

export declare function getLocalizedTree(lang: string): DocTreeNode[]
export declare function findDocTrail(
  nodes: DocTreeNode[],
  docId: string,
  options?: { skipAlias?: boolean },
  trail?: DocTrailItem[],
): DocTrailItem[] | null
export declare function findDocPath(
  nodes: DocTreeNode[],
  docId: string,
  options?: { skipAlias?: boolean },
): string[] | null
export declare function getCanonicalDocOrder(nodes?: DocTreeNode[]): string[]
export declare function staticDocPath(lang: string, docId?: string): string
export declare function escapeTableCell(value: string): string
export declare function codeLanguage(label?: string): string
export declare function docToMarkdown(doc: DocPage, lang: string): string
