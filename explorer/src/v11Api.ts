import { baseHttp } from './explorerStore'

function v11Fetch(path: string, init?: RequestInit) {
  return fetch(baseHttp() + path, init)
}

async function readV11JSON<T>(resp: Response): Promise<T> {
  const text = await resp.text()
  let data: unknown
  if (text) {
    try { data = JSON.parse(text) } catch {
      if (resp.ok) throw new Error('Invalid JSON response')
    }
  }
  if (!resp.ok) {
    const msg = data && typeof data === 'object' && 'error' in data
      ? String((data as { error?: unknown }).error || `Request failed (${resp.status})`)
      : (text.trim() || `Request failed (${resp.status})`)
    throw new Error(msg)
  }
  return data as T
}

function nodeQuery(node: string, extra?: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams()
  if (node && node !== 'auto') params.set('node', node)
  if (extra) {
    for (const [k, v] of Object.entries(extra)) {
      if (v !== undefined && v !== '') params.set(k, String(v))
    }
  }
  return params.toString()
}

export interface SessionBalanceItem {
  token: string
  balance: string
  order_frozen: string
}

export interface SessionRecord {
  session_id: string
  session_address: string
  owner: string
  session_algo: string
  session_public_key: string
  allowed_pairs: string[]
  max_leverage: number
  create_height: number
  expires_at_height: number
  status: 'active' | 'closing' | string
  closed_height?: number
  nonce: number
  balances?: SessionBalanceItem[]
  open_positions: number
}

export interface SessionListResponse {
  owner: string
  sessions: SessionRecord[]
}

export interface SessionSubmitTxResponse {
  ok: boolean
  tx_id?: string
  preview_ticket?: string
  error?: string
}

export interface OracleMarketView {
  pair: string
  base_code: string
  quote_token: string
  feed_id: string
  status: string
  session_mode: string
  protection: string
  max_leverage: number
  mm_rate_bps: number
  oi_cap: string
  long_oi: string
  short_oi: string
  insurance_floor: string
  insurance_oi_bps: number
  insurance_balance: string
  mark_price: string
  anchor_index_wad?: string
  internal_ref_wad?: string
  contract_multiplier_num?: string
  contract_multiplier_den?: string
  halted_by_gov: boolean
  legacy_unpermissioned?: boolean
  is_24x7: boolean
}

export interface OracleMarketsResponse {
  markets: OracleMarketView[]
}

export interface OracleSourceEndpoint {
  region_tag: string
  url_template: string
}

export interface OracleSourceView {
  source_id: string
  version: number
  canonical_upstream_id: string
  is_aggregator: boolean
  underlying_upstreams: string[]
  module_id: string
  allowed_hosts: string[]
  endpoints: OracleSourceEndpoint[]
  parse_spec: string
  allow_relay: boolean
  enabled: boolean
  updated_height: number
}

export interface OracleModuleSummary {
  module_id: string
  version: number
  abi_version: number
  sha256: string
  size_bytes: number
  enabled: boolean
  updated_height: number
}

export interface OracleModuleDetailView extends OracleModuleSummary {
  wasm_base64: string
}

export interface OracleModuleResponse {
  module: OracleModuleDetailView
}

export interface OracleFeedView {
  feed_id: string
  version: number
  asset_class: string
  base_symbol: string
  quote_symbol: string
  source_count: number
  min_sources: number
  enabled: boolean
  updated_height: number
  price_wad?: string
  valid?: boolean
  state_updated_height?: number
  updated_round?: number
  participating_weight?: number
  total_active_weight?: number
  last_issue?: string
  sources?: OracleSourceView[]
}

export interface OracleGlobalConfigView {
  round_interval_blocks?: number
  quorum_bps?: number
  config_version?: number
}

export interface OracleFeedsResponse {
  feeds: OracleFeedView[]
  modules?: Record<string, OracleModuleSummary>
  config?: OracleGlobalConfigView
  v11_activation_height?: number
}

export interface OracleFeedHistoryPoint {
  round: number
  height: number
  price_wad: string
  valid: boolean
  last_issue?: string
}

export interface OracleFeedHistoryResponse {
  feed_id: string
  points: OracleFeedHistoryPoint[]
}

export interface BuybackConfigView {
  enabled?: boolean
  interval_blocks?: number
  max_quote_per_exec?: string
  min_quote_per_exec?: string
  max_slippage_bps?: number
  ema_window_blocks?: number
  min_anchor_samples?: number
  max_makers_per_exec?: number
}

export interface BuybackSummaryResponse {
  pool_account: string
  pool_eth_dai_balance: string
  fb_total_supply: string
  spot_ref_ema_wad: string
  last_anchor_height: number
  anchor_sample_count: number
  last_exec_height: number
  total_dai_spent: string
  total_fb_burned_buyback: string
  total_fb_burned_rent: string
  total_dai_from_future: string
  total_dai_from_rent: string
  config?: BuybackConfigView
}

export interface BuybackRecordView {
  height?: number
  kind?: string
  dai_spent?: string
  fb_burned?: string
  ref_ema_wad?: string
  limit_price_wad?: string
  avg_exec_price_wad?: string
  skip_reason?: string
}

export interface BuybackHistoryResponse {
  records: BuybackRecordView[]
}

export interface GovParamChange {
  key: string
  value: string
}

export interface GovOracleActionView {
  kind?: number | string
  target_pair?: string
  target_height?: number
  halt_flag?: boolean
  module?: { module_id?: string; version?: number; abi_version?: number; sha256?: string; size_bytes?: number; enabled?: boolean; updated_height?: number }
  source?: {
    source_id?: string
    version?: number
    canonical_upstream_id?: string
    is_aggregator?: boolean
    underlying_upstreams?: string[]
    module_id?: string
    allowed_hosts?: string[]
    endpoints?: OracleSourceEndpoint[]
    parse_spec?: string
    allow_relay?: boolean
    enabled?: boolean
    updated_height?: number
  }
  feed?: {
    feed_id?: string
    version?: number
    asset_class?: number | string
    base_symbol?: string
    quote_symbol?: string
    source_ids?: string[]
    min_sources?: number
    max_source_spread_bps?: number
    max_validator_dev_bps?: number
    max_jump_bps?: number
    jump_confirm_rounds?: number
    max_source_age_sec?: number
    max_stale_blocks?: number
    enabled?: boolean
    updated_height?: number
  }
  market?: {
    pair?: string
    version?: number
    base_code?: string
    quote_token?: string
    feed_id?: string
    status?: number | string
    activate_height?: number
    settle_height?: number
    schedule?: { is_24x7?: boolean; reopen_confirm_rounds?: number; closed_max_leverage?: number; closed_oi_cap?: string }
    max_leverage?: number
    mm_rate_bps?: number
    oi_cap?: string
    insurance_floor?: string
    insurance_oi_bps?: number
    contract_multiplier_num?: string
    contract_multiplier_den?: string
    halted_by_gov?: boolean
    updated_height?: number
  }
  corporate_split?: { pair?: string; numerator?: string; denominator?: string; effective_height?: number }
  global_cfg?: OracleGlobalConfigView
  buyback_cfg?: BuybackConfigView
}

export interface GovVoteRecordView {
  proposal_id: number
  voter: string
  option: 'yes' | 'no' | string
  matured_stake: string
  vote_height: number
  tx_id: string
}

export interface GovProposalDetailResponse {
  proposal: GovProposalView
  votes?: GovVoteRecordView[]
  next_vote_after?: string
}

export interface GovProposalView {
  proposal_id: number
  proposer: string
  title: string
  description?: string
  changes?: GovParamChange[]
  oracle_actions?: GovOracleActionView[]
  exec_delay_blocks?: number
  status: string
  create_height: number
  voting_end_height: number
  lock_height?: number
  execute_height?: number
  finalized_height?: number
  total_matured_stake: string
  yes_stake: string
  no_stake: string
  snapshot_voter_count: number
  yes_voter_count: number
  no_voter_count: number
  status_reason?: string
}

export interface GovProposalsResponse {
  proposals: GovProposalView[]
  next_after: number
}

export interface GovParamsResponse {
  chain_id: number
  height: number
  active: boolean
  activation_height: number
  voting_window_blocks: number
  execution_delay_blocks: number
  version: number
  last_updated_height: number
  last_proposal_id: number
  params: Record<string, string>
}

export async function fetchSessionList(node: string, owner: string, signal?: AbortSignal): Promise<SessionListResponse> {
  return readV11JSON(await v11Fetch(`/api/session/list?${nodeQuery(node, { owner })}`, { signal }))
}

export async function fetchSessionGet(node: string, id: string, signal?: AbortSignal): Promise<SessionRecord> {
  return readV11JSON(await v11Fetch(`/api/session/get?${nodeQuery(node, { id })}`, { signal }))
}

export async function fetchSessionNonce(node: string, address: string, signal?: AbortSignal): Promise<{ address: string; nonce: number; chain_id?: number; error?: string }> {
  const resp = await v11Fetch('/api/wallet/nonce', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ node, address }),
    signal,
  })
  const data = await readV11JSON<{ address: string; nonce: number; chain_id?: number; error?: string }>(resp)
  if (data.error) throw new Error(data.error)
  return data
}

export async function submitSessionRawTx(node: string, txBase64: string, signal?: AbortSignal): Promise<SessionSubmitTxResponse> {
  const resp = await v11Fetch('/api/session/submittx', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ node, tx: txBase64 }),
    signal,
  })
  const data = await readV11JSON<SessionSubmitTxResponse>(resp)
  if (!data.ok || data.error) throw new Error(data.error || 'Session transaction rejected')
  return data
}

export async function fetchOracleMarkets(node: string, signal?: AbortSignal): Promise<OracleMarketsResponse> {
  return readV11JSON(await v11Fetch(`/api/oracle/markets?${nodeQuery(node)}`, { signal }))
}

export async function fetchOracleFeeds(node: string, signal?: AbortSignal): Promise<OracleFeedsResponse> {
  return readV11JSON(await v11Fetch(`/api/oracle/feeds?${nodeQuery(node)}`, { signal }))
}

export async function fetchOracleModule(
  node: string,
  moduleId: string,
  signal?: AbortSignal,
): Promise<OracleModuleResponse> {
  return readV11JSON(await v11Fetch(`/api/oracle/module?${nodeQuery(node, { module_id: moduleId })}`, { signal }))
}

export async function fetchOracleFeedHistory(
  node: string,
  feedId: string,
  limit = 200,
  signal?: AbortSignal,
): Promise<OracleFeedHistoryResponse> {
  return readV11JSON(
    await v11Fetch(`/api/oracle/feed-history?${nodeQuery(node, { feed_id: feedId, limit })}`, { signal }),
  )
}

export async function fetchBuybackSummary(node: string, signal?: AbortSignal): Promise<BuybackSummaryResponse> {
  return readV11JSON(await v11Fetch(`/api/buyback/summary?${nodeQuery(node)}`, { signal }))
}

export async function fetchBuybackHistory(node: string, limit = 20, signal?: AbortSignal): Promise<BuybackHistoryResponse> {
  return readV11JSON(await v11Fetch(`/api/buyback/history?${nodeQuery(node, { limit })}`, { signal }))
}

export async function fetchGovParams(node: string, signal?: AbortSignal): Promise<GovParamsResponse> {
  return readV11JSON(await v11Fetch(`/api/gov/params?${nodeQuery(node)}`, { signal }))
}

export async function fetchGovProposals(node: string, opts: { status?: string; limit?: number; after?: number } = {}, signal?: AbortSignal): Promise<GovProposalsResponse> {
  return readV11JSON(await v11Fetch(`/api/gov/proposals?${nodeQuery(node, { status: opts.status, limit: opts.limit ?? 20, after: opts.after })}`, { signal }))
}

export async function fetchGovProposal(
  node: string,
  id: number,
  opts: { includeVotes?: boolean; voteAfter?: string; voteLimit?: number } = {},
  signal?: AbortSignal,
): Promise<GovProposalDetailResponse> {
  return readV11JSON(await v11Fetch(`/api/gov/proposal?${nodeQuery(node, {
    id,
    include_votes: opts.includeVotes === false ? undefined : 1,
    vote_after: opts.voteAfter,
    vote_limit: opts.voteLimit ?? 200,
  })}`, { signal }))
}
