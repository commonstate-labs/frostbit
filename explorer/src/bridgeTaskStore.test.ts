// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const mockApi = vi.hoisted(() => ({
  fetchWithdrawResult: vi.fn(),
  fetchWalletTransactionReceipt: vi.fn(),
  fetchWitnessRequests: vi.fn(),
}))

vi.mock('./api', () => ({
  fetchWithdrawResult: mockApi.fetchWithdrawResult,
  fetchWalletTransactionReceipt: mockApi.fetchWalletTransactionReceipt,
  fetchWitnessRequests: mockApi.fetchWitnessRequests,
}))

import {
  bridgeTaskState, clearCompletedBridgeTasks, isBridgeTaskNeedsPoll,
  resetBridgeTasksForTest, runBridgeTaskPollOnce, setBridgeCapsuleContext, upsertBridgeTask,
} from './bridgeTaskStore'

describe('bridgeTaskStore', () => {
  beforeEach(() => {
    localStorage.clear()
    resetBridgeTasksForTest()
    vi.clearAllMocks()
    vi.useFakeTimers()
  })

  afterEach(() => {
    resetBridgeTasksForTest()
    vi.useRealTimers()
  })

  it('transitions EVM withdraw to ready_to_claim on SIGNED and stops polling', async () => {
    setBridgeCapsuleContext({ address: '0xabc', node: 'auto', activeTab: 'trading', origin: 'https://frostbit.io' })
    upsertBridgeTask({ id: 'w-1', kind: 'withdraw', chain: 'eth', asset: 'ETH.USDT', requestTxId: '0xtx1', phase: 'submitted' })
    expect(isBridgeTaskNeedsPoll(bridgeTaskState.tasks[0])).toBe(true)

    mockApi.fetchWithdrawResult.mockResolvedValueOnce({ status: 'SIGNED', chain: 'eth', asset: 'ETH.USDT', withdraw_id: 'wd-1' })
    const changed = await runBridgeTaskPollOnce()
    expect(changed).toBe(true)
    expect(bridgeTaskState.tasks[0].phase).toBe('ready_to_claim')
    expect(bridgeTaskState.tasks[0].withdrawId).toBe('wd-1')
    expect(isBridgeTaskNeedsPoll(bridgeTaskState.tasks[0])).toBe(false)

    await vi.advanceTimersByTimeAsync(60_000)
    expect(mockApi.fetchWithdrawResult).toHaveBeenCalledTimes(1)
  })

  it('does not poll while on bridge tab or when document is hidden', async () => {
    setBridgeCapsuleContext({ address: '0xabc', node: 'auto', activeTab: 'bridge', origin: 'https://frostbit.io' })
    upsertBridgeTask({ id: 'w-2', kind: 'withdraw', chain: 'eth', requestTxId: '0xtx2', phase: 'queued' })
    await vi.advanceTimersByTimeAsync(30_000)
    expect(mockApi.fetchWithdrawResult).not.toHaveBeenCalled()

    Object.defineProperty(document, 'hidden', { configurable: true, value: true })
    setBridgeCapsuleContext({ address: '0xabc', node: 'auto', activeTab: 'trading', origin: 'https://frostbit.io' })
    await vi.advanceTimersByTimeAsync(30_000)
    expect(mockApi.fetchWithdrawResult).not.toHaveBeenCalled()
    Object.defineProperty(document, 'hidden', { configurable: true, value: false })
  })

  it('caps stored tasks at 8 and clears completed items', () => {
    setBridgeCapsuleContext({ address: '0xabc', node: 'auto', activeTab: 'bridge', origin: 'https://frostbit.io' })
    for (let i = 0; i < 10; i++) {
      vi.advanceTimersByTime(10)
      upsertBridgeTask({ id: `t-${i}`, kind: 'deposit', chain: 'eth', phase: i < 5 ? 'completed' : 'witnessing' })
    }
    expect(bridgeTaskState.tasks).toHaveLength(8)
    clearCompletedBridgeTasks()
    expect(bridgeTaskState.tasks.every(t => t.phase !== 'completed')).toBe(true)
  })
})
