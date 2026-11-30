import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { baseHttp } from './explorerStore'
import { assetDisplayLabel, assetMetadataForAddress, GENESIS_ASSET_METADATA } from './assetMetadata'
import { isMinerAddress } from './minerLifecycle'

export type MinerEarningsView = 'summary' | 'blocks' | 'rewards'
export type MinerRewardKind = 'BLOCK_PROPOSER' | 'BLOCK_ACTIVE' | 'SPOT_FEE'
export interface MinerEarningAsset {
  asset_id: string
  block_proposer: string
  block_active: string
  spot_fee: string
  total: string
}
export interface MinerProducedBlock {
  height: string
  block_id: string
  fb_reward: string
  reward_address: string
  spot_fee_asset_count: string
}
export interface MinerReward {
  height: string
  block_id: string
  kind: MinerRewardKind
  asset_id: string
  amount: string
  reward_address: string
}
export interface MinerEarningsItems { summary: MinerEarningAsset; blocks: MinerProducedBlock; rewards: MinerReward }
export interface MinerEarningsPage<T> {
  history_sync?: unknown
  schema_version: 1
  generation: string
  source_node: string
  address: string
  first_height: string
  indexed_height: string
  indexed_block_id: string
  partial: boolean
  missing_blocks: string
  produced_blocks: string
  retention_limit: 1000
  detail_available: boolean
  detail_pruned: boolean
  retained_from_height: string
  items: T[]
  has_more: boolean
  next_cursor: string
  fb?: MinerEarningAsset
}
export class MinerEarningsRequestError extends Error {
  constructor(readonly status: number, readonly code: string, message: string) { super(message); this.name = 'MinerEarningsRequestError' }
}
const amount = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9][0-9]{0,255})$/.test(value)
const uint = (value: unknown): value is string => typeof value === 'string' && /^(0|[1-9][0-9]{0,19})$/.test(value) && BigInt(value) <= 18446744073709551615n
const asset = (value: unknown): value is string => typeof value === 'string' && /^[a-z0-9_.:-]{1,256}$/i.test(value)
const block = (value: unknown): value is string => typeof value === 'string' && /^[a-z0-9_.:-]{1,512}$/i.test(value)
const kinds = new Set(['BLOCK_PROPOSER', 'BLOCK_ACTIVE', 'SPOT_FEE'])
function validAsset(row: MinerEarningAsset): boolean {
  return !!row && asset(row.asset_id) && amount(row.block_proposer) && amount(row.block_active) && amount(row.spot_fee) && amount(row.total)
    && BigInt(row.total) === BigInt(row.block_proposer) + BigInt(row.block_active) + BigInt(row.spot_fee)
}
export function validateMinerEarningsPage<V extends MinerEarningsView>(value: unknown, address: string, view: V, limit: number, height?: string): MinerEarningsPage<MinerEarningsItems[V]> {
  const p = value as MinerEarningsPage<MinerEarningsItems[V]>
  if (!p || p.schema_version !== 1 || p.address !== address || !isMinerAddress(p.address)
    || typeof p.generation !== 'string' || !p.generation || p.generation.length > 256
    || typeof p.source_node !== 'string' || !p.source_node || p.source_node.length > 512
    || !uint(p.first_height) || !uint(p.indexed_height) || BigInt(p.first_height) > BigInt(p.indexed_height)
    || !block(p.indexed_block_id) || !uint(p.missing_blocks) || !uint(p.produced_blocks)
    || !uint(p.retained_from_height) || BigInt(p.retained_from_height) > BigInt(p.indexed_height)
    || typeof p.partial !== 'boolean' || typeof p.detail_available !== 'boolean' || typeof p.detail_pruned !== 'boolean'
    || p.retention_limit !== 1000 || !Array.isArray(p.items) || p.items.length > limit
    || typeof p.has_more !== 'boolean' || typeof p.next_cursor !== 'string' || p.next_cursor.length > 2048
    || p.has_more !== Boolean(p.next_cursor) || (p.has_more && !p.items.length)
    || (p.fb !== undefined && (!validAsset(p.fb) || p.fb.asset_id !== FB_ASSET_ID))) throw new Error('Invalid miner earnings page')
  const seen = new Set<string>()
  let previousHeight: bigint | undefined
  for (const entry of p.items) {
    let key: string
    if (view === 'summary') {
      const row = entry as MinerEarningAsset
      if (!validAsset(row)) throw new Error('Invalid miner earnings total')
      key = row.asset_id
    } else {
      const row = entry as MinerProducedBlock | MinerReward
      if (!row || !uint(row.height) || !block(row.block_id)
        || BigInt(row.height) > BigInt(p.indexed_height) || (previousHeight !== undefined && BigInt(row.height) > previousHeight)
        || (height !== undefined && row.height !== height)) throw new Error('Invalid miner reward identity')
      previousHeight = BigInt(row.height)
      if (view === 'blocks') {
        const produced = row as MinerProducedBlock
        if (!amount(produced.fb_reward) || !uint(produced.spot_fee_asset_count)) throw new Error('Invalid miner block reward')
        if (!isMinerAddress(produced.reward_address) && !(produced.reward_address === '' && produced.fb_reward === '0' && produced.spot_fee_asset_count === '0')) throw new Error('Invalid miner reward recipient')
        key = produced.height
      } else {
        const reward = row as MinerReward
        if (!kinds.has(reward.kind) || !asset(reward.asset_id) || !amount(reward.amount) || !isMinerAddress(reward.reward_address)) throw new Error('Invalid miner reward amount')
        key = [reward.height, reward.kind, reward.asset_id, reward.reward_address].join('/')
      }
    }
    if (seen.has(key)) throw new Error('Duplicate miner earnings item')
    seen.add(key)
  }
  return p
}

async function boundedJSON(response: Response): Promise<unknown> {
  const limit = 512 * 1024
  let raw = ''
  if (response.body) {
    const reader = response.body.getReader(), decoder = new TextDecoder()
    const parts: string[] = []
    let size = 0
    try {
      while (true) {
        const chunk = await reader.read()
        if (chunk.done) break
        size += chunk.value.byteLength
        if (size > limit) { await reader.cancel(); throw new Error('Miner earnings response is too large') }
        parts.push(decoder.decode(chunk.value, { stream: true }))
      }
      parts.push(decoder.decode()); raw = parts.join('')
    } finally { reader.releaseLock() }
  } else {
    raw = await response.text()
    if (raw.length > limit) throw new Error('Miner earnings response is too large')
  }
  try { return JSON.parse(raw) } catch { throw new Error('Invalid miner earnings response') }
}

export async function fetchMinerEarnings<V extends MinerEarningsView>(address: string, view: V, options: { cursor?: string; height?: string; limit?: number; signal?: AbortSignal } = {}): Promise<MinerEarningsPage<MinerEarningsItems[V]>> {
  const limit = options.limit ?? 20, cursor = options.cursor ?? ''
  if (!isMinerAddress(address) || !['summary', 'blocks', 'rewards'].includes(view) || !Number.isInteger(limit) || limit < 1 || limit > 100 || cursor.length > 2048
    || (options.height !== undefined && (view !== 'rewards' || !uint(options.height)))) throw new Error('Invalid miner earnings query')
  const query = new URLSearchParams({ address, view, limit: String(limit) })
  if (cursor) query.set('cursor', cursor)
  if (options.height !== undefined) query.set('height', options.height)
  const response = await fetch(`${baseHttp()}/api/miner/earnings?${query}`, { signal: options.signal, cache: 'no-store' })
  const data = await boundedJSON(response)
  if (!response.ok) {
    const error = data as { error?: unknown; code?: unknown }
    throw new MinerEarningsRequestError(response.status, typeof error?.code === 'string' ? error.code : '', typeof error?.error === 'string' ? error.error.slice(0, 512) : `Miner earnings unavailable (${response.status})`)
  }
  return validateMinerEarningsPage(data, address, view, limit, options.height)
}

const canonicalAssets = new Set<string>(GENESIS_ASSET_METADATA.map((item: { address: string }) => item.address))
export function minerEarningAssetLabel(assetID: string): string {
  return canonicalAssets.has(assetID) || assetMetadataForAddress(assetID)?.source === 'chain' ? assetDisplayLabel(assetID) || assetID : assetID
}
                                                                              
export function formatMinerEarningAmount(raw: string, assetID: string): { value: string; raw: boolean } {
  if (!amount(raw)) return { value: '—', raw: false }
  const metadata = assetMetadataForAddress(assetID)
  const decimals = metadata?.decimals
  if ((!canonicalAssets.has(assetID) && metadata?.source !== 'chain') || !Number.isInteger(decimals) || decimals! < 0 || decimals! > 255) return { value: raw, raw: true }
  if (decimals === 0) return { value: raw, raw: false }
  const padded = raw.padStart(decimals! + 1, '0'), whole = padded.slice(0, -decimals!), fraction = padded.slice(-decimals!).replace(/0+$/, '')
  return { value: fraction ? `${whole}.${fraction}` : whole, raw: false }
}
