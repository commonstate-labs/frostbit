// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { currentRoutePath, handleSpaLinkClick, isSpaRoutePath, migrateLegacyHashRoute, navigateTo, normalizeSpaRoute } from './route'
import { detailRouteHref, detailRouteUrl } from './detailRoutes'

describe('History SPA routing helpers', () => {
  beforeEach(() => {
    history.replaceState(null, '', '/')
  })

  afterEach(() => {
    history.replaceState(null, '', '/')
    vi.restoreAllMocks()
  })

  it('matches backend SPA allowlist strictly including /assets vs /assets/*', () => {
    for (const ok of [
      '/overview', '/trading', '/assets', '/protocol', '/protocol/oracle',
      '/docs_center', '/docs_center/wallet-setup', '/dkg', '/dkg/btc/1',
      '/bridge', '/bridge/deposit', '/bridge/recharge/ETH.USDT', '/bridge/withdraw/BTC',
      '/search', '/search/tx/0xabc', '/miner_status/0xabc', '/campaigns/genesis',
      '/tx/0xabc', '/asset/ETH.DAI', '/holders/ETH.DAI', '/address/0xabc',
    ]) expect(isSpaRoutePath(ok), ok).toBe(true)

    for (const bad of [
      '/', '/assets/', '/assets/app.js', '/api/status', '/docs', '/docs/', '/docs/wallet-setup/',
      '/zh/docs/', '/trading/', '/trading/extra', '//trading', '/tx', '/tx/a/b', '/tx/..',
      '/bridge/invalid/BTC', '/bridge/deposit/extra', '/dkg/btc', '/search/other/1', '/docs_center/a/b', '/missing.js',
    ]) expect(isSpaRoutePath(bad), bad).toBe(false)
  })

  it('normalizes prefixes once and never turns //trading into /trading', () => {
    expect(normalizeSpaRoute('#trading')).toBe('/trading')
    expect(normalizeSpaRoute('/#protocol/oracle')).toBe('/protocol/oracle')
    expect(normalizeSpaRoute('/bridge/recharge/ETH.USDT')).toBe('/bridge/recharge/ETH.USDT')
    expect(normalizeSpaRoute('/trading/')).toBe('/trading')
    expect(normalizeSpaRoute('//trading')).toBe('//trading')
    expect(normalizeSpaRoute('')).toBe('/')
  })

  it('migrates legacy root hash routes without touching static docs anchors', () => {
    history.replaceState(null, '', '/#docs_center/wallet-setup')
    expect(migrateLegacyHashRoute()).toBe('/docs_center/wallet-setup')
    expect(location.pathname + location.search + location.hash).toBe('/docs_center/wallet-setup')

    const tx = '0x' + 'a'.repeat(64)
    history.replaceState(null, '', `/?foo=1#${'tx/' + tx}?node=n1`)
    expect(migrateLegacyHashRoute()).toBe(`/tx/${tx}?foo=1&node=n1`)
    expect(location.pathname + location.search + location.hash).toBe(`/tx/${tx}?foo=1&node=n1`)

    history.replaceState(null, '', '/#assets')
    expect(migrateLegacyHashRoute()).toBe('/assets')
    expect(location.pathname + location.hash).toBe('/assets')

    history.replaceState(null, '', '/#miner_status/0xabc?tx_id=0xdef')
    expect(migrateLegacyHashRoute()).toBe('/miner_status/0xabc?tx_id=0xdef')

    history.replaceState(null, '', '/docs/wallet-setup/#heading')
    expect(migrateLegacyHashRoute()).toBeNull()
    expect(location.pathname + location.hash).toBe('/docs/wallet-setup/#heading')

    history.replaceState(null, '', '/trading#section')
    expect(migrateLegacyHashRoute()).toBeNull()
    expect(location.pathname + location.hash).toBe('/trading#section')
  })

  it('generates root-relative detailRouteUrl regardless of current nested path', () => {
    const tx = '0x' + 'b'.repeat(64)
    history.replaceState(null, '', '/trading')
    expect(detailRouteHref('tx', tx, 'n1')).toBe(`/tx/${tx}?node=n1`)
    expect(detailRouteUrl('tx', tx, 'n1', { origin: 'https://frostbit.io', pathname: '/trading', href: 'https://frostbit.io/trading' }))
      .toBe(`https://frostbit.io/tx/${tx}?node=n1`)
  })

  it('deduplicates redundant navigateTo calls and intercepts only internal SPA links', () => {
    const pushSpy = vi.spyOn(history, 'pushState')
    navigateTo('/trading')
    navigateTo('/trading')
    expect(pushSpy).toHaveBeenCalledTimes(1)
    expect(currentRoutePath()).toBe('/trading')

    const makeClick = (href: string, init: MouseEventInit = {}) => {
      const a = document.createElement('a')
      a.setAttribute('href', href)
      document.body.append(a)
      const ev = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init })
      let intercepted = false
      a.addEventListener('click', (e) => {
        handleSpaLinkClick(e)
        intercepted = e.defaultPrevented
        e.preventDefault()                                                                   
      })
      a.dispatchEvent(ev)
      a.remove()
      return intercepted
    }

    expect(makeClick('/protocol/oracle')).toBe(true)
    expect(location.pathname).toBe('/protocol/oracle')

    expect(makeClick('/docs/wallet-setup/')).toBe(false)
    expect(location.pathname).toBe('/protocol/oracle')

    expect(makeClick('/bridge', { ctrlKey: true })).toBe(false)
  })
})
