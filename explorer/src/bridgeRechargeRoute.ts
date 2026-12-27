import { FB_ASSET_ID, isAssetID } from '../../shared/assetMetadata.mjs'

export const SUPPORTED_BRIDGE_CHAINS = ['BTC', 'ETH', 'BNB', 'BASE', 'ARB', 'TRX'] as const
export type SupportedBridgeChain = typeof SUPPORTED_BRIDGE_CHAINS[number]
const BRIDGE_CHAIN_SET = new Set<string>(SUPPORTED_BRIDGE_CHAINS)

export type DepositStatusQuery =
  | { mode: 'empty'; node: string }
  | { mode: 'chain'; chain: SupportedBridgeChain; node: string }
  | { mode: 'request'; requestId: string; node: string }
  | { mode: 'tx'; chain: SupportedBridgeChain; txHash: string; eventIndex?: number; vout?: number; node: string }
  | { mode: 'invalid'; node: string }

function parseCanonicalUint32Param(raw: string | null): number | undefined | 'invalid' {
  if (raw === null || raw === '') return undefined
  if (!/^(?:0|[1-9]\d*)$/.test(raw)) return 'invalid'
  const num = Number(raw)
  return Number.isSafeInteger(num) && num >= 0 && num <= 0xffffffff ? num : 'invalid'
}

function normalizeBridgeChainParam(raw: string | null): SupportedBridgeChain | '' {
  const upper = (raw || '').trim().toUpperCase()
  return BRIDGE_CHAIN_SET.has(upper) ? (upper as SupportedBridgeChain) : ''
}

function canonicalDepositTxParam(chain: SupportedBridgeChain, raw: string | null): string {
  const trimmed = (raw || '').trim()
  if (!/^(?:0[xX])?[0-9a-fA-F]{64}$/.test(trimmed)) return ''
  const hex = trimmed.replace(/^0x/i, '').toLowerCase()
  return chain === 'BTC' || chain === 'TRX' ? hex : `0x${hex}`
}

                                                                                
export function isBridgeAssetRouteID(assetId: string): boolean {
  return isAssetID(assetId) && assetId !== FB_ASSET_ID
}

export function bridgeRechargeHash(assetId: string): string {
  return '/bridge/recharge/' + assetId
}

export function bridgeWithdrawHash(assetId: string): string {
  return '/bridge/withdraw/' + assetId
}

export function isBridgeDepositStatusRoute(route: string): boolean {
  const clean = String(route || '').replace(/^(?:\/#|#|\/)/, '').split(/[?#]/)[0]
  return clean === 'bridge/deposit'
}

export function parseDepositStatusQuery(route: string): DepositStatusQuery {
  const qIdx = String(route || '').indexOf('?')
  const params = new URLSearchParams(qIdx >= 0 ? route.slice(qIdx + 1).split('#')[0] : '')
  const node = (params.get('node') || '').trim()
  const requestId = (params.get('request_id') || '').trim()
  const rawChain = params.get('chain')
  const rawTx = params.get('tx')
  const rawIdx = params.get('idx')
  const rawVout = params.get('vout')
  if (requestId) {
    if (requestId.length > 256 || /[\s<>'"]/.test(requestId) || rawTx !== null || rawIdx !== null || rawVout !== null) {
      return { mode: 'invalid', node }
    }
    return { mode: 'request', requestId, node }
  }
  if (rawTx !== null && rawTx !== '') {
    const chain = normalizeBridgeChainParam(rawChain)
    const txHash = chain ? canonicalDepositTxParam(chain, rawTx) : ''
    if (!chain || !txHash) return { mode: 'invalid', node }
    if (chain === 'BTC') {
      if (rawIdx !== null && rawIdx !== '') return { mode: 'invalid', node }
      const vout = parseCanonicalUint32Param(rawVout)
      if (vout === 'invalid') return { mode: 'invalid', node }
      return { mode: 'tx', chain, txHash, vout, node }
    }
    if (rawVout !== null && rawVout !== '') return { mode: 'invalid', node }
    const eventIndex = parseCanonicalUint32Param(rawIdx)
    if (eventIndex === 'invalid') return { mode: 'invalid', node }
    return { mode: 'tx', chain, txHash, eventIndex, node }
  }
  if (rawChain !== null && rawChain !== '') {
    const chain = normalizeBridgeChainParam(rawChain)
    return chain ? { mode: 'chain', chain, node } : { mode: 'invalid', node }
  }
  if ((rawIdx !== null && rawIdx !== '') || (rawVout !== null && rawVout !== '')) return { mode: 'invalid', node }
  return { mode: 'empty', node }
}

export function bridgeDepositStatusHref(params: {
  requestId?: string
  chain?: string
  nativeTxHash?: string
  depositEventIndex?: number
  nativeVout?: number
  node?: string
} = {}): string {
  const q = new URLSearchParams()
  const requestId = (params.requestId || '').trim()
  const chain = normalizeBridgeChainParam(params.chain || '')
  if (requestId) {
    q.set('request_id', requestId)
  } else if (chain && params.nativeTxHash) {
    const txHash = canonicalDepositTxParam(chain, params.nativeTxHash)
    if (txHash) {
      q.set('chain', chain)
      q.set('tx', txHash)
      if (chain === 'BTC' && Number.isSafeInteger(params.nativeVout) && params.nativeVout! >= 0) q.set('vout', String(params.nativeVout))
      if (chain !== 'BTC' && Number.isSafeInteger(params.depositEventIndex) && params.depositEventIndex! >= 0) q.set('idx', String(params.depositEventIndex))
    } else {
      q.set('chain', chain)
    }
  } else if (chain) {
    q.set('chain', chain)
  }
  const node = (params.node || '').trim()
  if (node && node !== 'auto') q.set('node', node)
  const qs = q.toString()
  return qs ? `/bridge/deposit?${qs}` : '/bridge/deposit'
}

export function readBridgeAssetRoute(route: string): { mode: 'recharge' | 'withdraw'; assetId: string } | undefined {
  const clean = String(route || '').replace(/^(?:\/#|#|\/)/, '').split(/[?#]/)[0]
  const [page, mode, assetId, ...extra] = clean.split('/')
  if (page === 'bridge' && (mode === 'recharge' || mode === 'withdraw') && assetId && !extra.length && isBridgeAssetRouteID(assetId)) {
    return { mode, assetId }
  }
}
