import { baseHttp } from './explorerStore'

export interface MinerLifecycleDuty {
  kind: string
  chain: string
  vault_id: string
  epoch_id: string
  status: string
  review_height?: string
  blocks_exit: boolean
  protects_stake: boolean
}
export interface MinerLifecycleStatus {
  schema_version: number
  chain_id: string
  address: string
  node_address: string
  observed_height: string
  observed_block_id: string
  consistent: boolean
  account: { exists: boolean; is_miner: boolean; endpoint?: string; reward_address?: string; finalized_nonce: string; miner_locked: string }
  liveness?: { state: string; join_height: string; exit_height: string; kicked: boolean }
  network?: { active_count: number; probation_count: number; exiting_count?: number; processed_height: string }
  exit: { phase: string; exit_height?: string; earliest_release_height?: string; remaining_freeze_blocks?: string; blockers: Array<{ code: string; message: string; chain?: string; vault_id?: string; epoch_id?: string }> }
  custody: { complete: boolean; duties: MinerLifecycleDuty[] }
  pending: { available: boolean; next_nonce: string; finalized_nonce: string; count: number; full: boolean }
  mining_and_custody_clear: boolean
  other_roles_checked: boolean
  receipt?: { tx_id: string; state: string; status?: string; block_height?: string; error?: string }
  warnings: string[]
  error?: string
}

export function isMinerAddress(value: string): boolean { return /^0x[0-9a-f]{40}$/.test(value) }
export function isMinerTxID(value: string): boolean { return /^0x[0-9a-fA-F]{64}$/.test(value) }
const uint = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9][0-9]*)$/.test(value)
const optionalUint = (value: unknown) => value === undefined || uint(value)

export async function fetchMinerLifecycle(node: string, address = '', options: { signal?: AbortSignal; txID?: string } = {}): Promise<MinerLifecycleStatus> {
  if (address && !isMinerAddress(address)) throw new Error('Invalid miner hot address')
  if (options.txID && !isMinerTxID(options.txID)) throw new Error('Invalid transaction ID')
  const query = new URLSearchParams({ node, address })
  if (options.txID) query.set('tx_id', options.txID)
  const response = await fetch(`${baseHttp()}/api/miner/status?${query}`, { signal: options.signal, cache: 'no-store' })
  const raw = await response.text()
  if (raw.length > 4 * 1024 * 1024) throw new Error('Miner status response is too large')
  let data: MinerLifecycleStatus
  try { data = JSON.parse(raw) } catch { throw new Error(`Miner status unavailable (${response.status})`) }
  if (!response.ok) throw new Error(data?.error || `Miner status unavailable (${response.status})`)
  if (!data || data.schema_version !== 1 || !isMinerAddress(data.address) || (address && data.address !== address)
    || !uint(data.chain_id) || data.chain_id === '0' || !data.account || !data.exit || !data.custody
    || !Array.isArray(data.exit.blockers) || !Array.isArray(data.custody.duties) || typeof data.consistent !== 'boolean'
    || typeof data.account.exists !== 'boolean' || typeof data.account.is_miner !== 'boolean'
    || typeof data.custody.complete !== 'boolean' || typeof data.mining_and_custody_clear !== 'boolean'
    || !['mining', 'exit_pending', 'not_mining', 'not_registered', 'unknown'].includes(data.exit.phase)
    || !optionalUint(data.exit.exit_height) || !optionalUint(data.exit.earliest_release_height) || !optionalUint(data.exit.remaining_freeze_blocks)
    || !data.exit.blockers.every(reason => reason && typeof reason.code === 'string' && typeof reason.message === 'string')
    || !data.custody.duties.every(duty => duty && typeof duty.kind === 'string' && typeof duty.chain === 'string'
      && uint(duty.vault_id) && uint(duty.epoch_id) && optionalUint(duty.review_height) && typeof duty.status === 'string'
      && typeof duty.blocks_exit === 'boolean' && typeof duty.protects_stake === 'boolean')) {
    throw new Error('Invalid miner status response')
  }
  if (data.consistent && (!uint(data.observed_height) || !uint(data.account.finalized_nonce) || !uint(data.account.miner_locked))) {
    throw new Error('Invalid finalized miner state')
  }
  if (data.network && (!Number.isSafeInteger(data.network.active_count) || data.network.active_count < 0
    || !Number.isSafeInteger(data.network.probation_count) || data.network.probation_count < 0
    || (data.network.exiting_count !== undefined && (!Number.isSafeInteger(data.network.exiting_count) || data.network.exiting_count < 0))
    || !uint(data.network.processed_height))) {
    throw new Error('Invalid network miner counts')
  }
                                                                               
                                                                           
  if (options.txID && data.receipt?.tx_id !== options.txID
    && !(data.consistent === false && data.error && !data.receipt)) throw new Error('Transaction receipt does not match the request')
  return data
}

export type MinerListState = 'all' | 'active' | 'probation' | 'exiting'

export interface MinerListItem {
  address: string
  state: 'active' | 'probation' | 'exiting'
  is_miner: boolean
  miner_locked: string
  join_height: string
  exit_height: string
  kicked: boolean
  endpoint?: string
  reward_address?: string
  custody_duty_count: number
  has_custody_duty: boolean
}

export interface MinerListResponse {
  schema_version: number
  chain_id: string
  node_address: string
  observed_height: string
  observed_block_id: string
  consistent: boolean
  state: MinerListState
  network?: { active_count: number; probation_count: number; exiting_count?: number; processed_height: string }
  items: MinerListItem[]
  next_cursor?: string
  has_more: boolean
  scan_truncated: boolean
  error?: string
}

export async function fetchMinerList(
  node: string,
  options: { state?: MinerListState; limit?: number; cursor?: string; signal?: AbortSignal } = {},
): Promise<MinerListResponse> {
  const state = options.state || 'all'
  const limit = options.limit ?? 25
  const query = new URLSearchParams({ node, state, limit: String(limit) })
  if (options.cursor) query.set('cursor', options.cursor)
  const response = await fetch(`${baseHttp()}/api/miner/list?${query}`, { signal: options.signal, cache: 'no-store' })
  const raw = await response.text()
  if (raw.length > 4 * 1024 * 1024) throw new Error('Miner list response is too large')
  let data: MinerListResponse
  try { data = JSON.parse(raw) } catch { throw new Error(`Miner list unavailable (${response.status})`) }
  if (!response.ok) throw new Error(data?.error || `Miner list unavailable (${response.status})`)
  if (!data || data.schema_version !== 1 || !uint(data.chain_id) || data.chain_id === '0'
    || typeof data.consistent !== 'boolean' || typeof data.has_more !== 'boolean' || typeof data.scan_truncated !== 'boolean'
    || !['all', 'active', 'probation', 'exiting'].includes(data.state) || !Array.isArray(data.items)
    || !data.items.every(item => item && isMinerAddress(item.address)
      && ['active', 'probation', 'exiting'].includes(item.state)
      && typeof item.is_miner === 'boolean' && typeof item.kicked === 'boolean'
      && uint(item.miner_locked) && uint(item.join_height) && uint(item.exit_height)
      && Number.isSafeInteger(item.custody_duty_count) && item.custody_duty_count >= 0
      && typeof item.has_custody_duty === 'boolean')) {
    throw new Error('Invalid miner list response')
  }
  if (data.consistent && !uint(data.observed_height)) throw new Error('Invalid finalized miner list state')
  if (data.network && (!Number.isSafeInteger(data.network.active_count) || data.network.active_count < 0
    || !Number.isSafeInteger(data.network.probation_count) || data.network.probation_count < 0
    || (data.network.exiting_count !== undefined && (!Number.isSafeInteger(data.network.exiting_count) || data.network.exiting_count < 0))
    || !uint(data.network.processed_height))) {
    throw new Error('Invalid network miner counts')
  }
  return data
}

                                                            
export function formatMinerFB(raw: string): string {
  if (!uint(raw)) return '—'
  const padded = raw.padStart(9, '0')
  const whole = padded.slice(0, -8)
  const fraction = padded.slice(-8).replace(/0+$/, '')
  return fraction ? `${whole}.${fraction}` : whole
}

                                                                            
                                                                          
export function minerLifecycleCommands() {
  return {
    status: 'miner-register status',
    register: 'miner-register register',
    exit: 'miner-register exit',
    watch: 'miner-register status --watch --wait=2m',
  }
}
