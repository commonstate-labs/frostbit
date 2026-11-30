import { isMatchingFuturePositionRequest } from './futuresUi'

export interface ClosedPositionRequestContext {
  id: string
  owner: string
  source: string
}

                                                                              
export function isCurrentClosedPositionResponse(
  request: ClosedPositionRequestContext | null,
  responseID: unknown,
  context: { owner: string; source: string } | null,
): boolean {
  return Boolean(request && context && request.owner === context.owner && request.source === context.source
    && isMatchingFuturePositionRequest(request.id, responseID))
}

function heightLabel(value: unknown): string {
  if (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0) return String(value)
  if (typeof value === 'string' && /^\d+$/.test(value)) return value
  return '—'
}

export function historyCoverageNotice(completeFromHeight: unknown, locale: string): string {
  if (typeof completeFromHeight !== 'number' || !Number.isSafeInteger(completeFromHeight) || completeFromHeight <= 1) return ''
  return locale === 'zh' ? `从 #${completeFromHeight} 起连续收录，此前的记录可能不完整。`
    : `Continuous coverage starts at block #${completeFromHeight}. Earlier records may be missing.`
}

function recordedGaps(status: Record<string, unknown>, locale: string): string {
  const count = Number(status.gap_count)
  if (!Number.isSafeInteger(count) || count <= 0) return ''
  const start = heightLabel(status.last_gap_start)
  const end = heightLabel(status.last_gap_end)
  const range = Number(start) > 0 && Number(end) >= Number(start)
    ? (start === end ? `#${start}` : `#${start}–#${end}`) : ''
  if (count === 1 && range) return locale === 'zh' ? `区块 ${range} 的历史记录不完整。` : `History is incomplete at ${range}.`
  return locale === 'zh' ? `历史有 ${count} 段缺口${range ? `，最近一段为 ${range}` : ''}。`
    : `History has ${count} ${count === 1 ? 'gap' : 'gaps'}${range ? `, most recently ${range}` : ''}.`
}

                                                                                  
export function historySyncNotice(value: unknown, locale: string, completeFromHeight?: unknown): string {
  const continuous = historyCoverageNotice(completeFromHeight, locale)
  if (!value || typeof value !== 'object') return continuous
  const status = value as Record<string, unknown>
  if (status.enabled !== true) return continuous
  const base = status.base_height
  const hasBase = typeof base === 'number' && Number.isSafeInteger(base) && base > 1
  const retained = hasBase
    ? (locale === 'zh' ? `仅保留从 #${base} 起的历史。` : `Only history from block #${base} onward is retained.`) : ''
  const coverage = [retained, recordedGaps(status, locale)]
  if (!hasBase || (typeof completeFromHeight === 'number' && completeFromHeight > base)) coverage.push(continuous)
  if (!['pending', 'syncing', 'blocked'].includes(String(status.state))) return coverage.filter(Boolean).join(' ')
  const indexed = heightLabel(status.indexed_height)
  const chain = heightLabel(status.chain_height)
  const gap = heightLabel(status.gap_height)
  const hasGap = status.state === 'blocked' && gap !== '—' && gap !== '0'
  const progress = locale === 'zh' ? `历史已索引至 #${indexed}，链高度 #${chain}；${hasGap ? `缺口 #${gap}，` : ''}恢复中`
    : `History indexed through #${indexed}; chain #${chain}; ${hasGap ? `gap at #${gap}; ` : ''}recovering`
  return [...coverage, progress].filter(Boolean).join(' ')
}

export interface OrderHistoryCoverage {
  history_sync?: unknown
  partial?: boolean
  open_orders_unverified?: boolean
  node_orders_unavailable?: boolean
}

export function orderHistoryNotice(coverage: OrderHistoryCoverage, locale: string): string {
  const zh = locale === 'zh'
  const history = historySyncNotice(coverage.history_sync, locale)
  const open = coverage.open_orders_unverified
    ? (zh ? '挂单状态待核实，暂不可撤单。' : 'Open order status is unverified. Cancellation is unavailable.')
    : coverage.node_orders_unavailable ? (zh ? '节点委托暂不可用。' : 'Node orders are temporarily unavailable.') : ''
  if (history || open) return [history, open].filter(Boolean).join(' ')
  return coverage.partial ? (zh ? '目前仅显示可查到的委托。' : 'Only available orders are shown.') : ''
}
