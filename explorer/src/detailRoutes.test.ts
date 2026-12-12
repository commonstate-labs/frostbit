import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, describe, expect, it } from 'vitest'
import { detailRouteHref, detailRouteUrl, isValidTxId, normalizeTxId, parseDetailRoute, recordRouteTrail, resolveDetailBackHash, setDetailNodeContext } from './detailRoutes'

afterEach(() => setDetailNodeContext(''))
describe('independent detail URLs', () => {
  it('supports six exact-object routes and the existing transaction alias', () => {
    for (const [kind, id] of [['tx', `0x${'ab'.repeat(32)}`], ['block', '123'], ['address', '0x24573062478bc223e69a305387a7af4b486261c0'], ['recharge', 'request-1'], ['withdraw', 'withdraw-1'], ['migration', 'ETH_1_2'], ['withdraw-part', 'btc-part-1']] as const) {
      const href = detailRouteHref(kind, id, 'host:19000')
      expect(parseDetailRoute(href)).toEqual({ kind, id, node: 'host:19000', valid: true })
    }
    expect(parseDetailRoute(`#search/tx/0x${'ab'.repeat(32)}`)?.valid).toBe(true)
  })
  it('keeps invalid detail URLs in a bounded error page instead of mounting a parent', () => {
    for (const hash of ['#tx/bad', '#block/9007199254740993', '#recharge/a/b', '#address/%ZZ', '#withdraw/%2fetc', '#migration/' + 'a'.repeat(257)]) {
      expect(parseDetailRoute(hash)?.valid).toBe(false)
    }
    expect(parseDetailRoute('#trading')).toBeNull()
    expect(parseDetailRoute('#search')).toBeNull()
  })
  it('includes explicit nodes in shareable links while omitting auto', () => {
    setDetailNodeContext('host:19000')
    expect(detailRouteHref('block', '12')).toBe('#block/12?node=host%3A19000')
    setDetailNodeContext('auto')
    expect(detailRouteHref('tx', `0x${'ab'.repeat(32)}`)).toBe(`#tx/0x${'ab'.repeat(32)}`)
    expect(detailRouteHref('block', '12', 'auto')).toBe('#block/12')
    expect(parseDetailRoute(`#tx/0x${'ab'.repeat(32)}?node=auto`)).toEqual({ kind: 'tx', id: `0x${'ab'.repeat(32)}`, node: 'auto', valid: true })
  })
  it('keeps holder links on exact AssetIDs for native, issued and bridge assets', () => {
    for (const id of [FB_ASSET_ID, `0x${'ab'.repeat(32)}`, `0x000000000000000000000038${'cd'.repeat(20)}`]) {
      const href = detailRouteHref('holders', id, 'host:19000')
      expect(href).toBe(`#holders/${id}?node=host%3A19000`)
      expect(parseDetailRoute(href)).toEqual({ kind: 'holders', id, node: 'host:19000', valid: true })
    }
    expect(parseDetailRoute('#asset/FB')?.valid).toBe(false)
    expect(parseDetailRoute('#holders/%2Fetc')?.valid).toBe(false)
  })
  it('normalizes tx ids and tracks a bounded, cycle-free detail return trail', () => {
    const raw = 'AB'.repeat(32)
    expect(normalizeTxId(`  ${raw} `)).toBe(`0x${'ab'.repeat(32)}`)
    expect(normalizeTxId('bad-id')).toBe('bad-id')
    expect(isValidTxId(`0x${'ab'.repeat(32)}`)).toBe(true)
    expect(isValidTxId('bad-id')).toBe(false)

    let trail = recordRouteTrail([], '#assets')
    trail = recordRouteTrail(trail, `#asset/${FB_ASSET_ID}?node=n1`)
                                                                                       
    trail = recordRouteTrail(trail, `#asset/${FB_ASSET_ID}?node=n2`)
    expect(trail).toEqual(['#assets', `#asset/${FB_ASSET_ID}?node=n2`])
    expect(resolveDetailBackHash(trail, '#search')).toBe('#assets')

                                                                       
    trail = recordRouteTrail(trail, '#block/12')
    trail = recordRouteTrail(trail, '#address/0x24573062478bc223e69a305387a7af4b486261c0')
    expect(resolveDetailBackHash(trail, '#search')).toBe('#block/12')
    trail = recordRouteTrail(trail, '#block/12')
    expect(trail).toEqual(['#assets', `#asset/${FB_ASSET_ID}?node=n2`, '#block/12'])
    expect(resolveDetailBackHash(trail, '#search')).toBe(`#asset/${FB_ASSET_ID}?node=n2`)

                                                                                
    expect(resolveDetailBackHash([`#tx/0x${'ab'.repeat(32)}`], '#search')).toBe('#search')
    let capped: string[] = []
    for (let i = 1; i <= 5; i++) capped = recordRouteTrail(capped, `#block/${i}`, 3)
    expect(capped).toEqual(['#block/3', '#block/4', '#block/5'])
  })

  it('builds absolute shareable detail URLs with normalized tx ids, stripped page query, and explicit-only node params', () => {
    const rawTx = 'AB'.repeat(32)
    const lowerTx = `0x${'ab'.repeat(32)}`
    const loc = { origin: 'https://frostbit.io', pathname: '/', href: 'https://frostbit.io/?utm=1#trading' }
    expect(detailRouteUrl('tx', rawTx, 'auto', loc)).toBe(`https://frostbit.io/#tx/${lowerTx}`)
    expect(detailRouteUrl('tx', lowerTx, '192.168.1.34:6000', loc)).toBe(`https://frostbit.io/#tx/${lowerTx}?node=192.168.1.34%3A6000`)
    expect(detailRouteUrl('tx', 'not-a-tx', 'auto', loc)).toBe('')
    setDetailNodeContext('auto')
    expect(detailRouteUrl('tx', lowerTx, undefined, loc)).toBe(`https://frostbit.io/#tx/${lowerTx}`)
  })
})
