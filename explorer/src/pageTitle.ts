import type { DetailKind, DetailRoute } from './detailRoutes'

export type AppTab =
  | 'overview' | 'miner_status' | 'search' | 'trading' | 'campaigns' | 'withdrawals'
  | 'recharges' | 'dkg' | 'witness_miner' | 'bridge' | 'recent_txs' | 'tokens'
  | 'referral' | 'activity' | 'docs_center' | 'assets' | 'protocol'

export type ProtocolSection = 'buyback' | 'oracle' | 'governance'

export const DEFAULT_TAB: AppTab = 'trading'

export const VALID_TABS: ReadonlySet<AppTab> = new Set<AppTab>([
  'overview', 'miner_status', 'search', 'trading', 'campaigns', 'withdrawals', 'recharges', 'dkg',
  'witness_miner', 'bridge', 'recent_txs', 'tokens', 'referral', 'activity', 'docs_center', 'assets',
  'protocol',
])

export function parseTabHash(route: string): AppTab | null {
  const tab = route.replace(/^(?:\/#|#|\/)/, '').split(/[/?#]/)[0] as AppTab
  return VALID_TABS.has(tab) ? tab : null
}

export function parseProtocolSectionHash(route: string): ProtocolSection {
  const [, sub] = route.replace(/^(?:\/#|#|\/)/, '').split(/[?#]/)[0].split('/')
  return sub === 'oracle' || sub === 'governance' || sub === 'buyback' ? sub : 'buyback'
}

export function resolveInitialTab(hash: string): AppTab {
  return parseTabHash(hash) ?? DEFAULT_TAB
}

const BRAND = 'FrostBit'

const DETAIL_LABELS: Record<'en' | 'zh', Record<DetailKind, string>> = {
  en: { tx: 'Transaction', block: 'Block', address: 'Account', recharge: 'Recharge', withdraw: 'Withdrawal', migration: 'Migration', 'withdraw-part': 'BTC payment part', holders: 'Asset details', asset: 'Asset details' },
  zh: { tx: '交易详情', block: '区块详情', address: '账户详情', recharge: '充值详情', withdraw: '提现详情', migration: '迁移详情', 'withdraw-part': 'BTC 付款子任务', holders: '资产详情', asset: '资产详情' },
}

export function resolveHtmlLang(locale: string): 'en' | 'zh-CN' {
  return locale === 'en' ? 'en' : 'zh-CN'
}

export function formatDetailShortId(kind: DetailKind, id: string): string {
  const trimmed = id.trim()
  if (!trimmed) return ''
  if (kind === 'block' && /^\d+$/.test(trimmed)) return `#${trimmed}`
  return trimmed.length > 18 ? `${trimmed.slice(0, 10)}…${trimmed.slice(-6)}` : trimmed
}

export function formatPageTitle(params: {
  tab: AppTab
  tradingSubTab: 'spot' | 'futures'
  protocolSection?: ProtocolSection
  detailRoute: DetailRoute | null
  depositStatus?: boolean
  docTitle?: string
  locale: string
  t: (key: string) => string
}): string {
  const isEn = params.locale === 'en'
  if (params.detailRoute) {
    const label = DETAIL_LABELS[isEn ? 'en' : 'zh'][params.detailRoute.kind]
    const shortId = params.detailRoute.valid ? formatDetailShortId(params.detailRoute.kind, params.detailRoute.id) : ''
    return shortId ? `${label} ${shortId} · ${BRAND}` : `${label} · ${BRAND}`
  }
  if (params.depositStatus) return `${isEn ? 'Deposit Status' : '充值状态'} · ${BRAND}`
  if (params.tab === 'trading') {
    const sub = params.tradingSubTab === 'futures' ? (isEn ? 'Perpetual' : '永续合约') : (isEn ? 'Spot' : '现货')
    return `${sub} · ${BRAND}`
  }
  if (params.tab === 'protocol' && params.protocolSection) {
    const labels: Record<ProtocolSection, [string, string]> = {
      buyback: ['FB 回购销毁', 'FB Buyback & Burn'],
      oracle: ['价格源 & 市场', 'Price Feeds & Markets'],
      governance: ['链上治理', 'Governance'],
    }
    return `${labels[params.protocolSection][isEn ? 1 : 0]} · ${BRAND}`
  }
  const navLabel = params.t(`nav.${params.tab}`)
  const baseLabel = navLabel && navLabel !== `nav.${params.tab}` ? navLabel : ''
  const docTitle = params.tab === 'docs_center' ? params.docTitle?.trim() : ''
  if (docTitle && baseLabel) return `${docTitle} · ${baseLabel} · ${BRAND}`
  return baseLabel ? `${baseLabel} · ${BRAND}` : BRAND
}
