<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight, ExternalLink, FileText, Folder, FolderOpen, Link, Search, X } from 'lucide-vue-next'
import { MdCatalog, MdPreview } from 'md-editor-v3'
import 'md-editor-v3/lib/preview.css'
import {
  DOCS_LAST_UPDATED,
  DOC_PUBLIC_ADDRESSES,
  docToMarkdown,
  findDocPath,
  getLocalizedDocs,
  getLocalizedTree,
  staticDocPath,
  zhDocs,
  type DocPage,
  type DocTreeNode,
} from '../docs/catalog'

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
const docLang = computed<'en' | 'zh'>(() => (isEnglish.value ? 'en' : 'zh'))
const docs = computed<DocPage[]>(() => getLocalizedDocs(docLang.value))
const docTree = computed<DocTreeNode[]>(() => getLocalizedTree(docLang.value))
const docsById = computed(() => new Map(docs.value.map(doc => [doc.id, doc])))
const initialExpanded = new Set(['start', 'account', 'trading', 'spot', 'futures', 'cross-chain', 'explorer-use', 'miners', 'witness-mining', 'node-mining', 'risk-faq'])
const expandedIds = ref<Set<string>>(initialExpanded)
const activeId = ref(readDocId())
const activeDoc = computed(() => docsById.value.get(activeId.value) || docs.value[0])
const editorId = computed(() => `docs-center-${activeDoc.value.id}`)
const scrollElement = document.documentElement
const searchQuery = ref('')
const reader = ref<HTMLElement | null>(null)
const linkMessage = ref('')
const teamAddrOpen = ref(false)
const teamAddrCopied = ref(false)
const { orderbookLaunchAddress, incentivePoolAddress, teamPublicAddresses } = DOC_PUBLIC_ADDRESSES
const articleLink = computed(() => `#docs_center/${activeDoc.value.id}`)
const staticDocUrl = computed(() => staticDocPath(docLang.value, activeDoc.value.id))

watch(() => activeDoc.value.title, title => emit('doc-title', title), { immediate: true })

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
  const id = window.location.hash.startsWith('#docs_center/') ? window.location.hash.slice('#docs_center/'.length) : 'docs-home'
  return zhDocs.some(doc => doc.id === id) ? id : 'docs-home'
}

function onDocLocationChange() {
  if (window.location.hash.split('/')[0] !== '#docs_center') return
  activeId.value = readDocId()
  linkMessage.value = ''
}

async function openDoc(id: string) {
  activeId.value = id
  linkMessage.value = ''
  if (window.location.hash !== articleLink.value) history.pushState(null, '', articleLink.value)
  await nextTick()
  reader.value?.focus({ preventScroll: true })
  reader.value?.scrollIntoView({ block: 'start' })
}

async function copyArticleLink() {
  try {
    const url = new URL(window.location.href)
    url.hash = articleLink.value
    await navigator.clipboard.writeText(url.href)
    linkMessage.value = isEnglish.value ? 'Link copied' : '链接已复制'
  } catch {
    linkMessage.value = isEnglish.value ? 'Copy the address from the article link below.' : '可从下方文章链接复制地址。'
  }
}

onMounted(() => {
  window.addEventListener('hashchange', onDocLocationChange)
  window.addEventListener('popstate', onDocLocationChange)
})
onUnmounted(() => {
  window.removeEventListener('hashchange', onDocLocationChange)
  window.removeEventListener('popstate', onDocLocationChange)
})

const activeMarkdown = computed(() => docToMarkdown(activeDoc.value, docLang.value))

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
      rows.push({ node, depth, branch, expanded, active: hasActiveDoc(node, activeDoc.value.id) })
      if (branch && expanded && node.children) visit(node.children, depth + 1)
    }
  }
  visit(docTree.value, 0)
  return rows
})

const activePath = computed(() => findDocPath(docTree.value, activeDoc.value.id)?.join(' / ') || (isEnglish.value ? 'Documentation' : '文档中心'))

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
    <aside class="docs-tree">
      <div class="tree-head">
        <div>
          <div class="tree-title">{{ isEnglish ? 'Documentation' : '文档中心' }}</div>
          <div class="tree-subtitle">{{ isEnglish ? 'User and miner guide' : '用户与矿工手册' }}</div>
        </div>
        <div class="tree-meta">
          <span>{{ docTree.length }} {{ isEnglish ? 'sections' : '组' }}</span>
          <span>{{ docs.length }} {{ isEnglish ? 'articles' : '篇' }}</span>
        </div>
      </div>

      <div class="docs-search">
        <Search :size="16" aria-hidden="true" />
        <input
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
        <button v-for="result in searchResults" :key="result.id" type="button" class="search-result" :class="{ active: activeDoc.id === result.id }" @click="openDoc(result.id)">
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

    <article ref="reader" class="doc-reader" tabindex="-1" :aria-label="activeDoc.title">
      <div class="doc-breadcrumb">{{ activePath }}</div>
      <div class="doc-meta">
        <span>{{ isEnglish ? `Documentation updated ${DOCS_LAST_UPDATED}` : `文档更新于 ${DOCS_LAST_UPDATED}` }}</span>
        <button type="button" @click="copyArticleLink"><Link :size="13" />{{ isEnglish ? 'Copy link' : '复制链接' }}</button>
        <span v-if="linkMessage" role="status">{{ linkMessage }} <a :href="articleLink">{{ isEnglish ? 'Article link' : '文章链接' }}</a></span>
      </div>
      <MdPreview
        :key="editorId"
        :id="editorId"
        :model-value="activeMarkdown"
        :language="isEnglish ? 'en-US' : 'zh-CN'"
        theme="dark"
        preview-theme="vuepress"
        code-theme="github"
        :show-code-row-number="false"
        no-katex
        no-echarts
      />
      <div
        v-if="activeDoc.id === 'token-allocation'"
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
        :key="editorId"
        :editor-id="editorId"
        :scroll-element="scrollElement"
        theme="dark"
        :offset-top="80"
        :catalog-max-depth="3"
      />
    </aside>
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
  font-family: 'Outfit', sans-serif;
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
  font-family: 'Outfit', sans-serif;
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

@media (max-width: 1180px) {
  .docs-center {
    grid-template-columns: 260px minmax(0, 1fr);
    gap: clamp(20px, 3vw, 36px);
  }

  .doc-toc {
    display: none;
  }
}

@media (max-width: 820px) {
  .docs-center {
    grid-template-columns: 1fr;
    gap: 18px;
  }

  .docs-tree {
    position: static;
    max-height: 360px;
    border-right: 0;
    border-bottom: 1px solid rgba(148, 163, 184, 0.16);
    padding: 0 0 16px;
  }

  .doc-reader :deep(.md-editor-preview) {
    padding: 0;
  }
}

@media (max-width: 640px) {
  .tree-head {
    flex-direction: column;
  }

  .tree-meta {
    flex-direction: row;
    align-items: center;
  }

  .doc-breadcrumb, .doc-meta {
    margin-left: 0;
    margin-right: 0;
  }
}
</style>
