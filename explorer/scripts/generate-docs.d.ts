export declare function escHtml(value: string): string
export declare function escXml(value: string): string
export declare function safeJsonLd(obj: unknown): string
export declare function rewriteDocHref(rawUrl: string, lang: 'en' | 'zh', validIds: Set<string>): string
export declare function renderInline(text: string, lang: 'en' | 'zh', validIds: Set<string>): string
export declare function renderZhRedirectPage(): string
export declare function validateDocCatalog(): { order: string[]; validIds: Set<string> }
export declare function renderSitemapXml(): string
export declare function generateDocsSite(options?: { outDir?: string; skillsDir?: string }): {
  written: string[]
  articleCount: number
  skillCount: number
  sitemapXml: string
}
