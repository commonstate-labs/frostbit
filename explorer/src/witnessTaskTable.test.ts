// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import WitnessTaskTable from './components/WitnessTaskTable.vue'
import type { WitnessHistoryPage, WitnessHistoryRow } from './types'

const mocks = vi.hoisted(() => ({ page: vi.fn(), detail: vi.fn() }))
vi.mock('./api', () => ({ fetchWitnessHistory: mocks.page, fetchWitnessHistoryDetail: mocks.detail }))
vi.mock('./assetMetadata', () => ({ resolveAssetAddress: () => 'FB', assetDisplayLabel: () => 'FB', formatAssetAmount: (value: string) => `${value} FB` }))
let app: App<Element> | undefined
let root: HTMLDivElement
const props = reactive({ node: 'node', owner: 'alice', height: 200, refresh: 0 })
function row(i: number): WitnessHistoryRow { return { owner: props.owner, request_id: `case-${i}`, native_chain: 'eth', native_tx_hash: `native-${i}`, token_address: 'FB', amount: '10', create_height: i, finalize_height: 0, roles: ['witness','court'], stage: 'court', mine: 'todo', deadline_height: 250 } }
function page(items: WitnessHistoryRow[], next = ''): WitnessHistoryPage { return { items, next_cursor: next, has_more: !!next, coverage: { version: 1, partial: false, complete_from_height: 1, generation: 1 } } }
async function flush() { for (let i=0;i<8;i++){ await Promise.resolve(); await nextTick() } }
function button(text: string) { const b = Array.from(root.querySelectorAll('button')).find(b => b.textContent?.trim() === text); if (!b) throw new Error(`Missing ${text}`); return b }
async function mount() { root = document.createElement('div'); document.body.appendChild(root); app = createApp({ render: () => h(WitnessTaskTable, props) }); app.use(createI18n({ legacy: false, locale: 'zh' })); app.mount(root); await flush() }
beforeEach(() => { Object.assign(props,{ node:'node',owner:'alice',height:200,refresh:0 }); mocks.page.mockReset(); mocks.detail.mockReset(); mocks.page.mockResolvedValue(page([row(1)])); mocks.detail.mockResolvedValue({ request_id:'case-1',native_tx_hash:'native-1',receiver_address:'receiver',status:'RECHARGE_ARBITRATION',ballot_round:'9007199254740993' }) })
afterEach(() => { app?.unmount(); root?.remove() })

describe('production witness history table', () => {
  it('pages beyond 100 records without accumulating rows and supports previous/first', async () => {
    mocks.page.mockImplementation((_n,_o,f) => { const offset=Number(f.cursor||0); return Promise.resolve(page(Array.from({length: Math.min(20,121-offset)},(_,i)=>row(offset+i)),offset+20<121?String(offset+20):'')) })
    await mount()
    for(let i=0;i<6;i++){ button('下一页').click(); await flush() }
    expect(root.querySelectorAll('.history-row')).toHaveLength(1); expect(root.textContent).toContain('case-120'); expect(button('下一页').disabled).toBe(true)
    button('上一页').click(); await flush(); expect(root.querySelectorAll('.history-row')).toHaveLength(20); expect(root.textContent).toContain('第 6 页')
    button('首页').click(); await flush(); expect(root.textContent).toContain('第 1 页'); expect(root.textContent).not.toContain('case-120')
  })
  it('sends combined filters to server and resets the cursor on changes', async () => {
    mocks.page.mockResolvedValue(page([row(1)],'next'))
    await mount(); button('全部参与记录').click(); await flush(); button('下一页').click(); await flush()
    const selects = root.querySelectorAll<HTMLSelectElement>('.filters select')
    for(const [index,value] of [[0,'witness'],[1,'court'],[2,'eth'],[3,'voted']] as const){ selects[index]!.value=value; selects[index]!.dispatchEvent(new Event('change')); await flush() }
    const input=root.querySelector('input')!;input.value='native-1';input.dispatchEvent(new Event('input'));button('查询').click(); await flush()
    expect(mocks.page).toHaveBeenLastCalledWith('node','alice',expect.objectContaining({role:'witness',stage:'court',chain:'eth',mine:'voted',search:'native-1',cursor:''}),expect.any(AbortSignal))
    expect(root.textContent).toContain('第 1 页')
  })
  it('keeps the current page on new blocks and reports incomplete history honestly', async () => {
    const p=page([row(1)],'next');p.coverage.partial=true;p.coverage.complete_from_height=600;mocks.page.mockResolvedValue(p)
    await mount();button('下一页').click();await flush();const calls=mocks.page.mock.calls.length
    props.height=201;await flush();expect(mocks.page).toHaveBeenCalledTimes(calls);expect(root.textContent).toContain('第 2 页');expect(root.textContent).toContain('连续记录起点 #600')
    button('链上有新进展，刷新列表').click();await flush();expect(root.textContent).toContain('第 1 页')
  })
  it('clears old account rows and ignores a late history response', async () => {
    let resolve!: (p: WitnessHistoryPage) => void
    mocks.page.mockImplementationOnce(()=>new Promise(r=>{resolve=r})).mockResolvedValue(page([row(2)]))
    await mount();const signal=mocks.page.mock.calls[0]![3] as AbortSignal
    props.owner='bob';await flush();expect(signal.aborted).toBe(true);resolve(page([row(999)]));await flush()
    expect(root.textContent).toContain('case-2');expect(root.textContent).not.toContain('case-999')
  })
  it('distinguishes errors and empty results, and retries the same page', async () => {
    mocks.page.mockRejectedValueOnce(new Error('index rebuilding')).mockResolvedValue(page([]))
    await mount();expect(root.querySelector('[role="alert"]')?.textContent).toContain('index rebuilding');expect(root.textContent).not.toContain('没有符合条件的记录')
    button('重试').click();await flush();expect(root.textContent).toContain('没有符合条件的记录')
  })
  it('opens retained detail lazily with exact ballot precision and clears it on account changes', async () => {
    await mount();expect(mocks.detail).not.toHaveBeenCalled();button('查看详情').click();await flush()
    expect(mocks.detail).toHaveBeenCalledExactlyOnceWith('node','alice','case-1',expect.any(AbortSignal))
    expect(root.querySelector('[role="dialog"]')?.textContent).toContain('9007199254740993')
    expect(document.activeElement?.textContent).toBe('关闭')
    props.owner='bob';await flush();expect(root.querySelector('[role="dialog"]')).toBeNull()
  })

  it('renders WitnessPassEvidenceCard cleanly without i18n messages, showing heights, hashes, depth badge, voter fold, and safe copy', async () => {
    const rechargeHash = '0x' + 'a'.repeat(64)
    const referenceHash = '0x' + 'b'.repeat(64)
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    mocks.detail.mockResolvedValue({
      request_id: 'case-1',
      native_chain: 'eth',
      native_tx_hash: 'native-1',
      receiver_address: 'receiver',
      status: 'RECHARGE_ARBITRATION',
      ballot_round: '9007199254740993',
      original_votes: ['0x1111111111111111111111111111111111111111', '0x2222222222222222222222222222222222222222', '0x3333333333333333333333333333333333333333', '0x4444444444444444444444444444444444444444'].map(addr => ({
        request_id: 'case-1',
        witness_address: addr,
        vote_type: 0,
        status: 'VOTE_PASS',
        recharge_block_height: '20000000',
        recharge_block_hash: rechargeHash,
        reference_block_height: '20000063',
        reference_block_hash: referenceHash,
      })),
    })

    await mount()
    button('查看详情').click()
    await flush()

    const card = root.querySelector('[data-testid="witness-pass-evidence"]') as HTMLElement
    expect(card).not.toBeNull()
    expect(card.textContent).toContain('原见证 PASS 外链证据')
    expect(card.textContent).not.toContain('witness.passEvidence.')
    expect(card.textContent).toContain('4 票一致')
    expect(card.textContent).toContain('ETH · 目标 K=64')
    expect(card.textContent).toContain('埋深 64 ≥ K=64')
    expect(card.textContent).toContain('#20000000')
    expect(card.textContent).toContain('#20000063')
    expect(card.querySelector(`[title="${rechargeHash}"]`)).not.toBeNull()
    expect(card.querySelector(`[title="${referenceHash}"]`)).not.toBeNull()

                                               
    expect(card.querySelectorAll('.pe-voter')).toHaveLength(3)
    const toggle = card.querySelector<HTMLButtonElement>('.pe-toggle')!
    expect(toggle.textContent?.trim()).toBe('+1 展开')
    toggle.click()
    await flush()
    expect(card.querySelectorAll('.pe-voter')).toHaveLength(4)
    expect(toggle.textContent?.trim()).toBe('收起')

                                                                
    const copyBtn = card.querySelector<HTMLButtonElement>('[data-copy-field="rechargeBlockHash"]')!
    copyBtn.click()
    await flush()
    expect(writeText).toHaveBeenCalledExactlyOnceWith(rechargeHash)
    expect(copyBtn.textContent?.trim()).toBe('已复制')
  })

  it('distinguishes multi-reference alignment (green, no conflict border) from real evidence conflict (warn)', async () => {
    const rcHash = '11'.repeat(32)
    const refHash1 = '22'.repeat(32)
    const refHash2 = '33'.repeat(32)
    const multiRefDetail = {
      request_id: 'btc-multi-ref', native_chain: 'btc', native_tx_hash: 'aa'.repeat(32), token_address: 'BTC',
      amount: '100000', receiver_address: '0xreceiver', status: 'RECHARGE_ARBITRATION', arbitration_stage: 'ARBITRATION_ORDINARY',
      create_height: 10, ballot_round: '1',
      original_votes: [
        { request_id: 'btc-multi-ref', witness_address: '0xw1', vote_type: 0, status: 'VOTE_PASS', recharge_block_height: '100', recharge_block_hash: rcHash, reference_block_height: '101', reference_block_hash: refHash1 },
        { request_id: 'btc-multi-ref', witness_address: '0xw2', vote_type: 0, status: 'VOTE_PASS', recharge_block_height: '100', recharge_block_hash: rcHash, reference_block_height: '102', reference_block_hash: refHash2 },
      ],
    }
    const conflictDetail = {
      ...multiRefDetail,
      request_id: 'btc-conflict',
      original_votes: [
        { request_id: 'btc-conflict', witness_address: '0xw1', vote_type: 0, status: 'VOTE_PASS', recharge_block_height: '100', recharge_block_hash: rcHash, reference_block_height: '101', reference_block_hash: refHash1 },
        { request_id: 'btc-conflict', witness_address: '0xw2', vote_type: 0, status: 'VOTE_PASS', recharge_block_height: '100', recharge_block_hash: rcHash, reference_block_height: '101', reference_block_hash: refHash2 },
      ],
    }

    mocks.page.mockResolvedValue(page([
      { ...row(1), request_id: 'btc-multi-ref', native_chain: 'btc', native_tx_hash: 'aa'.repeat(32) },
      { ...row(2), request_id: 'btc-conflict', native_chain: 'btc', native_tx_hash: 'aa'.repeat(32) },
    ]))
    mocks.detail
      .mockResolvedValueOnce(multiRefDetail)
      .mockResolvedValueOnce(conflictDetail)

    await mount()

    const buttons = root.querySelectorAll<HTMLButtonElement>('.open-detail')
    buttons[0].click()
    await flush()
    let card = root.querySelector('[data-testid="witness-pass-evidence"]') as HTMLElement
    expect(card.querySelector('.pe-header .pe-pill.ok')?.textContent?.trim()).toBe('充值块一致 · 2 个参考块')
    expect(card.querySelector('.pe-header .pe-pill.warn')).toBeNull()
    expect(card.querySelectorAll('.pe-group.conflict')).toHaveLength(0)
    expect(card.querySelectorAll('.pe-group')).toHaveLength(2)

    buttons[1].click()
    await flush()
    card = root.querySelector('[data-testid="witness-pass-evidence"]') as HTMLElement
    expect(card.querySelector('.pe-header .pe-pill.warn')?.textContent?.trim()).toBe('证据冲突 / 异常')
    expect(card.querySelector('.pe-header .pe-pill.ok')).toBeNull()
    expect(card.querySelectorAll('.pe-group.conflict')).toHaveLength(2)
  })
})
