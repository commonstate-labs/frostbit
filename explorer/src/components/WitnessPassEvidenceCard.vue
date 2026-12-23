<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WitnessRequest } from '../types'
import { getLocal20Network } from '../local20Network'
import {
  summarizeOriginalPassEvidence,
  type EvidenceReferenceHintKey,
  type WitnessPassEvidenceGroup,
} from '../witnessEvidence'

const props = defineProps<{ request: WitnessRequest; compact?: boolean; currentHeight?: number; chainId?: number }>()
const { t, te, locale } = useI18n()
const isZh = computed(() => locale.value === 'zh')
const evidenceContext = computed(() => {
  const chainId = props.chainId ?? getLocal20Network()?.chainId
  if (!chainId) return undefined
  const req = props.request
  const height = Number(req.finalize_height || 0) || Number(props.currentHeight || 0)
    || Math.max(Number(req.deadline_height || 0), Number(req.selection_ready_height || 0), Number(req.selection_height || 0), Number(req.create_height || 0))
  return { chainId, height }
})
const summary = computed(() => summarizeOriginalPassEvidence(props.request, evidenceContext.value))
const missingVoters = computed(() => summary.value.missingEvidenceVotes.map(v => v.witness_address))

const expandedKeys = ref<Set<string>>(new Set())
const copiedKey = ref('')
let copyTimer: ReturnType<typeof setTimeout> | undefined

watch(() => props.request.request_id, () => {
  expandedKeys.value = new Set()
  copiedKey.value = ''
})
onUnmounted(() => { if (copyTimer) clearTimeout(copyTimer) })

function msg(key: string, zhText: string, enText: string, params?: Record<string, string | number>): string {
  const fullKey = `witness.passEvidence.${key}`
  if (te(fullKey)) return params ? t(fullKey, params) : t(fullKey)
  let text = isZh.value ? zhText : enText
  if (params) for (const [k, v] of Object.entries(params)) text = text.split(`{${k}}`).join(String(v))
  return text
}

const refHintText = computed(() => {
  const key: EvidenceReferenceHintKey | undefined = summary.value.chainSpec?.referenceHintKey
  if (key === 'btc') return msg('refHint_btc', '建议 tip - 1', 'rec. tip - 1')
  if (key === 'evmFinalized') return msg('refHint_evmFinalized', '建议 finalized', 'rec. finalized')
  if (key === 'baseSafe') return msg('refHint_baseSafe', '建议 op-node safe', 'rec. op-node safe')
  if (key === 'trxSolidified') return msg('refHint_trxSolidified', '建议 solidified', 'rec. solidified')
  return ''
})

function shortHash(value: string): string {
  if (!value) return '—'
  return value.length > 20 ? `${value.slice(0, 10)}…${value.slice(-8)}` : value
}

function shortAddr(value: string): string {
  if (!value) return '—'
  return value.length > 16 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value
}

function depthBadge(group: WitnessPassEvidenceGroup): { ok: boolean; text: string } {
  const v = group.validation
  if (v.ok && v.depth !== null) {
    return { ok: true, text: msg('depthMet', '埋深 {depth} ≥ K={k}', 'Depth {depth} ≥ K={k}', { depth: v.depth.toString(), k: v.minDepthK }) }
  }
  if (v.errorCode === 'depth_insufficient') {
    return { ok: false, text: msg('depthShort', '埋深不足（{depth} < K={k}）', 'Depth short ({depth} < K={k})', { depth: v.depth?.toString() ?? '0', k: v.minDepthK }) }
  }
  if (v.errorCode === 'reference_before_recharge') return { ok: false, text: msg('depthInverted', '参考块早于充值块', 'Reference precedes recharge') }
  if (v.errorCode === 'missing_fields') return { ok: false, text: msg('missingFields', '字段缺失', 'Missing fields') }
  if (v.errorCode === 'unsupported_chain') return { ok: false, text: msg('unsupportedChain', '链不支持校验', 'Unsupported chain') }
  return { ok: false, text: msg('formatInvalid', '格式异常', 'Invalid format') }
}

function toggleExpand(key: string) {
  const next = new Set(expandedKeys.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  expandedKeys.value = next
}

function visibleVoters(voters: string[], key: string): string[] {
  return expandedKeys.value.has(key) ? voters : voters.slice(0, 3)
}

async function copyValue(text: string, key: string) {
  if (!text) return
  let ok = false
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      ok = true
    }
  } catch {                      }
  if (!ok && typeof document !== 'undefined') {
    try {
      const ta = document.createElement('textarea')
      ta.value = text
      ta.setAttribute('readonly', '')
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      ok = !!document.execCommand?.('copy')
      ta.remove()
    } catch { ok = false }
  }
  if (!ok) return
  copiedKey.value = key
  if (copyTimer) clearTimeout(copyTimer)
  copyTimer = setTimeout(() => { if (copiedKey.value === key) copiedKey.value = '' }, 1400)
}
</script>

<template>
  <section class="pass-evidence-card" :class="{ compact }" data-testid="witness-pass-evidence">
    <header class="pe-header">
      <div class="pe-title-row">
        <span class="pe-title">{{ msg('title', '原见证 PASS 外链证据', 'Original-witness PASS external evidence') }}</span>
        <span v-if="summary.alignment === 'aligned'" class="pe-pill ok">
          {{ msg('aligned', '{n} 票一致', '{n} aligned', { n: summary.totalPassVotes }) }}
        </span>
        <span v-else-if="summary.alignment === 'multi_ref'" class="pe-pill ok">
          {{ msg('alignedMultiRef', '充值块一致 · {n} 个参考块', 'Recharge aligned · {n} refs', { n: summary.groups.length }) }}
        </span>
        <span v-else-if="summary.alignment === 'conflict'" class="pe-pill warn">
          {{ msg('conflict', '证据冲突 / 异常', 'Evidence conflict / issue') }}
        </span>
      </div>
      <span v-if="summary.chainSpec" class="pe-chain mono">
        {{ msg('targetDepth', '{chain} · 目标 K={k}', '{chain} · Target K={k}', { chain: summary.chainSpec.chain.toUpperCase(), k: summary.chainSpec.minDepthK }) }}
      </span>
      <span v-else-if="request.native_chain" class="pe-chain mono">{{ request.native_chain.toUpperCase() }}</span>
    </header>

    <div v-if="summary.groups.length" class="pe-groups">
      <article v-for="(group, idx) in summary.groups" :key="group.key" class="pe-group" :class="{ conflict: summary.hasConflict }">
        <div class="pe-group-head">
          <span class="pe-votes">{{ msg('voteCount', '{n} 票', '{n} vote(s)', { n: group.votes.length }) }}</span>
          <span class="pe-pill" :class="depthBadge(group).ok ? 'ok' : 'warn'">{{ depthBadge(group).text }}</span>
        </div>

        <div class="pe-row">
          <span class="pe-label">{{ msg('rechargeBlock', '充值块', 'Recharge block') }}</span>
          <div class="pe-val">
            <span class="pe-height mono">{{ group.evidence.rechargeBlockHeight ? `#${group.evidence.rechargeBlockHeight}` : '—' }}</span>
            <span class="pe-hash mono" :title="group.evidence.rechargeBlockHash || undefined">{{ shortHash(group.evidence.rechargeBlockHash) }}</span>
            <button v-if="group.evidence.rechargeBlockHash" type="button" class="pe-copy" data-copy-field="rechargeBlockHash"
              :title="msg('copy', '复制', 'Copy')" @click.stop="copyValue(group.evidence.rechargeBlockHash, `rc-${idx}`)">
              {{ copiedKey === `rc-${idx}` ? msg('copied', '已复制', 'Copied') : msg('copy', '复制', 'Copy') }}
            </button>
          </div>
        </div>

        <div class="pe-row">
          <span class="pe-label">
            {{ msg('referenceBlock', '参考块', 'Reference block') }}
            <small v-if="refHintText" class="pe-ref-hint">{{ refHintText }}</small>
          </span>
          <div class="pe-val">
            <span class="pe-height mono">{{ group.evidence.referenceBlockHeight ? `#${group.evidence.referenceBlockHeight}` : '—' }}</span>
            <span class="pe-hash mono" :title="group.evidence.referenceBlockHash || undefined">{{ shortHash(group.evidence.referenceBlockHash) }}</span>
            <button v-if="group.evidence.referenceBlockHash" type="button" class="pe-copy" data-copy-field="referenceBlockHash"
              :title="msg('copy', '复制', 'Copy')" @click.stop="copyValue(group.evidence.referenceBlockHash, `rf-${idx}`)">
              {{ copiedKey === `rf-${idx}` ? msg('copied', '已复制', 'Copied') : msg('copy', '复制', 'Copy') }}
            </button>
          </div>
        </div>

        <div class="pe-voters">
          <span class="pe-label">{{ msg('voters', '投票人', 'Voters') }}</span>
          <div class="pe-voter-list">
            <span v-for="addr in visibleVoters(group.voters, group.key)" :key="addr" class="pe-voter mono" :title="addr">{{ shortAddr(addr) }}</span>
            <button v-if="group.voters.length > 3" type="button" class="pe-toggle" @click.stop="toggleExpand(group.key)">
              {{ expandedKeys.has(group.key)
                ? msg('collapseVoters', '收起', 'Collapse')
                : msg('expandVoters', '+{n} 展开', '+{n} more', { n: group.voters.length - 3 }) }}
            </button>
          </div>
        </div>
      </article>
    </div>

    <div v-if="summary.missingEvidenceVotes.length" class="pe-missing">
      <p class="pe-note warn">{{ msg('missingVotesNotice', '{n} 票未携带外链证据（历史/旧版投票）', '{n} PASS vote(s) without external evidence (legacy/historical)', { n: summary.missingEvidenceVotes.length }) }}</p>
      <div class="pe-voter-list">
        <span v-for="addr in visibleVoters(missingVoters, '__missing__')" :key="addr" class="pe-voter mono" :title="addr">{{ shortAddr(addr) }}</span>
        <button v-if="summary.missingEvidenceVotes.length > 3" type="button" class="pe-toggle" @click.stop="toggleExpand('__missing__')">
          {{ expandedKeys.has('__missing__')
            ? msg('collapseVoters', '收起', 'Collapse')
            : msg('expandVoters', '+{n} 展开', '+{n} more', { n: summary.missingEvidenceVotes.length - 3 }) }}
        </button>
      </div>
    </div>

    <p v-else-if="summary.status === 'pruned'" class="pe-note muted">
      {{ msg('prunedNotice', '当前节点仅保留聚合票数（PASS: {n}），历史投票明细未归档，无法展示外链证据', 'This node only retains aggregate counts (PASS: {n}); historical vote details are not archived, so external evidence cannot be displayed.', { n: summary.prunedPassCount }) }}
    </p>

    <p v-else-if="summary.status === 'none'" class="pe-note muted">
      {{ msg('emptyNotice', '暂无原见证 PASS 票外链证据', 'No original-witness PASS external evidence yet.') }}
    </p>
  </section>
</template>

<style scoped>
.pass-evidence-card {
  margin: 16px 0;
  padding: 14px 16px;
  border-radius: 10px;
  border: 1px solid rgba(148, 163, 184, 0.16);
  background: rgba(15, 23, 42, 0.42);
  color: #dbe5f4;
  font-size: 12px;
}
.pass-evidence-card.compact { margin: 14px 0 18px; padding: 12px; }
.pe-header { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px 10px; margin-bottom: 10px; }
.pe-title-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; min-width: 0; }
.pe-title { font-weight: 700; color: #e2e8f0; letter-spacing: 0.02em; }
.pe-chain { font-size: 11px; color: #93c5fd; background: rgba(59, 130, 246, 0.12); border: 1px solid rgba(59, 130, 246, 0.28); padding: 2px 7px; border-radius: 99px; white-space: nowrap; }
.pe-pill { display: inline-flex; align-items: center; padding: 2px 7px; border-radius: 99px; font-size: 11px; font-weight: 600; white-space: nowrap; }
.pe-pill.ok { color: #6ee7b7; background: rgba(16, 185, 129, 0.12); border: 1px solid rgba(16, 185, 129, 0.28); }
.pe-pill.warn { color: #fbbf24; background: rgba(245, 158, 11, 0.12); border: 1px solid rgba(245, 158, 11, 0.3); }
.pe-groups { display: flex; flex-direction: column; gap: 10px; }
.pe-group { padding: 10px 12px; border-radius: 8px; border: 1px solid rgba(148, 163, 184, 0.14); background: rgba(2, 6, 23, 0.34); display: flex; flex-direction: column; gap: 8px; }
.pe-group.conflict { border-color: rgba(245, 158, 11, 0.28); }
.pe-group-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; }
.pe-votes { font-weight: 700; color: #f1f5f9; }
.pe-row { display: grid; grid-template-columns: 112px minmax(0, 1fr); gap: 6px 10px; align-items: center; }
.compact .pe-row { grid-template-columns: 1fr; gap: 3px; }
.pe-label { color: #8fa3bf; font-size: 11px; display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px; }
.pe-ref-hint { color: #64748b; font-size: 10px; }
.pe-val { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; min-width: 0; }
.pe-height { color: #cbd5e1; font-weight: 600; white-space: nowrap; }
.pe-hash { color: #94a3b8; overflow-wrap: anywhere; min-width: 0; }
.pe-copy, .pe-toggle {
  font: inherit; font-size: 11px; padding: 2px 7px; border-radius: 5px; cursor: pointer;
  background: rgba(255, 255, 255, 0.05); border: 1px solid rgba(148, 163, 184, 0.22); color: #cbd5e1; white-space: nowrap;
}
.pe-copy:hover, .pe-toggle:hover { border-color: rgba(125, 211, 252, 0.5); color: #7dd3fc; }
.pe-voters { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; padding-top: 2px; border-top: 1px solid rgba(148, 163, 184, 0.08); }
.pe-voter-list { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; min-width: 0; }
.pe-voter { font-size: 11px; color: #a7b8ce; background: rgba(30, 41, 59, 0.7); border: 1px solid rgba(148, 163, 184, 0.14); padding: 1px 6px; border-radius: 4px; }
.pe-missing { margin-top: 10px; padding: 8px 10px; border-radius: 8px; background: rgba(245, 158, 11, 0.06); border: 1px solid rgba(245, 158, 11, 0.2); display: flex; flex-direction: column; gap: 6px; }
.pe-note { margin: 0; line-height: 1.5; }
.pe-note.warn { color: #f6c473; }
.pe-note.muted { color: #8fa3bf; }
.mono { font-family: ui-monospace, 'JetBrains Mono', monospace; }
</style>
