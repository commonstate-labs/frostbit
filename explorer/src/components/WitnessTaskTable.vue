<script setup lang="ts">
import { computed, ref, watch, onUnmounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { fetchWitnessHistory, fetchWitnessHistoryDetail } from '../api'
import { baseHttp } from '../explorerStore'
import { assetDisplayLabel, formatAssetAmount, resolveAssetAddress } from '../assetMetadata'
import { detailRouteHref } from '../detailRoutes'
import WitnessPassEvidenceCard from './WitnessPassEvidenceCard.vue'
import type { WitnessHistoryPage, WitnessHistoryRow, WitnessRequest } from '../types'

const props = defineProps<{ node: string; owner: string; height: number; refresh: number }>()
const { locale } = useI18n()
const zh = computed(() => locale.value === 'zh')
const word = (cn: string, en: string) => zh.value ? cn : en
const roleNames: Record<string, [string, string]> = { witness: ['普通见证','Witness'], arbitrator: ['仲裁','Arbitrator'], court: ['终审','Final court'] }
const stageNames: Record<string, [string, string]> = { pending: ['待抽签','Selection'], witness: ['见证投票','Witness voting'], publicity: ['公示期','Publicity'], arbitration: ['仲裁中','Arbitration'], court: ['终审中','Final court'], finalized: ['已通过','Finalized'], rejected: ['已拒绝','Rejected'], shelved: ['已搁置','Shelved'] }
const mineNames: Record<string, [string, string]> = { todo: ['待我投票','To vote'], voted: ['本轮已投','Voted this round'], waiting: ['等待进展','Waiting'], closed: ['已结案','Closed'] }
const label = (names: Record<string, [string,string]>, value: string) => names[value]?.[zh.value ? 0 : 1] || value
const tab = ref('todo')
const role = ref(''), stage = ref(''), chain = ref(''), mine = ref(''), search = ref(''), draftSearch = ref('')
const limit = ref(20)
const cursors = ref([''])
const pageIndex = ref(0)
const page = ref<WitnessHistoryPage | null>(null)
const loading = ref(false), error = ref('')
const loadedHeight = ref(0)
let controller: AbortController | undefined
let sequence = 0
const selected = ref<WitnessHistoryRow | null>(null)
const detail = ref<WitnessRequest | null>(null)
const detailLoading = ref(false), detailError = ref('')
const closeButton = ref<HTMLButtonElement>()
let detailController: AbortController | undefined
let returnFocus: HTMLElement | null = null

async function load(index = pageIndex.value, cursor = cursors.value[index] || '') {
  controller?.abort()
  const current = ++sequence
  controller = new AbortController()
  if (!props.owner || !props.node || tab.value === 'rewards') return
  loading.value = true; error.value = ''
  try {
    const result = await fetchWitnessHistory(props.node, props.owner, { role: role.value, stage: stage.value, chain: chain.value, mine: tab.value === 'todo' ? 'todo' : mine.value, search: search.value, limit: limit.value, cursor }, controller.signal)
    if (current !== sequence) return
    page.value = result; pageIndex.value = index; cursors.value[index] = cursor
    cursors.value = cursors.value.slice(0, index + 1)
    loadedHeight.value = props.height
  } catch (cause) { if (current === sequence && !controller.signal.aborted) error.value = cause instanceof Error ? cause.message : String(cause) }
  finally { if (current === sequence) loading.value = false }
}
function reset() { page.value = null; pageIndex.value = 0; cursors.value = ['']; void load(0, '') }
function submitSearch() { const value = draftSearch.value.trim(); if (search.value === value) reset(); else search.value = value }
function clearFilters() { const changed = !!(role.value || stage.value || chain.value || mine.value || search.value); role.value = ''; stage.value = ''; chain.value = ''; mine.value = ''; draftSearch.value = ''; search.value = ''; if (!changed) reset() }
function closeDetail() { detailController?.abort(); selected.value = null; detail.value = null; detailError.value = ''; detailLoading.value = false; returnFocus?.focus() }
async function openDetail(row: WitnessHistoryRow) {
  closeDetail(); returnFocus = document.activeElement as HTMLElement
  selected.value = row; detailLoading.value = true
  const ctrl = new AbortController(); detailController = ctrl
  await nextTick(); closeButton.value?.focus()
  try {
    const value = await fetchWitnessHistoryDetail(props.node, props.owner, row.request_id, ctrl.signal)
    if (!ctrl.signal.aborted) detail.value = value
  } catch (cause) { if (!ctrl.signal.aborted) detailError.value = cause instanceof Error ? cause.message : String(cause) }
  finally { if (!ctrl.signal.aborted) detailLoading.value = false }
}
function trapFocus(e: KeyboardEvent) {
  if (e.key !== 'Tab') return
  const targets = Array.from((e.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('button:not(:disabled),a[href],input,select,[tabindex="0"]'))
  const first = targets[0], last = targets[targets.length - 1]
  if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last?.focus() }
  else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first?.focus() }
}
watch([() => props.owner, () => props.node, baseHttp], () => { closeDetail(); reset() }, { immediate: true })
watch([tab, role, stage, chain, mine, limit, search], reset)
watch(() => props.refresh, () => { void load() })
watch(() => props.height, height => { if (page.value && loadedHeight.value === 0) loadedHeight.value = height })
onUnmounted(() => { sequence++; controller?.abort(); detailController?.abort() })
const short = (s: string) => s.length > 22 ? `${s.slice(0,12)}…${s.slice(-8)}` : s
const amount = (r: WitnessHistoryRow) => {
  const asset = resolveAssetAddress({ address: r.token_address, native_chain: r.native_chain, native_contract: r.native_contract })
  return `${formatAssetAmount(r.amount || '0', asset)} ${assetDisplayLabel(asset)}`
}
</script>

<template>
  <section class="workbench">
    <nav class="tabs" :aria-label="word('见证记录','Witness records')">
      <button v-for="(name, key) in { todo: word('待我处理','To do'), all: word('全部参与记录','Participation history'), rewards: word('收益明细','Reward credits') }" :key="key" :class="{ active: tab === key }" :aria-pressed="tab === key" @click="tab = key">{{ name }}</button>
    </nav>
    <div v-if="tab === 'rewards'" class="rewards"><slot name="rewards" /></div>
    <template v-else>
      <form class="filters" @submit.prevent="submitSearch">
        <label>{{ word('我的角色','My role') }}<select v-model="role"><option value="">{{ word('全部角色','All roles') }}</option><option v-for="(_, key) in roleNames" :key="key" :value="key">{{ label(roleNames,key) }}</option></select></label>
        <label>{{ word('当前阶段','Current stage') }}<select v-model="stage"><option value="">{{ word('全部阶段','All stages') }}</option><option v-for="(_, key) in stageNames" :key="key" :value="key">{{ label(stageNames,key) }}</option></select></label>
        <label>{{ word('外链','Chain') }}<select v-model="chain"><option value="">{{ word('全部链','All chains') }}</option><option v-for="c in ['btc','eth','bnb','base','arbitrum','trx']" :key="c" :value="c">{{ c.toUpperCase() }}</option></select></label>
        <label v-if="tab === 'all'">{{ word('我的进度','My progress') }}<select v-model="mine"><option value="">{{ word('全部进度','All progress') }}</option><option v-for="(_, key) in mineNames" :key="key" :value="key">{{ label(mineNames,key) }}</option></select></label>
        <label class="search">{{ word('精确查找','Exact lookup') }}<span><input v-model="draftSearch" maxlength="256" :placeholder="word('请求 ID / 外链交易哈希','Request ID / native transaction hash')" /><button type="submit">{{ word('查询','Search') }}</button></span></label>
        <button type="button" class="reset" @click="clearFilters">{{ word('重置','Reset') }}</button>
      </form>
      <div class="list-caption">
        <span>{{ word('按创建区块从新到旧 · 角色包含历史参与','Newest created first · roles include past participation') }}
          <span class="help" tabindex="0" :title="page?.coverage.partial ? word(`早期记录可能不完整；从 #${page.coverage.complete_from_height} 起连续记录。已保留的旧记录仍可查询。`, `Earlier history may be incomplete. Continuous recording starts at #${page.coverage.complete_from_height}; retained older records remain searchable.`) : word('包含已结案记录；筛选针对全部已保留历史。','Includes closed cases; filters search all retained history.')">?</span>
        </span>
        <button v-if="props.height > loadedHeight && loadedHeight > 0" class="update" @click="reset">{{ word('链上有新进展，刷新列表','New chain progress · refresh') }}</button>
      </div>
      <p v-if="page?.coverage.partial" class="coverage">{{ word(`早期历史不完整 · 连续记录起点 #${page.coverage.complete_from_height}`, `Earlier history incomplete · continuous from #${page.coverage.complete_from_height}`) }}</p>
      <div v-if="error" class="error" role="alert">{{ error }} <button @click="load()">{{ word('重试','Retry') }}</button><button @click="reset">{{ word('返回首页','First page') }}</button></div>
      <div class="table-wrap" :aria-busy="loading">
        <table>
          <thead><tr><th>{{ word('请求 / 创建区块','Request / created') }}</th><th>{{ word('金额 / 外链','Amount / chain') }}</th><th>{{ word('我的角色','My roles') }}</th><th>{{ word('当前阶段','Stage') }}</th><th>{{ word('我的进度','My progress') }}</th><th>{{ word('截止区块','Deadline') }}</th><th>{{ word('操作','Action') }}</th></tr></thead>
          <tbody>
            <tr v-for="row in page?.items || []" :key="row.request_id" class="history-row">
              <td class="wt-c-req" :data-label="word('请求 / 创建区块','Request / created')"><button class="text-button mono" :title="row.request_id" @click="openDetail(row)">{{ short(row.request_id) }}</button><small>#{{ row.create_height }}</small></td>
              <td class="wt-c-amt" :data-label="word('金额 / 外链','Amount / chain')"><strong>{{ amount(row) }}</strong><small>{{ row.native_chain.toUpperCase() }}</small></td>
              <td class="wt-c-roles" :data-label="word('我的角色','My roles')"><span v-for="r in row.roles" :key="r" class="badge role">{{ label(roleNames,r) }}</span></td>
              <td class="wt-c-stage" :data-label="word('当前阶段','Stage')"><span :class="['badge',row.stage]">{{ label(stageNames,row.stage) }}</span></td>
              <td class="wt-c-mine" :data-label="word('我的进度','My progress')">{{ label(mineNames,row.mine) }}</td><td class="mono wt-c-dl" :data-label="word('截止区块','Deadline')">{{ row.deadline_height ? `#${row.deadline_height}` : '—' }}</td>
              <td class="wt-c-act"><button class="open-detail" @click="openDetail(row)">{{ word('查看详情','Details') }}</button></td>
            </tr>
            <tr v-if="!page?.items.length"><td colspan="7" class="empty" role="status">{{ loading ? word('正在加载…','Loading…') : error ? word('记录暂时不可用','Records unavailable') : word('没有符合条件的记录','No matching records') }}</td></tr>
          </tbody>
        </table>
      </div>
      <footer class="pagination">
        <label>{{ word('每页','Per page') }} <select v-model="limit" :disabled="loading"><option :value="20">20</option><option :value="50">50</option><option :value="100">100</option></select></label>
        <span aria-live="polite">{{ word(`第 ${pageIndex + 1} 页 · 本页 ${page?.items.length || 0} 条`, `Page ${pageIndex + 1} · ${page?.items.length || 0} records`) }}</span>
        <div><button :disabled="loading || pageIndex === 0" @click="reset">{{ word('首页','First') }}</button><button :disabled="loading || pageIndex === 0" @click="load(pageIndex - 1)">{{ word('上一页','Previous') }}</button><button :disabled="loading || !page?.has_more" @click="load(pageIndex + 1, page?.next_cursor)">{{ word('下一页','Next') }}</button></div>
      </footer>
    </template>
    <div v-if="selected" class="drawer-backdrop" @click.self="closeDetail">
      <aside class="drawer" role="dialog" aria-modal="true" :aria-label="word('见证请求详情','Witness request details')" @keydown.esc="closeDetail" @keydown="trapFocus">
        <header><h3>{{ word('请求详情','Request details') }}</h3><button ref="closeButton" @click="closeDetail">{{ word('关闭','Close') }}</button></header>
        <p class="full-hash mono">{{ selected.request_id }}</p>
        <p><span v-for="r in selected.roles" :key="r" class="badge role">{{ label(roleNames,r) }}</span></p>
        <p v-if="detailLoading" role="status">{{ word('正在加载详情…','Loading details…') }}</p>
        <p v-if="detailError" role="alert" class="error">{{ detailError }} <button @click="openDetail(selected)">{{ word('重试','Retry') }}</button></p>
        <template v-if="detail">
          <dl><dt>{{ word('外链交易','Native transaction') }}</dt><dd class="full-hash mono">{{ detail.native_tx_hash }}</dd><dt>{{ word('接收人','Receiver') }}</dt><dd class="full-hash mono">{{ detail.receiver_address }}</dd><dt>{{ word('当前状态','Status') }}</dt><dd>{{ detail.status }} / {{ detail.arbitration_stage || '—' }}</dd><dt>{{ word('金额','Amount') }}</dt><dd>{{ amount(selected) }}</dd><dt>{{ word('轮次','Round') }}</dt><dd>{{ detail.ballot_round || detail.round || '—' }}</dd><dt>{{ word('本轮票数','Votes this round') }}</dt><dd>{{ (detail.arbitration_votes || detail.votes || []).length }}</dd><dt>{{ word('创建 / 结案区块','Created / finalized') }}</dt><dd>#{{ detail.create_height }} / {{ detail.finalize_height ? `#${detail.finalize_height}` : '—' }}</dd></dl>
          <WitnessPassEvidenceCard :request="detail" :current-height="props.height" compact />
          <a :href="detailRouteHref('recharge',detail.request_id,props.node)">{{ word('打开完整记录','Open full record') }}</a>
          <slot name="vote" :request="detail" />
        </template>
      </aside>
    </div>
  </section>
</template>

<style scoped>
.workbench{border:1px solid #263348;border-radius:14px;background:#0f1725;color:#dbe5f4;overflow:hidden}
.tabs{display:flex;gap:24px;padding:0 20px;border-bottom:1px solid #263348}
.tabs button{border:0;border-radius:0;background:none;padding:17px 0;color:#91a2ba;border-bottom:2px solid transparent}
.tabs button.active{color:#fbbf24;border-bottom-color:#fbbf24}
.filters{display:flex;flex-wrap:wrap;gap:12px;padding:18px 20px 12px;align-items:end}
label{font-size:12px;color:#92a4bb;display:flex;flex-direction:column;gap:7px}
.filters select{min-width:120px}
.search{flex:1;min-width:220px}
.search span{display:flex;gap:6px}
.search input{width:100%;min-width:100px}
select,input,button{font:inherit;color:inherit;background:#172236;border:1px solid #33445b;border-radius:7px;padding:8px 11px}
button{cursor:pointer;white-space:nowrap}
button:hover:not(:disabled){border-color:#bb933f;color:#fbbf24}
button:disabled{opacity:.4;cursor:not-allowed}
button:focus-visible,a:focus-visible,input:focus-visible,select:focus-visible{outline:2px solid #fbbf24;outline-offset:2px}
.reset{height:37px}
.list-caption{padding:0 20px 12px;display:flex;justify-content:space-between;align-items:center;gap:12px;color:#8496af;font-size:12px}
.help{display:inline-flex;width:16px;height:16px;border:1px solid #5d7191;border-radius:50%;align-items:center;justify-content:center;cursor:help}
.update{font-size:12px;border:0;background:transparent;color:#f0c66c;padding:0}
.table-wrap{overflow:auto;max-height:clamp(210px,calc(100dvh - 560px),620px);min-height:210px;border-top:1px solid #263348}
table{width:100%;border-collapse:collapse;text-align:left;font-size:13px;white-space:nowrap}
thead{position:sticky;top:0;background:#172236;z-index:1}
th{padding:12px 16px;color:#90a3be;font-weight:500}
td{height:44px;padding:6px 16px;border-bottom:1px solid #202d41}
tbody tr:hover{background:#152034}
small{display:block;color:#788ca8;font-size:11px;margin-top:5px}
strong{font-weight:500}
.mono{font-family:ui-monospace,monospace}
.text-button{border:0;background:transparent;padding:0;color:#dbe5f4}
.badge{display:inline-block;padding:4px 7px;border-radius:5px;background:#243049;font-size:11px;margin:2px 4px 2px 0}
.role{color:#bbcadf;background:#1b2a40}
.court,.arbitration{color:#c4b5fd;background:#332c50}
.finalized{color:#61d5b0;background:#173930}
.rejected{color:#f49b9b;background:#452b36}
.open-detail{font-size:12px;background:transparent}
.empty{text-align:center;height:180px;color:#8597b1}
.pagination{padding:13px 20px;display:flex;align-items:center;justify-content:space-between;gap:12px;font-size:12px}
.pagination label{flex-direction:row;align-items:center}
.pagination div{display:flex;gap:6px}
.pagination select{padding:6px}
.error,.coverage{margin:0;padding:12px 20px;color:#efba70;background:#302b23;font-size:13px}
.error{color:#f4a0a0;background:#352733}
.rewards{padding:0 20px 18px}
.drawer-backdrop{position:fixed;inset:0;background:#050a13a6;z-index:1000;display:flex;justify-content:flex-end}
.drawer{width:min(540px,100%);height:100%;overflow:auto;background:#121c2e;border-left:1px solid #34455c;padding:24px;box-sizing:border-box}
.drawer header{display:flex;justify-content:space-between;align-items:center}
.drawer h3{margin:0}
.full-hash{overflow-wrap:anywhere}
.drawer dl{display:grid;grid-template-columns:105px minmax(0,1fr);gap:18px 12px;font-size:13px;margin:26px 0}
.drawer dt{color:#8fa3bf}
.drawer dd{margin:0}
.drawer a{color:#9fc8ff}
.drawer :deep(.vote-actions){margin-top:24px}
.drawer :deep(.tx-result){overflow-wrap:anywhere}
@media (max-width: 768px) {
  .workbench { border-radius: 10px; }
  .tabs { gap: 14px; padding: 0 10px; overflow-x: auto; scrollbar-width: none; }
  .tabs::-webkit-scrollbar { display: none; }
  .tabs button { padding: 10px 0; font-size: 12px; flex-shrink: 0; }
  .filters { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 8px; padding: 8px 10px; align-items: end; }
  .filters label { min-width: 0; gap: 3px; font-size: 11px; }
  .filters .search { grid-column: 1 / -1; min-width: 0; }
  .filters select, .filters input { min-width: 0; width: 100%; font-size: 16px; min-height: 34px; padding: 5px 8px; box-sizing: border-box; }
  .filters .search button { min-height: 34px; padding: 5px 10px; font-size: 12px; }
  .reset { height: auto; min-height: 32px; grid-column: 1 / -1; padding: 5px 10px; font-size: 12px; }
  .list-caption { flex-wrap: wrap; padding: 0 10px 8px; font-size: 11px; gap: 6px; }
  .table-wrap { max-height: none; min-height: 0; overflow: visible; padding: 8px 10px; }
  table, tbody { display: block; width: 100%; white-space: normal; }
  thead {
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
  tbody { display: flex; flex-direction: column; gap: 6px; }
  tr.history-row {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 5px 8px;
    padding: 8px 10px;
    border: 1px solid #263348;
    border-radius: 9px;
    background: #121c2e;
  }
  tr:not(.history-row) { display: block; }
  tr.history-row td {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 1px;
    height: auto;
    padding: 0;
    border: 0;
    min-width: 0;
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  tr.history-row td[data-label]::before {
    content: attr(data-label);
    font-size: 9.5px;
    font-weight: 700;
    color: #64748b;
  }
  .wt-c-req { order: 1; }
  .wt-c-stage { order: 2; align-items: flex-end !important; }
  .wt-c-amt { order: 3; }
  .wt-c-dl { order: 4; align-items: flex-end !important; }
  .wt-c-roles { order: 5; flex-direction: row !important; flex-wrap: wrap; gap: 2px 4px !important; }
  .wt-c-roles::before { flex-basis: 100%; }
  .wt-c-mine { order: 6; align-items: flex-end !important; }
  .wt-c-act { order: 7; grid-column: 1 / -1; padding-top: 5px !important; border-top: 1px solid #202d41 !important; }
  .wt-c-act .open-detail { width: 100%; padding: 6px 10px; text-align: center; }
  small { margin-top: 1px; font-size: 10px; }
  .empty { display: block; height: auto; padding: 20px 10px; border: 0; }
  .pagination { flex-wrap: wrap; padding: 8px 10px; gap: 6px; }
  .pagination select { font-size: 16px; min-height: 32px; }
  .rewards { padding: 0 10px 10px; }
  .drawer { padding: 12px; }
  .drawer dl { grid-template-columns: 88px minmax(0, 1fr); gap: 8px 10px; margin: 12px 0; font-size: 12px; }
  .drawer :deep(.vote-actions) { margin-top: 12px; }
}

</style>
