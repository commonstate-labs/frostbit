// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import zh from './locales/zh'
import en from './locales/en'
import { wallet } from './walletStore'
import CampaignsPanel from './components/CampaignsPanel.vue'

vi.mock('./walletStore', async () => {
  const { reactive } = await import('vue')
  return { wallet: reactive({ connected: false, address: '' }) }
})
import {
  buildCampaignHash,
  formatBpsShare,
  formatRawTokenAmount,
  normalizeCampaignAddress,
  parseCampaignRoute,
  shortDexAddress,
} from './campaigns'

const ALICE = '0x' + '1'.repeat(40)
const BOB = '0x' + '2'.repeat(40)
const mockWallet = wallet as unknown as { connected: boolean; address: string }

async function flush() {
  await Promise.resolve()
  await nextTick()
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
}

describe('campaigns helpers & deep-link routing', () => {
  it('parses and builds #campaigns deep-link hashes safely', () => {
    expect(parseCampaignRoute('#campaigns')).toEqual({ isCampaigns: true, campaignId: '' })
    expect(parseCampaignRoute('#campaigns/maker-s1')).toEqual({ isCampaigns: true, campaignId: 'maker-s1' })
    expect(parseCampaignRoute('#campaigns/../bad')).toEqual({ isCampaigns: true, campaignId: '' })
    expect(parseCampaignRoute('#trading')).toEqual({ isCampaigns: false, campaignId: '' })
    expect(buildCampaignHash()).toBe('/campaigns')
    expect(buildCampaignHash('maker-s1')).toBe('/campaigns/maker-s1')
    expect(buildCampaignHash('BAD/ID')).toBe('/campaigns')
  })

  it('formats raw BigInt token amounts, bps share, and dex addresses accurately', () => {
    expect(formatRawTokenAmount('100000000000', 8)).toBe('1,000')
    expect(formatRawTokenAmount('123456789', 8, 4)).toBe('1.2345')
    expect(formatRawTokenAmount('0', 8)).toBe('0')
    expect(formatBpsShare(7500)).toBe('75.00%')
    expect(formatBpsShare(0)).toBe('0%')
    expect(normalizeCampaignAddress('  ' + ALICE.toUpperCase() + '  ')).toBe(ALICE)
    expect(normalizeCampaignAddress('0x123')).toBe('')
    expect(shortDexAddress(ALICE)).toBe('0x111111…111111')
  })

  it('keeps zh and en campaigns i18n keys aligned and free of internal scheme labels', () => {
    const collect = (obj: Record<string, any>, prefix = ''): string[] =>
      Object.entries(obj).flatMap(([k, v]) =>
        v && typeof v === 'object' ? collect(v, `${prefix}${k}.`) : [`${prefix}${k}`],
      ).sort()
    expect(collect(zh.campaigns)).toEqual(collect(en.campaigns))
    expect(zh.nav.campaigns).toBeTruthy()
    expect(en.nav.campaigns).toBeTruthy()
    const allCopy = JSON.stringify({ zh: zh.campaigns, en: en.campaigns })
    expect(allCopy).not.toMatch(/方案\s*B|Scheme\s*B|原子分账/i)
  })
})

describe('CampaignsPanel component', () => {
  const originalFetch = globalThis.fetch
  let app: App | undefined
  let root: HTMLElement | undefined

  beforeEach(() => {
    history.replaceState(null, '', '/campaigns')
    mockWallet.connected = false
    mockWallet.address = ''
  })

  afterEach(() => {
    app?.unmount()
    root?.remove()
    app = undefined
    root = undefined
    mockWallet.connected = false
    mockWallet.address = ''
    globalThis.fetch = originalFetch
    vi.restoreAllMocks()
  })

  it('hides manual address input, reacts to connected wallet, opens glossary popover, and switches campaigns', async () => {
    const navigated: string[] = []
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/api/campaigns')) {
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          campaigns: [
            {
              id: 'protocol-maker-rebates',
              type: 'protocol_rebate',
              status: 'permanent',
              title_zh: '挂单交易赚返佣',
              title_en: 'Earn Rebates on Limit Orders',
              summary_zh: '挂单成交免手续费并倒贴奖励',
              summary_en: '0% fee plus instant rebate on resting fills',
              cta_route: '#trading',
              reward_token: 'FB',
              reward_decimals: 8,
              epoch_count: 0,
            },
            {
              id: 'maker-s1',
              type: 'maker_incentive',
              status: 'active',
              title_zh: '挂单深度周榜',
              title_en: 'Weekly Depth Pool',
              summary_zh: '每周瓜分固定 FB 奖池',
              summary_en: 'Weekly FB pool',
              cta_route: '#trading',
              reward_token: 'FB',
              reward_decimals: 8,
              epoch_count: 1,
              current_epoch: {
                epoch_id: '2026-W48',
                status: 'live',
                total_pool_raw: '100000000000',
                distributed_raw: '100000000000',
                unallocated_raw: '0',
                dust_remainder_raw: '0',
                total_gas_rebate_raw: '0',
                snapshot_count: 500,
                participant_count: 2,
              },
            },
          ],
        }), { status: 200 })
      }
      if (url.includes('/api/user/activity')) {
        return new Response(JSON.stringify({
          address: ALICE,
          total: 1,
          has_more: false,
          items: [{
            key: 'k1',
            record: { kind: 'spot_trade_maker_rebate', height: 20, tx_id: '0x' + 'a'.repeat(64), amount: '40000', token: '0x0000000000000000000000000000000000000000000000000000000000000001' },
          }],
        }), { status: 200 })
      }
      if (url.includes('/api/campaigns/leaderboard')) {
        const hasAddr = url.includes(ALICE)
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          campaign_id: 'maker-s1',
          epoch: {
            epoch_id: '2026-W48',
            status: 'live',
            total_pool_raw: '100000000000',
            distributed_raw: '100000000000',
            unallocated_raw: '0',
            dust_remainder_raw: '0',
            total_gas_rebate_raw: '0',
            snapshot_count: 500,
            participant_count: 2,
            markets: [{ pair: 'BTC_ETH.USDT', market_type: 'SPOT', max_spread: '0.005', decay_exponent: 2, min_order_notional: '50' }],
          },
          epochs: [{ epoch_id: '2026-W48', status: 'live', total_pool_raw: '100000000000', participant_count: 2 }],
          items: [
            { rank: 1, owner: ALICE, book_score: '750', maker_volume: '30000', score_share_bps: 7500, book_payout_raw: '60000000000', volume_payout_raw: '15000000000', total_payout_raw: '75000000000', gas_rebate_raw: '0' },
            { rank: 2, owner: BOB, book_score: '250', maker_volume: '10000', score_share_bps: 2500, book_payout_raw: '20000000000', volume_payout_raw: '5000000000', total_payout_raw: '25000000000', gas_rebate_raw: '0' },
          ],
          total: 2,
          has_more: false,
          lookup: hasAddr ? {
            address: ALICE,
            found: true,
            row: { rank: 1, owner: ALICE, book_score: '750', maker_volume: '30000', score_share_bps: 7500, book_payout_raw: '60000000000', volume_payout_raw: '15000000000', total_payout_raw: '75000000000', gas_rebate_raw: '0' },
          } : undefined,
        }), { status: 200 })
      }
      if (url.includes('/api/campaigns/address')) {
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          address: ALICE,
          entries: [],
          settled_totals: [{ reward_token: '0x0000000000000000000000000000000000000000000000000000000000000001', reward_decimals: 8, total_payout_raw: '50000000000', gas_rebate_raw: '0', epochs_count: 1 }],
        }), { status: 200 })
      }
      return new Response('{}', { status: 404 })
    }) as any

    root = document.createElement('div')
    document.body.append(root)
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })
    app = createApp({
      render: () => h(CampaignsPanel, {
        node: '192.168.1.34:6001',
        onNavigateTab: (tab: string) => navigated.push(tab),
      }),
    })
    app.use(i18n)
    app.mount(root)
    await flush()

                                                                         
    expect(root.querySelector('.lookup-input')).toBeNull()
    expect(root.textContent).toContain('连接钱包后')
    expect(root.textContent).not.toMatch(/方案\s*B|原子分账/)

                                                          
    root.querySelector<HTMLButtonElement>('.glossary-btn')!.click()
    await flush()
    expect(root.querySelector('.glossary-pop')).not.toBeNull()
    expect(root.textContent).toContain('挂单（Maker）与 吃单（Taker）')
    root.querySelector<HTMLButtonElement>('.glossary-docs-btn')!.click()
    await flush()
    expect(navigated).toContain('docs_center')
    expect(root.querySelector('.glossary-pop')).toBeNull()

                                                                  
    mockWallet.address = ALICE
    mockWallet.connected = true
    await flush()
    expect(root.textContent).toContain('#20')

                                                                                         
    const cards = root.querySelectorAll<HTMLButtonElement>('.camp-card')
    expect(cards.length).toBe(2)
    expect(root.querySelector('.camp-card-summary')).toBeNull()
    expect(cards[0].textContent).not.toContain('挂单成交免手续费并倒贴奖励')
    expect(cards[1].textContent).not.toContain('每周瓜分固定 FB 奖池')
    expect(root.querySelector('.detail-summary')?.textContent).toBe('挂单成交免手续费并倒贴奖励')
    cards[1].click()
    await flush()
    expect(root.querySelector('.detail-summary')?.textContent).toBe('每周瓜分固定 FB 奖池')
    expect(root.textContent).toContain('2026-W48')
    expect(root.textContent).toContain('#1')
    expect(root.textContent).toContain('75.00%')
    expect(window.location.pathname).toBe('/campaigns/maker-s1')
  })

  it('loads settled address totals immediately when mounting with an already connected wallet', async () => {
    mockWallet.address = ALICE
    mockWallet.connected = true

    const fetchedUrls: string[] = []
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      fetchedUrls.push(url)
      if (url.endsWith('/api/campaigns')) {
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          campaigns: [{
            id: 'maker-s1',
            type: 'maker_incentive',
            status: 'active',
            title_zh: '挂单深度周榜',
            title_en: 'Weekly Depth Pool',
            summary_zh: '每周瓜分固定 FB 奖池',
            summary_en: 'Weekly FB pool',
            cta_route: '#trading',
            reward_token: 'FB',
            reward_decimals: 8,
            epoch_count: 1,
          }],
        }), { status: 200 })
      }
      if (url.includes('/api/campaigns/leaderboard')) {
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          campaign_id: 'maker-s1',
          epoch: {
            epoch_id: '2026-W48',
            status: 'live',
            total_pool_raw: '100000000000',
            distributed_raw: '100000000000',
            unallocated_raw: '0',
            dust_remainder_raw: '0',
            total_gas_rebate_raw: '0',
            snapshot_count: 500,
            participant_count: 1,
          },
          epochs: [{ epoch_id: '2026-W48', status: 'live', total_pool_raw: '100000000000', participant_count: 1 }],
          items: [],
          total: 0,
          has_more: false,
          lookup: { address: ALICE, found: false },
        }), { status: 200 })
      }
      if (url.includes('/api/campaigns/address')) {
        return new Response(JSON.stringify({
          data_source: 'file',
          updated_at: '2026-11-24T12:00:00Z',
          address: ALICE,
          entries: [],
          settled_totals: [{ reward_token: '0x0000000000000000000000000000000000000000000000000000000000000001', reward_decimals: 8, total_payout_raw: '50000000000', gas_rebate_raw: '0', epochs_count: 1 }],
        }), { status: 200 })
      }
      return new Response('{}', { status: 404 })
    }) as any

    root = document.createElement('div')
    document.body.append(root)
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })
    app = createApp({
      render: () => h(CampaignsPanel, {
        node: '192.168.1.34:6001',
        initialCampaignId: 'maker-s1',
      }),
    })
    app.use(i18n)
    app.mount(root)
    await flush()
    await flush()

    expect(fetchedUrls.filter(u => u.includes('/api/campaigns/address'))).toHaveLength(1)
    const settledRow = root.querySelector('.settled-totals-row')
    expect(settledRow).not.toBeNull()
    expect(settledRow?.textContent).toContain('500')
    expect(settledRow?.textContent).toContain('FB')
  })
})
