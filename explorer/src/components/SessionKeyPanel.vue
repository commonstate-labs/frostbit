<script setup lang="ts">
import { FB_ASSET_ID } from '../../../shared/assetMetadata.mjs'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowRight, KeyRound, Plus, RefreshCw, ShieldCheck, Trash2, Zap } from 'lucide-vue-next'
import * as api from '../api'
import { assetDisplayLabel, formatAssetAmount } from '../assetMetadata'
import { detailRouteHref } from '../detailRoutes'
import { activeWalletChainId } from '../local20Network'
import { local20WalletErrorMessage } from '../local20Wallet'
import {
  clearLocalSessionKeys,
  deriveSessionId,
  generateEphemeralSessionKeypair,
  listPendingLocalSessions,
  reconcileLocalSessionKeys,
  removeLocalSessionKey,
  saveLocalSessionKey,
  sessionKeyStore,
} from '../sessionKeyStore'
import { toRawAmt } from '../utils'
import { fetchGovParams, fetchOracleMarkets, fetchSessionList, fetchSessionNonce, type SessionBalanceItem, type SessionRecord } from '../v11Api'
import { sendWalletTransaction } from '../walletStore'

const ETH_DAI_ASSET_ID = '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f'

const props = defineProps<{
  node: string
  owner: string
  disabled?: boolean
  defaultOpen?: boolean
}>()
const emit = defineEmits<{ changed: []; 'open-futures': [] }>()

const { locale } = useI18n()
const text = (zh: string, en: string) => (locale.value.startsWith('zh') ? zh : en)

const expanded = ref(Boolean(props.defaultOpen))
const loading = ref(false)
const loadError = ref('')
const sessions = ref<SessionRecord[]>([])
const currentHeight = ref(0)
const suggestedPairs = ref<string[]>([
  `BTC_${ETH_DAI_ASSET_ID}`,
  `ETH_${ETH_DAI_ASSET_ID}`,
  `SOL_${ETH_DAI_ASSET_ID}`,
  `${FB_ASSET_ID}_${ETH_DAI_ASSET_ID}`,
])

                                                  
const isLocal20Chain = computed(() => activeWalletChainId() === 50120)
const maxTtlBlocks = computed(() => isLocal20Chain.value ? 5000 : 120960)
const ttlPresets = computed(() => isLocal20Chain.value
  ? [
      { blocks: 360, zh: '30 分钟', en: '30 min' },
      { blocks: 1440, zh: '2 小时', en: '2 hrs' },
      { blocks: 2000, zh: '3 小时', en: '3 hrs' },
      { blocks: 5000, zh: '7 小时', en: '7 hrs' },
    ]
  : [
      { blocks: 720, zh: '1 小时', en: '1 hr' },
      { blocks: 17280, zh: '24 小时', en: '24 hrs' },
      { blocks: 51840, zh: '3 天', en: '3 days' },
      { blocks: 120960, zh: '7 天', en: '7 days' },
    ])
const leveragePresets = [
  { val: '0', zh: '仅现货', en: 'Spot only' },
  { val: '5', zh: '5x', en: '5x' },
  { val: '10', zh: '10x', en: '10x' },
  { val: '20', zh: '20x', en: '20x' },
  { val: '50', zh: '50x', en: '50x' },
]

const selectedPairs = ref<string[]>([`BTC_${ETH_DAI_ASSET_ID}`])
const customPairsInput = ref('')
const maxLeverage = ref('10')
const ttlBlocks = ref(String(activeWalletChainId() === 50120 ? 2000 : 17280))
watch(maxTtlBlocks, cap => {
  const cur = Number(ttlBlocks.value)
  if (!Number.isFinite(cur) || cur > cap) ttlBlocks.value = String(cap)
}, { immediate: true })
const initFB = ref('0.1')
const initDAI = ref('')
const actionBusy = ref('')
const actionMsg = ref('')
const actionError = ref('')
const userToggledCreate = ref<boolean | null>(null)

                                         
const fundAsset = ref<Record<string, string>>({})
const fundAmount = ref<Record<string, string>>({})

let loadController: AbortController | undefined
let pendingPollTimer: ReturnType<typeof setTimeout> | undefined
let pendingPollRound = 0
const PENDING_BACKOFF_MS = [2000, 3000, 5000]
const PENDING_MAX_ROUNDS = 24

const localSessionIds = computed(() =>
  new Set(
    sessionKeyStore.entries
      .filter(e => e.owner.toLowerCase() === props.owner.toLowerCase() && e.status !== 'pending')
      .map(e => e.sessionId),
  ),
)
const pendingLocalSessions = computed(() => listPendingLocalSessions(props.owner))
const localCountForOwner = computed(() => localSessionIds.value.size)
const hasAnySessions = computed(() => sessions.value.length > 0 || pendingLocalSessions.value.length > 0)
const showCreateForm = computed(() => userToggledCreate.value !== null ? userToggledCreate.value : !hasAnySessions.value)

function stopPendingPoll() {
  if (pendingPollTimer !== undefined) {
    clearTimeout(pendingPollTimer)
    pendingPollTimer = undefined
  }
  pendingPollRound = 0
}

function schedulePendingPoll() {
  if (pendingPollTimer !== undefined || !props.owner || !props.node) return
  if (!listPendingLocalSessions(props.owner).length || pendingPollRound >= PENDING_MAX_ROUNDS) {
    stopPendingPoll()
    return
  }
  const delay = PENDING_BACKOFF_MS[Math.min(pendingPollRound, PENDING_BACKOFF_MS.length - 1)]!
  pendingPollRound++
  pendingPollTimer = setTimeout(() => {
    pendingPollTimer = undefined
    void pollPendingSessions()
  }, delay)
}

async function checkPendingFailedTxIds(node: string, owner: string, signal?: AbortSignal): Promise<{ failedIds: Set<string>; failureReason: string }> {
  const failedIds = new Set<string>()
  let failureReason = ''
  const pending = listPendingLocalSessions(owner)
  const loadTx = Object.prototype.hasOwnProperty.call(api, 'fetchTx') ? api.fetchTx : undefined
  if (!pending.length || typeof loadTx !== 'function') return { failedIds, failureReason }
  await Promise.all(
    pending.map(async entry => {
      if (!entry.createTxId) return
      try {
        const res = await loadTx({ node, tx_id: entry.createTxId }, signal)
        const st = (res?.transaction?.status || '').toUpperCase()
        if (st === 'FAILED' || st === 'FAIL') {
          failedIds.add(entry.createTxId)
          if (!failureReason && res?.transaction?.error) failureReason = res.transaction.error
        }
      } catch {                                                              }
    }),
  )
  return { failedIds, failureReason }
}

async function pollPendingSessions() {
  if (!props.node || !props.owner || !expanded.value || !listPendingLocalSessions(props.owner).length) {
    stopPendingPoll()
    return
  }
  await refreshSessions()
  if (listPendingLocalSessions(props.owner).length) {
    schedulePendingPoll()
  } else {
    stopPendingPoll()
    emit('changed')
  }
}

function isSpotPair(pair: string): boolean {
  return pair.split('_')[0]?.startsWith('0x') ?? false
}

function pairShortLabel(pair: string): string {
  const idx = pair.indexOf('_')
  if (idx <= 0) return pair
  const base = pair.slice(0, idx)
  const quote = pair.slice(idx + 1)
  const bLabel = base.startsWith('0x') ? (assetDisplayLabel(base) || base.slice(0, 8)) : base
  const qLabel = quote === ETH_DAI_ASSET_ID ? 'ETH.DAI' : (assetDisplayLabel(quote) || quote.slice(0, 8))
  return `${bLabel}/${qLabel}`
}

function pairWithKindLabel(pair: string): string {
  const kind = isSpotPair(pair) ? text('现货', 'Spot') : text('永续', 'Perp')
  return `${pairShortLabel(pair)} ${kind}`
}

function cardTitle(pairs: string[]): string {
  if (!pairs?.length) return text('快捷交易账户', 'One-Click Account')
  const first = pairShortLabel(pairs[0]!)
  if (pairs.length === 1) return text(`快捷交易 · ${first}`, `One-Click · ${first}`)
  return text(`快捷交易 · ${first} 等 ${pairs.length} 个市场`, `One-Click · ${first} (+${pairs.length - 1})`)
}

function formatLeverage(lev: number): string {
  return lev > 0 ? text(`最高 ${lev}x`, `Up to ${lev}x`) : text('仅现货', 'Spot only')
}

function formatRemainingDuration(expiresAtHeight: number): string {
  if (!expiresAtHeight) return '—'
  if (currentHeight.value <= 0) return `#${expiresAtHeight}`
  const diff = expiresAtHeight - currentHeight.value
  if (diff <= 0) return text('已到期', 'Expired')
  const secs = diff * 5
  if (secs >= 86400) {
    const days = (secs / 86400).toFixed(secs >= 2 * 86400 ? 0 : 1).replace(/\.0$/, '')
    return text(`剩余约 ${days} 天`, `~${days}d left`)
  }
  if (secs >= 3600) {
    const hrs = Math.max(1, Math.round(secs / 3600))
    return text(`剩余约 ${hrs} 小时`, `~${hrs}h left`)
  }
  return text(`剩余约 ${Math.max(1, Math.round(secs / 60))} 分钟`, `~${Math.max(1, Math.round(secs / 60))}m left`)
}

function nonZeroBalances(s: SessionRecord): SessionBalanceItem[] {
  const list = (s.balances || []).filter(b =>
    (b.balance && b.balance !== '0') || (b.order_frozen && b.order_frozen !== '0'),
  )
                                                                
  const rank = (t: string) => (t === ETH_DAI_ASSET_ID ? 0 : t === FB_ASSET_ID ? 1 : 2)
  return list.sort((a, b) => rank(a.token) - rank(b.token))
}

function balanceLabel(token: string): string {
  if (token === ETH_DAI_ASSET_ID) return text('可用 ETH.DAI', 'Available ETH.DAI')
  if (token === FB_ASSET_ID) return text('手续费 FB', 'Gas FB')
  return assetDisplayLabel(token) || token.slice(0, 8)
}

function togglePair(pair: string) {
  const cur = new Set(selectedPairs.value)
  if (cur.has(pair)) cur.delete(pair)
  else cur.add(pair)
  selectedPairs.value = Array.from(cur)
}

async function refreshSessions() {
  if (!props.node || !props.owner || !expanded.value) return
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  loadError.value = ''
  try {
    const [listResp, marketsResp, govResp, txCheck] = await Promise.all([
      fetchSessionList(props.node, props.owner, controller.signal),
      fetchOracleMarkets(props.node, controller.signal).catch(() => ({ markets: [] })),
      fetchGovParams(props.node, controller.signal).catch(() => null),
      checkPendingFailedTxIds(props.node, props.owner, controller.signal),
    ])
    if (controller.signal.aborted) return
    if (govResp && Number.isFinite(govResp.height) && govResp.height > 0) {
      currentHeight.value = govResp.height
    }
    sessions.value = Array.isArray(listResp.sessions) ? listResp.sessions : []
    const { failedEntries, expiredEntries } = reconcileLocalSessionKeys(props.owner, sessions.value, txCheck.failedIds)
    if (failedEntries.length) {
      actionError.value = text(
        `快捷交易开通失败，已自动清理本地临时密钥${txCheck.failureReason ? `：${txCheck.failureReason}` : '。'}`,
        `One-click trading setup failed on-chain; local key cleared${txCheck.failureReason ? `: ${txCheck.failureReason}` : '.'}`,
      )
    } else if (expiredEntries.length) {
      actionError.value = text(
        '待确认的快捷交易超时未上链（>120s），已自动清理本地临时密钥。',
        'Pending one-click account timed out (>120s) without confirmation; local key cleared.',
      )
    }
    const pairs = new Set<string>([`${FB_ASSET_ID}_${ETH_DAI_ASSET_ID}`])
    for (const m of marketsResp.markets || []) {
      const st = (m.status || '').replace(/^ORACLE_MARKET_/, '').toUpperCase()
      if (m.pair && st !== 'DELISTED' && st !== 'SETTLED') pairs.add(m.pair)
    }
    if (pairs.size > 1) suggestedPairs.value = Array.from(pairs)
    if (listPendingLocalSessions(props.owner).length) schedulePendingPoll()
  } catch (err) {
    if (!controller.signal.aborted) {
      loadError.value = err instanceof Error ? err.message : String(err)
    }
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

function onToggle(e: Event) {
  expanded.value = (e.target as HTMLDetailsElement).open
  if (expanded.value) void refreshSessions()
  else stopPendingPoll()
}

watch(() => [props.node, props.owner] as const, () => {
  stopPendingPoll()
  sessions.value = []
  actionMsg.value = ''
  actionError.value = ''
  userToggledCreate.value = null
  if (expanded.value && props.node && props.owner) void refreshSessions()
}, { immediate: Boolean(props.defaultOpen) })

onUnmounted(() => {
  stopPendingPoll()
  loadController?.abort()
})

function buildFundsString(entries: Array<{ token: string; amount: string; decimals: number }>): string {
  const parts: string[] = []
  for (const item of entries) {
    const trimmed = item.amount.trim()
    if (!trimmed) continue
    const raw = toRawAmt(trimmed, item.decimals)
    if (!/^\d+$/.test(raw) || BigInt(raw) <= 0n) {
      throw new Error(text('转入金额必须大于 0。', 'Funding amount must be greater than 0.'))
    }
    parts.push(`${item.token}:${raw}`)
  }
  return parts.join(',')
}

async function resolveCurrentHeight(): Promise<number> {
  try {
    const gov = await fetchGovParams(props.node)
    if (gov && Number.isFinite(gov.height) && gov.height > 0) {
      currentHeight.value = gov.height
      return gov.height
    }
  } catch {                      }
  return currentHeight.value
}

async function createSession() {
  if (actionBusy.value || props.disabled || !props.owner || !props.node) return
  actionError.value = ''
  actionMsg.value = ''
  try {
    const pairSet = new Set(selectedPairs.value)
    for (const raw of customPairsInput.value.split(',')) {
      const p = raw.trim()
      if (p) pairSet.add(p)
    }
    const allowedPairs = Array.from(pairSet).sort()
    if (!allowedPairs.length || allowedPairs.length > 32) {
      throw new Error(text('请至少选择 1 个交易市场（最多 32 个）。', 'Select between 1 and 32 markets.'))
    }
    const lev = Number(maxLeverage.value)
    if (!Number.isInteger(lev) || lev < 0 || lev > 100) {
      throw new Error(text('最高杠杆须为 0~100 整数（0 表示仅现货）。', 'Max leverage must be an integer 0-100 (0 = spot only).'))
    }
    const maxTtl = maxTtlBlocks.value
    const ttl = Number(ttlBlocks.value)
    if (!Number.isInteger(ttl) || ttl < 10 || ttl > maxTtl) {
      throw new Error(text(`有效区块数须在 10 ~ ${maxTtl} 之间。`, `Duration blocks must be between 10 and ${maxTtl}.`))
    }
    const initialFunds = buildFundsString([
      { token: FB_ASSET_ID, amount: initFB.value, decimals: 8 },
      { token: ETH_DAI_ASSET_ID, amount: initDAI.value, decimals: 18 },
    ])

    actionBusy.value = 'create'
    const [curHeight, nonceInfo] = await Promise.all([
      resolveCurrentHeight(),
      fetchSessionNonce(props.node, props.owner).catch(() => ({ address: props.owner, nonce: 0, chain_id: activeWalletChainId() })),
    ])
    if (curHeight <= 0) {
      throw new Error(text('无法获取当前区块高度，请稍后重试。', 'Unable to fetch current block height. Please retry.'))
    }
    const expiresAtHeight = curHeight + ttl
    const kp = generateEphemeralSessionKeypair()
    const chainId = nonceInfo.chain_id || activeWalletChainId()
    const predictedSessionId = deriveSessionId(chainId, props.owner.toLowerCase(), nonceInfo.nonce, kp.publicKeyHex)

    const result = await sendWalletTransaction(props.node, {
      type: 'session_create',
      sessionAlgo: 'SIGN_ALGO_ECDSA_SECP256K1_DEX',
      sessionPubKey: kp.publicKeyHex,
      allowedPairs: allowedPairs.join(','),
      maxLeverage: String(lev),
      expiresAtHeight: String(expiresAtHeight),
      initialFunds,
    })

    saveLocalSessionKey({
      owner: props.owner.toLowerCase(),
      sessionId: predictedSessionId,
      sessionAddress: `session:${predictedSessionId}`,
      privateKeyHex: kp.privateKeyHex,
      publicKeyHex: kp.publicKeyHex,
      allowedPairs,
      maxLeverage: lev,
      expiresAtHeight,
      createdAt: Date.now(),
      status: 'pending',
      createTxId: result.txId,
    })
    userToggledCreate.value = null
    actionMsg.value = text(
      '快捷交易开通申请已提交，正在等待链上确认（确认后即可免弹窗下单）。',
      'One-click trading request submitted. Waiting for on-chain confirmation.',
    )
    emit('changed')
    stopPendingPoll()
    schedulePendingPoll()
  } catch (err) {
    actionError.value = local20WalletErrorMessage(err, !locale.value.startsWith('zh'))
  } finally {
    actionBusy.value = ''
  }
}

async function fundSession(s: SessionRecord) {
  if (actionBusy.value || props.disabled) return
  actionError.value = ''
  actionMsg.value = ''
  try {
    const token = fundAsset.value[s.session_id] || ETH_DAI_ASSET_ID
    const decimals = token === FB_ASSET_ID ? 8 : 18
    const amt = (fundAmount.value[s.session_id] || '').trim()
    if (!amt) throw new Error(text('请输入转入数量。', 'Enter an amount to fund.'))
    const funds = buildFundsString([{ token, amount: amt, decimals }])
    actionBusy.value = `fund:${s.session_id}`
    const res = await sendWalletTransaction(props.node, { type: 'session_fund', sessionId: s.session_id, funds })
    fundAmount.value[s.session_id] = ''
    actionMsg.value = text(`转入资金已提交（${res.txId.slice(0, 10)}…）。`, `Funding submitted (${res.txId.slice(0, 10)}…).`)
    emit('changed')
    setTimeout(() => void refreshSessions(), 1500)
  } catch (err) {
    actionError.value = local20WalletErrorMessage(err, !locale.value.startsWith('zh'))
  } finally {
    actionBusy.value = ''
  }
}

async function withdrawSession(s: SessionRecord) {
  if (actionBusy.value || props.disabled) return
  actionError.value = ''
  actionMsg.value = ''
  try {
    actionBusy.value = `withdraw:${s.session_id}`
    const res = await sendWalletTransaction(props.node, { type: 'session_withdraw', sessionId: s.session_id, funds: '' })
    actionMsg.value = text(`取回空闲余额已提交（${res.txId.slice(0, 10)}…）。`, `Idle balance withdrawal submitted (${res.txId.slice(0, 10)}…).`)
    emit('changed')
    setTimeout(() => void refreshSessions(), 1500)
  } catch (err) {
    actionError.value = local20WalletErrorMessage(err, !locale.value.startsWith('zh'))
  } finally {
    actionBusy.value = ''
  }
}

async function revokeSession(s: SessionRecord) {
  if (actionBusy.value || props.disabled) return
  actionError.value = ''
  actionMsg.value = ''
  try {
    actionBusy.value = `revoke:${s.session_id}`
    const res = await sendWalletTransaction(props.node, { type: 'session_revoke', sessionId: s.session_id })
    removeLocalSessionKey(s.session_id)
    actionMsg.value = text(`已停用快捷交易并申请退回余额（${res.txId.slice(0, 10)}…）。`, `One-click account disabled and refund requested (${res.txId.slice(0, 10)}…).`)
    emit('changed')
    setTimeout(() => void refreshSessions(), 1500)
  } catch (err) {
    actionError.value = local20WalletErrorMessage(err, !locale.value.startsWith('zh'))
  } finally {
    actionBusy.value = ''
  }
}

function clearBrowserKeys() {
  clearLocalSessionKeys(props.owner)
  actionMsg.value = text('已退出本页免弹窗快捷模式（链上资金与仓位不受影响）。', 'Exited one-click mode on this tab (on-chain funds and positions are unaffected).')
}
</script>

<template>
  <details class="session-panel" :open="expanded" data-testid="session-key-panel" @toggle="onToggle">
    <summary class="session-summary">
      <span class="session-title">
        <KeyRound :size="16" aria-hidden="true" />
        <strong>{{ text('免弹窗快捷交易', 'One-Click Trading') }}</strong>
        <span v-if="localCountForOwner" class="session-pill is-ready">
          <Zap :size="12" aria-hidden="true" />
          {{ text(`已就绪 ${localCountForOwner} 个`, `${localCountForOwner} ready`) }}
        </span>
      </span>
      <span class="session-chevron">{{ expanded ? text('收起', 'Hide') : text('展开管理', 'Manage') }}</span>
    </summary>

    <div class="session-body">
      <div class="session-notice" role="note">
        <ShieldCheck :size="16" class="notice-ico" aria-hidden="true" />
        <ul class="notice-list">
          <li>
            <strong>{{ text('资金隔离更安全：', 'Isolated funds:') }}</strong>
            {{ text('仅允许下单、撤单、平仓，绝不能转账或提币，主钱包其余资产完全隔离。', 'Can only place/cancel orders and close positions—never transfer or withdraw. Your main wallet stays isolated.') }}
          </li>
          <li>
            <strong>{{ text('临时有效：', 'Temporary access:') }}</strong>
            {{ text('授权仅保存在当前浏览器页面，关闭页面或点击停用即失效（主钱包建议留 ≥ 10 FB 免账户租金）。', 'Active only in this browser tab; closing the tab or disabling ends it immediately (keep ≥ 10 FB in your main wallet for rent exemption).') }}
          </li>
        </ul>
      </div>

      <div class="top-bar">
        <button type="button" class="s-btn" :disabled="loading" @click="refreshSessions">
          <RefreshCw :size="14" :class="{ spin: loading }" aria-hidden="true" />
          {{ text('刷新状态', 'Refresh') }}
        </button>
        <button v-if="localCountForOwner" type="button" class="s-btn danger" @click="clearBrowserKeys">
          <Trash2 :size="14" aria-hidden="true" />
          {{ text('退出本页快捷模式', 'Clear tab keys') }}
        </button>
        <button
          v-if="hasAnySessions && !showCreateForm"
          type="button"
          class="s-btn primary ml-auto"
          data-testid="session-open-create-btn"
          @click="userToggledCreate = true"
        >
          <Plus :size="14" aria-hidden="true" />
          {{ text('开通新的快捷交易', 'New One-Click Account') }}
        </button>
      </div>

      <p v-if="actionMsg" class="s-status ok" role="status">{{ actionMsg }}</p>
      <p v-if="actionError || loadError" class="s-status err" role="alert">{{ actionError || loadError }}</p>

                                                                                            
      <div v-if="pendingLocalSessions.length" class="session-list" data-testid="session-pending-list">
        <article v-for="ps in pendingLocalSessions" :key="`pending-${ps.sessionId}`" class="session-card pending">
          <header class="sc-head">
            <div class="sc-id">
              <strong class="sc-title">{{ cardTitle(ps.allowedPairs) }}</strong>
              <span class="status-pill is-pending" data-testid="session-pending-badge">
                {{ text('链上确认中…', 'Confirming on-chain…') }}
              </span>
            </div>
            <span class="sc-meta">{{ formatLeverage(ps.maxLeverage) }} · {{ formatRemainingDuration(ps.expiresAtHeight) }}</span>
          </header>
          <div class="sc-pairs">
            <span v-for="p in ps.allowedPairs" :key="p" class="mini-tag">{{ pairWithKindLabel(p) }}</span>
          </div>
          <details class="sc-tech">
            <summary>{{ text('链上详情', 'On-chain details') }}</summary>
            <div class="sc-tech-body mono">
              <span>{{ ps.sessionAddress }}</span>
              <span>{{ text('到期区块', 'Expires') }} #{{ ps.expiresAtHeight }}</span>
              <a v-if="ps.createTxId" :href="detailRouteHref('tx', ps.createTxId, node)">tx {{ ps.createTxId.slice(0, 12) }}…</a>
            </div>
          </details>
        </article>
      </div>

      <div v-if="sessions.length" class="session-list">
        <article v-for="s in sessions" :key="s.session_id" class="session-card" :class="{ closing: s.status === 'closing' }">
          <header class="sc-head">
            <div class="sc-id">
              <strong class="sc-title">{{ cardTitle(s.allowed_pairs) }}</strong>
              <span v-if="s.status === 'closing'" class="status-pill is-closing">
                {{ text('待平仓（快捷下单已停用）', 'Closing (quick-trade disabled)') }}
              </span>
              <span v-else-if="localSessionIds.has(s.session_id)" class="status-pill is-active">
                {{ text('已就绪 · 可免弹窗下单', 'Ready · One-click active') }}
              </span>
              <span v-else class="status-pill is-remote">
                {{ text('本页未载入（可停用退回余额）', 'Not loaded in this tab (can revoke)') }}
              </span>
            </div>
            <span class="sc-meta">{{ formatLeverage(s.max_leverage) }} · {{ formatRemainingDuration(s.expires_at_height) }}</span>
          </header>

          <div class="sc-pairs">
            <span v-for="p in s.allowed_pairs" :key="p" class="mini-tag">{{ pairWithKindLabel(p) }}</span>
          </div>

          <div class="sc-balances">
            <template v-if="nonZeroBalances(s).length">
              <span v-for="b in nonZeroBalances(s)" :key="b.token" class="bal-chip">
                <span class="bal-name">{{ balanceLabel(b.token) }}:</span>
                <b class="mono">{{ formatAssetAmount(b.balance, b.token) }}</b>
                <small v-if="b.order_frozen && b.order_frozen !== '0'" class="bal-frozen">
                  ({{ text('挂单冻结', 'frozen') }} {{ formatAssetAmount(b.order_frozen, b.token) }})
                </small>
              </span>
            </template>
            <span v-else-if="s.open_positions > 0" class="bal-locked-note" data-testid="session-locked-margin-hint">
              {{ text(
                `闲置余额 0（资金已作为保证金锁定在 ${s.open_positions} 个未平仓位中）`,
                `Idle balance 0 (margin locked in ${s.open_positions} open position(s))`,
              ) }}
            </span>
            <span v-else class="muted">
              {{ text('闲置余额 0（请先转入资金）', 'Idle balance 0 (fund to start)') }}
            </span>
          </div>

          <div v-if="s.status === 'closing'" class="closing-alert" role="status">
            <p class="closing-text">
              {{ text(
                `当前仍有 ${s.open_positions} 个未平永续仓位，资金锁定在仓位保证金中。快捷下单已停用，请用主钱包前往永续页面平仓或补保证金，全部平仓后余额将自动退回主钱包。`,
                `${s.open_positions} open perpetual position(s) remain with funds locked as margin. One-click trading is disabled—close or add margin from your main wallet on Futures; remaining funds return automatically once flat.`,
              ) }}
            </p>
            <button type="button" class="s-btn warn-cta" data-testid="session-go-futures-btn" @click="emit('open-futures')">
              {{ text('前往永续平仓', 'Go to Futures to Close') }}
              <ArrowRight :size="14" aria-hidden="true" />
            </button>
          </div>

          <div v-if="s.status === 'active'" class="sc-actions">
            <div class="fund-inline">
              <select
                class="s-input compact"
                :value="fundAsset[s.session_id] || ETH_DAI_ASSET_ID"
                @change="fundAsset[s.session_id] = ($event.target as HTMLSelectElement).value"
              >
                <option :value="ETH_DAI_ASSET_ID">ETH.DAI</option>
                <option :value="FB_ASSET_ID">FB</option>
              </select>
              <input
                class="s-input compact"
                type="text"
                inputmode="decimal"
                :placeholder="text('转入数量', 'Amount')"
                :value="fundAmount[s.session_id] || ''"
                @input="fundAmount[s.session_id] = ($event.target as HTMLInputElement).value"
              />
              <button type="button" class="s-btn" :disabled="disabled || !!actionBusy" @click="fundSession(s)">
                {{ text('转入资金', 'Fund') }}
              </button>
            </div>
            <button type="button" class="s-btn" :disabled="disabled || !!actionBusy" @click="withdrawSession(s)">
              {{ text('取回空闲余额', 'Withdraw idle') }}
            </button>
            <button
              type="button"
              class="s-btn danger"
              data-testid="session-revoke-btn"
              :disabled="disabled || !!actionBusy"
              @click="revokeSession(s)"
            >
              {{ text('停用并退回余额', 'Disable & Refund') }}
            </button>
          </div>

          <details class="sc-tech">
            <summary>{{ text('链上详情', 'On-chain details') }}</summary>
            <div class="sc-tech-body mono">
              <a :href="detailRouteHref('address', s.session_address, node)">{{ s.session_address }}</a>
              <span>{{ text('到期区块', 'Expires') }} #{{ s.expires_at_height }}</span>
              <span>Nonce {{ s.nonce }}</span>
            </div>
          </details>
        </article>
      </div>

                                                                            
      <form v-if="showCreateForm" class="session-create-form" @submit.prevent="createSession">
        <div class="form-head">
          <strong>{{ text('开通免弹窗快捷交易', 'Set Up One-Click Trading') }}</strong>
          <button v-if="hasAnySessions" type="button" class="link-btn" @click="userToggledCreate = false">
            {{ text('收起', 'Hide') }}
          </button>
        </div>

        <div class="form-row">
          <label>{{ text('1. 选择要交易的市场', '1. Choose markets') }}</label>
          <div class="pair-chips">
            <button
              v-for="p in suggestedPairs"
              :key="p"
              type="button"
              :class="['pair-chip', { active: selectedPairs.includes(p) }]"
              @click="togglePair(p)"
            >{{ pairWithKindLabel(p) }}</button>
          </div>
          <details class="adv-box">
            <summary>{{ text('高级：手动添加交易对', 'Advanced: add pair manually') }}</summary>
            <input
              v-model="customPairsInput"
              type="text"
              class="s-input"
              :placeholder="text('输入逗号分隔的交易对键', 'Comma-separated pair keys')"
            />
          </details>
        </div>

        <div class="form-row">
          <label>{{ text('2. 最高杠杆上限', '2. Max leverage') }}</label>
          <div class="preset-row">
            <button
              v-for="opt in leveragePresets"
              :key="opt.val"
              type="button"
              :class="['preset-btn', { active: maxLeverage === opt.val }]"
              @click="maxLeverage = opt.val"
            >{{ text(opt.zh, opt.en) }}</button>
            <input v-model="maxLeverage" type="number" min="0" max="100" class="s-input mini-num" :aria-label="text('自定义杠杆', 'Custom leverage')" />
          </div>
        </div>

        <div class="form-row">
          <label>{{ text('3. 有效时长', '3. Duration') }}</label>
          <div class="preset-row">
            <button
              v-for="opt in ttlPresets"
              :key="opt.blocks"
              type="button"
              :class="['preset-btn', { active: ttlBlocks === String(opt.blocks) }]"
              @click="ttlBlocks = String(opt.blocks)"
            >{{ text(opt.zh, opt.en) }}</button>
          </div>
          <small class="field-hint">{{ text(`约 ${ttlBlocks} 个区块（到期后自动失效）`, `~${ttlBlocks} blocks (expires automatically)`) }}</small>
          <details class="adv-box">
            <summary>{{ text('高级选项：自定义有效块数', 'Advanced: custom block duration') }}</summary>
            <input v-model="ttlBlocks" type="number" min="10" :max="isLocal20Chain ? 5000 : 120960" class="s-input compact" />
          </details>
        </div>

        <div class="form-row">
          <label>{{ text('4. 启动资金（随时可取回）', '4. Starting funds (withdraw anytime)') }}</label>
          <div class="funds-grid">
            <label class="s-field">
              <span>{{ text('交易本金 (ETH.DAI)', 'Trading capital (ETH.DAI)') }}</span>
              <input v-model="initDAI" type="text" inputmode="decimal" class="s-input" placeholder="0" />
              <small class="field-hint">{{ text('用作合约保证金或现货买入，随时可取回', 'Used for perp margin or spot buys; withdraw anytime') }}</small>
            </label>
            <label class="s-field">
              <span>{{ text('手续费预存 (FB)', 'Gas deposit (FB)') }}</span>
              <input v-model="initFB" type="text" inputmode="decimal" class="s-input" placeholder="0.1" />
              <small class="field-hint">{{ text('免弹窗下单的极少链上燃气费，约 0.00001 FB/笔', 'Tiny gas fee for one-click orders (~0.00001 FB/tx)') }}</small>
            </label>
          </div>
        </div>

        <div class="form-actions">
          <button type="submit" class="s-btn primary" :disabled="disabled || !!actionBusy">
            {{ actionBusy === 'create' ? text('等待钱包确认…', 'Confirm in wallet…') : text('开启快捷交易（钱包确认 1 次）', 'Enable One-Click Trading (1 sig)') }}
          </button>
        </div>
      </form>
    </div>
  </details>
</template>

<style scoped>
.session-panel { margin-top: 20px; border: 1px solid #263345; border-radius: 14px; background: #0f172a; }
.session-summary { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 13px 16px; cursor: pointer; list-style: none; user-select: none; }
.session-summary::-webkit-details-marker { display: none; }
.session-title { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; color: #e2e8f0; font-size: .95rem; }
.session-pill { display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px; border-radius: 999px; font-size: .74rem; font-weight: 600; }
.session-pill.is-ready { background: rgba(16, 185, 129, 0.16); border: 1px solid rgba(16, 185, 129, 0.42); color: #6ee7b7; }
.session-chevron { font-size: .8rem; color: #93c5fd; }
.session-body { padding: 0 16px 16px; display: grid; gap: 12px; border-top: 1px solid #1e293b; }
.session-notice { display: flex; gap: 10px; align-items: flex-start; margin-top: 12px; padding: 10px 12px; border-radius: 9px; background: rgba(56, 189, 248, 0.08); border: 1px solid rgba(56, 189, 248, 0.25); color: #bae6fd; font-size: .8rem; line-height: 1.5; }
.notice-ico { flex-shrink: 0; margin-top: 2px; color: #38bdf8; }
.notice-list { margin: 0; padding-left: 16px; display: grid; gap: 3px; }
.top-bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.ml-auto { margin-left: auto; }
.session-create-form { display: grid; gap: 12px; padding: 14px; border-radius: 10px; background: #0b1221; border: 1px solid #1e293b; }
.form-head { display: flex; align-items: center; justify-content: space-between; color: #f1f5f9; font-size: .9rem; }
.link-btn { background: none; border: 0; color: #93c5fd; font-size: .78rem; cursor: pointer; padding: 2px 4px; }
.form-row { display: grid; gap: 6px; }
.form-row > label, .s-field > span { font-size: .8rem; color: #cbd5e1; font-weight: 600; }
.pair-chips, .preset-row { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.pair-chip, .preset-btn { padding: 5px 11px; border-radius: 999px; border: 1px solid #334762; background: #152238; color: #cbd5e1; font-size: .76rem; cursor: pointer; }
.pair-chip.active, .preset-btn.active { background: #1d4ed8; border-color: #60a5fa; color: #fff; font-weight: 600; }
.funds-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.s-field { display: grid; gap: 4px; align-content: start; }
.field-hint { font-size: .72rem; color: #94a3b8; line-height: 1.35; }
.s-input { width: 100%; min-width: 0; border: 1px solid #334762; border-radius: 7px; padding: 7px 9px; background: #0f172a; color: #e2e8f0; font-size: .82rem; box-sizing: border-box; }
.s-input.compact { width: auto; min-width: 90px; padding: 5px 8px; font-size: .78rem; }
.s-input.mini-num { width: 72px; padding: 4px 8px; font-size: .78rem; }
.adv-box { margin-top: 2px; }
.adv-box summary { font-size: .74rem; color: #94a3b8; cursor: pointer; user-select: none; }
.adv-box > .s-input { margin-top: 6px; }
.form-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.s-btn { display: inline-flex; align-items: center; gap: 5px; padding: 7px 12px; border: 1px solid #334762; border-radius: 7px; background: #192a42; color: #dbeafe; font-size: .8rem; cursor: pointer; }
.s-btn.primary { background: #1e4978; border-color: #477bb1; font-weight: 600; }
.s-btn.danger { background: rgba(239, 68, 68, 0.14); border-color: rgba(239, 68, 68, 0.45); color: #fca5a5; }
.s-btn.warn-cta { background: rgba(245, 158, 11, 0.22); border-color: rgba(245, 158, 11, 0.55); color: #fef3c7; font-weight: 700; white-space: nowrap; }
.s-btn:disabled { opacity: .55; cursor: default; }
.s-status { margin: 0; padding: 8px 10px; border-radius: 8px; font-size: .8rem; }
.s-status.ok { background: rgba(16, 185, 129, 0.12); border: 1px solid rgba(16, 185, 129, 0.35); color: #a7f3d0; }
.s-status.err { background: rgba(239, 68, 68, 0.14); border: 1px solid rgba(239, 68, 68, 0.4); color: #fca5a5; }
.session-list { display: grid; gap: 10px; }
.session-card { padding: 12px; border-radius: 10px; background: #0b1221; border: 1px solid #263345; display: grid; gap: 9px; }
.session-card.closing { border-color: rgba(245, 158, 11, 0.55); }
.session-card.pending { border-color: rgba(56, 189, 248, 0.45); border-style: dashed; }
.sc-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; }
.sc-id { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.sc-title { color: #f8fafc; font-size: .88rem; }
.sc-meta { font-size: .76rem; color: #94a3b8; }
.status-pill { padding: 2px 8px; border-radius: 999px; font-size: .7rem; font-weight: 700; }
.status-pill.is-active { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; }
.status-pill.is-closing { background: rgba(245, 158, 11, 0.18); color: #fcd34d; }
.status-pill.is-remote { background: rgba(148, 163, 184, 0.16); color: #cbd5e1; }
.status-pill.is-pending { background: rgba(56, 189, 248, 0.2); color: #bae6fd; }
.closing-alert { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; padding: 9px 11px; border-radius: 8px; background: rgba(245, 158, 11, 0.13); border: 1px solid rgba(245, 158, 11, 0.4); color: #fde68a; font-size: .79rem; line-height: 1.45; }
.closing-text { margin: 0; flex: 1 1 260px; }
.sc-pairs, .sc-balances { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; font-size: .78rem; }
.mini-tag, .bal-chip { padding: 3px 8px; border-radius: 6px; background: #152238; color: #e2e8f0; display: inline-flex; align-items: center; gap: 5px; }
.bal-name { color: #94a3b8; }
.bal-frozen { color: #94a3b8; font-size: .72rem; }
.bal-locked-note { color: #fde68a; font-size: .78rem; font-weight: 600; }
.sc-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; padding-top: 6px; border-top: 1px solid #1e293b; }
.fund-inline { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.sc-tech { font-size: .74rem; color: #64748b; }
.sc-tech summary { cursor: pointer; user-select: none; }
.sc-tech-body { display: flex; flex-wrap: wrap; gap: 10px; padding-top: 5px; color: #94a3b8; overflow-wrap: anywhere; }
.sc-tech-body a { color: #93c5fd; text-decoration: none; }
.muted { color: #94a3b8; font-size: .8rem; }
.mono { font-family: 'JetBrains Mono', ui-monospace, monospace; }
.spin { animation: spin .8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 720px) {
  .funds-grid { grid-template-columns: 1fr; }
}
</style>
