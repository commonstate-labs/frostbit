import type { WitnessRequest } from './types'

export type RechargeStageKind =
  | 'pending_selection'
  | 'voting'
  | 'consensus_pass'
  | 'consensus_fail'
  | 'challenge_period'
  | 'arbitration_pending_selection'
  | 'arbitration_active'
  | 'shelved'

export interface RechargeStageProgress {
  kind: RechargeStageKind
  targetHeight?: number
  deadlineHeight?: number
  shelveHeight?: number
  votedCount?: number
  selectedCount?: number
  remainingBlocks?: number
  dueReached?: boolean
}

type TranslateFn = (key: string, params?: Record<string, string | number>) => string

function positiveInt(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined
}

function attachRemaining(
  base: RechargeStageProgress,
  currentHeight?: number,
): RechargeStageProgress {
  const cur = positiveInt(currentHeight)
  const target = base.targetHeight
  if (!cur || !target) return base
  if (cur < target) return { ...base, remainingBlocks: target - cur, dueReached: false }
  return { ...base, dueReached: true }
}

export function describeRechargeStageProgress(
  req?: WitnessRequest | null,
  currentHeight?: number,
): RechargeStageProgress | null {
  if (!req) return null
  const status = (req.status || '').toUpperCase()
  if (!status || status === 'RECHARGE_FINALIZED' || status === 'RECHARGE_REJECTED') return null

  if (status === 'RECHARGE_PENDING_SELECTION' || status === 'RECHARGE_PENDING') {
    const targetHeight = positiveInt(req.selection_ready_height) ?? positiveInt(req.selection_height)
    return targetHeight ? attachRemaining({ kind: 'pending_selection', targetHeight }, currentHeight) : null
  }
  if (status === 'RECHARGE_VOTING') {
    const targetHeight = positiveInt(req.deadline_height)
    if (!targetHeight) return null
    const selectedCount = req.selected_witnesses?.length || 0
    const votedCount = (req.pass_count || 0) + (req.fail_count || 0) + (req.abstain_count || 0)
    return attachRemaining(
      selectedCount > 0
        ? { kind: 'voting', targetHeight, votedCount, selectedCount }
        : { kind: 'voting', targetHeight },
      currentHeight,
    )
  }
  if (status === 'RECHARGE_CONSENSUS_PASS' || status === 'RECHARGE_CONSENSUS_FAIL') {
    const targetHeight = positiveInt(req.vote_accept_until_height)
    if (!targetHeight) return null
    return attachRemaining(
      { kind: status === 'RECHARGE_CONSENSUS_PASS' ? 'consensus_pass' : 'consensus_fail', targetHeight },
      currentHeight,
    )
  }
  if (status === 'RECHARGE_CHALLENGE_PERIOD') {
    const deadlineHeight = positiveInt(req.deadline_height)
    if (!deadlineHeight) return null
    return attachRemaining(
      { kind: 'challenge_period', deadlineHeight, targetHeight: deadlineHeight + 1 },
      currentHeight,
    )
  }
  if (status === 'RECHARGE_CHALLENGED' || status === 'RECHARGE_ARBITRATION') {
    if ((req.challenge_status || '').toUpperCase() === 'CHALLENGE_PENDING_SELECTION') {
      const targetHeight = positiveInt(req.challenge_selection_ready_height) ?? positiveInt(req.challenge_selection_height)
      return targetHeight ? attachRemaining({ kind: 'arbitration_pending_selection', targetHeight }, currentHeight) : null
    }
    const targetHeight = positiveInt(req.challenge_deadline_height)
    return targetHeight ? attachRemaining({ kind: 'arbitration_active', targetHeight }, currentHeight) : null
  }
  if (status === 'RECHARGE_SHELVED') {
    const shelveHeight = positiveInt(req.shelve_height)
    return shelveHeight ? { kind: 'shelved', shelveHeight } : null
  }
  return null
}

export function formatRechargeStageProgress(
  req: WitnessRequest | null | undefined,
  currentHeight: number | undefined,
  t: TranslateFn,
): string {
  const stage = describeRechargeStageProgress(req, currentHeight)
  if (!stage) return ''
  let text = ''
  switch (stage.kind) {
    case 'pending_selection':
      text = t('bridge.stageProgress.pendingSelection', { height: stage.targetHeight! })
      break
    case 'voting':
      text = stage.selectedCount
        ? t('bridge.stageProgress.votingWithCount', { voted: stage.votedCount ?? 0, total: stage.selectedCount, height: stage.targetHeight! })
        : t('bridge.stageProgress.voting', { height: stage.targetHeight! })
      break
    case 'consensus_pass':
      text = t('bridge.stageProgress.consensusPass', { height: stage.targetHeight! })
      break
    case 'consensus_fail':
      text = t('bridge.stageProgress.consensusFail', { height: stage.targetHeight! })
      break
    case 'challenge_period':
      text = t('bridge.stageProgress.challengePeriod', { deadline: stage.deadlineHeight!, finalize: stage.targetHeight! })
      break
    case 'arbitration_pending_selection':
      text = t('bridge.stageProgress.arbitrationPendingSelection', { height: stage.targetHeight! })
      break
    case 'arbitration_active':
      text = t('bridge.stageProgress.arbitrationActive', { height: stage.targetHeight! })
      break
    case 'shelved':
      return t('bridge.stageProgress.shelved', { height: stage.shelveHeight! })
  }
  const cur = positiveInt(currentHeight)
  if (cur && stage.targetHeight) {
    text += stage.dueReached
      ? t('bridge.stageProgress.dueReachedSuffix', { height: stage.targetHeight })
      : t('bridge.stageProgress.remainingSuffix', { current: cur, remaining: stage.remainingBlocks! })
  }
  return text
}
