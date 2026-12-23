import { reactive } from 'vue'
import { normalizeTxId, parseDetailRoute } from './detailRoutes'

export interface TxModalState {
  open: boolean
  txId: string
  node: string
}

export const txModal = reactive<TxModalState>({ open: false, txId: '', node: '' })

export function openTxModal(txId: string, node = '') {
  const id = normalizeTxId(txId)
  if (!id) return
  txModal.txId = id
  txModal.node = node.trim()
  txModal.open = true
}

export function closeTxModal() {
  txModal.open = false
  txModal.txId = ''
  txModal.node = ''
}

export function handleTxLinkClick(event: MouseEvent) {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const target = event.target instanceof Element ? event.target : (event.target as Node | null)?.parentElement
  const anchor = target?.closest<HTMLAnchorElement>('a[href]')
  if (!anchor || anchor.hasAttribute('data-tx-standalone') || anchor.hasAttribute('download')) return
  const targetAttr = anchor.getAttribute('target')
  if (targetAttr && targetAttr !== '_self') return
  const href = anchor.getAttribute('href') || ''
  if (!href.startsWith('#') && !(href.startsWith('/') && !href.startsWith('//'))) return
  const route = parseDetailRoute(href)
  if (!route || route.kind !== 'tx' || !route.valid) return
  event.preventDefault()
  event.stopPropagation()
  openTxModal(route.id, route.node)
}
