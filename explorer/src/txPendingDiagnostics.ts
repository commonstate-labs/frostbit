import type { TxInfo, TxPendingDiagnostics } from './types'

const uint64Max = 18446744073709551615n
const isUint64 = (value: unknown): value is string => typeof value === 'string'
  && /^(0|[1-9][0-9]{0,19})$/.test(value) && BigInt(value) <= uint64Max

type KnownDiagnostics = TxPendingDiagnostics & {
  state: 'waiting_previous' | 'pending'
  tx_nonce: string
  finalized_nonce: string
  pending_first_gap_nonce: string
  observed_height: string
}

                                                                        
                                                                               
export function txPendingDiagnostics(tx: TxInfo | null | undefined, node?: string): KnownDiagnostics | { state: 'unknown' } | null {
  if (!tx || tx.indexed_summary || (tx.executed_height ?? 0) > 0 || tx.status?.toUpperCase() !== 'PENDING' || !tx.pending_diagnostics) return null
  const observation = tx.pending_diagnostics
  const unknown = { state: 'unknown' } as const
  if (!node || typeof observation.node !== 'string' || !observation.node || observation.node.length > 255
    || (node !== 'auto' && !/^node-[0-9]+$/.test(node) && observation.node !== node)) return unknown
  if (observation.state !== 'waiting_previous' && observation.state !== 'pending') return unknown
  const { tx_nonce, finalized_nonce, pending_first_gap_nonce, observed_height } = observation
  if (![tx_nonce, finalized_nonce, pending_first_gap_nonce, observed_height].every(isUint64)) return unknown
  const nonce = BigInt(tx_nonce!), finalized = BigInt(finalized_nonce!), gap = BigInt(pending_first_gap_nonce!)
  if (finalized > nonce || finalized > gap || gap === nonce || (observation.state === 'waiting_previous') !== (gap < nonce)) return unknown
  if (tx.nonce !== undefined && Number.isSafeInteger(tx.nonce) && (tx.nonce < 0 || BigInt(tx.nonce) !== nonce)) return unknown
  return observation as KnownDiagnostics
}
