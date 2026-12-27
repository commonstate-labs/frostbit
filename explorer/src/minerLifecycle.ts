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
  dex_version?: string
  build_commit?: string
  receipt?: { tx_id: string; state: string; status?: string; block_height?: string; error?: string }
  warnings: string[]
  error?: string
}

export function isMinerAddress(value: string): boolean { return /^0x[0-9a-f]{40}$/.test(value) }
export function isMinerTxID(value: string): boolean { return /^0x[0-9a-fA-F]{64}$/.test(value) }
const uint = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9][0-9]*)$/.test(value)
const optionalUint = (value: unknown) => value === undefined || uint(value)
const optionalDexVersion = (value: unknown) => value === undefined || (typeof value === 'string' && /^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$/.test(value))
const optionalBuildCommit = (value: unknown) => value === undefined || (typeof value === 'string' && /^[0-9a-f]{7,40}$/.test(value))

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
      && typeof duty.blocks_exit === 'boolean' && typeof duty.protects_stake === 'boolean')
    || !optionalDexVersion(data.dex_version) || !optionalBuildCommit(data.build_commit)) {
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
  dex_version?: string
  build_commit?: string
  custody_duty_count: number
  has_custody_duty: boolean
}

export type MinerListEarnings =
  | { available: false }
  | {
      available: true
      generation: string
      source_node: string
      first_height: string
      indexed_height: string
      indexed_block_id: string
      partial: boolean
      missing_blocks: string
      totals: Record<string, string>
    }

export interface MinerCity {
  country_code: string
  city: string
  lat: number
  lon: number
  count: number
}

export interface MinerDistribution {
  observed_height: string
  total: number
  unknown: number
  countries: Record<string, number>
  cities?: MinerCity[]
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
  earnings?: MinerListEarnings
  next_cursor?: string
  has_more: boolean
  scan_truncated: boolean
  error?: string
}

function validDistribution(data: MinerDistribution): boolean {
  if (!data || !uint(data.observed_height) || data.observed_height.length > 20
    || data.observed_height === '0' || BigInt(data.observed_height) > 0xffffffffffffffffn
    || !Number.isSafeInteger(data.total) || data.total < 0 || data.total > 3200
    || !Number.isSafeInteger(data.unknown) || data.unknown < 0 || data.unknown > data.total
    || !data.countries || typeof data.countries !== 'object' || Array.isArray(data.countries)) return false
  let sum = data.unknown
                                                                         
  for (const [code, count] of Object.entries(data.countries)) {
    if (!/^[A-Z]{2}$/.test(code) || code === 'ZZ' || !Number.isSafeInteger(count) || count < 1 || count > data.total) return false
    sum += count
  }
  return sum === data.total
}

function validCities({ cities, countries, total }: MinerDistribution): boolean {
  if (!Array.isArray(cities) || cities.length > total) return false
  const utf8 = new TextEncoder()
  const counts: Record<string, number> = {}
  for (const point of cities) {
    if (!point || typeof point.country_code !== 'string' || !Object.prototype.hasOwnProperty.call(countries, point.country_code)
      || typeof point.city !== 'string' || point.city.length > 128 || utf8.encode(point.city).length > 128
      || /\p{Cc}/u.test(point.city) || !/\p{L}/u.test(point.city) || /^(unknown|n\/a)$/i.test(point.city.trim())
      || !Number.isFinite(point.lat) || Math.abs(point.lat) > 90 || !Number.isInteger(point.lat * 10)
      || !Number.isFinite(point.lon) || Math.abs(point.lon) > 180 || !Number.isInteger(point.lon * 10)
      || (point.lat === 0 && point.lon === 0) || !Number.isSafeInteger(point.count) || point.count < 1) return false
    const code = point.country_code
    counts[code] = (counts[code] || 0) + point.count
    if (counts[code] > countries[code]) return false
  }
  return true
}

export async function fetchMinerDistribution(node: string, options: { signal?: AbortSignal } = {}): Promise<MinerDistribution> {
  const query = new URLSearchParams({ node })
  const response = await fetch(`${baseHttp()}/api/miner/distribution?${query}`, { signal: options.signal, cache: 'no-store' })
  if (!response.ok) throw new Error(`Miner distribution unavailable (${response.status})`)
  const reader = response.body?.getReader()
  if (!reader) throw new Error('Missing miner distribution')
  const decoder = new TextDecoder()
  const parts: string[] = []
  let bytes = 0
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      bytes += value.byteLength
      if (bytes > 1024 * 1024) {
        await reader.cancel()
        throw new Error('Miner distribution response is too large')
      }
      parts.push(decoder.decode(value, { stream: true }))
    }
  } finally {
    reader.releaseLock()
  }
  parts.push(decoder.decode())
  const data: MinerDistribution = JSON.parse(parts.join(''))
  if (!validDistribution(data)) throw new Error('Invalid miner distribution')
  if (data.cities !== undefined && !validCities(data)) delete data.cities
  return data
}

function validateMinerListEarnings(raw: unknown, items: MinerListItem[]): boolean {
  if (raw === undefined) return true
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return false
  const e = raw as Record<string, unknown>
  if (typeof e.available !== 'boolean') return false
  if (!e.available) return e.totals === undefined
  if (typeof e.generation !== 'string' || !e.generation || e.generation.length > 256
    || typeof e.source_node !== 'string' || !e.source_node || e.source_node.length > 512
    || typeof e.indexed_block_id !== 'string' || !e.indexed_block_id || e.indexed_block_id.length > 512
    || !uint(e.first_height) || !uint(e.indexed_height) || BigInt(e.first_height) > BigInt(e.indexed_height)
    || typeof e.partial !== 'boolean' || !uint(e.missing_blocks)
    || !e.totals || typeof e.totals !== 'object' || Array.isArray(e.totals)) return false
  const totals = e.totals as Record<string, unknown>
  const allowed = new Set(items.map(item => item.address))
  for (const addr of allowed) {
    if (!Object.prototype.hasOwnProperty.call(totals, addr) || !uint(totals[addr])) return false
  }
  return Object.keys(totals).every(key => allowed.has(key))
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
      && typeof item.has_custody_duty === 'boolean'
      && optionalDexVersion(item.dex_version) && optionalBuildCommit(item.build_commit))) {
    throw new Error('Invalid miner list response')
  }
  if (data.consistent && !uint(data.observed_height)) throw new Error('Invalid finalized miner list state')
  if (data.network && (!Number.isSafeInteger(data.network.active_count) || data.network.active_count < 0
    || !Number.isSafeInteger(data.network.probation_count) || data.network.probation_count < 0
    || (data.network.exiting_count !== undefined && (!Number.isSafeInteger(data.network.exiting_count) || data.network.exiting_count < 0))
    || !uint(data.network.processed_height))) {
    throw new Error('Invalid network miner counts')
  }
  if (!validateMinerListEarnings(data.earnings, data.items)) throw new Error('Invalid miner list earnings')
  return data
}

export const PRODUCTION_CHAIN_ID = '51025'
export const PRODUCTION_PROBATION_BLOCKS = 17280n
export const DEFAULT_PROBATION_WINDOW_FLOOR = 20n
const NON_PROD_FLOOR_MAX_WEIGHTED_MINERS = 300n

export interface MinerProbationDeadline {
  endHeight: string
  probationBlocks: string
  reached: boolean | null
  remainingBlocks: string | null
}

                                                                                 
                                                                             
                                                                                
                                                                              
export function resolveProbationDeadline(input: {
  chainId: string
  joinHeight: string
  observedHeight?: string
  network?: { active_count: number; probation_count: number; processed_height?: string } | null
}): MinerProbationDeadline | null {
  if (!uint(input.chainId) || input.chainId === '0' || !uint(input.joinHeight)) return null
  const hasObserved = input.observedHeight !== undefined && input.observedHeight !== ''
  if (hasObserved && !uint(input.observedHeight)) return null

  let blocks: bigint
  if (input.chainId === PRODUCTION_CHAIN_ID) {
    blocks = PRODUCTION_PROBATION_BLOCKS
  } else {
    const net = input.network
    if (!net || !Number.isSafeInteger(net.active_count) || net.active_count < 0
      || !Number.isSafeInteger(net.probation_count) || net.probation_count < 0) return null
    if (hasObserved && net.processed_height !== undefined && net.processed_height !== input.observedHeight) return null
    if (10n * BigInt(net.active_count) + BigInt(net.probation_count) > NON_PROD_FLOOR_MAX_WEIGHTED_MINERS) return null
    blocks = DEFAULT_PROBATION_WINDOW_FLOOR
  }

  const end = BigInt(input.joinHeight) + blocks
  if (!hasObserved) return { endHeight: end.toString(), probationBlocks: blocks.toString(), reached: null, remainingBlocks: null }
  const observed = BigInt(input.observedHeight!)
  const reached = observed >= end
  return {
    endHeight: end.toString(),
    probationBlocks: blocks.toString(),
    reached,
    remainingBlocks: reached ? '0' : (end - observed).toString(),
  }
}

                                                            
export function formatMinerFB(raw: string): string {
  if (!uint(raw)) return '—'
  const padded = raw.padStart(9, '0')
  const whole = padded.slice(0, -8)
  const fraction = padded.slice(-8).replace(/0+$/, '')
  return fraction ? `${whole}.${fraction}` : whole
}

export function formatMinerVersion(version?: string, commit?: string): string {
  if (!version) return '—'
  if (version === 'dev' && commit) return `dev (${commit.slice(0, 7)})`
  return version
}

                                                                            
                                                                          
export function minerLifecycleCommands() {
  return {
    status: 'miner-register status',
    register: 'miner-register register',
    exit: 'miner-register exit',
    watch: 'miner-register status --watch --wait=2m',
  }
}
