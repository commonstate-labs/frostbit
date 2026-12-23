import { FB_ASSET_ID, isAssetID } from '../../shared/assetMetadata.mjs'

                                                                                
export function isBridgeAssetRouteID(assetId: string): boolean {
  return isAssetID(assetId) && assetId !== FB_ASSET_ID
}

export function bridgeRechargeHash(assetId: string): string {
  return '/bridge/recharge/' + assetId
}

export function bridgeWithdrawHash(assetId: string): string {
  return '/bridge/withdraw/' + assetId
}

export function readBridgeAssetRoute(route: string): { mode: 'recharge' | 'withdraw'; assetId: string } | undefined {
  const clean = String(route || '').replace(/^(?:\/#|#|\/)/, '').split(/[?#]/)[0]
  const [page, mode, assetId, ...extra] = clean.split('/')
  if (page === 'bridge' && (mode === 'recharge' || mode === 'withdraw') && assetId && !extra.length && isBridgeAssetRouteID(assetId)) {
    return { mode, assetId }
  }
}
