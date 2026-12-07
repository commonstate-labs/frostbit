import {
  assertSecp256k1Scalar,
  assertSecp256k1XOnlyPubkey,
  isAccountAuthorityProtocol,
  normalizeClaimAddress,
  unsignedInteger,
  validateWithdrawResult,
  withdrawInterfacesForProtocol,
  WITHDRAW_WITH_HANDOVERS_V4_INTERFACE,
  type AccountAuthorityProtocol,
  type ValidatedWithdrawCall,
} from './withdrawClaim'
import type { WithdrawResult } from './types'

export const MAX_HANDOVERS_PER_CALL = 8
export interface HandoverCertificate {
  from_epoch: string; to_epoch: string; new_px: string; new_py?: string
  frozen_next_batch_seq: string
  rx?: string; ry?: string; e?: string; s: string
  guardian_rx?: string; guardian_ry?: string; guardian_e?: string; guardian_s: string
}
export interface HandoverPage {
  authority_protocol: number; dex_chain_id: string; chain_id: string; contract: string
  chain: string; vault_id: number; from_epoch: string; target_epoch: string; next_epoch: string
  has_more: boolean; certificates: HandoverCertificate[]; calldata?: string
}
export interface AuthorityState { epoch: string; nextBatchSeq: string }
export interface ClaimStep {
  kind: 'catchup' | 'withdraw'; call: ValidatedWithdrawCall; calldata: string; method: string
  fromEpoch: string; toEpoch: string; certificateCount: number; preceding: boolean
}

const V3_CERT_KEYS = ['from_epoch', 'to_epoch', 'new_px', 'new_py', 'frozen_next_batch_seq', 'rx', 'ry', 's', 'guardian_rx', 'guardian_ry', 'guardian_s'] as const
const V4_CERT_KEYS = ['from_epoch', 'to_epoch', 'new_px', 'frozen_next_batch_seq', 'e', 's', 'guardian_e', 'guardian_s'] as const

export function certificateTuple(certificate: HandoverCertificate, protocol: AccountAuthorityProtocol = 3): string[] {
  if (protocol === 4) {
    if (certificate.new_py !== undefined || certificate.rx !== undefined || certificate.ry !== undefined ||
      certificate.guardian_rx !== undefined || certificate.guardian_ry !== undefined) {
      throw new Error('V3 certificate fields are not allowed for V4')
    }
    const tuple = V4_CERT_KEYS.map(key => {
      const value = certificate[key]
      unsignedInteger(value, `certificate ${key}`, true)
      return value!
    })
    assertSecp256k1XOnlyPubkey(BigInt(tuple[2]!), 'certificate new_px')
    assertSecp256k1Scalar(BigInt(tuple[4]!), 'certificate e')
    assertSecp256k1Scalar(BigInt(tuple[5]!), 'certificate s')
    assertSecp256k1Scalar(BigInt(tuple[6]!), 'certificate guardian_e')
    assertSecp256k1Scalar(BigInt(tuple[7]!), 'certificate guardian_s')
    return tuple
  }
  if (certificate.e !== undefined || certificate.guardian_e !== undefined) {
    throw new Error('V4 certificate fields are not allowed for V3')
  }
  return V3_CERT_KEYS.map(key => {
    const value = certificate[key]
    unsignedInteger(value, `certificate ${key}`, ['from_epoch', 'to_epoch', 'frozen_next_batch_seq'].includes(key))
    return value!
  })
}

export function validateHandoverPage(page: HandoverPage, call: ValidatedWithdrawCall, fromEpoch: string, targetEpoch: string): HandoverCertificate[] {
  const scope = call.result
  if (!isAccountAuthorityProtocol(scope.authority_protocol) || page.authority_protocol !== scope.authority_protocol ||
    page.dex_chain_id !== scope.dex_chain_id || page.chain_id !== scope.chain_id ||
    page.chain.toUpperCase() !== scope.chain.toUpperCase() || page.vault_id !== scope.vault_id ||
    normalizeClaimAddress(page.contract, call.kind === 'tron') !== call.vaultAddress || page.from_epoch !== fromEpoch ||
    page.target_epoch !== targetEpoch || !Array.isArray(page.certificates) || page.certificates.length > MAX_HANDOVERS_PER_CALL) {
    throw new Error('Handover page scope mismatch')
  }
  const protocol = scope.authority_protocol
  let cursor = unsignedInteger(fromEpoch, 'from epoch', true)
  const target = unsignedInteger(targetEpoch, 'target epoch', true)
  const tuples: string[][] = []
  for (const certificate of page.certificates) {
    tuples.push(certificateTuple(certificate, protocol))
    if (BigInt(certificate.from_epoch) !== cursor || BigInt(certificate.to_epoch) !== cursor + 1n || cursor >= target) throw new Error('Noncontiguous handover page')
    cursor++
  }
  if (page.next_epoch !== cursor.toString() || page.has_more !== (cursor < target) || (cursor < target && page.certificates.length !== MAX_HANDOVERS_PER_CALL)) throw new Error('Incomplete handover page')
  if (protocol === 4 && page.calldata !== undefined && page.calldata !== '') {
    if (tuples.length === 0) throw new Error('Unexpected handover calldata for empty page')
    const expected = WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.encodeFunctionData('catchUpAuthority', [tuples])
    if (page.calldata.toLowerCase() !== expected.toLowerCase()) throw new Error('Handover page calldata mismatch')
  }
  return page.certificates
}

export function assertSameVault(reference: ValidatedWithdrawCall, candidate: ValidatedWithdrawCall, batchSeq: string) {
  if (!isAccountAuthorityProtocol(reference.result.authority_protocol) ||
    candidate.result.authority_protocol !== reference.result.authority_protocol || candidate.kind !== reference.kind ||
    candidate.result.dex_chain_id !== reference.result.dex_chain_id || candidate.result.chain_id !== reference.result.chain_id ||
    candidate.result.chain.toUpperCase() !== reference.result.chain.toUpperCase() ||
    candidate.result.vault_id !== reference.result.vault_id || candidate.vaultAddress !== reference.vaultAddress ||
    candidate.batchSeq !== batchSeq) throw new Error('Preceding withdrawal scope mismatch')
}

                                                                                           
                                                                                  
export async function prepareClaimStep(result: WithdrawResult, state: AuthorityState, source: {
  batch(batchSeq: string): Promise<WithdrawResult>
  page(fromEpoch: string, toEpoch: string): Promise<HandoverPage>
}): Promise<ClaimStep> {
  const target = validateWithdrawResult(result)
  if (target.kind === 'btc' || !isAccountAuthorityProtocol(result.authority_protocol)) throw new Error('V3/V4 account withdrawal required')
  const protocol = result.authority_protocol
  const interfaces = withdrawInterfacesForProtocol(protocol)
  const currentSeq = unsignedInteger(state.nextBatchSeq, 'next batch sequence', true)
  const targetSeq = BigInt(target.batchSeq!)
  if (currentSeq > targetSeq) throw new Error('Batch already passed; refresh execution status')
  const call = currentSeq === targetSeq ? target : validateWithdrawResult(await source.batch(state.nextBatchSeq))
  assertSameVault(target, call, state.nextBatchSeq)
  const currentEpoch = unsignedInteger(state.epoch, 'authority epoch', true)
  const batchEpoch = unsignedInteger(call.result.epoch, 'batch epoch', true)
  if (currentEpoch > batchEpoch) throw new Error('Authority passed an unexecuted batch; refusing to alter signed intent')
  let certificates: HandoverCertificate[] = []
  if (currentEpoch < batchEpoch) certificates = validateHandoverPage(await source.page(state.epoch, batchEpoch.toString()), call, state.epoch, batchEpoch.toString())
  for (const certificate of certificates) {
    if (BigInt(certificate.frozen_next_batch_seq) !== currentSeq) throw new Error('Earlier signed batch must execute before handover')
  }
  const toEpoch = certificates[certificates.length - 1]?.to_epoch || state.epoch
  const catchup = BigInt(toEpoch) < batchEpoch
  const tuples = certificates.map(c => certificateTuple(c, protocol))
  const common = { call, fromEpoch: state.epoch, toEpoch, certificateCount: certificates.length, preceding: currentSeq < targetSeq }
  if (catchup) {
    return {
      ...common,
      kind: 'catchup',
      calldata: interfaces.handovers.encodeFunctionData('catchUpAuthority', [tuples]),
      method: interfaces.handovers.getFunction('catchUpAuthority')!.format('sighash'),
    }
  }
  const hasEnvelope = call.calldata.slice(0, 10).toLowerCase() === interfaces.handovers.getFunction('withdrawBatchWithHandovers')!.selector.toLowerCase()
  const args = (hasEnvelope ? interfaces.handovers : interfaces.batch).decodeFunctionData(hasEnvelope ? 'withdrawBatchWithHandovers' : 'withdrawBatch', call.calldata)
                                                                                  
                                                                                
  return {
    ...common,
    kind: 'withdraw',
    calldata: interfaces.handovers.encodeFunctionData('withdrawBatchWithHandovers', [args[0], args[1], args[2], tuples]),
    method: interfaces.handovers.getFunction('withdrawBatchWithHandovers')!.format('sighash'),
  }
}
