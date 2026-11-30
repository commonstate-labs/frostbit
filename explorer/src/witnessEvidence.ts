import type { WitnessRequest, WitnessVote } from './types'
import { selectOriginalVotes } from './witnessTrace'

export type EvidenceChain = 'btc' | 'eth' | 'bnb' | 'base' | 'arb' | 'trx'

export type EvidenceReferenceHintKey = 'btc' | 'evmFinalized' | 'baseSafe' | 'trxSolidified'

export interface EvidenceChainSpec {
  chain: EvidenceChain
  minDepthK: number
  hashPrefixed: boolean
  referenceHintKey: EvidenceReferenceHintKey
}

export interface WitnessEvidenceContext {
  chainId?: number
  height?: number
}

export const LOCAL20_CHAIN_ID = 50120
export const PRODUCTION_CHAIN_ID = 51025
export const LOCAL20_FINALIZED_EVIDENCE_DEPTH_HEIGHT = 1
export const PRODUCTION_FINALIZED_EVIDENCE_DEPTH_HEIGHT = 6000

export interface WitnessEvidenceDraft {
  rechargeBlockHeight: string
  rechargeBlockHash: string
  referenceBlockHeight: string
  referenceBlockHash: string
}

export type WitnessEvidenceErrorCode =
  | 'unsupported_chain'
  | 'missing_fields'
  | 'invalid_recharge_height'
  | 'invalid_reference_height'
  | 'reference_before_recharge'
  | 'depth_insufficient'
  | 'invalid_recharge_hash'
  | 'invalid_reference_hash'

export interface WitnessEvidenceValidation {
  ok: boolean
  chain: EvidenceChain | ''
  minDepthK: number
  depth: bigint | null
  heightsInverted: boolean
  errorCode?: WitnessEvidenceErrorCode
  normalized: WitnessEvidenceDraft
}

const MAX_UINT64 = (1n << 64n) - 1n
const POSITIVE_UINT64_RE = /^[1-9]\d{0,19}$/
const RAW_32B_HEX_RE = /^[0-9a-f]{64}$/
const PREFIXED_32B_HEX_RE = /^0x[0-9a-f]{64}$/

const CHAIN_SPECS: Record<EvidenceChain, EvidenceChainSpec> = {
  btc: { chain: 'btc', minDepthK: 2, hashPrefixed: false, referenceHintKey: 'btc' },
  eth: { chain: 'eth', minDepthK: 64, hashPrefixed: true, referenceHintKey: 'evmFinalized' },
  bnb: { chain: 'bnb', minDepthK: 64, hashPrefixed: true, referenceHintKey: 'evmFinalized' },
  base: { chain: 'base', minDepthK: 64, hashPrefixed: true, referenceHintKey: 'baseSafe' },
  arb: { chain: 'arb', minDepthK: 64, hashPrefixed: true, referenceHintKey: 'evmFinalized' },
  trx: { chain: 'trx', minDepthK: 20, hashPrefixed: false, referenceHintKey: 'trxSolidified' },
}

export function normalizeEvidenceChain(raw?: string): EvidenceChain | '' {
  const s = (raw ?? '').trim().toLowerCase()
  if (s === 'btc' || s === 'eth' || s === 'bnb' || s === 'base' || s === 'arb' || s === 'trx') return s
  if (s === 'bsc') return 'bnb'
  if (s === 'arbitrum' || s === 'arbitrum-one' || s === 'arbitrum_one') return 'arb'
  if (s === 'tron') return 'trx'
  return ''
}

export function finalizedEvidenceDepthActivationHeight(chainId?: number): number {
  if (chainId === LOCAL20_CHAIN_ID) return LOCAL20_FINALIZED_EVIDENCE_DEPTH_HEIGHT
  if (chainId === PRODUCTION_CHAIN_ID) return PRODUCTION_FINALIZED_EVIDENCE_DEPTH_HEIGHT
  return 0
}

export function isFinalizedEvidenceDepthActive(ctx?: WitnessEvidenceContext): boolean {
  const act = finalizedEvidenceDepthActivationHeight(ctx?.chainId)
  return act > 0 && typeof ctx?.height === 'number' && Number.isFinite(ctx.height) && ctx.height >= act
}

function isFinalizedEvidenceDepthChain(chain: EvidenceChain): boolean {
  return chain === 'eth' || chain === 'bnb' || chain === 'arb'
}

export function evidenceDepthK(chainRaw?: string, ctx?: WitnessEvidenceContext): number {
  const chain = normalizeEvidenceChain(chainRaw)
  if (!chain) return 0
  if (isFinalizedEvidenceDepthChain(chain) && isFinalizedEvidenceDepthActive(ctx)) return 1
  return CHAIN_SPECS[chain].minDepthK
}

export function evidenceChainSpec(chainRaw?: string, ctx?: WitnessEvidenceContext): EvidenceChainSpec | null {
  const chain = normalizeEvidenceChain(chainRaw)
  if (!chain) return null
  const base = CHAIN_SPECS[chain]
  const minDepthK = evidenceDepthK(chain, ctx)
  return minDepthK === base.minDepthK ? base : { ...base, minDepthK }
}

export function emptyWitnessEvidenceDraft(): WitnessEvidenceDraft {
  return { rechargeBlockHeight: '', rechargeBlockHash: '', referenceBlockHeight: '', referenceBlockHash: '' }
}

function parsePositiveUint64(raw: string): bigint | null {
  if (!POSITIVE_UINT64_RE.test(raw)) return null
  const value = BigInt(raw)
  return value >= 1n && value <= MAX_UINT64 ? value : null
}

export function validateWitnessPassEvidence(
  chainRaw: string | undefined,
  input: Partial<WitnessEvidenceDraft>,
  ctx?: WitnessEvidenceContext,
): WitnessEvidenceValidation {
  const normalized: WitnessEvidenceDraft = {
    rechargeBlockHeight: (input.rechargeBlockHeight ?? '').trim(),
    rechargeBlockHash: (input.rechargeBlockHash ?? '').trim(),
    referenceBlockHeight: (input.referenceBlockHeight ?? '').trim(),
    referenceBlockHash: (input.referenceBlockHash ?? '').trim(),
  }
  const spec = evidenceChainSpec(chainRaw, ctx)
  if (!spec) {
    return { ok: false, chain: '', minDepthK: 0, depth: null, heightsInverted: false, errorCode: 'unsupported_chain', normalized }
  }
  const rechargeHeight = parsePositiveUint64(normalized.rechargeBlockHeight)
  const referenceHeight = parsePositiveUint64(normalized.referenceBlockHeight)
  const heightsInverted = rechargeHeight !== null && referenceHeight !== null && referenceHeight < rechargeHeight
  const depth = rechargeHeight !== null && referenceHeight !== null && !heightsInverted
    ? referenceHeight - rechargeHeight + 1n
    : null
  const fail = (errorCode: WitnessEvidenceErrorCode): WitnessEvidenceValidation => ({
    ok: false, chain: spec.chain, minDepthK: spec.minDepthK, depth, heightsInverted, errorCode, normalized,
  })
  if (!normalized.rechargeBlockHeight || !normalized.rechargeBlockHash || !normalized.referenceBlockHeight || !normalized.referenceBlockHash) {
    return fail('missing_fields')
  }
  if (rechargeHeight === null) return fail('invalid_recharge_height')
  if (referenceHeight === null) return fail('invalid_reference_height')
  if (heightsInverted) return fail('reference_before_recharge')
  if (depth === null || depth < BigInt(spec.minDepthK)) return fail('depth_insufficient')
  const hashRe = spec.hashPrefixed ? PREFIXED_32B_HEX_RE : RAW_32B_HEX_RE
  if (!hashRe.test(normalized.rechargeBlockHash)) return fail('invalid_recharge_hash')
  if (!hashRe.test(normalized.referenceBlockHash)) return fail('invalid_reference_hash')
  return { ok: true, chain: spec.chain, minDepthK: spec.minDepthK, depth, heightsInverted: false, normalized }
}

export type WitnessPassEvidenceStatus = 'groups' | 'legacy_only' | 'pruned' | 'none'

export type WitnessPassEvidenceAlignment = 'aligned' | 'multi_ref' | 'conflict'

export interface WitnessPassEvidenceGroup {
  key: string
  evidence: WitnessEvidenceDraft
  validation: WitnessEvidenceValidation
  votes: WitnessVote[]
  voters: string[]
}

export interface WitnessPassEvidenceSummary {
  status: WitnessPassEvidenceStatus
  alignment: WitnessPassEvidenceAlignment | null
  groups: WitnessPassEvidenceGroup[]
  missingEvidenceVotes: WitnessVote[]
  totalPassVotes: number
  prunedPassCount: number
  hasConflict: boolean
  chainSpec: EvidenceChainSpec | null
}

function isPassVote(vote: WitnessVote): boolean {
  const status = String(vote.status || '').toUpperCase()
  if (status === 'VOTE_PASS') return true
  if (status === 'VOTE_FAIL' || status === 'VOTE_ABSTAIN' || status === 'FAIL' || status === 'ABSTAIN') return false
  return vote.vote_type === 0
}

function normalizeHeightField(value: string | number | undefined | null): string {
  if (value === undefined || value === null) return ''
  const raw = String(value).trim()
  return !raw || raw === '0' ? '' : raw
}

function compareText(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0
}

function compareHeight(a: string, b: string): number {
  const ai = parsePositiveUint64(a), bi = parsePositiveUint64(b)
  if ((ai !== null) !== (bi !== null)) return ai !== null ? -1 : 1
  if (ai !== null && bi !== null) return ai < bi ? -1 : ai > bi ? 1 : 0
  return compareText(a, b)
}

function classifyAlignment(groups: WitnessPassEvidenceGroup[], missingEvidenceVotes: WitnessVote[]): WitnessPassEvidenceAlignment | null {
  if (groups.length === 0) return null
  if (missingEvidenceVotes.length > 0 || groups.some(g => !g.validation.ok)) return 'conflict'
  const base = groups[0].validation.normalized
  const hashByHeight = new Map<string, string>([[base.rechargeBlockHeight, base.rechargeBlockHash]])
  for (const g of groups) {
    const ev = g.validation.normalized
    if (ev.rechargeBlockHeight !== base.rechargeBlockHeight || ev.rechargeBlockHash !== base.rechargeBlockHash) return 'conflict'
    const seen = hashByHeight.get(ev.referenceBlockHeight)
    if (seen !== undefined && seen !== ev.referenceBlockHash) return 'conflict'
    hashByHeight.set(ev.referenceBlockHeight, ev.referenceBlockHash)
  }
  return groups.length === 1 ? 'aligned' : 'multi_ref'
}

export function summarizeOriginalPassEvidence(req: WitnessRequest, ctx?: WitnessEvidenceContext): WitnessPassEvidenceSummary {
  const chainSpec = evidenceChainSpec(req.native_chain, ctx)
  const passVotes = selectOriginalVotes(req).filter(isPassVote)
  const missingEvidenceVotes: WitnessVote[] = []
  const groupMap = new Map<string, WitnessPassEvidenceGroup>()

  for (const vote of passVotes) {
    const evidence: WitnessEvidenceDraft = {
      rechargeBlockHeight: normalizeHeightField(vote.recharge_block_height),
      rechargeBlockHash: (vote.recharge_block_hash ?? '').trim(),
      referenceBlockHeight: normalizeHeightField(vote.reference_block_height),
      referenceBlockHash: (vote.reference_block_hash ?? '').trim(),
    }
    if (!evidence.rechargeBlockHeight && !evidence.rechargeBlockHash && !evidence.referenceBlockHeight && !evidence.referenceBlockHash) {
      missingEvidenceVotes.push(vote)
      continue
    }
    const key = JSON.stringify([evidence.rechargeBlockHeight, evidence.rechargeBlockHash, evidence.referenceBlockHeight, evidence.referenceBlockHash])
    const existing = groupMap.get(key)
    if (existing) {
      existing.votes.push(vote)
      existing.voters.push(vote.witness_address)
    } else {
      groupMap.set(key, {
        key,
        evidence,
        validation: validateWitnessPassEvidence(req.native_chain, evidence, ctx),
        votes: [vote],
        voters: [vote.witness_address],
      })
    }
  }

  const groups = Array.from(groupMap.values()).sort((a, b) =>
    b.votes.length - a.votes.length ||
    compareHeight(a.evidence.rechargeBlockHeight, b.evidence.rechargeBlockHeight) ||
    compareHeight(a.evidence.referenceBlockHeight, b.evidence.referenceBlockHeight) ||
    compareText(a.evidence.rechargeBlockHash, b.evidence.rechargeBlockHash) ||
    compareText(a.evidence.referenceBlockHash, b.evidence.referenceBlockHash),
  )

  const noOriginalSources = !(req.original_votes?.length || req.original_positions?.length || req.votes?.length)
  const rawPassCount = Number(req.pass_count || 0)
  const prunedPassCount = passVotes.length === 0 && rawPassCount > 0 && noOriginalSources ? rawPassCount : 0
  const status: WitnessPassEvidenceStatus = groups.length > 0 ? 'groups'
    : missingEvidenceVotes.length > 0 ? 'legacy_only'
      : prunedPassCount > 0 ? 'pruned' : 'none'
  const alignment = classifyAlignment(groups, missingEvidenceVotes)

  return {
    status,
    alignment,
    groups,
    missingEvidenceVotes,
    totalPassVotes: passVotes.length,
    prunedPassCount,
    hasConflict: alignment === 'conflict',
    chainSpec,
  }
}
