import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterEach, describe, expect, it } from 'vitest'
import { DOCS_LAST_UPDATED, DOC_PUBLIC_ADDRESSES, getCanonicalDocOrder, getLocalizedDocs } from './docs/catalog'
import {
  generateDocsSite,
  renderSitemapXml,
  rewriteDocHref,
  validateDocCatalog,
} from '../scripts/generate-docs.js'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const EXPLORER_INDEX = path.resolve(HERE, '..', 'index.html')
const PUBLIC_SITEMAP = path.resolve(HERE, '..', 'public', 'sitemap.xml')
const tempDirs: string[] = []

afterEach(() => {
  while (tempDirs.length) {
    fs.rmSync(tempDirs.pop()!, { recursive: true, force: true })
  }
})

function extractJsonLd(html: string) {
  const match = html.match(/<script type="application\/ld\+json">([\s\S]*?)<\/script>/)
  expect(match).not.toBeNull()
  return JSON.parse(match![1])
}

describe('static SEO documentation generator', () => {
  it('validates bilingual catalog parity and rejects broken internal doc links', () => {
    const { order, validIds } = validateDocCatalog()
    expect(order.length).toBe(40)
    expect(getLocalizedDocs('en').length).toBe(40)
    expect(getLocalizedDocs('zh').length).toBe(40)
    expect(getCanonicalDocOrder().length).toBe(40)

    expect(rewriteDocHref('#docs_center', 'en', validIds)).toBe('/docs/')
    expect(rewriteDocHref('#docs_center', 'zh', validIds)).toBe('/zh/docs/')
    expect(rewriteDocHref('#docs_center/wallet-setup', 'en', validIds)).toBe('/docs/wallet-setup/')
    expect(rewriteDocHref('#docs_center/wallet-setup', 'zh', validIds)).toBe('/zh/docs/wallet-setup/')
    expect(rewriteDocHref('#trading', 'en', validIds)).toBe('/trading')
    expect(() => rewriteDocHref('#docs_center/does-not-exist', 'en', validIds)).toThrow(/Broken internal documentation link/)
  })

  it('generates 89 deterministic static SEO & AI discovery files with valid metadata, JSON-LD, FAQPage, and skills', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'frostbit-docs-seo-'))
    tempDirs.push(tmp)

    const result = generateDocsSite({ outDir: tmp })
    expect(result.articleCount).toBe(40)
    expect(result.skillCount).toBe(2)
    expect(result.written.length).toBe(89)
    expect(fs.existsSync(path.join(tmp, 'skills/frostbit-agent-trading/SKILL.md'))).toBe(true)
    expect(fs.existsSync(path.join(tmp, 'skills/frostbit-node-ops/SKILL.md'))).toBe(true)
    const skillsIdx = JSON.parse(fs.readFileSync(path.join(tmp, '.well-known/skills/index.json'), 'utf8'))
    expect(skillsIdx.skills.map((s: { name: string }) => s.name)).toEqual(['frostbit-agent-trading', 'frostbit-node-ops'])
    expect(fs.readFileSync(path.join(tmp, 'llms.txt'), 'utf8')).toContain('/skills/frostbit-agent-trading/SKILL.md')
    expect(fs.readFileSync(path.join(tmp, 'llms-full.txt'), 'utf8')).toContain('FrostBit Node & Miner Operations')
    expect(() => generateDocsSite({ outDir: tmp, skillsDir: path.join(tmp, 'missing-skills') })).toThrow(/Skills directory not found/)

    const order = getCanonicalDocOrder()
    const checkPages: { rel: string; lang: 'en' | 'zh'; canonical: string; alt: string; isIndex: boolean }[] = [
      { rel: 'docs/index.html', lang: 'en', canonical: 'https://frostbit.io/docs/', alt: 'https://frostbit.io/zh/docs/', isIndex: true },
      { rel: 'zh/docs/index.html', lang: 'zh', canonical: 'https://frostbit.io/zh/docs/', alt: 'https://frostbit.io/docs/', isIndex: true },
      ...order.flatMap((id) => [
        { rel: `docs/${id}/index.html`, lang: 'en' as const, canonical: `https://frostbit.io/docs/${id}/`, alt: `https://frostbit.io/zh/docs/${id}/`, isIndex: false },
        { rel: `zh/docs/${id}/index.html`, lang: 'zh' as const, canonical: `https://frostbit.io/zh/docs/${id}/`, alt: `https://frostbit.io/docs/${id}/`, isIndex: false },
      ]),
    ]

    for (const page of checkPages) {
      const html = fs.readFileSync(path.join(tmp, page.rel), 'utf8')
      const enUrl = page.lang === 'en' ? page.canonical : page.alt
      const zhUrl = page.lang === 'zh' ? page.canonical : page.alt
      expect(html).toContain(`<html lang="${page.lang === 'en' ? 'en' : 'zh-CN'}">`)
      expect(html).toContain(`<link rel="canonical" href="${page.canonical}">`)
      expect(html).toContain(`<link rel="alternate" hreflang="en" href="${enUrl}">`)
      expect(html).toContain(`<link rel="alternate" hreflang="zh-CN" href="${zhUrl}">`)
      expect(html).toContain(`<link rel="alternate" hreflang="x-default" href="${enUrl}">`)
      expect(html).toContain('<link rel="alternate" type="text/plain" href="/llms.txt" title="LLMs.txt">')
      expect(html).toContain('<link rel="service-desc" type="application/json" href="/openapi.json" title="OpenAPI 3.1 Specification">')
      expect(html).toContain('<link rel="alternate" type="application/json" href="/.well-known/skills/index.json" title="Agent Skills Index">')
      expect(html).toContain('<meta property="og:image" content="https://frostbit.io/og-image.png">')
      expect(html).toContain('<meta name="twitter:card" content="summary_large_image">')
      expect(html).not.toContain('href="#docs_center')
      expect(html).not.toContain('href="/#')

      const ld = extractJsonLd(html)
      expect(ld['@context']).toBe('https://schema.org')
      const types = ld['@graph'].map((node: { '@type': string }) => node['@type'])
      expect(types).toContain('BreadcrumbList')
      expect(types).toContain(page.isIndex ? 'CollectionPage' : 'TechArticle')
    }

                                                                                           
    for (const rel of ['docs/faq/index.html', 'zh/docs/faq/index.html']) {
      const ld = extractJsonLd(fs.readFileSync(path.join(tmp, rel), 'utf8'))
      const faqNode = ld['@graph'].find((node: { '@type': string }) => node['@type'] === 'FAQPage')
      expect(faqNode).toBeDefined()
      expect(faqNode.mainEntity.length).toBeGreaterThanOrEqual(15)
    }

                                                                                         
    const allAddresses = [
      DOC_PUBLIC_ADDRESSES.orderbookLaunchAddress,
      DOC_PUBLIC_ADDRESSES.incentivePoolAddress,
      ...DOC_PUBLIC_ADDRESSES.teamPublicAddresses,
    ]
    expect(allAddresses.length).toBe(18)
    for (const rel of ['docs/token-allocation/index.html', 'zh/docs/token-allocation/index.html']) {
      const html = fs.readFileSync(path.join(tmp, rel), 'utf8')
      for (const addr of allAddresses) {
        expect(html).toContain(addr)
        expect(html).toContain(`href="/address/${addr}"`)
      }
    }

                                                                                   
    expect(fs.readFileSync(path.join(tmp, 'docs/economic-model/index.html'), 'utf8')).toContain('href="/docs/node-mining-sandwich-arbitrage/"')
    expect(fs.readFileSync(path.join(tmp, 'zh/docs/economic-model/index.html'), 'utf8')).toContain('href="/zh/docs/node-mining-sandwich-arbitrage/"')

                                                                                                
    const publicDir = path.resolve(HERE, '..', 'public')
    for (const lang of ['en', 'zh'] as const) {
      const prefix = lang === 'en' ? 'docs' : 'zh/docs'
      let imgCount = 0
      for (const doc of getLocalizedDocs(lang)) {
        const html = fs.readFileSync(path.join(tmp, `${prefix}/${doc.id}/index.html`), 'utf8')
        for (const sec of doc.sections) {
          for (const img of (sec as { images?: { src: string; alt: string }[] }).images || []) {
            imgCount++
            expect(fs.existsSync(path.join(publicDir, img.src.replace(/^\//, ''))), `Missing ${img.src}`).toBe(true)
            expect(html).toContain(`<img src="${img.src}"`)
            expect(html).toContain('class="doc-figure"')
          }
        }
      }
      expect(imgCount).toBe(18)
    }

                                                                                     
    const zhIndex = fs.readFileSync(path.join(tmp, 'zh/index.html'), 'utf8')
    expect(zhIndex).toContain('<meta name="robots" content="noindex, follow">')
    expect(zhIndex).toContain('<link rel="canonical" href="https://frostbit.io/zh/docs/">')
    expect(zhIndex).toContain('url=/zh/docs/')
  })

  it('keeps public/sitemap.xml byte-identical to renderSitemapXml with 83 clean URLs', () => {
    const generated = renderSitemapXml()
    const committed = fs.readFileSync(PUBLIC_SITEMAP, 'utf8').replace(/\r\n/g, '\n')
    expect(committed).toBe(generated)

    const locs = [...generated.matchAll(/<loc>([^<]+)<\/loc>/g)].map((m) => m[1])
    expect(locs.length).toBe(83)
    expect(new Set(locs).size).toBe(83)
    expect(locs).toContain('https://frostbit.io/')
    expect(locs).toContain('https://frostbit.io/docs/')
    expect(locs).toContain('https://frostbit.io/zh/docs/')
    expect(locs).not.toContain('https://frostbit.io/zh/')
    expect(locs.every((u) => !u.includes('#'))).toBe(true)
    expect(generated).toContain(`<lastmod>${DOCS_LAST_UPDATED}</lastmod>`)
    expect(generated).toContain('hreflang="zh-CN"')
    expect(generated).toContain('hreflang="x-default"')
  })

  it('keeps homepage JSON-LD valid with brand disambiguation and docs links', () => {
    const html = fs.readFileSync(EXPLORER_INDEX, 'utf8')
    const ld = extractJsonLd(html)
    expect(ld['@context']).toBe('https://schema.org')
    const org = ld['@graph'].find((n: { '@type': string }) => n['@type'] === 'Organization')
    const site = ld['@graph'].find((n: { '@type': string }) => n['@type'] === 'WebSite')
    expect(org.alternateName).toEqual(['FrostBit DEX', 'FrostBit L1', 'frostbit.io'])
    expect(org.description).toContain('Layer-1')
    expect(site.alternateName).toEqual(['FrostBit DEX', 'FrostBit L1', 'frostbit.io'])
    expect(site.description).toContain('51025')
    const partUrls = site.hasPart.map((p: { url: string; '@id': string }) => [p['@id'], p.url])
    expect(partUrls).toEqual([
      ['https://frostbit.io/docs/#webpage', 'https://frostbit.io/docs/'],
      ['https://frostbit.io/zh/docs/#webpage', 'https://frostbit.io/zh/docs/'],
    ])
  })
})
