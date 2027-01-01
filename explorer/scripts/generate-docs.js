#!/usr/bin/env node
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import {
  DOCS_LAST_UPDATED,
  DOC_PUBLIC_ADDRESSES,
  HOME_LAST_UPDATED,
  codeLanguage,
  docToMarkdown,
  findDocTrail,
  getCanonicalDocOrder,
  getLocalizedDocs,
  getLocalizedTree,
  staticDocPath,
} from '../src/docs/catalog.js'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const EXPLORER_ROOT = path.resolve(SCRIPT_DIR, '..')
const DEFAULT_OUT_DIR = path.join(EXPLORER_ROOT, 'dist')
const DEFAULT_SKILLS_DIR = path.resolve(EXPLORER_ROOT, '..', 'skills')
const PUBLIC_SITEMAP_PATH = path.join(EXPLORER_ROOT, 'public', 'sitemap.xml')

const SITE = {
  brand: 'FrostBit',
  origin: 'https://frostbit.io',
  blog: 'https://blog.frostbit.io/',
  repo: 'https://github.com/commonstate-labs/frostbit',
  twitterSite: '@frostbit_io',
  ogImage: 'https://frostbit.io/og-image.png',
  ogImageWidth: 1200,
  ogImageHeight: 630,
  ogImageAlt: 'FrostBit — Fully On-Chain Spot and Perpetual DEX on an open-source Go L1',
}

const I18N = {
  en: {
    htmlLang: 'en',
    ogLocale: 'en_US',
    altOgLocale: 'zh_CN',
    altLang: 'zh',
    altLabel: '中文',
    homeLabel: 'Home',
    docsLabel: 'Docs',
    tradeLabel: 'Trade',
    explorerLabel: 'Explorer',
    blogLabel: 'Blog',
    docsBrandSuffix: 'FrostBit Docs',
    indexTitle: 'FrostBit Documentation — Trading, Cross-Chain & Miner Guide',
    indexDesc: 'Official FrostBit documentation covering wallet setup, spot and perpetual order-book trading, 6-chain FROST threshold custody, witness arbitration, state rent, and node mining.',
    indexHeading: 'FrostBit Documentation',
    indexLead: 'Complete user, trader, cross-chain, and node/witness miner reference for FrostBit Mainnet (Chain ID 51025).',
    tocTitle: 'On this page',
    sidebarTitle: 'Documentation',
    sidebarSub: 'User and miner guide',
    sectionsUnit: 'sections',
    articlesUnit: 'articles',
    updatedPrefix: 'Updated',
    openInApp: 'Open in Explorer',
    paramItem: 'Item',
    paramValue: 'Value',
    copyLabel: 'Copy',
    copiedLabel: 'Copied',
    copyAllLabel: 'Copy all',
    prevLabel: 'Previous',
    nextLabel: 'Next',
    addressesHeading: 'Public Treasury & Team Addresses',
    addressesLead: 'All genesis distribution buckets are held at canonical lowercase 0x addresses verifiable on the FrostBit Explorer:',
    launchAddrLabel: 'Orderbook launch address (129,000,000 FB)',
    incentiveAddrLabel: 'Cold-start incentive pool (5,000,000 FB)',
    teamAddrLabel: 'Team reserve addresses (16,000,000 FB across 16 addresses)',
    viewOnExplorer: 'View in Explorer',
    footerText: 'FrostBit — Open-source Go Layer-1 Spot & Perpetual DEX (GPL-3.0-only).',
    faqPrefix: { check: 'Check', next: 'Next action', retry: 'Retry condition' },
  },
  zh: {
    htmlLang: 'zh-CN',
    ogLocale: 'zh_CN',
    altOgLocale: 'en_US',
    altLang: 'en',
    altLabel: 'English',
    homeLabel: '首页',
    docsLabel: '文档中心',
    tradeLabel: '现货 / 合约',
    explorerLabel: '区块浏览器',
    blogLabel: '工程博客',
    docsBrandSuffix: 'FrostBit 文档中心',
    indexTitle: 'FrostBit 文档中心 — 现货永续、跨链托管与矿工手册',
    indexDesc: 'FrostBit 主网（Chain ID 51025）官方文档：涵盖钱包连接、现货与永续订单簿交易、6 链 FROST 门限托管、见证仲裁、账户租金与节点挖矿部署指南。',
    indexHeading: 'FrostBit 文档中心',
    indexLead: 'FrostBit 主网（Chain ID 51025）用户操作、现货/永续交易、6 链跨链托管及节点/见证者挖矿完整手册。',
    tocTitle: '本页目录',
    sidebarTitle: '文档中心',
    sidebarSub: '用户与矿工手册',
    sectionsUnit: '组',
    articlesUnit: '篇',
    updatedPrefix: '更新于',
    openInApp: '在站内浏览器打开',
    paramItem: '项目',
    paramValue: '说明',
    copyLabel: '复制',
    copiedLabel: '已复制',
    copyAllLabel: '复制全部',
    prevLabel: '上一篇',
    nextLabel: '下一篇',
    addressesHeading: '公开国库与团队地址',
    addressesLead: '所有创世分配池均存放于本链规范小写 0x 地址，可在 FrostBit 区块浏览器公开核验：',
    launchAddrLabel: '公发挂单地址（129,000,000 FB）',
    incentiveAddrLabel: '生态冷启动激励库地址（5,000,000 FB）',
    teamAddrLabel: '团队自留地址（16,000,000 FB，共 16 个公开地址）',
    viewOnExplorer: '在浏览器查看',
    footerText: 'FrostBit — 开源 Go 一层现货与永续订单簿公链（GPL-3.0-only）。',
    faqPrefix: { check: '查看哪里', next: '下一步', retry: '何时重试' },
  },
}

const INLINE_CSS = `:root{color-scheme:dark;--bg:#020617;--panel:#0b1220;--panel2:#0f172a;--border:rgba(148,163,184,.18);--text:#dbe4ef;--heading:#f8fafc;--muted:#94a3b8;--accent:#67e8f9;--accent2:#38bdf8;--warn:#fbbf24}
*{box-sizing:border-box}html{scroll-behavior:smooth;background:var(--bg)}body{margin:0;background:var(--bg);color:var(--text);font-family:system-ui,-apple-system,"Segoe UI",Roboto,"PingFang SC","Microsoft YaHei",sans-serif;line-height:1.72;-webkit-font-smoothing:antialiased}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}code{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:.88em;background:rgba(30,41,59,.85);color:#e2e8f0;padding:.12em .4em;border-radius:5px}
.top{position:sticky;top:0;z-index:30;backdrop-filter:blur(10px);background:rgba(2,6,23,.9);border-bottom:1px solid var(--border)}
.top-in{max-width:1440px;margin:0 auto;padding:10px 20px;display:flex;align-items:center;gap:14px;flex-wrap:wrap}
.brand{display:inline-flex;align-items:center;gap:8px;color:var(--heading);font-weight:800;font-size:16px;letter-spacing:-.01em;text-decoration:none}.brand:hover{text-decoration:none}
.brand-dot{color:var(--accent2);font-size:18px}.top-nav{display:flex;align-items:center;gap:14px;flex-wrap:wrap;font-size:13px;font-weight:600}.top-nav a{color:#cbd5e1}.top-nav a.cur{color:var(--accent)}
.top-act{margin-left:auto;display:flex;align-items:center;gap:10px}.pill{display:inline-flex;align-items:center;gap:5px;padding:4px 10px;border:1px solid #334155;border-radius:7px;font-size:12px;font-weight:600;color:var(--accent);background:rgba(15,23,42,.7)}.pill:hover{border-color:#22d3ee;text-decoration:none}
.shell{max-width:1440px;margin:0 auto;padding:24px 20px 64px;display:grid;grid-template-columns:270px minmax(0,1fr) 220px;gap:36px;align-items:start}
.shell-index{grid-template-columns:270px minmax(0,1fr)}
.side{position:sticky;top:64px;max-height:calc(100vh - 84px);overflow:auto;padding-right:16px;border-right:1px solid var(--border)}
.side-head{display:flex;justify-content:space-between;align-items:flex-start;gap:8px;margin-bottom:14px}.side-title{color:var(--heading);font-size:16px;font-weight:800}.side-sub{color:var(--muted);font-size:12px;margin-top:2px}.side-meta{color:var(--warn);font-size:11px;font-weight:700;text-align:right;white-space:nowrap}
.tree details{margin-bottom:6px}.tree summary{cursor:pointer;list-style:none;padding:5px 8px;border-radius:6px;color:#cbd5e1;font-size:13px;font-weight:700}.tree summary::-webkit-details-marker{display:none}.tree summary:hover{background:rgba(148,163,184,.08)}
.tree ul{margin:2px 0 6px;padding-left:14px;list-style:none;border-left:1px solid rgba(148,163,184,.2)}.tree li{margin:2px 0}.tree a{display:block;padding:5px 9px;border-radius:6px;color:#9fb1c7;font-size:13px;line-height:1.45}.tree a:hover{color:var(--heading);background:rgba(148,163,184,.08);text-decoration:none}.tree a[aria-current="page"]{color:var(--accent);background:rgba(8,145,178,.16);font-weight:700}
.main{min-width:0;max-width:820px;width:100%;justify-self:center}
.crumb{display:flex;flex-wrap:wrap;align-items:center;gap:6px;margin-bottom:10px;font-size:12px;font-weight:700;color:var(--muted)}.crumb a{color:var(--accent)}.crumb .sep{opacity:.5}
.meta{display:flex;flex-wrap:wrap;align-items:center;gap:10px 14px;margin:0 0 18px;font-size:12px;color:var(--muted)}
h1{margin:0 0 14px;color:var(--heading);font-size:clamp(24px,3vw,32px);line-height:1.25;letter-spacing:-.02em}
h2{margin:30px 0 12px;padding-top:6px;color:var(--heading);font-size:20px;line-height:1.35;border-top:1px solid rgba(148,163,184,.12)}
h3{margin:22px 0 10px;color:#e2e8f0;font-size:16px;line-height:1.4}
p{margin:0 0 14px}ul,ol{margin:0 0 16px;padding-left:22px}li{margin:6px 0}
.lead{margin:0 0 20px;padding:12px 16px;border-left:3px solid #22d3ee;background:rgba(8,145,178,.09);border-radius:0 8px 8px 0;color:#e2e8f0;font-size:15px}
.table-wrap{overflow-x:auto;margin:14px 0 20px;border:1px solid var(--border);border-radius:10px;background:var(--panel)}
.doc-figure{margin:16px 0 22px;padding:8px;border:1px solid var(--border);border-radius:12px;background:#070d1a}
.doc-figure a{display:block;border-radius:8px;overflow:hidden}
.doc-figure img{display:block;width:100%;height:auto;border-radius:8px}
.doc-figure figcaption{margin-top:8px;padding:0 4px;color:var(--muted);font-size:12.5px;line-height:1.5;text-align:center}
table{width:100%;border-collapse:collapse;font-size:13.5px}th,td{padding:9px 12px;text-align:left;border-bottom:1px solid rgba(148,163,184,.14);vertical-align:top}th{background:rgba(15,23,42,.9);color:var(--heading);font-weight:700}tr:last-child td{border-bottom:0}
.code-block{margin:14px 0 20px;border:1px solid var(--border);border-radius:10px;background:#070d1a;overflow:hidden}
.code-head{display:flex;justify-content:space-between;align-items:center;padding:7px 12px;border-bottom:1px solid var(--border);background:rgba(15,23,42,.85);font-size:12px;color:var(--muted)}
.copy-btn{border:1px solid #334155;border-radius:5px;padding:2px 9px;background:transparent;color:var(--accent);font:inherit;font-size:11.5px;cursor:pointer}.copy-btn:hover{border-color:#22d3ee}
pre{margin:0;padding:14px;overflow-x:auto;font-size:13px;line-height:1.6}pre code{background:transparent;padding:0;border-radius:0}
.addr-box{margin:28px 0 10px;padding:16px;border:1px solid rgba(34,211,238,.28);border-radius:10px;background:var(--panel)}.addr-head{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:8px}.addr-head h2{margin:0;padding:0;border:0}.addr-group{margin:12px 0 6px;color:var(--accent);font-size:12.5px;font-weight:700}
.addr-list{margin:0;padding:0;list-style:none;display:grid;gap:5px}.addr-list li{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;padding:5px 8px;border-radius:6px;background:rgba(15,23,42,.75);font-size:12.5px}.addr-list a{font-size:11.5px;white-space:nowrap}
.toc{position:sticky;top:64px;max-height:calc(100vh - 84px);overflow:auto;padding-left:16px;border-left:1px solid var(--border)}.toc-title{color:var(--heading);font-size:12px;font-weight:800;margin-bottom:8px}.toc ul{margin:0;padding:0;list-style:none}.toc li{margin:4px 0}.toc li.l3{padding-left:12px}.toc a{color:var(--muted);font-size:12.5px;line-height:1.45;display:block}.toc a:hover{color:var(--accent)}
.pager{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;margin-top:36px;padding-top:20px;border-top:1px solid var(--border)}.pager a{display:flex;flex-direction:column;gap:4px;padding:12px 14px;border:1px solid var(--border);border-radius:10px;background:var(--panel);text-decoration:none}.pager a:hover{border-color:#22d3ee}.pager .p-dir{font-size:11.5px;color:var(--muted)}.pager .p-tit{font-size:14px;font-weight:700;color:var(--accent)}.pager .p-next{text-align:right}
.group-sec{margin:26px 0 32px}.group-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(250px,1fr));gap:12px;margin-top:12px}
.card{display:flex;flex-direction:column;gap:6px;padding:14px;border:1px solid var(--border);border-radius:10px;background:var(--panel);text-decoration:none}.card:hover{border-color:#22d3ee;text-decoration:none}.card strong{color:var(--accent);font-size:14.5px}.card span{color:#cbd5e1;font-size:12.5px;line-height:1.55}
.foot{max-width:1440px;margin:0 auto;padding:18px 20px 36px;border-top:1px solid var(--border);color:var(--muted);font-size:12.5px;display:flex;justify-content:space-between;flex-wrap:wrap;gap:10px}
@media(max-width:1180px){.shell{grid-template-columns:250px minmax(0,1fr);gap:28px}.toc{display:none}}
@media(max-width:860px){.shell,.shell-index{grid-template-columns:1fr;gap:20px}.side{position:static;max-height:none;border-right:0;border-bottom:1px solid var(--border);padding:0 0 14px}.pager{grid-template-columns:1fr}}`

export function escHtml(value) {
  return String(value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

export function escXml(value) {
  return escHtml(value).replace(/'/g, '&apos;')
}

export function safeJsonLd(obj) {
  return JSON.stringify(obj)
    .replace(/</g, '\\u003c')
    .replace(/>/g, '\\u003e')
    .replace(/&/g, '\\u0026')
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029')
}

function slugifyHeading(text, used) {
  let id = String(text)
    .toLowerCase()
    .replace(/[`*_~]/g, '')
    .replace(/[^\p{L}\p{N}\s-]/gu, '')
    .trim()
    .replace(/\s+/g, '-')
  if (!id) id = 'section'
  let candidate = id
  let idx = 2
  while (used.has(candidate)) candidate = `${id}-${idx++}`
  used.add(candidate)
  return candidate
}

export function rewriteDocHref(rawUrl, lang, validIds) {
  if (rawUrl === '#docs_center') return staticDocPath(lang)
  if (rawUrl.startsWith('#docs_center/')) {
    const rest = rawUrl.slice('#docs_center/'.length)
    const [targetId, fragment] = rest.split('#')
    if (!validIds.has(targetId)) {
      throw new Error(`Broken internal documentation link: ${rawUrl}`)
    }
    return `${staticDocPath(lang, targetId)}${fragment ? `#${encodeURIComponent(fragment)}` : ''}`
  }
  if (rawUrl.startsWith('#')) return `/${rawUrl.slice(1)}`
  return rawUrl
}

export function renderInline(text, lang, validIds) {
  const tokens = []
  const stash = (html) => {
    tokens.push(html)
    return `\u0000T${tokens.length - 1}\u0000`
  }
  let s = String(text).replace(/`([^`\n]+)`/g, (_, code) => stash(`<code>${escHtml(code)}</code>`))
  s = escHtml(s)
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+|\/[^\s)]+|#[^\s)]+)\)/g, (_, label, url) => {
    const resolved = rewriteDocHref(url, lang, validIds)
    const ext = resolved.startsWith('http://') || resolved.startsWith('https://')
      ? ' target="_blank" rel="noopener noreferrer"'
      : ''
    return stash(`<a href="${escHtml(resolved)}"${ext}>${label}</a>`)
  })
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  s = s.replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>')
  return s.replace(/\u0000T(\d+)\u0000/g, (_, idx) => tokens[Number(idx)])
}

function isTableSeparator(line) {
  return /^\s*\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?\s*$/.test(line)
}

function splitTableRow(line) {
  return line
    .trim()
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map((cell) => cell.trim())
}

function renderMarkdownBody(body, lang, validIds) {
  const lines = String(body).replace(/\r\n/g, '\n').split('\n')
  const out = []
  let i = 0

  while (i < lines.length) {
    const line = lines[i]
    if (/^\s*$/.test(line)) {
      i++
      continue
    }
    if (line.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line)
      i += 2
      const rows = []
      while (i < lines.length && lines[i].includes('|') && !/^\s*$/.test(lines[i])) {
        rows.push(splitTableRow(lines[i]))
        i++
      }
      const thead = `<thead><tr>${headers.map((h) => `<th>${renderInline(h, lang, validIds)}</th>`).join('')}</tr></thead>`
      const tbody = `<tbody>${rows.map((r) => `<tr>${r.map((c) => `<td>${renderInline(c, lang, validIds)}</td>`).join('')}</tr>`).join('')}</tbody>`
      out.push(`<div class="table-wrap"><table>${thead}${tbody}</table></div>`)
      continue
    }
    if (/^\s*\d+\.\s+/.test(line)) {
      const items = []
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ''))
        i++
      }
      out.push(`<ol>${items.map((item) => `<li>${renderInline(item, lang, validIds)}</li>`).join('')}</ol>`)
      continue
    }
    if (/^\s*[-*]\s+/.test(line)) {
      const items = []
      while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*]\s+/, ''))
        i++
      }
      out.push(`<ul>${items.map((item) => `<li>${renderInline(item, lang, validIds)}</li>`).join('')}</ul>`)
      continue
    }
    const para = []
    while (
      i < lines.length &&
      !/^\s*$/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !/^\s*[-*]\s+/.test(lines[i]) &&
      !(lines[i].includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1]))
    ) {
      para.push(lines[i].trim())
      i++
    }
    if (para.length) {
      out.push(`<p>${renderInline(para.join(' '), lang, validIds)}</p>`)
    }
  }
  return out.join('\n')
}

function extractFaqEntities(faqDoc, lang) {
  const prefix = I18N[lang].faqPrefix
  const entities = []
  for (const section of faqDoc.sections) {
    if (!section.body) continue
    const lines = section.body.replace(/\r\n/g, '\n').split('\n')
    for (let i = 0; i < lines.length; i++) {
      if (!lines[i].includes('|') || i + 1 >= lines.length || !isTableSeparator(lines[i + 1])) continue
      i += 2
      while (i < lines.length && lines[i].includes('|') && !/^\s*$/.test(lines[i])) {
        const cols = splitTableRow(lines[i])
        if (cols.length >= 4 && cols[0]) {
          entities.push({
            '@type': 'Question',
            name: cols[0],
            acceptedAnswer: {
              '@type': 'Answer',
              text: `${prefix.check}: ${cols[1]}. ${prefix.next}: ${cols[2]}. ${prefix.retry}: ${cols[3]}.`,
            },
          })
        }
        i++
      }
    }
  }
  return entities
}

function renderSidebarTree(tree, lang) {
  const renderNodes = (nodes, nested = false) =>
    nodes
      .map((node) => {
        if (node.children?.length) {
          const block = `<details open><summary>${escHtml(node.title)}</summary><ul>${renderNodes(node.children, true)}</ul></details>`
          return nested ? `<li>${block}</li>` : block
        }
        const href = staticDocPath(lang, node.docId)
        const marker = node.alias ? '' : ` data-doc="${escHtml(node.docId)}"`
        return `<li><a href="${href}"${marker}>${escHtml(node.title)}</a></li>`
      })
      .join('')
  return `<nav class="tree" aria-label="${escHtml(I18N[lang].sidebarTitle)}">${renderNodes(tree, false)}</nav>`
}

function markActiveSidebar(sidebarHtml, docId) {
  const marked = docId
    ? sidebarHtml.replace(` data-doc="${escHtml(docId)}"`, ' aria-current="page"')
    : sidebarHtml
  return marked.replace(/ data-doc="[^"]+"/g, '')
}

function renderPageShell({
  lang,
  title,
  description,
  canonicalPath,
  altPath,
  ogType,
  jsonLd,
  sidebarHtml,
  mainHtml,
  tocHtml = '',
  includeCopyScript = false,
  isIndex = false,
}) {
  const t = I18N[lang]
  const canonical = `${SITE.origin}${canonicalPath}`
  const enUrl = lang === 'en' ? canonical : `${SITE.origin}${altPath}`
  const zhUrl = lang === 'zh' ? canonical : `${SITE.origin}${altPath}`
  const modifiedMeta = ogType === 'article'
    ? `\n  <meta property="article:modified_time" content="${DOCS_LAST_UPDATED}T00:00:00Z">`
    : ''
  const copyScript = includeCopyScript
    ? `<script>function copyText(b,t){if(!navigator.clipboard)return;navigator.clipboard.writeText(t).then(function(){var o=b.textContent;b.textContent=${JSON.stringify(t.copiedLabel)};setTimeout(function(){b.textContent=o},1500)})}function copyCode(b){var c=b.closest('.code-block').querySelector('code');if(c)copyText(b,c.innerText)}</script>`
    : ''

  return `<!doctype html>
<html lang="${t.htmlLang}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <title>${escHtml(title)}</title>
  <meta name="description" content="${escHtml(description)}">
  <meta name="theme-color" content="#020617">
  <link rel="icon" type="image/svg+xml" href="/favicon.svg">
  <link rel="canonical" href="${escHtml(canonical)}">
  <link rel="alternate" type="text/plain" href="/llms.txt" title="LLMs.txt">
  <link rel="service-desc" type="application/json" href="/openapi.json" title="OpenAPI 3.1 Specification">
  <link rel="alternate" type="application/json" href="/.well-known/skills/index.json" title="Agent Skills Index">
  <link rel="alternate" hreflang="en" href="${escHtml(enUrl)}">
  <link rel="alternate" hreflang="zh-CN" href="${escHtml(zhUrl)}">
  <link rel="alternate" hreflang="x-default" href="${escHtml(enUrl)}">
  <meta property="og:site_name" content="${SITE.brand}">
  <meta property="og:type" content="${ogType}">
  <meta property="og:locale" content="${t.ogLocale}">
  <meta property="og:locale:alternate" content="${t.altOgLocale}">
  <meta property="og:url" content="${escHtml(canonical)}">
  <meta property="og:title" content="${escHtml(title)}">
  <meta property="og:description" content="${escHtml(description)}">
  <meta property="og:image" content="${SITE.ogImage}">
  <meta property="og:image:type" content="image/png">
  <meta property="og:image:width" content="${SITE.ogImageWidth}">
  <meta property="og:image:height" content="${SITE.ogImageHeight}">
  <meta property="og:image:alt" content="${escHtml(SITE.ogImageAlt)}">${modifiedMeta}
  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:site" content="${SITE.twitterSite}">
  <meta name="twitter:title" content="${escHtml(title)}">
  <meta name="twitter:description" content="${escHtml(description)}">
  <meta name="twitter:image" content="${SITE.ogImage}">
  <meta name="twitter:image:alt" content="${escHtml(SITE.ogImageAlt)}">
  <script type="application/ld+json">${safeJsonLd(jsonLd)}</script>
  <script defer src="/u/s.js" data-website-id="a184736e-3aff-491f-a36e-26c3f6a2136e" data-host-url="/u" data-domains="frostbit.io"></script>
  <style>${INLINE_CSS}</style>
</head>
<body>
  <header class="top">
    <div class="top-in">
      <a class="brand" href="/"><span class="brand-dot" aria-hidden="true">&#10052;</span><span>${SITE.brand}</span></a>
      <nav class="top-nav" aria-label="Primary">
        <a class="cur" href="${staticDocPath(lang)}">${escHtml(t.docsLabel)}</a>
        <a href="/trading">${escHtml(t.tradeLabel)}</a>
        <a href="/search">${escHtml(t.explorerLabel)}</a>
        <a href="${SITE.blog}" target="_blank" rel="noopener noreferrer">${escHtml(t.blogLabel)}</a>
        <a href="${SITE.repo}" target="_blank" rel="noopener noreferrer">GitHub</a>
      </nav>
      <div class="top-act">
        <a class="pill" href="${escHtml(altPath)}" hreflang="${I18N[t.altLang].htmlLang}">${escHtml(t.altLabel)}</a>
      </div>
    </div>
  </header>
  <div class="shell${isIndex ? ' shell-index' : ''}">
    <aside class="side">
      <div class="side-head">
        <div>
          <div class="side-title">${escHtml(t.sidebarTitle)}</div>
          <div class="side-sub">${escHtml(t.sidebarSub)}</div>
        </div>
        <div class="side-meta">${getLocalizedTree(lang).length} ${escHtml(t.sectionsUnit)}<br>${getLocalizedDocs(lang).length} ${escHtml(t.articlesUnit)}</div>
      </div>
      ${sidebarHtml}
    </aside>
    <main class="main">${mainHtml}</main>
    ${tocHtml}
  </div>
  <footer class="foot">
    <span>${escHtml(t.footerText)}</span>
    <span><a href="/">frostbit.io</a> · <a href="${SITE.blog}" target="_blank" rel="noopener noreferrer">blog.frostbit.io</a> · <a href="${SITE.repo}" target="_blank" rel="noopener noreferrer">GitHub</a></span>
  </footer>
  ${copyScript}
</body>
</html>
`
}

function renderTokenAllocationAddresses(lang) {
  const t = I18N[lang]
  const { orderbookLaunchAddress, incentivePoolAddress, teamPublicAddresses } = DOC_PUBLIC_ADDRESSES
  const allJoined = [orderbookLaunchAddress, incentivePoolAddress, ...teamPublicAddresses].join('\n')
  const row = (addr, idx) =>
    `<li><span>${idx != null ? `${idx + 1}. ` : ''}<code>${addr}</code></span><a href="/address/${addr}">${escHtml(t.viewOnExplorer)}</a></li>`
  return `<section class="addr-box" id="public-addresses">
  <div class="addr-head">
    <h2>${escHtml(t.addressesHeading)}</h2>
    <button class="copy-btn" type="button" onclick='copyText(this,${JSON.stringify(allJoined)})'>${escHtml(t.copyAllLabel)}</button>
  </div>
  <p>${escHtml(t.addressesLead)}</p>
  <div class="addr-group">${escHtml(t.launchAddrLabel)}</div>
  <ul class="addr-list">${row(orderbookLaunchAddress, null)}</ul>
  <div class="addr-group">${escHtml(t.incentiveAddrLabel)}</div>
  <ul class="addr-list">${row(incentivePoolAddress, null)}</ul>
  <div class="addr-group">${escHtml(t.teamAddrLabel)}</div>
  <ol class="addr-list">${teamPublicAddresses.map((addr, idx) => row(addr, idx)).join('')}</ol>
</section>`
}

function renderIndexPage(lang, tree, docsById, order, sidebarBase) {
  const t = I18N[lang]
  const canonicalPath = staticDocPath(lang)
  const altPath = staticDocPath(t.altLang)

  const flattenLeaves = (node) => {
    if (node.docId) return node.alias ? [] : [node]
    return (node.children || []).flatMap(flattenLeaves)
  }

  const groupHtml = tree
    .map((group) => {
      const leaves = flattenLeaves(group)
      const cards = leaves
        .map((leaf) => {
          const doc = docsById.get(leaf.docId)
          return `<a class="card" href="${staticDocPath(lang, doc.id)}"><strong>${escHtml(doc.title)}</strong><span>${escHtml(doc.summary)}</span></a>`
        })
        .join('')
      return `<section class="group-sec" id="group-${escHtml(group.id)}"><h2>${escHtml(group.title)}</h2><div class="group-grid">${cards}</div></section>`
    })
    .join('\n')

  const mainHtml = `<nav class="crumb" aria-label="Breadcrumb"><a href="/">${escHtml(t.homeLabel)}</a><span class="sep">/</span><span>${escHtml(t.docsLabel)}</span></nav>
<h1>${escHtml(t.indexHeading)}</h1>
<p class="lead">${escHtml(t.indexLead)}</p>
<div class="meta"><span>${escHtml(t.updatedPrefix)} ${DOCS_LAST_UPDATED}</span><a class="pill" href="/docs_center">${escHtml(t.openInApp)}</a></div>
${groupHtml}`

  const jsonLd = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'CollectionPage',
        '@id': `${SITE.origin}${canonicalPath}#webpage`,
        url: `${SITE.origin}${canonicalPath}`,
        name: t.indexTitle,
        description: t.indexDesc,
        inLanguage: t.htmlLang,
        dateModified: `${DOCS_LAST_UPDATED}T00:00:00Z`,
        isPartOf: { '@id': `${SITE.origin}/#website` },
        publisher: { '@id': `${SITE.origin}/#organization` },
        mainEntity: {
          '@type': 'ItemList',
          numberOfItems: order.length,
          itemListElement: order.map((id, idx) => ({
            '@type': 'ListItem',
            position: idx + 1,
            name: docsById.get(id).title,
            url: `${SITE.origin}${staticDocPath(lang, id)}`,
          })),
        },
      },
      {
        '@type': 'BreadcrumbList',
        itemListElement: [
          { '@type': 'ListItem', position: 1, name: t.homeLabel, item: `${SITE.origin}/` },
          { '@type': 'ListItem', position: 2, name: t.docsLabel, item: `${SITE.origin}${canonicalPath}` },
        ],
      },
    ],
  }

  return renderPageShell({
    lang,
    title: t.indexTitle,
    description: t.indexDesc,
    canonicalPath,
    altPath,
    ogType: 'website',
    jsonLd,
    sidebarHtml: markActiveSidebar(sidebarBase, ''),
    mainHtml,
    isIndex: true,
  })
}

function renderArticlePage(lang, doc, tree, docsById, order, indexInOrder, sidebarBase, validIds) {
  const t = I18N[lang]
  const canonicalPath = staticDocPath(lang, doc.id)
  const altPath = staticDocPath(t.altLang, doc.id)
  const trail = findDocTrail(tree, doc.id, { skipAlias: true }) || [{ id: doc.id, title: doc.title, docId: doc.id }]
  const topGroup = trail[0]
  const usedIds = new Set()
  const toc = []
  let hasCode = false

  const paramsHtml = doc.params?.length
    ? `<div class="table-wrap"><table><thead><tr><th>${escHtml(t.paramItem)}</th><th>${escHtml(t.paramValue)}</th></tr></thead><tbody>${doc.params
        .map((item) => `<tr><td>${renderInline(item.name, lang, validIds)}</td><td>${renderInline(item.value, lang, validIds)}</td></tr>`)
        .join('')}</tbody></table></div>`
    : ''

  const sectionsHtml = doc.sections
    .map((sec) => {
      const level = sec.level === 3 ? 3 : 2
      const hid = slugifyHeading(sec.heading, usedIds)
      toc.push({ level, id: hid, text: sec.heading })
      const parts = [`<h${level} id="${hid}">${renderInline(sec.heading, lang, validIds)}</h${level}>`]
      if (sec.images?.length) {
        for (const img of sec.images) {
          parts.push(
            `<figure class="doc-figure"><a href="${escHtml(img.src)}" target="_blank" rel="noopener"><img src="${escHtml(img.src)}" alt="${escHtml(img.alt)}" loading="lazy"></a>${img.caption ? `<figcaption>${renderInline(img.caption, lang, validIds)}</figcaption>` : ''}</figure>`,
          )
        }
      }
      if (sec.body) parts.push(renderMarkdownBody(sec.body, lang, validIds))
      if (sec.bullets?.length) {
        parts.push(`<ul>${sec.bullets.map((b) => `<li>${renderInline(b, lang, validIds)}</li>`).join('')}</ul>`)
      }
      if (sec.code) {
        hasCode = true
        const label = sec.codeLabel || codeLanguage(sec.codeLabel)
        parts.push(
          `<div class="code-block"><div class="code-head"><span>${escHtml(label)}</span><button class="copy-btn" type="button" onclick="copyCode(this)">${escHtml(t.copyLabel)}</button></div><pre><code>${escHtml(sec.code)}</code></pre></div>`,
        )
      }
      return parts.join('\n')
    })
    .join('\n')

  let extraHtml = ''
  if (doc.id === 'token-allocation') {
    hasCode = true
    toc.push({ level: 2, id: 'public-addresses', text: t.addressesHeading })
    extraHtml = renderTokenAllocationAddresses(lang)
  }

  const prevDoc = indexInOrder > 0 ? docsById.get(order[indexInOrder - 1]) : null
  const nextDoc = indexInOrder < order.length - 1 ? docsById.get(order[indexInOrder + 1]) : null
  const pagerHtml = `<nav class="pager" aria-label="Pagination">${
    prevDoc
      ? `<a href="${staticDocPath(lang, prevDoc.id)}"><span class="p-dir">&larr; ${escHtml(t.prevLabel)}</span><span class="p-tit">${escHtml(prevDoc.title)}</span></a>`
      : '<span></span>'
  }${
    nextDoc
      ? `<a class="p-next" href="${staticDocPath(lang, nextDoc.id)}"><span class="p-dir">${escHtml(t.nextLabel)} &rarr;</span><span class="p-tit">${escHtml(nextDoc.title)}</span></a>`
      : '<span></span>'
  }</nav>`

  const crumbItems = [
    { name: t.homeLabel, href: '/' },
    { name: t.docsLabel, href: staticDocPath(lang) },
    ...trail.slice(0, -1).map((item, idx) => ({
      name: item.title,
      href: `${staticDocPath(lang)}#group-${encodeURIComponent(idx === 0 ? item.id : topGroup.id)}`,
    })),
    { name: doc.title, href: canonicalPath },
  ]
  const crumbHtml = `<nav class="crumb" aria-label="Breadcrumb">${crumbItems
    .map((item, idx) =>
      idx === crumbItems.length - 1
        ? `<span>${escHtml(item.name)}</span>`
        : `<a href="${escHtml(item.href)}">${escHtml(item.name)}</a><span class="sep">/</span>`,
    )
    .join('')}</nav>`

  const tocHtml = toc.length
    ? `<aside class="toc" aria-label="${escHtml(t.tocTitle)}"><div class="toc-title">${escHtml(t.tocTitle)}</div><ul>${toc
        .map((item) => `<li class="l${item.level}"><a href="#${escHtml(item.id)}">${escHtml(item.text)}</a></li>`)
        .join('')}</ul></aside>`
    : '<aside class="toc" aria-hidden="true"></aside>'

  const mainHtml = `<article>
${crumbHtml}
<h1>${escHtml(doc.title)}</h1>
<div class="meta"><span>${escHtml(t.updatedPrefix)} ${DOCS_LAST_UPDATED}</span><a class="pill" href="/docs_center/${encodeURIComponent(doc.id)}">${escHtml(t.openInApp)}</a></div>
<p class="lead">${renderInline(doc.summary, lang, validIds)}</p>
${paramsHtml}
${sectionsHtml}
${extraHtml}
${pagerHtml}
</article>`

  const graph = [
    {
      '@type': 'TechArticle',
      '@id': `${SITE.origin}${canonicalPath}#article`,
      headline: doc.title,
      description: doc.summary,
      url: `${SITE.origin}${canonicalPath}`,
      mainEntityOfPage: { '@type': 'WebPage', '@id': `${SITE.origin}${canonicalPath}` },
      inLanguage: t.htmlLang,
      dateModified: `${DOCS_LAST_UPDATED}T00:00:00Z`,
      articleSection: topGroup.title,
      image: SITE.ogImage,
      author: { '@id': `${SITE.origin}/#organization` },
      publisher: { '@id': `${SITE.origin}/#organization` },
      isPartOf: { '@id': `${SITE.origin}/#website` },
    },
    {
      '@type': 'BreadcrumbList',
      itemListElement: crumbItems.map((item, idx) => ({
        '@type': 'ListItem',
        position: idx + 1,
        name: item.name,
        item: `${SITE.origin}${item.href}`,
      })),
    },
  ]

  if (doc.id === 'faq') {
    const faqEntities = extractFaqEntities(doc, lang)
    if (faqEntities.length) {
      graph.push({
        '@type': 'FAQPage',
        '@id': `${SITE.origin}${canonicalPath}#faq`,
        inLanguage: t.htmlLang,
        mainEntity: faqEntities,
      })
    }
  }

  return renderPageShell({
    lang,
    title: `${doc.title} · ${t.docsBrandSuffix}`,
    description: doc.summary,
    canonicalPath,
    altPath,
    ogType: 'article',
    jsonLd: { '@context': 'https://schema.org', '@graph': graph },
    sidebarHtml: markActiveSidebar(sidebarBase, doc.id),
    mainHtml,
    tocHtml,
    includeCopyScript: hasCode,
  })
}

export function renderZhRedirectPage() {
  return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <title>FrostBit 中文文档中心</title>
  <meta name="robots" content="noindex, follow">
  <link rel="canonical" href="${SITE.origin}/zh/docs/">
  <meta http-equiv="refresh" content="0;url=/zh/docs/">
  <style>body{margin:0;padding:48px 20px;background:#020617;color:#dbe4ef;font-family:system-ui,sans-serif;text-align:center}a{color:#67e8f9}</style>
</head>
<body>
  <p>正在前往 <a href="/zh/docs/">FrostBit 中文文档中心</a> · <a href="/">返回 FrostBit 官网</a></p>
</body>
</html>
`
}

export function validateDocCatalog() {
  const enDocs = getLocalizedDocs('en')
  const zhDocs = getLocalizedDocs('zh')
  const enIds = new Set(enDocs.map((d) => d.id))
  const zhIds = new Set(zhDocs.map((d) => d.id))
  if (enIds.size !== enDocs.length || zhIds.size !== zhDocs.length) {
    throw new Error('Duplicate document ID detected in catalog')
  }
  if (enIds.size !== zhIds.size || [...enIds].some((id) => !zhIds.has(id))) {
    throw new Error('English and Chinese documentation catalogs are out of sync')
  }
  const order = getCanonicalDocOrder()
  if (order.length !== enIds.size || order.some((id) => !enIds.has(id))) {
    throw new Error('Canonical tree order does not cover every unique document ID')
  }
  return { order, validIds: enIds }
}

function renderSitemapUrlEntry({ loc, lastmod, changefreq, priority, alternates = [] }) {
  const altXml = alternates
    .map((a) => `\n    <xhtml:link rel="alternate" hreflang="${escXml(a.hreflang)}" href="${escXml(a.href)}" />`)
    .join('')
  return `  <url>
    <loc>${escXml(loc)}</loc>${altXml}
    <lastmod>${escXml(lastmod)}</lastmod>
    <changefreq>${escXml(changefreq)}</changefreq>
    <priority>${escXml(priority)}</priority>
  </url>`
}

export function renderSitemapXml() {
  const { order } = validateDocCatalog()
  const entries = [
    renderSitemapUrlEntry({
      loc: `${SITE.origin}/`,
      lastmod: HOME_LAST_UPDATED,
      changefreq: 'daily',
      priority: '1.0',
    }),
  ]

  const indexAlts = [
    { hreflang: 'en', href: `${SITE.origin}/docs/` },
    { hreflang: 'zh-CN', href: `${SITE.origin}/zh/docs/` },
    { hreflang: 'x-default', href: `${SITE.origin}/docs/` },
  ]
  for (const lang of ['en', 'zh']) {
    entries.push(
      renderSitemapUrlEntry({
        loc: `${SITE.origin}${staticDocPath(lang)}`,
        lastmod: DOCS_LAST_UPDATED,
        changefreq: 'weekly',
        priority: '0.9',
        alternates: indexAlts,
      }),
    )
  }

  for (const id of order) {
    const enHref = `${SITE.origin}${staticDocPath('en', id)}`
    const zhHref = `${SITE.origin}${staticDocPath('zh', id)}`
    const alts = [
      { hreflang: 'en', href: enHref },
      { hreflang: 'zh-CN', href: zhHref },
      { hreflang: 'x-default', href: enHref },
    ]
    for (const loc of [enHref, zhHref]) {
      entries.push(
        renderSitemapUrlEntry({
          loc,
          lastmod: DOCS_LAST_UPDATED,
          changefreq: 'weekly',
          priority: '0.8',
          alternates: alts,
        }),
      )
    }
  }

  return `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"
        xmlns:xhtml="http://www.w3.org/1999/xhtml">
${entries.join('\n')}
</urlset>
`
}

function writeFileEnsureDir(filePath, content) {
  fs.mkdirSync(path.dirname(filePath), { recursive: true })
  fs.writeFileSync(filePath, content, 'utf8')
}

export function parseSkillFrontmatter(raw, skillPath) {
  const text = String(raw).replace(/\r\n/g, '\n')
  const match = text.match(/^---\n([\s\S]*?)\n---\n/)
  if (!match) throw new Error(`Missing YAML frontmatter in ${skillPath}`)
  const lines = match[1].split('\n')
  const meta = {}
  for (let i = 0; i < lines.length; i++) {
    const kv = lines[i].match(/^([a-zA-Z0-9_-]+):\s*(.*)$/)
    if (!kv) continue
    const [, key, rest] = kv
    if (rest === '>-' || rest === '>' || rest === '|-' || rest === '|') {
      const block = []
      while (i + 1 < lines.length && (/^\s+/.test(lines[i + 1]) || lines[i + 1] === '')) {
        block.push(lines[++i].trim())
      }
      meta[key] = block.filter(Boolean).join(rest.startsWith('>') ? ' ' : '\n')
    } else {
      meta[key] = rest.trim().replace(/^["']|["']$/g, '')
    }
  }
  if (!meta.name || !meta.description) {
    throw new Error(`Skill frontmatter must declare name and description: ${skillPath}`)
  }
  return { name: meta.name, description: meta.description, body: text }
}

function loadAgentSkills(skillsDir) {
  if (!fs.existsSync(skillsDir) || !fs.statSync(skillsDir).isDirectory()) {
    throw new Error(`Skills directory not found: ${skillsDir}`)
  }
  const skills = []
  for (const entry of fs.readdirSync(skillsDir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (!entry.isDirectory()) continue
    const srcPath = path.join(skillsDir, entry.name, 'SKILL.md')
    if (!fs.existsSync(srcPath) || !fs.statSync(srcPath).isFile()) continue
    const parsed = parseSkillFrontmatter(fs.readFileSync(srcPath, 'utf8'), srcPath)
    skills.push({
      dirName: entry.name,
      name: parsed.name,
      description: parsed.description,
      raw: parsed.body,
      url: `${SITE.origin}/skills/${encodeURIComponent(entry.name)}/SKILL.md`,
      path: `/skills/${entry.name}/SKILL.md`,
    })
  }
  if (!skills.length) throw new Error(`No SKILL.md files found under ${skillsDir}`)
  return skills
}

function renderLlmsTxt(skills, order, docsById) {
  const skillLines = skills.map((s) => `- [${s.name}](${s.url}): ${s.description}`)
  const docLines = order.map((id) => {
    const doc = docsById.get(id)
    return `- [${doc.title}](${SITE.origin}${staticDocPath('en', id)}): ${doc.summary}`
  })
  return [
    '# FrostBit DEX',
    '',
    '> Open-source Go Layer-1 decentralized exchange (Mainnet Chain ID 51025) with verifiable on-chain spot and perpetual order books, 6-chain native FROST+ROAST threshold custody, per-block balance conservation, native ML-DSA-65 (pq1...) post-quantum accounts, and restricted escrowed Session Keys (session:<32-hex>).',
    '',
    '## Machine-Readable Entrypoints',
    `- [Full Documentation Bundle](${SITE.origin}/llms-full.txt): All English docs and SKILL.md files in one text file.`,
    `- [Agent Skills Index](${SITE.origin}/.well-known/skills/index.json): JSON index of available SKILL.md guides.`,
    `- [OpenAPI 3.1 Specification](${SITE.origin}/openapi.json): Public Explorer, market, oracle, bridge, wallet, and Session Key APIs.`,
    `- [Security Policy](${SITE.origin}/.well-known/security.txt): Vulnerability reporting policy (no email currently advertised).`,
    '',
    '## Agent Skills',
    ...skillLines,
    '',
    '## Key API Notes for Agents',
    '- POST-only JSON endpoints (GET returns 405): /api/address, /api/recentblocks, /api/recenttxs, /api/wallet/nonce, /api/wallet/receipt, /api/wallet/deposit-address, /api/wallet/action/prepare, /api/wallet/action/submit, /api/wallet/submittx, /api/session/submittx.',
    '- Wallet and POST query routes may return HTTP 200 with {"error":"..."}; always check !resp.error (and resp.ok === true on submit routes).',
    '- Orderbook/trade/kline pair parameters must use canonical 32-byte AssetID keys returned by /api/tradingpairs or /api/oracle/markets.',
    '- frostbit.io returns 404 for native node /tx and /getaccountbalances; pq-wallet without a local node uses --offline --format base64 + POST /api/wallet/submittx.',
    '',
    '## Documentation (English)',
    ...docLines,
    '',
    '## Links',
    `- [Explorer & Trading Terminal](${SITE.origin}/)`,
    `- [Chinese Docs](${SITE.origin}/zh/docs/)`,
    `- [Engineering Blog](${SITE.blog})`,
    `- [Source Repository](${SITE.repo})`,
    '',
  ].join('\n')
}

function renderLlmsFullTxt(skills, order, docsById) {
  const parts = [
    renderLlmsTxt(skills, order, docsById),
    '---',
    '# Full Agent Skills',
    '',
    ...skills.flatMap((s) => [`## Skill: ${s.name} (${s.url})`, '', s.raw.trim(), '']),
    '---',
    '# Full English Documentation',
    '',
    ...order.flatMap((id) => {
      const doc = docsById.get(id)
      return [`<!-- ${SITE.origin}${staticDocPath('en', id)} -->`, docToMarkdown(doc, 'en').trim(), '']
    }),
  ]
  return parts.join('\n')
}

export function generateDocsSite({ outDir = DEFAULT_OUT_DIR, skillsDir = DEFAULT_SKILLS_DIR } = {}) {
  const { order, validIds } = validateDocCatalog()
  const skills = loadAgentSkills(skillsDir)
  const written = []

  for (const lang of ['en', 'zh']) {
    const docs = getLocalizedDocs(lang)
    const docsById = new Map(docs.map((d) => [d.id, d]))
    const tree = getLocalizedTree(lang)
    const sidebarBase = renderSidebarTree(tree, lang)

    const indexRel = lang === 'en' ? 'docs/index.html' : 'zh/docs/index.html'
    writeFileEnsureDir(path.join(outDir, indexRel), renderIndexPage(lang, tree, docsById, order, sidebarBase))
    written.push(indexRel)

    for (let idx = 0; idx < order.length; idx++) {
      const id = order[idx]
      const doc = docsById.get(id)
      const rel = lang === 'en' ? `docs/${id}/index.html` : `zh/docs/${id}/index.html`
      writeFileEnsureDir(
        path.join(outDir, rel),
        renderArticlePage(lang, doc, tree, docsById, order, idx, sidebarBase, validIds),
      )
      written.push(rel)
    }
  }

  for (const skill of skills) {
    const rel = `skills/${skill.dirName}/SKILL.md`
    writeFileEnsureDir(path.join(outDir, rel), skill.raw)
    written.push(rel)
  }

  const skillsIndex = {
    version: 1,
    origin: SITE.origin,
    updated: DOCS_LAST_UPDATED,
    skills: skills.map(({ name, description, url, path: relPath }) => ({ name, description, url, path: relPath })),
  }
  writeFileEnsureDir(path.join(outDir, '.well-known/skills/index.json'), JSON.stringify(skillsIndex, null, 2) + '\n')
  written.push('.well-known/skills/index.json')

  const enDocsById = new Map(getLocalizedDocs('en').map((d) => [d.id, d]))
  writeFileEnsureDir(path.join(outDir, 'llms.txt'), renderLlmsTxt(skills, order, enDocsById))
  writeFileEnsureDir(path.join(outDir, 'llms-full.txt'), renderLlmsFullTxt(skills, order, enDocsById))
  written.push('llms.txt', 'llms-full.txt')

  writeFileEnsureDir(path.join(outDir, 'zh/index.html'), renderZhRedirectPage())
  written.push('zh/index.html')

  const sitemapXml = renderSitemapXml()
  writeFileEnsureDir(path.join(outDir, 'sitemap.xml'), sitemapXml)
  written.push('sitemap.xml')

  return { written, articleCount: order.length, skillCount: skills.length, sitemapXml }
}

function runCli(argv) {
  let outDir = DEFAULT_OUT_DIR
  let skillsDir = DEFAULT_SKILLS_DIR
  let syncSitemap = false
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === '--sync-sitemap') syncSitemap = true
    else if (argv[i] === '--out' && argv[i + 1]) outDir = path.resolve(argv[++i])
    else if (argv[i] === '--skills-dir' && argv[i + 1]) skillsDir = path.resolve(argv[++i])
  }
  if (syncSitemap) {
    const xml = renderSitemapXml()
    writeFileEnsureDir(PUBLIC_SITEMAP_PATH, xml)
    console.log(`[docs-seo] synced ${path.relative(EXPLORER_ROOT, PUBLIC_SITEMAP_PATH)} (${xml.length} bytes)`)
    return
  }
  const t0 = Date.now()
  const { written, articleCount, skillCount } = generateDocsSite({ outDir, skillsDir })
  console.log(`[docs-seo] generated ${written.length} files (${articleCount} EN + ${articleCount} ZH docs, ${skillCount} skills) in ${Date.now() - t0}ms`)
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runCli(process.argv.slice(2))
}
