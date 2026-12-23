import { computed, onScopeDispose, shallowRef, watch, type Ref } from 'vue'
import { fetchWalletTransactionReceipt } from './api'
import { explorerStore } from './explorerStore'
import { PRICE_SCALE_DECIMALS } from './utils'

interface Level { price: string; amount: string }
export interface PreviewOrder {
  tx_id: string
  filled: string
  average: string
  remaining?: string
  fee?: string
  fee_token?: string
  rebate?: string
  rebate_token?: string
  market: boolean
  cancel: boolean
  session?: boolean
  reduce_only?: boolean
  available?: Record<string, string>
  positions?: { side: number; quantity: string; entry_price: string; margin: string }[]
}
interface Frame {
  kind: 'snapshot' | 'delta' | 'finalized'
  node: string
  pair: string
  base_height: number
  base_hash: string
  pool_seq: number
  revision: number
  previous?: number
  optimistic: boolean
  bids?: Level[]
  asks?: Level[]
  fills?: Level[]
  order_updates?: PreviewOrder[]
}
export interface Pending {
  txId: string
  ticket: string
  at: number
  nextCheck?: number
  order?: PreviewOrder
  state: 'waiting' | 'absent' | 'confirmed' | 'failed' | 'unknown'
}

const scale = 10n ** BigInt(PRICE_SCALE_DECIMALS)
function depth(before: Map<string, string> | undefined, updates: Level[] = []) {
  const levels = new Map(before)
  if (!Array.isArray(updates) || updates.length > 100) throw new Error('Invalid depth')
  for (const { price, amount } of updates) {
    if (!/^[1-9]\d{0,77}$/.test(price) || !/^(0|[1-9]\d{0,77})$/.test(amount)) throw new Error('Invalid level')
    if (amount === '0') levels.delete(price)
    else levels.set(price, amount)
  }
  if (levels.size > 50) throw new Error('Too many price levels')
  return levels
}

function rows(levels: Map<string, string>, bids: boolean) {
  let total = 0n
  const sorted = [...levels.keys()].sort((a, b) => a.length - b.length || (a < b ? -1 : a > b ? 1 : 0))
  return (bids ? sorted.reverse() : sorted).map(price => {
    const amount = levels.get(price)!
    total += BigInt(price) * BigInt(amount) / scale
    return { price, amount, total: String(total), pendingCount: 0, confirmedCount: 0, side: bids ? 'BUY' : 'SELL', filled: '0' }
  })
}

export function applyPreview(previous: ReturnType<typeof makeBook> | null, frame: Frame) {
  if (!frame.optimistic || frame.kind === 'finalized') return null
  const delta = frame.kind === 'delta'
  if (previous && (frame.base_height < previous.height || frame.revision <= previous.revision)) return previous
  if (!frame.base_hash || !Number.isSafeInteger(frame.revision) || frame.revision < 1 || !Number.isSafeInteger(frame.base_height) ||
    !Number.isSafeInteger(frame.pool_seq) || (frame.kind !== 'snapshot' && !delta)) throw new Error('Invalid preview')
  if (delta && (!previous || previous.revision !== frame.previous || frame.base_height !== previous.height ||
    frame.base_hash !== previous.hash || frame.pair !== previous.pair || frame.node !== previous.node)) throw new Error('Missing snapshot')
  if (previous && frame.base_height === previous.height && (frame.base_hash !== previous.hash || frame.pool_seq < previous.seq)) {
    throw new Error('Stale base')
  }
  return makeBook(frame, delta ? previous : null)
}

function makeBook(frame: Frame, previous: { bidMap: Map<string, string>; askMap: Map<string, string> } | null) {
  const bidMap = depth(previous?.bidMap, frame.bids)
  const askMap = depth(previous?.askMap, frame.asks)
  return {
    node: frame.node, pair: frame.pair, height: frame.base_height, hash: frame.base_hash,
    seq: frame.pool_seq, revision: frame.revision, bidMap, askMap, lastUpdate: '',
    bids: rows(bidMap, true), asks: rows(askMap, false), fills: frame.fills || [],
  }
}

                                                                              
                                                      
export function useMarketPreview(node: Ref<string>, pair: Ref<string>, connected: Ref<boolean>, account: () => string) {
  const book = shallowRef<ReturnType<typeof makeBook> | null>(null)
  const pending = shallowRef<Pending[]>([])
  const tickets = computed(() => pending.value.filter(p => p.ticket).map(p => p.ticket))
  let generation = 0
  let checking: AbortController | undefined
  let recovering = false
  let expiry: ReturnType<typeof setTimeout> | undefined
  let handoff: ReturnType<typeof setTimeout> | undefined
  let confirmedHeight = 0
  let personalHeight = 0
  let personalExpiry: ReturnType<typeof setTimeout> | undefined
  let timer: ReturnType<typeof setTimeout> | undefined

  function clearBook() {
    clearTimeout(expiry)
    clearTimeout(handoff)
    handoff = undefined
    book.value = null
  }
                                                                           
                                                                          
                                                                         
  function handoffBook() {
    if (book.value && handoff === undefined) handoff = setTimeout(clearBook, 300)
  }
  function clearOrders() {
    clearTimeout(personalExpiry)
    if (pending.value.some(p => p.order)) {
      pending.value = pending.value.map(p => p.order ? { ...p, order: undefined, state: 'absent' } : p)
    }
  }
  function resetOrders() {
    generation++
    checking?.abort()
    checking = undefined
    clearTimeout(personalExpiry)
    personalHeight = 0
    clearTimeout(timer)
    timer = undefined
    pending.value = []
  }
  watch([node, pair, () => explorerStore.current], () => {
    clearBook()
    resetOrders()
    confirmedHeight = 0
    recovering = false
  }, { flush: 'sync' })
  watch(account, resetOrders, { flush: 'sync' })
  watch(connected, ready => {
    if (!ready) {
      clearBook()
      clearOrders()
      confirmedHeight = personalHeight = 0
      recovering = false
    }
  }, { flush: 'sync' })
  onScopeDispose(() => { clearBook(); resetOrders() })

  function consume(data: any, refresh?: () => void) {
    const personal = !refresh
    if (!data?.kind) {
      if ((data?.pair && data.pair !== pair.value) ||
        (data?.node && node.value !== 'auto' && data.node !== node.value)) return true
      if (Number.isSafeInteger(data?.finalized_height)) confirmedHeight = Math.max(confirmedHeight, data.finalized_height)
      if (personal) {
        if (data?.error || confirmedHeight > personalHeight) clearOrders()
      } else if (data?.error) {
        clearBook()
      } else if (confirmedHeight > (book.value?.height ?? Infinity)) {
        handoffBook()
      }
      return false
    }
    if (data.node !== node.value || data.pair !== pair.value || !connected.value) return true
    if (data.kind === 'finalized') {
      if (Number.isSafeInteger(data.base_height)) confirmedHeight = Math.max(confirmedHeight, data.base_height)
      if (personal) clearOrders()
      else handoffBook()
      return true
    }
    if (!Number.isSafeInteger(data.base_height) || data.base_height < confirmedHeight) return true
    if (personal) {
      if (data.base_height < personalHeight || data.kind !== 'snapshot') return true
      personalHeight = data.base_height
      const orders: PreviewOrder[] = data.optimistic && Array.isArray(data.order_updates) ? data.order_updates : []
      pending.value = pending.value.map(p => {
        if (!p.ticket) return p
        const order = orders.find(o => o.tx_id === p.txId)
        return { ...p, order, state: order ? 'waiting' : p.order ? 'absent' : p.state }
      })
      clearTimeout(personalExpiry)
      if (orders.length) personalExpiry = setTimeout(clearOrders, 2500)
      return true
    }
    try {
      const next = applyPreview(book.value, data)
      if (next === book.value) return true
      clearTimeout(handoff)
      handoff = undefined
      book.value = next
      recovering = false
      clearTimeout(expiry)
      if (book.value) expiry = setTimeout(clearBook, 2500)
    } catch {
      clearBook()
      if (!recovering) { recovering = true; refresh() }
    }
    return true
  }

  function scheduleReceipts() {
    if (checking) return
    clearTimeout(timer)
    const next = Math.min(...pending.value.map(p => p.nextCheck ?? Infinity))
    if (Number.isFinite(next)) timer = setTimeout(checkReceipts, Math.max(0, next - Date.now()))
  }

  async function checkReceipts() {
    timer = undefined
    if (checking) return
    const batch = new AbortController()
    checking = batch
    const start = generation
    const timeout = setTimeout(() => batch.abort(), 5000)
    const now = Date.now()
    const states = new Map<string, Pending['state']>()
    await Promise.all(pending.value.filter(p => p.nextCheck !== undefined && p.nextCheck <= now).map(async p => {
      try {
        const receipt = await fetchWalletTransactionReceipt(node.value, p.txId, batch.signal)
        if (receipt.tx_id === p.txId && Number.isSafeInteger(receipt.block_height) && (receipt.block_height ?? 0) > 0 &&
          (receipt.status === 'SUCCEED' || receipt.status === 'FAILED')) {
          states.set(p.txId, receipt.status === 'SUCCEED' ? 'confirmed' : 'failed')
          return
        }
      } catch {                                          }
      states.set(p.txId, 'unknown')
    }))
    clearTimeout(timeout)
    if (start !== generation) return
    checking = undefined
    const end = Date.now()
    pending.value = pending.value.map(p => {
      const state = states.get(p.txId)
      if (!state) return p
      const age = end - p.at
      if (state === 'unknown' && age < 60_000) return { ...p, nextCheck: end + 2000 }
                                                                            
                                                                           
      const delay = age < 90_000 ? 8000 : age < 150_000 ? 16_000 : 30_000
      const nextCheck = state === 'unknown' && age < 600_000 ? Math.min(p.at + 600_000, end + delay) : undefined
      return { ...p, state, ticket: '', order: undefined, nextCheck }
    })
    scheduleReceipts()
  }

  async function track(request: Promise<{ txId: string; previewTicket?: string }>) {
    const start = generation
    const result = await request
    if (!result) return
    const { txId, previewTicket } = result
    if (generation !== start || !previewTicket || !/^[a-f0-9]{32}$/.test(previewTicket)) return
                                                                            
                                                             
    if (explorerStore.current && explorerStore.current !== location.origin) return
    const at = Date.now()
    pending.value = [{ txId, ticket: previewTicket, state: 'waiting', at, nextCheck: at + 1500 }, ...pending.value.slice(0, 7)]
    scheduleReceipts()
  }

  function orderParams() {
    return tickets.value.length ? { optimistic: '1', preview_tickets: tickets.value } : {}
  }
  return { book, pending, tickets, orderParams, consume, track, clearBook }
}
