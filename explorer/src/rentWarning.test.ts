import { describe, expect, it } from 'vitest'
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import type { AccountInfo } from './types'
import { DEFAULT_ACTIVATION_FEE_RAW, DEFAULT_RENT_EXEMPT_MIN_RAW, evaluateAccountRentBanner, evaluateTransferRentImpact, evaluateWithdrawRentImpact } from './rentWarning'

function mkAccount(overrides: Partial<AccountInfo> = {}): AccountInfo {
  return {
    address: '0x1111111111111111111111111111111111111111',
    nonce: 1,
    is_miner: false,
    total_fb_asset: DEFAULT_RENT_EXEMPT_MIN_RAW.toString(),
    ...overrides,
  }
}

describe('rentWarning', () => {
  it('evaluates 10 FB threshold boundaries accurately (999999999n vs 1000000000n)', () => {
    const atMin = evaluateAccountRentBanner(mkAccount({ total_fb_asset: '1000000000' }))
    expect(atMin?.kind).toBe('exempt')
    expect(atMin?.severity).toBe('ok')

    const belowMin = evaluateAccountRentBanner(mkAccount({ total_fb_asset: '999999999' }))
    expect(belowMin?.kind).toBe('low_fb')
    expect(belowMin?.severity).toBe('warn')
  })

  it('warns when FB transfer or non-FB activation fee pushes nominal FB below 10 FB', () => {
    const acc = mkAccount({ total_fb_asset: '1000000000' })
    const fbWarn = evaluateTransferRentImpact({ account: acc, tokenAddress: FB_ASSET_ID, sendAmountRaw: 1n })
    expect(fbWarn?.reason).toBe('drop_below_exempt')
    expect(fbWarn?.projectedNominalFbRaw).toBe(999_999_999n)

                                                                              
    const accNear = mkAccount({ total_fb_asset: '1000500000' })
    const nonFbWarn = evaluateTransferRentImpact({
      account: accNear, tokenAddress: 'ETH.USDT', sendAmountRaw: 100_000n, activationFeeRaw: DEFAULT_ACTIVATION_FEE_RAW,
    })
    expect(nonFbWarn?.reason).toBe('drop_below_exempt')
    expect(nonFbWarn?.projectedNominalFbRaw).toBe(999_500_000n)
  })

  it('respects genesis exempt asset and warns when moving or withdrawing it strips exemption', () => {
    const acc = mkAccount({
      total_fb_asset: '200000000',
      rent_status: {
        owner: '0x1111111111111111111111111111111111111111', token: FB_ASSET_ID, managed: true, state: 'exempt',
        as_of_height: 100, current_height: 100, nominal_fb: '200000000', effective_nominal_fb: '200000000',
        available_fb: '200000000', spendable_fb: '200000000', pending_rent_fb: '0', unpaid_rent_fb: '0',
        required_funding_fb: '0', balance_buckets: '200000000', indexed_claims: '0',
        exempt_min: '1000000000', exempt_asset: 'ETH.USDT', exempt_asset_min: '10000000', exempt_asset_total: '15000000',
        rent_per_block: '100', activation_fee: '1000000', recycle_account: '__rent__',
      },
    })
    expect(evaluateAccountRentBanner(acc)?.kind).toBe('exempt_by_asset')
                                         
    expect(evaluateWithdrawRentImpact({ account: acc, tokenAddress: 'ETH.USDT', withdrawAmountRaw: 5_000_000n })).toBeNull()
                                                       
    const lost = evaluateWithdrawRentImpact({ account: acc, tokenAddress: 'ETH.USDT', withdrawAmountRaw: 6_000_000n })
    expect(lost?.reason).toBe('lose_exempt_asset')
    expect(lost?.exemptAsset).toBe('ETH.USDT')
  })

  it('ignores protocol accounts and unmanaged rent states', () => {
    expect(evaluateAccountRentBanner(mkAccount({ account_kind: 'protocol', total_fb_asset: '0' }))).toBeNull()
    expect(evaluateTransferRentImpact({ account: mkAccount({ account_kind: 'protocol' }), tokenAddress: FB_ASSET_ID, sendAmountRaw: 10n })).toBeNull()
  })
})
