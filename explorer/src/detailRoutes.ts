import { isAssetID } from '../../shared/assetMetadata.mjs'
import { navigateTo, normalizeSpaRoute } from './route'

export type DetailKind = 'tx' | 'block' | 'address' | 'recharge' | 'withdraw' | 'migration' | 'withdraw-part' | 'holders' | 'asset'
export interface DetailRoute { kind: DetailKind; id: string; node: string; valid: boolean }

export const DETAIL_KINDS: ReadonlySet<DetailKind> = new Set<DetailKind>(['tx', 'block', 'address', 'recharge', 'withdraw', 'migration', 'withdraw-part', 'holders', 'asset'])
let contextNode = ''
export function setDetailNodeContext(node: string) { contextNode = node }

function validID(kind: DetailKind, id: string): boolean {
  if (kind === 'asset' || kind === 'holders') return isAssetID(id)
  if (kind === 'tx') return isValidTxId(id)
  if (!/^[a-z0-9_.:-]{1,256}$/i.test(id)) return false
  if (kind === 'block' && /^\d+$/.test(id)) return Number.isSafeInteger(Number(id))
  return true
}

export function isValidTxId(id: string): boolean {
  return /^0x[0-9a-f]{64}$/i.test(id)
}

export function normalizeTxId(txId: string): string {
  const trimmed = txId.trim()
  if (!trimmed) return ''
  return /^(?:0x)?[0-9a-f]{64}$/i.test(trimmed) ? '0x' + trimmed.replace(/^0x/i, '').toLowerCase() : trimmed
}

function routeIdentity(hash: string): string {
  const detail = parseDetailRoute(hash)
  return detail ? `detail:${detail.kind}:${detail.id.toLowerCase()}` : `hash:${hash}`
}

export function recordRouteTrail(trail: readonly string[], rawRoute: string, max = 32): string[] {
  const trimmed = rawRoute.trim()
  if (!trimmed) return [...trail]
  const next = normalizeSpaRoute(trimmed)
  if (!trail.length) return [next]
  const id = routeIdentity(next)
  for (let i = trail.length - 1; i >= 0; i--) {
    if (routeIdentity(trail[i]!) === id) return [...trail.slice(0, i), next]
  }
  return trail.length >= max ? [...trail.slice(trail.length - max + 1), next] : [...trail, next]
}

export function resolveDetailBackHash(trail: readonly string[], fallbackParentHash: string): string {
  return trail.length >= 2 ? trail[trail.length - 2]! : fallbackParentHash
}

export function parseDetailRoute(route: string): DetailRoute | null {
  const raw = route.replace(/^(?:\/#|#|\/)/, '').replace(/^search\/tx\//, 'tx/')
  const [path, query = ''] = raw.split('?')
  const [prefix, encoded = '', ...extra] = path.split('/')
  if (!DETAIL_KINDS.has(prefix as DetailKind)) return null
  const kind = prefix as DetailKind
  let id = ''
  try { id = decodeURIComponent(encoded) } catch {                                                   }
  return { kind, id, node: new URLSearchParams(query).get('node') || '', valid: extra.length === 0 && validID(kind, id) }
}

export function detailRouteHref(kind: DetailKind, id: string, node = contextNode): string {
  const query = node && node !== 'auto' ? `?${new URLSearchParams({ node })}` : ''
  return `/${kind}/${encodeURIComponent(id)}${query}`
}

export function detailRouteUrl(kind: DetailKind, id: string, node = contextNode, loc?: Pick<Location, 'origin' | 'pathname' | 'href'>): string {
  const resolvedId = kind === 'tx' ? normalizeTxId(id) : id
  if (!validID(kind, resolvedId)) return ''
  const href = detailRouteHref(kind, resolvedId, node)
  const current = loc ?? (typeof window !== 'undefined' ? window.location : undefined)
  if (!current) return href
  if (current.origin && current.origin !== 'null') return `${current.origin}${href}`
  try { return new URL(href, current.href).href } catch { return href }
}

export function navigateToDetail(kind: DetailKind, id: string, node = contextNode) {
  navigateTo(detailRouteHref(kind, id, node))
}
