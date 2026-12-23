import { baseHttp } from './explorerStore'

export type CampaignType =
  | 'protocol_rebate'
  | 'maker_incentive'
  | 'validator_program'
  | 'airdrop_claim'
  | 'trading_competition'

export type CampaignStatus = 'permanent' | 'active' | 'upcoming' | 'ended'
export type EpochStatus = 'live' | 'settled' | 'upcoming'
export type CampaignsDataSource = 'builtin_default' | 'file' | 'degraded_stale'

export interface CampaignHighlight {
  label_zh: string
  label_en: string
  value_zh: string
  value_en: string
}

export interface CampaignMarketConfig {
  pair: string
  base_token?: string
  quote_token?: string
  market_type: 'SPOT' | 'PERP'
  max_spread?: string
  decay_exponent?: number
  min_order_notional?: string
  cap_leverage?: string
}

export interface CampaignEpochSummary {
  epoch_id: string
  status: EpochStatus
  start_time?: string
  end_time?: string
  updated_at?: string
  mode?: string
  total_pool_raw: string
  distributed_raw: string
  unallocated_raw: string
  dust_remainder_raw: string
  total_gas_rebate_raw: string
  book_pool_ratio?: string
  volume_pool_ratio?: string
  snapshot_count: number
  participant_count: number
  markets?: CampaignMarketConfig[]
}

export interface CampaignSummary {
  id: string
  type: CampaignType
  status: CampaignStatus
  title_zh: string
  title_en: string
  summary_zh: string
  summary_en: string
  rules_zh?: string[]
  rules_en?: string[]
  cta_route?: string
  reward_token: string
  reward_decimals: number
  highlights?: CampaignHighlight[]
  current_epoch?: CampaignEpochSummary
  epoch_count: number
}

export interface CampaignsListResponse {
  data_source: CampaignsDataSource
  updated_at: string
  campaigns: CampaignSummary[]
}

export interface CampaignLeaderboardRow {
  rank: number
  owner: string
  book_score: string
  maker_volume: string
  score_share_bps: number
  book_payout_raw: string
  volume_payout_raw: string
  total_payout_raw: string
  gas_rebate_raw: string
  fee_rebates?: Record<string, string>
}

export interface CampaignEpochRef {
  epoch_id: string
  status: EpochStatus
  start_time?: string
  end_time?: string
  total_pool_raw: string
  participant_count: number
}

export interface CampaignAddressLookup {
  address: string
  found: boolean
  row?: CampaignLeaderboardRow
}

export interface CampaignLeaderboardResponse {
  data_source: CampaignsDataSource
  updated_at: string
  campaign_id: string
  epoch?: CampaignEpochSummary
  epochs: CampaignEpochRef[]
  items: CampaignLeaderboardRow[]
  total: number
  has_more: boolean
  next_cursor?: string
  lookup?: CampaignAddressLookup
}

export interface CampaignAddressEntry {
  campaign_id: string
  campaign_type: CampaignType
  title_zh: string
  title_en: string
  reward_token: string
  reward_decimals: number
  epoch_id: string
  epoch_status: EpochStatus
  start_time?: string
  end_time?: string
  row: CampaignLeaderboardRow
}

export interface CampaignSettledTotal {
  reward_token: string
  reward_decimals: number
  total_payout_raw: string
  gas_rebate_raw: string
  epochs_count: number
}

export interface CampaignAddressResponse {
  data_source: CampaignsDataSource
  updated_at: string
  address: string
  entries: CampaignAddressEntry[]
  settled_totals: CampaignSettledTotal[]
}

export interface MakerRebateActivityItem {
  key: string
  seq?: number
  record: {
    owner?: string
    kind: string
    height: number
    tx_id?: string
    amount?: string
    token?: string
    ref?: string
    note?: string
  }
}

export interface MakerRebateActivityPage {
  address: string
  indexed_height?: number
  items: MakerRebateActivityItem[]
  total: number
  has_more: boolean
  next_cursor?: string
}

const CAMPAIGN_ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/
const DEX_ADDR_RE = /^0x[0-9a-f]{40}$/

export function parseCampaignRoute(route: string): { isCampaigns: boolean; campaignId: string } {
  const cleaned = String(route || '').replace(/^(?:\/#|#|\/)/, '').split(/[?#]/)[0]
  if (cleaned === 'campaigns') return { isCampaigns: true, campaignId: '' }
  if (!cleaned.startsWith('campaigns/')) return { isCampaigns: false, campaignId: '' }
  const id = decodeURIComponent(cleaned.slice('campaigns/'.length).split('/')[0] || '').trim()
  return { isCampaigns: true, campaignId: CAMPAIGN_ID_RE.test(id) ? id : '' }
}

export function buildCampaignHash(campaignId?: string): string {
  const id = String(campaignId || '').trim()
  return id && CAMPAIGN_ID_RE.test(id) ? `/campaigns/${id}` : '/campaigns'
}

export function normalizeCampaignAddress(raw: string): string {
  const v = String(raw || '').trim().toLowerCase()
  return DEX_ADDR_RE.test(v) ? v : ''
}

export function formatRawTokenAmount(raw: string | undefined, decimals = 8, maxFrac = 4): string {
  const s = String(raw || '0').trim()
  if (!/^(?:0|[1-9][0-9]*)$/.test(s)) return s || '0'
  const val = BigInt(s)
  if (decimals <= 0) return val.toString()
  const scale = 10n ** BigInt(decimals)
  const whole = val / scale
  const frac = val % scale
  if (frac === 0n) return whole.toLocaleString('en-US')
  const padded = frac.toString().padStart(decimals, '0').slice(0, Math.min(decimals, maxFrac)).replace(/0+$/, '')
  return padded ? `${whole.toLocaleString('en-US')}.${padded}` : whole.toLocaleString('en-US')
}

export function formatBpsShare(bps: number | undefined): string {
  const n = Number(bps || 0)
  if (!Number.isFinite(n) || n <= 0) return '0%'
  return `${(n / 100).toFixed(2)}%`
}

export function shortDexAddress(addr: string | undefined): string {
  const s = String(addr || '').trim()
  if (s.length <= 16) return s
  return `${s.slice(0, 8)}…${s.slice(-6)}`
}

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const resp = await fetch(baseHttp() + path, { signal, headers: { Accept: 'application/json' } })
  const data = await resp.json().catch(() => ({})) as T & { error?: string }
  if (!resp.ok || data?.error) throw new Error(data?.error || `HTTP ${resp.status}`)
  return data
}

export function fetchCampaigns(
  params?: { type?: CampaignType; status?: CampaignStatus },
  signal?: AbortSignal,
): Promise<CampaignsListResponse> {
  const q = new URLSearchParams()
  if (params?.type) q.set('type', params.type)
  if (params?.status) q.set('status', params.status)
  const suffix = q.toString() ? `?${q.toString()}` : ''
  return getJSON<CampaignsListResponse>(`/api/campaigns${suffix}`, signal)
}

export function fetchCampaignLeaderboard(
  params: { campaignId: string; epochId?: string; limit?: number; cursor?: string; address?: string },
  signal?: AbortSignal,
): Promise<CampaignLeaderboardResponse> {
  const q = new URLSearchParams({ campaign_id: params.campaignId })
  if (params.epochId) q.set('epoch_id', params.epochId)
  if (params.limit) q.set('limit', String(params.limit))
  if (params.cursor) q.set('cursor', params.cursor)
  if (params.address) q.set('address', params.address)
  return getJSON<CampaignLeaderboardResponse>(`/api/campaigns/leaderboard?${q.toString()}`, signal)
}

export function fetchCampaignAddress(
  address: string,
  campaignId?: string,
  signal?: AbortSignal,
): Promise<CampaignAddressResponse> {
  const q = new URLSearchParams({ address })
  if (campaignId) q.set('campaign_id', campaignId)
  return getJSON<CampaignAddressResponse>(`/api/campaigns/address?${q.toString()}`, signal)
}

export function fetchMakerRebateActivities(
  address: string,
  kind: 'spot_trade_maker_rebate' | 'future_maker_rebate',
  limit = 25,
  cursor = '',
  signal?: AbortSignal,
): Promise<MakerRebateActivityPage> {
  const q = new URLSearchParams({ address, kind, limit: String(limit) })
  if (cursor) q.set('cursor', cursor)
  return getJSON<MakerRebateActivityPage>(`/api/user/activity?${q.toString()}`, signal)
}
