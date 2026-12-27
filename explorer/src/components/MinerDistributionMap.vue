<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Globe2 } from 'lucide-vue-next'
import type { MinerDistribution } from '../minerLifecycle'
                                                                                        
import world from '../assets/miner-world.json'

const props = defineProps<{ distribution: MinerDistribution | null; loading: boolean }>()
const { locale } = useI18n()
const en = computed(() => locale.value === 'en')
const labels = computed(() => typeof Intl.DisplayNames === 'function'
  ? new Intl.DisplayNames(en.value ? 'en' : 'zh-CN', { type: 'region' }) : undefined)
const regionName = (code: string) => labels.value?.of(code) || code
type CityPoint = { id: string; city: string; count: number; x: number; y: number; maxCityCount: number }
const markerKey = (p: CityPoint) => `${p.id}/${Math.round(p.x / 2)}/${Math.round(p.y / 2)}`
const selection = shallowRef<string | CityPoint>('')
const cities = computed(() => {
                                                                           
  const { scale, tx, ty, lonCompression, latScale } = world.projection
  const radians = Math.PI / 180
  return (props.distribution?.cities ?? []).map(city => {
    const phi = city.lat * radians
    return {
      city: city.city, count: city.count, id: city.country_code,
      maxCityCount: city.count,
      x: tx + scale * city.lon * radians * (1 - lonCompression * phi * phi),
      y: ty - scale * latScale * phi,
    }
  }).filter(p => p.x >= 0 && p.x <= 1000 && p.y >= 0 && p.y <= world.height)
})
                                                                                   
const markers = computed(() => {
  const groups = new Map<string, CityPoint[]>()
  for (const p of cities.value) {
    const key = markerKey(p)
    const group = groups.get(key)
    if (group) group.push(p)
    else groups.set(key, [p])
  }
  return Array.from(groups.values(), group => {
    const first = group[0]!
    if (group.length === 1) return first
    const names = group.slice(0, 2).map(p => p.city).join(' · ')
                                                                                             
    let count = 0
    let maxCityCount = 0
    for (const p of group) {
      count += p.count
      maxCityCount = Math.max(maxCityCount, p.count)
    }
    return {
      ...first, city: group.length > 2 ? `${names} +${group.length - 2}` : names,
      count, maxCityCount,
    }
  })
})
                                                                                    
const pulseBands = [
  { minMs: 3600, maxMs: 4400, slots: 16 },
  { minMs: 2500, maxMs: 3000, slots: 8 },
  { minMs: 1800, maxMs: 2200, slots: 8 },
] as const
const maxPulseGroups = pulseBands.reduce((total, band) => total + band.slots, 0)
const pulseGroups = computed(() => {
  const groups = new Map<string, {
    id: string
    entries: { key: string; index: number; point: CityPoint }[]
    style: { animationDuration: string; animationDelay: string }
  }>()
  markers.value.forEach((point, index) => {
    const key = markerKey(point)
    let hash = 2166136261
    for (let i = 0; i < key.length; i++) hash = Math.imul(hash ^ key.charCodeAt(i), 16777619)
    const tier = Math.min(point.maxCityCount, pulseBands.length) - 1
    const { minMs, maxMs, slots } = pulseBands[tier]!
    const seed = markers.value.length <= maxPulseGroups
      ? hash >>> 0
      : Math.imul((hash >>> 0) % slots, 0x9e3779b1) >>> 0
    const id = `${tier}/${seed}`
    let group = groups.get(id)
    if (!group) {
      const duration = minMs + seed % (maxMs - minMs + 1)
      const delay = 1 + Math.floor(seed / 2 ** 32 * (duration - 1))
      group = { id, entries: [], style: { animationDuration: `${duration}ms`, animationDelay: `-${delay}ms` } }
      groups.set(id, group)
    }
    group.entries.push({ key, index, point })
  })
  return Array.from(groups.values())
})
const cityRanking = computed(() => [...cities.value].sort((a, b) =>
  b.count - a.count || a.city.localeCompare(b.city) || a.id.localeCompare(b.id)))
const activeCity = computed(() => typeof selection.value === 'string' ? undefined : selection.value)
const selected = computed(() => typeof selection.value === 'string' ? selection.value : selection.value.id)
watch(() => props.distribution, () => { selection.value = '' })
const countries = computed(() => props.distribution?.countries ?? {})
const regionCount = computed(() => Object.keys(countries.value).length)
const active = computed(() => activeCity.value || (selected.value && world.regions.find(r => r.id === selected.value)))
const points = computed(() => world.regions.filter(r => r.small && countries.value[r.id]))
const quantity = (n: number) => en.value ? `${n} ${n === 1 ? 'miner' : 'miners'}` : `${n} 名矿工`

function selectPoint(event: Event) {
  const { city, region } = (event.target as SVGElement).dataset
  selection.value = city === undefined ? region || '' : markers.value[Number(city)] ?? ''
}
</script>

<template>
  <section class="geo-panel" data-testid="miner-distribution" :aria-busy="loading" @keydown.esc="selection = ''">
    <header class="geo-heading">
      <div class="geo-title">
        <Globe2 :size="17" aria-hidden="true" />
        <h2>{{ en ? 'Miner distribution' : '矿工地理分布' }}</h2>
        <span v-if="distribution">{{ en ? `${regionCount} countries and regions` : `${regionCount} 个国家和地区` }}</span>
      </div>
      <span v-if="cities.length" class="city-key">{{ en ? 'City (estimated)' : '城市位置（估算）' }}</span>
    </header>
    <template v-if="distribution">
      <div class="geo-content">
        <div class="geo-plot">
          <div class="geo-canvas">
            <svg :viewBox="`0 0 1000 ${world.height}`" role="img" :aria-label="en ? 'Miner counts by region and approximate city locations' : '全网各地区矿工数及城市估算位置'"
              @pointerover="selectPoint" @click="selectPoint" @pointerleave="selection = ''">
              <path v-for="r in world.regions" :key="r.id" :d="r.d" :data-region="r.id" fill="#cdd6e3"
                :class="{ highlighted: selected && selected === r.id }" />
              <circle v-for="r in points" :key="r.id" class="region-dot" :cx="r.x" :cy="r.y" r="5.5" :data-region="r.id"
                fill="transparent" :class="{ highlighted: !activeCity && selected === r.id }" />
              <g v-if="markers.length" v-memo="[markers]" class="city-markers">
                <g v-for="group in pulseGroups" :key="group.id" class="city-phase" :style="group.style">
                  <circle v-for="{ key, index, point } in group.entries" :key="key" class="city-dot" :data-city="index"
                    :cx="point.x" :cy="point.y" r="4.5"
                    vector-effect="non-scaling-stroke" />
                </g>
              </g>
              <circle v-if="activeCity" class="city-ring" :cx="activeCity.x" :cy="activeCity.y" r="8" />
            </svg>
            <div v-if="active" role="tooltip" class="geo-tip" :class="{ below: active.y < world.height * 0.3 }"
              :style="{ left: Math.max(25, Math.min(75, active.x / 10)) + '%', top: active.y / world.height * 100 + '%' }">
              <strong v-if="activeCity">{{ activeCity.city }}</strong>
              {{ regionName(active.id) }} · {{ quantity(activeCity?.count ?? countries[active.id] ?? 0) }}
            </div>
          </div>
        </div>
        <div v-if="cities.length" class="geo-ranking">
          <div class="city-heading" aria-hidden="true">
            <span>{{ en ? 'City' : '城市' }}</span>
            <span>{{ en ? 'Miners' : '矿工数' }}</span>
          </div>
          <div class="city-list" role="group" :aria-label="en ? 'Miners per city' : '各城市矿工数'">
            <button v-for="(p, i) in cityRanking" :key="i" v-memo="[p, selection === p]" type="button" :class="{ current: selection === p }"
              @pointerenter="selection = p" @pointerleave="selection = ''" @focus="selection = p"
              @blur="selection = ''" @click="selection = p">
              <span>{{ p.city }}</span><strong>{{ p.count }}</strong>
            </button>
          </div>
        </div>
        <span v-else class="geo-empty">{{ distribution.total ? (en ? 'No city locations available' : '暂无可定位的城市') : (en ? 'No miners' : '暂无矿工') }}</span>
      </div>
      <footer>
        <span>{{ en ? 'All miners' : '全网矿工' }} {{ distribution.total }}
          <template v-if="distribution.unknown"> · {{ en ? 'Unlocated' : '未定位' }} {{ distribution.unknown }}</template>
          · #{{ distribution.observed_height }}</span>
        <span>{{ en ? 'IP locations estimated by' : 'IP 位置估算来自' }} <a href="https://db-ip.com/" target="_blank" rel="noopener noreferrer">DB-IP</a></span>
      </footer>
    </template>
    <div v-else class="geo-empty" role="status">{{ loading ? (en ? 'Loading map…' : '正在加载地图…') : (en ? 'Distribution unavailable' : '分布数据暂不可用') }}</div>
  </section>
</template>

<style scoped>
.geo-panel{background:#0b1427;border:1px solid #213048;border-radius:16px;overflow:hidden;color:#e2e8f0}
.geo-heading,.geo-title,footer{display:flex;align-items:center}
.geo-heading,footer{justify-content:space-between;gap:10px;flex-wrap:wrap;padding:16px 22px}
.geo-title{gap:9px;color:#8bbcff;flex-wrap:wrap}
.geo-title svg{width:17px;height:17px;flex:none}
.geo-title h2{font-size:15px;line-height:1.4;font-weight:600;margin:0;color:#eef4ff}
.geo-title span,.city-key,footer,.geo-empty{font-size:12px;color:#99abc4}
.geo-title span{margin-left:5px}
.city-key{display:inline-flex;align-items:center;gap:6px}
.city-key::before{content:'';width:7px;height:7px;border-radius:50%;background:#ffb33b;border:1px solid #fff1d1}
.geo-content{display:grid;grid-template-columns:minmax(0,1fr) minmax(245px,26%);align-items:center;margin:0 22px;gap:24px}
.geo-plot{padding:4px 0}
.geo-canvas{position:relative;width:100%;max-width:770px;margin:auto}
.geo-canvas svg{display:block;width:100%;height:auto;overflow:visible}
path{stroke:#20314c;stroke-width:.75;stroke-linejoin:round;cursor:crosshair}
.region-dot{cursor:crosshair}
.highlighted{stroke:white;stroke-width:2}
.city-phase{fill:#ffb33b}
@keyframes city-pulse{
  0%,100%{fill:#ffcc48}
  50%{fill:#b84306}
}
@media(prefers-reduced-motion:no-preference){
  .city-phase{animation-name:city-pulse;animation-timing-function:ease-in-out;animation-iteration-count:infinite}
}
.city-dot{stroke:#10192a;stroke-width:1.2px;shape-rendering:geometricPrecision;cursor:pointer}
.city-ring{fill:none;stroke:#ffcb67;stroke-width:2.5;pointer-events:none}
.geo-tip{position:absolute;transform:translate(-50%,calc(-100% - 9px));max-width:50%;box-sizing:border-box;overflow-wrap:anywhere;pointer-events:none;padding:7px 10px;border-radius:6px;background:#030918ed;border:1px solid #759ada;color:white;font:12px/1.4 var(--font-main,sans-serif);text-align:center;width:max-content}
.geo-tip.below{transform:translate(-50%,9px)}
.geo-tip strong{display:block;color:#ffcd7b}
.geo-ranking{min-width:0;padding-left:20px;border-left:1px solid #25334c}
.city-heading{display:flex;justify-content:space-between;padding:8px 12px 10px 8px;margin-bottom:5px;border-bottom:1px solid #25334c;color:#99abc4;font-size:12px}
.city-list{display:grid;gap:3px;max-height:308px;overflow:auto;scrollbar-width:thin;scrollbar-color:#465976 transparent}
.city-list button{display:grid;min-width:0;grid-template-columns:minmax(0,1fr) auto;gap:10px;padding:8px;align-items:center;background:none;border:none;border-radius:6px;text-align:left;color:#cfdbed;font-size:13px;cursor:pointer}
.city-list span{overflow-wrap:anywhere}
.city-list button.current,.city-list button:focus-visible{background:#182c4a;color:white}
.city-list strong{font-variant-numeric:tabular-nums;text-align:right;font-weight:600}
.geo-empty{text-align:center;padding:16px}
footer{padding-top:12px;padding-bottom:14px;font-variant-numeric:tabular-nums}
footer a{color:#9bc6ff;text-decoration:none}
footer a:hover{text-decoration:underline}
@media(max-width:900px){
  .geo-panel{border-radius:11px}
  .geo-heading,footer{padding:11px 13px;gap:6px}
  .geo-title{gap:6px}
  .geo-title h2{font-size:13px}
  .geo-title span,.city-key,footer{font-size:11px}
  .city-key{gap:4px}
  .geo-content{grid-template-columns:1fr;margin:0 12px;gap:8px}
  .geo-ranking{padding:6px 0 0;border-left:0;border-top:1px solid #22324d}
  .city-heading{display:none}
  .city-list{grid-template-columns:repeat(2,minmax(0,1fr));gap:0 14px;max-height:145px;padding-right:4px}
  .city-list button{gap:6px;padding:6px;font-size:11px}
  .city-list span{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .geo-tip{font-size:11px;padding:4px 6px}
  path{stroke-width:1.15}
  .region-dot{r:8px}
  .city-dot{r:5px}
  .city-ring{r:10px}
}
@media(max-width:600px){
  .city-dot{r:6.5px}
}
</style>
