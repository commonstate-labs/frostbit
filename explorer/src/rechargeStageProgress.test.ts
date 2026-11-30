import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from './locales/en'
import zh from './locales/zh'
import type { WitnessRequest } from './types'
import { describeRechargeStageProgress, formatRechargeStageProgress } from './rechargeStageProgress'

function req(overrides: Partial<WitnessRequest>): WitnessRequest {
  return {
    request_id: 'req-1',
    native_chain: 'ETH',
    native_tx_hash: '0x' + 'aa'.repeat(32),
    token_address: 'ETH',
    amount: '1000',
    receiver_address: '0x' + '11'.repeat(20),
    status: 'RECHARGE_PENDING_SELECTION',
    ...overrides,
  }
}

function translator(locale: 'en' | 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { en, zh } })
  return (key: string, params?: Record<string, string | number>) => i18n.global.t(key, params || {})
}

describe('rechargeStageProgress', () => {
  it('uses selection_ready_height over selection_height and formats remaining blocks safely', () => {
    const r = req({ status: 'RECHARGE_PENDING_SELECTION', selection_height: 5150, selection_ready_height: 5152 })
    expect(describeRechargeStageProgress(r, 5146)).toEqual({
      kind: 'pending_selection',
      targetHeight: 5152,
      remainingBlocks: 6,
      dueReached: false,
    })
    expect(formatRechargeStageProgress(r, 5146, translator('zh'))).toBe('预计于高度 #5152 确定见证者（当前 #5146，剩 6 块）')
    expect(formatRechargeStageProgress(r, 5146, translator('en'))).toBe('Witnesses scheduled at block #5152 (current #5146, 6 blocks left)')
  })

  it('falls back to selection_height when selection_ready_height is absent and never shows negative or 0 remaining', () => {
    const r = req({ status: 'RECHARGE_PENDING_SELECTION', selection_height: 5150 })
    expect(formatRechargeStageProgress(r, 0, translator('zh'))).toBe('预计于高度 #5150 确定见证者')
    expect(formatRechargeStageProgress(r, 5150, translator('zh'))).toBe('预计于高度 #5150 确定见证者（已达高度 #5150，等待出块推进）')
    expect(formatRechargeStageProgress(r, 5155, translator('en'))).toBe('Witnesses scheduled at block #5150 (reached #5150, awaiting next block)')
    expect(formatRechargeStageProgress(r, 5155, translator('en'))).not.toContain('-')
    expect(formatRechargeStageProgress(r, 5150, translator('en'))).not.toContain('0 blocks')
  })

  it('formats voting, grace period, challenge period (+1 auto-credit), arbitration, and shelved stages', () => {
    const tZh = translator('zh')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_VOTING', deadline_height: 5162, pass_count: 2, fail_count: 1, selected_witnesses: ['w1', 'w2', 'w3', 'w4'] }), 5155, tZh))
      .toBe('见证投票中（已投 3/4），截止高度 #5162（当前 #5155，剩 7 块）')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_CONSENSUS_PASS', vote_accept_until_height: 5163 }), 5162, tZh))
      .toBe('投票收尾中，预计于高度 #5163 进入公示期（当前 #5162，剩 1 块）')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_CONSENSUS_FAIL', vote_accept_until_height: 5163 }), undefined, tZh))
      .toBe('投票收尾中，预计于高度 #5163 确认拒绝')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_CHALLENGE_PERIOD', deadline_height: 5462 }), 5462, tZh))
      .toBe('公示期截止 #5462，无有效挑战将于高度 #5463 自动入账（当前 #5462，剩 1 块）')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_ARBITRATION', challenge_status: 'CHALLENGE_PENDING_SELECTION', challenge_selection_height: 5500, challenge_selection_ready_height: 5502 }), 5490, tZh))
      .toBe('预计于高度 #5502 确定仲裁者（当前 #5490，剩 12 块）')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_ARBITRATION', challenge_status: 'CHALLENGE_ACTIVE', challenge_deadline_height: 15502 }), 5502, tZh))
      .toBe('仲裁投票中，当前轮截止高度 #15502（当前 #5502，剩 10000 块）')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_SHELVED', shelve_height: 5170 }), 5175, tZh))
      .toBe('已于高度 #5170 搁置，等待冷却后重选见证者')
  })

  it('returns null/empty for terminal states or missing positive heights', () => {
    const tEn = translator('en')
    expect(describeRechargeStageProgress(req({ status: 'RECHARGE_FINALIZED', selection_ready_height: 5152 }), 5200)).toBeNull()
    expect(describeRechargeStageProgress(req({ status: 'RECHARGE_REJECTED', selection_ready_height: 5152 }), 5200)).toBeNull()
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_PENDING_SELECTION', selection_height: 0 }), 5146, tEn)).toBe('')
    expect(formatRechargeStageProgress(req({ status: 'RECHARGE_SHELVED', shelve_height: 0 }), 5146, tEn)).toBe('')
  })
})
