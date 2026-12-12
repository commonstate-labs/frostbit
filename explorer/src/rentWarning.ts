import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import type { AccountInfo } from './types'

export const DEFAULT_RENT_EXEMPT_MIN_RAW = 1_000_000_000n                      
export const DEFAULT_RENT_PER_BLOCK_RAW = 100n
export const DEFAULT_ACTIVATION_FEE_RAW = 1_000_000n           
export const APPROX_BLOCK_SECONDS = 5

export type RentBannerKind = 'exempt' | 'exempt_by_asset' | 'renting' | 'needs_funding' | 'deferred' | 'sweeping' | 'low_fb'

export interface RentBanner {
  kind: RentBannerKind
  severity: 'ok' | 'warn' | 'danger'
  nominalFbRaw: bigint
  exemptMinRaw: bigint
  blocksRemaining?: number
  approxHours?: number
  exemptAsset?: string
  exemptAssetTotalRaw?: bigint
  exemptAssetMinRaw?: bigint
  requiredFundingRaw?: bigint
}

export interface RentImpactWarning {
  severity: 'warn' | 'danger'
  reason: 'drop_below_exempt' | 'already_renting' | 'lose_exempt_asset'
  projectedNominalFbRaw: bigint
  exemptMinRaw: bigint
  approxBlocks?: bigint
  approxHours?: number
  exemptAsset?: string
}

function parseRaw(value?: string | number | bigint | null): bigint {
  if (typeof value === 'bigint') return value < 0n ? 0n : value
  if (typeof value === 'number') return Number.isFinite(value) && value > 0 ? BigInt(Math.floor(value)) : 0n
  const s = String(value ?? '').trim()
  if (!/^\d+$/.test(s)) return 0n
  return BigInt(s)
}

export function isFbAsset(tokenAddress: string): boolean {
  const s = (tokenAddress || '').trim()
  return s === FB_ASSET_ID || s.toUpperCase() === 'FB'
}

export function isExemptByGenesisAsset(account?: AccountInfo | null): boolean {
  const rs = account?.rent_status
  if (!rs?.exempt_asset) return false
  const min = parseRaw(rs.exempt_asset_min)
  return min > 0n && parseRaw(rs.exempt_asset_total) >= min
}

export function accountNominalFbRaw(account?: AccountInfo | null): bigint {
  if (!account) return 0n
  if (account.rent_status?.nominal_fb) return parseRaw(account.rent_status.nominal_fb)
  if (account.total_fb_asset) return parseRaw(account.total_fb_asset)
  return parseRaw(account.balances?.[FB_ASSET_ID]?.balance)
}

function approxHoursFromBlocks(blocks: bigint | number | undefined): number | undefined {
  if (blocks === undefined) return undefined
  const n = typeof blocks === 'bigint' ? Number(blocks) : blocks
  if (!Number.isFinite(n) || n <= 0) return 0
  return Math.max(0, Math.round((n * APPROX_BLOCK_SECONDS / 3600) * 10) / 10)
}

export function evaluateAccountRentBanner(account?: AccountInfo | null): RentBanner | null {
  if (!account || account.account_kind === 'protocol') return null
  const rs = account.rent_status
  if (rs && !rs.managed) return null
  const exemptMinRaw = rs?.exempt_min ? parseRaw(rs.exempt_min) : DEFAULT_RENT_EXEMPT_MIN_RAW
  const nominalFbRaw = accountNominalFbRaw(account)
  const exemptByAsset = isExemptByGenesisAsset(account)

  if (rs) {
    const state = (rs.state || '').toLowerCase()
    const blocksRemaining = typeof rs.blocks_remaining === 'number' && rs.blocks_remaining >= 0 ? rs.blocks_remaining : undefined
    if (state === 'exempt') {
      return {
        kind: exemptByAsset && nominalFbRaw < exemptMinRaw ? 'exempt_by_asset' : 'exempt',
        severity: 'ok',
        nominalFbRaw,
        exemptMinRaw,
        exemptAsset: exemptByAsset ? rs.exempt_asset : undefined,
        exemptAssetTotalRaw: exemptByAsset ? parseRaw(rs.exempt_asset_total) : undefined,
        exemptAssetMinRaw: exemptByAsset ? parseRaw(rs.exempt_asset_min) : undefined,
      }
    }
    if (state === 'sweeping' || state === 'needs_funding') {
      return {
        kind: state as RentBannerKind,
        severity: 'danger',
        nominalFbRaw,
        exemptMinRaw,
        blocksRemaining,
        approxHours: approxHoursFromBlocks(blocksRemaining),
        requiredFundingRaw: parseRaw(rs.required_funding_fb),
      }
    }
    if (state === 'renting' || state === 'deferred') {
      const danger = blocksRemaining !== undefined && blocksRemaining <= 17280           
      return {
        kind: state as RentBannerKind,
        severity: danger ? 'danger' : 'warn',
        nominalFbRaw,
        exemptMinRaw,
        blocksRemaining,
        approxHours: approxHoursFromBlocks(blocksRemaining),
      }
    }
  }

  if (nominalFbRaw >= exemptMinRaw) {
    return { kind: 'exempt', severity: 'ok', nominalFbRaw, exemptMinRaw }
  }
  const rentPerBlock = rs?.rent_per_block ? parseRaw(rs.rent_per_block) : DEFAULT_RENT_PER_BLOCK_RAW
  const estBlocks = rentPerBlock > 0n ? Number(nominalFbRaw / rentPerBlock) : undefined
  return {
    kind: 'low_fb',
    severity: nominalFbRaw === 0n ? 'danger' : 'warn',
    nominalFbRaw,
    exemptMinRaw,
    blocksRemaining: estBlocks,
    approxHours: approxHoursFromBlocks(estBlocks),
  }
}

export function evaluateTransferRentImpact(params: {
  account?: AccountInfo | null
  tokenAddress: string
  sendAmountRaw: bigint
  runtimeFeeRaw?: bigint
  activationFeeRaw?: bigint
}): RentImpactWarning | null {
  const { account, tokenAddress, sendAmountRaw } = params
  if (!account || account.account_kind === 'protocol') return null
  const rs = account.rent_status
  if (rs && !rs.managed) return null

  const exemptMinRaw = rs?.exempt_min ? parseRaw(rs.exempt_min) : DEFAULT_RENT_EXEMPT_MIN_RAW
  const rentPerBlock = rs?.rent_per_block ? parseRaw(rs.rent_per_block) : DEFAULT_RENT_PER_BLOCK_RAW
  const currentNominalFb = accountNominalFbRaw(account)
  const runtimeFee = params.runtimeFeeRaw ?? 0n
  const activationFee = params.activationFeeRaw ?? 0n
  const sendingFb = isFbAsset(tokenAddress)
  const fbOut = (sendingFb ? sendAmountRaw : 0n) + runtimeFee + activationFee
  const projectedNominalFb = currentNominalFb > fbOut ? currentNominalFb - fbOut : 0n

                                                                   
  const exemptAsset = rs?.exempt_asset
  const exemptMinAsset = parseRaw(rs?.exempt_asset_min)
  const exemptTotalAsset = parseRaw(rs?.exempt_asset_total)
  const hadExemptAsset = Boolean(exemptAsset && exemptMinAsset > 0n && exemptTotalAsset >= exemptMinAsset)
  const movingExemptAsset = hadExemptAsset && exemptAsset === tokenAddress && sendAmountRaw > 0n
  const keepsExemptAsset = hadExemptAsset && (!movingExemptAsset || (exemptTotalAsset > sendAmountRaw && exemptTotalAsset - sendAmountRaw >= exemptMinAsset))

  if (keepsExemptAsset) return null

  const approxBlocks = rentPerBlock > 0n ? projectedNominalFb / rentPerBlock : 0n
  const approxHours = approxHoursFromBlocks(approxBlocks)

  if (hadExemptAsset && !keepsExemptAsset && projectedNominalFb < exemptMinRaw) {
    return {
      severity: projectedNominalFb === 0n ? 'danger' : 'warn',
      reason: 'lose_exempt_asset',
      projectedNominalFbRaw: projectedNominalFb,
      exemptMinRaw,
      approxBlocks,
      approxHours,
      exemptAsset,
    }
  }
  if (fbOut <= 0n) return null
  if (currentNominalFb >= exemptMinRaw && projectedNominalFb < exemptMinRaw) {
    return {
      severity: projectedNominalFb === 0n ? 'danger' : 'warn',
      reason: 'drop_below_exempt',
      projectedNominalFbRaw: projectedNominalFb,
      exemptMinRaw,
      approxBlocks,
      approxHours,
    }
  }
  if (currentNominalFb < exemptMinRaw && projectedNominalFb < currentNominalFb) {
    return {
      severity: projectedNominalFb < exemptMinRaw / 10n ? 'danger' : 'warn',
      reason: 'already_renting',
      projectedNominalFbRaw: projectedNominalFb,
      exemptMinRaw,
      approxBlocks,
      approxHours,
    }
  }
  return null
}

export function evaluateWithdrawRentImpact(params: {
  account?: AccountInfo | null
  tokenAddress: string
  withdrawAmountRaw: bigint
  runtimeFeeRaw?: bigint
}): RentImpactWarning | null {
  return evaluateTransferRentImpact({
    account: params.account,
    tokenAddress: params.tokenAddress,
    sendAmountRaw: params.withdrawAmountRaw,
    runtimeFeeRaw: params.runtimeFeeRaw ?? 0n,
    activationFeeRaw: 0n,
  })
}
