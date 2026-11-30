export interface AssetTransaction {
  tx_id: string; tx_type: string; status: string; height: number; tx_index: number
  from_address?: string; to_address?: string; amount?: string
}
export interface AssetTransactionsPage {
  history_sync?: unknown
  version: 1; asset_id: string; retention_limit: 1000; retained_count: number
  first_height: number; indexed_height: number; sync_height: number
  source_node: string; unresolved_transactions: number
  coverage_gaps?: number; last_gap_start?: number; last_gap_end?: number
  items: AssetTransaction[]; has_more: boolean; next_cursor: string
}
export function validateAssetTransactionsPage(value: unknown, assetID: string, limit: number): AssetTransactionsPage {
  const p = value as AssetTransactionsPage
  const integer = (n: unknown) => Number.isSafeInteger(n) && Number(n) >= 0
  if (!p || p.version !== 1 || p.asset_id !== assetID || p.retention_limit !== 1000
    || !integer(p.retained_count) || p.retained_count > 1000 || !integer(p.first_height)
    || !integer(p.indexed_height) || p.first_height > p.indexed_height || !integer(p.sync_height)
    || !integer(p.unresolved_transactions) || typeof p.source_node !== 'string'
    || (p.coverage_gaps !== undefined && !integer(p.coverage_gaps))
    || (p.coverage_gaps && (!integer(p.last_gap_start) || !integer(p.last_gap_end) || p.last_gap_start! > p.last_gap_end!))
    || !Array.isArray(p.items) || p.items.length > limit || p.items.length > p.retained_count
    || typeof p.has_more !== 'boolean' || typeof p.next_cursor !== 'string' || p.next_cursor.length > 2048
    || p.has_more !== Boolean(p.next_cursor) || (p.has_more && !p.items.length)) throw new Error('Invalid asset transaction page')
  let previous: AssetTransaction | undefined
  const ids = new Set<string>()
  for (const row of p.items) {
    if (!row || !/^0x[0-9a-f]{64}$/i.test(row.tx_id) || ids.has(row.tx_id)
      || !integer(row.height) || !integer(row.tx_index) || row.height > p.indexed_height
      || typeof row.tx_type !== 'string' || typeof row.status !== 'string'
      || [row.from_address, row.to_address, row.amount].some(v => v !== undefined && (typeof v !== 'string' || v.length > 256))
      || (row.amount !== undefined && !/^[0-9]{1,256}$/.test(row.amount))
      || (previous && (row.height > previous.height || (row.height === previous.height && row.tx_index >= previous.tx_index)))) throw new Error('Invalid asset transaction summary')
    ids.add(row.tx_id); previous = row
  }
  return p
}
