<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { local20Wallet, local20WalletErrorMessage } from '../local20Wallet'
import { sendWalletTransaction, wallet } from '../walletStore'
import { fetchToken } from '../api'
import { fmtAmt, toRawAmt } from '../utils'
import { tokenMetadataWalletFields } from '../tokenMetadata'
import { prepareTokenIcon } from '../safeTokenIcon'
import { normalizeDexAccountAddress } from '../dexAccountAddress'
import AssetIcon from './AssetIcon.vue'

const props = defineProps<{ node: string }>()
const { t, locale } = useI18n()

type Mode = 'create' | 'manage'
const mode = ref<Mode>('create')

                                         
                                                                                                                      
const form = ref({
  tokenName: '', tokenSymbol: '', totalSupply: '', decimals: 8,
  canMint: false, canFreeze: false, canBurn: false,
  description: '', iconUrl: '',
})

const createLoading = ref(false)
const validatingIcon = ref(false)
const createResult = ref('')
const createError = ref(false)
const createdAssetID = ref('')
const createdContext = ref<{ node: string; owner: string }>()
const ui = (zh: string, en: string) => locale.value === 'en' ? en : zh
function copyValue(value: string) { void navigator.clipboard.writeText(value) }

interface CreateRequest {
  controller: AbortController
  phase: 'icon' | 'wallet' | 'submitting'
  node: string
  owner: string
}
let activeCreate: CreateRequest | undefined
let unmounted = false

function cancelCreate() {
  const request = activeCreate
  if (!request) return
                                                                             
                                                                             
  if (request.phase === 'submitting') return
  request.controller.abort()
  if (!unmounted) {
    createError.value = true
    createResult.value = ui('创建已取消：钱包、节点或图标地址已变化，请重新提交。', 'Creation cancelled: the wallet, node or icon URL changed. Please submit again.')
  }
                                                                          
                                                                                
  if (request.phase === 'icon') {
    activeCreate = undefined
    if (!unmounted) {
      createLoading.value = false
      validatingIcon.value = false
    }
  }
}

watch(() => [props.node, wallet.address, wallet.connected, local20Wallet.walletId, form.value.iconUrl, mode.value], cancelCreate, { flush: 'sync' })
watch(() => local20Wallet.chainId, () => { if (activeCreate?.phase === 'icon') cancelCreate() }, { flush: 'sync' })
onUnmounted(() => { unmounted = true; cancelCreate() })

function iconPreparationError(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  if (/HTTPS|URL/.test(message)) return ui('请输入有效的 HTTPS 图片地址（最多 512 字节）。', 'Enter a valid HTTPS image URL (up to 512 bytes).')
  return ui('图标校验失败。请使用不超过 512 KiB、1024×1024 的静态 PNG/JPEG/WebP，并确认图片地址可访问且允许跨域读取后重试。', 'Icon validation failed. Use a static PNG/JPEG/WebP up to 512 KiB and 1024×1024, and check that the image URL is reachable and allows cross-origin reads before retrying.')
}

async function inspectCreatedAsset() {
  if (!createdAssetID.value || createdContext.value?.node !== props.node) return
  mode.value = 'manage'
  tokenQueryChain.value = ''
  tokenQueryAddr.value = createdAssetID.value
  manageTokenAddr.value = createdAssetID.value
  await queryToken()
}

function transactionError(error: unknown): string {
  return local20WalletErrorMessage(error, locale.value === 'en')
}

function accountInput(value: string, permittedLiteral?: string): string {
  const input = value.trim()
  if (input === permittedLiteral) return input
  const address = normalizeDexAccountAddress(input)
  if (!address) throw new Error(t('tokenPanel.manage.invalidAccount'))
  return address
}

async function submitCreate() {
  if (createLoading.value || unmounted) return
  if (!wallet.connected) return alert(t('tokenPanel.create.alertNoWallet'))
  const request = { ...form.value, iconUrl: form.value.iconUrl.trim() }
  if (!request.tokenSymbol || !request.tokenName) return alert(t('tokenPanel.create.alertNameSymbol'))
  if (!request.totalSupply) return alert(t('tokenPanel.create.alertSupply'))

  createLoading.value = true
  createResult.value = ''
  createError.value = false
  createdAssetID.value = ''
  createdContext.value = undefined
  const job: CreateRequest = { controller: new AbortController(), phase: 'icon', node: props.node, owner: wallet.address }
  activeCreate = job
  const isActive = () => !unmounted && activeCreate === job && !job.controller.signal.aborted
  try {
    if (!request.description.trim()) throw new Error(t('tokenPanel.create.alertDescription'))
    if (!request.iconUrl) throw new Error(t('tokenPanel.create.alertIconURL'))
    const core = { name: request.tokenName, symbol: request.tokenSymbol, decimals: request.decimals, description: request.description }
                                                                          
    const metadataWithoutIcon = tokenMetadataWalletFields(core)
    const totalSupplyRaw = toRawAmt(request.totalSupply, metadataWithoutIcon.decimals)
    if (BigInt(totalSupplyRaw) <= 0n) throw new Error(t('tokenPanel.create.alertSupply'))
    let iconSHA256 = ''
    validatingIcon.value = true
    try {
      const prepared = await prepareTokenIcon(request.iconUrl, { signal: job.controller.signal })
      if (!isActive()) return
      if (prepared.uri !== request.iconUrl) throw new Error('Icon URL changed')
      iconSHA256 = prepared.sha256
    } catch (error) {
      if (!isActive()) return
      throw new Error(iconPreparationError(error))
    }
    if (!isActive()) return
    const metadata = tokenMetadataWalletFields({ ...core, iconURI: request.iconUrl, iconSHA256 })
    validatingIcon.value = false
    job.phase = 'wallet'
    const res = await sendWalletTransaction(job.node, {
      type: 'issue_token',
      ...metadata,
      totalSupply: totalSupplyRaw,
      canMint: request.canMint,
      canFreeze: request.canFreeze,
      canBurn: request.canBurn,
    }, {
      signal: job.controller.signal,
      onSubmitting: () => {
        job.phase = 'submitting'
        if (!unmounted) createdContext.value = { node: job.node, owner: job.owner }
      },
    })
    if (!isActive()) return
    if (!res?.txId) throw new Error(ui('未收到交易 ID', 'No transaction ID received'))
    createdAssetID.value = res.txId
    const txPart = res?.txId ? `，${t('tokenPanel.create.txIdLabel')}: ${res.txId}` : ''
    createResult.value = t('tokenPanel.create.resultBroadcast') + txPart
  } catch (error) {
    if (!isActive()) return
    createResult.value = job.phase === 'submitting'
      ? ui('提交结果尚未确认，请先在原节点查询原账户的交易历史，确认是否已发行，避免重复创建。', 'The submission outcome is unconfirmed. Check the original account’s transaction history on the original node before issuing again to avoid duplicates.') + ` ${transactionError(error)}`
      : `${t('tokenPanel.errorPrefix')}: ${transactionError(error)}`
    createError.value = true
  } finally {
    if (activeCreate === job) {
      activeCreate = undefined
      if (!unmounted) {
        createLoading.value = false
        validatingIcon.value = false
      }
    }
  }
}

                                         
type ManageOp = 'mint' | 'burn' | 'freeze' | 'transfer_ownership'
const manageOp = ref<ManageOp>('mint')
const manageTokenAddr = ref('')
const manageAmount = ref('')
const manageTo = ref('')
const manageFreeze = ref(true)
const manageNewOwner = ref('')
const manageLoading = ref(false)
const manageResult = ref('')
const manageError = ref(false)

               
const queryLoading = ref(false)
const tokenInfo = ref<any>(null)
const tokenQueryAddr = ref('')
const tokenQueryChain = ref('')
let querySequence = 0
let queryController: AbortController | undefined
watch(() => [props.node, tokenQueryChain.value, tokenQueryAddr.value], () => { querySequence++; queryController?.abort(); tokenInfo.value = null; queryLoading.value = false }, { flush: 'sync' })
onUnmounted(() => { querySequence++; queryController?.abort() })

async function queryToken() {
  if (!props.node || (!tokenQueryAddr.value && !tokenQueryChain.value)) return
  const sequence = ++querySequence
  queryController?.abort()
  const controller = new AbortController()
  queryController = controller
  queryLoading.value = true
  tokenInfo.value = null
  try {
    const res = await fetchToken(props.node, tokenQueryChain.value ? { native_chain: tokenQueryChain.value, native_contract: tokenQueryAddr.value.trim() } : tokenQueryAddr.value.trim(), { signal: controller.signal })
    if (sequence !== querySequence || controller.signal.aborted) return
    if (res.error) throw new Error(res.error)
    tokenInfo.value = res.token
  } catch (e: any) { if (!controller.signal.aborted) alert(`${t('tokenPanel.manage.queryFailed')}: ${e.message || e}`) }
  finally { if (sequence === querySequence) queryLoading.value = false }
}

async function submitManage() {
  if (!wallet.connected) return alert(t('tokenPanel.create.alertNoWallet'))
  const node = props.node
  const owner = wallet.address
  const tokenAddr = manageTokenAddr.value.trim()
  manageLoading.value = true
  manageResult.value = ''
  manageError.value = false
  try {
    let txDesc: { type: string; [key: string]: unknown }
    switch (manageOp.value) {
      case 'mint': {
        const to = accountInput(manageTo.value, '')
        const amount = await manageAmountRaw(node, tokenAddr, manageAmount.value)
        txDesc = { type: 'mint_token', tokenAddr, amount, to }
        break
      }
      case 'burn':
        txDesc = { type: 'burn_token', tokenAddr, amount: await manageAmountRaw(node, tokenAddr, manageAmount.value) }
        break
      case 'freeze':
        txDesc = { type: 'freeze', tokenAddr, targetAddr: accountInput(manageTo.value), freeze: manageFreeze.value }
        break
      case 'transfer_ownership':
        txDesc = { type: 'transfer_ownership', tokenAddr, newOwner: accountInput(manageNewOwner.value, '0x0') }
        break
    }
    if (props.node !== node || wallet.address !== owner || !wallet.connected) return
    const res = await sendWalletTransaction(node, txDesc)
    const txPart = res?.txId ? `，${t('tokenPanel.create.txIdLabel')}: ${res.txId}` : ''
    manageResult.value = t('tokenPanel.manage.resultBroadcast') + txPart
  } catch (error) {
    manageResult.value = `${t('tokenPanel.errorPrefix')}: ${transactionError(error)}`
    manageError.value = true
  } finally { manageLoading.value = false }
}

async function manageAmountRaw(node: string, addr: string, amount: string): Promise<string> {
  if (!addr) throw new Error(t('tokenPanel.manage.tokenAddrLabel'))
  let info = tokenInfo.value && tokenInfo.value.address === addr ? tokenInfo.value : null
  if (!info) {
    const res = await fetchToken(node, addr)
    if (res.error || !res.token) throw new Error(res.error || 'token not found')
    info = res.token
    if (node === props.node && addr === manageTokenAddr.value.trim()) tokenInfo.value = info
  }
  if (info?.source !== 'chain' || !Number.isInteger(info?.metadata?.decimals)) throw new Error(ui('资产未登记链上精度，不能提交金额交易。', 'On-chain precision is not registered; amount transactions are unavailable.'))
  const raw = toRawAmt(amount, Number(info.metadata.decimals))
  if (BigInt(raw) <= 0n) throw new Error(t('tokenPanel.manage.mintAmount'))
  return raw
}

const manageOpLabels = computed<Record<ManageOp, string>>(() => ({
  mint: t('tokenPanel.manage.opMint'),
  burn: t('tokenPanel.manage.opBurn'),
  freeze: t('tokenPanel.manage.opFreeze'),
  transfer_ownership: t('tokenPanel.manage.opTransfer'),
}))

const tokenTypeLabel = computed(() => {
  if (!tokenInfo.value) return ''
  const typ = tokenInfo.value.type
  if (typ === 'TOKEN_BRIDGED') return t('tokenPanel.manage.tokenTypeBridged')
  if (typ === 'TOKEN_SYSTEM') return t('tokenPanel.manage.tokenTypeSystem')
  return t('tokenPanel.manage.tokenTypeNative')
})
</script>

<template>
  <div class="token-panel">
    <header class="tp-header">
      <div class="tp-title-group">
        <div class="icon-orb violet">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><path d="M16 8h-6a2 2 0 1 0 0 4h4a2 2 0 1 1 0 4H8"/><path d="M12 18V6"/></svg>
        </div>
        <div>
          <h3 class="tp-title">{{ t('tokenPanel.title') }}</h3>
          <p class="tp-sub">{{ t('tokenPanel.subtitle') }}</p>
        </div>
      </div>
    </header>

                         
    <div class="mode-tabs">
      <button :class="['mode-btn', { active: mode === 'create' }]" :disabled="createLoading" @click="mode = 'create'">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 5v14"/><path d="M5 12h14"/></svg>
        {{ t('tokenPanel.tabCreate') }}
      </button>
      <button :class="['mode-btn', { active: mode === 'manage' }]" :disabled="createLoading" @click="mode = 'manage'">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/></svg>
        {{ t('tokenPanel.tabManage') }}
      </button>
    </div>

                            
    <div v-if="!wallet.connected" class="notice amber">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>
      {{ t('tokenPanel.walletRequired') }}
    </div>

                                                
    <div v-if="mode === 'create'" class="form-card">
      <div class="form-title">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#a78bfa" stroke-width="2"><circle cx="12" cy="12" r="10"/><path d="M12 8v8"/><path d="M8 12h8"/></svg>
        {{ t('tokenPanel.create.sectionTitle') }}
      </div>

                                                                                                          
      <div class="notice indigo">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>
        {{ t('tokenPanel.create.bridgedNotice') }}
      </div>

                           
      <div class="field-row">
        <div class="field-group" style="flex:1"><label>{{ t('tokenPanel.create.nameLabel') }}</label><input v-model="form.tokenName" :disabled="createLoading" class="field-input" :placeholder="t('tokenPanel.create.namePlaceholder')" /></div>
        <div class="field-group" style="flex:1"><label>{{ t('tokenPanel.create.symbolLabel') }}</label><input v-model="form.tokenSymbol" :disabled="createLoading" class="field-input" :placeholder="t('tokenPanel.create.symbolPlaceholder')" /></div>
        <div class="field-group" style="flex:1"><label>{{ t('tokenPanel.create.decimalsLabel') }}</label><input v-model.number="form.decimals" :disabled="createLoading" class="field-input" type="number" min="0" max="18" /></div>
      </div>

      <div class="field-group">
        <label>{{ ui('初始供应量（整币）', 'Initial supply (whole tokens)') }}</label>
        <input v-model="form.totalSupply" :disabled="createLoading" class="field-input mono" placeholder="1000" />
      </div>

                           
      <div class="toggle-row">
        <label class="toggle"><input type="checkbox" v-model="form.canMint" :disabled="createLoading" /><span class="toggle-label">{{ t('tokenPanel.create.canMint') }}</span></label>
        <label class="toggle"><input type="checkbox" v-model="form.canFreeze" :disabled="createLoading" /><span class="toggle-label">{{ t('tokenPanel.create.canFreeze') }}</span></label>
        <label class="toggle"><input type="checkbox" v-model="form.canBurn" :disabled="createLoading" /><span class="toggle-label">{{ t('tokenPanel.create.canBurn') }}</span></label>
      </div>

                     
      <div class="field-row">
        <div class="field-group" style="flex:2"><label>{{ t('tokenPanel.create.descLabel') }}</label><input v-model="form.description" :disabled="createLoading" class="field-input" :placeholder="t('tokenPanel.create.descPlaceholder')" required aria-required="true" /></div>
        <div class="field-group" style="flex:1"><label>{{ t('tokenPanel.create.iconLabel') }}</label><input v-model="form.iconUrl" :disabled="createLoading" class="field-input" :placeholder="t('tokenPanel.create.iconPlaceholder')" required aria-required="true" /></div>
      </div>

      <div class="field-group">
        <small>{{ ui('描述和图标 URL 均为必填。描述最多 1024 UTF-8 字节；HTTPS 图片地址最多 512 字节，创建时自动校验。仅支持静态 PNG/JPEG/WebP，≤512 KiB、≤1024×1024；图片地址需允许跨域读取。', 'Description and icon URL are required. Description: up to 1024 UTF-8 bytes; HTTPS image URL: up to 512 bytes, checked automatically when creating the token. Static PNG/JPEG/WebP only, ≤512 KiB and ≤1024×1024; the image host must allow cross-origin reads.') }}</small>
      </div>
      <button class="submit-btn violet" @click="submitCreate" :disabled="createLoading || !wallet.connected">
        <svg v-if="createLoading" class="spin" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/></svg>
        {{ validatingIcon ? ui('正在校验图标…', 'Validating icon…') : createLoading ? t('tokenPanel.create.submitting') : t('tokenPanel.create.submit') }}
      </button>
      <div v-if="createResult" class="tx-result" :class="{ error: createError }">
        <div>{{ createResult }}</div>
        <template v-if="createdContext">
          <div>{{ ui('提交节点', 'Submission node') }}: {{ createdContext.node }}</div>
          <div>{{ ui('发行账户', 'Issuing account') }}: {{ createdContext.owner }}</div>
        </template>
      </div>
      <div v-if="createdAssetID" class="tx-result" :title="createdAssetID">
        <p>{{ ui('已广播，等待链上确认。AssetID = 交易 ID：', 'Broadcast; awaiting chain confirmation. AssetID = transaction ID:') }}</p>
        <code>{{ createdAssetID }}</code>
        <button @click="copyValue(createdAssetID)">{{ ui('复制 AssetID', 'Copy AssetID') }}</button>
        <button v-if="createdContext?.node === props.node" @click="inspectCreatedAsset">{{ ui('查询 / 管理', 'Query / manage') }}</button>
      </div>
    </div>

                                                
    <div v-if="mode === 'manage'" class="form-card">
      <div class="form-title">
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#a78bfa" stroke-width="2"><circle cx="12" cy="12" r="3"/><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44"/></svg>
        {{ t('tokenPanel.manage.sectionTitle') }}
      </div>

                                 
      <div class="field-row" style="margin-bottom:8px">
        <div class="field-group"><label for="token-query-network">{{ ui('查询方式', 'Look up by') }}</label><select id="token-query-network" v-model="tokenQueryChain" class="field-input">
          <option value="">DEX AssetID</option><option v-for="chain in ['ETH', 'BNB', 'BASE', 'ARB', 'TRX', 'BTC']" :key="chain" :value="chain">{{ chain }}</option>
        </select></div>
        <div class="field-group" style="flex:3"><label>{{ tokenQueryChain ? ui('原链合约地址（原生币留空）', 'Source contract (empty for native coins)') : 'DEX AssetID' }}</label><input v-model="tokenQueryAddr" class="field-input mono" :placeholder="tokenQueryChain ? '' : '0x…'" /></div>
        <div class="field-group" style="flex:0 0 auto; justify-content:flex-end">
          <label>&nbsp;</label>
          <button class="submit-btn fetch-btn" style="margin-top:0;width:auto;padding:10px 20px" @click="queryToken" :disabled="queryLoading">
            {{ queryLoading ? t('tokenPanel.manage.querying') : t('tokenPanel.manage.queryBtn') }}
          </button>
        </div>
      </div>

                              
      <div v-if="tokenInfo" class="vault-card" style="margin-bottom:20px">
        <div class="vault-header">
          <AssetIcon :asset="tokenInfo.address" :size="30" />
			<span v-if="tokenInfo.symbol" class="vault-badge">{{ tokenInfo.symbol }}</span>
			<span class="vault-label">{{ tokenInfo.name || '' }}</span>
          <span class="vault-badge" style="margin-left:auto">{{ tokenTypeLabel }}</span>
        </div>
        <div class="info-grid">
          <div class="info-wide"><span class="ik">AssetID</span><span class="iv mono" :title="tokenInfo.address">{{ tokenInfo.address }}</span> <button @click="copyValue(tokenInfo.address)">{{ t('bridge.copy') }}</button></div>
          <div v-if="tokenInfo.native_chain"><span class="ik">{{ ui('原链', 'Source chain') }}</span><span class="iv">{{ tokenInfo.native_chain.toUpperCase() }}</span></div>
          <div v-if="tokenInfo.native_contract" class="info-wide"><span class="ik">{{ ui('原链合约地址', 'Source contract') }}</span><code class="iv mono">{{ tokenInfo.native_contract }}</code> <button @click="copyValue(tokenInfo.native_contract)">{{ t('bridge.copy') }}</button></div>
          <div><span class="ik">{{ ui('元数据', 'Metadata') }}</span><span class="iv">{{ tokenInfo.metadata ? ui('已登记链上', 'Registered on chain') : ui('未登记 · 原始单位', 'Unregistered · raw units') }}</span></div>
          <div v-if="tokenInfo.metadata?.description" class="info-wide"><span class="ik">{{ ui('描述', 'Description') }}</span><span class="iv description-value">{{ tokenInfo.metadata.description }}</span></div>
          <div><span class="ik">{{ t('tokenPanel.manage.infoOwner') }}</span><span class="iv mono">{{ tokenInfo.owner }}</span></div>
			<div><span class="ik">{{ t('tokenPanel.manage.infoSupply') }}</span><span class="iv">{{ tokenInfo.decimals === undefined ? `${tokenInfo.totalSupply} raw` : fmtAmt(tokenInfo.totalSupply, tokenInfo.decimals) }}</span></div>
			<div><span class="ik">{{ t('tokenPanel.manage.infoDecimals') }}</span><span class="iv">{{ tokenInfo.decimals ?? '' }}</span></div>
          <div><span class="ik">{{ t('tokenPanel.manage.infoFeatures') }}</span><span class="iv">
            <span v-if="tokenInfo.can_mint" class="feat-tag green">{{ t('tokenPanel.manage.featMint') }}</span>
            <span v-if="tokenInfo.can_burn" class="feat-tag red">{{ t('tokenPanel.manage.featBurn') }}</span>
            <span v-if="tokenInfo.can_freeze" class="feat-tag blue">{{ t('tokenPanel.manage.featFreeze') }}</span>
          </span></div>
        </div>
      </div>

                           
      <div class="op-tabs">
        <button v-for="(label, key) in manageOpLabels" :key="key" :class="['op-btn', { active: manageOp === key }]" @click="manageOp = key as ManageOp">{{ label }}</button>
      </div>

                   
      <template v-if="manageOp === 'mint'">
        <div class="field-group"><label>{{ t('tokenPanel.manage.tokenAddrLabel') }}</label><input v-model="manageTokenAddr" class="field-input mono" :placeholder="t('tokenPanel.manage.tokenAddrPlaceholder')" /></div>
        <div class="field-row">
          <div class="field-group half"><label>{{ t('tokenPanel.manage.mintAmount') }}</label><input v-model="manageAmount" class="field-input" type="number" min="0" /></div>
          <div class="field-group half"><label>{{ t('tokenPanel.manage.mintTo') }} <span class="hint">{{ t('tokenPanel.manage.mintToHint') }}</span></label><input v-model="manageTo" class="field-input mono" :placeholder="t('tokenPanel.manage.mintToPlaceholder')" /></div>
        </div>
      </template>

                   
      <template v-if="manageOp === 'burn'">
        <div class="field-group"><label>{{ t('tokenPanel.manage.tokenAddrLabel') }}</label><input v-model="manageTokenAddr" class="field-input mono" :placeholder="t('tokenPanel.manage.tokenAddrPlaceholder')" /></div>
        <div class="field-group"><label>{{ t('tokenPanel.manage.burnAmount') }}</label><input v-model="manageAmount" class="field-input" type="number" min="0" /></div>
      </template>

                     
      <template v-if="manageOp === 'freeze'">
        <div class="field-group"><label>{{ t('tokenPanel.manage.tokenAddrLabel') }}</label><input v-model="manageTokenAddr" class="field-input mono" :placeholder="t('tokenPanel.manage.tokenAddrPlaceholder')" /></div>
        <div class="field-row">
          <div class="field-group half"><label>{{ t('tokenPanel.manage.freezeTarget') }}</label><input v-model="manageTo" class="field-input mono" :placeholder="t('tokenPanel.manage.freezeTargetPlaceholder')" /></div>
          <div class="field-group half">
            <label>{{ t('tokenPanel.manage.freezeAction') }}</label>
            <div class="select-wrap"><select v-model="manageFreeze"><option :value="true">{{ t('tokenPanel.manage.actionFreeze') }}</option><option :value="false">{{ t('tokenPanel.manage.actionUnfreeze') }}</option></select></div>
          </div>
        </div>
      </template>

                                 
      <template v-if="manageOp === 'transfer_ownership'">
        <div class="field-group"><label>{{ t('tokenPanel.manage.tokenAddrLabel') }}</label><input v-model="manageTokenAddr" class="field-input mono" :placeholder="t('tokenPanel.manage.tokenAddrPlaceholder')" /></div>
        <div class="field-group"><label>{{ t('tokenPanel.manage.newOwner') }} <span class="hint">{{ t('tokenPanel.manage.newOwnerHint') }}</span></label><input v-model="manageNewOwner" class="field-input mono" :placeholder="t('tokenPanel.manage.newOwnerPlaceholder')" /></div>
      </template>

      <button class="submit-btn violet" @click="submitManage" :disabled="manageLoading || !wallet.connected" style="margin-top:8px">
        <svg v-if="manageLoading" class="spin" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/></svg>
        {{ manageLoading ? t('tokenPanel.manage.submitting') : t('tokenPanel.manage.submit') }}
      </button>
      <div v-if="manageResult" class="tx-result" :class="{ error: manageError }">{{ manageResult }}</div>
    </div>
  </div>
</template>

<style scoped>
.token-panel { font-family: var(--font-main); color: #e2e8f0; max-width: 720px; margin: 0 auto; }
.tp-header { display: flex; align-items: center; margin-bottom: 28px; }
.tp-title-group { display: flex; align-items: center; gap: 16px; }
.icon-orb { width: 48px; height: 48px; border-radius: 14px; display: flex; align-items: center; justify-content: center; }
.icon-orb.violet { background: rgba(139,92,246,0.12); border: 1px solid rgba(139,92,246,0.3); color: #a78bfa; }
.tp-title { font-size: 1.25rem; font-weight: 700; margin: 0; color: #fff; }
.tp-sub { font-size: 0.8rem; color: #64748b; margin: 2px 0 0; }

.mode-tabs { display: flex; gap: 0; margin-bottom: 24px; background: rgba(0,0,0,0.3); border-radius: 12px; padding: 4px; }
.mode-btn { flex: 1; border: none; background: transparent; color: #64748b; padding: 10px 16px; border-radius: 9px; font-size: 0.9rem; font-weight: 600; cursor: pointer; transition: all 0.2s; display: flex; align-items: center; justify-content: center; gap: 8px; }
.mode-btn.active { background: rgba(139,92,246,0.2); color: #a78bfa; box-shadow: 0 0 0 1px rgba(139,92,246,0.3); }
.mode-btn:hover:not(.active) { color: #94a3b8; }

.notice { display: flex; align-items: center; gap: 10px; padding: 14px 18px; border-radius: 12px; font-size: 0.85rem; margin-bottom: 16px; }
.notice.amber { background: rgba(245,158,11,0.08); border: 1px solid rgba(245,158,11,0.2); color: #fbbf24; }
.notice.indigo { background: rgba(99,102,241,0.06); border: 1px solid rgba(99,102,241,0.2); color: #a5b4fc; margin-bottom: 20px; }

.form-card { background: rgba(15,23,42,0.5); border: 1px solid rgba(255,255,255,0.06); border-radius: 20px; padding: 28px; min-height: 620px; }
.form-title { display: flex; align-items: center; gap: 10px; font-size: 0.9rem; font-weight: 700; color: #94a3b8; margin-bottom: 24px; }

.kind-tabs { display: flex; gap: 8px; margin-bottom: 20px; }
.kind-btn { border: 1px solid rgba(255,255,255,0.08); background: rgba(0,0,0,0.2); color: #64748b; padding: 8px 20px; border-radius: 10px; font-size: 0.85rem; font-weight: 600; cursor: pointer; transition: all 0.2s; }
.kind-btn.active { border-color: rgba(139,92,246,0.4); background: rgba(139,92,246,0.1); color: #a78bfa; }
.kind-btn:hover:not(.active) { color: #94a3b8; }

.field-group { display: flex; flex-direction: column; min-width: 0; gap: 7px; margin-bottom: 18px; }
.field-group label { font-size: 0.7rem; font-weight: 800; color: #475569; text-transform: uppercase; letter-spacing: 0.04em; }
.hint { font-size: 0.65rem; font-weight: 500; color: #334155; text-transform: none; margin-left: 8px; }
.field-row { display: flex; gap: 16px; }
.field-group.half { flex: 1; }
.field-input {
  background: rgba(0,0,0,0.3); border: 1px solid rgba(255,255,255,0.08); border-radius: 10px;
  color: #e2e8f0; padding: 10px 14px; font-size: 0.9rem; outline: none; transition: border-color 0.2s;
  width: 100%; box-sizing: border-box;
}
.field-input:focus { border-color: rgba(139,92,246,0.5); }
.field-input.mono { font-family: 'JetBrains Mono', monospace; font-size: 0.82rem; }
.select-wrap { position: relative; }
.select-wrap select { appearance: none; width: 100%; background: rgba(0,0,0,0.3); border: 1px solid rgba(255,255,255,0.08); border-radius: 10px; color: #e2e8f0; padding: 10px 14px; font-size: 0.9rem; outline: none; cursor: pointer; }

.toggle-row { display: flex; gap: 24px; margin-bottom: 20px; padding: 14px 18px; background: rgba(0,0,0,0.2); border-radius: 12px; }
.toggle { display: flex; align-items: center; gap: 8px; cursor: pointer; }
.toggle input[type="checkbox"] { accent-color: #8b5cf6; width: 16px; height: 16px; cursor: pointer; }
.toggle-label { font-size: 0.85rem; color: #94a3b8; font-weight: 600; }

.section-divider { display: flex; align-items: center; gap: 12px; margin: 20px 0 16px; }
.section-divider::before, .section-divider::after { content: ''; flex: 1; height: 1px; background: rgba(255,255,255,0.06); }
.section-divider span { font-size: 0.72rem; font-weight: 800; color: #475569; text-transform: uppercase; letter-spacing: 0.06em; }

.submit-btn { width: 100%; padding: 13px; border: none; border-radius: 12px; font-size: 0.95rem; font-weight: 700; cursor: pointer; transition: all 0.2s; display: flex; align-items: center; justify-content: center; gap: 10px; margin-top: 8px; }
.submit-btn:disabled { opacity: 0.4; cursor: not-allowed; }
.submit-btn.violet { background: linear-gradient(135deg,#8b5cf6,#a78bfa); color: #fff; box-shadow: 0 4px 20px rgba(139,92,246,0.3); }
.submit-btn.violet:hover:not(:disabled) { opacity: 0.85; transform: translateY(-1px); }
.fetch-btn { background: rgba(139,92,246,0.12); color: #a78bfa; border: 1px solid rgba(139,92,246,0.3); }
.fetch-btn:hover:not(:disabled) { background: rgba(139,92,246,0.2); }

.tx-result { margin-top: 12px; min-width: 0; overflow-wrap: anywhere; font-size: 0.8rem; color: #34d399; padding: 10px 14px; background: rgba(16,185,129,0.08); border-radius: 10px; }
.tx-result code { display: block; white-space: normal; overflow-wrap: anywhere; }
.tx-result.error { color: #f87171; background: rgba(239,68,68,0.08); }

.op-tabs { display: flex; gap: 0; margin-bottom: 20px; background: rgba(0,0,0,0.2); border-radius: 10px; padding: 3px; }
.op-btn { flex: 1; border: none; background: transparent; color: #64748b; padding: 8px; border-radius: 8px; font-size: 0.78rem; font-weight: 700; cursor: pointer; transition: all 0.2s; }
.op-btn.active { background: rgba(139,92,246,0.15); color: #a78bfa; }
.op-btn:hover:not(.active) { color: #94a3b8; }

                     
.vault-card { background: rgba(139,92,246,0.06); border: 1px solid rgba(139,92,246,0.2); border-radius: 14px; padding: 18px; }
.vault-header { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; margin-bottom: 14px; }
.vault-badge { max-width: 100%; box-sizing: border-box; overflow-wrap: anywhere; background: rgba(139,92,246,0.2); color: #a78bfa; font-size: 0.72rem; font-weight: 700; padding: 3px 10px; border-radius: 20px; }
.vault-label { flex: 1 1 160px; min-width: 0; overflow-wrap: anywhere; font-size: 0.85rem; color: #e2e8f0; font-weight: 600; }
.info-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.info-grid > div { display: flex; flex-direction: column; min-width: 0; gap: 3px; }
.info-grid > .info-wide { grid-column: 1 / -1; }
.ik { font-size: 0.65rem; font-weight: 800; color: #475569; text-transform: uppercase; }
.iv { min-width: 0; font-size: 0.82rem; color: #94a3b8; overflow-wrap: anywhere; white-space: normal; }
.description-value { white-space: pre-wrap; }
.iv.mono { font-family: 'JetBrains Mono', monospace; font-size: 0.75rem; }

.feat-tag { display: inline-block; font-size: 0.65rem; font-weight: 700; padding: 2px 8px; border-radius: 6px; margin-right: 4px; }
.feat-tag.green { background: rgba(16,185,129,0.12); color: #34d399; }
.feat-tag.red { background: rgba(239,68,68,0.12); color: #f87171; }
.feat-tag.blue { background: rgba(59,130,246,0.12); color: #60a5fa; }

@media (max-width: 768px) {
  .tp-header { margin-bottom: 10px; }
  .tp-title-group { gap: 10px; }
  .icon-orb { width: 32px; height: 32px; border-radius: 9px; flex-shrink: 0; }
  .tp-title { font-size: 1.05rem; }
  .tp-sub { font-size: 0.72rem; }
  .mode-tabs { margin-bottom: 10px; }
  .mode-btn { padding: 8px 6px; font-size: 0.8rem; gap: 5px; min-height: 36px; }
  .notice { padding: 9px 11px; margin-bottom: 10px; font-size: 0.78rem; }
  .form-card { padding: 12px; min-height: 0; border-radius: 12px; }
  .form-title { margin-bottom: 12px; font-size: 0.82rem; }
  .kind-tabs { margin-bottom: 10px; }
  .kind-btn { flex: 1; padding: 7px 10px; font-size: 0.8rem; }
  .field-group { margin-bottom: 10px; gap: 4px; }
  .field-row { flex-wrap: wrap; gap: 8px; }
  .field-row > .field-group { flex: 1 1 140px !important; }
  .field-input, .select-wrap select { font-size: 16px; min-height: 36px; padding: 7px 10px; }
  .toggle-row { flex-wrap: wrap; gap: 10px 16px; padding: 9px 11px; margin-bottom: 12px; }
  .op-tabs { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px; margin-bottom: 12px; }
  .op-btn { min-height: 34px; padding: 6px; }
  .vault-card { padding: 11px; }
  .info-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
}

@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
.spin { animation: spin 1s linear infinite; }
</style>
