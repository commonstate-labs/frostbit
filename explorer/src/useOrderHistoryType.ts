import { onScopeDispose, shallowReactive, watch, type ObjectDirective, type Ref } from 'vue'
import { fetchTx } from './api'

type OrderKind = 'market' | 'limit' | 'system' | 'unavailable'
type Market = 'Order' | 'FutureOrder'
interface HistoryOrder { order_id: string; status: string; price: string }

                                                                          
                                                                              
function knownKind(order: HistoryOrder, market: Market): OrderKind | undefined {
  if (market === 'FutureOrder' && order.status === 'liquidated') return 'system'
  if (order.status === 'open') return 'limit'
  if (market === 'Order' && order.price === '0') return 'market'
}

export function useOrderHistoryType(node: Ref<string>, market: Market) {
  const cache = shallowReactive(new Map<string, OrderKind>())
  const queued = new Set<string>()
  const running = new Map<string, AbortController>()
  const observed = new Map<Element, string>()
  let observer: IntersectionObserver | undefined

  async function resolve(id: string, controller: AbortController) {
    let kind: OrderKind = 'unavailable'
    try {
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(12_000)])
      const { transaction: tx } = await fetchTx({ node: node.value, tx_id: id }, signal)
      if (tx?.tx_id === id && tx.tx_type === market && !tx.indexed_summary && typeof tx.details?.is_market === 'boolean') {
        kind = tx.details.is_market ? 'market' : 'limit'
      }
    } catch {                                                                         }
    if (controller.signal.aborted) return
    if (cache.size >= 512) cache.delete(cache.keys().next().value!)
    cache.set(id, kind)
    running.delete(id)
    drain()
  }

  function drain() {
    for (const id of queued) {
      if (running.size >= 2) break
      queued.delete(id)
      if (!node.value || running.has(id) || cache.has(id)) continue
      const controller = new AbortController()
      running.set(id, controller)
      void resolve(id, controller)
    }
  }

  function unobserve(el: Element) {
    const id = observed.get(el)
    if (id) {
      observer?.unobserve(el)
      observed.delete(el)
      queued.delete(id)
    }
  }

  function observe(el: Element, order: HistoryOrder) {
    const id = knownKind(order, market) ? undefined : order.order_id
    if (id === observed.get(el)) return
    unobserve(el)
    if (!id) return
    observed.set(el, id)
                                                                       
    if (cache.get(id) === 'unavailable') cache.delete(id)
    if (typeof IntersectionObserver === 'undefined') {
      queued.add(id)
      drain()
      return
    }
    observer ??= new IntersectionObserver(entries => {
      for (const entry of entries) {
        const txId = observed.get(entry.target)
        if (!txId) continue
        if (entry.isIntersecting) queued.add(txId)
        else queued.delete(txId)
      }
      drain()
    })
    observer.observe(el)
  }

  function reset() {
    observer?.disconnect()
    observer = undefined
    observed.clear()
    queued.clear()
    for (const controller of running.values()) controller.abort()
    running.clear()
    cache.clear()
  }
  watch(node, reset, { flush: 'sync' })
  onScopeDispose(reset)

  const vOrderType: ObjectDirective<HTMLElement, HistoryOrder> = {
    mounted: (el, { value }) => observe(el, value),
    updated: (el, { value }) => observe(el, value),
    unmounted: unobserve,
  }
  function orderKind(order: HistoryOrder) {
    return knownKind(order, market) ?? cache.get(order.order_id) ?? 'loading'
  }
  return { orderKind, vOrderType }
}
