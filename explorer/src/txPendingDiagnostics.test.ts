import { describe, expect, it } from 'vitest'
import type { TxInfo } from './types'
import { txPendingDiagnostics } from './txPendingDiagnostics'

const tx = (): TxInfo => ({ tx_id: 'tx', status: 'PENDING', nonce: 3, pending_diagnostics: {
  state: 'waiting_previous', node: '192.168.1.34:6000', tx_nonce: '3', finalized_nonce: '0', pending_first_gap_nonce: '0', observed_height: '100',
} })
const node = '192.168.1.34:6000'

describe('bounded transaction pending observations', () => {
  it('does not mistake consecutive transactions already in the pool for a nonce gap', () => {
    const value = tx()
    value.pending_diagnostics!.state = 'pending'
    value.pending_diagnostics!.pending_first_gap_nonce = '4'
    expect(txPendingDiagnostics(value, node)?.state).toBe('pending')
  })

  it.each(['-1', '01', '1.0', '1e3', '', '18446744073709551616', '9'.repeat(1000)])('rejects noncanonical or oversized uint64 values: %s', invalid => {
    const value = tx()
    value.pending_diagnostics!.pending_first_gap_nonce = invalid
    expect(txPendingDiagnostics(value, node)).toEqual({ state: 'unknown' })
  })

  it.each([
    { state: 'waiting_previous', pending_first_gap_nonce: '4' },
    { state: 'pending', pending_first_gap_nonce: '0' },
    { finalized_nonce: '4', pending_first_gap_nonce: '4' },
    { finalized_nonce: '2', pending_first_gap_nonce: '1' },
    { pending_first_gap_nonce: '3' },
    { tx_nonce: '2' },
  ])('rejects inconsistent observations %j', fields => {
    const value = tx()
    Object.assign(value.pending_diagnostics!, fields)
    expect(txPendingDiagnostics(value, node)).toEqual({ state: 'unknown' })
  })

  it('preserves the uint64 boundary without rounding', () => {
    const value = tx()
    delete value.nonce
    Object.assign(value.pending_diagnostics!, { tx_nonce: '18446744073709551614', finalized_nonce: '18446744073709551612', pending_first_gap_nonce: '18446744073709551613', observed_height: '18446744073709551615' })
    expect(txPendingDiagnostics(value, node)).toEqual(value.pending_diagnostics)
  })

  it('accepts canonical node responses to a configured node alias but not a different endpoint', () => {
    expect(txPendingDiagnostics(tx(), 'node-1')?.state).toBe('waiting_previous')
    expect(txPendingDiagnostics(tx(), '192.168.1.9:6000')).toEqual({ state: 'unknown' })
    expect(txPendingDiagnostics(tx())).toEqual({ state: 'unknown' })
  })
})
