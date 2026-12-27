<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ref, computed, defineAsyncComponent, onMounted, onUnmounted, watch } from 'vue'
const NetworkStatusPanel = defineAsyncComponent(() => import('./components/NetworkStatusPanel.vue'))
const MinerStatusPanel = defineAsyncComponent(() => import('./components/MinerStatusPanel.vue'))
const SearchPanel = defineAsyncComponent(() => import('./components/SearchPanel.vue'))
import type { NodesResponse } from './types'
import { preconnect } from './useWebSocket'
import { fetchNodes } from './api'
import { ensureLocaleLoaded } from './i18n'
import { setLocal20ObservationNodes } from './local20Network'
const WithdrawQueue = defineAsyncComponent(() => import('./components/frost/WithdrawQueue.vue'))
const WitnessFlow = defineAsyncComponent(() => import('./components/frost/WitnessFlow.vue'))
const DkgTimeline = defineAsyncComponent(() => import('./components/frost/DkgTimeline.vue'))
const WitnessList = defineAsyncComponent(() => import('./components/frost/WitnessList.vue'))
const TradingPanel = defineAsyncComponent(() => import('./components/TradingPanel.vue'))
const FuturesPanel = defineAsyncComponent(() => import('./components/FuturesPanel.vue'))
const DetailPage = defineAsyncComponent(() => import('./components/DetailPage.vue'))
const GlobalTxModal = defineAsyncComponent(() => import('./components/GlobalTxModal.vue'))
const Local20WalletConnector = defineAsyncComponent(() => import('./components/Local20WalletConnector.vue'))
const MyAssetsPanel = defineAsyncComponent(() => import('./components/MyAssetsPanel.vue'))
const WitnessMinerPanel = defineAsyncComponent(() => import('./components/WitnessMinerPanel.vue'))
const BridgePanel = defineAsyncComponent(() => import('./components/BridgePanel.vue'))
const DepositStatusPage = defineAsyncComponent(() => import('./components/DepositStatusPage.vue'))
const TokenPanel = defineAsyncComponent(() => import('./components/TokenPanel.vue'))
const DocsCenterPanel = defineAsyncComponent(() => import('./components/DocsCenterPanel.vue'))
const BuybackOraclePanel = defineAsyncComponent(() => import('./components/BuybackOraclePanel.vue'))

const RecentTxsPanel = defineAsyncComponent(() => import('./components/RecentTxsPanel.vue'))
const ReferralPanel = defineAsyncComponent(() => import('./components/ReferralPanel.vue'))
const UserActivityPanel = defineAsyncComponent(() => import('./components/UserActivityPanel.vue'))
const CampaignsPanel = defineAsyncComponent(() => import('./components/CampaignsPanel.vue'))
const BridgeProgressCapsule = defineAsyncComponent(() => import('./components/BridgeProgressCapsule.vue'))
import MobileNavShell from './components/MobileNavShell.vue'
import { explorerStore, addExplorer, removeExplorer } from './explorerStore'
import { wallet } from './walletStore'
import { setBridgeCapsuleContext, stopBridgeTaskPolling } from './bridgeTaskStore'
import { parseDetailRoute, setDetailNodeContext, recordRouteTrail, resolveDetailBackHash } from './detailRoutes'
import { currentRoutePath, handleSpaLinkClick, migrateLegacyHashRoute, navigateTo, onRouteChange } from './route'
import { DEFAULT_TAB, VALID_TABS, formatPageTitle, parseProtocolSectionHash, parseTabHash, resolveHtmlLang, resolveInitialTab, type AppTab, type ProtocolSection } from './pageTitle'
import { txModal, openTxModal, closeTxModal, handleTxLinkClick } from './txModal'
import { isBridgeDepositStatusRoute, parseDepositStatusQuery, readBridgeAssetRoute, type DepositStatusQuery } from './bridgeRechargeRoute'
import { parseCampaignRoute } from './campaigns'
import { useMessageHistory } from './userMessageHistory'

const newExplorerInput = ref('')
const newExplorerField = ref<HTMLInputElement | null>(null)
function handleAddExplorer() {
  const v = newExplorerInput.value.trim()
  if (!v) return
  try {
    addExplorer(v)
    newExplorerField.value?.setCustomValidity('')
  } catch {
    newExplorerField.value?.setCustomValidity(locale.value === 'en'
      ? 'Enter an HTTP(S) URL without credentials, query or fragment. HTTPS pages require an HTTPS backend.'
      : '请输入不含账号密码、查询参数或片段的 HTTP(S) 地址；HTTPS 页面需要 HTTPS 后端。')
    newExplorerField.value?.reportValidity()
    return
  }
  newExplorerInput.value = ''
}

type TabType = AppTab

             
if (typeof window !== 'undefined') migrateLegacyHashRoute(window)
const initialRoutePath = typeof window !== 'undefined' ? currentRoutePath() : '/'
const activeTab = ref<TabType>(resolveInitialTab(initialRoutePath))
const bridgeRoute = ref(readBridgeAssetRoute(initialRoutePath))
const depositStatusQuery = ref<DepositStatusQuery | null>(isBridgeDepositStatusRoute(initialRoutePath) ? parseDepositStatusQuery(initialRoutePath) : null)
const campaignRouteId = ref(parseCampaignRoute(initialRoutePath).campaignId)
const detailRoute = ref(parseDetailRoute(initialRoutePath))
const routeTrail = ref<string[]>([])
const detailBackHash = computed(() => resolveDetailBackHash(routeTrail.value, ''))
const PRELOAD_RELOAD_KEY = 'dex_explorer_preload_reload_at'
const PRELOAD_RELOAD_WINDOW_MS = 15_000
const detailResourceFailed = ref(false)
let reloadingForPreload = false
function onDetailResourceFailure(event?: Event) {
  if (reloadingForPreload) { event?.preventDefault?.(); return }
  let canReload = false
  try {
    const now = Date.now()
    const last = Number(sessionStorage.getItem(PRELOAD_RELOAD_KEY) || 0)
    if (!Number.isFinite(last) || last <= 0 || now < last || now - last >= PRELOAD_RELOAD_WINDOW_MS) {
      sessionStorage.setItem(PRELOAD_RELOAD_KEY, String(now))
      canReload = true
    }
  } catch { canReload = false }
  if (canReload) {
    reloadingForPreload = true
    event?.preventDefault?.()
    window.location.reload()
    return
  }
  detailResourceFailed.value = true
}
function reloadDetail() { window.location.reload() }
const tradingSubTab = ref<'spot' | 'futures'>('futures')
const protocolSection = ref<ProtocolSection>(parseProtocolSectionHash(initialRoutePath))
const activeDocTitle = ref('')

const { t, locale } = useI18n()

async function toggleLanguage() {
  const newLocale = locale.value === 'en' ? 'zh' : 'en'
  try { await ensureLocaleLoaded(newLocale) } catch { return }
  locale.value = newLocale
  localStorage.setItem('dex_explorer_lang', newLocale)
}

                                                
const ICONS: Record<TabType, string> = {
  assets:        '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 9h18m-5 5h2"/>',
  trading:       '<path d="m3 11 18-5v12L3 14v-3z"/><path d="M11.6 16.8 a3 3 0 1 1 -3.2 -4.8"/>',
  campaigns:     '<path d="M6 9H4.5a2.5 2.5 0 0 1 0-5H6"/><path d="M18 9h1.5a2.5 2.5 0 0 0 0-5H18"/><path d="M4 22h16"/><path d="M10 14.66V17c0 .55-.47.98-.97 1.21C7.85 18.75 7 20.24 7 22"/><path d="M14 14.66V17c0 .55.47.98.97 1.21C16.15 18.75 17 20.24 17 22"/><path d="M18 2H6v7a6 6 0 0 0 12 0V2Z"/>',
  bridge:        '<path d="M6 3v7a6 6 0 0 0 6 6 6 6 0 0 0 6-6V3"/><line x1="4" y1="21" x2="20" y2="21"/>',
  tokens:        '<circle cx="12" cy="12" r="10"/><path d="M16 8h-6a2 2 0 1 0 0 4h4a2 2 0 1 1 0 4H8"/><path d="M12 18V6"/>',
  referral:      '<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>',
  activity:      '<path d="M4 4h16c1.1 0 2 .9 2 2v12c0 1.1-.9 2-2 2H4c-1.1 0-2-.9-2-2V6c0-1.1.9-2 2-2z"/><polyline points="22,6 12,13 2,6"/>',
  overview:      '<path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><polyline points="9 22 9 12 15 12 15 22"/>',
  miner_status: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>',
  search:        '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
  recent_txs:    '<path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/><line x1="16" x2="8" y1="13" y2="13"/><line x1="16" x2="8" y1="17" y2="17"/>',
  withdrawals:   '<path d="M3 21h18"/><path d="M3 10h18"/><path d="m5 6 7-3 7 3"/><path d="M4 10v11"/><path d="M20 10v11"/>',
  recharges:     '<path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>',
  witness_miner: '<path d="M12 2L2 7l10 5 10-5-10-5z"/><path d="M2 17l10 5 10-5"/><path d="M2 12l10 5 10-5"/>',
  dkg:           '<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  docs_center:    '<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20"/><path d="M4 4.5A2.5 2.5 0 0 1 6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5z"/><path d="M8 7h8"/><path d="M8 11h8"/>',
  protocol:       '<path d="M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.072-2.143-.224-4.054 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.153.433-2.294 1-3a2.5 2.5 0 0 0 2.5 2.5z"/>',
}

const navigationGroups: { id: string; tabs: TabType[] }[] = [
  { id: 'explorer', tabs: ['overview', 'search', 'recent_txs', 'miner_status'] },
  { id: 'trade',    tabs: ['trading', 'campaigns', 'bridge', 'tokens', 'assets', 'referral', 'activity'] },
  { id: 'protocol', tabs: ['protocol', 'withdrawals', 'recharges', 'witness_miner', 'dkg'] },
]

const moreLinkSections = computed<{ labelKey: string; items: { key: string; labelKey: string; icon: string; href?: string; tab?: AppTab }[] }[]>(() => [
  {
    labelKey: 'navMore.resources',
    items: [
      { key: 'docs_center', labelKey: 'nav.docs_center', tab: 'docs_center', icon: ICONS.docs_center },
      { key: 'blog', labelKey: 'navMore.blog', href: 'https://blog.frostbit.io/', icon: '<path d="M4 22h16a2 2 0 0 0 2-2V4a2 2 0 0 0-2-2H8a2 2 0 0 0-2 2v16a2 2 0 0 1-2 2Zm0 0a2 2 0 0 1-2-2v-9c0-1.1.9-2 2-2h2"/><path d="M18 14h-8"/><path d="M15 18h-5"/><path d="M10 6h8v4h-8V6Z"/>' },
      { key: 'whitepaper', labelKey: 'navMore.whitepaper', href: locale.value === 'en' ? 'https://github.com/commonstate-labs/frostbit/blob/main/whitepaper.pdf' : 'https://github.com/commonstate-labs/frostbit/blob/main/%E7%99%BD%E7%9A%AE%E4%B9%A6.pdf', icon: '<path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/><line x1="16" x2="8" y1="13" y2="13"/><line x1="16" x2="8" y1="17" y2="17"/>' },
      { key: 'whitepaper-video', labelKey: 'navMore.whitepaperVideo', href: locale.value === 'en' ? 'https://www.youtube.com/watch?v=mDWFXoIRVmU' : 'https://www.youtube.com/watch?v=N6YDcq_SE0Y', icon: '<circle cx="12" cy="12" r="10"/><polygon points="10 8 16 12 10 16 10 8"/>' },
      { key: 'github', labelKey: 'navMore.github', href: 'https://github.com/commonstate-labs/frostbit', icon: '<path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.08-1.25-.27-2.48-1-3.5.28-1.15.28-2.35 0-3.5 0 0-1 0-3 1.5-2.64-.5-5.36-.5-8 0C6 2 5 2 5 2c-.3 1.15-.3 2.35 0 3.5A5.403 5.403 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.39.49-.68 1.05-.85 1.65-.17.6-.22 1.23-.15 1.85v4"/><path d="M9 18c-4.51 2-5-2-7-2"/>' },
    ],
  },
  {
    labelKey: 'navMore.community',
    items: [
      { key: 'tg-en', labelKey: 'navMore.telegramEn', href: 'https://t.me/frostbit_io', icon: '<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>' },
      { key: 'tg-cn', labelKey: 'navMore.telegramCn', href: 'https://t.me/frostbit_cn', icon: '<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>' },
      { key: 'tg-ann', labelKey: 'navMore.telegramAnn', href: 'https://t.me/frostbit_ann', icon: '<path d="m3 11 18-5v12L3 14v-3z"/><path d="M11.6 16.8a3 3 0 1 1-5.8-1.6"/>' },
    ],
  },
])

const AUTO_NODE = 'auto'
const nodes = ref<string[]>([])
const explorerContextLoading = ref(true)
const statusText = ref('Loading data sources…')
let explorerContextEpoch = 0
let appDisposed = false
const selectedProtocolNode = ref(AUTO_NODE)
useMessageHistory(selectedProtocolNode)
const pendingSearchTx = ref('')
const pendingSearchAddress = ref('')

const detailNode = computed(() => {
  const requested = detailRoute.value?.node
  if (requested) {
    if (requested === AUTO_NODE) return (selectedProtocolNode.value || nodes.value.length > 0) ? AUTO_NODE : ''
    return nodes.value.includes(requested) ? requested : ''
  }
  return selectedProtocolNode.value || (nodes.value.length > 0 ? AUTO_NODE : '')
})
watch(detailNode, setDetailNodeContext, { immediate: true })

function handleSelectTx(txId: string) {
  openTxModal(txId, detailNode.value)
}
const moreActive = computed(() => !detailRoute.value && moreLinkSections.value.some(s => s.items.some(i => i.tab === activeTab.value)))

function selectTab(tab: TabType) {
  morePopoverOpen.value = false
  mobileDrawerOpen.value = false
  closeTxModal()
  detailRoute.value = null
  bridgeRoute.value = undefined
  depositStatusQuery.value = null
  if (tab !== 'campaigns') campaignRouteId.value = ''
  if (tab === 'protocol') protocolSection.value = 'buyback'
  activeTab.value = tab
  routeTrail.value = ['/' + tab]
  navigateTo('/' + tab, { notify: false })
  lastHandledRoute = currentRoutePath()
}
function setProtocolSection(next: ProtocolSection) {
  const nextPath = `/protocol/${next}`
  if (next === protocolSection.value && currentRoutePath() === nextPath) return
  protocolSection.value = next
  if (detailRoute.value || activeTab.value !== 'protocol') return
  navigateTo(nextPath, { replace: true, notify: false })
  lastHandledRoute = nextPath
  routeTrail.value = recordRouteTrail(routeTrail.value, nextPath)
}
function handleNavigateTab(tab: string) {
  if (VALID_TABS.has(tab as TabType)) selectTab(tab as TabType)
}
function handleCapsuleNavigate(target: string) {
  if (target) navigateTo(target)
}
async function loadDefaults(reset = false) {
  const epoch = ++explorerContextEpoch
  explorerContextLoading.value = true
  nodes.value = []
  setLocal20ObservationNodes([], false)
  if (reset) selectedProtocolNode.value = ''
  statusText.value = locale.value === 'en' ? 'Loading data sources…' : '正在加载数据源…'
  try {
    const data: NodesResponse = await fetchNodes()
    if (appDisposed || epoch !== explorerContextEpoch) return
    nodes.value = [...new Set((Array.isArray(data.nodes) ? data.nodes : []).map(n => String(n).trim()).filter(Boolean))]
    setLocal20ObservationNodes(nodes.value, !explorerStore.current || explorerStore.current === window.location.origin)
    selectedProtocolNode.value = nodes.value.includes(detailRoute.value?.node || '')
      ? detailRoute.value!.node
      : (nodes.value.length > 0 ? AUTO_NODE : '')
    statusText.value = locale.value === 'en' ? 'Data sources loaded' : '数据源已加载'
  } catch (error) {
    if (appDisposed || epoch !== explorerContextEpoch) return
    selectedProtocolNode.value = ''
    statusText.value = `${locale.value === 'en' ? 'Data sources unavailable' : '数据源暂不可用'}: ${error instanceof Error ? error.message : String(error)}`
  } finally {
    if (!appDisposed && epoch === explorerContextEpoch) explorerContextLoading.value = false
  }
}
watch(() => explorerStore.current, () => {
  mobileDrawerOpen.value = false
  closeTxModal()
  routeTrail.value = currentRoutePath() ? [currentRoutePath()] : []
  void loadDefaults(true)
})
watch(activeTab, tab => {
  if (!detailRoute.value && parseTabHash(currentRoutePath()) !== tab) {
    navigateTo('/' + tab, { replace: true, notify: false })
    lastHandledRoute = currentRoutePath()
  }
})
watch(() => [activeTab.value, tradingSubTab.value, protocolSection.value, detailRoute.value, depositStatusQuery.value, activeDocTitle.value, locale.value] as const, ([tab, subTab, pSec, route, depStatus, docTitle, lang]) => {
  if (typeof document === 'undefined') return
  document.title = formatPageTitle({ tab, tradingSubTab: subTab, protocolSection: pSec, detailRoute: route, depositStatus: Boolean(depStatus), docTitle, locale: lang, t })
  document.documentElement.lang = resolveHtmlLang(lang)
}, { immediate: true })
let lastHandledRoute = ''
function onRouteUpdate() {
  const migrated = migrateLegacyHashRoute(window)
  const route = migrated || currentRoutePath()
  if (route !== lastHandledRoute) {
    lastHandledRoute = route
    mobileDrawerOpen.value = false
    closeTxModal()
  }
  if (route && route !== '/') routeTrail.value = recordRouteTrail(routeTrail.value, route)
  const bRoute = readBridgeAssetRoute(route)
  if (bRoute && (bRoute.mode !== bridgeRoute.value?.mode || bRoute.assetId !== bridgeRoute.value.assetId)) window.scrollTo(0, 0)
  bridgeRoute.value = bRoute
  depositStatusQuery.value = isBridgeDepositStatusRoute(route) ? parseDepositStatusQuery(route) : null
  campaignRouteId.value = parseCampaignRoute(route).campaignId
  detailRoute.value = parseDetailRoute(route)
  if (detailRoute.value) return
  const h = parseTabHash(route)
  if (h) {
    if (h === 'protocol') protocolSection.value = parseProtocolSectionHash(route)
    if (h !== activeTab.value) activeTab.value = h
  } else if (route === '/' || route === '/index.html') {
    activeTab.value = DEFAULT_TAB
    tradingSubTab.value = 'futures'
    const nextPath = '/' + DEFAULT_TAB
    navigateTo(nextPath, { replace: true, notify: false })
    lastHandledRoute = nextPath
    routeTrail.value = recordRouteTrail(routeTrail.value, nextPath)
  }
}

const explorerPopoverOpen = ref(false)
const morePopoverOpen = ref(false)
const mobileDrawerOpen = ref(false)
const explorerHostLabel = computed(() => {
  const v = explorerStore.current
  if (!v) return ''
  try { return new URL(v.startsWith('http') ? v : 'https://' + v).host } catch { return v }
})
function toggleExplorerPopover() {
  morePopoverOpen.value = false
  explorerPopoverOpen.value = !explorerPopoverOpen.value
}
function toggleMorePopover() {
  explorerPopoverOpen.value = false
  morePopoverOpen.value = !morePopoverOpen.value
}
function closeHeaderPopovers(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  if (!target?.closest?.('.explorer-pop-wrap')) explorerPopoverOpen.value = false
  if (!target?.closest?.('.more-pop-wrap')) morePopoverOpen.value = false
}
function onHeaderKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    explorerPopoverOpen.value = false
    morePopoverOpen.value = false
  }
}
watch(
  () => [wallet.address, selectedProtocolNode.value, activeTab.value, explorerStore.current] as const,
  ([addr, node, tab]) => setBridgeCapsuleContext({ address: addr, node, activeTab: tab }),
  { immediate: true },
)
let stopRouteWatch: (() => void) | undefined
onMounted(() => {
  stopRouteWatch = onRouteChange(onRouteUpdate)
  window.addEventListener('vite:preloadError', onDetailResourceFailure)
  document.addEventListener('click', closeHeaderPopovers)
  document.addEventListener('keydown', onHeaderKeydown)
  document.addEventListener('click', handleTxLinkClick, true)
  document.addEventListener('click', handleSpaLinkClick)
  if (!detailRoute.value && !parseTabHash(currentRoutePath())) navigateTo('/' + activeTab.value, { replace: true, notify: false })
  onRouteUpdate()
  if (!detailRoute.value && activeTab.value === 'overview') preconnect()
  void loadDefaults(Boolean(explorerStore.current && explorerStore.current !== window.location.origin))
})
onUnmounted(() => {
  appDisposed = true
  explorerContextEpoch++
  stopBridgeTaskPolling()
  closeTxModal()
  stopRouteWatch?.()
  window.removeEventListener('vite:preloadError', onDetailResourceFailure)
  document.removeEventListener('click', closeHeaderPopovers)
  document.removeEventListener('keydown', onHeaderKeydown)
  document.removeEventListener('click', handleTxLinkClick, true)
  document.removeEventListener('click', handleSpaLinkClick)
})
</script>

<template>
  <div class="pro-container" :class="{ 'trading-shell': activeTab === 'trading' && !detailRoute }">
    <header class="main-hero">
      <div class="hero-bg-blur"></div>
      <div class="hero-content">
        <div class="brand-block">
          <span class="snowflake-glyph">❄</span>
          <div class="brand-meta">
            <h1 class="p-title">{{ t('hero.title') }} <span class="v-pill">{{ t('hero.pro') }}</span></h1>
            <p class="p-tagline">{{ t('hero.tagline') }}</p>
          </div>
        </div>
        <nav class="p-nav-bar">
          <div class="nav-inner">
            <template v-for="(group, gi) in navigationGroups" :key="group.id">
              <div v-if="gi > 0" class="nav-divider" aria-hidden="true"></div>
              <div class="nav-group">
                <span class="nav-group-label">{{ t('navGroup.' + group.id) }}</span>
                <div class="nav-group-items">
                  <button
                    v-for="id in group.tabs"
                    :key="id"
                    :class="['nav-btn', { active: !detailRoute && activeTab === id }]"
                    :title="id === 'miner_status' ? (locale === 'en' ? 'Miners & validator status' : '矿工列表与状态查询') : undefined"
                    :aria-label="id === 'miner_status' ? (locale === 'en' ? 'Miners & validator status' : '矿工列表与状态查询') : undefined"
                    @click="selectTab(id)"
                  >
                    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" v-html="ICONS[id]"></svg>
                    <span>{{ t('nav.' + id) }}</span>
                  </button>
                </div>
              </div>
            </template>
          </div>
          <div class="nav-divider nav-more-divider" aria-hidden="true"></div>
          <div class="more-pop-wrap">
            <button
              type="button"
              :class="['nav-btn', 'nav-more-btn', { open: morePopoverOpen, active: moreActive }]"
              :aria-expanded="morePopoverOpen"
              aria-haspopup="menu"
              @click="toggleMorePopover"
            >
              <span>{{ t('nav.more') }}</span>
              <svg class="more-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>
            </button>
            <div v-if="morePopoverOpen" class="more-pop" role="menu">
              <div v-for="(section, si) in moreLinkSections" :key="section.labelKey" :class="['more-section', { 'more-section-sep': si > 0 }]">
                <div class="pop-label more-section-label">{{ t(section.labelKey) }}</div>
                <template v-for="item in section.items" :key="item.key">
                  <a
                    v-if="item.tab"
                    :class="['more-item', { active: !detailRoute && activeTab === item.tab }]"
                    :aria-current="!detailRoute && activeTab === item.tab ? 'page' : undefined"
                    :href="'/' + item.tab"
                    role="menuitem"
                    @click="morePopoverOpen = false"
                  >
                    <svg class="more-item-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="item.icon"></svg>
                    <span class="more-item-text">{{ t(item.labelKey) }}</span>
                  </a>
                  <a
                    v-else
                    class="more-item"
                    :href="item.href"
                    target="_blank"
                    rel="noopener noreferrer"
                    role="menuitem"
                    @click="morePopoverOpen = false"
                  >
                    <svg class="more-item-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="item.icon"></svg>
                    <span class="more-item-text">{{ t(item.labelKey) }}</span>
                    <svg class="more-item-ext" width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 17 17 7"/><path d="M7 7h10v10"/></svg>
                  </a>
                </template>
              </div>
            </div>
          </div>
        </nav>
        <div class="hero-actions">
           <button class="lang-toggle" @click="toggleLanguage">
             <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m5 8 6 6"/><path d="m4 14 6-6 2-3"/><path d="M2 5h12"/><path d="M7 2h1"/><path d="m22 22-5-10-5 10"/><path d="M14 18h6"/></svg>
             <span>{{ locale === 'en' ? '中文' : 'EN' }}</span>
           </button>
           <div class="explorer-pop-wrap">
             <button class="lang-toggle" :title="t('explorerSelector.tooltip')" @click="toggleExplorerPopover">
               <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 0 1-9 9m9-9a9 9 0 0 0-9-9m9 9H3m9-9a9 9 0 0 1-9 9m9-9c1.657 0 3 4.03 3 9s-1.343 9-3 9m0-18c-1.657 0-3 4.03-3 9s1.343 9 3 9"/></svg>
               <span class="mono">{{ explorerHostLabel || t('explorerSelector.sameOriginShort') }}</span>
               <svg xmlns="http://www.w3.org/2000/svg" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 12 15 18 9"/></svg>
             </button>
             <div v-if="explorerPopoverOpen" class="explorer-pop">
               <div class="pop-label">{{ t('explorerSelector.tooltip') }}</div>
               <select v-model="explorerStore.current" class="pop-select">
                 <option value="">{{ t('explorerSelector.sameOrigin') }}</option>
                 <option v-for="url in explorerStore.custom" :key="url" :value="url">{{ url }}</option>
               </select>
               <div class="pop-row">
                 <input
                   ref="newExplorerField"
                   v-model="newExplorerInput"
                   class="pop-input"
                   :placeholder="t('explorerSelector.addPlaceholder')"
                   @input="newExplorerField?.setCustomValidity('')"
                   @keyup.enter="handleAddExplorer"
                 />
                 <button class="pop-btn" @click="handleAddExplorer">+</button>
                 <button
                   v-if="explorerStore.current && explorerStore.custom.includes(explorerStore.current)"
                   class="pop-btn danger"
                   :title="t('explorerSelector.remove')"
                   @click="removeExplorer(explorerStore.current)"
                 >×</button>
               </div>
             </div>
           </div>
           <Local20WalletConnector @assets="selectTab('assets')" />
           <button
             type="button"
             class="m-menu-btn"
             :aria-label="t('mobileNav.menu')"
             :aria-expanded="mobileDrawerOpen"
             aria-controls="m-nav-drawer"
             @click="mobileDrawerOpen = !mobileDrawerOpen"
           >
             <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
               <line x1="4" y1="6" x2="20" y2="6" />
               <line x1="4" y1="12" x2="20" y2="12" />
               <line x1="4" y1="18" x2="20" y2="18" />
             </svg>
           </button>
        </div>
      </div>
    </header>

    <div class="view-transition">
      <div v-if="detailResourceFailed" class="detail-resource-error" role="alert">
        <span>{{ locale === 'en' ? 'Page resources could not be loaded after an update or network interruption. Reload this page to recover.' : '页面资源加载失败，可能是版本更新或网络问题。请重新加载当前页面。' }}</span>
        <button type="button" @click="reloadDetail">{{ locale === 'en' ? 'Reload page' : '重新加载' }}</button>
      </div>
      <DetailPage v-if="detailRoute" :key="`${explorerContextEpoch}:${detailRoute.kind}:${detailRoute.id}:${detailNode}`" :route="detailRoute" :node="detailNode" :nodes="nodes" :back-hash="detailBackHash" />
      <main v-else-if="activeTab === 'overview'" class="network-page animate-fade-in">
        <NetworkStatusPanel :nodes="nodes" :loading="explorerContextLoading" />
      </main>

      <main v-else-if="activeTab === 'miner_status'" class="miner-status-page animate-fade-in">
        <MinerStatusPanel :nodes="nodes" />
      </main>

      <main v-else-if="activeTab === 'search'" class="p-layout search-mode animate-fade-in">
        <SearchPanel :nodes="nodes" :default-node="selectedProtocolNode" :predefined-tx="pendingSearchTx" :predefined-address="pendingSearchAddress" @select-tx="handleSelectTx" />
      </main>


      <main v-else-if="activeTab === 'trading'" class="p-layout trade-mode animate-fade-in">
        <TradingPanel v-if="tradingSubTab === 'spot'" :nodes="nodes" :default-node="selectedProtocolNode" @switch-sub-tab="v => tradingSubTab = v" @select-tx="handleSelectTx" />
        <FuturesPanel v-else :nodes="nodes" :default-node="selectedProtocolNode" @switch-sub-tab="v => tradingSubTab = v" @select-tx="handleSelectTx" />
      </main>

      <main v-else-if="activeTab === 'campaigns'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <CampaignsPanel :node="selectedProtocolNode" :initial-campaign-id="campaignRouteId" @navigate-tab="handleNavigateTab" />
        </div>
      </main>

      <main v-else-if="activeTab === 'withdrawals'" class="p-layout protocol-mode monitor-mode withdrawals-mode animate-fade-in">
        <div class="protocol-wrap">
          <WithdrawQueue :node="selectedProtocolNode" @select-tx="handleSelectTx" />
        </div>
      </main>

      <main v-else-if="activeTab === 'recharges'" class="p-layout protocol-mode monitor-mode animate-fade-in">
        <div class="protocol-wrap">
          <WitnessList :node="selectedProtocolNode" />
          <WitnessFlow :node="selectedProtocolNode" />
        </div>
      </main>

      <main v-else-if="activeTab === 'dkg'" class="p-layout protocol-mode vaults-mode animate-fade-in">
        <div class="protocol-wrap">
          <DkgTimeline :node="selectedProtocolNode" />
        </div>
      </main>

      <main v-else-if="activeTab === 'witness_miner'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <WitnessMinerPanel :node="selectedProtocolNode" />
        </div>
      </main>

      <main v-else-if="activeTab === 'protocol'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <BuybackOraclePanel :node="selectedProtocolNode" :section="protocolSection" @update:section="setProtocolSection" />
        </div>
      </main>

      <main v-else-if="activeTab === 'docs_center'" class="p-layout protocol-mode docs-mode animate-fade-in">
        <div class="protocol-wrap">
          <DocsCenterPanel @doc-title="activeDocTitle = $event" />
        </div>
      </main>

      <main v-else-if="activeTab === 'bridge'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <DepositStatusPage v-if="depositStatusQuery" :query="depositStatusQuery" :node="selectedProtocolNode" />
          <BridgePanel v-else :node="selectedProtocolNode"
            :initial-recharge-asset="bridgeRoute?.mode === 'recharge' ? bridgeRoute.assetId : undefined"
            :initial-withdraw-asset="bridgeRoute?.mode === 'withdraw' ? bridgeRoute.assetId : undefined" @select-tx="handleSelectTx" />
        </div>
      </main>

      <main v-else-if="activeTab === 'recent_txs'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <RecentTxsPanel :nodes="nodes" :default-node="selectedProtocolNode" @select-tx="handleSelectTx" />
        </div>
      </main>

      <main v-else-if="activeTab === 'tokens'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <TokenPanel :node="selectedProtocolNode" />
        </div>
      </main>

      <main v-else-if="activeTab === 'assets'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <MyAssetsPanel :node="selectedProtocolNode" @open-futures="tradingSubTab = 'futures'; selectTab('trading')" />
        </div>
      </main>

      <main v-else-if="activeTab === 'referral'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <ReferralPanel :node="selectedProtocolNode" />
        </div>
      </main>

      <main v-else-if="activeTab === 'activity'" class="p-layout protocol-mode animate-fade-in">
        <div class="protocol-wrap">
          <UserActivityPanel :node="selectedProtocolNode" />
        </div>
      </main>
    </div>

    <footer class="p-status-bar">
      <div class="s-left">
        <span>{{ activeTab === 'overview' ? (locale === 'en' ? 'Public network observations' : '公开网络观测') : activeTab === 'miner_status' ? (locale === 'en' ? 'Read-only miner status' : '只读矿工状态') : statusText }}</span>
      </div>
      <div class="s-right">
        <a class="status-docs-link" :href="locale === 'en' ? '/docs/' : '/zh/docs/'">{{ t('nav.docs_center') }}</a>
        <span class="mono text-gray-500">/{{ detailRoute?.kind || activeTab }}</span>
      </div>
    </footer>

    <BridgeProgressCapsule @navigate="handleCapsuleNavigate" />

    <MobileNavShell
      v-model:open="mobileDrawerOpen"
      :active-tab="activeTab"
      :has-detail-route="!!detailRoute"
      :navigation-groups="navigationGroups"
      :icons="ICONS"
      :more-link-sections="moreLinkSections"
      @select-tab="selectTab"
      @toggle-language="toggleLanguage"
    />

    <GlobalTxModal
      v-if="txModal.open"
      :key="`${explorerContextEpoch}:tx-modal`"
      :tx-id="txModal.txId"
      :requested-node="txModal.node"
      :default-node="detailNode"
      :nodes="nodes"
      :loading-nodes="explorerContextLoading"
    />

  </div>
</template>

<style scoped>
.network-page,.miner-status-page{width:100%;min-width:0;box-sizing:border-box}.miner-status-page{max-width:1440px;margin:0 auto;padding:30px 32px}@media(max-width:768px){.miner-status-page{padding:10px 10px 14px}}


.pro-container {
  min-height: 100vh; background: #020617; font-family: var(--font-main); color: #fff;
  display: flex; flex-direction: column;
}
.detail-resource-error { margin: 16px 24px 0; padding: 16px; border: 1px solid #92400e; border-radius: 10px; background: #291d14; color: #fde68a; display: flex; gap: 16px; align-items: center; justify-content: space-between; flex-wrap: wrap; }
.detail-resource-error button { border: 1px solid #a16207; border-radius: 8px; background: #422006; color: #fef3c7; padding: 8px 16px; cursor: pointer; white-space: nowrap; }

                                                                             
.main-hero { position: relative; z-index: 20; padding: 8px 32px 4px; }
.hero-bg-blur {
  position: absolute; top: 0; right: 0; bottom: 0; left: 0; overflow: hidden;
  pointer-events: none; z-index: 1;
}
.hero-bg-blur::before {
  content: ''; position: absolute; top: -50%; right: -20%; width: 600px; height: 600px;
  background: radial-gradient(circle, rgba(99, 102, 241, 0.1) 0%, transparent 70%);
  filter: blur(80px);
}

.hero-content { display: flex; justify-content: flex-start; align-items: center; gap: 10px 14px; position: relative; z-index: 2; flex-wrap: nowrap; }
.brand-block { display: flex; align-items: center; gap: 12px; min-width: 0; flex-shrink: 0; }
.hero-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; justify-content: flex-end; flex-shrink: 0; margin-left: auto; }
.snowflake-glyph {
  font-size: 52px; line-height: 1; flex-shrink: 0;
  background: linear-gradient(135deg, #58a6ff, #a5d6ff);
  -webkit-background-clip: text;
  background-clip: text;
  -webkit-text-fill-color: transparent;
  color: transparent;
  filter: drop-shadow(0 4px 12px rgba(88, 166, 255, 0.4));
}

.p-title { margin: 0; font-size: 1.1rem; font-weight: 800; letter-spacing: -0.03em; display: flex; align-items: center; gap: 10px; line-height: 1.1; }
.v-pill { background: rgba(255, 255, 255, 0.08); padding: 2px 8px; border-radius: 5px; font-size: 0.62rem; vertical-align: middle; border: 1px solid rgba(255,255,255,0.1); }
.p-tagline { margin: 2px 0 0; font-size: 0.72rem; color: #475569; font-weight: 500; }


.lang-toggle {
  display: flex; align-items: center; gap: 8px;
  background: rgba(15, 23, 42, 0.6); padding: 7px 14px; border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.08); color: #94a3b8;
  font-size: 0.8rem; font-weight: 700; cursor: pointer; transition: all 0.2s;
}
.lang-toggle svg { color: #6366f1; flex-shrink: 0; }
.lang-toggle:hover { border-color: rgba(99, 102, 241, 0.3); color: #fff; }

.explorer-pop-wrap { position: relative; }
.explorer-pop {
  position: absolute; top: calc(100% + 8px); right: 0; z-index: 200;
  min-width: 300px; max-width: calc(100vw - 24px); background: #0b1220;
  border: 1px solid rgba(255,255,255,0.08); border-radius: 12px;
  box-shadow: 0 12px 32px rgba(0,0,0,0.5);
  padding: 12px; display: flex; flex-direction: column; gap: 8px;
}
.pop-label { color: #64748b; font-size: 0.7rem; font-weight: 600; }
.pop-select {
  background: rgba(0,0,0,0.25); border: 1px solid rgba(255,255,255,0.06);
  color: #fff; border-radius: 8px; padding: 6px 8px;
  font-family: var(--font-mono); font-size: 0.78rem; outline: none; width: 100%;
}
.pop-row { display: flex; gap: 6px; }
.pop-input {
  flex: 1; background: rgba(0,0,0,0.25); border: 1px solid rgba(255,255,255,0.06);
  color: #cbd5e1; border-radius: 6px; padding: 6px 8px;
  font-family: var(--font-mono); font-size: 0.72rem; outline: none;
}
.pop-input:focus { border-color: rgba(99,102,241,0.45); }
.pop-input::placeholder { color: #475569; }
.pop-btn {
  background: rgba(99,102,241,0.15); color: #a5b4fc;
  border: 1px solid rgba(99,102,241,0.3); border-radius: 6px;
  padding: 4px 10px; font-size: 0.9rem; font-weight: 700; cursor: pointer; line-height: 1;
}
.pop-btn:hover { background: rgba(99,102,241,0.25); color: #fff; }
.pop-btn.danger {
  background: rgba(239,68,68,0.08); color: #f87171; border-color: rgba(239,68,68,0.3);
}
.pop-btn.danger:hover { background: rgba(239,68,68,0.18); color: #fff; }

.p-nav-bar { display: flex; align-items: flex-end; gap: 4px; flex: 0 1 auto; min-width: 0; max-width: 100%; }
.nav-inner { display: flex; gap: 6px; align-items: stretch; flex-wrap: nowrap; min-width: 0; overflow-x: auto; overflow-y: hidden; padding-bottom: 4px; scrollbar-width: thin; scrollbar-color: #334155 transparent; }
.nav-inner::-webkit-scrollbar { height: 4px; }
.nav-inner::-webkit-scrollbar-track { background: transparent; }
.nav-inner::-webkit-scrollbar-thumb { background: #334155; border-radius: 999px; }
.nav-group { display: flex; flex-direction: column; padding: 0; flex: 0 0 auto; min-width: max-content; }
.nav-group-label {
  font-size: 0.56rem; font-weight: 800; letter-spacing: 0.14em; text-transform: uppercase;
  color: #475569; padding: 0 4px 2px; user-select: none;
}
.nav-group-items { display: flex; gap: 2px; }
.nav-divider {
  width: 1px; background: rgba(255,255,255,0.08); margin: 6px 2px 4px; flex-shrink: 0;
}
.nav-more-divider { align-self: stretch; margin: 18px 2px 6px; }
.nav-btn {
  background: none; border: none; padding: 5px 6px; color: #64748b; font-size: 0.78rem; font-weight: 700;
  display: flex; align-items: center; justify-content: center; gap: 4px; cursor: pointer; transition: all 0.18s; position: relative;
  flex: 0 0 auto; min-width: max-content; white-space: nowrap; border-radius: 7px;
}
.nav-btn svg { flex-shrink: 0; }
.nav-btn:hover { color: #818cf8; background: rgba(129, 140, 248, 0.08); }
.nav-btn.active { color: #fff; }
.nav-btn.active::after { content: ''; position: absolute; bottom: -3px; left: 20%; right: 20%; height: 2px; background: #6366f1; box-shadow: 0 0 10px #6366f1; border-radius: 2px; }

.more-pop-wrap { position: relative; flex-shrink: 0; padding-bottom: 4px; }
.nav-more-btn.open { color: #fff; background: rgba(99, 102, 241, 0.14); }
.more-chevron { transition: transform 0.16s ease; }
.nav-more-btn.open .more-chevron { transform: rotate(180deg); }
.more-pop {
  position: absolute; top: calc(100% + 6px); right: 0; z-index: 200;
  min-width: 210px; max-width: calc(100vw - 24px); background: #0b1220;
  border: 1px solid rgba(255,255,255,0.08); border-radius: 12px;
  box-shadow: 0 12px 32px rgba(0,0,0,0.5);
  padding: 8px; display: flex; flex-direction: column; gap: 6px;
}
.more-section { display: flex; flex-direction: column; gap: 2px; }
.more-section-sep { padding-top: 6px; border-top: 1px solid rgba(255,255,255,0.06); }
.more-section-label { padding: 2px 8px 4px; text-transform: uppercase; letter-spacing: 0.06em; }
.more-item {
  display: flex; align-items: center; gap: 8px; padding: 7px 8px; border-radius: 8px;
  color: #cbd5e1; font-size: 0.8rem; font-weight: 600; text-decoration: none;
  transition: background 0.15s, color 0.15s;
}
.more-item:hover, .more-item:focus-visible { background: rgba(99, 102, 241, 0.14); color: #fff; outline: none; }
.more-item.active { background: rgba(99, 102, 241, 0.22); color: #fff; }
.more-item-icon { color: #818cf8; flex-shrink: 0; }
.more-item-text { flex: 1; white-space: nowrap; }
.more-item-ext { color: #475569; flex-shrink: 0; transition: color 0.15s; }
.more-item:hover .more-item-ext { color: #a5b4fc; }

.p-layout { display: grid; grid-template-columns: 320px minmax(0, 1fr); gap: 24px; padding: 4px 32px 20px; flex: 1; box-sizing: border-box; }


.view-transition { flex: 1; min-width: 0; }
.search-mode { grid-template-columns: 1fr; }
.p-layout.trade-mode { grid-template-columns: minmax(0, 1fr); gap: 0; padding: 2px 4px 6px; }
.trading-shell .main-hero { padding: 4px 10px; }
.trading-shell .hero-content { gap: 6px 14px; }
.trading-shell .snowflake-glyph { font-size: 36px; }
.protocol-mode { grid-template-columns: minmax(0, 1fr); max-width: 1200px; margin: 0 auto; width: 100%; }
.p-layout.vaults-mode { max-width: 1600px; }
.p-layout.docs-mode { max-width: none; margin: 0; padding-inline: 0; }

.protocol-wrap { display: flex; flex-direction: column; gap: 24px; min-width: 0; }
.p-layout.monitor-mode { grid-template-columns: minmax(0, 1fr); }
.p-layout.withdrawals-mode { max-width: 1440px; }
.monitor-mode .protocol-wrap { min-width: 0; gap: 10px; }

.p-status-bar { padding: 8px 32px; background: #0f172a; border-top: 1px solid rgba(255,255,255,0.05); display: flex; justify-content: space-between; font-size: 0.68rem; font-weight: 600; color: #334155; }
.s-left { display: flex; align-items: center; gap: 12px; text-transform: uppercase; letter-spacing: 0.05em; }
.s-right { display: flex; align-items: center; gap: 12px; }
.status-docs-link { color: #64748b; text-decoration: none; transition: color 0.15s; }
.status-docs-link:hover { color: #67e8f9; text-decoration: underline; }

@keyframes fadeIn { from { opacity: 0; transform: translateY(10px); } to { opacity: 1; transform: translateY(0); } }
.animate-fade-in { animation: fadeIn 0.6s cubic-bezier(0.4, 0, 0.2, 1); }

.m-menu-btn {
  display: none;
}

@media (max-width: 1200px) {
  .p-layout { grid-template-columns: minmax(0, 1fr); }
  .main-hero { padding: 8px 16px 4px; }
  .hero-content { flex-wrap: wrap; }
  .p-layout { padding: 4px 16px 16px; }
  .p-nav-bar { flex: 1 1 100%; order: 3; }
}
@media (max-width: 980px) {
  :global(body:has(.trading-shell)) { padding: 0; }
  :global(body:has(.monitor-mode)) { padding: 0; }
  .p-layout.monitor-mode { padding-inline: 10px; }
}
@media (max-width: 768px) {
  .pro-container {
    padding-bottom: calc(64px + env(safe-area-inset-bottom));
  }
  .main-hero,
  .trading-shell .main-hero {
    position: sticky;
    top: 0;
    z-index: 40;
    box-sizing: border-box;
    padding: env(safe-area-inset-top) 12px 0;
    height: calc(56px + env(safe-area-inset-top));
    display: flex;
    align-items: center;
    background: rgba(2, 6, 23, 0.86);
    backdrop-filter: blur(16px);
    -webkit-backdrop-filter: blur(16px);
    border-bottom: 1px solid rgba(148, 163, 184, 0.12);
  }
  .hero-content,
  .trading-shell .hero-content {
    width: 100%;
    flex-wrap: nowrap;
    justify-content: space-between;
    gap: 8px;
  }
  .brand-block,
  .trading-shell .brand-block {
    gap: 8px;
  }
  .snowflake-glyph,
  .trading-shell .snowflake-glyph {
    font-size: 26px;
  }
  .p-title,
  .trading-shell .p-title {
    font-size: 1rem;
    gap: 6px;
  }
  .p-tagline,
  .p-nav-bar,
  .hero-actions > .lang-toggle,
  .explorer-pop-wrap {
    display: none;
  }
  .hero-actions,
  .trading-shell .hero-actions {
    flex-wrap: nowrap;
    gap: 8px;
    margin-left: auto;
  }
  .m-menu-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 38px;
    height: 38px;
    border-radius: 10px;
    border: 1px solid rgba(148, 163, 184, 0.22);
    background: rgba(15, 23, 42, 0.72);
    color: #e2e8f0;
    cursor: pointer;
    flex-shrink: 0;
  }
  .m-menu-btn[aria-expanded='true'] {
    border-color: rgba(129, 140, 248, 0.55);
    background: rgba(99, 102, 241, 0.2);
    color: #fff;
  }
  .p-layout {
    padding: 6px 8px 12px;
  }
  .p-layout.monitor-mode {
    padding-inline: 8px;
  }
  .protocol-wrap,
  .monitor-mode .protocol-wrap {
    gap: 8px;
  }
  .p-layout.docs-mode {
    padding: 0;
  }
  .p-status-bar {
    padding: 6px 10px;
    font-size: 0.64rem;
    flex-wrap: wrap;
    gap: 4px 8px;
  }
}
</style>
