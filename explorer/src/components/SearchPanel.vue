<script setup lang="ts">
import { builtinAssetForAddress, isAssetID } from '../../../shared/assetMetadata.mjs'
import { normalizeDexAccountAddress } from '../dexAccountAddress'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Box, Info, Search } from 'lucide-vue-next'
import { fetchToken, type BlockHeaderInfo, type RecentBlocksResponse } from '../api'
import { formatBlockReward } from '../blockReward'
import { detailRouteHref, navigateToDetail } from '../detailRoutes'
import { subscribe, unsubscribe } from '../useWebSocket'

const props = defineProps<{
  nodes: string[]
  defaultNode: string
  predefinedTx?: string
  predefinedAddress?: string
}>()

const { t, locale } = useI18n()
const searchQuery = ref('')
const searchError = ref('')
let searchRequest: AbortController | undefined
watch([searchQuery, () => props.defaultNode], () => { searchRequest?.abort(); searchError.value = '' }, { flush: 'sync' })
onUnmounted(() => searchRequest?.abort())
const recentBlocks = ref<BlockHeaderInfo[]>([])
const loadingRecentBlocks = ref(false)
const recentBlocksError = ref(false)
const numberFormat = computed(() => new Intl.NumberFormat(locale.value))
const timeFormat = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'medium' }))

watch(() => props.defaultNode, (node, previous) => {
  recentBlocks.value = []
  recentBlocksError.value = false
  loadingRecentBlocks.value = Boolean(node)
  if (node) subscribe('recent_blocks', { node, count: 100 }, onRecentBlocksPush)
  else if (previous) unsubscribe('recent_blocks', onRecentBlocksPush)
}, { immediate: true })

watch(() => props.predefinedTx, (txId) => {
  if (txId) {
    searchQuery.value = txId
    handleSearch()
  }
}, { immediate: true })

watch(() => props.predefinedAddress, (address) => {
  if (address) {
    searchQuery.value = address
    handleSearch()
  }
}, { immediate: true })

onUnmounted(() => unsubscribe('recent_blocks', onRecentBlocksPush))

function onRecentBlocksPush(data?: RecentBlocksResponse | null) {
  loadingRecentBlocks.value = false
  recentBlocksError.value = !data || Boolean(data.error)
  if (data && !data.error) recentBlocks.value = data.blocks || []
}

function formatBlockTime(timestamp?: number): string {
  if (!timestamp) return '—'
  const ms = timestamp < 1_000_000_000_000 ? timestamp * 1000 : timestamp
  const date = new Date(ms)
  return Number.isNaN(date.getTime()) ? '—' : timeFormat.value.format(date)
}

function shortenIdentifier(value: string): string {
  return value.length > 26 ? value.slice(0, 14) + '…' + value.slice(-8) : value
}

                                                                           
async function handleSearch() {
  searchRequest?.abort()
  const query = searchQuery.value.trim()
  if (!query || !props.defaultNode) return
  const asset = /^asset:\s*(.*)$/i.exec(query)
  if (asset && isAssetID(asset[1])) return navigateToDetail('asset', asset[1])
  const source = /^(eth|bnb|base|arb|trx|btc):(.*)$/i.exec(query)
  if (source) {
    const controller = new AbortController()
    searchRequest = controller
    try {
      const result = await fetchToken(props.defaultNode, { native_chain: source[1], native_contract: source[2].trim() }, { signal: controller.signal })
      if (controller.signal.aborted) return
      if (!isAssetID(result?.token?.address)) throw new Error()
      navigateToDetail('asset', result.token.address)
    } catch {
      if (!controller.signal.aborted) searchError.value = locale.value === 'en' ? 'No registered asset found for this network and contract.' : '未找到该网络和合约登记的资产。'
    }
    return
  }
  const tx = /^tx:\s*(0x[0-9a-f]{64})$/i.exec(query)
  if (tx) return navigateToDetail('tx', tx[1].toLowerCase())
  if (builtinAssetForAddress(query)) return navigateToDetail('asset', query)
  const account = normalizeDexAccountAddress(query)
  const hex = query.replace(/^0x/i, '')
  if (account) navigateToDetail('address', account)
  else if (/^\d+$/.test(query) || /^block-/i.test(query)) navigateToDetail('block', query)
  else if (/^(bc1|tb1)[0-9a-z]{10,}$/i.test(query)) navigateToDetail('address', query)
  else if (/^[0-9a-f]{64}$/i.test(hex)) navigateToDetail('tx', '0x' + hex.toLowerCase())
  else navigateToDetail('address', query)
}
</script>

<template>
  <div class="explorer-view">
    <form class="block-search" role="search" @submit.prevent="handleSearch">
      <Search :size="18" aria-hidden="true" />
      <input v-model="searchQuery" type="search" :placeholder="t('search.placeholder.smart')" :aria-label="t('search.placeholder.smart')" />
      <button class="search-btn" type="submit">{{ t('search.searchBtn') }}</button>
    </form>
    <p v-if="searchError" role="alert">{{ searchError }}</p>

    <section class="blocks-dashboard" aria-labelledby="recent-blocks-title" :aria-busy="loadingRecentBlocks">
      <header class="blocks-header">
        <div class="blocks-heading">
          <span class="blocks-icon"><Box :size="21" aria-hidden="true" /></span>
          <div>
            <h2 id="recent-blocks-title">{{ t('search.recentBlocks') }}</h2>
            <p>{{ t('search.recentBlocksSubtitle') }}</p>
          </div>
        </div>
        <span v-if="recentBlocks.length" class="block-count">{{ t('search.recentBlockCount', recentBlocks.length) }}</span>
      </header>

      <p v-if="loadingRecentBlocks || recentBlocksError || !recentBlocks.length" class="blocks-state" role="status">
        {{ t(loadingRecentBlocks ? 'search.loading' : recentBlocksError ? 'search.failed' : 'search.noHistory') }}
      </p>

      <template v-if="recentBlocks.length">
        <div class="block-columns" aria-hidden="true">
          <span>{{ t('search.height') }}</span>
          <span>{{ t('search.blockHash') }}</span>
          <span>{{ t('search.miner') }}</span>
          <span class="number-cell">{{ t('search.txCount') }}</span>
          <span class="number-cell reward-label" :title="t('search.rewardTip')">{{ t('search.reward') }} <Info :size="13" /></span>
        </div>
        <ol class="block-list" role="list">
          <li
            v-for="block in recentBlocks"
            :key="block.height"
            class="block-row"
            @click="navigateToDetail('block', String(block.height))"
          >
            <div class="block-identity">
              <a class="block-height" :href="detailRouteHref('block', String(block.height))" @click.stop>#{{ numberFormat.format(block.height) }}</a>
              <span class="block-time" :title="t('search.time')">{{ formatBlockTime(block.timestamp) }}</span>
            </div>
            <div class="block-identifiers">
              <span class="cell-label">{{ t('search.blockHash') }}</span>
              <a
                v-if="block.block_hash"
                class="block-hash truncate-id"
                :href="detailRouteHref('block', block.block_hash)"
                :title="block.block_hash"
                :aria-label="block.block_hash"
                @click.stop
              >{{ shortenIdentifier(block.block_hash) }}</a>
              <span v-else>—</span>
              <div class="fingerprint" :title="block.state_root || undefined">
                <span>{{ t('search.fingerprint') }}</span>
                <code class="truncate-id">{{ block.state_root ? shortenIdentifier(block.state_root) : '—' }}</code>
              </div>
            </div>
            <div class="miner-cell">
              <span class="cell-label">{{ t('search.miner') }}</span>
              <a
                v-if="block.miner"
                class="truncate-id"
                :href="detailRouteHref('address', block.miner)"
                :title="block.miner"
                :aria-label="block.miner"
                @click.stop
              >{{ shortenIdentifier(block.miner) }}</a>
              <span v-else>—</span>
            </div>
            <div class="number-cell tx-cell">
              <span class="cell-label">{{ t('search.txCount') }}</span>
              <span>{{ block.tx_count == null ? '—' : numberFormat.format(block.tx_count) }}</span>
            </div>
            <div class="number-cell reward-cell">
              <span class="cell-label" :title="t('search.rewardTip')">{{ t('search.reward') }}</span>
              <span class="reward-val">{{ formatBlockReward(block) }} <span class="reward-unit">FB</span></span>
            </div>
          </li>
        </ol>
      </template>
    </section>
  </div>
</template>

<style scoped>
.explorer-view {
  --muted: #94a3b8;
  --line: rgba(148, 163, 184, 0.15);
  --number-font: 'JetBrains Mono', ui-monospace, monospace;
  display: flex;
  flex-direction: column;
  gap: 18px;
  width: 100%;
  min-width: 0;
  max-width: 1280px;
  margin-inline: auto;
}

.block-search {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 5px 5px 5px 14px;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: #0b1221;
  color: var(--muted);
}

.block-search:focus-within { border-color: #818cf8; }
.block-search svg { flex: none; }
.block-search input {
  flex: 1;
  min-width: 0;
  padding-block: 8px;
  outline: none;
  font-size: 0.875rem;
  color: #f1f5f9;
}
.block-search input::placeholder { color: var(--muted); }

.search-btn {
  flex: none;
  padding: 8px 15px;
  border-radius: 8px;
  background: #4f46e5;
  color: #fff;
  font-size: 0.875rem;
  font-weight: 600;
  cursor: pointer;
}

.search-btn:hover { background: #4338ca; }

.blocks-dashboard {
  --row-columns: minmax(9.5rem, 1fr) minmax(0, 1.55fr) minmax(0, 1fr) minmax(4.25rem, 0.45fr) minmax(7.5rem, 0.7fr);
  --row-padding: clamp(12px, 2vw, 24px);
  min-width: 0;
  border: 1px solid var(--line);
  border-radius: 16px;
  overflow: hidden;
  background: #0b1221;
}

.blocks-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 18px var(--row-padding);
  background: linear-gradient(110deg, rgba(99, 102, 241, 0.12), transparent 62%);
}

.blocks-heading { display: flex; min-width: 0; align-items: center; gap: 12px; }
.blocks-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 42px;
  height: 42px;
  border: 1px solid rgba(129, 140, 248, 0.25);
  border-radius: 11px;
  background: rgba(129, 140, 248, 0.12);
  color: #a5b4fc;
}
.blocks-heading h2 { font-size: 1.15rem; font-weight: 650; line-height: 1.25; color: #f8fafc; }
.blocks-heading p { margin-top: 3px; color: var(--muted); font-size: 0.78rem; }
.block-count {
  padding: 4px 10px;
  border: 1px solid var(--line);
  border-radius: 999px;
  color: #cbd5e1;
  font-size: 0.75rem;
  white-space: nowrap;
}

.block-list { margin: 0; padding: 0; list-style: none; }
.block-columns, .block-row {
  display: grid;
  grid-template-columns: var(--row-columns);
  align-items: center;
  gap: clamp(12px, 1.6vw, 24px);
  padding-inline: var(--row-padding);
  border-top: 1px solid var(--line);
}

.block-columns {
  padding-block: 10px;
  background: #10192a;
  color: var(--muted);
  font-size: 0.75rem;
  font-weight: 600;
}

.block-row {
  padding-block: 12px;
  color: #cbd5e1;
  font-size: 0.875rem;
  cursor: pointer;
}

.block-row:hover, .block-row:focus-within { background: #111b30; }
.block-row > div { min-width: 0; }
.block-row a { border-radius: 3px; }
.block-row a:hover { text-decoration: underline; text-underline-offset: 3px; }
.block-row a:focus-visible, .search-btn:focus-visible { outline: 2px solid #a5b4fc; outline-offset: 3px; }
.block-height { color: #a5b4fc; font-size: 0.95rem; font-weight: 700; overflow-wrap: anywhere; }
.block-time { display: block; margin-top: 3px; font-size: 0.75rem; color: var(--muted); }
.block-hash, .miner-cell a { color: #c7d2fe; }

.truncate-id {
  display: block;
  width: fit-content;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--number-font);
  font-size: 0.75rem;
}

.fingerprint {
  display: flex;
  align-items: baseline;
  gap: 6px;
  margin-top: 3px;
  color: var(--muted);
  font-size: 0.7rem;
}
.fingerprint span { flex: none; }
.fingerprint code { min-width: 0; font-size: inherit; }
.number-cell { text-align: right; }
.tx-cell, .block-height, .reward-val { font-variant-numeric: tabular-nums; }
.reward-label { display: flex; justify-content: flex-end; align-items: center; gap: 5px; }
.reward-val { color: #fbbf24; font-family: var(--number-font); font-weight: 600; overflow-wrap: anywhere; }
.reward-unit { color: #fcd78a; font-size: 0.72em; }
.cell-label {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

.blocks-state {
  padding: 36px var(--row-padding);
  border-top: 1px solid var(--line);
  color: var(--muted);
  text-align: center;
  font-size: 0.875rem;
}

@media (max-width: 780px) {
  .block-columns { display: none; }
  .block-row {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    grid-template-areas: 'identity reward' 'identifiers identifiers' 'miner tx';
    gap: 10px 12px;
  }
  .block-identity { grid-area: identity; }
  .block-identifiers { grid-area: identifiers; }
  .miner-cell { grid-area: miner; }
  .tx-cell { grid-area: tx; }
  .reward-cell { grid-area: reward; }
  .cell-label {
    position: static;
    display: block;
    width: auto;
    height: auto;
    margin-bottom: 2px;
    overflow: visible;
    clip-path: none;
    white-space: normal;
    color: var(--muted);
    font-size: 0.7rem;
    font-weight: 500;
  }
}

@media (max-width: 360px) {
  .blocks-icon { display: none; }
}
</style>
