import { describe, expect, it } from 'vitest'
import type { WitnessRequest, WitnessVote } from './types'
import {
  emptyWitnessEvidenceDraft,
  evidenceChainSpec,
  evidenceDepthK,
  LOCAL20_CHAIN_ID,
  normalizeEvidenceChain,
  PRODUCTION_CHAIN_ID,
  PRODUCTION_FINALIZED_EVIDENCE_DEPTH_HEIGHT,
  summarizeOriginalPassEvidence,
  validateWitnessPassEvidence,
} from './witnessEvidence'

const rawHexA = 'a'.repeat(64)
const rawHexB = 'b'.repeat(64)
const prefixedHexA = '0x' + rawHexA
const prefixedHexB = '0x' + rawHexB
const MAX_UINT64 = '18446744073709551615'
const OVER_UINT64 = '18446744073709551616'

describe('witnessEvidence', () => {
  it('normalizes supported chains and aliases and rejects unknown chains', () => {
    expect(normalizeEvidenceChain('BTC')).toBe('btc')
    expect(normalizeEvidenceChain(' eth ')).toBe('eth')
    expect(normalizeEvidenceChain('BNB')).toBe('bnb')
    expect(normalizeEvidenceChain('BSC')).toBe('bnb')
    expect(normalizeEvidenceChain('BASE')).toBe('base')
    expect(normalizeEvidenceChain('ARB')).toBe('arb')
    expect(normalizeEvidenceChain('Arbitrum')).toBe('arb')
    expect(normalizeEvidenceChain('arbitrum-one')).toBe('arb')
    expect(normalizeEvidenceChain('arbitrum_one')).toBe('arb')
    expect(normalizeEvidenceChain('TRX')).toBe('trx')
    expect(normalizeEvidenceChain('TRON')).toBe('trx')
    expect(normalizeEvidenceChain('doge')).toBe('')
    expect(normalizeEvidenceChain('')).toBe('')
    expect(normalizeEvidenceChain(undefined)).toBe('')
  })

  it('returns protocol depth K and chain specs for all 6 chains', () => {
    expect(evidenceDepthK('btc')).toBe(2)
    expect(evidenceDepthK('eth')).toBe(64)
    expect(evidenceDepthK('bnb')).toBe(64)
    expect(evidenceDepthK('base')).toBe(64)
    expect(evidenceDepthK('arb')).toBe(64)
    expect(evidenceDepthK('trx')).toBe(20)
    expect(evidenceDepthK('sol')).toBe(0)

    expect(evidenceChainSpec('BTC')).toEqual({ chain: 'btc', minDepthK: 2, hashPrefixed: false, referenceHintKey: 'btc' })
    expect(evidenceChainSpec('ETH')?.referenceHintKey).toBe('evmFinalized')
    expect(evidenceChainSpec('BASE')?.referenceHintKey).toBe('baseSafe')
    expect(evidenceChainSpec('TRX')?.referenceHintKey).toBe('trxSolidified')
    expect(evidenceChainSpec('unknown')).toBeNull()
  })

  it.each([
    ['btc', 2, rawHexA, rawHexB],
    ['eth', 64, prefixedHexA, prefixedHexB],
    ['bnb', 64, prefixedHexA, prefixedHexB],
    ['base', 64, prefixedHexA, prefixedHexB],
    ['arb', 64, prefixedHexA, prefixedHexB],
    ['trx', 20, rawHexA, rawHexB],
  ] as const)('validates depth boundary K-1, K, K+1 on %s (K=%d)', (chain, k, h1, h2) => {
    const base = 1000n
    const below = validateWitnessPassEvidence(chain, {
      rechargeBlockHeight: String(base),
      rechargeBlockHash: h1,
      referenceBlockHeight: String(base + BigInt(k) - 2n),
      referenceBlockHash: h2,
    })
    expect(below.ok).toBe(false)
    expect(below.errorCode).toBe('depth_insufficient')
    expect(below.depth).toBe(BigInt(k - 1))

    const exact = validateWitnessPassEvidence(chain.toUpperCase(), {
      rechargeBlockHeight: ` ${base} `,
      rechargeBlockHash: ` ${h1} `,
      referenceBlockHeight: ` ${base + BigInt(k) - 1n} `,
      referenceBlockHash: ` ${h2} `,
    })
    expect(exact).toEqual({
      ok: true,
      chain,
      minDepthK: k,
      depth: BigInt(k),
      heightsInverted: false,
      normalized: {
        rechargeBlockHeight: String(base),
        rechargeBlockHash: h1,
        referenceBlockHeight: String(base + BigInt(k) - 1n),
        referenceBlockHash: h2,
      },
    })

    const above = validateWitnessPassEvidence(chain, {
      rechargeBlockHeight: String(base),
      rechargeBlockHash: h1,
      referenceBlockHeight: String(base + BigInt(k)),
      referenceBlockHash: h2,
    })
    expect(above.ok).toBe(true)
    expect(above.depth).toBe(BigInt(k + 1))
  })

  it('handles uint64 boundary, leading zeros, zero height, and inverted heights with BigInt precision', () => {
    const maxOk = validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '18446744073709551614',
      rechargeBlockHash: rawHexA,
      referenceBlockHeight: MAX_UINT64,
      referenceBlockHash: rawHexB,
    })
    expect(maxOk.ok).toBe(true)
    expect(maxOk.depth).toBe(2n)

    const fullSpan = validateWitnessPassEvidence('eth', {
      rechargeBlockHeight: '1',
      rechargeBlockHash: prefixedHexA,
      referenceBlockHeight: MAX_UINT64,
      referenceBlockHash: prefixedHexB,
    })
    expect(fullSpan.ok).toBe(true)
    expect(fullSpan.depth).toBe((1n << 64n) - 1n)

    expect(validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '10', rechargeBlockHash: rawHexA,
      referenceBlockHeight: OVER_UINT64, referenceBlockHash: rawHexB,
    }).errorCode).toBe('invalid_reference_height')

    expect(validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '0', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '10', referenceBlockHash: rawHexB,
    }).errorCode).toBe('invalid_recharge_height')

    expect(validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '010', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '20', referenceBlockHash: rawHexB,
    }).errorCode).toBe('invalid_recharge_height')

    expect(validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '10', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '020', referenceBlockHash: rawHexB,
    }).errorCode).toBe('invalid_reference_height')

    const inverted = validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '100', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '99', referenceBlockHash: rawHexB,
    })
    expect(inverted.ok).toBe(false)
    expect(inverted.errorCode).toBe('reference_before_recharge')
    expect(inverted.heightsInverted).toBe(true)
    expect(inverted.depth).toBeNull()
  })

  it('rejects uppercase hashes and wrong 0x prefixes without silently rewriting them', () => {
    const upperBtc = 'A'.repeat(64)
    const btcUpper = validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '10', rechargeBlockHash: upperBtc,
      referenceBlockHeight: '11', referenceBlockHash: rawHexB,
    })
    expect(btcUpper.ok).toBe(false)
    expect(btcUpper.errorCode).toBe('invalid_recharge_hash')
    expect(btcUpper.normalized.rechargeBlockHash).toBe(upperBtc)

    const btcPrefixed = validateWitnessPassEvidence('btc', {
      rechargeBlockHeight: '10', rechargeBlockHash: prefixedHexA,
      referenceBlockHeight: '11', referenceBlockHash: rawHexB,
    })
    expect(btcPrefixed.errorCode).toBe('invalid_recharge_hash')
    expect(btcPrefixed.normalized.rechargeBlockHash).toBe(prefixedHexA)

    const trxPrefixed = validateWitnessPassEvidence('trx', {
      rechargeBlockHeight: '10', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '29', referenceBlockHash: prefixedHexB,
    })
    expect(trxPrefixed.errorCode).toBe('invalid_reference_hash')

    const ethNoPrefix = validateWitnessPassEvidence('eth', {
      rechargeBlockHeight: '10', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '73', referenceBlockHash: prefixedHexB,
    })
    expect(ethNoPrefix.errorCode).toBe('invalid_recharge_hash')
    expect(ethNoPrefix.normalized.rechargeBlockHash).toBe(rawHexA)

    const ethUpper = validateWitnessPassEvidence('eth', {
      rechargeBlockHeight: '10', rechargeBlockHash: prefixedHexA,
      referenceBlockHeight: '73', referenceBlockHash: '0x' + 'B'.repeat(64),
    })
    expect(ethUpper.errorCode).toBe('invalid_reference_hash')

    const ethUpperPrefix = validateWitnessPassEvidence('eth', {
      rechargeBlockHeight: '10', rechargeBlockHash: '0X' + rawHexA,
      referenceBlockHeight: '73', referenceBlockHash: prefixedHexB,
    })
    expect(ethUpperPrefix.errorCode).toBe('invalid_recharge_hash')
  })

  it('reports missing_fields and unsupported_chain cleanly while still computing partial depth', () => {
    const unsupported = validateWitnessPassEvidence('doge', {
      rechargeBlockHeight: '1', rechargeBlockHash: rawHexA,
      referenceBlockHeight: '100', referenceBlockHash: rawHexB,
    })
    expect(unsupported.ok).toBe(false)
    expect(unsupported.errorCode).toBe('unsupported_chain')
    expect(unsupported.minDepthK).toBe(0)

    const empty = validateWitnessPassEvidence('btc', emptyWitnessEvidenceDraft())
    expect(empty.ok).toBe(false)
    expect(empty.errorCode).toBe('missing_fields')
    expect(empty.depth).toBeNull()

    const partial = validateWitnessPassEvidence('eth', {
      rechargeBlockHeight: '100',
      referenceBlockHeight: '163',
    })
    expect(partial.ok).toBe(false)
    expect(partial.errorCode).toBe('missing_fields')
    expect(partial.depth).toBe(64n)
  })
})

describe('summarizeOriginalPassEvidence', () => {
  const mkReq = (patch: Partial<WitnessRequest> = {}): WitnessRequest => ({
    request_id: 'req-1',
    native_chain: 'btc',
    native_tx_hash: rawHexA,
    token_address: 'BTC',
    amount: '1000',
    receiver_address: '0xreceiver',
    status: 'RECHARGE_ARBITRATION',
    round: 3,
    ...patch,
  })

  const mkVote = (addr: string, patch: Partial<WitnessVote> = {}): WitnessVote => ({
    request_id: 'req-1',
    witness_address: addr,
    vote_type: 0,
    status: 'VOTE_PASS',
    round: 1,
    recharge_block_height: '850000',
    recharge_block_hash: rawHexA,
    reference_block_height: '850001',
    reference_block_hash: rawHexB,
    ...patch,
  })

  it('follows source precedence original_votes > original_positions > votes and ignores arbitration/ordinary sources', () => {
    const fromOriginal = mkVote('0xw1', { recharge_block_height: '100', reference_block_height: '101' })
    const fromPositions = mkVote('0xw2', { recharge_block_height: '200', reference_block_height: '201' })
    const fromVotes = mkVote('0xw3', { recharge_block_height: '300', reference_block_height: '301' })
    const arbOnly = mkVote('0xarb', { recharge_block_height: '400', reference_block_height: '401', ballot_round: '1' })

    const s1 = summarizeOriginalPassEvidence(mkReq({
      original_votes: [fromOriginal],
      original_positions: [fromPositions],
      votes: [fromVotes],
      arbitration_votes: [arbOnly],
      ordinary_votes: [arbOnly],
    }))
    expect(s1.groups).toHaveLength(1)
    expect(s1.groups[0].voters).toEqual(['0xw1'])
    expect(s1.groups[0].evidence.rechargeBlockHeight).toBe('100')

    const s2 = summarizeOriginalPassEvidence(mkReq({
      original_positions: [fromPositions],
      votes: [fromVotes],
      arbitration_votes: [arbOnly],
    }))
    expect(s2.groups[0].voters).toEqual(['0xw2'])
    expect(s2.groups[0].evidence.rechargeBlockHeight).toBe('200')

    const s3 = summarizeOriginalPassEvidence(mkReq({
      votes: [fromVotes],
      arbitration_votes: [arbOnly],
    }))
    expect(s3.groups[0].voters).toEqual(['0xw3'])
    expect(s3.groups[0].evidence.rechargeBlockHeight).toBe('300')
  })

  it('retains cross-round positions, excludes non-zero ballot_round, and applies last-direction / abstain semantics', () => {
    const summary = summarizeOriginalPassEvidence(mkReq({
      round: 5,
      original_votes: [
                                                                                                            
        mkVote('0xw1', { round: 1, ballot_round: '0' }),
        mkVote('0xw1', { round: 2, vote_type: 2, status: 'VOTE_ABSTAIN', recharge_block_height: '', recharge_block_hash: '' }),
                                                                            
        mkVote('0xw2', { round: 1 }),
        mkVote('0xw2', { round: 2, vote_type: 1, status: 'VOTE_FAIL' }),
                                                                                      
        mkVote('0xarb', { ballot_round: '1' }),
        mkVote('0xarb2', { ballot_round: 2 }),
        mkVote('0xforeign', { request_id: 'other-req' }),
        mkVote(''),
                                                                                          
        mkVote('0xw3', { status: '', vote_type: 0, ballot_round: 0, recharge_block_height: 850000, reference_block_height: 850001, recharge_block_hash: ` ${rawHexA} `, reference_block_hash: ` ${rawHexB} ` }),
      ],
    }))
    expect(summary.status).toBe('groups')
    expect(summary.totalPassVotes).toBe(2)
    expect(summary.hasConflict).toBe(false)
    expect(summary.groups).toHaveLength(1)
    expect(summary.groups[0].voters).toEqual(['0xw1', '0xw3'])
    expect(summary.groups[0].validation.ok).toBe(true)
    expect(summary.groups[0].validation.depth).toBe(2n)
  })

  it('splits conflicting commitments deterministically by vote count desc then height/hash asc', () => {
    const hC = 'c'.repeat(64)
    const hD = 'd'.repeat(64)
    const summary = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xa1', { recharge_block_height: '100', reference_block_height: '101', recharge_block_hash: hD, reference_block_hash: hD }),
        mkVote('0xa2', { recharge_block_height: '99', reference_block_height: '100', recharge_block_hash: hC, reference_block_hash: hC }),
        mkVote('0xb1', { recharge_block_height: '100', reference_block_height: '101', recharge_block_hash: rawHexA, reference_block_hash: rawHexB }),
        mkVote('0xb2', { recharge_block_height: '100', reference_block_height: '101', recharge_block_hash: rawHexA, reference_block_hash: rawHexB }),
      ],
    }))
    expect(summary.status).toBe('groups')
    expect(summary.hasConflict).toBe(true)
    expect(summary.totalPassVotes).toBe(4)
    expect(summary.groups.map(g => [g.votes.length, g.evidence.rechargeBlockHeight, g.evidence.rechargeBlockHash])).toEqual([
      [2, '100', rawHexA],
      [1, '99', hC],
      [1, '100', hD],
    ])
  })

  it('computes BigInt depth accurately at MAX_UINT64 without precision loss', () => {
    const summary = summarizeOriginalPassEvidence(mkReq({
      native_chain: 'btc',
      original_votes: [
        mkVote('0xmax', {
          recharge_block_height: '18446744073709551614',
          recharge_block_hash: rawHexA,
          reference_block_height: MAX_UINT64,
          reference_block_hash: rawHexB,
        }),
      ],
    }))
    expect(summary.status).toBe('groups')
    expect(summary.groups[0].validation.ok).toBe(true)
    expect(summary.groups[0].validation.depth).toBe(2n)
  })

  it('handles legacy_only, mixed evidence + missing-evidence conflict, pruned, and empty states', () => {
    const legacy = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xold1', { recharge_block_height: 0, recharge_block_hash: '', reference_block_height: '0', reference_block_hash: '   ' }),
        mkVote('0xold2', { recharge_block_height: undefined, recharge_block_hash: undefined, reference_block_height: undefined, reference_block_hash: undefined }),
      ],
    }))
    expect(legacy.status).toBe('legacy_only')
    expect(legacy.alignment).toBeNull()
    expect(legacy.groups).toHaveLength(0)
    expect(legacy.missingEvidenceVotes).toHaveLength(2)
    expect(legacy.totalPassVotes).toBe(2)
    expect(legacy.hasConflict).toBe(false)

    const mixed = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xnew'),
        mkVote('0xold', { recharge_block_height: '0', recharge_block_hash: '', reference_block_height: 0, reference_block_hash: '' }),
      ],
    }))
    expect(mixed.status).toBe('groups')
    expect(mixed.alignment).toBe('conflict')
    expect(mixed.groups).toHaveLength(1)
    expect(mixed.missingEvidenceVotes).toHaveLength(1)
    expect(mixed.hasConflict).toBe(true)

    const pruned = summarizeOriginalPassEvidence(mkReq({
      pass_count: 3,
      votes: [],
      arbitration_votes: [mkVote('0xarb', { ballot_round: '1' })],
    }))
    expect(pruned.status).toBe('pruned')
    expect(pruned.alignment).toBeNull()
    expect(pruned.prunedPassCount).toBe(3)
    expect(pruned.totalPassVotes).toBe(0)
    expect(pruned.hasConflict).toBe(false)

    const empty = summarizeOriginalPassEvidence(mkReq({
      pass_count: 0,
      original_votes: [mkVote('0xfail', { vote_type: 1, status: 'VOTE_FAIL' })],
    }))
    expect(empty.status).toBe('none')
    expect(empty.alignment).toBeNull()
    expect(empty.prunedPassCount).toBe(0)
    expect(empty.totalPassVotes).toBe(0)
    expect(empty.hasConflict).toBe(false)
  })

  it('classifies aligned, multi_ref, and all conflict/invalid alignment cases accurately', () => {
    const hC = 'c'.repeat(64)
    const hD = 'd'.repeat(64)
    const hE = 'e'.repeat(64)

                                       
    const aligned = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
      ],
    }))
    expect(aligned.alignment).toBe('aligned')
    expect(aligned.hasConflict).toBe(false)

                                                                                                         
    const multi2 = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: hC }),
      ],
    }))
    expect(multi2.alignment).toBe('multi_ref')
    expect(multi2.hasConflict).toBe(false)
    expect(multi2.groups).toHaveLength(2)

    const multi3 = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: hC }),
        mkVote('0xw3', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '103', reference_block_hash: hD }),
      ],
    }))
    expect(multi3.alignment).toBe('multi_ref')
    expect(multi3.hasConflict).toBe(false)
    expect(multi3.groups).toHaveLength(3)

                                                
    const diffRechargeHeight = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '101', recharge_block_hash: hC, reference_block_height: '103', reference_block_hash: hD }),
      ],
    }))
    expect(diffRechargeHeight.alignment).toBe('conflict')
    expect(diffRechargeHeight.hasConflict).toBe(true)

                                                                         
    const diffRechargeHash = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: hC, reference_block_height: '102', reference_block_hash: hD }),
      ],
    }))
    expect(diffRechargeHash.alignment).toBe('conflict')
    expect(diffRechargeHash.hasConflict).toBe(true)

                                                                           
    const sameRefHeightDiffHash = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: hE }),
      ],
    }))
    expect(sameRefHeightDiffHash.alignment).toBe('conflict')
    expect(sameRefHeightDiffHash.hasConflict).toBe(true)

                                                                                      
    const multiWithLegacy = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: hC }),
        mkVote('0xold', { recharge_block_height: '0', recharge_block_hash: '', reference_block_height: '0', reference_block_hash: '' }),
      ],
    }))
    expect(multiWithLegacy.alignment).toBe('conflict')
    expect(multiWithLegacy.hasConflict).toBe(true)

                                                                            
    for (const [label, reqPatch, votePatch] of [
      ['depth_insufficient', {}, { recharge_block_height: '100', reference_block_height: '100' }],
      ['inverted', {}, { recharge_block_height: '100', reference_block_height: '99' }],
      ['missing_fields', {}, { reference_block_hash: '' }],
      ['uppercase_hash', {}, { recharge_block_hash: 'A'.repeat(64) }],
      ['wrong_prefix', {}, { recharge_block_hash: prefixedHexA, reference_block_hash: prefixedHexB }],
      ['unsupported_chain', { native_chain: 'doge' }, {}],
    ] as const) {
      const bad = summarizeOriginalPassEvidence(mkReq({
        ...reqPatch,
        original_votes: [mkVote('0xbad', votePatch)],
      }))
      expect(bad.alignment, label).toBe('conflict')
      expect(bad.hasConflict, label).toBe(true)
    }

                                                                
    const multiOneInvalid = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '100', reference_block_hash: hC }),
      ],
    }))
    expect(multiOneInvalid.alignment).toBe('conflict')
    expect(multiOneInvalid.hasConflict).toBe(true)

                                                                        
    const leadingZero = summarizeOriginalPassEvidence(mkReq({
      original_votes: [
        mkVote('0xw1', { recharge_block_height: '100', recharge_block_hash: rawHexA, reference_block_height: '101', reference_block_hash: rawHexB }),
        mkVote('0xw2', { recharge_block_height: '0100', recharge_block_hash: rawHexA, reference_block_height: '102', reference_block_hash: hC }),
      ],
    }))
    expect(leadingZero.alignment).toBe('conflict')
    expect(leadingZero.hasConflict).toBe(true)
  })

  it('activates K=1 for eth/bnb/arb at chain activation height without relaxing base/btc/trx', () => {
    const act = PRODUCTION_FINALIZED_EVIDENCE_DEPTH_HEIGHT
    const pre = { chainId: PRODUCTION_CHAIN_ID, height: act - 1 }
    const post = { chainId: PRODUCTION_CHAIN_ID, height: act }
    const local = { chainId: LOCAL20_CHAIN_ID, height: 1 }

    for (const c of ['eth', 'bnb', 'arb'] as const) {
      expect(evidenceDepthK(c, pre)).toBe(64)
      expect(evidenceDepthK(c, post)).toBe(1)
      expect(evidenceDepthK(c, local)).toBe(1)
      expect(validateWitnessPassEvidence(c, {
        rechargeBlockHeight: '1000', rechargeBlockHash: prefixedHexA,
        referenceBlockHeight: '1000', referenceBlockHash: prefixedHexA,
      }, pre).ok).toBe(false)
      const okPost = validateWitnessPassEvidence(c, {
        rechargeBlockHeight: '1000', rechargeBlockHash: prefixedHexA,
        referenceBlockHeight: '1000', referenceBlockHash: prefixedHexA,
      }, post)
      expect(okPost.ok).toBe(true)
      expect(okPost.minDepthK).toBe(1)
      expect(okPost.depth).toBe(1n)
    }
    expect(evidenceDepthK('base', post)).toBe(64)
    expect(evidenceDepthK('btc', post)).toBe(2)
    expect(evidenceDepthK('trx', post)).toBe(20)
    expect(validateWitnessPassEvidence('base', {
      rechargeBlockHeight: '1000', rechargeBlockHash: prefixedHexA,
      referenceBlockHeight: '1062', referenceBlockHash: prefixedHexB,
    }, post).errorCode).toBe('depth_insufficient')

    const req = mkReq({
      request_id: 'req-eth-post',
      native_chain: 'eth',
      finalize_height: act,
      original_votes: [mkVote('0xw1', {
        request_id: 'req-eth-post',
        recharge_block_height: '26521041',
        recharge_block_hash: prefixedHexA,
        reference_block_height: '26521041',
        reference_block_hash: prefixedHexA,
      })],
    })
    const summaryPost = summarizeOriginalPassEvidence(req, post)
    expect(summaryPost.alignment).toBe('aligned')
    expect(summaryPost.hasConflict).toBe(false)
    expect(summaryPost.groups[0]?.validation.ok).toBe(true)
    expect(summaryPost.groups[0]?.validation.minDepthK).toBe(1)
  })
})
