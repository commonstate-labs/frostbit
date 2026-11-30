<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronDown, Search } from 'lucide-vue-next'
import { builtinAssetForAddress, isAssetID, normalizeChain } from '../../../shared/assetMetadata.mjs'
import { fetchToken, type TokenInfo, type MarketListedAsset } from '../api'
import { assetIconUrl } from '../assetIcons'
import { assetDisplayLabel, shortAssetID } from '../assetMetadata'
import AssetIcon from './AssetIcon.vue'
import { marketAssetIdentity } from '../marketAssetIdentity'

const props = defineProps<{
  node?: string
  whitelist?: MarketListedAsset[] | null
  tokens: TokenInfo[]
  loading: boolean
  pageNumber: number
  pageCount: number
  hasPrevious: boolean
  hasNext: boolean
  error: string
}>()
const base = defineModel<string>('base', { required: true })
const quote = defineModel<string>('quote', { required: true })
const emit = defineEmits<{ previous: []; next: []; retry: []; refresh: [] }>()

type Side = 'base' | 'quote'
const { locale } = useI18n()
const ui = (zh: string, en: string) => locale.value === 'zh' ? zh : en
const sideLabel = (side: Side) => side === 'base' ? ui('基础资产', 'Base asset') : ui('计价资产', 'Quote asset')
const selectLabel = computed(() => ui('选择资产', 'Select asset'))
const sides = ['base', 'quote'] as const
const selected = { base, quote }
const root = ref<HTMLElement>()
const search = ref<HTMLInputElement>()
const list = ref<HTMLElement>()
const listID = useId()
const openSide = ref<Side | null>(null)
const query = ref('')
const activeIndex = ref(-1)

const sourceMatches = ref<TokenInfo[]>([])
                                                                             
                                                                                
watch([query, () => props.node], async ([input, node], _, onCleanup) => {
  sourceMatches.value = []
  const raw = (input || '').trim()
  const parts = /^(?:(eth|bnb|base|arb|trx):)?(0x[0-9a-fA-F]{40}|T[1-9A-HJ-NP-Za-km-z]{33})$/i.exec(raw)
  if (!node || !parts) return
  const contract = parts[2]
  const chains = parts[1] ? [parts[1].toLowerCase()] : contract.startsWith('T') ? ['trx'] : ['eth', 'bnb', 'base', 'arb']
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  const responses = await Promise.allSettled(chains.map(chain =>
    fetchToken(node, { native_chain: chain, native_contract: contract }, { signal: controller.signal })))
  if (controller.signal.aborted) return
  sourceMatches.value = responses.flatMap(response => {
    const token = response.status === 'fulfilled' ? response.value?.token : undefined
    return token && ['bridged', 'TOKEN_BRIDGED'].includes(token.type) ? [token] : []
  })
})
const listed = computed(() => props.whitelist && new Map(props.whitelist.map(asset => [asset.asset_id, asset])))
const assets = computed(() => [...new Map([...props.tokens, ...sourceMatches.value].map(token => [token.address, token])).values()].map(token => {
  const builtin = builtinAssetForAddress(token.address)?.metadata.icon_asset
  const symbol = token.icon_asset || token.symbol || token.name
  const chain = normalizeChain(token.native_chain).toUpperCase()
  const qualified = chain && symbol && symbol !== chain && !symbol.toUpperCase().startsWith(`${chain}.`)
    ? `${chain}.${symbol}` : symbol
  const identity = props.whitelist === undefined ? undefined : marketAssetIdentity(token.address, token, listed.value ?? null, locale.value !== 'zh')
  const label = listed.value?.get(token.address)?.label || builtin || qualified || ui('未命名资产', 'Unnamed asset')
  return {
    address: token.address, chain, contract: token.native_contract || '',
    label,
    detail: identity?.source || [token.name !== label ? token.name : '', shortAssetID(token.address)].filter(Boolean).join(' · '),
    icon: assetIconUrl(builtin),
    searchText: [label, token.symbol, token.name, chain].filter(Boolean).join(' ').toLowerCase(),
    exactID: false,
  }
}))

const selectedAssets = computed(() => Object.fromEntries(sides.map(side => {
  const address = selected[side].value
  const asset = assets.value.find(item => item.address === address)
  const builtin = builtinAssetForAddress(address)?.metadata.icon_asset
  return [side, {
    label: asset?.label || builtin || assetDisplayLabel(address) || (address ? ui('资产 ID', 'Asset ID') : selectLabel.value),
    detail: props.whitelist !== undefined && asset ? asset.detail : address && !builtin ? shortAssetID(address) : '',
  }]
})))

const options = computed(() => {
  const typed = query.value.trim()
  if (!typed) return assets.value
  const literal = /^id:\s*(.*)$/i.exec(typed)
  const address = literal ? literal[1].trim() : typed
  const term = address.toLowerCase()
                                                                           
                                                                     
  const idQuery = /^0x[0-9a-f]*$/.test(term)
  const completeHash = isAssetID(term)
  const exactAddress = completeHash ? term : address
  const sourceQuery = /^(?:(eth|bnb|base|arb|trx):)?(0x[0-9a-f]{40}|T[1-9A-HJ-NP-Za-km-z]{33})$/i.exec(address)
  const matches = assets.value.filter(asset => {
    if (literal) return asset.address === exactAddress
    if (sourceQuery) {
      if (sourceQuery[1] && asset.chain.toLowerCase() !== sourceQuery[1].toLowerCase()) return false
      return asset.chain === 'TRX' ? asset.contract === sourceQuery[2] : asset.contract.toLowerCase() === sourceQuery[2].toLowerCase()
    }
    if (idQuery) return asset.address.toLowerCase().startsWith(term)
    return asset.searchText.includes(term) || asset.address.toLowerCase() === term
  })
                                                                             
  if (completeHash && !matches.some(asset => asset.address === term)) {
    matches.push({
      address: term, chain: '', contract: '',
      label: ui('使用此资产 ID', 'Use this asset ID'),
      detail: shortAssetID(term),
      icon: '',
      searchText: '',
      exactID: true,
    })
  }
  return matches
})

const optionID = (index: number) => `${listID}-${index}`

async function show(side: Side) {
  query.value = ''
  activeIndex.value = -1
  openSide.value = side
  await nextTick()
  if (openSide.value === side) {
    if (list.value) list.value.scrollTop = 0
    search.value?.focus({ preventScroll: true })
  }
}

function close(restoreFocus = false) {
  const side = openSide.value
  if (!side) return
  openSide.value = null
  if (restoreFocus) root.value?.querySelector<HTMLButtonElement>(`[data-side="${side}"]`)?.focus({ preventScroll: true })
}

function choose(address: string) {
  if (!openSide.value || props.loading) return
  selected[openSide.value].value = address
  close(true)
}

function searchKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Enter') {
    event.preventDefault()
    const option = options.value[activeIndex.value]
    if (option) choose(option.address)
  }
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  event.preventDefault()
  const offset = event.key === 'ArrowDown' ? 1 : -1
  activeIndex.value = options.value.length
    ? Math.max(0, Math.min(options.value.length - 1, activeIndex.value + offset)) : -1
  document.getElementById(optionID(activeIndex.value))?.scrollIntoView?.({ block: 'nearest' })
}

function onEscape(event: KeyboardEvent) {
  if (!openSide.value || event.isComposing) return
  event.preventDefault()
  event.stopPropagation()
  close(true)
}

function onFocusout(event: FocusEvent) {
  if (event.relatedTarget instanceof Node && !root.value?.contains(event.relatedTarget)) close()
}

function turnPage(direction: 'previous' | 'next') {
  search.value?.focus({ preventScroll: true })
  if (direction === 'previous') emit('previous')
  else emit('next')
}

watch([query, options], () => {
  const first = options.value[0]
  activeIndex.value = query.value.trim() && first && !first.exactID ? 0 : -1
  if (list.value) list.value.scrollTop = 0
})

watch(openSide, (side, _previous, onCleanup) => {
  if (!side) return
  function dismiss(event: PointerEvent) {
    if (root.value && !event.composedPath().includes(root.value)) close()
  }
  document.addEventListener('pointerdown', dismiss, true)
  onCleanup(() => document.removeEventListener('pointerdown', dismiss, true))
}, { flush: 'sync' })
</script>

<template>
  <div ref="root" class="trading-asset-picker" @focusout="onFocusout" @keydown.esc="onEscape">
    <div class="asset-sides">
      <button v-for="side in sides" :key="side" type="button" class="asset-trigger" :data-side="side"
        :aria-label="`${sideLabel(side)} · ${selectedAssets[side].label}`" :aria-expanded="openSide === side"
        :aria-controls="openSide === side ? listID : undefined" :title="selected[side].value || undefined"
        @click="openSide === side ? close() : show(side)" @keydown.down.prevent="show(side)">
        <span class="asset-side-label">{{ sideLabel(side) }}</span>
        <span class="asset-trigger-body">
          <AssetIcon v-if="selected[side].value" :asset="selected[side].value" :size="21" aria-hidden="true" />
          <span class="asset-value">
            <strong>{{ selectedAssets[side].label }}</strong>
            <small v-if="selectedAssets[side].detail">{{ selectedAssets[side].detail }}</small>
          </span>
          <ChevronDown class="asset-chevron" :size="14" aria-hidden="true" />
        </span>
      </button>
    </div>

    <div v-if="openSide" class="asset-menu">
      <label class="asset-search">
        <Search :size="16" aria-hidden="true" />
        <input ref="search" v-model="query" type="search" role="combobox" aria-expanded="true"
          aria-autocomplete="list" :aria-controls="listID" :aria-activedescendant="activeIndex >= 0 ? optionID(activeIndex) : undefined"
          :aria-label="ui('搜索资产', 'Search assets')" :placeholder="ui('搜索币名、合约地址或资产 ID', 'Search by name, contract or asset ID')"
          autocomplete="off" spellcheck="false" maxlength="4100" @keydown="searchKeydown" />
      </label>
      <div :id="listID" ref="list" class="asset-results" role="listbox" :aria-label="sideLabel(openSide)" :aria-busy="loading">
        <button v-for="(option, index) in options" :id="optionID(index)" :key="option.address" type="button"
          class="asset-option" :class="{ active: activeIndex === index }" role="option" tabindex="-1"
          :aria-selected="selected[openSide].value === option.address" :data-value="option.address" :title="option.address"
          :disabled="loading" @mousedown.prevent @click="choose(option.address)">
          <img v-if="option.icon" class="asset-mark" :src="option.icon" alt="" loading="lazy" />
          <span v-else class="asset-mark asset-fallback" aria-hidden="true">{{ option.label.slice(0, 1) }}</span>
          <span class="asset-value">
            <strong>{{ option.label }}</strong>
            <small>{{ option.detail }}</small>
          </span>
          <Check v-if="selected[openSide].value === option.address" :size="16" aria-hidden="true" />
        </button>
        <p v-if="!loading && !error && !options.length" class="asset-empty" role="status">
          {{ query.trim() ? ui('本页没有匹配的资产', 'No matching assets on this page') : ui('暂无已登记资产', 'No registered assets') }}
        </p>
      </div>
    </div>

    <div class="asset-directory-controls">
      <span role="status">{{ loading ? ui('正在加载资产…', 'Loading assets…') : ui(`第 ${pageNumber} 页 · ${pageCount} 项`, `Page ${pageNumber} · ${pageCount} items`) }}</span>
      <button type="button" :disabled="loading" @click="emit('refresh')">{{ ui('刷新列表', 'Refresh') }}</button>
      <button v-if="openSide && hasPrevious" type="button" :disabled="loading" @click="turnPage('previous')">{{ ui('上一页', 'Previous') }}</button>
      <button v-if="openSide && hasNext" type="button" :disabled="loading" @click="turnPage('next')">{{ ui('下一页', 'Next') }}</button>
    </div>
    <div v-if="error" class="asset-error" role="alert">
      {{ error }} <button type="button" @click="emit('retry')">{{ ui('重新加载资产', 'Reload assets') }}</button>
    </div>
  </div>
</template>

<style scoped>
.asset-sides {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.asset-trigger {
  display: grid;
  align-content: start;
  gap: 4px;
  min-width: 0;
  padding: 7px 9px;
  border: 1px solid #334155;
  border-radius: 8px;
  background: #131d31;
  color: #e2e8f0;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.asset-trigger:hover, .asset-trigger[aria-expanded='true'] { background: #192540; border-color: #6366f1; }
.asset-trigger:focus-visible, .asset-directory-controls button:focus-visible, .asset-error button:focus-visible {
  outline: 2px solid #a5b4fc;
  outline-offset: 2px;
}
.asset-side-label { color: #94a3b8; font-size: .69rem; }
.asset-trigger-body { display: flex; align-items: center; gap: 6px; min-width: 0; min-height: 22px; }
.asset-value { display: grid; gap: 2px; flex: 1; min-width: 0; overflow-wrap: anywhere; }
.asset-value strong { font-size: .82rem; line-height: 1.2; }
.asset-value small { color: #94a3b8; font-size: .68rem; line-height: 1.2; }
.asset-chevron, .asset-search svg, .asset-option svg { flex: 0 0 auto; color: #a5b4fc; }
.asset-trigger[aria-expanded='true'] .asset-chevron { transform: rotate(180deg); }
.asset-mark { width: 21px; height: 21px; flex: 0 0 auto; border-radius: 50%; object-fit: contain; }
.asset-fallback {
  display: grid;
  place-items: center;
  background: #253455;
  color: #c7d2fe;
  font-size: .68rem;
  font-weight: 600;
}
.asset-menu { margin-top: 7px; padding: 5px; border: 1px solid #334155; border-radius: 9px; background: #0a1223; }
.asset-search { display: flex; gap: 8px; align-items: center; padding: 4px 8px 6px; border-bottom: 1px solid #263349; }
.asset-search:focus-within { border-bottom-color: #818cf8; }
.asset-search input { min-width: 0; width: 100%; padding: 4px 0; border: 0; background: transparent; color: #f1f5f9; font: inherit; font-size: .82rem; outline: none; }
.asset-search input::placeholder { color: #94a3b8; }
.asset-results { max-height: min(236px, 34vh); overflow-y: auto; overscroll-behavior: contain; padding-top: 3px; }
.asset-option {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #e2e8f0;
  text-align: left;
  cursor: pointer;
}
.asset-option[aria-selected='true'] { color: #c7d2fe; }
.asset-option:hover, .asset-option.active { background: #202d50; }
.asset-option:disabled { opacity: .55; cursor: wait; }
.asset-empty { margin: 0; padding: 12px 8px; color: #94a3b8; font-size: .76rem; }
.asset-directory-controls, .asset-error { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; margin-top: 6px; color: #94a3b8; font-size: .7rem; }
.asset-directory-controls button, .asset-error button { border: 1px solid #334155; border-radius: 5px; padding: 2px 6px; background: #131d31; color: #cbd5e1; font: inherit; cursor: pointer; }
.asset-directory-controls button:disabled { opacity: .5; cursor: wait; }
.asset-error { color: #fca5a5; }
</style>
