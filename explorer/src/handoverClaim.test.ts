import { describe, expect, it, vi } from 'vitest'
import { certificateTuple, prepareClaimStep, validateHandoverPage, type HandoverCertificate, type HandoverPage } from './handoverClaim'
import { SECP256K1_GX, SECP256K1_N, validateWithdrawResult, WITHDRAW_INTERFACE, WITHDRAW_V4_INTERFACE, WITHDRAW_WITH_HANDOVERS_INTERFACE, WITHDRAW_WITH_HANDOVERS_V4_INTERFACE } from './withdrawClaim'
import { signedResult, signedV4Result } from './withdrawClaimFixtures.test-helper'
function result(epoch = '10', seq = '7') {
  return signedResult({ authority_protocol: 3, dex_chain_id: '51025', epoch, batch_seq: seq })
}
function page(from: string, target: string, cutoff = '7'): HandoverPage {
  const certificates: HandoverCertificate[] = []
  let cursor = BigInt(from)
  while (cursor < BigInt(target) && certificates.length < 8) {
    certificates.push({ from_epoch: String(cursor), to_epoch: String(cursor + 1n), new_px: '1', new_py: '2', frozen_next_batch_seq: cutoff, rx: '3', ry: '4', s: '5', guardian_rx: '6', guardian_ry: '7', guardian_s: '8' }); cursor++
  }
  return { authority_protocol: 3, dex_chain_id: '51025', chain_id: '31337', contract: `0x${'11'.repeat(20)}`, chain: 'ETH', vault_id: 1, from_epoch: from, target_epoch: target, next_epoch: String(cursor), has_more: cursor < BigInt(target), certificates }
}
const source = { batch: vi.fn(async () => result('2', '6')), page: vi.fn(async (from: string, to: string) => page(from, to)) }
describe('bounded V2 handover claim planning', () => {
  it.each([7, 8, 9])('handles %i missing epochs without treating a page as the total limit', async count => {
    const r = result(String(count + 1)), original = JSON.stringify(r)
    const action = await prepareClaimStep(r, { epoch: '1', nextBatchSeq: '7' }, source)
    expect(action.kind).toBe(count > 8 ? 'catchup' : 'withdraw')
    expect(action.certificateCount).toBe(Math.min(count, 8))
    expect(JSON.stringify(r)).toBe(original)
    if (count === 9) {
      const next = await prepareClaimStep(r, { epoch: '9', nextBatchSeq: '7' }, source)
      expect(next).toMatchObject({ kind: 'withdraw', certificateCount: 1, fromEpoch: '9', toEpoch: '10' })
    }
  })
  it('preserves exact batch and signature while replacing only the proof envelope', async () => {
    const r = result('4')
    const original = WITHDRAW_INTERFACE.decodeFunctionData('withdrawBatch', r.calldata!)
    r.calldata = WITHDRAW_WITH_HANDOVERS_INTERFACE.encodeFunctionData('withdrawBatchWithHandovers', [original[0], original[1], original[2], [[3, 4, 1, 2, 7, 3, 4, 5, 6, 7, 8]]])
    r.includes_handover = true
    const saved = r.calldata
    const action = await prepareClaimStep(r, { epoch: '1', nextBatchSeq: '7' }, source)
    const args = WITHDRAW_WITH_HANDOVERS_INTERFACE.decodeFunctionData('withdrawBatchWithHandovers', action.calldata)
    expect(WITHDRAW_INTERFACE.encodeFunctionData('withdrawBatch', [args[0], args[1], args[2]])).toBe(WITHDRAW_INTERFACE.encodeFunctionData('withdrawBatch', [original[0], original[1], original[2]]))
    expect(r.calldata).toBe(saved)
  })
  it('recovers the exact earlier SIGNED batch before catching up newer authority', async () => {
    const batch = vi.fn(async seq => result('2', seq))
    const action = await prepareClaimStep(result('10'), { epoch: '1', nextBatchSeq: '6' }, { batch, page: async (from, to) => page(from, to, '6') })
    expect(batch).toHaveBeenCalledExactlyOnceWith('6')
    expect(action).toMatchObject({ kind: 'withdraw', preceding: true, toEpoch: '2', certificateCount: 1, call: { batchSeq: '6' } })
  })
  it('re-reads progressed state on an explicit retry rather than replaying stale proof', async () => {
    const first = await prepareClaimStep(result('10'), { epoch: '1', nextBatchSeq: '7' }, source)
    const retry = await prepareClaimStep(result('10'), { epoch: '9', nextBatchSeq: '7' }, source)
    expect(first.kind).toBe('catchup'); expect(retry.kind).toBe('withdraw')
    expect(retry.fromEpoch).toBe('9')
  })
  it.each(['chain_id', 'contract', 'dex_chain_id', 'chain', 'vault_id', 'authority_protocol'])('rejects wrong page scope %s', async key => {
    const invalid = page('1', '4') as any
    invalid[key] = key === 'vault_id' || key === 'authority_protocol' ? 99 : key === 'contract' ? `0x${'33'.repeat(20)}` : '999'
    expect(() => validateHandoverPage(invalid, validateWithdrawResult(result('4')), '1', '4')).toThrow()
  })
  it('rejects omitted pages, discontinuous epochs and cutoff that skips signed obligations', async () => {
    const missing = page('1', '10'); missing.has_more = false
    expect(() => validateHandoverPage(missing, validateWithdrawResult(result('10')), '1', '10')).toThrow('Incomplete')
    const broken = page('1', '4'); broken.certificates[1]!.from_epoch = '3'
    expect(() => validateHandoverPage(broken, validateWithdrawResult(result('4')), '1', '4')).toThrow('Noncontiguous')
    await expect(prepareClaimStep(result('4'), { epoch: '1', nextBatchSeq: '7' }, { ...source, page: async (from, to) => page(from, to, '8') })).rejects.toThrow('Earlier signed batch')
  })
  it('rejects another vault or an already passed batch on recovery', async () => {
    await expect(prepareClaimStep(result(), { epoch: '1', nextBatchSeq: '6' }, { ...source, batch: async seq => signedResult({ authority_protocol: 3, dex_chain_id: '666', batch_seq: seq, epoch: '2' }) })).rejects.toThrow('scope')
    await expect(prepareClaimStep(result(), { epoch: '1', nextBatchSeq: '8' }, source)).rejects.toThrow('already passed')
  })
  it('selects V3/V4 only from explicit DEX protocol and rejects unknown or mixed versions', () => {
    expect(() => validateWithdrawResult({ ...result(), authority_protocol: 5 })).toThrow('Unsupported')
    expect(() => validateWithdrawResult({ ...result(), authority_protocol: 4 })).toThrow('selector does not match')
    expect(() => validateWithdrawResult({ ...result(), dex_chain_id: undefined })).toThrow('DEX chain')
    const r = result('2'), original = WITHDRAW_INTERFACE.decodeFunctionData('withdrawBatch', r.calldata!)
    r.calldata = WITHDRAW_WITH_HANDOVERS_INTERFACE.encodeFunctionData('withdrawBatchWithHandovers', [original[0], original[1], original[2], [[1,2,1,2,7,3,4,5,6,7,8]]]); r.includes_handover = true
    expect(() => validateWithdrawResult({ ...r, authority_protocol: 1 })).toThrow('Unsupported')
    expect(validateWithdrawResult(r).result.authority_protocol).toBe(3)
  })
})

describe('bounded V4 8-word handover claim planning', () => {
  function v4Result(epoch = '10', seq = '7') {
    return signedV4Result({ dex_chain_id: '51025', epoch, batch_seq: seq })
  }
  function v4Page(from: string, target: string, cutoff = '7', withCalldata = true): HandoverPage {
    const certificates: HandoverCertificate[] = []
    let cursor = BigInt(from)
    while (cursor < BigInt(target) && certificates.length < 8) {
      certificates.push({
        from_epoch: String(cursor), to_epoch: String(cursor + 1n), new_px: '123456',
        frozen_next_batch_seq: cutoff, e: '11', s: '22', guardian_e: '33', guardian_s: '44',
      })
      cursor++
    }
    const calldata = withCalldata && certificates.length > 0
      ? WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.encodeFunctionData('catchUpAuthority', [certificates.map(c => certificateTuple(c, 4))])
      : undefined
    return {
      authority_protocol: 4, dex_chain_id: '51025', chain_id: '31337',
      contract: `0x${'44'.repeat(20)}`, chain: 'ETH', vault_id: 1,
      from_epoch: from, target_epoch: target, next_epoch: String(cursor),
      has_more: cursor < BigInt(target), certificates, calldata,
    }
  }
  const v4Source = { batch: vi.fn(async (seq: string) => v4Result('2', seq)), page: vi.fn(async (from: string, to: string) => v4Page(from, to)) }

  it.each([7, 8, 9])('handles %i missing V4 epochs with 8-word certificates and V4 sighash methods', async count => {
    const r = v4Result(String(count + 1))
    const action = await prepareClaimStep(r, { epoch: '1', nextBatchSeq: '7' }, v4Source)
    expect(action.kind).toBe(count > 8 ? 'catchup' : 'withdraw')
    expect(action.certificateCount).toBe(Math.min(count, 8))
    if (action.kind === 'catchup') {
      expect(action.method).toBe(WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.getFunction('catchUpAuthority')!.format('sighash'))
      const decoded = WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.decodeFunctionData('catchUpAuthority', action.calldata)
      expect(decoded[0]).toHaveLength(8)
      const next = await prepareClaimStep(r, { epoch: '9', nextBatchSeq: '7' }, v4Source)
      expect(next).toMatchObject({ kind: 'withdraw', certificateCount: 1, fromEpoch: '9', toEpoch: '10' })
      expect(next.method).toBe(WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.getFunction('withdrawBatchWithHandovers')!.format('sighash'))
    } else {
      expect(action.method).toBe(WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.getFunction('withdrawBatchWithHandovers')!.format('sighash'))
      const decoded = WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.decodeFunctionData('withdrawBatchWithHandovers', action.calldata)
      const original = WITHDRAW_V4_INTERFACE.decodeFunctionData('withdrawBatch', r.calldata!)
      expect(WITHDRAW_V4_INTERFACE.encodeFunctionData('withdrawBatch', [decoded[0], decoded[1], decoded[2]]))
        .toBe(WITHDRAW_V4_INTERFACE.encodeFunctionData('withdrawBatch', [original[0], original[1], original[2]]))
    }
  })

  it('rejects mixing V3 and V4 certificates, pages, preceding batches, and invalid secp256k1 words', async () => {
    const v4Validated = validateWithdrawResult(v4Result('3'))
    expect(() => validateHandoverPage({ ...v4Page('1', '3'), authority_protocol: 3 }, v4Validated, '1', '3')).toThrow('scope mismatch')
    expect(() => validateHandoverPage({ ...v4Page('1', '3'), calldata: '0xdeadbeef' }, v4Validated, '1', '3')).toThrow('calldata mismatch')
    expect(() => certificateTuple({ from_epoch: '1', to_epoch: '2', new_px: '123', new_py: '456', frozen_next_batch_seq: '7', e: '11', s: '22', guardian_e: '33', guardian_s: '44' }, 4)).toThrow('V3 certificate fields')
    expect(() => certificateTuple({ from_epoch: '1', to_epoch: '2', new_px: '123', new_py: '456', frozen_next_batch_seq: '7', rx: '1', ry: '2', e: '11', s: '22', guardian_rx: '3', guardian_ry: '4', guardian_s: '5' }, 3)).toThrow('V4 certificate fields')
    expect(() => certificateTuple({ from_epoch: '1', to_epoch: '2', new_px: SECP256K1_GX.toString(), frozen_next_batch_seq: '7', e: '11', s: '22', guardian_e: '33', guardian_s: '44' }, 4)).toThrow('secp256k1')
    expect(() => certificateTuple({ from_epoch: '1', to_epoch: '2', new_px: '123', frozen_next_batch_seq: '7', e: SECP256K1_N.toString(), s: '22', guardian_e: '33', guardian_s: '44' }, 4)).toThrow('secp256k1')
    await expect(prepareClaimStep(v4Result('3', '7'), { epoch: '1', nextBatchSeq: '6' }, {
      batch: async seq => signedResult({ vault_address: `0x${'44'.repeat(20)}`, batch_seq: seq, epoch: '2' }),
      page: async (from, to) => v4Page(from, to, '6'),
    })).rejects.toThrow('scope')
  })
})
