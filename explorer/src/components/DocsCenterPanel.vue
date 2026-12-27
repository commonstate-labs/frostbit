<script lang="ts">
import type { DocLang, DocPage } from '../docs/meta'

const docsCache: Partial<Record<DocLang, DocPage[]>> = {}
const docsInflight: Partial<Record<DocLang, Promise<DocPage[]>>> = {}

function loadDocs(lang: DocLang): Promise<DocPage[]> {
  const cached = docsCache[lang]
  if (cached) return Promise.resolve(cached)
  const pending = docsInflight[lang]
  if (pending) return pending
  const promise = (lang === 'en' ? import('../docs/en.js').then(m => m.englishDocs) : import('../docs/zh.js').then(m => m.zhDocs))
    .then(list => { docsCache[lang] = list; return list })
    .finally(() => { delete docsInflight[lang] })
  docsInflight[lang] = promise
  return promise
}
</script>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { BookOpen, ChevronDown, ChevronRight, ExternalLink, FileText, Folder, FolderOpen, Link, Search, X } from 'lucide-vue-next'
import { MdCatalog, MdPreview } from 'md-editor-v3'
import 'md-editor-v3/lib/preview.css'
import { currentRoutePath, isSpaRoutePath, navigateTo, normalizeSpaRoute, onRouteChange } from '../route'
import {
  DOCS_LAST_UPDATED,
  DOC_PUBLIC_ADDRESSES,
  docToMarkdown,
  findDocPath,
  getLocalizedTree,
  staticDocPath,
  validDocIds,
  type DocTreeNode,
} from '../docs/meta'

type TreeRow = {
  node: DocTreeNode
  depth: number
  branch: boolean
  expanded: boolean
  active: boolean
}

const emit = defineEmits<{ 'doc-title': [title: string] }>()

const { locale } = useI18n()
const isEnglish = computed(() => locale.value === 'en')
const docLang = computed<DocLang>(() => (isEnglish.value ? 'en' : 'zh'))
const docs = shallowRef<DocPage[]>(docsCache[docLang.value] ?? [])
const docsLoading = ref(!docs.value.length)
let loadSeq = 0
watch(docLang, lang => {
  const cached = docsCache[lang]
  if (cached) { docs.value = cached; docsLoading.value = false; return }
  const seq = ++loadSeq
  docs.value = []
  docsLoading.value = true
  void loadDocs(lang).then(list => {
    if (seq === loadSeq && docLang.value === lang) { docs.value = list; docsLoading.value = false }
  }, () => {
    if (seq === loadSeq && docLang.value === lang) docsLoading.value = false
  })
}, { immediate: true })
const docTree = computed<DocTreeNode[]>(() => getLocalizedTree(docLang.value))
const docsById = computed(() => new Map(docs.value.map(doc => [doc.id, doc])))
const initialExpanded = new Set(['start', 'account', 'trading', 'spot', 'futures', 'cross-chain', 'explorer-use', 'miners', 'witness-mining', 'node-mining', 'risk-faq'])
const expandedIds = ref<Set<string>>(initialExpanded)
const activeId = ref(readDocId())
const activeDoc = computed(() => docsById.value.get(activeId.value) || docs.value[0])
const activeDocId = computed(() => activeDoc.value?.id || activeId.value)
const activeTitle = computed(() => activeDoc.value?.title || findDocPath(docTree.value, activeDocId.value)?.slice(-1)[0] || (isEnglish.value ? 'Documentation' : '文档中心'))
const editorId = computed(() => `docs-center-${activeDocId.value}`)
const scrollElement = document.documentElement
const searchQuery = ref('')
const searchInput = ref<HTMLInputElement | null>(null)
const mobileTreeOpen = ref(false)
const reader = ref<HTMLElement | null>(null)
const linkMessage = ref('')
const zoomedImage = ref<{ src: string; alt: string } | null>(null)
const teamAddrOpen = ref(false)
const teamAddrCopied = ref(false)
const { orderbookLaunchAddress, incentivePoolAddress, teamPublicAddresses } = DOC_PUBLIC_ADDRESSES
const articleLink = computed(() => `/docs_center/${activeDocId.value}`)
const staticDocUrl = computed(() => staticDocPath(docLang.value, activeDocId.value))

watch(activeTitle, title => emit('doc-title', title), { immediate: true })

const searchResults = computed(() => {
  const terms = searchQuery.value.toLocaleLowerCase().trim().split(/\s+/).filter(Boolean)
  if (!terms.length) return []
  return docs.value.filter(doc => {
    const text = [doc.title, doc.summary, ...(doc.params || []).flatMap(item => [item.name, item.value]),
      ...doc.sections.flatMap(section => [section.heading, section.body || '', ...(section.bullets || []), section.code || '']),
      ...(doc.id === 'token-allocation' ? [orderbookLaunchAddress, incentivePoolAddress, ...teamPublicAddresses] : [])]
      .join(' ').toLocaleLowerCase()
    return terms.every(term => text.includes(term))
  })
})

async function copyTeamAddresses() {
  try {
    await navigator.clipboard.writeText([orderbookLaunchAddress, incentivePoolAddress, ...teamPublicAddresses].join('\n'))
    teamAddrCopied.value = true
    window.setTimeout(() => { teamAddrCopied.value = false }, 1800)
  } catch {              }
}

function readDocId() {
  const path = currentRoutePath().split(/[?#]/)[0]
  const id = path.startsWith('/docs_center/') ? path.slice('/docs_center/'.length) : 'docs-home'
  return validDocIds.has(id) ? id : 'docs-home'
}

function onDocLocationChange() {
  if (currentRoutePath().split(/[/?#]/)[1] !== 'docs_center') return
  activeId.value = readDocId()
  linkMessage.value = ''
  mobileTreeOpen.value = false
}

async function openDoc(id: string) {
  activeId.value = id
  linkMessage.value = ''
  mobileTreeOpen.value = false
  navigateTo(articleLink.value, { replace: false, notify: false })
  await nextTick()
  reader.value?.focus({ preventScroll: true })
  reader.value?.scrollIntoView({ block: 'start' })
}

function onReaderClick(event: MouseEvent) {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const target = event.target instanceof Element ? event.target : (event.target as Node | null)?.parentElement
  if (target instanceof HTMLImageElement && target.closest('.md-editor-preview')) {
    event.preventDefault()
    zoomedImage.value = { src: target.currentSrc || target.src, alt: target.alt }
    return
  }
  const anchor = target?.closest<HTMLAnchorElement>('a[href]')
  if (!anchor || anchor.closest('h1, h2, h3, h4, h5, h6') || anchor.hasAttribute('download')) return
  const href = anchor.getAttribute('href') || ''
  if (!href.startsWith('#')) return
  const normalized = normalizeSpaRoute(href)
  if (!isSpaRoutePath(normalized.split('?')[0] || '')) return
  event.preventDefault()
  navigateTo(normalized)
}

async function openMobileSearch() {
  mobileTreeOpen.value = true
  await nextTick()
  searchInput.value?.focus()
}

function onDocKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  if (zoomedImage.value) zoomedImage.value = null
  else if (mobileTreeOpen.value) mobileTreeOpen.value = false
}

watch(mobileTreeOpen, (isOpen) => {
  if (typeof document === 'undefined') return
  document.body.classList.toggle('docs-tree-scroll-lock', isOpen)
  if (isOpen) document.addEventListener('keydown', onDocKeydown)
  else if (!zoomedImage.value) document.removeEventListener('keydown', onDocKeydown)
})

watch(zoomedImage, (img) => {
  if (typeof document === 'undefined') return
  if (img) document.addEventListener('keydown', onDocKeydown)
  else if (!mobileTreeOpen.value) document.removeEventListener('keydown', onDocKeydown)
})

async function copyArticleLink() {
  try {
    const url = new URL(window.location.href)
    url.pathname = articleLink.value
    url.search = ''
    url.hash = ''
    await navigator.clipboard.writeText(url.href)
    linkMessage.value = isEnglish.value ? 'Link copied' : '链接已复制'
  } catch {
    linkMessage.value = isEnglish.value ? 'Copy the address from the article link below.' : '可从下方文章链接复制地址。'
  }
}

let stopRouteWatch: (() => void) | undefined
onMounted(() => {
  stopRouteWatch = onRouteChange(onDocLocationChange)
})
onUnmounted(() => {
  stopRouteWatch?.()
  if (typeof document !== 'undefined') {
    document.body.classList.remove('docs-tree-scroll-lock')
    document.removeEventListener('keydown', onDocKeydown)
  }
})

const activeMarkdown = computed(() => activeDoc.value ? docToMarkdown(activeDoc.value, docLang.value) : '')

function hasActiveDoc(node: DocTreeNode, docId: string): boolean {
  if (node.docId === docId) return true
  return !!node.children?.some(child => hasActiveDoc(child, docId))
}

const visibleRows = computed<TreeRow[]>(() => {
  const rows: TreeRow[] = []
  const visit = (nodes: DocTreeNode[], depth: number) => {
    for (const node of nodes) {
      const branch = !!node.children?.length
      const expanded = expandedIds.value.has(node.id)
      rows.push({ node, depth, branch, expanded, active: hasActiveDoc(node, activeDocId.value) })
      if (branch && expanded && node.children) visit(node.children, depth + 1)
    }
  }
  visit(docTree.value, 0)
  return rows
})

const activePath = computed(() => findDocPath(docTree.value, activeDocId.value)?.join(' / ') || (isEnglish.value ? 'Documentation' : '文档中心'))

function toggleNode(node: DocTreeNode) {
  const next = new Set(expandedIds.value)
  if (next.has(node.id)) next.delete(node.id)
  else next.add(node.id)
  expandedIds.value = next
}

function selectNode(node: DocTreeNode) {
  if (node.children?.length) {
    toggleNode(node)
    return
  }
  if (node.docId) void openDoc(node.docId)
}

function rowPadding(depth: number) {
  return `${10 + depth * 18}px`
}
</script>

<template>
  <div class="docs-center">
    <div class="docs-mobile-bar">
      <button
        type="button"
        class="docs-mobile-trigger"
        :aria-expanded="mobileTreeOpen"
        aria-controls="docs-tree-drawer"
        @click="mobileTreeOpen = !mobileTreeOpen"
      >
        <BookOpen :size="16" class="docs-mobile-icon" aria-hidden="true" />
        <span class="docs-mobile-tag">{{ isEnglish ? 'Docs' : '目录' }}</span>
        <span class="docs-mobile-current">{{ activeTitle }}</span>
        <ChevronDown :size="15" class="docs-mobile-chevron" :class="{ open: mobileTreeOpen }" aria-hidden="true" />
      </button>
      <button
        type="button"
        class="docs-mobile-search-btn"
        :aria-label="isEnglish ? 'Search documentation' : '搜索文档'"
        @click="openMobileSearch"
      >
        <Search :size="16" aria-hidden="true" />
      </button>
    </div>
    <div v-if="mobileTreeOpen" class="docs-tree-backdrop" aria-hidden="true" @click="mobileTreeOpen = false"></div>
    <aside id="docs-tree-drawer" class="docs-tree" :class="{ 'is-mobile-open': mobileTreeOpen }">
      <div class="tree-head">
        <div>
          <div class="tree-title">{{ isEnglish ? 'Documentation' : '文档中心' }}</div>
          <div class="tree-subtitle">{{ isEnglish ? 'User and miner guide' : '用户与矿工手册' }}</div>
        </div>
        <div class="tree-head-right">
          <div class="tree-meta">
            <span>{{ docTree.length }} {{ isEnglish ? 'sections' : '组' }}</span>
            <span>{{ validDocIds.size }} {{ isEnglish ? 'articles' : '篇' }}</span>
          </div>
          <button
            type="button"
            class="tree-close-btn"
            :aria-label="isEnglish ? 'Close navigation' : '关闭目录'"
            @click="mobileTreeOpen = false"
          >
            <X :size="17" aria-hidden="true" />
          </button>
        </div>
      </div>

      <div class="docs-search">
        <Search :size="16" aria-hidden="true" />
        <input
          ref="searchInput"
          v-model="searchQuery"
          type="search"
          :aria-label="isEnglish ? 'Search documentation' : '搜索文档'"
          :placeholder="isEnglish ? 'Search topics or symptoms' : '搜索主题、参数或故障现象'"
          @keydown.esc="searchQuery = ''"
        />
        <button v-if="searchQuery" type="button" :aria-label="isEnglish ? 'Clear search' : '清空搜索'" @click="searchQuery = ''">
          <X :size="15" />
        </button>
      </div>
      <nav v-if="searchQuery.trim()" class="search-results" :aria-label="isEnglish ? 'Search results' : '搜索结果'">
        <p class="search-count" role="status">{{ isEnglish ? `${searchResults.length} matching articles` : `找到 ${searchResults.length} 篇文章` }}</p>
        <button v-for="result in searchResults" :key="result.id" type="button" class="search-result" :class="{ active: activeDocId === result.id }" @click="openDoc(result.id)">
          <strong>{{ result.title }}</strong>
          <span>{{ result.summary }}</span>
        </button>
        <p v-if="!searchResults.length" class="search-empty">{{ isEnglish ? 'Try a shorter term, asset name, or status such as SIGNED.' : '试试更短的关键词、资产名称或 SIGNED 等状态。' }}</p>
      </nav>
      <nav v-else class="tree-list" :aria-label="isEnglish ? 'Documentation navigation' : '文档目录'">
        <button
          v-for="row in visibleRows"
          :key="row.node.id"
          :class="['tree-row', { branch: row.branch, leaf: !row.branch, expanded: row.expanded, active: row.active }]"
          :style="{ paddingLeft: rowPadding(row.depth) }"
          type="button"
            :aria-expanded="row.branch ? row.expanded : undefined"
            :aria-current="!row.branch && row.active ? 'page' : undefined"
          @click="selectNode(row.node)"
        >
          <ChevronRight v-if="row.branch" class="tree-chevron" :size="14" :stroke-width="2.4" />
          <span v-else class="tree-rail"></span>
          <FolderOpen v-if="row.branch && row.expanded" class="tree-icon" :size="14" :stroke-width="2.2" />
          <Folder v-else-if="row.branch" class="tree-icon" :size="14" :stroke-width="2.2" />
          <FileText v-else class="tree-icon" :size="14" :stroke-width="2.2" />
          <span class="tree-label">{{ row.node.title }}</span>
        </button>
      </nav>
      <a class="doc-standalone-link" :href="staticDocUrl">
        <ExternalLink :size="13" aria-hidden="true" />
        <span>{{ isEnglish ? 'Standalone reading page' : '独立阅读页（可分享/收录）' }}</span>
      </a>
    </aside>

    <article ref="reader" class="doc-reader" tabindex="-1" :aria-label="activeTitle" @click="onReaderClick">
      <div class="doc-breadcrumb">{{ activePath }}</div>
      <div class="doc-meta">
        <span>{{ isEnglish ? `Documentation updated ${DOCS_LAST_UPDATED}` : `文档更新于 ${DOCS_LAST_UPDATED}` }}</span>
        <button type="button" @click="copyArticleLink"><Link :size="13" />{{ isEnglish ? 'Copy link' : '复制链接' }}</button>
        <span v-if="linkMessage" role="status">{{ linkMessage }} <a :href="articleLink">{{ isEnglish ? 'Article link' : '文章链接' }}</a></span>
      </div>
      <MdPreview
        v-if="activeDoc"
        :key="editorId"
        :id="editorId"
        :model-value="activeMarkdown"
        :language="isEnglish ? 'en-US' : 'zh-CN'"
        theme="dark"
        preview-theme="vuepress"
        code-theme="github"
        :show-code-row-number="false"
        no-mermaid
        no-highlight
        no-katex
        no-echarts
      />
      <p v-else-if="docsLoading" class="doc-loading" role="status">{{ isEnglish ? 'Loading documentation…' : '正在加载文档…' }}</p>
      <div
        v-if="activeDoc?.id === 'token-allocation'"
        class="team-addr-pop-wrap"
        @mouseenter="teamAddrOpen = true"
        @mouseleave="teamAddrOpen = false"
        @keydown.esc="teamAddrOpen = false"
      >
        <button
          type="button"
          class="team-addr-trigger"
          :aria-expanded="teamAddrOpen"
          @click="teamAddrOpen = !teamAddrOpen"
          @focus="teamAddrOpen = true"
        >
          {{ isEnglish ? 'Public treasury & team addresses' : '公开国库与团队地址' }}
        </button>
        <div
          v-if="teamAddrOpen"
          class="team-addr-popover"
          role="region"
          :aria-label="isEnglish ? 'Public treasury and team addresses' : '公开国库与团队地址'"
        >
          <div class="team-addr-pop-head">
            <span>{{ isEnglish ? 'Public addresses (canonical lowercase 0x)' : '公开地址（本链规范小写 0x）' }}</span>
            <button type="button" class="team-addr-copy" @click="copyTeamAddresses">
              {{ teamAddrCopied ? (isEnglish ? 'Copied' : '已复制') : (isEnglish ? 'Copy all' : '复制全部') }}
            </button>
          </div>
          <div class="team-addr-group-label">{{ isEnglish ? 'Orderbook launch address (129,000,000 FB)' : '公发挂单地址（129,000,000 FB）' }}</div>
          <div class="team-addr-launch"><code>{{ orderbookLaunchAddress }}</code></div>
          <div class="team-addr-group-label">{{ isEnglish ? 'Cold-start incentive pool (5,000,000 FB)' : '生态冷启动激励库地址（5,000,000 FB）' }}</div>
          <div class="team-addr-launch"><code>{{ incentivePoolAddress }}</code></div>
          <div class="team-addr-group-label">{{ isEnglish ? 'Team addresses (16,000,000 FB)' : '团队地址（16,000,000 FB）' }}</div>
          <ol class="team-addr-list">
            <li v-for="(addr, idx) in teamPublicAddresses" :key="addr">
              <span class="team-addr-idx">{{ idx + 1 }}</span>
              <code>{{ addr }}</code>
            </li>
          </ol>
        </div>
      </div>
    </article>

    <aside class="doc-toc">
      <div class="doc-toc-title">{{ isEnglish ? 'On this page' : '本页目录' }}</div>
      <MdCatalog
        v-if="activeDoc"
        :key="editorId"
        :editor-id="editorId"
        :scroll-element="scrollElement"
        theme="dark"
        :offset-top="80"
        :catalog-max-depth="3"
      />
    </aside>

    <div
      v-if="zoomedImage"
      class="doc-lightbox"
      role="dialog"
      aria-modal="true"
      :aria-label="zoomedImage.alt || (isEnglish ? 'Screenshot preview' : '截图预览')"
      @click.self="zoomedImage = null"
    >
      <button type="button" class="doc-lightbox-close" :aria-label="isEnglish ? 'Close preview' : '关闭预览'" @click="zoomedImage = null">
        <X :size="20" aria-hidden="true" />
      </button>
      <img :src="zoomedImage.src" :alt="zoomedImage.alt" />
    </div>
  </div>
</template>

<style scoped>
.docs-center {
  display: grid;
  grid-template-columns: clamp(250px, 22vw, 300px) minmax(0, 1fr) clamp(210px, 18vw, 260px);
  align-items: start;
  gap: clamp(20px, 3vw, 56px);
  width: 100%;
  color: #dbe4ef;
  font-family: var(--font-main);
}

.docs-tree {
  position: sticky;
  top: 12px;
  align-self: start;
  max-height: calc(100vh - 120px);
  overflow: auto;
  padding: 14px 16px 18px 20px;
  border-right: 1px solid rgba(148, 163, 184, 0.16);
}

.tree-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.tree-title {
  color: #f8fafc;
  font-size: 17px;
  font-weight: 800;
  line-height: 1.2;
}

.tree-subtitle {
  margin-top: 4px;
  color: #8aa0b8;
  font-size: 12px;
  font-weight: 650;
}

.tree-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 3px;
  color: #fbbf24;
  font-size: 11px;
  font-weight: 800;
  white-space: nowrap;
}

.tree-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.doc-standalone-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-top: 14px;
  padding: 6px 10px;
  border: 1px solid rgba(56, 189, 248, 0.25);
  border-radius: 7px;
  color: #7dd3fc;
  font-size: 12px;
  font-weight: 600;
  text-decoration: none;
}

.doc-standalone-link:hover {
  border-color: #22d3ee;
  background: rgba(8, 145, 178, 0.12);
}

.docs-search {
  display: flex;
  align-items: center;
  gap: 8px;
  border: 1px solid #334155;
  border-radius: 8px;
  padding: 9px 10px;
  margin-bottom: 14px;
  color: #94a3b8;
}

.docs-search:focus-within { border-color: #22d3ee; }
.docs-search input { min-width: 0; width: 100%; background: transparent; border: 0; outline: 0; color: #f1f5f9; font: inherit; font-size: 12px; }
.docs-search input::-webkit-search-cancel-button { display: none; }
.docs-search button { display: flex; background: none; color: #cbd5e1; border: 0; cursor: pointer; padding: 2px; }
.search-results { display: flex; flex-direction: column; gap: 6px; }
.search-count, .search-empty { color: #94a3b8; font-size: 12px; line-height: 1.6; margin: 0 0 8px; }
.search-result { display: flex; flex-direction: column; gap: 5px; width: 100%; text-align: left; padding: 10px; border: 1px solid transparent; border-radius: 8px; background: transparent; color: #cbd5e1; cursor: pointer; }
.search-result:hover, .search-result.active { background: rgba(8, 145, 178, 0.12); border-color: #164e63; }
.search-result strong { color: #67e8f9; font-size: 13px; }
.search-result span { font-size: 12px; line-height: 1.6; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.search-result:focus-visible, .doc-meta button:focus-visible { outline: 2px solid #22d3ee; outline-offset: 2px; }

.tree-row {
  width: 100%;
  min-height: 32px;
  display: grid;
  grid-template-columns: 16px 18px minmax(0, 1fr);
  align-items: center;
  gap: 7px;
  border: 0;
  background: transparent;
  color: #9fb1c7;
  text-align: left;
  padding-top: 6px;
  padding-right: 10px;
  padding-bottom: 6px;
  border-radius: 7px;
  cursor: pointer;
  font: inherit;
  font-size: 13px;
  font-weight: 700;
}

.tree-row:hover {
  color: #e2e8f0;
  background: rgba(148, 163, 184, 0.08);
}

.tree-row:focus-visible {
  outline: 2px solid rgba(34, 211, 238, 0.6);
  outline-offset: -2px;
}

.tree-row.active {
  color: #67e8f9;
  background: rgba(8, 145, 178, 0.12);
}

.tree-row.branch {
  color: #c6d3e1;
}

.tree-row.branch.active {
  color: #f8fafc;
}

.tree-chevron {
  color: #64748b;
  transform: rotate(0deg);
  transition: transform 0.16s ease, color 0.16s ease;
}

.tree-row.expanded .tree-chevron {
  transform: rotate(90deg);
  color: #67e8f9;
}

.tree-rail {
  width: 10px;
  height: 17px;
  border-left: 1px solid rgba(148, 163, 184, 0.28);
  border-bottom: 1px solid rgba(148, 163, 184, 0.28);
  border-bottom-left-radius: 4px;
  justify-self: center;
}

.tree-icon {
  color: #38bdf8;
  flex-shrink: 0;
}

.tree-row.leaf .tree-icon {
  color: #a7b6c8;
}

.tree-row.leaf.active .tree-icon,
.tree-row.leaf.active .tree-rail {
  color: #22d3ee;
  border-color: rgba(34, 211, 238, 0.75);
}

.tree-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.doc-reader {
  justify-self: center;
  width: min(100%, 820px);
  min-width: 0;
  padding: 2px 0 56px;
}

.doc-breadcrumb {
  margin: 0 20px 12px;
  color: #67e8f9;
  font-size: 12px;
  font-weight: 800;
  line-height: 1.5;
}

.doc-reader:focus { outline: none; }
.doc-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; margin: 0 20px 18px; color: #94a3b8; font-size: 12px; line-height: 1.6; }
.doc-meta button { display: inline-flex; align-items: center; gap: 5px; border: 1px solid #334155; border-radius: 6px; padding: 4px 8px; background: transparent; color: #67e8f9; cursor: pointer; font: inherit; }
.doc-meta a { color: #67e8f9; }
.doc-loading { margin: 0 20px; color: #94a3b8; font-size: 13px; }

.doc-reader :deep(.md-editor) {
  --md-bk-color: transparent;
  --md-border-color: transparent;
  border: 0;
  background: transparent;
}

.doc-reader :deep(.md-editor-preview) {
  padding: 0 20px;
  overflow-x: auto;
  word-break: normal;
  font-family: var(--font-main);
}

.doc-reader :deep(.md-editor-preview h1) {
  letter-spacing: -0.02em;
}

.doc-reader :deep(.md-editor-preview blockquote) {
  border-left-color: #22d3ee;
  background: rgba(8, 145, 178, 0.08);
}

.doc-reader :deep(.md-editor-preview table) {
  display: table;
  width: 100%;
  font-size: 13px;
}

.doc-reader :deep(.md-editor-preview th),
.doc-reader :deep(.md-editor-preview td) {
  padding: 8px 10px;
}

.doc-reader :deep(.md-editor-preview pre) {
  border: 1px solid rgba(148, 163, 184, 0.18);
  border-radius: 10px;
}

.doc-reader :deep(.md-editor-preview img) {
  display: block;
  width: 100%;
  height: auto;
  margin: 14px 0 6px;
  border: 1px solid rgba(148, 163, 184, 0.24);
  border-radius: 10px;
  background: #070d1a;
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.45);
  cursor: zoom-in;
}

.doc-reader :deep(.md-editor-preview p:has(> img) + p > em) {
  display: block;
  margin-top: -2px;
  color: #94a3b8;
  font-size: 12.5px;
  font-style: normal;
  text-align: center;
}

.doc-lightbox {
  position: fixed;
  inset: 0;
  z-index: 400;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(2, 6, 23, 0.9);
  backdrop-filter: blur(8px);
}

.doc-lightbox img {
  max-width: min(96vw, 1520px);
  max-height: 92vh;
  border: 1px solid rgba(148, 163, 184, 0.28);
  border-radius: 10px;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.75);
}

.doc-lightbox-close {
  position: fixed;
  top: 16px;
  right: 20px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  border: 1px solid rgba(148, 163, 184, 0.35);
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.9);
  color: #f8fafc;
  cursor: pointer;
}

.doc-lightbox-close:hover {
  border-color: #22d3ee;
  color: #67e8f9;
}

.team-addr-pop-wrap {
  position: relative;
  display: inline-block;
  margin: 4px 20px 0;
}

.team-addr-trigger {
  border: 1px dashed rgba(34, 211, 238, 0.55);
  border-radius: 7px;
  padding: 5px 11px;
  background: rgba(8, 145, 178, 0.1);
  color: #67e8f9;
  font: inherit;
  font-size: 12px;
  font-weight: 700;
  cursor: pointer;
}

.team-addr-trigger:hover,
.team-addr-trigger:focus-visible {
  background: rgba(8, 145, 178, 0.2);
  border-color: #22d3ee;
  outline: none;
}

.team-addr-popover {
  position: absolute;
  left: 0;
  bottom: calc(100% + 8px);
  z-index: 30;
  width: min(88vw, 420px);
  padding: 10px 12px;
  border: 1px solid rgba(34, 211, 238, 0.35);
  border-radius: 10px;
  background: #0b1220;
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.6);
}

.team-addr-popover::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  top: 100%;
  height: 10px;
}

.team-addr-pop-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;
  padding-bottom: 6px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.18);
  color: #e2e8f0;
  font-size: 12px;
  font-weight: 700;
}

.team-addr-copy {
  border: 1px solid #334155;
  border-radius: 5px;
  padding: 2px 8px;
  background: transparent;
  color: #67e8f9;
  font: inherit;
  font-size: 11px;
  cursor: pointer;
  white-space: nowrap;
}

.team-addr-copy:hover { border-color: #22d3ee; }

.team-addr-group-label {
  margin: 6px 0 4px;
  color: #67e8f9;
  font-size: 11px;
  font-weight: 700;
}

.team-addr-launch {
  margin-bottom: 8px;
  padding: 4px 8px;
  border-radius: 6px;
  background: rgba(8, 145, 178, 0.12);
  font-size: 11.5px;
  line-height: 1.5;
}

.team-addr-launch code {
  color: #e2e8f0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  user-select: all;
}

.team-addr-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-height: 55vh;
  overflow-y: auto;
}

.team-addr-list li {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11.5px;
  line-height: 1.5;
}

.team-addr-idx {
  width: 18px;
  text-align: right;
  color: #64748b;
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
}

.team-addr-list code {
  color: #cbd5e1;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  user-select: all;
}

.doc-toc {
  position: sticky;
  top: 18px;
  align-self: start;
  max-height: calc(100vh - 130px);
  overflow: auto;
  padding: 8px 20px 20px 18px;
  border-left: 1px solid rgba(148, 163, 184, 0.16);
}

.doc-toc-title {
  margin: 0 8px 8px;
  color: #e2e8f0;
  font-size: 12px;
  font-weight: 800;
}

.doc-toc :deep(.md-editor-catalog-link) {
  padding-block: 3px;
  padding-inline-start: 10px;
}

.doc-toc :deep(.md-editor-catalog-link span) {
  color: #8293a8;
  font-size: 12px;
}

.doc-toc :deep(.md-editor-catalog-active > span),
.doc-toc :deep(.md-editor-catalog-link span:hover) {
  color: #67e8f9;
}

.doc-toc :deep(.md-editor-catalog-indicator) {
  width: 2px;
  background-color: #22d3ee;
}

.docs-mobile-bar,
.docs-tree-backdrop,
.tree-close-btn {
  display: none;
}

.tree-head-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

@media (max-width: 1180px) {
  .docs-center {
    grid-template-columns: 260px minmax(0, 1fr);
    gap: clamp(20px, 3vw, 36px);
  }

  .doc-toc {
    display: none;
  }
}

@media (max-width: 768px) {
  :global(body.docs-tree-scroll-lock) {
    overflow: hidden;
  }

  .docs-center {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  .docs-mobile-bar {
    position: sticky;
    top: calc(56px + env(safe-area-inset-top));
    z-index: 15;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    background: rgba(8, 13, 27, 0.88);
    backdrop-filter: blur(14px);
    -webkit-backdrop-filter: blur(14px);
    border-bottom: 1px solid rgba(148, 163, 184, 0.14);
  }

  .docs-mobile-trigger {
    flex: 1;
    min-width: 0;
    min-height: 38px;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 11px;
    border-radius: 10px;
    border: 1px solid rgba(56, 189, 248, 0.24);
    background: rgba(15, 23, 42, 0.72);
    color: #e2e8f0;
    font: inherit;
    font-size: 13px;
    font-weight: 700;
    text-align: left;
    cursor: pointer;
  }

  .docs-mobile-icon { color: #38bdf8; flex-shrink: 0; }
  .docs-mobile-tag {
    font-size: 11px;
    font-weight: 800;
    color: #67e8f9;
    padding: 2px 6px;
    border-radius: 5px;
    background: rgba(8, 145, 178, 0.18);
    flex-shrink: 0;
  }
  .docs-mobile-current {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: #f1f5f9;
  }
  .docs-mobile-chevron { color: #94a3b8; flex-shrink: 0; transition: transform 0.18s ease; }
  .docs-mobile-chevron.open { transform: rotate(180deg); color: #67e8f9; }

  .docs-mobile-search-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 38px;
    height: 38px;
    border-radius: 10px;
    border: 1px solid rgba(148, 163, 184, 0.2);
    background: rgba(15, 23, 42, 0.72);
    color: #cbd5e1;
    cursor: pointer;
    flex-shrink: 0;
  }

  .docs-tree-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 200;
    background: rgba(2, 6, 23, 0.72);
    backdrop-filter: blur(5px);
    -webkit-backdrop-filter: blur(5px);
  }

  .docs-tree {
    position: fixed;
    top: 0;
    left: 0;
    bottom: 0;
    z-index: 201;
    width: min(88vw, 340px);
    max-height: none;
    height: 100dvh;
    box-sizing: border-box;
    padding: calc(14px + env(safe-area-inset-top)) 14px calc(24px + env(safe-area-inset-bottom));
    background: rgba(8, 13, 27, 0.98);
    border-right: 1px solid rgba(148, 163, 184, 0.18);
    box-shadow: 16px 0 44px rgba(0, 0, 0, 0.65);
    transform: translateX(-100%);
    visibility: hidden;
    pointer-events: none;
    transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1), visibility 0.22s;
    overscroll-behavior: contain;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.25) transparent;
  }

  .docs-tree.is-mobile-open {
    transform: translateX(0);
    visibility: visible;
    pointer-events: auto;
  }

  .tree-close-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 36px;
    height: 36px;
    border-radius: 9px;
    border: 1px solid rgba(148, 163, 184, 0.2);
    background: rgba(30, 41, 59, 0.65);
    color: #cbd5e1;
    cursor: pointer;
  }

  .docs-search input {
    font-size: 16px;
  }

  .tree-row {
    min-height: 40px;
  }

  .doc-reader {
    padding: 14px 16px 32px;
    scroll-margin-top: calc(108px + env(safe-area-inset-top));
  }

  .doc-breadcrumb,
  .doc-meta,
  .team-addr-pop-wrap {
    margin-left: 0;
    margin-right: 0;
  }

  .doc-reader :deep(.md-editor-preview) {
    padding: 0;
  }

  .doc-reader :deep(.md-editor-preview table) {
    display: block;
    width: 100%;
    overflow-x: auto;
    -webkit-overflow-scrolling: touch;
  }

  .team-addr-popover {
    width: min(calc(100vw - 32px), 400px);
    max-width: calc(100vw - 32px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .docs-tree { transition: none; }
}
</style>
