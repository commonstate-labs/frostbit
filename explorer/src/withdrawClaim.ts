import { Interface, ZeroAddress, decodeBase58, encodeBase58, getBytes, hexlify, id, keccak256, sha256, toBeHex, toUtf8Bytes } from 'ethers'
import { btcMempoolBaseURL } from './btcAddressExplorer'
import type { WithdrawResult } from './types'

const BATCH_TUPLE_TYPE = '(bytes32 domain,uint256 chainId,address vault,uint256 epoch,uint256 batchSeq,address[] rewardTokens,(bytes32 requestId,address token,address to,uint256 grossAmount,uint256 rewardIndex)[] items)'

export const WITHDRAW_INTERFACE = new Interface([
  `function withdrawBatch(${BATCH_TUPLE_TYPE} batch,(uint256 rx,uint256 ry,uint256 s) signature,(uint256 rx,uint256 ry,uint256 s) guardianSignature)`,
])
export const HANDOVER_CERTIFICATE_TYPE = '(uint256 fromEpoch,uint256 toEpoch,uint256 newPx,uint256 newPy,uint256 frozenNextBatchSeq,uint256 rx,uint256 ry,uint256 s,uint256 guardianRx,uint256 guardianRy,uint256 guardianS)'
export const WITHDRAW_WITH_HANDOVERS_INTERFACE = new Interface([
  `function withdrawBatchWithHandovers(${BATCH_TUPLE_TYPE} batch,(uint256 rx,uint256 ry,uint256 s) withdrawalSignature,(uint256 rx,uint256 ry,uint256 s) guardianSignature,${HANDOVER_CERTIFICATE_TYPE}[] certificates)`,
  `function catchUpAuthority(${HANDOVER_CERTIFICATE_TYPE}[] certificates)`,
])

export const WITHDRAW_V4_INTERFACE = new Interface([
  `function withdrawBatch(${BATCH_TUPLE_TYPE} batch,(uint256 e,uint256 s) signature,(uint256 e,uint256 s) guardianSignature)`,
])
export const HANDOVER_CERTIFICATE_V4_TYPE = '(uint256 fromEpoch,uint256 toEpoch,uint256 newPx,uint256 frozenNextBatchSeq,uint256 e,uint256 s,uint256 guardianE,uint256 guardianS)'
export const WITHDRAW_WITH_HANDOVERS_V4_INTERFACE = new Interface([
  `function withdrawBatchWithHandovers(${BATCH_TUPLE_TYPE} batch,(uint256 e,uint256 s) withdrawalSignature,(uint256 e,uint256 s) guardianSignature,${HANDOVER_CERTIFICATE_V4_TYPE}[] certificates)`,
  `function catchUpAuthority(${HANDOVER_CERTIFICATE_V4_TYPE}[] certificates)`,
])
export const RECEIVE_SWEEP_INTERFACE = new Interface([
  'function receiveSweepFromLegacyVault(bytes legacyWithdrawCalldata,address[] rewardTokens)',
])

export const SECP256K1_N = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141n
export const SECP256K1_GX = 0x79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798n

export type AccountAuthorityProtocol = 3 | 4

export function isAccountAuthorityProtocol(value: unknown): value is AccountAuthorityProtocol {
  return value === 3 || value === 4
}

export function withdrawInterfacesForProtocol(protocol: AccountAuthorityProtocol) {
  return protocol === 4
    ? { batch: WITHDRAW_V4_INTERFACE, handovers: WITHDRAW_WITH_HANDOVERS_V4_INTERFACE, domain: id('DEX_VAULT_MIXED_WITHDRAW_BATCH_V4') }
    : { batch: WITHDRAW_INTERFACE, handovers: WITHDRAW_WITH_HANDOVERS_INTERFACE, domain: id('DEX_VAULT_MIXED_WITHDRAW_BATCH_V1') }
}

export function assertSecp256k1Scalar(value: bigint, name: string): bigint {
  if (value <= 0n || value >= SECP256K1_N) throw new Error(`Invalid secp256k1 ${name}`)
  return value
}

export function assertSecp256k1XOnlyPubkey(px: bigint, name = 'pubkey'): bigint {
  if (px <= 0n || px >= SECP256K1_N || px === SECP256K1_GX) throw new Error(`Invalid secp256k1 ${name}`)
  return px
}

const MAX_UINT256 = (1n << 256n) - 1n

export function unsignedInteger(value: unknown, name: string, positive = false): bigint {
  if (typeof value !== 'string' || !/^(0|[1-9]\d*)$/.test(value)) throw new Error(`Invalid ${name}`)
  const number = BigInt(value)
  if (number > MAX_UINT256 || (positive && number === 0n)) throw new Error(`Invalid ${name}`)
  return number
}

export function normalizeClaimAddress(value: unknown, tron = false): string {
  if (typeof value !== 'string') throw new Error('Missing address')
  let raw = value.trim()
  if (tron && raw.startsWith('T')) {
    let decoded: string
    try { decoded = toBeHex(decodeBase58(raw), 25) } catch { throw new Error('Invalid TRON address') }
    const payload = decoded.slice(0, 44)
    if (decoded.slice(2, 4) !== '41' || sha256(sha256(payload)).slice(2, 10) !== decoded.slice(44)) throw new Error('Invalid TRON address checksum')
    raw = `0x${decoded.slice(4, 44)}`
  } else if (tron) {
    raw = raw.replace(/^0x/i, '')
    if (/^41[0-9a-fA-F]{40}$/.test(raw)) raw = raw.slice(2)
    raw = `0x${raw}`
  }
  if (!/^0x[0-9a-fA-F]{40}$/.test(raw)) throw new Error('Invalid account address')
  return raw.toLowerCase()
}

export function claimTronBase58(address: string): string {
  const payload = `0x41${normalizeClaimAddress(address, true).slice(2)}`
  return encodeBase58(`${payload}${sha256(sha256(payload)).slice(2, 10)}`)
}

export interface ValidatedWithdrawCall {
  kind: 'btc' | 'evm' | 'tron'
  authorityProtocol?: AccountAuthorityProtocol
  result: WithdrawResult
  calldata: string
  vaultAddress: string
  receiverAddress: string
  tokenAddress: string
  batchSeq?: string
  rewardTokens?: string[]
  items?: ValidatedWithdrawBatchItem[]
  operatorSignature?: WithdrawalSignature
  guardianSignature?: WithdrawalSignature
  sweepTargetVaultAddress?: string
  receiveSweepCalldata?: string
}

export interface WithdrawalSignature {
  rx?: string
  ry?: string
  e?: string
  s: string
}

function signatureSnapshot(protocol: AccountAuthorityProtocol, value: any): WithdrawalSignature {
  if (protocol === 4) {
    const e = assertSecp256k1Scalar(BigInt(value.e), 'signature e')
    const s = assertSecp256k1Scalar(BigInt(value.s), 'signature s')
    return { e: e.toString(), s: s.toString() }
  }
  return { rx: BigInt(value.rx).toString(), ry: BigInt(value.ry).toString(), s: BigInt(value.s).toString() }
}

export interface ValidatedWithdrawBatchItem {
  requestID: string
  tokenAddress: string
  receiverAddress: string
  grossAmount: string
  broadcastFee: string
  netAmount: string
  rewardIndex: number
}

export function accountChainWithdrawalFee(grossAmount: bigint): bigint {
  if (grossAmount <= 0n || grossAmount > MAX_UINT256) throw new Error('Invalid gross amount')
  return grossAmount / 10_000n + (grossAmount % 10_000n === 0n ? 0n : 1n)
}

                                                                                
                                                                       
export function bitcoinTransactionID(rawHex: string): string {
  if (!/^(?:[0-9a-fA-F]{2})+$/.test(rawHex) || rawHex.length > 8 * 1024 * 1024) throw new Error('Invalid BTC raw transaction')
  const bytes = getBytes(`0x${rawHex}`)
  let offset = 0
  const take = (length: number) => {
    if (!Number.isSafeInteger(length) || length < 0 || offset + length > bytes.length) throw new Error('Truncated BTC transaction')
    const out = bytes.slice(offset, offset + length); offset += length; return out
  }
  const variable = () => {
    const first = take(1)[0]!
    if (first < 253) return first
    const length = first === 253 ? 2 : first === 254 ? 4 : 8
    const parts = take(length)
    let count = 0n
    for (let i = length - 1; i >= 0; i--) count = (count << 8n) + BigInt(parts[i]!)
    if (count > 4_000_000n || count < (length === 2 ? 253n : length === 4 ? 65536n : 4294967296n)) throw new Error('Invalid BTC compact size')
    return Number(count)
  }
  const version = take(4)
  const witness = bytes[offset] === 0 && bytes[offset + 1] === 1
  if (witness) take(2)
  const baseStart = offset
  const inputs = variable()
  if (inputs < 1) throw new Error('BTC transaction has no inputs')
  for (let i = 0; i < inputs; i++) { take(36); take(variable()); take(4) }
  const outputs = variable()
  if (outputs < 1) throw new Error('BTC transaction has no outputs')
  for (let i = 0; i < outputs; i++) { take(8); take(variable()) }
  const baseEnd = offset
  if (witness) {
    for (let i = 0; i < inputs; i++) {
      const items = variable()
      if (items < 1) throw new Error('Missing BTC input signature')
      for (let j = 0; j < items; j++) take(variable())
    }
  }
  const lockTime = take(4)
  if (offset !== bytes.length) throw new Error('Trailing BTC transaction bytes')
  const serialized = witness ? new Uint8Array(8 + baseEnd - baseStart) : bytes
  if (witness) { serialized.set(version); serialized.set(bytes.subarray(baseStart, baseEnd), 4); serialized.set(lockTime, serialized.length - 4) }
  return hexlify(getBytes(sha256(sha256(serialized))).reverse()).slice(2)
}

export function validateWithdrawResult(result: WithdrawResult): ValidatedWithdrawCall {
  if (result.version !== 1 || result.status !== 'SIGNED' || !result.withdraw_id || !result.asset || !result.artifact_id) throw new Error('No complete signed withdrawal result')
  unsignedInteger(result.amount, 'amount', true)
  const chain = result.chain.toUpperCase()
  if (chain === 'BTC') {
    const requested = unsignedInteger(result.requested_amount, 'BTC requested amount', true)
    const networkFee = unsignedInteger(result.network_fee, 'BTC network fee')
    const received = unsignedInteger(result.received_amount, 'BTC received amount', true)
    if (requested !== unsignedInteger(result.amount, 'amount', true) || received + networkFee !== requested) throw new Error('BTC fee amounts do not match the withdrawal request')
    if (!result.raw_tx_hex || bitcoinTransactionID(result.raw_tx_hex) !== result.txid?.toLowerCase()) throw new Error('BTC txid does not match signed transaction')
    const dependencies = result.dependencies || []
    if (!Array.isArray(dependencies) || dependencies.length > 256) throw new Error('Invalid BTC dependencies')
    if (dependencies.reduce((length, dependency) => length + (dependency.raw_tx_hex?.length || 0), result.raw_tx_hex.length) > 8 * 1024 * 1024) throw new Error('BTC transaction package exceeds 4 MiB')
    const seen = new Set([result.txid])
    for (const dependency of dependencies) {
      if (seen.has(dependency.txid) || bitcoinTransactionID(dependency.raw_tx_hex) !== dependency.txid.toLowerCase()) throw new Error('Invalid BTC dependency transaction')
      seen.add(dependency.txid)
    }
    return { kind: 'btc', result, calldata: '', vaultAddress: '', receiverAddress: result.receiver, tokenAddress: '' }
  }
  if (!isAccountAuthorityProtocol(result.authority_protocol)) throw new Error('Unsupported authority protocol')
  const protocol = result.authority_protocol
  const interfaces = withdrawInterfacesForProtocol(protocol)
  unsignedInteger(result.dex_chain_id, 'DEX chain ID', true)
  if (!['ETH', 'BNB', 'BASE', 'ARB', 'TRX'].includes(chain)) throw new Error('Unsupported withdrawal chain')
  const tron = chain === 'TRX'
  const vaultAddress = normalizeClaimAddress(result.vault_address, tron)
  const receiverAddress = normalizeClaimAddress(result.receiver, tron)
  const tokenAddress = normalizeClaimAddress(result.token_address, tron)
  if (vaultAddress === ZeroAddress || receiverAddress === ZeroAddress || receiverAddress === vaultAddress) throw new Error('Invalid withdrawal destination')
  if (typeof result.is_native !== 'boolean' || result.is_native !== (tokenAddress === ZeroAddress)) throw new Error('Asset type does not match signed token address')
  const chainID = unsignedInteger(result.chain_id, 'chain ID', true)
  const epoch = unsignedInteger(result.epoch, 'key epoch')
  const gross = unsignedInteger(result.gross_amount ?? result.amount, 'gross amount', true)
  const fee = unsignedInteger(result.broadcast_fee, 'broadcaster reward', true)
  const net = unsignedInteger(result.net_amount, 'net amount', true)
  if (result.fee_version !== 1 || fee !== accountChainWithdrawalFee(gross) || fee >= gross || gross - fee !== net || result.amount !== gross.toString()) {
    throw new Error('Withdrawal gross/fee/net amounts do not match')
  }
  const requestID = keccak256(toUtf8Bytes(result.withdraw_id)).toLowerCase()
  if (result.request_id?.toLowerCase() !== requestID) throw new Error('Withdrawal request ID mismatch')
  const calldata = result.calldata || ''
  if (!/^0x(?:[0-9a-fA-F]{2})+$/.test(calldata) || calldata.length > 32768) throw new Error('Invalid withdrawal calldata')
  const selector = calldata.slice(0, 10).toLowerCase()
  const batchSelector = interfaces.batch.getFunction('withdrawBatch')!.selector.toLowerCase()
  const handoverSelector = interfaces.handovers.getFunction('withdrawBatchWithHandovers')!.selector.toLowerCase()
  if (selector !== batchSelector && selector !== handoverSelector) throw new Error('Withdrawal calldata selector does not match authority protocol')
  const handovers = selector === handoverSelector
  let canonicalCalldata: string
  let batch: any
  let operatorSignature: WithdrawalSignature | undefined
  let guardianSignature: WithdrawalSignature | undefined
  let certificateCount = 0
  try {
    if (handovers) {
      const args = interfaces.handovers.decodeFunctionData('withdrawBatchWithHandovers', calldata)
      canonicalCalldata = interfaces.handovers.encodeFunctionData('withdrawBatchWithHandovers', args)
      operatorSignature = signatureSnapshot(protocol, args[1])
      guardianSignature = signatureSnapshot(protocol, args[2])
      certificateCount = args[3].length
      if (certificateCount > 8) throw new Error('certificate limit')
      let previous: bigint | undefined
      for (const certificate of args[3]) {
        if (BigInt(certificate.toEpoch) !== BigInt(certificate.fromEpoch) + 1n || (previous !== undefined && previous !== BigInt(certificate.fromEpoch))) throw new Error('certificate chain')
        if (protocol === 4) {
          assertSecp256k1XOnlyPubkey(BigInt(certificate.newPx), 'handover newPx')
          assertSecp256k1Scalar(BigInt(certificate.e), 'handover e')
          assertSecp256k1Scalar(BigInt(certificate.s), 'handover s')
          assertSecp256k1Scalar(BigInt(certificate.guardianE), 'handover guardianE')
          assertSecp256k1Scalar(BigInt(certificate.guardianS), 'handover guardianS')
        }
        previous = BigInt(certificate.toEpoch)
      }
      if (previous !== undefined && previous !== epoch) throw new Error('certificate target')
      batch = args[0]
    } else {
      const args = interfaces.batch.decodeFunctionData('withdrawBatch', calldata)
      canonicalCalldata = interfaces.batch.encodeFunctionData('withdrawBatch', args)
      operatorSignature = signatureSnapshot(protocol, args[1])
      guardianSignature = signatureSnapshot(protocol, args[2])
      batch = args[0]
    }
  } catch { throw new Error('Invalid withdrawal calldata encoding') }
  if (canonicalCalldata.toLowerCase() !== calldata.toLowerCase()) throw new Error('Noncanonical withdrawal calldata')
  if (protocol === 4) {
    if ((result.operator_sig_e !== undefined && result.operator_sig_e !== operatorSignature!.e) ||
      (result.operator_sig_s !== undefined && result.operator_sig_s !== operatorSignature!.s) ||
      (result.guardian_sig_e !== undefined && result.guardian_sig_e !== guardianSignature!.e) ||
      (result.guardian_sig_s !== undefined && result.guardian_sig_s !== guardianSignature!.s)) {
      throw new Error('V4 signature metadata does not match calldata')
    }
  }
  if (Boolean(result.includes_handover) !== (handovers && certificateCount > 0)) throw new Error('Withdrawal handover marker mismatch')
  const batchSeq = unsignedInteger(String(batch.batchSeq), 'batch sequence', true)
  if (String(batch.domain).toLowerCase() !== interfaces.domain.toLowerCase() || BigInt(batch.chainId) !== chainID ||
    normalizeClaimAddress(String(batch.vault), tron) !== vaultAddress || BigInt(batch.epoch) !== epoch ||
    !Array.isArray(batch.rewardTokens) || !Array.isArray(batch.items) || batch.items.length < 1 || batch.items.length > 64 ||
    batch.rewardTokens.length < 1 || batch.rewardTokens.length > batch.items.length) {
    throw new Error('Withdrawal batch scope mismatch')
  }
  const rewardTokens = batch.rewardTokens.map((value: unknown) => normalizeClaimAddress(String(value), tron))
  for (let index = 1; index < rewardTokens.length; index++) {
    if (BigInt(rewardTokens[index - 1]!) >= BigInt(rewardTokens[index]!)) throw new Error('Withdrawal reward tokens are not strictly sorted')
  }
  const seen = new Set<string>()
  const referencedRewards = new Set<number>()
  const items: ValidatedWithdrawBatchItem[] = batch.items.map((candidate: any) => {
    const candidateRequestID = String(candidate.requestId).toLowerCase()
    if (!/^0x[0-9a-f]{64}$/.test(candidateRequestID) || candidateRequestID === `0x${'0'.repeat(64)}` || seen.has(candidateRequestID)) {
      throw new Error('Invalid or duplicate withdrawal request ID')
    }
    seen.add(candidateRequestID)
    const candidateToken = normalizeClaimAddress(String(candidate.token), tron)
    const candidateReceiver = normalizeClaimAddress(String(candidate.to), tron)
    const candidateGross = BigInt(candidate.grossAmount)
    const candidateRewardIndex = Number(BigInt(candidate.rewardIndex))
    if (!Number.isSafeInteger(candidateRewardIndex) || candidateRewardIndex < 0 || candidateRewardIndex >= rewardTokens.length ||
      candidateToken !== rewardTokens[candidateRewardIndex] || candidateReceiver === ZeroAddress || candidateReceiver === vaultAddress || candidateGross <= 0n || candidateGross > MAX_UINT256) {
      throw new Error('Invalid withdrawal batch item')
    }
    const candidateFee = accountChainWithdrawalFee(candidateGross)
    if (candidateFee >= candidateGross) throw new Error('Invalid withdrawal batch item amount')
    referencedRewards.add(candidateRewardIndex)
    return {
      requestID: candidateRequestID,
      tokenAddress: candidateToken,
      receiverAddress: candidateReceiver,
      grossAmount: candidateGross.toString(),
      broadcastFee: candidateFee.toString(),
      netAmount: (candidateGross - candidateFee).toString(),
      rewardIndex: candidateRewardIndex,
    }
  })
  if (referencedRewards.size !== rewardTokens.length) throw new Error('Withdrawal batch has an unreferenced reward token')
  const item = items.find(candidate => candidate.requestID === requestID)
  if (!item || item.tokenAddress !== tokenAddress || BigInt(item.grossAmount) !== gross || BigInt(item.broadcastFee) !== fee ||
    BigInt(item.netAmount) !== net || item.receiverAddress !== receiverAddress) {
    throw new Error('Withdrawal calldata does not match request fields')
  }
  if (unsignedInteger(result.batch_seq, 'result batch sequence', true) !== batchSeq) {
    throw new Error('Withdrawal result batch sequence mismatch')
  }
  if (!result.reward_tokens) throw new Error('Withdrawal result reward tokens mismatch')
  const resultTokens = result.reward_tokens.map(value => normalizeClaimAddress(value, tron))
  if (resultTokens.length !== rewardTokens.length || resultTokens.some((value, index) => value !== rewardTokens[index])) {
    throw new Error('Withdrawal result reward tokens mismatch')
  }
  if (!result.items || result.items.length !== items.length) throw new Error('Withdrawal result batch items mismatch')
  for (let index = 0; index < items.length; index++) {
    const fromResult = result.items[index]!
    const fromCalldata = items[index]!
    if (keccak256(toUtf8Bytes(fromResult.withdraw_id)).toLowerCase() !== fromCalldata.requestID ||
      fromResult.request_id.toLowerCase() !== fromCalldata.requestID || normalizeClaimAddress(fromResult.token, tron) !== fromCalldata.tokenAddress ||
      normalizeClaimAddress(fromResult.to, tron) !== fromCalldata.receiverAddress || fromResult.gross_amount !== fromCalldata.grossAmount ||
      fromResult.broadcast_fee !== fromCalldata.broadcastFee || fromResult.net_amount !== fromCalldata.netAmount || fromResult.reward_index !== fromCalldata.rewardIndex) {
      throw new Error('Withdrawal result batch items mismatch')
    }
  }
  let sweepTargetVaultAddress: string | undefined
  let receiveSweepCalldata: string | undefined
  if (result.receive_sweep_calldata !== undefined || result.is_vault_sweep) {
    if (result.receive_sweep_calldata !== undefined) {
      if (!result.is_vault_sweep || protocol !== 3) throw new Error('Sweep calldata requires a V3 vault sweep withdrawal')
      sweepTargetVaultAddress = normalizeClaimAddress(result.sweep_target_vault_address, tron)
      if (sweepTargetVaultAddress === ZeroAddress || sweepTargetVaultAddress !== receiverAddress) throw new Error('Sweep target vault address mismatch')
      const sweepHex = result.receive_sweep_calldata
      if (!/^0x(?:[0-9a-fA-F]{2})+$/.test(sweepHex) || sweepHex.length > 65536) throw new Error('Invalid receiveSweepFromLegacyVault calldata')
      let decodedSweep: any
      let canonicalSweep: string
      try {
        decodedSweep = RECEIVE_SWEEP_INTERFACE.decodeFunctionData('receiveSweepFromLegacyVault', sweepHex)
        canonicalSweep = RECEIVE_SWEEP_INTERFACE.encodeFunctionData('receiveSweepFromLegacyVault', decodedSweep)
      } catch { throw new Error('Invalid receiveSweepFromLegacyVault calldata encoding') }
      if (canonicalSweep.toLowerCase() !== sweepHex.toLowerCase() || String(decodedSweep[0]).toLowerCase() !== calldata.toLowerCase()) {
        throw new Error('Sweep calldata does not wrap the legacy withdrawal batch')
      }
      const sweepTokens = (decodedSweep[1] as unknown[]).map(value => normalizeClaimAddress(String(value), tron))
      if (sweepTokens.length !== rewardTokens.length || sweepTokens.some((value, index) => value !== rewardTokens[index])) {
        throw new Error('Sweep reward tokens do not match withdrawal batch')
      }
      receiveSweepCalldata = sweepHex
    }
  }
  return {
    kind: tron ? 'tron' : 'evm', authorityProtocol: protocol, result, calldata, vaultAddress, receiverAddress, tokenAddress,
    batchSeq: batchSeq.toString(), rewardTokens, items, operatorSignature, guardianSignature,
    ...(sweepTargetVaultAddress ? { sweepTargetVaultAddress } : {}),
    ...(receiveSweepCalldata ? { receiveSweepCalldata } : {}),
  }
}

                                                                                    
const ACCOUNT_TX_EXPLORERS: Record<string, Record<string, string>> = {
  ETH: { '1': 'https://etherscan.io/tx/', '11155111': 'https://sepolia.etherscan.io/tx/' },
  BNB: { '56': 'https://bscscan.com/tx/', '97': 'https://testnet.bscscan.org/tx/' },
  BASE: { '8453': 'https://basescan.org/tx/', '84532': 'https://sepolia.basescan.org/tx/' },
  ARB: { '42161': 'https://arbiscan.io/tx/', '421614': 'https://sepolia.arbiscan.io/tx/' },
  TRX: { '728126428': 'https://tronscan.org/#/transaction/', '2494104990': 'https://shasta.tronscan.org/#/transaction/', '3448148188': 'https://nile.tronscan.org/#/transaction/' },
}

export function externalTxExplorerURL(chain: string, hash: string, opts: { chainId?: string; btcNetwork?: string } = {}): string {
  if (!/^(?:0x)?[a-fA-F0-9]{64}$/.test(hash)) return ''
  const upper = chain.toUpperCase()
  if (upper === 'BTC') {
    const base = btcMempoolBaseURL(opts.btcNetwork)
    return base ? `${base}/tx/${hash.replace(/^0x/i, '').toLowerCase()}` : ''
  }
  const base = opts.chainId ? ACCOUNT_TX_EXPLORERS[upper]?.[opts.chainId] : ''
  return base ? base + (upper === 'TRX' ? hash.replace(/^0x/i, '') : hash) : ''
}

export function withdrawalExplorerURL(result: WithdrawResult, hash: string): string {
  return externalTxExplorerURL(result.chain, hash, { chainId: result.chain_id, btcNetwork: result.btc_network })
}
