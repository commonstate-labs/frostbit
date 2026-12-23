import type { MarketListedAsset, TokenInfo } from './api'
import { assetDisplayLabel, shortAssetID } from './assetMetadata'

export function marketAssetIdentity(address: string, token: TokenInfo | undefined, list: ReadonlyMap<string, MarketListedAsset> | null, english: boolean) {
  const listed = list?.get(address)
  const name = listed?.label || token?.icon_asset || token?.symbol || token?.name || assetDisplayLabel(address) || shortAssetID(address)
  if (listed) {
    const bridged = token?.type === 'bridged' || token?.type === 'TOKEN_BRIDGED'
    const origin = listed.source + (bridged ? (english ? ' bridge' : ' 跨链') : '')
    return { name, source: origin + (english ? ' · Listed' : ' · 已收录'), verified: true }
  }
  if (token?.type === 'oracle') {
    return { name, source: english ? 'Oracle · Perp' : '预言机永续 · 已上线', verified: true }
  }
  const native = token?.type === 'native' || token?.type === 'TOKEN_NATIVE'
  const origin = native ? 'Frostbit' : token?.native_chain?.toUpperCase()
  const status = list ? (english ? 'Issuer unverified' : '发行方未核验') : (english ? 'Verification unavailable' : '核验信息暂缺')
  return { name, source: [origin, status, shortAssetID(address)].filter(Boolean).join(' · '), verified: false }
}
