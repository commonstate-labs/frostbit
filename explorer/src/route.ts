import { DETAIL_KINDS } from './detailRoutes'
import { VALID_TABS } from './pageTitle'

export const ROUTE_CHANGE_EVENT = 'dex:routechange'

const SINGLE_SUB_TABS = new Set(['miner_status', 'campaigns', 'docs_center', 'protocol'])

function hasUnsafeSegment(segments: string[]): boolean {
  return segments.some(seg => !seg || seg === '.' || seg === '..')
}

export function isSpaRoutePath(pathname: string): boolean {
  if (!pathname.startsWith('/') || pathname.endsWith('/') || pathname.includes('//') || pathname.includes('\\') || pathname.includes('\0')) {
    return false
  }
  const rest = pathname.slice(1)
  const slash = rest.indexOf('/')
  const first = slash === -1 ? rest : rest.slice(0, slash)
  if (!first || first === '.' || first === '..') return false
  if (slash === -1) return VALID_TABS.has(first as never)
  const segs = rest.slice(slash + 1).split('/')
  if (hasUnsafeSegment(segs)) return false
  if (SINGLE_SUB_TABS.has(first)) return segs.length === 1
  if (DETAIL_KINDS.has(first as never)) return segs.length === 1
  if (first === 'bridge') return (segs.length === 1 && segs[0] === 'deposit') || (segs.length === 2 && (segs[0] === 'recharge' || segs[0] === 'withdraw'))
  if (first === 'dkg') return segs.length === 2
  if (first === 'search') return segs.length === 2 && segs[0] === 'tx'
  return false
}

export function normalizeSpaRoute(raw: string): string {
  const trimmed = String(raw || '').trim()
  if (!trimmed) return '/'
  const stripped = trimmed.startsWith('/#')
    ? trimmed.slice(2)
    : trimmed.startsWith('#') || trimmed.startsWith('/')
      ? trimmed.slice(1)
      : trimmed
  const qIdx = stripped.indexOf('?')
  let pathPart = qIdx >= 0 ? stripped.slice(0, qIdx) : stripped
  const query = qIdx >= 0 ? stripped.slice(qIdx) : ''
  if (pathPart.length > 1 && pathPart.endsWith('/')) pathPart = pathPart.slice(0, -1)
  return '/' + pathPart + query
}

function parseLegacyHashRoute(hash: string, outerSearch = ''): string | null {
  if (!hash || !hash.startsWith('#') || hash === '#') return null
  const raw = hash.slice(1)
  const qIdx = raw.indexOf('?')
  const pathPart = qIdx >= 0 ? raw.slice(0, qIdx) : raw
  const hashQuery = qIdx >= 0 ? raw.slice(qIdx + 1) : ''
  const candidate = '/' + pathPart
  if (!isSpaRoutePath(candidate)) return null
  const params = new URLSearchParams(outerSearch.startsWith('?') ? outerSearch.slice(1) : outerSearch)
  for (const [k, v] of new URLSearchParams(hashQuery).entries()) params.set(k, v)
  const qs = params.toString()
  return qs ? `${candidate}?${qs}` : candidate
}

export function currentRoutePath(loc: Pick<Location, 'pathname' | 'search' | 'hash'> = window.location): string {
  const pathname = loc.pathname || '/'
  if ((pathname === '/' || pathname === '/index.html') && loc.hash) {
    const legacy = parseLegacyHashRoute(loc.hash, loc.search)
    if (legacy) return legacy
  }
  return pathname + (loc.search || '')
}

export function migrateLegacyHashRoute(win: Pick<Window, 'location' | 'history'> = window): string | null {
  const pathname = win.location.pathname || '/'
  if (pathname !== '/' && pathname !== '/index.html') return null
  const target = parseLegacyHashRoute(win.location.hash, win.location.search)
  if (!target) return null
  win.history.replaceState(null, '', target)
  return target
}

export function navigateTo(raw: string, opts?: { replace?: boolean; notify?: boolean }): void {
  const target = normalizeSpaRoute(raw)
  const current = (window.location.pathname || '/') + (window.location.search || '')
  if (target === current && !window.location.hash) return
  window.history[opts?.replace ? 'replaceState' : 'pushState'](null, '', target)
  if (opts?.notify !== false) window.dispatchEvent(new Event(ROUTE_CHANGE_EVENT))
}

export function onRouteChange(handler: () => void): () => void {
  window.addEventListener('popstate', handler)
  window.addEventListener('hashchange', handler)
  window.addEventListener(ROUTE_CHANGE_EVENT, handler)
  return () => {
    window.removeEventListener('popstate', handler)
    window.removeEventListener('hashchange', handler)
    window.removeEventListener(ROUTE_CHANGE_EVENT, handler)
  }
}

export function handleSpaLinkClick(event: MouseEvent): void {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const target = event.target instanceof Element ? event.target : (event.target as Node | null)?.parentElement
  const anchor = target?.closest<HTMLAnchorElement>('a[href]')
  if (!anchor || anchor.hasAttribute('download')) return
  const targetAttr = anchor.getAttribute('target')
  if (targetAttr && targetAttr !== '_self') return
  const href = anchor.getAttribute('href') || ''
  if (!href.startsWith('/') || href.startsWith('//')) return
  let url: URL
  try { url = new URL(href, window.location.href) } catch { return }
  if (url.origin !== window.location.origin || !isSpaRoutePath(url.pathname)) return
  event.preventDefault()
  navigateTo(url.pathname + url.search)
}
