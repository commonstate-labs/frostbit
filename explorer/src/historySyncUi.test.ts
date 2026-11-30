import { describe, expect, it } from 'vitest'
import { historyCoverageNotice, historySyncNotice, isCurrentClosedPositionResponse, orderHistoryNotice } from './historySyncUi'

describe('partial history coverage', () => {
  const ready = { enabled: true, state: 'ready', gap_count: 1, last_gap_start: 292, last_gap_end: 292 }

  it('discloses a retained prefix independently from internal gaps and the page coverage window', () => {
    const prefix = { enabled: true, state: 'ready', base_height: 180 }
    expect(historySyncNotice(prefix, 'zh', 180)).toBe('仅保留从 #180 起的历史。')
    expect(historySyncNotice({ ...ready, base_height: 180 }, 'en', 293))
      .toBe('Only history from block #180 onward is retained. History is incomplete at #292. Continuous coverage starts at block #293. Earlier records may be missing.')
    expect(historySyncNotice({ ...prefix, base_height: 1 }, 'zh')).toBe('')
    expect(historySyncNotice(undefined, 'en', 180)).toBe(historyCoverageNotice(180, 'en'))
  })

  it('keeps recorded gaps visible after indexing later blocks', () => {
    expect(historySyncNotice(ready, 'zh')).toBe('区块 #292 的历史记录不完整。')
    expect(historySyncNotice({ ...ready, gap_count: 3, last_gap_start: 480, last_gap_end: 500 }, 'en'))
      .toBe('History has 3 gaps, most recently #480–#500.')
    expect(historySyncNotice({ ...ready, last_gap_end: 0 }, 'zh')).toBe('历史有 1 段缺口。')
    expect(historySyncNotice({ ...ready, state: 'syncing', chain_height: 900, indexed_height: 500 }, 'en'))
      .toContain('History is incomplete at #292. History indexed through #500')
  })

  it('distinguishes historical gaps from live orders awaiting verification', () => {
    expect(orderHistoryNotice({ history_sync: ready }, 'en')).toBe('History is incomplete at #292.')
    expect(orderHistoryNotice({ history_sync: ready, open_orders_unverified: true }, 'en')).toContain('Cancellation is unavailable')
    expect(orderHistoryNotice({ partial: true }, 'zh')).toContain('仅显示可查到的委托')
    expect(orderHistoryNotice({ node_orders_unavailable: true }, 'zh')).toContain('节点委托暂不可用')
    expect(orderHistoryNotice({}, 'en')).toBe('')
  })
})

describe('closed-position history freshness', () => {
  it('retains the coverage boundary after catching up and ignores incomplete metadata', () => {
    expect(historyCoverageNotice(181, 'zh')).toContain('#181')
    expect(historyCoverageNotice(181, 'en')).toContain('Earlier records may be missing')
    for (const value of [undefined, 0, 1, -1, Infinity]) expect(historyCoverageNotice(value, 'en')).toBe('')
  })
  it.each(['pending', 'syncing', 'blocked'])('describes %s without displaying internal errors', state => {
    const status = { enabled: true, state, indexed_height: 598, chain_height: 620,
      error: 'private implementation detail', active_source: 'https://private.example' }
    expect(historySyncNotice(status, 'zh')).toBe('历史已索引至 #598，链高度 #620；恢复中')
    expect(historySyncNotice(status, 'en')).toBe('History indexed through #598; chain #620; recovering')
  })

  it('identifies the first missing height and clears the warning after recovery', () => {
    const status = { enabled: true, state: 'blocked', indexed_height: 598, chain_height: 620, gap_height: 599 }
    expect(historySyncNotice(status, 'zh')).toBe('历史已索引至 #598，链高度 #620；缺口 #599，恢复中')
    expect(historySyncNotice(status, 'en')).toBe('History indexed through #598; chain #620; gap at #599; recovering')
    expect(historySyncNotice({ ...status, state: 'ready', indexed_height: 620 }, 'zh')).toBe('')
  })

  it.each([undefined, null, {}, { enabled: false, state: 'blocked' }, { enabled: true, state: 'ready' }])(
    'accepts old or disabled backends without a warning: %j', status => {
      expect(historySyncNotice(status, 'zh')).toBe('')
    },
  )

  it('does not mistake absent or malformed heights for zero', () => {
    expect(historySyncNotice({ enabled: true, state: 'pending' }, 'en')).toBe('History indexed through #—; chain #—; recovering')
    expect(historySyncNotice({ enabled: true, state: 'syncing', indexed_height: -1, chain_height: '<script>' }, 'zh'))
      .toBe('历史已索引至 #—，链高度 #—；恢复中')
  })
})

describe('closed-position response context', () => {
  const request = { id: 'request-2', owner: 'alice', source: 'node-a' }

  it('accepts matching live updates including history-only changes', () => {
    expect(isCurrentClosedPositionResponse(request, 'request-2', { owner: 'alice', source: 'node-a' })).toBe(true)
  })

  it.each([
    ['old request', 'request-1', { owner: 'alice', source: 'node-a' }],
    ['old owner', 'request-2', { owner: 'bob', source: 'node-a' }],
    ['old source', 'request-2', { owner: 'alice', source: 'node-b' }],
    ['logout', 'request-2', null],
  ])('rejects %s before rows or history status can change', (_, responseID, context) => {
    expect(isCurrentClosedPositionResponse(request, responseID, context as { owner: string; source: string } | null)).toBe(false)
  })

  it('rejects a response after unsubscribe', () => {
    expect(isCurrentClosedPositionResponse(null, 'request-2', { owner: 'alice', source: 'node-a' })).toBe(false)
  })
})
