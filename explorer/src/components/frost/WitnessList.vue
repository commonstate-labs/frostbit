<script setup lang="ts">
import { FB_ASSET_ID } from '../../../../shared/assetMetadata.mjs'
import { ref, onMounted, onUnmounted, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Search, Users } from 'lucide-vue-next'
import type { WitnessInfo } from '../../types'
import { subscribe, unsubscribe } from '../../useWebSocket'
import { fmtAmt } from '../../utils'

const props = defineProps<{
  node: string
}>()
const { t } = useI18n()

const witnesses = ref<WitnessInfo[]>([])
const searchAddr = ref('')

function onPush(data: any) {
  if (Array.isArray(data)) witnesses.value = data as WitnessInfo[]
}

function loadWitnesses() {
  if (!props.node) { unsubscribe('witness_list', onPush); witnesses.value = []; return }
  subscribe('witness_list', { node: props.node }, onPush)
}

watch(() => props.node, loadWitnesses)
onMounted(loadWitnesses)
onUnmounted(() => unsubscribe('witness_list', onPush))

function addRaw(a: string, b?: string): string {
  const left = /^\d+$/.test(a || '') ? BigInt(a) : 0n
  const right = b && /^\d+$/.test(b) ? BigInt(b) : 0n
  return (left + right).toString()
}

function formatStake(amount?: string): string {
  return fmtAmt(amount || '0', FB_ASSET_ID)
}

function getStatusClass(status: string): string {
  if (!status) return ''
  const s = status.toUpperCase()
  if (s.includes('ACTIVE')) return 'active'
  if (s.includes('CANDIDATE')) return 'candidate'
  if (s.includes('EXITING') || s.includes('UNSTAKING')) return 'exiting'
  if (s.includes('SLASHED')) return 'slashed'
  return ''
}

function getStatusLabel(status: string): string {
  if (!status) return 'Unknown'
  return status.replace('WITNESS_', '').replace(/_/g, ' ')
}

const stats = computed(() => ({
  total: witnesses.value.length,
  active: witnesses.value.filter(w => String(w.status || '').includes('ACTIVE')).length,
  candidates: witnesses.value.filter(w => String(w.status || '').includes('CANDIDATE')).length,
  totalStake: witnesses.value.reduce((sum, w) => addRaw(sum, w.stake_amount), '0')
}))

const searchResult = computed<WitnessInfo | null | false>(() => {
  const q = searchAddr.value.trim().toLowerCase()
  if (!q) return null
  return witnesses.value.find(w => w.address.toLowerCase() === q || w.address.toLowerCase().includes(q)) || false
})
</script>

<template>
  <section class="witness-list-dashboard" :aria-label="t('witnessRegistry.title')">
    <div class="registry-bar">
      <h2 class="registry-title">
        <Users :size="18" aria-hidden="true" />
        {{ t('witnessRegistry.title') }}
      </h2>
      <dl class="registry-stats">
        <div><dt>{{ t('witnessRegistry.totalWitnesses') }}</dt><dd>{{ stats.total }}</dd></div>
        <div><dt>{{ t('witnessRegistry.active') }}</dt><dd class="active-value">{{ stats.active }}</dd></div>
        <div><dt>{{ t('witnessRegistry.candidates') }}</dt><dd>{{ stats.candidates }}</dd></div>
        <div>
          <dt>{{ t('witnessRegistry.totalStaked') }}</dt>
          <dd>{{ formatStake(stats.totalStake) }} <span class="unit">FB</span></dd>
        </div>
      </dl>
      <label class="registry-search">
        <Search :size="15" aria-hidden="true" />
        <input v-model="searchAddr" type="search" spellcheck="false" autocomplete="off"
          :aria-label="t('witnessRegistry.subtitle')" :placeholder="t('witnessRegistry.searchPlaceholder')" />
      </label>
    </div>

    <div v-if="searchAddr.trim()" class="search-result" role="status">
      <template v-if="searchResult">
        <span class="result-address">{{ searchResult.address }}</span>
        <span :class="['status-pill', getStatusClass(searchResult.status)]">{{ getStatusLabel(searchResult.status) }}</span>
        <dl class="result-fields">
          <div><dt>{{ t('witnessRegistry.stake') }}</dt><dd>{{ formatStake(searchResult.stake_amount) }} FB</dd></div>
          <div>
            <dt>{{ t('witnessRegistry.passFail') }}</dt>
            <dd><span class="active-value">{{ searchResult.pass_count || 0 }}</span> / <span class="fail-value">{{ searchResult.fail_count || 0 }}</span></dd>
          </div>
          <div><dt>{{ t('witnessMiner.activeCases') }}</dt><dd>{{ searchResult.active_case_count ?? '—' }}</dd></div>
          <div>
            <dt>{{ t('witnessMiner.reservedStake') }}</dt>
            <dd>{{ searchResult.reserved_stake_amount == null ? '—' : formatStake(searchResult.reserved_stake_amount) + ' FB' }}</dd>
          </div>
        </dl>
      </template>
      <span v-else>{{ t('witnessRegistry.notRegistered') }}</span>
    </div>
  </section>
</template>

<style scoped>
.witness-list-dashboard {
  container-type: inline-size;
  min-width: 0;
  border: 1px solid #243042;
  border-radius: 10px;
  background: #0b1321;
  color: #e2e8f0;
}

.registry-bar {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) minmax(180px, 24%);
  align-items: center;
  gap: 18px;
  padding: 9px 14px;
}

.registry-title, .registry-search, .registry-stats, .result-fields, .result-fields > div {
  display: flex;
  align-items: center;
}

.registry-title { gap: 8px; margin: 0; font-size: 0.94rem; font-weight: 650; }
.registry-title svg { flex: none; color: #a5b4fc; }
.registry-stats { flex-wrap: wrap; row-gap: 4px; margin: 0; }
.registry-stats > div { padding: 0 12px; border-left: 1px solid #293446; }
.registry-stats dt, .result-fields dt { color: #a2aec2; font-size: 0.75rem; line-height: 1.25; }
.registry-stats dd, .result-fields dd { margin: 0; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.registry-stats dd { margin-top: 2px; font-size: 0.94rem; line-height: 1.15; font-weight: 650; }
.unit { color: #a2aec2; font-size: 0.72rem; }
.active-value { color: #6ee7b7; }
.fail-value { color: #fda4af; }

.registry-search {
  gap: 7px;
  min-width: 0;
  padding: 0 9px;
  border: 1px solid #334155;
  border-radius: 6px;
  background: #080f1a;
  color: #94a3b8;
  cursor: text;
}
.registry-search:focus-within { outline: 2px solid #818cf8; outline-offset: 1px; }
.registry-search svg { flex: none; }
.registry-search input {
  width: 100%;
  min-width: 0;
  height: 32px;
  background: transparent;
  border: 0;
  outline: none;
  color: #e2e8f0;
  font: inherit;
  font-size: 0.78rem;
}
.registry-search input::placeholder { color: #94a3b8; }

.search-result {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
  padding: 8px 14px;
  border-top: 1px solid #243042;
  color: #cbd5e1;
  font-size: 0.78rem;
}
.result-address { min-width: 0; overflow-wrap: anywhere; color: #c7d2fe; font-family: var(--font-mono); }
.result-fields { flex-wrap: wrap; gap: 6px 16px; margin: 0; }
.result-fields > div { gap: 6px; }
.status-pill { border-radius: 4px; padding: 2px 6px; font-size: 0.71rem; font-weight: 650; }
.status-pill.active { background: #11342e; color: #6ee7b7; }
.status-pill.candidate { background: #392d19; color: #fcd34d; }
.status-pill.exiting { background: #242a47; color: #c7d2fe; }
.status-pill.slashed { background: #3c222a; color: #fda4af; }

@container (max-width: 840px) {
  .registry-bar { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 8px; }
  .registry-search { grid-column: 2; grid-row: 1; }
  .registry-stats { grid-column: 1 / -1; grid-row: 2; }
  .registry-stats > div:first-child { padding-left: 0; border-left: 0; }
}

@container (max-width: 640px) {
  .registry-bar { padding: 7px 10px; gap: 6px; grid-template-columns: minmax(0, 1fr) minmax(0, 1.2fr); }
  .registry-title { font-size: 0.86rem; gap: 6px; }
  .registry-stats {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 1px;
    background: #293446;
    border: 1px solid #293446;
    border-radius: 8px;
    overflow: hidden;
  }
  .registry-stats > div { padding: 5px 8px; border-left: 0; background: #0d1626; }
  .registry-stats > div:first-child { padding-left: 8px; }
  .registry-stats > div:last-child { padding-right: 8px; }
  .registry-stats dt { font-size: 0.66rem; }
  .registry-stats dd { margin-top: 1px; font-size: 0.84rem; }
  .registry-search { padding: 0 7px; }
  .registry-search input { height: 34px; font-size: 16px; }
  .search-result { padding: 7px 10px; gap: 4px 8px; font-size: 0.74rem; }
}
</style>
