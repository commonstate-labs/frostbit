<script setup lang="ts">
import { FB_ASSET_ID } from '../../../shared/assetMetadata.mjs'
import { ref, computed, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { local20WalletErrorMessage } from '../local20Wallet'
import { normalizeDexAccountAddress } from '../dexAccountAddress'
import { sendWalletTransaction, wallet, walletAvailable } from '../walletStore'
import { assetDisplayLabel, assetPairDisplayLabelForKey, assetPairIdentityForKey, formatAssetAmount } from '../assetMetadata'
import { createSubscriptionTimeout, subscribe, unsubscribe } from '../useWebSocket'
import { computePopoverPosition } from '../oracleInspect'
import type { AccountInfo, RentStatus } from '../types'
import { fetchReferralHistory, type ReferralHistoryRecord } from '../api'
import {
  isUnmanagedRentStatus, livenessLabel, livenessClass, rentLedgerAvailableFB,
  hasNonZeroAmount,
} from '../accountHelpers'
import { isOfflineKicked, isSlashedFreeze } from '../minerLivenessUi'
import FlashNumber from './FlashNumber.vue'

const { t, locale } = useI18n()
const props = defineProps<{ node: string }>()

                                                        
const account = ref<AccountInfo | null>(null)

                             
const referrer = ref('')
const invitees = ref<string[]>([])
const inviteesHasMore = ref(false)
const loading = ref(false)

                             
const rebateRecords = ref<ReferralHistoryRecord[]>([])
const discountRecords = ref<ReferralHistoryRecord[]>([])
const rebateHistoryLoading = ref(false)
const discountLoading = ref(false)
const rebateHistoryError = ref('')
const discountHistoryError = ref('')
const accountLoadError = ref('')

const REBATE_PAGE_SIZE = 50
const rebatePage = ref(1)
const discountPage = ref(1)
const rebateCursors = ref<string[]>([''])
const discountCursors = ref<string[]>([''])
const rebateHasMore = ref(false)
const discountHasMore = ref(false)
let rebateRequestSeq = 0
let discountRequestSeq = 0
let disposed = false

                                                       
const detailTab = ref<'fees' | 'rebates'>('fees')

                                  
const hasBoundRewardAddress = computed(() => !!account.value?.reward_address?.trim())

const minerLockedBalance = computed(() => {
  return account.value?.balances?.[FB_ASSET_ID]?.miner_locked_balance || '0'
})
const hasLockedStake = computed(() => hasNonZeroAmount(minerLockedBalance.value))
const isActivelyMining = computed(() => !!account.value?.is_miner)
const hasMinerIdentity = computed(() => isActivelyMining.value || !!account.value?.miner_identity_complete)
const showRegistrationOnly = computed(() => !!account.value && !hasMinerIdentity.value && !hasLockedStake.value && !account.value.liveness)
const minerExitHeight = computed(() => account.value?.liveness?.exit_height || 0)
const isInFreezePeriod = computed(() => !isActivelyMining.value && hasLockedStake.value)
const isFrozenSlashed = computed(() => isSlashedFreeze(account.value?.liveness))
const isKickedUnbonding = computed(() => isOfflineKicked(account.value?.liveness))

const minerStateLabel = computed(() => {
  if (isFrozenSlashed.value) return t('referral.stakeStateSlashed')
  if (isKickedUnbonding.value) return t('referral.stakeStateKicked')
  if (isActivelyMining.value) return t('referral.stakeStateActive')
  if (isInFreezePeriod.value) return t('referral.stakeStateFrozen')
  return ''
})
const minerStateClass = computed(() => {
  if (isFrozenSlashed.value) return 'state-red'
  if (isActivelyMining.value) return 'state-green'
  if (isInFreezePeriod.value) return 'state-amber'
  return ''
})


                                           
const currentEndpoint = computed(() => account.value?.ip || '')

                                
const referrerInput = ref('')
const bindLoading = ref(false)
const bindResult = ref('')

                             
const inviteLink = computed(() => {
  if (!wallet.connected) return ''
  return `${location.origin}?ref=${wallet.address}`
})
const copied = ref(false)
const addrCopied = ref(false)

function copyLink() {
  if (!inviteLink.value) return
  navigator.clipboard.writeText(inviteLink.value)
  copied.value = true
  setTimeout(() => copied.value = false, 2000)
}
function copyAddr() {
  if (!account.value?.address) return
  navigator.clipboard.writeText(account.value.address)
  addrCopied.value = true
  setTimeout(() => addrCopied.value = false, 2000)
}

function formatBalance(v?: string, token = FB_ASSET_ID) {
  return formatAssetAmount(v, token)
}

function quoteTokenFromPair(pair?: string): string {
  const identity = assetPairIdentityForKey(pair)
  if (identity) return identity.quote
  const parts = String(pair || '').split('_')
  return parts.length === 2 ? parts[1] : ''
}

function safeRaw(v?: string): bigint {
  try { return BigInt(v || '0') } catch { return 0n }
}

function formatPairQuoteAmount(record: any, field: string): string {
  return formatAssetAmount(record?.[field] || '0', quoteTokenFromPair(record?.pair))
}

function formatQuoteTotals(records: any[], valueOf: (r: any) => bigint): string {
  const totals = new Map<string, bigint>()
  for (const r of records) {
    const token = quoteTokenFromPair(r?.pair)
    totals.set(token, (totals.get(token) || 0n) + valueOf(r))
  }
  const parts = Array.from(totals.entries())
    .filter(([, amount]) => amount !== 0n)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([token, amount]) => `${formatAssetAmount(amount.toString(), token)} ${assetDisplayLabel(token)}`.trim())
  if (parts.length) return parts.join(' / ')
  const zeroToken = Array.from(totals.keys()).sort()[0] || FB_ASSET_ID
  return `0 ${assetDisplayLabel(zeroToken)}`.trim()
}

const totalRebateDisplay = computed(() => formatQuoteTotals(rebateRecords.value, r => safeRaw(r?.referrer_rebate)))
const totalDiscountDisplay = computed(() => formatQuoteTotals(discountRecords.value, r => safeRaw(r?.full_fee) - safeRaw(r?.actual_fee)))

const referralSubscriptionTimeout = createSubscriptionTimeout(() => {
  loading.value = false
  accountLoadError.value = t('referral.loadFailed')
})

async function loadDiscountPage(page: number) {
  if (!wallet.connected || !wallet.address || !props.node || page < 1) return
  const cursor = discountCursors.value[page - 1]
  if (cursor === undefined) return

  const node = props.node
  const address = wallet.address
  const requestSeq = ++discountRequestSeq
  discountLoading.value = true
  discountHistoryError.value = ''
  try {
    const data = await fetchReferralHistory(node, address, 'discount', REBATE_PAGE_SIZE, cursor)
    if (requestSeq !== discountRequestSeq || node !== props.node || address !== wallet.address) return
    discountRecords.value = data.records
    discountHasMore.value = !!data.has_more
    discountPage.value = page
    const cursors = discountCursors.value.slice(0, page)
    if (data.has_more && data.next_cursor) cursors[page] = data.next_cursor
    discountCursors.value = cursors
  } catch {
    if (requestSeq === discountRequestSeq && node === props.node && address === wallet.address) {
      discountHistoryError.value = t('referral.historyLoadFailed')
    }
  } finally {
    if (requestSeq === discountRequestSeq) discountLoading.value = false
  }
}

async function loadRebatePage(page: number) {
  if (!wallet.connected || !wallet.address || !props.node || page < 1) return
  const cursor = rebateCursors.value[page - 1]
  if (cursor === undefined) return

  const node = props.node
  const address = wallet.address
  const requestSeq = ++rebateRequestSeq
  rebateHistoryLoading.value = true
  rebateHistoryError.value = ''
  try {
    const data = await fetchReferralHistory(node, address, 'rebate', REBATE_PAGE_SIZE, cursor)
    if (requestSeq !== rebateRequestSeq || node !== props.node || address !== wallet.address) return
    rebateRecords.value = data.records
    rebateHasMore.value = !!data.has_more
    rebatePage.value = page
    const cursors = rebateCursors.value.slice(0, page)
    if (data.has_more && data.next_cursor) cursors[page] = data.next_cursor
    rebateCursors.value = cursors
  } catch {
    if (requestSeq === rebateRequestSeq && node === props.node && address === wallet.address) {
      rebateHistoryError.value = t('referral.historyLoadFailed')
    }
  } finally {
    if (requestSeq === rebateRequestSeq) rebateHistoryLoading.value = false
  }
}

function resetReferralHistory(load = true) {
  rebateRequestSeq++
  discountRequestSeq++
  rebateRecords.value = []
  discountRecords.value = []
  rebatePage.value = 1
  discountPage.value = 1
  rebateCursors.value = ['']
  discountCursors.value = ['']
  rebateHasMore.value = false
  discountHasMore.value = false
  rebateHistoryError.value = ''
  discountHistoryError.value = ''
  rebateHistoryLoading.value = false
  discountLoading.value = false
  if (load && wallet.connected && wallet.address && props.node) {
    void loadDiscountPage(1)
    void loadRebatePage(1)
  }
}

function onReferralPush(data: any) {
  if (!wallet.connected || !wallet.address || !props.node) return
  if (data?.address?.account?.address && data.address.account.address !== wallet.address) return
  referralSubscriptionTimeout.clear()
  if (data?.error) {
    accountLoadError.value = t('referral.loadFailed')
    loading.value = false
    return
  }
  if (data?.info) {
    referrer.value = data.info.referrer || ''
    invitees.value = data.info.invitees || []
    inviteesHasMore.value = !!data.info.has_more
  }
  if (data?.info_error || data?.address_error) {
    accountLoadError.value = t('referral.loadFailed')
  }
  if (data?.address) {
    const newAcc = data.address.account
    const mine = newAcc && wallet.address && newAcc.address === wallet.address
    if (data.address.error || !newAcc || !mine) {
      accountLoadError.value = t('referral.loadFailed')
    } else {
      account.value = newAcc
      if (!data.info_error && !data.address_error) accountLoadError.value = ''
    }
  }
  loading.value = false
}

function loadInfo() {
  if (disposed) return
  if (!wallet.connected || !wallet.address || !props.node) {
    unsubscribe('referral', onReferralPush)
    referralSubscriptionTimeout.clear()
    account.value = null
    referrer.value = ''
    invitees.value = []
    inviteesHasMore.value = false
    loading.value = false
    accountLoadError.value = ''
    resetReferralHistory(false)
    return
  }
  loading.value = true
  accountLoadError.value = ''
  referralSubscriptionTimeout.restart()
  subscribe('referral', { node: props.node, address: wallet.address }, onReferralPush)
  resetReferralHistory(true)
}

watch(() => [wallet.connected, wallet.address, props.node], () => {
  account.value = null
  referrer.value = ''
  invitees.value = []
  inviteesHasMore.value = false
  bindResult.value = ''
  loadInfo()
}, { immediate: true })
                                                              
const activePop = ref<'' | 'rent' | 'invitees'>('')
const popPinned = ref(false)
const popAnchor = ref<HTMLElement | null>(null)
const popEl = ref<HTMLElement | null>(null)
const popPos = ref({ left: 8, top: 8 })
let popCloseTimer: ReturnType<typeof setTimeout> | undefined

function clearPopTimer() {
  if (popCloseTimer !== undefined) { clearTimeout(popCloseTimer); popCloseTimer = undefined }
}
function closePop() {
  clearPopTimer(); activePop.value = ''; popPinned.value = false; popAnchor.value = null
}
function schedulePopClose() {
  clearPopTimer()
  if (popPinned.value) return
  popCloseTimer = setTimeout(() => { popCloseTimer = undefined; if (!popPinned.value) closePop() }, 180)
}
function positionPop() {
  const a = popAnchor.value
  if (!a || !activePop.value || typeof window === 'undefined') return
  if (!document.contains(a)) return closePop()
  const r = a.getBoundingClientRect()
  const pr = popEl.value?.getBoundingClientRect()
  const p = computePopoverPosition(
    { left: r.left, top: r.top, bottom: r.bottom, width: r.width },
    pr?.width || Math.min(540, window.innerWidth - 16),
    pr?.height || 280,
    window.innerWidth,
    window.innerHeight,
  )
  popPos.value = { left: p.left, top: p.top }
}
function openPop(kind: 'rent' | 'invitees', e: Event, pin: boolean) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  clearPopTimer()
  if (pin && popPinned.value && activePop.value === kind) return closePop()
  if (!pin && popPinned.value && activePop.value && activePop.value !== kind) return
  activePop.value = kind
  popAnchor.value = el
  if (pin) popPinned.value = true
  requestAnimationFrame(positionPop)
}
function onPopDocPointerDown(e: PointerEvent) {
  if (!activePop.value) return
  const t = e.target as Node | null
  if (t && (popEl.value?.contains(t) || popAnchor.value?.contains(t))) return
  closePop()
}
function onPopDocKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && activePop.value) closePop()
}
function onPopViewportChange(e: Event) {
  if (!activePop.value) return
  if (e.type === 'scroll' && popEl.value && e.target instanceof Node && popEl.value.contains(e.target)) return
  if (popPinned.value) positionPop()
  else closePop()
}
watch(activePop, (val, oldVal) => {
  if (typeof window === 'undefined') return
  if (val && !oldVal) {
    document.addEventListener('pointerdown', onPopDocPointerDown)
    document.addEventListener('keydown', onPopDocKeyDown)
    window.addEventListener('resize', onPopViewportChange)
    window.addEventListener('scroll', onPopViewportChange, true)
  } else if (!val && oldVal) {
    document.removeEventListener('pointerdown', onPopDocPointerDown)
    document.removeEventListener('keydown', onPopDocKeyDown)
    window.removeEventListener('resize', onPopViewportChange)
    window.removeEventListener('scroll', onPopViewportChange, true)
  }
})
watch(() => [wallet.connected, wallet.address, props.node], closePop)

onUnmounted(() => {
  disposed = true
  closePop()
  if (typeof window !== 'undefined') {
    document.removeEventListener('pointerdown', onPopDocPointerDown)
    document.removeEventListener('keydown', onPopDocKeyDown)
    window.removeEventListener('resize', onPopViewportChange)
    window.removeEventListener('scroll', onPopViewportChange, true)
  }
  unsubscribe('referral', onReferralPush)
  referralSubscriptionTimeout.clear()
  resetReferralHistory(false)
})

async function bindReferrer() {
  if (!wallet.connected) return alert(t('referral.connectFirst'))
  if (!walletAvailable()) return alert(t('referral.connectFirst'))
  const input = referrerInput.value.trim()
  if (!input) return alert(t('referral.enterAddress'))
  const referrerAddress = normalizeDexAccountAddress(input)
  if (!referrerAddress) return alert(t('referral.invalidReferrer'))
  bindLoading.value = true
  bindResult.value = ''
  try {
    const res = await sendWalletTransaction(props.node, {
      type: 'set_referrer', referrerAddress,
    })
    bindResult.value = t('referral.bindSuccess') + (res?.txId ? ` TxID: ${res.txId}` : '')
    setTimeout(loadInfo, 2000)
  } catch (error) {
    const detail = local20WalletErrorMessage(error, locale.value === 'en')
    bindResult.value = t('referral.error') + detail
  } finally { bindLoading.value = false }
}

const urlRef = new URLSearchParams(location.search).get('ref')
if (urlRef) referrerInput.value = urlRef

function shortAddr(addr?: string) {
  return addr ? `${addr.slice(0, 10)}…${addr.slice(-8)}` : ''
}

                                                         
const fbBal = computed(() => account.value?.balances?.[FB_ASSET_ID])
const fbMining = computed(() => fbBal.value?.miner_locked_balance || '0')
const fbWitness = computed(() => fbBal.value?.witness_locked_balance || '0')
const fbOrder = computed(() => fbBal.value?.order_frozen_balance || '0')

const RENT_EXEMPT_MIN_RAW = '1000000000'
const RENT_PER_BLOCK_RAW = '100'
const RENT_ACTIVATION_FEE_RAW = '1000000'
const RENT_RECYCLE_ACCOUNT = '__rent_recycle_fund__'
const accountExists = computed(() => account.value?.exists !== false)
const rentStatus = computed(() => accountExists.value ? account.value?.rent_status : undefined)
const rentUnmanaged = computed(() => isUnmanagedRentStatus(rentStatus.value))
const rentManaged = computed(() => rentStatus.value?.managed === true)
const rentNominalRaw = computed(() => rentUnmanaged.value
  ? account.value?.total_fb_asset
  : rentStatus.value?.nominal_fb || account.value?.total_fb_asset)
const rentAvailableRaw = computed(() => rentLedgerAvailableFB(account.value))
const rentSpendableRaw = computed(() => rentStatus.value?.spendable_fb || '0')
const rentPendingRaw = computed(() => rentStatus.value?.pending_rent_fb || '0')
const rentUnpaidRaw = computed(() => rentStatus.value?.unpaid_rent_fb || '0')
const rentRequiredFundingRaw = computed(() => rentStatus.value?.required_funding_fb || '0')
const rentBalanceBucketsRaw = computed(() => rentStatus.value?.balance_buckets || account.value?.fb_balance_buckets || '0')
const rentIndexedClaimsRaw = computed(() => rentStatus.value?.indexed_claims || account.value?.fb_indexed_claims || '0')
const rentExemptMinRaw = computed(() => rentStatus.value?.exempt_min || RENT_EXEMPT_MIN_RAW)
const rentPerBlockRaw = computed(() => rentStatus.value?.rent_per_block || RENT_PER_BLOCK_RAW)
const rentActivationFeeRaw = computed(() => rentStatus.value?.activation_fee || RENT_ACTIVATION_FEE_RAW)
const rentRecycleAccount = computed(() => rentStatus.value?.recycle_account || RENT_RECYCLE_ACCOUNT)
const rentExemptHolding = computed(() => {
  const st = rentStatus.value
  if (!st?.exempt_asset || !st.exempt_asset_min) return ''
  const label = assetDisplayLabel(st.exempt_asset) || t('stateRent.genesisAssetFallback')
  return `${formatBalance(st.exempt_asset_total, st.exempt_asset)} ${label} ≥ ${formatBalance(st.exempt_asset_min, st.exempt_asset)} ${label}`
})

function rentDisplayState(status?: RentStatus): string {
  if (!status) return 'loading'
  const state = (status.state || '').toLowerCase()
  const phase = (status.work?.phase || '').toLowerCase()
  if (state === 'sweeping' || phase === 'sweep' || phase.startsWith('sweep_')) return 'sweeping'
  if (state === 'deferred') return 'deferred'
  if (state === 'needs_funding' && status.work?.next_action_height && status.work.next_action_height > status.as_of_height) return 'deferred'
  return state
}

const rentDisplayStateKey = computed(() => rentDisplayState(rentStatus.value))

const rentStateMeta = computed(() => {
  if (!accountExists.value) return { label: t('stateRent.statusAbsent'), cls: 'bad' }
  if (rentUnmanaged.value) return { label: t('stateRent.statusUnmanaged'), cls: 'muted' }
  if (!rentManaged.value) return { label: t(rentStatus.value ? 'stateRent.statusUnknown' : 'stateRent.statusLoading'), cls: 'muted' }
  const state = rentDisplayStateKey.value
  if (state === 'exempt') return { label: t('stateRent.statusExempt'), cls: 'good' }
  if (state === 'renting') return { label: t('stateRent.statusRenting'), cls: 'warn' }
  if (state === 'needs_funding') return { label: t('stateRent.statusNeedsFunding'), cls: 'bad' }
  if (state === 'deferred') return { label: t('stateRent.statusDeferred'), cls: 'bad' }
  if (state === 'sweeping') return { label: t('stateRent.statusSweeping'), cls: 'bad' }
  return { label: t('stateRent.statusUnknown'), cls: 'muted' }
})

const rentExpiryLabel = computed(() => {
  const st = rentStatus.value
  if (!st?.managed || st.state === 'exempt') return t('stateRent.expiryNone')
  if (!st.expire_height) return t('stateRent.expiryPending')
  if (rentDisplayState(st) !== 'renting') return `#${st.expire_height}`
  return t('stateRent.expiryBlocksLeft', { height: st.expire_height, blocks: st.blocks_remaining || 0 })
})

const rentWorkLabel = computed(() => {
  const work = rentStatus.value?.work
  if (!work?.next_action_height) return ''
  return `${t('stateRent.nextActionLabel')} #${work.next_action_height}${work.phase ? ` / ${work.phase}` : ''}`
})

const rentNotice = computed(() => {
  if (!accountExists.value) return t('stateRent.absentNotice')
  const st = rentStatus.value
  if (!st) return t('stateRent.loadingNotice')
  if (rentUnmanaged.value) return t('stateRent.unmanagedNotice')
  if (!st.managed) return t('stateRent.unknownNotice')
  const state = rentDisplayState(st)
  if (state === 'exempt') return t('stateRent.exemptNotice')
  if (state === 'renting') return t('stateRent.rentingNotice', { height: st.as_of_height })
  if (state === 'needs_funding') return t('stateRent.needsFundingNotice', { amount: formatBalance(st.required_funding_fb, FB_ASSET_ID) })
  if (state === 'deferred') return t('stateRent.deferredNotice', { height: st.work?.next_action_height || st.as_of_height + 1 })
  if (state === 'sweeping') return t('stateRent.sweepingNotice')
  return st.warning || t('stateRent.unknownNotice')
})

const rentNeedsAttention = computed(() =>
  !accountExists.value || (rentManaged.value && rentDisplayStateKey.value !== 'exempt'),
)
watch(rentNeedsAttention, closePop)
</script>

<template>
  <div class="profile-panel">
                            
    <div v-if="!wallet.connected" class="ref-empty">
      <div class="ref-empty-icon">
        <svg width="48" height="48" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5"><rect width="20" height="14" x="2" y="5" rx="2"/><path d="M2 10h20"/></svg>
      </div>
      <p>{{ t('referral.connectWallet') }}</p>
    </div>

    <template v-else>
      <div v-if="accountLoadError" class="load-error-banner">{{ accountLoadError }}</div>

                                                             
      <section class="identity">
        <div class="identity-main">
          <div class="avatar"></div>
          <div class="id-meta">
            <div class="id-label">{{ t('referral.address') }}</div>
            <div class="id-addr">
              <span>{{ account?.address }}</span>
              <button class="copy-btn" :title="addrCopied ? t('referral.copied') : t('referral.copy')" @click="copyAddr">
                <svg v-if="!addrCopied" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="#34d399" stroke-width="2.5"><polyline points="20 6 9 17 4 12"/></svg>
              </button>
              <span v-if="account?.is_miner" class="mini-chip"><span class="bullet"></span>{{ t('referral.isMiner') }}</span>
            </div>
          </div>
        </div>
        <div class="id-stats">
          <div class="id-stat"><span class="k">Nonce</span><span class="v">{{ account ? account.nonce ?? 0 : '—' }}</span></div>
          <div v-if="account?.liveness" class="id-stat">
            <span class="k">{{ t('referral.livenessState') }}</span>
            <span :class="['v', livenessClass(account.liveness.state)]">{{ livenessLabel(account.liveness.state) }}</span>
          </div>
          <div v-if="account?.liveness" class="id-stat">
            <span class="k">{{ t('referral.joinHeight') }}</span>
            <span class="v">{{ account.liveness.join_height }}</span>
          </div>
          <div v-if="account?.liveness?.stake" class="id-stat">
            <span class="k">{{ t('referral.livenessStake') }}</span>
            <span class="v good"><FlashNumber :raw="String(account.liveness.stake)" :text="formatBalance(String(account.liveness.stake), FB_ASSET_ID)" /></span>
          </div>
          <div v-if="account?.unclaimed_reward" class="id-stat">
            <span class="k">{{ t('referral.unclaimedReward') }}</span>
            <span class="v amber"><FlashNumber :raw="account.unclaimed_reward" :text="formatBalance(account.unclaimed_reward, FB_ASSET_ID)" /></span>
          </div>
        </div>

                                                                                           
        <div v-if="!rentNeedsAttention" class="rent-compact-bar">
          <div class="rent-compact-metrics">
            <span data-testid="rent-state" :class="['rent-status', rentStateMeta.cls]">{{ rentStateMeta.label }}</span>
            <span v-if="rentManaged || rentUnmanaged" class="rc-item">
              <span class="rc-k">{{ t('stateRent.compactAvailable') }}</span>
              <span data-testid="rent-available" class="rc-v primary"><FlashNumber :raw="rentAvailableRaw" :text="rentAvailableRaw ? formatBalance(rentAvailableRaw, FB_ASSET_ID) + ' FB' : '—'" /></span>
            </span>
            <span v-if="rentManaged || rentUnmanaged" class="rc-item">
              <span class="rc-k">{{ t('stateRent.compactTotal') }}</span>
              <span data-testid="rent-total" class="rc-v"><FlashNumber :raw="rentNominalRaw" :text="rentNominalRaw ? formatBalance(rentNominalRaw, FB_ASSET_ID) + ' FB' : '—'" /></span>
            </span>
            <span v-if="rentManaged && rentExemptHolding" class="rc-exempt-hint" :title="rentStatus?.exempt_asset">{{ t('stateRent.qualifyingShortPrefix', { holding: rentExemptHolding }) }}</span>
          </div>
          <button
            v-if="rentManaged"
            type="button"
            class="pop-trigger-btn"
            :class="{ active: activePop === 'rent' }"
            :aria-expanded="activePop === 'rent'"
            data-testid="rent-detail-trigger"
            @mouseenter="openPop('rent', $event, false)"
            @mouseleave="schedulePopClose"
            @focus="openPop('rent', $event, false)"
            @click="openPop('rent', $event, true)"
          >{{ t('stateRent.detailTrigger') }} ▾</button>
        </div>
      </section>

                                                                                                      
      <section v-if="rentNeedsAttention" class="rent-panel">
        <div class="rent-head">
          <div>
            <div class="rent-kicker">STATE RENT</div>
            <h3>{{ t('stateRent.title') }}</h3>
          </div>
          <span data-testid="rent-state" :class="['rent-status', rentStateMeta.cls]">{{ rentStateMeta.label }}</span>
        </div>
        <p v-if="!accountExists" data-testid="account-absent" class="rent-notice">{{ rentNotice }}</p>
        <div v-if="rentManaged" class="rent-grid">
          <div class="rent-metric primary">
            <span class="k">{{ t('stateRent.availableLabel') }}</span>
            <span data-testid="rent-available" class="v"><FlashNumber :raw="rentAvailableRaw" :text="rentAvailableRaw ? formatBalance(rentAvailableRaw, FB_ASSET_ID) + ' FB' : '—'" /></span>
          </div>
          <div class="rent-metric">
            <span class="k">{{ t('stateRent.spendableAtHeightLabel') }}</span>
            <span data-testid="rent-spendable" class="v">{{ formatBalance(rentSpendableRaw, FB_ASSET_ID) }} FB</span>
          </div>
          <div class="rent-metric">
            <span class="k">{{ t('stateRent.pendingLabel') }}</span>
            <span data-testid="rent-pending" class="v">{{ formatBalance(rentPendingRaw, FB_ASSET_ID) }} FB</span>
          </div>
          <div :class="['rent-metric', { danger: rentUnpaidRaw !== '0' }]">
            <span class="k">{{ t('stateRent.unpaidLabel') }}</span>
            <span data-testid="rent-unpaid" class="v"><FlashNumber :raw="rentUnpaidRaw" :text="formatBalance(rentUnpaidRaw, FB_ASSET_ID)" /> FB</span>
          </div>
          <div :class="['rent-metric', { danger: rentRequiredFundingRaw !== '0' }]">
            <span class="k">{{ t('stateRent.requiredLabel') }}</span>
            <span data-testid="rent-required" class="v"><FlashNumber :raw="rentRequiredFundingRaw" :text="formatBalance(rentRequiredFundingRaw, FB_ASSET_ID)" /> FB</span>
          </div>
          <div class="rent-metric">
            <span class="k">{{ t('stateRent.totalLabel') }}</span>
            <span data-testid="rent-total" class="v"><FlashNumber :raw="rentNominalRaw" :text="rentNominalRaw ? formatBalance(rentNominalRaw, FB_ASSET_ID) + ' FB' : '—'" /></span>
          </div>
          <div class="rent-metric">
            <span class="k">{{ t('stateRent.perBlockLabel') }}</span>
            <span class="v">{{ formatBalance(rentPerBlockRaw, FB_ASSET_ID) }} FB</span>
          </div>
          <div class="rent-metric">
            <span class="k">{{ t('stateRent.projectedAtLabel') }}</span>
            <span data-testid="rent-as-of" class="v">#{{ rentStatus?.as_of_height ?? '—' }}</span>
          </div>
        </div>
        <div v-if="rentManaged" class="rent-split">
          <span>{{ t('stateRent.recycleHeightLabel') }} {{ rentExpiryLabel }}</span>
          <span>{{ t('stateRent.exemptionLabel') }} {{ t('stateRent.exemptionShort', { amount: formatBalance(rentExemptMinRaw, FB_ASSET_ID) }) }}</span>
          <span>{{ t('stateRent.balanceBucketsLabel') }} {{ formatBalance(rentBalanceBucketsRaw, FB_ASSET_ID) }} FB</span>
          <span>{{ t('stateRent.indexedClaimsLabel') }} {{ formatBalance(rentIndexedClaimsRaw, FB_ASSET_ID) }} FB</span>
          <span>{{ t('stateRent.activationFeeLabel') }} {{ formatBalance(rentActivationFeeRaw, FB_ASSET_ID) }} FB</span>
          <span v-if="rentWorkLabel">{{ rentWorkLabel }}</span>
        </div>
        <template v-if="rentManaged">
          <p v-if="rentExemptHolding" class="rent-notice" :title="rentStatus?.exempt_asset">{{ t('stateRent.qualifyingPrefix', { holding: rentExemptHolding }) }}</p>
          <p class="rent-notice">{{ t('stateRent.exemptionTooltip') }}</p>
          <p class="rent-notice">{{ t('stateRent.projectionNotice') }}</p>
        </template>
        <p v-if="accountExists" class="rent-notice">{{ rentNotice }}<template v-if="rentManaged"> {{ t('stateRent.recycleAccountLabel') }} <code>{{ rentRecycleAccount }}</code></template></p>
      </section>

                                                                    
      <section class="invite-hero" data-testid="invite-hero">
        <div class="invite-hero-head">
          <div class="invite-hero-title">
            <span class="invite-icon-badge" aria-hidden="true">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
            </span>
            <div>
              <h3>{{ t('referral.inviteLink') }}</h3>
              <p class="invite-hero-sub">{{ locale.startsWith('zh') ? '分享专属链接，好友交易持续享受手续费折扣与返佣' : 'Share your link so friends get fee discounts while you earn rebates' }}</p>
            </div>
          </div>
          <button
            type="button"
            class="invitee-pop-btn mono"
            :class="{ active: activePop === 'invitees' }"
            :aria-expanded="activePop === 'invitees'"
            data-testid="invitees-pop-trigger"
            @mouseenter="openPop('invitees', $event, false)"
            @mouseleave="schedulePopClose"
            @focus="openPop('invitees', $event, false)"
            @click="openPop('invitees', $event, true)"
          >{{ invitees.length }}{{ inviteesHasMore ? '+' : '' }} {{ t('referral.myInvitees') }} ▾</button>
        </div>

        <div class="invite-hero-bar">
          <code class="invite-hero-url mono" :title="inviteLink">{{ inviteLink }}</code>
          <button type="button" class="btn btn-primary invite-copy-btn" data-testid="invite-copy-btn" @click="copyLink">
            <svg v-if="!copied" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
            <svg v-else width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2.5"><polyline points="20 6 9 17 4 12"/></svg>
            {{ copied ? t('referral.copied') : t('referral.copy') }}
          </button>
        </div>

        <div :class="['settings-strip invite-hero-strip', { 'settings-strip-single': showRegistrationOnly }]" data-testid="settings-strip">
          <div v-if="!showRegistrationOnly" class="mini-card compact-sub" data-testid="miner-endpoint-card">
            <div class="mh">
              <span class="mh-title">{{ t('referral.endpointTitle') }}</span>
              <span class="tiny">{{ currentEndpoint ? t('referral.endpointCurrent') : t('referral.endpointEmpty') }}</span>
            </div>
            <code v-if="currentEndpoint" class="ref-addr">{{ currentEndpoint }}</code>
          </div>

          <div class="mini-card compact-sub" data-testid="referrer-card">
            <div class="mh">
              <span class="mh-title">{{ t('referral.myReferrer') }}</span>
              <span v-if="!referrer" class="tiny">{{ t('referral.unbound') }}</span>
              <span v-else class="mini-chip small"><span class="bullet"></span>{{ t('referral.bound') }}</span>
            </div>
            <div v-if="referrer" class="ref-bound">
              <code class="ref-addr">{{ shortAddr(referrer) }}</code>
            </div>
            <div v-else class="inline-form">
              <input v-model="referrerInput" class="input sm" :placeholder="t('referral.local20ReferrerPlaceholder')" />
              <button class="btn btn-ghost sm" @click="bindReferrer" :disabled="bindLoading">{{ bindLoading ? t('referral.binding') : t('referral.bind') }}</button>
            </div>
            <p v-if="bindResult" class="stake-result sm" :class="{ error: bindResult.startsWith(t('referral.error')) }">{{ bindResult }}</p>
          </div>
        </div>
      </section>

                                                                              
      <div class="grid">
                            
        <div class="col">
          <section class="card">
            <div class="card-head">
              <div class="card-title">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 3v18h18"/><path d="M7 14l4-4 4 4 5-5"/></svg>
                {{ t('referral.discountRecords') }}
              </div>
              <div class="tabs">
                <div :class="['tab', { active: detailTab==='fees' }]" @click="detailTab='fees'">{{ t('referral.discountRecords') }} <span class="count">{{ discountRecords.length }}{{ discountHasMore ? '+' : '' }}</span></div>
                <div :class="['tab', { active: detailTab==='rebates' }]" @click="detailTab='rebates'">{{ t('referral.rebateRecords') }} <span class="count">{{ rebateRecords.length }}{{ rebateHasMore ? '+' : '' }}</span></div>
              </div>
            </div>

                             
            <div v-show="detailTab==='fees'">
              <div v-if="discountHistoryError" class="history-error">{{ discountHistoryError }}</div>
              <div v-else-if="discountLoading" class="ref-loading">{{ t('referral.loading') }}</div>
              <template v-else>
                <div v-if="discountRecords.length === 0" class="ref-empty-list">{{ t('referral.noDiscountRecords') }}</div>
                <template v-else>
                  <div class="ref-table-wrap">
                    <table class="ref-table">
                      <thead><tr>
                        <th>{{ t('referral.pair') }}</th>
                        <th>{{ t('referral.notional') }}</th>
                        <th>{{ t('referral.fullFee') }}</th>
                        <th>{{ t('referral.actualFee') }}</th>
                        <th>{{ t('referral.blockHeight') }}</th>
                      </tr></thead>
                      <tbody>
                        <tr v-for="r in discountRecords" :key="r.tx_id">
                          <td :data-label="t('referral.pair')"><span class="pair" :title="r.pair">{{ assetPairDisplayLabelForKey(r.pair) }}</span></td>
                          <td :data-label="t('referral.notional')">{{ formatPairQuoteAmount(r, 'notional') }}</td>
                          <td :data-label="t('referral.fullFee')">{{ formatPairQuoteAmount(r, 'full_fee') }}</td>
                          <td class="green" :data-label="t('referral.actualFee')">{{ formatPairQuoteAmount(r, 'actual_fee') }}</td>
                          <td :data-label="t('referral.blockHeight')">{{ r.height }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                  <div class="cursor-pager">
                    <button class="pager-btn" :disabled="discountLoading || discountPage <= 1" @click="loadDiscountPage(discountPage - 1)">‹</button>
                    <span>{{ discountPage }}</span>
                    <button class="pager-btn" :disabled="discountLoading || !discountHasMore" @click="loadDiscountPage(discountPage + 1)">›</button>
                  </div>
                </template>
              </template>
            </div>

                                
            <div v-show="detailTab==='rebates'">
              <div class="rebate-summary">
                <div class="rebate-stat">
                  <div class="k">{{ t('referral.pageRebate') }}</div>
                  <div class="v">{{ totalRebateDisplay }}</div>
                </div>
                <div class="rebate-stat">
                  <div class="k">{{ t('referral.pageDiscount') }}</div>
                  <div class="v green">{{ totalDiscountDisplay }}</div>
                </div>
                <div class="rebate-copy">{{ t('referral.rebateDesc') }}</div>
              </div>

              <div v-if="rebateHistoryError" class="history-error">{{ rebateHistoryError }}</div>
              <div v-else-if="rebateHistoryLoading" class="ref-loading" style="margin-top:16px;">{{ t('referral.loading') }}</div>
              <template v-else>
                <div v-if="rebateRecords.length === 0" class="ref-empty-list" style="margin-top:16px;">{{ t('referral.noRebateRecords') }}</div>
                <template v-else>
                  <div class="ref-table-wrap" style="margin-top:16px;">
                    <table class="ref-table">
                      <thead><tr>
                        <th>{{ t('referral.trader') }}</th>
                        <th>{{ t('referral.pair') }}</th>
                        <th>{{ t('referral.notional') }}</th>
                        <th>{{ t('referral.rebateAmount') }}</th>
                        <th>{{ t('referral.blockHeight') }}</th>
                      </tr></thead>
                      <tbody>
                        <tr v-for="r in rebateRecords" :key="`${r.tx_id}:${r.trader || ''}`">
                          <td :data-label="t('referral.trader')"><code>{{ shortAddr(r.trader) }}</code></td>
                          <td :data-label="t('referral.pair')"><span class="pair" :title="r.pair">{{ assetPairDisplayLabelForKey(r.pair) }}</span></td>
                          <td :data-label="t('referral.notional')">{{ formatPairQuoteAmount(r, 'notional') }}</td>
                          <td class="accent" :data-label="t('referral.rebateAmount')">{{ formatPairQuoteAmount(r, 'referrer_rebate') }}</td>
                          <td :data-label="t('referral.blockHeight')">{{ r.height }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                  <div class="cursor-pager">
                    <button class="pager-btn" :disabled="rebateHistoryLoading || rebatePage <= 1" @click="loadRebatePage(rebatePage - 1)">‹</button>
                    <span>{{ rebatePage }}</span>
                    <button class="pager-btn" :disabled="rebateHistoryLoading || !rebateHasMore" @click="loadRebatePage(rebatePage + 1)">›</button>
                  </div>
                </template>
              </template>
            </div>
          </section>
        </div>

                                              
        <div class="col">
          <section class="card stake-card">
            <div class="card-head compact-head">
              <div class="card-title green">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2L2 7l10 5 10-5-10-5z"/><path d="M2 12l10 5 10-5"/></svg>
                {{ t('referral.stakeTitle') }}
              </div>
              <span v-if="minerStateLabel" :class="['stake-pill', minerStateClass]">{{ minerStateLabel }}</span>
            </div>

            <p class="stake-note">{{ t('referral.local20NodeManaged') }}</p>
            <p v-if="showRegistrationOnly" class="stake-note muted-line" data-testid="stake-registration-warning">
              {{ t('referral.stakeNeedsRegistration') }}
              <a class="stake-registration-link" data-testid="stake-registration-guide" href="/docs_center/node-mining-deploy-join">{{ t('referral.stakeOpenQuickDeployment') }}</a>
            </p>

            <template v-else>
              <div class="stake-big">
                <div>
                  <div class="k">{{ t('referral.stakeCurrent') }}</div>
                  <div class="stake-num-row">
                    <span class="n"><FlashNumber :raw="minerLockedBalance" :text="formatBalance(minerLockedBalance, FB_ASSET_ID)" /></span>
                    <span class="u">FB</span>
                  </div>
                </div>
                <div v-if="minerExitHeight" class="stake-exit">
                  <div class="k">{{ t('referral.stakeExitHeight') }}</div>
                  <div class="mono exit">#{{ minerExitHeight }}</div>
                </div>
              </div>

              <div class="stake-split">
                <div class="split-cell"><div class="k">Mining</div><div class="v mining"><FlashNumber :raw="fbMining" :text="formatBalance(fbMining, FB_ASSET_ID)" /></div></div>
                <div class="split-cell"><div class="k">Witness</div><div class="v witness"><FlashNumber :raw="fbWitness" :text="formatBalance(fbWitness, FB_ASSET_ID)" /></div></div>
                <div class="split-cell"><div class="k">Order</div><div class="v order"><FlashNumber :raw="fbOrder" :text="formatBalance(fbOrder, FB_ASSET_ID)" /></div></div>
              </div>

              <div v-if="hasBoundRewardAddress" class="stake-bind" data-testid="stake-bound-reward-address">
                <div class="bind-row">
                  <span class="lbl">{{ t('referral.rewardAddr') }}</span>
                  <code class="val mono">{{ shortAddr(account?.reward_address?.trim()) }}</code>
                </div>
              </div>
            </template>
          </section>
        </div>
      </div>
    </template>

                                                                    
    <Teleport to="body">
      <div
        v-if="activePop"
        ref="popEl"
        class="ref-popover"
        role="dialog"
        :data-testid="activePop === 'rent' ? 'rent-detail-popover' : 'invitees-popover'"
        :style="{ left: `${popPos.left}px`, top: `${popPos.top}px` }"
        @mouseenter="clearPopTimer"
        @mouseleave="schedulePopClose"
      >
        <div class="rp-head">
          <strong>{{ activePop === 'rent' ? t('stateRent.detailTitle') : `${t('referral.myInvitees')} (${invitees.length}${inviteesHasMore ? '+' : ''})` }}</strong>
          <button type="button" class="rp-close" aria-label="Close" @click="closePop">×</button>
        </div>

        <template v-if="activePop === 'rent' && rentManaged">
          <div class="rent-grid rp-grid">
            <div class="rent-metric"><span class="k">{{ t('stateRent.spendableLabel') }}</span><span data-testid="rent-spendable" class="v">{{ formatBalance(rentSpendableRaw, FB_ASSET_ID) }} FB</span></div>
            <div class="rent-metric"><span class="k">{{ t('stateRent.pendingLabel') }}</span><span data-testid="rent-pending" class="v">{{ formatBalance(rentPendingRaw, FB_ASSET_ID) }} FB</span></div>
            <div :class="['rent-metric', { danger: rentUnpaidRaw !== '0' }]"><span class="k">{{ t('stateRent.unpaidLabel') }}</span><span data-testid="rent-unpaid" class="v">{{ formatBalance(rentUnpaidRaw, FB_ASSET_ID) }} FB</span></div>
            <div :class="['rent-metric', { danger: rentRequiredFundingRaw !== '0' }]"><span class="k">{{ t('stateRent.requiredLabel') }}</span><span data-testid="rent-required" class="v">{{ formatBalance(rentRequiredFundingRaw, FB_ASSET_ID) }} FB</span></div>
            <div class="rent-metric"><span class="k">{{ t('stateRent.perBlockLabel') }}</span><span class="v">{{ formatBalance(rentPerBlockRaw, FB_ASSET_ID) }} FB</span></div>
            <div class="rent-metric"><span class="k">{{ t('stateRent.projectedAtLabel') }}</span><span data-testid="rent-as-of" class="v">#{{ rentStatus?.as_of_height ?? '—' }}</span></div>
          </div>
          <div class="rent-split rp-split">
            <span>{{ t('stateRent.recycleHeightLabel') }} {{ rentExpiryLabel }}</span>
            <span>{{ t('stateRent.exemptionLabel') }} {{ t('stateRent.exemptionShort', { amount: formatBalance(rentExemptMinRaw, FB_ASSET_ID) }) }}</span>
            <span>{{ t('stateRent.balanceBucketsLabel') }} {{ formatBalance(rentBalanceBucketsRaw, FB_ASSET_ID) }} FB</span>
            <span>{{ t('stateRent.indexedClaimsLabel') }} {{ formatBalance(rentIndexedClaimsRaw, FB_ASSET_ID) }} FB</span>
            <span>{{ t('stateRent.activationFeeLabel') }} {{ formatBalance(rentActivationFeeRaw, FB_ASSET_ID) }} FB</span>
            <span v-if="rentWorkLabel">{{ rentWorkLabel }}</span>
          </div>
          <p v-if="rentExemptHolding" class="rp-note" :title="rentStatus?.exempt_asset">{{ t('stateRent.qualifyingPrefix', { holding: rentExemptHolding }) }}</p>
          <p class="rp-note">{{ t('stateRent.exemptionTooltip') }}</p>
          <p class="rp-note">{{ t('stateRent.projectionNotice') }}</p>
          <p class="rp-note">{{ rentNotice }} {{ t('stateRent.recycleAccountLabel') }} <code>{{ rentRecycleAccount }}</code></p>
        </template>

        <template v-else-if="activePop === 'invitees'">
          <div v-if="loading" class="ref-loading sm">{{ t('referral.loading') }}</div>
          <div v-else-if="invitees.length === 0" class="ref-empty-list sm">{{ t('referral.noInvitees') }}</div>
          <div v-else class="invitee-list">
            <div v-for="addr in invitees" :key="addr" class="invitee-item">
              <div class="dot"></div>
              <code>{{ shortAddr(addr) }}</code>
            </div>
          </div>
          <div v-if="inviteesHasMore" class="more-notice">{{ t('referral.moreInvitees') }}</div>
        </template>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.profile-panel { font-family: var(--font-main); width: 100%; color: #e2e8f0; }
.mono { font-family: var(--font-mono); font-variant-numeric: tabular-nums; }

                                         
.identity {
  display: grid; grid-template-columns: 1fr auto; gap: 20px; align-items: center;
  padding: 14px 18px; margin-bottom: 16px;
  background: linear-gradient(180deg, rgba(99,102,241,0.06), rgba(99,102,241,0.02));
  border: 1px solid rgba(99,102,241,0.16); border-radius: 14px;
  position: relative; overflow: hidden;
}
.identity::before {
  content: ''; position: absolute; inset: 0;
  background: radial-gradient(600px 200px at 90% 0%, rgba(99,102,241,0.12), transparent 60%);
  pointer-events: none;
}
.identity-main { display: flex; align-items: center; gap: 14px; min-width: 0; }
.avatar {
  width: 44px; height: 44px; border-radius: 14px; flex-shrink: 0;
  background:
    radial-gradient(circle at 30% 30%, #818cf8, transparent 60%),
    radial-gradient(circle at 70% 70%, #22d3ee, transparent 55%),
    #111827;
  border: 1px solid rgba(255,255,255,0.1);
}
.id-meta { min-width: 0; }
.id-label { font-size: 12px; font-weight: 700; color: #94a3b8; text-transform: uppercase; letter-spacing: 0.03em; margin-bottom: 3px; }
.id-addr {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
  font-family: 'JetBrains Mono', monospace; font-size: 13px; font-weight: 600;
  color: #c7d2fe;
}
.copy-btn {
  background: rgba(255,255,255,0.05); border: 1px solid rgba(255,255,255,0.08);
  color: #94a3b8; width: 24px; height: 24px; border-radius: 6px;
  display: inline-flex; align-items: center; justify-content: center; cursor: pointer;
}
.copy-btn:hover { color: #e2e8f0; background: rgba(255,255,255,0.08); }
.mini-chip {
  display: inline-flex; align-items: center; gap: 6px;
  padding: 3px 8px; border-radius: 6px; font-size: 11px; font-weight: 700;
  background: rgba(16,185,129,0.1); color: #34d399;
  border: 1px solid rgba(16,185,129,0.25);
}
.mini-chip.small { font-size: 10px; padding: 2px 7px; }
.mini-chip .bullet { width: 5px; height: 5px; border-radius: 50%; background: currentColor; }

.id-stats { display: flex; gap: 16px 22px; align-items: center; flex-wrap: wrap; }
.id-stat { display: flex; flex-direction: column; gap: 2px; min-width: 86px; }
.id-stat .k { font-size: 12px; font-weight: 700; color: #94a3b8; text-transform: uppercase; letter-spacing: 0.03em; }
.id-stat .v { font-family: 'JetBrains Mono', monospace; font-size: 14px; font-weight: 700; color: #f1f5f9; }
.id-stat .v.good { color: #34d399; }
.id-stat .v.amber { color: #fbbf24; }

                                                      
.id-stat .v.text-emerald-400 { color: #34d399; }
.id-stat .v.text-amber-500 { color: #f59e0b; }
.id-stat .v.text-red-400 { color: #f87171; }
.id-stat .v.text-gray-500 { color: #64748b; }

                              
.rent-panel {
  margin-bottom: 16px; padding: 16px;
  background: linear-gradient(180deg, rgba(245,158,11,0.08), rgba(13,17,23,0.72));
  border: 1px solid rgba(245,158,11,0.22); border-radius: 14px;
}
.rent-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; margin-bottom: 14px; }
.rent-kicker { font-size: 10px; color: #f59e0b; font-weight: 800; letter-spacing: 0.14em; }
.rent-head h3 { margin: 2px 0 0; font-size: 16px; color: #f8fafc; }
.rent-status {
  flex-shrink: 0; padding: 4px 10px; border-radius: 999px; font-size: 11px; font-weight: 800;
  border: 1px solid rgba(255,255,255,0.08);
}
.rent-status.good { color: #34d399; background: rgba(16,185,129,0.1); border-color: rgba(16,185,129,0.25); }
.rent-status.warn { color: #fbbf24; background: rgba(245,158,11,0.12); border-color: rgba(245,158,11,0.28); }
.rent-status.bad { color: #f87171; background: rgba(239,68,68,0.12); border-color: rgba(239,68,68,0.28); }
.rent-status.muted { color: #94a3b8; background: rgba(148,163,184,0.08); border-color: rgba(148,163,184,0.16); }
.rent-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
.rent-grid-compact { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.rent-metric { background: rgba(0,0,0,0.24); border: 1px solid rgba(255,255,255,0.05); border-radius: 10px; padding: 10px; min-width: 0; }
.rent-metric.primary { border-color: rgba(251,191,36,0.18); background: rgba(251,191,36,0.06); }
.rent-metric.danger { border-color: rgba(239,68,68,0.28); background: rgba(239,68,68,0.08); }
.rent-metric .k { display: block; color: #94a3b8; font-size: 10px; font-weight: 800; letter-spacing: 0.06em; margin-bottom: 4px; }
.rent-metric .v { display: block; color: #f8fafc; font-family: 'JetBrains Mono', monospace; font-size: 12px; font-weight: 800; word-break: break-word; }
.rent-metric.primary .v { color: #fbbf24; font-size: 15px; }
.rent-metric.danger .v { color: #f87171; }
.rent-split { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
.rent-split span { color: #cbd5e1; font-size: 11px; font-weight: 700; background: rgba(15,23,42,0.65); border: 1px solid rgba(255,255,255,0.06); border-radius: 8px; padding: 5px 8px; }
.rent-notice { margin: 10px 0 0; color: #f8fafc; font-size: 12px; line-height: 1.5; }
.rent-notice code { color: #fbbf24; font-family: 'JetBrains Mono', monospace; word-break: break-all; }

.rent-compact-bar {
  grid-column: 1 / -1;
  display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px;
  padding-top: 10px; border-top: 1px solid rgba(148,163,184,0.12);
}
.rent-compact-metrics { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 16px; min-width: 0; }
.rc-item { display: inline-flex; align-items: baseline; gap: 6px; font-size: 12px; }
.rc-k { color: #94a3b8; font-weight: 600; font-size: 11px; }
.rc-v { font-family: 'JetBrains Mono', monospace; font-weight: 700; color: #e2e8f0; }
.rc-v.primary { color: #fbbf24; }
.rc-exempt-hint { color: #6ee7b7; font-size: 11px; font-weight: 600; }
.pop-trigger-btn {
  padding: 4px 10px; border-radius: 7px; border: 1px solid rgba(148,163,184,0.22);
  background: rgba(15,23,42,0.55); color: #cbd5e1; font-size: 11px; font-weight: 700; cursor: pointer;
}
.pop-trigger-btn:hover, .pop-trigger-btn.active { border-color: #818cf8; color: #eef2ff; background: rgba(99,102,241,0.18); }

                                           
.invite-hero {
  margin-bottom: 16px; padding: 18px 20px; border-radius: 16px;
  background: linear-gradient(135deg, rgba(99,102,241,0.16), rgba(16,185,129,0.08) 60%, rgba(13,17,23,0.9));
  border: 1px solid rgba(129,140,248,0.42);
  box-shadow: 0 10px 30px rgba(2,6,23,0.42), inset 0 1px 0 rgba(255,255,255,0.06);
  display: grid; gap: 12px;
}
.invite-hero-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; }
.invite-hero-title { display: flex; align-items: center; gap: 10px; min-width: 0; }
.invite-icon-badge {
  width: 34px; height: 34px; border-radius: 10px; flex-shrink: 0;
  display: inline-flex; align-items: center; justify-content: center;
  background: linear-gradient(135deg, rgba(99,102,241,0.38), rgba(16,185,129,0.28));
  color: #eef2ff; border: 1px solid rgba(165,180,252,0.35);
}
.invite-hero-title h3 { margin: 0; font-size: 16px; color: #f8fafc; font-weight: 800; }
.invite-hero-sub { margin: 2px 0 0; font-size: 12px; color: #cbd5e1; }
.invitee-pop-btn {
  padding: 5px 11px; border-radius: 999px; border: 1px solid rgba(16,185,129,0.3);
  background: rgba(16,185,129,0.1); color: #6ee7b7; font-size: 12px; font-weight: 700; cursor: pointer;
}
.invitee-pop-btn:hover, .invitee-pop-btn.active { background: rgba(16,185,129,0.2); border-color: #34d399; color: #ecfdf5; }
.invite-hero-bar { display: flex; gap: 10px; align-items: stretch; }
.invite-hero-url {
  flex: 1; min-width: 0; display: flex; align-items: center;
  padding: 11px 14px; border-radius: 10px;
  background: rgba(2,6,23,0.62); border: 1px solid rgba(129,140,248,0.28);
  color: #eef2ff; font-size: 13px; font-weight: 600;
  white-space: nowrap; overflow-x: auto; scrollbar-width: thin;
}
.invite-copy-btn { padding: 10px 20px; font-size: 13px; border-radius: 10px; box-shadow: 0 4px 14px rgba(99,102,241,0.35); }
.invite-hero-strip { margin-top: 2px; }
.compact-sub { background: rgba(2,6,23,0.38); border-color: rgba(255,255,255,0.08); padding: 10px 12px; }
.compact-head { margin-bottom: 8px; }
.stake-note { margin: 0; font-size: 12px; color: #94a3b8; line-height: 1.5; }
.stake-note.muted-line { margin-top: 6px; color: #cbd5e1; }

.grid { display: grid; grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr); gap: 16px; align-items: start; }
.col { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
@media (max-width: 1280px) {
  .identity { grid-template-columns: 1fr; align-items: start; }
  .id-stats { justify-content: flex-start; }
}
@media (max-width: 960px) { .grid { grid-template-columns: 1fr; } .identity { grid-template-columns: 1fr; } }

                              
.card {
  background: rgba(13,17,23,0.7);
  border: 1px solid rgba(255,255,255,0.06);
  border-radius: 14px; padding: 16px;
  position: relative; min-width: 0;
}
.card-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 14px; }
.card-title { display: flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 700; color: #f1f5f9; }
.card-title svg { width: 14px; height: 14px; color: #818cf8; }
.card-title.green svg { color: #34d399; }
.card-title.green { color: #34d399; }
.tiny { font-size: 10px; font-weight: 700; color: #64748b; text-transform: uppercase; letter-spacing: 0.05em; }

                              
.tabs { display: flex; gap: 2px; background: rgba(0,0,0,0.3); padding: 3px; border-radius: 8px; }
.tab { padding: 5px 10px; font-size: 11px; font-weight: 700; color: #64748b;
  border-radius: 6px; cursor: pointer; transition: all .15s;
  display: flex; align-items: center; gap: 5px; white-space: nowrap; }
.tab.active { background: rgba(99,102,241,0.18); color: #a5b4fc; }
.tab .count { font-family: 'JetBrains Mono', monospace; font-size: 10px; opacity: 0.7; }

                                                             
.rebate-summary {
  display: grid; grid-template-columns: auto auto 1fr; gap: 16px; align-items: center;
  padding: 12px 16px; border-radius: 10px;
  background: linear-gradient(180deg, rgba(251,191,36,0.06), rgba(0,0,0,0.2));
  border: 1px solid rgba(251,191,36,0.15);
}
.rebate-stat { min-width: 120px; }
.rebate-stat .k { font-size: 10px; color: #64748b; font-weight: 700; letter-spacing: 0.08em; text-transform: uppercase; }
.rebate-stat .v { font-family: 'JetBrains Mono', monospace; font-size: 18px; font-weight: 700; color: #fbbf24; margin-top: 3px; }
.rebate-stat .v.green { color: #34d399; }
.rebate-copy { font-size: 12px; color: #94a3b8; line-height: 1.5; border-left: 1px solid rgba(255,255,255,0.08); padding-left: 14px; }
@media (max-width: 900px) {
  .rebate-summary { grid-template-columns: 1fr 1fr; }
  .rebate-copy { grid-column: 1 / -1; border-left: none; padding-left: 0; border-top: 1px solid rgba(255,255,255,0.08); padding-top: 10px; }
}

                               
.ref-table-wrap { overflow-x: auto; border-radius: 8px; border: 1px solid rgba(255,255,255,0.04); }
.ref-table { width: 100%; border-collapse: collapse; font-size: 12px; }
.ref-table th {
  background: rgba(0,0,0,0.25); color: #64748b;
  font-size: 10px; font-weight: 700; letter-spacing: 0.08em; text-transform: uppercase;
  padding: 8px 12px; text-align: left; white-space: nowrap;
}
.ref-table td {
  padding: 9px 12px; border-bottom: 1px solid rgba(255,255,255,0.04);
  color: #94a3b8; font-family: 'JetBrains Mono', monospace; white-space: nowrap;
}
.ref-table tbody tr:last-child td { border-bottom: none; }
.ref-table tbody tr:hover td { background: rgba(99,102,241,0.05); }
.ref-table td.accent { color: #818cf8; font-weight: 700; }
.ref-table td.green  { color: #34d399; font-weight: 700; }
.ref-table .pair {
  font-family: 'Outfit', sans-serif; font-weight: 700; color: #e2e8f0;
  display: inline-flex; align-items: center; gap: 6px;
}
.ref-table .pair::before {
  content: ''; width: 6px; height: 6px; border-radius: 50%;
  background: linear-gradient(135deg, #22d3ee, #10b981);
}

                                    
.stake-card { background: linear-gradient(180deg, rgba(16,185,129,0.05), rgba(13,17,23,0.7) 40%); border-color: rgba(16,185,129,0.18); }
.stake-pill { font-size: 0.6rem; font-weight: 800; padding: 2px 8px; border-radius: 99px; text-transform: uppercase; letter-spacing: 0.04em; }
.stake-pill.state-green { background: rgba(16,185,129,0.12); color: #34d399; border: 1px solid rgba(16,185,129,0.25); }
.stake-pill.state-amber { background: rgba(245,158,11,0.1); color: #fbbf24; border: 1px solid rgba(245,158,11,0.25); }
.stake-pill.state-red { background: rgba(239,68,68,0.1); color: #f87171; border: 1px solid rgba(239,68,68,0.25); }

.stake-big {
  display: flex; align-items: flex-end; justify-content: space-between; gap: 12px;
  padding: 8px 0 14px;
  border-bottom: 1px dashed rgba(255,255,255,0.06);
}
.stake-big .k { font-size: 10px; color: #64748b; font-weight: 700; letter-spacing: 0.08em; text-transform: uppercase; }
.stake-num-row { display: flex; align-items: baseline; gap: 6px; margin-top: 4px; }
.stake-big .n { font-family: 'JetBrains Mono', monospace; font-size: 22px; font-weight: 700; color: #fbbf24; letter-spacing: -0.01em; }
.stake-big .u { color: #64748b; font-size: 12px; font-weight: 600; }
.stake-exit { text-align: right; }
.stake-exit .exit { color: #f87171; font-weight: 700; font-size: 14px; margin-top: 4px; }

.stake-split { display: grid; grid-template-columns: repeat(3, 1fr); gap: 6px; margin: 12px 0 10px; }
.split-cell { background: rgba(0,0,0,0.3); border-radius: 8px; padding: 8px 10px; }
.split-cell .k { font-size: 9px; color: #64748b; font-weight: 700; letter-spacing: 0.05em; text-transform: uppercase; }
.split-cell .v { font-family: 'JetBrains Mono', monospace; font-size: 13px; font-weight: 700; color: #e2e8f0; margin-top: 2px; }
.split-cell .v.mining { color: #34d399; }
.split-cell .v.witness { color: #818cf8; }
.split-cell .v.order { color: #fbbf24; }

.stake-bind { background: rgba(0,0,0,0.18); border-radius: 8px; padding: 8px 10px; display: flex; flex-direction: column; gap: 4px; margin-bottom: 10px; font-size: 11px; }
.bind-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
.bind-row .lbl { color: #64748b; font-weight: 600; }
.bind-row .val { color: #cbd5e1; font-size: 11px; }


.input {
  flex: 1; min-width: 0;
  background: rgba(0,0,0,0.35); border: 1px solid rgba(255,255,255,0.08);
  color: #e2e8f0; border-radius: 8px; padding: 9px 12px;
  font-family: 'JetBrains Mono', monospace; font-size: 12px; outline: none;
  transition: border-color .15s;
}
.input:focus { border-color: rgba(99,102,241,0.5); }
.input:disabled { opacity: 0.5; cursor: not-allowed; }
.input::placeholder { color: #475569; }
.input.sm { padding: 7px 10px; font-size: 11px; }

.btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 6px;
  padding: 9px 14px; border-radius: 8px; font-weight: 700; font-size: 12px;
  cursor: pointer; border: 1px solid transparent; transition: all .18s;
  font-family: inherit; white-space: nowrap;
}
.btn-primary { background: #6366f1; color: #fff; }
.btn-primary:hover:not(:disabled) { background: #4f46e5; transform: translateY(-1px); }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-ghost { background: rgba(255,255,255,0.04); border-color: rgba(255,255,255,0.08); color: #cbd5e1; }
.btn-ghost:hover { background: rgba(255,255,255,0.08); }
.btn.sm { padding: 7px 12px; font-size: 11px; }

.stake-warning { font-size: 11px; color: #fbbf24; margin: 8px 0 0; line-height: 1.45; background: rgba(245,158,11,0.06); border-left: 2px solid rgba(245,158,11,0.4); padding: 7px 10px; border-radius: 4px; }
.stake-warning.info { color: #a5b4fc; background: rgba(99,102,241,0.06); border-left-color: rgba(99,102,241,0.4); }
.stake-registration-link { color: #c7d2fe; font-weight: 700; text-decoration: underline; text-underline-offset: 2px; }
.stake-registration-link:hover { color: #e0e7ff; }
.stake-registration-link:focus-visible { outline: 2px solid #818cf8; outline-offset: 2px; border-radius: 2px; }
.stake-result { margin-top: 10px; font-size: 11px; color: #34d399; padding: 7px 10px; background: rgba(16,185,129,0.08); border-radius: 6px; word-break: break-all; }
.stake-result.sm { margin-top: 6px; padding: 6px 9px; font-size: 10px; }
.stake-result.error { color: #f87171; background: rgba(239,68,68,0.08); }

                                        
.settings-strip { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.settings-strip-single { grid-template-columns: 1fr; }
.mini-card { background: rgba(13,17,23,0.7); border: 1px solid rgba(255,255,255,0.06); border-radius: 12px; padding: 12px; min-width: 0; }
.mh { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; gap: 8px; }
.mh-title { font-size: 12px; font-weight: 700; color: #cbd5e1; }
.inline-form { display: flex; gap: 6px; align-items: stretch; }

.ref-bound { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 6px 0; }
.ref-addr { font-family: 'JetBrains Mono', monospace; font-size: 11px; color: #34d399; background: rgba(16,185,129,0.08); padding: 5px 9px; border-radius: 6px; word-break: break-all; }

                                
.invite-text { flex: 1; min-width: 0; font-family: 'JetBrains Mono', monospace; font-size: 11px;
  color: #94a3b8; background: rgba(15,23,42,0.6); padding: 8px 10px; border-radius: 8px;
  border: 1px solid rgba(148,163,184,0.1); word-break: break-all; }
.invitee-list { display: flex; flex-direction: column; gap: 4px; margin-top: 10px; }
.invitee-item { display: flex; align-items: center; gap: 8px; padding: 6px 10px; background: rgba(15,23,42,0.4); border-radius: 6px; }
.invitee-item .dot { width: 5px; height: 5px; background: #10b981; border-radius: 50%; }
.invitee-item code { font-family: 'JetBrains Mono', monospace; font-size: 11px; color: #cbd5e1; }

.cursor-pager { display: flex; align-items: center; justify-content: center; gap: 10px; margin-top: 12px; color: #94a3b8; font-family: 'JetBrains Mono', monospace; font-size: 12px; }
.pager-btn { width: 30px; height: 28px; border-radius: 7px; border: 1px solid rgba(255,255,255,0.08); background: rgba(255,255,255,0.04); color: #cbd5e1; cursor: pointer; }
.pager-btn:hover:not(:disabled) { background: rgba(99,102,241,0.14); color: #fff; }
.pager-btn:disabled { opacity: 0.35; cursor: not-allowed; }
.load-error-banner, .history-error, .more-notice { margin-bottom: 12px; padding: 9px 11px; border-radius: 8px; font-size: 11px; line-height: 1.45; }
.load-error-banner, .history-error { color: #fca5a5; background: rgba(239,68,68,0.08); border: 1px solid rgba(239,68,68,0.18); }
.more-notice { margin-top: 12px; color: #fbbf24; background: rgba(245,158,11,0.07); border: 1px solid rgba(245,158,11,0.16); }

                                         
.ref-empty { display: flex; flex-direction: column; align-items: center; gap: 16px; padding: 60px 20px; color: #475569; }
.ref-empty-icon { opacity: 0.3; }
.ref-empty-list { color: #475569; font-size: 12px; text-align: center; padding: 20px; }
.ref-empty-list.sm { padding: 10px; font-size: 11px; }
.ref-loading { color: #64748b; font-size: 12px; text-align: center; padding: 16px; }
.ref-loading.sm { padding: 8px; font-size: 11px; }
.empty-state-mini { text-align: center; padding: 16px 0; color: #334155; font-size: 12px; }

@media (max-width: 768px) {
  .rent-panel { margin-bottom: 10px; padding: 10px; border-radius: 10px; }
  .rent-head { gap: 8px; margin-bottom: 8px; }
  .rent-kicker { display: none; }
  .rent-head h3 { font-size: 14px; }
  .rent-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    background: rgba(255, 255, 255, 0.07);
    border: 1px solid rgba(255, 255, 255, 0.07);
    border-radius: 9px;
    overflow: hidden;
  }
  .rent-metric { border: 0; border-radius: 0; padding: 6px 8px; background: rgba(13, 17, 23, 0.72); }
  .rent-metric.primary { background: rgba(251, 191, 36, 0.08); }
  .rent-metric.danger { background: rgba(239, 68, 68, 0.1); }
  .rent-grid > :last-child:nth-child(odd) { grid-column: 1 / -1; }
  .rent-metric .k { font-size: 9px; margin-bottom: 2px; }
  .rent-metric .v { font-size: 11px; }
  .rent-metric.primary .v { font-size: 13px; }
  .rent-split { gap: 5px; margin-top: 7px; }
  .rent-split span { font-size: 10px; padding: 3px 6px; }
  .rent-notice { margin-top: 7px; font-size: 11px; line-height: 1.4; }
  .identity { padding: 10px; border-radius: 10px; gap: 8px; margin-bottom: 10px; }
  .identity-main { gap: 9px; }
  .avatar { width: 28px; height: 28px; border-radius: 8px; }
  .id-label { font-size: 10px; margin-bottom: 1px; }
  .id-addr { font-size: 12px; gap: 6px; }
  .id-addr > span { min-width: 0; overflow-wrap: anywhere; word-break: break-all; }
  .id-stats { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 10px; }
  .id-stat { min-width: 0; gap: 1px; }
  .id-stat .k { font-size: 10px; }
  .id-stat .v { font-size: 12px; }
  .grid, .col { gap: 8px; }
  .card { padding: 10px; border-radius: 10px; }
  .card-head { flex-wrap: wrap; gap: 6px; margin-bottom: 8px; }
  .tabs { width: 100%; }
  .tab { flex: 1; justify-content: center; min-height: 30px; padding: 4px 8px; }
  .rebate-summary { gap: 8px; padding: 8px 10px; }
  .rebate-stat { min-width: 0; }
  .rebate-stat .v { font-size: 15px; overflow-wrap: anywhere; }
  .rebate-copy { font-size: 11px; padding-top: 6px; }
  .stake-big { padding: 4px 0 8px; gap: 8px; }
  .stake-big .n { font-size: 18px; }
  .stake-split { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 5px; margin: 8px 0; }
  .split-cell { min-width: 0; padding: 6px 7px; }
  .split-cell .v { font-size: 11px; overflow-wrap: anywhere; }
  .stake-bind { padding: 6px 8px; margin-bottom: 8px; }
  .settings-strip { grid-template-columns: 1fr; gap: 8px; }
  .mini-card { padding: 9px 10px; border-radius: 10px; }
  .input, .input.sm { font-size: 16px; min-height: 36px; padding: 6px 10px; }
  .btn, .btn.sm { min-height: 36px; padding: 6px 10px; }
  .pager-btn { min-width: 32px; min-height: 32px; }
  .ref-table-wrap { overflow-x: visible; border: 0; border-radius: 0; }
  .ref-table, .ref-table tbody { display: block; width: 100%; }
  .ref-table thead {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }
  .ref-table tbody { display: flex; flex-direction: column; gap: 6px; }
  .ref-table tr {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 5px 8px;
    padding: 8px 10px;
    border-radius: 9px;
    background: rgba(15, 23, 42, 0.56);
    border: 1px solid rgba(148, 163, 184, 0.14);
  }
  .ref-table td {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 0;
    border: 0;
    white-space: normal;
    min-width: 0;
    overflow-wrap: anywhere;
    font-size: 11px;
  }
  .ref-table td[data-label]::before {
    content: attr(data-label);
    color: #64748b;
    font-family: 'Outfit', sans-serif;
    font-size: 9px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .ref-table td:first-child {
    grid-column: 1 / -1;
    padding-bottom: 4px;
    border-bottom: 1px solid rgba(148, 163, 184, 0.1);
  }
  .ref-empty { padding: 30px 12px; gap: 10px; }
  .invite-hero { padding: 12px; border-radius: 12px; }
  .invite-hero-bar { flex-direction: column; }
  .invite-hero-url { font-size: 12px; padding: 9px 10px; }
  .invite-copy-btn { width: 100%; }
}
</style>

<style>
.ref-popover {
  position: fixed; z-index: 1200;
  width: min(560px, calc(100vw - 16px)); max-height: min(72vh, 520px); overflow-y: auto;
  color-scheme: dark; scrollbar-width: thin; scrollbar-color: #334762 #0b1221;
  box-sizing: border-box; padding: 12px 14px; border-radius: 12px;
  border: 1px solid rgba(129,140,248,0.4); background: #0b1221; color: #e2e8f0;
  box-shadow: 0 18px 48px rgba(2,6,23,0.78); display: grid; gap: 10px; font-size: 12px;
}
.ref-popover .rp-head { display: flex; justify-content: space-between; align-items: center; padding-bottom: 8px; border-bottom: 1px solid #1e293b; color: #f8fafc; }
.ref-popover .rp-close { width: 24px; height: 24px; border-radius: 6px; border: 1px solid #334762; background: #152238; color: #cbd5e1; cursor: pointer; font-size: 15px; line-height: 1; }
.ref-popover .rp-close:hover { background: #1e3a5f; color: #fff; }
.ref-popover .rp-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 7px; }
.ref-popover .rent-metric { background: rgba(15,23,42,0.85); border: 1px solid rgba(255,255,255,0.06); border-radius: 8px; padding: 8px; min-width: 0; }
.ref-popover .rent-metric.danger { border-color: rgba(239,68,68,0.3); background: rgba(239,68,68,0.08); }
.ref-popover .rent-metric .k { display: block; color: #94a3b8; font-size: 10px; font-weight: 700; margin-bottom: 3px; }
.ref-popover .rent-metric .v { display: block; color: #f8fafc; font-family: 'JetBrains Mono', monospace; font-size: 11px; font-weight: 700; word-break: break-word; }
.ref-popover .rent-metric.danger .v { color: #f87171; }
.ref-popover .rp-split { display: flex; flex-wrap: wrap; gap: 6px; }
.ref-popover .rp-split span { color: #cbd5e1; font-size: 10px; font-weight: 700; background: #0f172a; border: 1px solid #1e293b; border-radius: 6px; padding: 4px 7px; }
.ref-popover .rp-note { margin: 0; color: #cbd5e1; font-size: 11px; line-height: 1.5; }
.ref-popover .rp-note code { color: #fbbf24; font-family: 'JetBrains Mono', monospace; word-break: break-all; }
.ref-popover .invitee-list { display: flex; flex-direction: column; gap: 4px; }
.ref-popover .invitee-item { display: flex; align-items: center; gap: 8px; padding: 6px 10px; background: rgba(15,23,42,0.6); border-radius: 6px; }
.ref-popover .invitee-item .dot { width: 5px; height: 5px; background: #10b981; border-radius: 50%; }
.ref-popover .invitee-item code { font-family: 'JetBrains Mono', monospace; font-size: 11px; color: #cbd5e1; }
.ref-popover .ref-empty-list, .ref-popover .ref-loading { text-align: center; color: #94a3b8; padding: 12px; font-size: 12px; }
.ref-popover .more-notice { color: #fbbf24; background: rgba(245,158,11,0.08); border: 1px solid rgba(245,158,11,0.2); border-radius: 6px; padding: 7px 10px; font-size: 11px; }
@media (max-width: 560px) { .ref-popover .rp-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
