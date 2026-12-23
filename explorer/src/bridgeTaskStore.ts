import { reactive, readonly } from 'vue'
import { fetchWalletTransactionReceipt, fetchWithdrawResult, fetchWitnessRequests } from './api'
import { baseHttp } from './explorerStore'
import { describeRechargeStageProgress } from './rechargeStageProgress'

export type BridgeTaskKind = 'withdraw' | 'deposit'
export type BridgeTaskPhase =
  | 'submitted'
  | 'queued'
  | 'processing'
  | 'ready_to_claim'
  | 'signed_btc'
  | 'ext_pending'
  | 'witnessing'
  | 'completed'
  | 'failed'
  | 'cancelled'

export interface BridgeTask {
  id: string
  kind: BridgeTaskKind
  chain: string
  asset?: string
  amountText?: string
  phase: BridgeTaskPhase
  stageText?: string
  requestTxId?: string
  withdrawId?: string
  nativeTxHash?: string
  depositEventIndex?: number
  nativeVout?: number
  witnessRequestId?: string
  updatedAt: number
  createdAt: number
}

const MAX_TASKS = 8
const MAX_AGE_MS = 7 * 24 * 60 * 60 * 1000
const BACKOFF_MS = [10_000, 15_000, 30_000] as const
const MAX_ACTIVE_POLL = 3

const state = reactive({
  tasks: [] as BridgeTask[],
  expanded: false,
})

export const bridgeTaskState = readonly(state)

let scopeOrigin = ''
let scopeAddress = ''
let currentNode = ''
let currentTab = ''
let pollTimer: ReturnType<typeof setTimeout> | undefined
let pollInFlight = false
let pollAbort: AbortController | undefined
let backoffIdx = 0
let visibilityBound = false

export interface UpsertBridgeTaskOptions {
  expectedOwner?: string
  updateOnly?: boolean
}

function normalizeOwner(address?: string): string {
  return (address || '').trim().toLowerCase()
}

function storageKey(origin: string, address: string): string {
  return `dex-bridge-tasks-v1:${origin || 'default'}:${address.toLowerCase()}`
}

export function isBridgeTaskTerminal(phase: BridgeTaskPhase): boolean {
  return phase === 'completed' || phase === 'failed' || phase === 'cancelled'
}

export function isBridgeTaskNeedsPoll(task: BridgeTask): boolean {
  if (isBridgeTaskTerminal(task.phase)) return false
  if (task.phase === 'ready_to_claim' || task.phase === 'signed_btc') return false
  if (task.kind === 'withdraw') return Boolean(task.withdrawId || task.requestTxId)
  return Boolean(task.witnessRequestId || (task.chain && task.nativeTxHash && (task.depositEventIndex !== undefined || task.nativeVout !== undefined)))
}

export function isBridgeTaskActive(task: BridgeTask): boolean {
  return !isBridgeTaskTerminal(task.phase)
}

function pruneAndSort(list: BridgeTask[], now = Date.now()): BridgeTask[] {
  const cutoff = now - MAX_AGE_MS
  return [...list]
    .filter(t => t && t.id && (t.updatedAt || t.createdAt || now) >= cutoff)
    .sort((a, b) => (b.updatedAt || b.createdAt) - (a.updatedAt || a.createdAt))
    .slice(0, MAX_TASKS)
}

function saveScope() {
  if (!scopeAddress || typeof localStorage === 'undefined') return
  try { localStorage.setItem(storageKey(scopeOrigin, scopeAddress), JSON.stringify(state.tasks)) }
  catch {                                   }
}

function loadScope(origin: string, address: string) {
  state.tasks = []
  if (!address || typeof localStorage === 'undefined') return
  try {
    const raw = localStorage.getItem(storageKey(origin, address))
    if (!raw) return
    const parsed = JSON.parse(raw)
    if (Array.isArray(parsed)) state.tasks = pruneAndSort(parsed)
  } catch { state.tasks = [] }
}

export function stopBridgeTaskPolling() {
  if (pollTimer !== undefined) { clearTimeout(pollTimer); pollTimer = undefined }
  pollAbort?.abort()
  pollAbort = undefined
}

function canPollNow(): boolean {
  if (!scopeAddress || !currentNode || currentTab === 'bridge') return false
  if (typeof document !== 'undefined' && document.hidden) return false
  return state.tasks.some(isBridgeTaskNeedsPoll)
}

function scheduleNextPoll() {
  if (pollTimer !== undefined) { clearTimeout(pollTimer); pollTimer = undefined }
  if (!canPollNow()) return
  const delay = BACKOFF_MS[Math.min(backoffIdx, BACKOFF_MS.length - 1)]
  pollTimer = setTimeout(() => { void runBridgeTaskPollOnce() }, delay)
}

function onVisibilityChange() {
  if (typeof document !== 'undefined' && document.hidden) stopBridgeTaskPolling()
  else scheduleNextPoll()
}

function ensureVisibilityListener() {
  if (visibilityBound || typeof document === 'undefined') return
  visibilityBound = true
  document.addEventListener('visibilitychange', onVisibilityChange)
}

export function setBridgeCapsuleContext(ctx: { address: string; node: string; activeTab: string; origin?: string }) {
  ensureVisibilityListener()
  const nextOrigin = ctx.origin ?? baseHttp()
  const nextAddress = (ctx.address || '').trim().toLowerCase()
  const scopeChanged = nextOrigin !== scopeOrigin || nextAddress !== scopeAddress
  currentNode = (ctx.node || '').trim()
  currentTab = ctx.activeTab || ''
  if (scopeChanged) {
    stopBridgeTaskPolling()
    scopeOrigin = nextOrigin
    scopeAddress = nextAddress
    backoffIdx = 0
    loadScope(scopeOrigin, scopeAddress)
  }
  if (!canPollNow()) stopBridgeTaskPolling()
  else if (pollTimer === undefined && !pollInFlight) scheduleNextPoll()
}

export function setBridgeCapsuleExpanded(expanded: boolean) {
  state.expanded = expanded
}

export function upsertBridgeTask(
  patch: Partial<BridgeTask> & Pick<BridgeTask, 'id' | 'kind' | 'chain' | 'phase'>,
  options?: UpsertBridgeTaskOptions,
) {
  if (!scopeAddress) return
  if (options?.expectedOwner !== undefined && normalizeOwner(options.expectedOwner) !== scopeAddress) return
  const now = Date.now()
  const idx = state.tasks.findIndex(t => t.id === patch.id || (patch.withdrawId && t.withdrawId === patch.withdrawId) || (patch.requestTxId && t.requestTxId === patch.requestTxId))
  if (idx < 0 && options?.updateOnly) return
  let changed = false
  if (idx >= 0) {
    const prev = state.tasks[idx]
    const merged: BridgeTask = {
      ...prev,
      ...patch,
      id: prev.id,
      createdAt: prev.createdAt,
      updatedAt: now,
    }
    changed = prev.phase !== merged.phase || prev.stageText !== merged.stageText || prev.withdrawId !== merged.withdrawId
    state.tasks[idx] = merged
  } else {
    changed = true
    state.tasks.unshift({ ...patch, createdAt: now, updatedAt: now })
  }
  state.tasks = pruneAndSort(state.tasks, now)
  saveScope()
  if (changed) backoffIdx = 0
  if (canPollNow() && pollTimer === undefined && !pollInFlight) scheduleNextPoll()
  else if (!canPollNow()) stopBridgeTaskPolling()
}

export function removeBridgeTaskByRef(
  ref: { id?: string; withdrawId?: string; requestTxId?: string },
  expectedOwner?: string,
) {
  if (!scopeAddress) return
  if (expectedOwner !== undefined && normalizeOwner(expectedOwner) !== scopeAddress) return
  const next = state.tasks.filter(t => !(ref.id && t.id === ref.id) && !(ref.withdrawId && t.withdrawId === ref.withdrawId) && !(ref.requestTxId && t.requestTxId === ref.requestTxId))
  if (next.length === state.tasks.length) return
  state.tasks = next
  saveScope()
  if (!canPollNow()) stopBridgeTaskPolling()
}

export function dismissBridgeTask(id: string) {
  state.tasks = state.tasks.filter(t => t.id !== id)
  saveScope()
  if (!canPollNow()) stopBridgeTaskPolling()
}

export function clearCompletedBridgeTasks() {
  state.tasks = state.tasks.filter(t => !isBridgeTaskTerminal(t.phase))
  saveScope()
}

function mapWithdrawStatus(chain: string, status: string): BridgeTaskPhase {
  const s = (status || '').toUpperCase()
  if (s === 'SIGNED') return chain.toUpperCase() === 'BTC' ? 'signed_btc' : 'ready_to_claim'
  if (s === 'CLAIMED') return 'completed'
  if (s === 'CANCELLED') return 'cancelled'
  if (s === 'SIGNING' || s === 'PARTIALLY_CANCELLED') return 'processing'
  return 'queued'
}

export async function runBridgeTaskPollOnce(): Promise<boolean> {
  if (pollInFlight || !canPollNow()) return false
  pollInFlight = true
  pollTimer = undefined
  const abort = new AbortController()
  pollAbort = abort
  const node = currentNode
  const pollScope = scopeAddress
  let anyChanged = false
  try {
    const active = state.tasks.filter(isBridgeTaskNeedsPoll).slice(0, MAX_ACTIVE_POLL)
    for (const task of active) {
      if (abort.signal.aborted || scopeAddress !== pollScope) break
      try {
        if (task.kind === 'withdraw') {
          if (task.withdrawId || task.requestTxId) {
            try {
              const res = await fetchWithdrawResult(
                node,
                task.withdrawId ? { withdrawID: task.withdrawId, summaryOnly: true } : { requestTxID: task.requestTxId, summaryOnly: true },
                abort.signal,
              )
              if (abort.signal.aborted || scopeAddress !== pollScope) break
              const owner = normalizeOwner(res.requester || res.requester_address)
              if (owner && owner !== pollScope) {
                dismissBridgeTask(task.id)
                anyChanged = true
                continue
              }
              const nextPhase = mapWithdrawStatus(res.chain || task.chain, res.status)
              if (nextPhase !== task.phase || (res.withdraw_id && res.withdraw_id !== task.withdrawId)) {
                anyChanged = true
                upsertBridgeTask({
                  id: task.id, kind: 'withdraw', chain: res.chain || task.chain,
                  asset: res.asset || task.asset, withdrawId: res.withdraw_id || task.withdrawId,
                  requestTxId: task.requestTxId, phase: nextPhase,
                }, { expectedOwner: pollScope, updateOnly: true })
              }
              continue
            } catch {
              if (task.requestTxId && !task.withdrawId) {
                const receipt = await fetchWalletTransactionReceipt(node, task.requestTxId, abort.signal)
                if (abort.signal.aborted || scopeAddress !== pollScope) break
                const st = (receipt.status || '').toUpperCase()
                if (st === 'FAILED' || st === 'REJECTED') {
                  anyChanged = true
                  upsertBridgeTask(
                    { id: task.id, kind: 'withdraw', chain: task.chain, phase: 'failed', stageText: receipt.error || st },
                    { expectedOwner: pollScope, updateOnly: true },
                  )
                }
              }
            }
          }
        } else if (task.kind === 'deposit') {
          const lookup = task.witnessRequestId
            ? task.witnessRequestId
            : { chain: task.chain, nativeTxHash: task.nativeTxHash, depositEventIndex: task.depositEventIndex, nativeVout: task.nativeVout }
          const reqs = await fetchWitnessRequests(node, lookup, abort.signal)
          if (abort.signal.aborted || scopeAddress !== pollScope) break
          const req = reqs[0]
          if (req) {
            const st = (req.status || '').toUpperCase()
            let nextPhase: BridgeTaskPhase = 'witnessing'
            if (st === 'RECHARGE_FINALIZED') nextPhase = 'completed'
            else if (st === 'RECHARGE_REJECTED' || st === 'FAILED') nextPhase = 'failed'
            const stage = describeRechargeStageProgress(req)
            const stageText = stage?.kind || st
            if (nextPhase !== task.phase || stageText !== task.stageText || req.request_id !== task.witnessRequestId) {
              anyChanged = true
              upsertBridgeTask({
                id: task.id, kind: 'deposit', chain: task.chain,
                witnessRequestId: req.request_id || task.witnessRequestId,
                phase: nextPhase, stageText,
              }, { expectedOwner: pollScope, updateOnly: true })
            }
          }
        }
      } catch {                                                        }
    }
  } finally {
    pollInFlight = false
    if (pollAbort === abort) pollAbort = undefined
    backoffIdx = anyChanged ? 0 : Math.min(backoffIdx + 1, BACKOFF_MS.length - 1)
    if (!abort.signal.aborted && canPollNow()) scheduleNextPoll()
  }
  return anyChanged
}

export function resetBridgeTasksForTest() {
  stopBridgeTaskPolling()
  scopeOrigin = ''
  scopeAddress = ''
  currentNode = ''
  currentTab = ''
  backoffIdx = 0
  state.tasks = []
  state.expanded = false
}
