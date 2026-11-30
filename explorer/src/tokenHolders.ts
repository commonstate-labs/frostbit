export const TOKEN_HOLDER_PAGE_MAX = 200
export const TOKEN_HOLDER_CURSOR_MAX = 2048
export const TOKEN_HOLDER_FIELDS = [
  'balance', 'miner_locked_balance', 'liquid_locked_balance', 'witness_locked_balance',
  'leverage_locked_balance', 'order_frozen_balance', 'claim_total',
] as const

export type TokenHolder = { address: string; total: string } & Record<typeof TOKEN_HOLDER_FIELDS[number], string>
export interface TokenHoldersPage {
  version: 1
  asset_id: string
  indexed_height: number
  baseline_height: number
  source_node: string
  items: TokenHolder[]
  has_more: boolean
  next_cursor: string
}

                                                                                  
export function validateTokenHoldersPage(value: unknown, assetID: string, limit: number): TokenHoldersPage {
  const page = value as TokenHoldersPage | undefined
  const validHeight = (height: unknown): height is number => Number.isSafeInteger(height) && Number(height) >= 0
  if (!page || page.version !== 1 || page.asset_id !== assetID || !validHeight(page.indexed_height)
    || !validHeight(page.baseline_height) || page.baseline_height > page.indexed_height
    || typeof page.source_node !== 'string' || page.source_node.length > 512
    || !Array.isArray(page.items) || page.items.length > Math.min(limit, TOKEN_HOLDER_PAGE_MAX)
    || typeof page.has_more !== 'boolean' || typeof page.next_cursor !== 'string'
    || page.next_cursor.length > TOKEN_HOLDER_CURSOR_MAX || page.has_more !== Boolean(page.next_cursor)) {
    throw new Error('Invalid token holder page')
  }
  let previous = ''
  for (const holder of page.items) {
    if (!holder || typeof holder.address !== 'string' || !/^[a-z0-9_.:-]{1,256}$/i.test(holder.address)
      || (previous !== '' && holder.address <= previous)) throw new Error('Invalid token holder identity')
    previous = holder.address
    let total = 0n
    for (const field of [...TOKEN_HOLDER_FIELDS, 'total'] as const) {
      const amount = holder[field]
      if (typeof amount !== 'string' || !/^(0|[1-9][0-9]{0,255})$/.test(amount)) throw new Error('Invalid token holder amount')
      if (field !== 'total') total += BigInt(amount)
    }
    if (total <= 0n || total !== BigInt(holder.total)) throw new Error('Invalid token holder total')
  }
  if (page.has_more && page.items.length === 0) throw new Error('Invalid empty token holder cursor')
  return page
}
