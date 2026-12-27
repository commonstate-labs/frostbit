<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDownToLine, ArrowUpFromLine, CheckCircle2, ChevronDown, ChevronUp, Clock, ExternalLink, X } from 'lucide-vue-next'
import {
  bridgeTaskState, clearCompletedBridgeTasks, dismissBridgeTask,
  isBridgeTaskActive, isBridgeTaskTerminal, setBridgeCapsuleExpanded,
  type BridgeTask,
} from '../bridgeTaskStore'
import { bridgeDepositStatusHref } from '../bridgeRechargeRoute'

const emit = defineEmits<{ navigate: [hash: string] }>()
const { locale } = useI18n()
const zh = computed(() => locale.value.startsWith('zh'))
const ui = (c: string, e: string) => zh.value ? c : e

const tasks = computed(() => bridgeTaskState.tasks)
const activeTasks = computed(() => tasks.value.filter(isBridgeTaskActive))
const claimReadyCount = computed(() => tasks.value.filter(t => t.phase === 'ready_to_claim').length)
const hasCompleted = computed(() => tasks.value.some(t => isBridgeTaskTerminal(t.phase)))

function phaseLabel(task: BridgeTask): string {
  switch (task.phase) {
    case 'submitted': return ui('DEX 确认中', 'Confirming on DEX')
    case 'queued': return ui('排队待签', 'Queued for signing')
    case 'processing': return ui('门限签名中', 'Threshold signing')
    case 'ready_to_claim': return ui('已签名 · 去外链领钱', 'Signed · Claim on chain')
    case 'signed_btc': return ui('已签名 · BTC 广播中', 'Signed · BTC broadcasting')
    case 'ext_pending': return ui('等待外链确认', 'Awaiting chain confirm')
    case 'witnessing': return ui('见证审核中', 'Witness verifying')
    case 'completed': return ui('已完成', 'Completed')
    case 'cancelled': return ui('已取消', 'Cancelled')
    case 'failed': return ui('失败', 'Failed')
  }
}

function phasePercent(task: BridgeTask): number {
  switch (task.phase) {
    case 'submitted':
    case 'ext_pending': return 25
    case 'queued': return 45
    case 'processing':
    case 'witnessing': return 68
    case 'ready_to_claim':
    case 'signed_btc': return 88
    case 'completed': return 100
    default: return 100
  }
}

function targetHash(task: BridgeTask): string {
  if (task.kind === 'withdraw') return task.withdrawId ? `/withdraw/${encodeURIComponent(task.withdrawId)}` : '/bridge'
  return bridgeDepositStatusHref({
    requestId: task.witnessRequestId,
    chain: task.chain,
    nativeTxHash: task.nativeTxHash,
    depositEventIndex: task.depositEventIndex,
    nativeVout: task.nativeVout,
  })
}

function openTask(task: BridgeTask) {
  setBridgeCapsuleExpanded(false)
  emit('navigate', targetHash(task))
}

function shortId(task: BridgeTask): string {
  const id = task.withdrawId || task.witnessRequestId || task.requestTxId || task.nativeTxHash || task.id
  return id.length > 16 ? `${id.slice(0, 8)}…${id.slice(-6)}` : id
}
</script>

<template>
  <aside v-if="tasks.length" class="bridge-capsule-wrap" aria-label="Cross-chain progress">
    <div v-if="bridgeTaskState.expanded" class="bridge-capsule-drawer">
      <header class="bc-head">
        <strong>{{ ui('跨链充提进度', 'Cross-chain progress') }}</strong>
        <div class="bc-head-actions">
          <button v-if="hasCompleted" type="button" class="bc-link" @click="clearCompletedBridgeTasks">{{ ui('清空已结束', 'Clear done') }}</button>
          <button type="button" class="bc-icon-btn" :aria-label="ui('收起', 'Collapse')" @click="setBridgeCapsuleExpanded(false)">
            <ChevronDown :size="15" aria-hidden="true" />
          </button>
        </div>
      </header>
      <ul class="bc-list">
        <li v-for="task in tasks" :key="task.id" class="bc-item" :class="'phase-' + task.phase">
          <div class="bc-row">
            <span class="bc-kind">
              <ArrowUpFromLine v-if="task.kind === 'withdraw'" :size="13" aria-hidden="true" />
              <ArrowDownToLine v-else :size="13" aria-hidden="true" />
              {{ task.kind === 'withdraw' ? ui('提现', 'Withdraw') : ui('充值', 'Deposit') }}
              <b v-if="task.chain">{{ task.chain.toUpperCase() }}</b>
              <span v-if="task.amountText" class="bc-amt">{{ task.amountText }}</span>
            </span>
            <button type="button" class="bc-dismiss" :aria-label="ui('移除', 'Dismiss')" @click="dismissBridgeTask(task.id)">
              <X :size="13" aria-hidden="true" />
            </button>
          </div>
          <div class="bc-status-row">
            <span class="bc-phase">{{ phaseLabel(task) }}</span>
            <code class="bc-id">{{ shortId(task) }}</code>
          </div>
          <div class="bc-bar"><span class="bc-fill" :style="{ width: phasePercent(task) + '%' }" /></div>
          <div class="bc-foot">
            <button type="button" class="bc-go" :class="{ highlight: task.phase === 'ready_to_claim' }" @click="openTask(task)">
              {{ task.phase === 'ready_to_claim' ? ui('立即领取', 'Claim now') : ui('查看详情', 'Open') }}
              <ExternalLink :size="12" aria-hidden="true" />
            </button>
          </div>
        </li>
      </ul>
    </div>

    <button
      type="button"
      class="bridge-capsule-pill"
      :class="{ 'has-claim': claimReadyCount > 0, 'is-active': activeTasks.length > 0 }"
      @click="setBridgeCapsuleExpanded(!bridgeTaskState.expanded)"
    >
      <span v-if="claimReadyCount > 0" class="bc-pulse" aria-hidden="true" />
      <Clock v-else-if="activeTasks.length > 0" :size="14" aria-hidden="true" />
      <CheckCircle2 v-else :size="14" aria-hidden="true" />
      <span v-if="claimReadyCount > 0">{{ ui(`${claimReadyCount} 笔待外链领取`, `${claimReadyCount} ready to claim`) }}</span>
      <span v-else-if="activeTasks.length > 0">{{ ui(`${activeTasks.length} 笔跨链进行中`, `${activeTasks.length} bridge active`) }}</span>
      <span v-else>{{ ui(`跨链记录 (${tasks.length})`, `Bridge (${tasks.length})`) }}</span>
      <ChevronUp v-if="!bridgeTaskState.expanded" :size="14" aria-hidden="true" />
      <ChevronDown v-else :size="14" aria-hidden="true" />
    </button>
  </aside>
</template>

<style scoped>
.bridge-capsule-wrap {
  position: fixed;
  right: 16px;
  bottom: 16px;
  z-index: 95;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 8px;
}
.bridge-capsule-pill {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 8px 13px;
  border-radius: 999px;
  border: 1px solid rgba(56, 189, 248, 0.35);
  background: rgba(15, 23, 42, 0.94);
  color: #e2e8f0;
  font-size: 0.78rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(8px);
}
.bridge-capsule-pill.has-claim {
  border-color: rgba(245, 158, 11, 0.75);
  background: rgba(69, 26, 3, 0.92);
  color: #fde68a;
}
.bc-pulse {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #f59e0b;
  box-shadow: 0 0 0 3px rgba(245, 158, 11, 0.3);
}
.bridge-capsule-drawer {
  width: min(340px, calc(100vw - 24px));
  max-height: 60vh;
  overflow-y: auto;
  border-radius: 12px;
  border: 1px solid rgba(148, 163, 184, 0.22);
  background: rgba(15, 23, 42, 0.97);
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.55);
  padding: 12px;
  color: #e2e8f0;
}
.bc-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; font-size: 0.84rem; }
.bc-head-actions { display: flex; align-items: center; gap: 6px; }
.bc-link { background: transparent; border: none; color: #94a3b8; font-size: 0.74rem; cursor: pointer; }
.bc-link:hover { color: #e2e8f0; }
.bc-icon-btn, .bc-dismiss { background: transparent; border: none; color: #94a3b8; cursor: pointer; padding: 2px; display: inline-flex; }
.bc-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.bc-item { padding: 9px 10px; border-radius: 8px; background: rgba(30, 41, 59, 0.72); border: 1px solid rgba(148, 163, 184, 0.14); }
.bc-item.phase-ready_to_claim { border-color: rgba(245, 158, 11, 0.55); background: rgba(69, 26, 3, 0.35); }
.bc-item.phase-completed { border-color: rgba(16, 185, 129, 0.35); }
.bc-item.phase-failed { border-color: rgba(239, 68, 68, 0.4); }
.bc-row { display: flex; align-items: center; justify-content: space-between; gap: 6px; font-size: 0.78rem; }
.bc-kind { display: inline-flex; align-items: center; gap: 5px; }
.bc-amt { color: #cbd5e1; font-variant-numeric: tabular-nums; }
.bc-status-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 4px; font-size: 0.74rem; }
.bc-phase { color: #7dd3fc; font-weight: 600; }
.phase-ready_to_claim .bc-phase { color: #fbbf24; }
.phase-completed .bc-phase { color: #34d399; }
.phase-failed .bc-phase { color: #f87171; }
.bc-id { color: #94a3b8; font-size: 0.7rem; }
.bc-bar { height: 4px; border-radius: 999px; background: rgba(148, 163, 184, 0.16); margin: 6px 0; overflow: hidden; }
.bc-fill { display: block; height: 100%; background: linear-gradient(90deg, #38bdf8, #818cf8); border-radius: 999px; transition: width 0.25s ease; }
.phase-ready_to_claim .bc-fill { background: #f59e0b; }
.phase-completed .bc-fill { background: #10b981; }
.phase-failed .bc-fill { background: #ef4444; }
.bc-foot { display: flex; justify-content: flex-end; }
.bc-go { display: inline-flex; align-items: center; gap: 4px; padding: 3px 8px; border-radius: 6px; border: 1px solid rgba(148, 163, 184, 0.25); background: transparent; color: #cbd5e1; font-size: 0.72rem; cursor: pointer; }
.bc-go.highlight { border-color: rgba(245, 158, 11, 0.65); background: rgba(245, 158, 11, 0.18); color: #fde68a; font-weight: 600; }
@media (max-width: 768px) {
  .bridge-capsule-wrap { right: 12px; bottom: calc(72px + env(safe-area-inset-bottom)); }
  .bridge-capsule-drawer { max-height: calc(100dvh - 170px); }
}
</style>
