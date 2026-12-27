import type { WitnessConfig } from './api'
import type { ExternalFinalityProgress, PendingDeposit } from './deposit'
import type { ExternalWalletConnection } from './externalWalletGateway'
import { describeRechargeStageProgress } from './rechargeStageProgress'
import type { WitnessRequest } from './types'

export type DepositStepId = 'ext_tx' | 'ext_finality' | 'dex_submit' | 'witness_vote' | 'challenge_window' | 'credited'
export type DepositStepState = 'done' | 'active' | 'pending' | 'failed' | 'skipped' | 'paused'
export type DepositExternalState = 'idle' | 'checking' | 'pending' | 'unavailable' | 'complete' | 'failed' | 'timeout'
export type DepositOverallPhase =
  | 'awaiting_tx'
  | 'ext_pending'
  | 'ext_finalizing'
  | 'ext_failed'
  | 'awaiting_dex'
  | 'witness_selection'
  | 'witness_voting'
  | 'witness_grace'
  | 'challenge_period'
  | 'arbitration'
  | 'shelved'
  | 'credited'
  | 'rejected'

export interface EtaRange {
  minSec: number
  maxSec: number
}

export interface DepositStepItem {
  id: DepositStepId
  state: DepositStepState
  targetHeight?: number
  remainingBlocks?: number
  votedCount?: number
  selectedCount?: number
  dueReached?: boolean
  etaRange?: EtaRange
}

export interface DepositEta {
  kind: 'range' | 'stage_only' | 'overdue' | 'uncertain' | 'done' | 'failed'
  minSec?: number
  maxSec?: number
  targetHeight?: number
  remainingBlocks?: number
  dueReached?: boolean
  blockSeconds: number
  breakdown: {
    external?: EtaRange
    witness?: EtaRange
    challenge?: EtaRange
  }
}

export interface DepositStatusModel {
  overallPhase: DepositOverallPhase
  percent: number
  steps: DepositStepItem[]
  eta: DepositEta
}

export interface ChainFinalitySpec {
  minSec: number
  maxSec: number
  confirmKey: string
}

export const CHAIN_FINALITY_SPECS: Record<string, ChainFinalitySpec> = {
  ETH: { minSec: 780, maxSec: 900, confirmKey: 'depositStatus.confirmEth' },
  ARB: { minSec: 780, maxSec: 900, confirmKey: 'depositStatus.confirmArb' },
  BNB: { minSec: 15, maxSec: 60, confirmKey: 'depositStatus.confirmBnb' },
  BASE: { minSec: 60, maxSec: 180, confirmKey: 'depositStatus.confirmBase' },
  TRX: { minSec: 60, maxSec: 120, confirmKey: 'depositStatus.confirmTrx' },
  BTC: { minSec: 1200, maxSec: 1800, confirmKey: 'depositStatus.confirmBtc' },
}

export interface LocalPendingDepositEntry {
  storageKey: string
  record: PendingDeposit
}

export interface LiveDepositSession {
  chain: string
  txHash: string
  connection: ExternalWalletConnection
  pending?: PendingDeposit
  assetLabel?: string
  amountDisplay?: string
  startedAtMs?: number
}

let liveSession: LiveDepositSession | null = null

function normHash(value: string): string {
  return value.trim().replace(/^0x/i, '').toLowerCase()
}

                                                                             
                                                                   
export function setLiveDepositSession(session: LiveDepositSession | null): void {
  liveSession = session
}

export function getLiveDepositSession(chain: string, txHash: string): LiveDepositSession | null {
  if (!liveSession) return null
  if (liveSession.chain.toUpperCase() !== chain.toUpperCase()) return null
  if (normHash(liveSession.txHash) !== normHash(txHash)) return null
  return liveSession
}

export function clearLiveDepositSession(chain?: string, txHash?: string): void {
  if (!liveSession) return
  if (chain && txHash && (liveSession.chain.toUpperCase() !== chain.toUpperCase() || normHash(liveSession.txHash) !== normHash(txHash))) return
  liveSession = null
}

function posInt(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined
}

export function readLocalPendingDeposits(filter?: { chain?: string; txHash?: string }): LocalPendingDepositEntry[] {
  if (typeof localStorage === 'undefined') return []
  const wantChain = filter?.chain?.trim().toUpperCase()
  const wantHash = filter?.txHash ? normHash(filter.txHash) : ''
  const out: LocalPendingDepositEntry[] = []
  try {
    for (let i = 0; i < localStorage.length && out.length < 32; i++) {
      const key = localStorage.key(i)
      if (!key || !key.startsWith('dex-pending-deposit-v1:') || key.includes(':archive:')) continue
      const raw = localStorage.getItem(key)
      if (!raw || raw.length > 4096) continue
      const parsed = JSON.parse(raw) as PendingDeposit
      if (!parsed?.intent?.chain || typeof parsed.hash !== 'string' || !parsed.hash) continue
      if (wantChain && parsed.intent.chain.toUpperCase() !== wantChain) continue
      if (wantHash && normHash(parsed.hash) !== wantHash) continue
      out.push({ storageKey: key, record: parsed })
    }
  } catch {                                         }
  return out
}

export function buildDepositStatusModel(input: {
  chain: string
  hasTxHash: boolean
  externalState: DepositExternalState
  eventLocated: boolean
  request?: WitnessRequest | null
  externalFinality?: ExternalFinalityProgress | null
  currentHeight?: number
  blockSeconds?: number
  witnessConfig?: WitnessConfig | null
  startedAtMs?: number
  nowMs?: number
}): DepositStatusModel {
  const chain = (input.chain || '').trim().toUpperCase()
  const spec = CHAIN_FINALITY_SPECS[chain]
  const blockSeconds = posInt(input.blockSeconds) ?? 5
  const cur = posInt(input.currentHeight)
  const req = input.request ?? null
  const cfg = input.witnessConfig ?? null
  const votingBlocks = posInt(cfg?.voting_period_blocks)
  const graceBlocks = posInt(cfg?.vote_grace_period_blocks) ?? 1
  const challengeBlocks = posInt(cfg?.challenge_period_blocks)
  const beaconDepth = posInt(cfg?.selection_beacon_depth) ?? 6
  const beaconMix = posInt(cfg?.beacon_mix_blocks) ?? 3
  const selectionBlocks = beaconDepth + Math.max(0, beaconMix - 1)
  const nowMs = input.nowMs ?? Date.now()
  const elapsedSec = input.startedAtMs !== undefined && input.startedAtMs >= 0 && nowMs >= input.startedAtMs ? Math.floor((nowMs - input.startedAtMs) / 1000) : 0

  const stepMap = new Map<DepositStepId, DepositStepItem>([
    ['ext_tx', { id: 'ext_tx', state: 'pending' }],
    ['ext_finality', { id: 'ext_finality', state: 'pending' }],
    ['dex_submit', { id: 'dex_submit', state: 'pending' }],
    ['witness_vote', { id: 'witness_vote', state: 'pending' }],
    ['challenge_window', { id: 'challenge_window', state: 'pending' }],
    ['credited', { id: 'credited', state: 'pending' }],
  ])
  const setStep = (id: DepositStepId, patch: Partial<DepositStepItem>) => {
    stepMap.set(id, { ...stepMap.get(id)!, ...patch })
  }
  const finish = (overallPhase: DepositOverallPhase, percent: number, eta: DepositEta): DepositStatusModel => ({
    overallPhase,
    percent,
    steps: ['ext_tx', 'ext_finality', 'dex_submit', 'witness_vote', 'challenge_window', 'credited'].map(id => stepMap.get(id as DepositStepId)!),
    eta,
  })

  if (req) {
    setStep('ext_tx', { state: 'done' })
    setStep('ext_finality', { state: 'done' })
    setStep('dex_submit', { state: 'done' })
    const status = (req.status || '').toUpperCase()
    const stage = describeRechargeStageProgress(req, cur)

    if (status === 'RECHARGE_FINALIZED') {
      const hadChallenge = Boolean(req.challenge_id || posInt(req.challenge_publicity_deadline_height) || posInt(req.deadline_height))
      setStep('witness_vote', { state: 'done' })
      setStep('challenge_window', { state: hadChallenge ? 'done' : 'skipped' })
      setStep('credited', { state: 'done', targetHeight: posInt(req.finalize_height) })
      return finish('credited', 100, { kind: 'done', blockSeconds, targetHeight: posInt(req.finalize_height), breakdown: {} })
    }
    if (status === 'RECHARGE_REJECTED') {
      const hadChallenge = Boolean(req.challenge_id || posInt(req.challenge_publicity_deadline_height))
      setStep('witness_vote', { state: hadChallenge ? 'done' : 'failed' })
      setStep('challenge_window', { state: hadChallenge ? 'failed' : 'skipped' })
      setStep('credited', { state: 'failed', targetHeight: posInt(req.finalize_height || req.challenge_finalize_height) })
      return finish('rejected', 100, { kind: 'failed', blockSeconds, targetHeight: posInt(req.finalize_height || req.challenge_finalize_height), breakdown: {} })
    }
    if (status === 'RECHARGE_SHELVED') {
      setStep('witness_vote', { state: 'paused', targetHeight: posInt(req.shelve_height) })
      return finish('shelved', 55, { kind: 'uncertain', blockSeconds, targetHeight: posInt(req.shelve_height), breakdown: {} })
    }
    if (status === 'RECHARGE_CHALLENGED' || status === 'RECHARGE_ARBITRATION') {
      setStep('witness_vote', { state: 'done' })
      setStep('challenge_window', {
        state: 'paused',
        targetHeight: stage?.targetHeight,
        remainingBlocks: stage?.remainingBlocks,
        dueReached: stage?.dueReached,
      })
      return finish('arbitration', 82, {
        kind: 'uncertain',
        blockSeconds,
        targetHeight: stage?.targetHeight,
        remainingBlocks: stage?.remainingBlocks,
        dueReached: stage?.dueReached,
        breakdown: {},
      })
    }
    if (status === 'RECHARGE_CHALLENGE_PERIOD') {
      const targetHeight = stage?.targetHeight
      const rem = stage?.remainingBlocks ?? (targetHeight && !cur ? challengeBlocks : undefined)
      const etaRange = rem !== undefined ? { minSec: rem * blockSeconds, maxSec: rem * blockSeconds } : undefined
      setStep('witness_vote', { state: 'done' })
      setStep('challenge_window', {
        state: 'active',
        targetHeight,
        remainingBlocks: stage?.remainingBlocks,
        dueReached: stage?.dueReached,
        etaRange,
      })
      if (stage?.dueReached) {
        return finish('challenge_period', 92, {
          kind: 'range',
          minSec: 0,
          maxSec: blockSeconds,
          targetHeight,
          dueReached: true,
          blockSeconds,
          breakdown: { challenge: { minSec: 0, maxSec: blockSeconds } },
        })
      }
      if (etaRange) {
        return finish('challenge_period', 82, {
          kind: 'range',
          minSec: etaRange.minSec,
          maxSec: etaRange.maxSec,
          targetHeight,
          remainingBlocks: stage?.remainingBlocks ?? rem,
          blockSeconds,
          breakdown: { challenge: etaRange },
        })
      }
      return finish('challenge_period', 82, { kind: 'stage_only', targetHeight, blockSeconds, breakdown: {} })
    }
    if (status === 'RECHARGE_CONSENSUS_PASS' || status === 'RECHARGE_CONSENSUS_FAIL') {
      const targetHeight = stage?.targetHeight
      const graceRem = stage?.remainingBlocks ?? (stage?.dueReached ? 0 : graceBlocks)
      const isPass = status === 'RECHARGE_CONSENSUS_PASS'
      const witnessEta = { minSec: graceRem * blockSeconds, maxSec: graceRem * blockSeconds }
      setStep('witness_vote', { state: 'active', targetHeight, remainingBlocks: stage?.remainingBlocks, dueReached: stage?.dueReached, etaRange: witnessEta })
      if (!isPass) {
        setStep('challenge_window', { state: 'skipped' })
        return finish('witness_grace', 72, {
          kind: 'stage_only',
          targetHeight,
          remainingBlocks: stage?.remainingBlocks,
          dueReached: stage?.dueReached,
          blockSeconds,
          breakdown: { witness: witnessEta },
        })
      }
      if (challengeBlocks) {
        const challengeEta = { minSec: challengeBlocks * blockSeconds, maxSec: challengeBlocks * blockSeconds }
        setStep('challenge_window', { state: 'pending', etaRange: challengeEta })
        return finish('witness_grace', 70, {
          kind: 'range',
          minSec: witnessEta.minSec + challengeEta.minSec,
          maxSec: witnessEta.maxSec + challengeEta.maxSec,
          targetHeight,
          remainingBlocks: stage?.remainingBlocks,
          dueReached: stage?.dueReached,
          blockSeconds,
          breakdown: { witness: witnessEta, challenge: challengeEta },
        })
      }
      return finish('witness_grace', 70, { kind: 'stage_only', targetHeight, remainingBlocks: stage?.remainingBlocks, dueReached: stage?.dueReached, blockSeconds, breakdown: { witness: witnessEta } })
    }
    if (status === 'RECHARGE_VOTING') {
      const targetHeight = stage?.targetHeight
      const voteRem = stage?.remainingBlocks ?? (stage?.dueReached ? 0 : votingBlocks)
      const witnessEta = voteRem !== undefined
        ? { minSec: graceBlocks * blockSeconds, maxSec: (voteRem + graceBlocks) * blockSeconds }
        : undefined
      setStep('witness_vote', {
        state: 'active',
        targetHeight,
        remainingBlocks: stage?.remainingBlocks,
        dueReached: stage?.dueReached,
        votedCount: stage?.votedCount,
        selectedCount: stage?.selectedCount,
        etaRange: witnessEta,
      })
      if (witnessEta && challengeBlocks) {
        const challengeEta = { minSec: challengeBlocks * blockSeconds, maxSec: challengeBlocks * blockSeconds }
        setStep('challenge_window', { state: 'pending', etaRange: challengeEta })
        return finish('witness_voting', 60, {
          kind: 'range',
          minSec: witnessEta.minSec + challengeEta.minSec,
          maxSec: witnessEta.maxSec + challengeEta.maxSec,
          targetHeight,
          remainingBlocks: stage?.remainingBlocks,
          dueReached: stage?.dueReached,
          blockSeconds,
          breakdown: { witness: witnessEta, challenge: challengeEta },
        })
      }
      return finish('witness_voting', 60, { kind: 'stage_only', targetHeight, remainingBlocks: stage?.remainingBlocks, dueReached: stage?.dueReached, blockSeconds, breakdown: { ...(witnessEta ? { witness: witnessEta } : {}) } })
    }
                                                                               
    const targetHeight = stage?.targetHeight
    const selRem = stage?.remainingBlocks ?? (stage?.dueReached ? 0 : selectionBlocks)
    const witnessEta = votingBlocks !== undefined
      ? { minSec: (selRem + graceBlocks) * blockSeconds, maxSec: (selRem + votingBlocks + graceBlocks) * blockSeconds }
      : undefined
    setStep('witness_vote', {
      state: 'active',
      targetHeight,
      remainingBlocks: stage?.remainingBlocks,
      dueReached: stage?.dueReached,
      etaRange: witnessEta,
    })
    if (witnessEta && challengeBlocks) {
      const challengeEta = { minSec: challengeBlocks * blockSeconds, maxSec: challengeBlocks * blockSeconds }
      setStep('challenge_window', { state: 'pending', etaRange: challengeEta })
      return finish('witness_selection', 48, {
        kind: 'range',
        minSec: witnessEta.minSec + challengeEta.minSec,
        maxSec: witnessEta.maxSec + challengeEta.maxSec,
        targetHeight,
        remainingBlocks: stage?.remainingBlocks,
        dueReached: stage?.dueReached,
        blockSeconds,
        breakdown: { witness: witnessEta, challenge: challengeEta },
      })
    }
    return finish('witness_selection', 48, { kind: 'stage_only', targetHeight, remainingBlocks: stage?.remainingBlocks, dueReached: stage?.dueReached, blockSeconds, breakdown: {} })
  }

                                  
  const dexWitnessEta: EtaRange | undefined = votingBlocks !== undefined
    ? { minSec: (selectionBlocks + graceBlocks) * blockSeconds, maxSec: (selectionBlocks + votingBlocks + graceBlocks) * blockSeconds }
    : undefined
  const dexChallengeEta: EtaRange | undefined = challengeBlocks
    ? { minSec: challengeBlocks * blockSeconds, maxSec: challengeBlocks * blockSeconds }
    : undefined
  if (dexWitnessEta) setStep('witness_vote', { etaRange: dexWitnessEta })
  if (dexChallengeEta) setStep('challenge_window', { etaRange: dexChallengeEta })

  if (input.externalState === 'failed') {
    setStep('ext_tx', { state: 'failed' })
    return finish('ext_failed', 100, { kind: 'failed', blockSeconds, breakdown: {} })
  }
  if (!input.hasTxHash) {
    const extEta = spec ? { minSec: spec.minSec, maxSec: spec.maxSec } : undefined
    if (extEta) setStep('ext_finality', { etaRange: extEta })
    if (extEta && dexWitnessEta && dexChallengeEta) {
      return finish('awaiting_tx', 6, {
        kind: 'range',
        minSec: extEta.minSec + dexWitnessEta.minSec + dexChallengeEta.minSec,
        maxSec: extEta.maxSec + dexWitnessEta.maxSec + dexChallengeEta.maxSec,
        blockSeconds,
        breakdown: { external: extEta, witness: dexWitnessEta, challenge: dexChallengeEta },
      })
    }
    return finish('awaiting_tx', 6, { kind: extEta ? 'range' : 'uncertain', ...(extEta ? { minSec: extEta.minSec, maxSec: extEta.maxSec } : {}), blockSeconds, breakdown: { ...(extEta ? { external: extEta } : {}) } })
  }

  const confirmed = input.externalState === 'complete' || input.eventLocated
  const fin = input.externalFinality ?? null
  const reachedFrontier = fin?.reachedFrontier === true
  const remBlocks = fin?.remainingToFrontier
  const chainLiveExtEta = (): EtaRange | undefined => {
    if (remBlocks === undefined || remBlocks <= 0) return undefined
    if (chain === 'ETH') { const s = remBlocks * 12; return { minSec: s, maxSec: s } }
    if (chain === 'BASE') { const s = remBlocks * 2; return { minSec: s, maxSec: s } }
    if (chain === 'BNB') return { minSec: 10, maxSec: 60 }
    return undefined
  }
  const liveExt = confirmed && !reachedFrontier ? chainLiveExtEta() : undefined
  if (confirmed && reachedFrontier) {
    setStep('ext_tx', { state: 'done' })
    setStep('ext_finality', { state: 'done' })
    setStep('dex_submit', { state: 'active' })
    if (dexWitnessEta && dexChallengeEta) {
      return finish('awaiting_dex', 36, {
        kind: 'range',
        minSec: dexWitnessEta.minSec + dexChallengeEta.minSec,
        maxSec: dexWitnessEta.maxSec + dexChallengeEta.maxSec,
        blockSeconds,
        breakdown: { witness: dexWitnessEta, challenge: dexChallengeEta },
      })
    }
    return finish('awaiting_dex', 36, { kind: 'uncertain', blockSeconds, breakdown: { ...(dexWitnessEta ? { witness: dexWitnessEta } : {}) } })
  }
  setStep('ext_tx', { state: confirmed ? 'done' : 'active' })
  setStep('ext_finality', { state: confirmed ? 'active' : 'pending' })
  setStep('dex_submit', { state: 'pending' })

  const overdue = !liveExt && Boolean(spec && elapsedSec > spec.maxSec)
  const extRem: EtaRange | undefined = liveExt ?? (spec
    ? { minSec: Math.max(0, spec.minSec - elapsedSec), maxSec: Math.max(0, spec.maxSec - elapsedSec) }
    : undefined)
  if (extRem && !overdue) setStep('ext_finality', { etaRange: extRem })

  const phase: DepositOverallPhase = confirmed ? 'ext_finalizing' : 'ext_pending'
  const percent = confirmed ? 24 : 14
  if (overdue) {
    return finish(phase, percent, {
      kind: 'overdue',
      blockSeconds,
      breakdown: { ...(dexWitnessEta ? { witness: dexWitnessEta } : {}), ...(dexChallengeEta ? { challenge: dexChallengeEta } : {}) },
    })
  }
  if (extRem && dexWitnessEta && dexChallengeEta) {
    return finish(phase, percent, {
      kind: 'range',
      minSec: extRem.minSec + dexWitnessEta.minSec + dexChallengeEta.minSec,
      maxSec: extRem.maxSec + dexWitnessEta.maxSec + dexChallengeEta.maxSec,
      blockSeconds,
      breakdown: { external: extRem, witness: dexWitnessEta, challenge: dexChallengeEta },
    })
  }
  if (extRem) {
    return finish(phase, percent, {
      kind: 'range',
      minSec: extRem.minSec,
      maxSec: extRem.maxSec,
      blockSeconds,
      breakdown: { external: extRem, ...(dexWitnessEta ? { witness: dexWitnessEta } : {}) },
    })
  }
  return finish(phase, percent, { kind: 'uncertain', blockSeconds, breakdown: {} })
}

function formatSingleSeconds(sec: number, zh: boolean): string {
  const s = Math.max(0, Math.round(sec))
  if (s < 60) return zh ? `${Math.max(5, s)} 秒` : `${Math.max(5, s)}s`
  const mins = Math.round(s / 60)
  if (mins < 60) return zh ? `${mins} 分钟` : `${mins} min`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  if (remMins === 0) return zh ? `${hours} 小时` : `${hours}h`
  return zh ? `${hours} 小时 ${remMins} 分钟` : `${hours}h ${remMins}m`
}

export function formatEtaRange(range: EtaRange | undefined, zh: boolean): string {
  if (!range) return ''
  const minS = Math.max(0, Math.round(range.minSec))
  const maxS = Math.max(minS, Math.round(range.maxSec))
  if (maxS === 0) return zh ? '即将推进' : 'imminent'
  if (maxS < 60) return zh ? '1 分钟内' : '< 1 min'
  const minM = Math.max(1, Math.floor(minS / 60))
  const maxM = Math.max(minM, Math.ceil(maxS / 60))
  if (minM === maxM || maxM - minM <= 1 && maxM <= 5 && minS === maxS) {
    return zh ? `约 ${formatSingleSeconds(maxS, true)}` : `~${formatSingleSeconds(maxS, false)}`
  }
  if (maxM < 60) {
    if (minM === maxM) return zh ? `约 ${minM} 分钟` : `~${minM} min`
    return zh ? `约 ${minM}–${maxM} 分钟` : `~${minM}–${maxM} min`
  }
  const left = formatSingleSeconds(minS, zh)
  const right = formatSingleSeconds(maxS, zh)
  return left === right ? (zh ? `约 ${left}` : `~${left}`) : (zh ? `约 ${left}–${right}` : `~${left}–${right}`)
}
