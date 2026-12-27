import { describe, expect, it } from 'vitest'
import en from './locales/en'
import zh from './locales/zh'
import type { DetailKind } from './detailRoutes'
import { DEFAULT_TAB, VALID_TABS, formatDetailShortId, formatPageTitle, parseProtocolSectionHash, parseTabHash, resolveHtmlLang, resolveInitialTab, type AppTab } from './pageTitle'

const ALL_TABS: AppTab[] = Array.from(VALID_TABS)

const ALL_DETAILS: DetailKind[] = ['tx', 'block', 'address', 'recharge', 'withdraw', 'migration', 'withdraw-part', 'holders', 'asset']

const makeT = (messages: typeof en) => (key: string) => {
  const [group, field] = key.split('.')
  if (group === 'nav' && field && field in messages.nav) return messages.nav[field as keyof typeof messages.nav]
  return key
}

describe('pageTitle', () => {
  it('resolves initial tab from hash only and defaults to trading', () => {
    expect(DEFAULT_TAB).toBe('trading')
    expect(parseTabHash('')).toBeNull()
    expect(parseTabHash('#')).toBeNull()
    expect(parseTabHash('#unknown')).toBeNull()
    expect(parseTabHash('#tx/0xabc')).toBeNull()
    expect(parseTabHash('#docs_center')).toBe('docs_center')
    expect(parseTabHash('#docs_center/wallet-setup')).toBe('docs_center')
    expect(parseTabHash('#bridge/recharge/ETH.USDT')).toBe('bridge')
    expect(parseTabHash('#campaigns/genesis?ref=1')).toBe('campaigns')
    expect(parseTabHash('#assets')).toBe('assets')
    expect(parseTabHash('#protocol')).toBe('protocol')
    expect(parseTabHash('#protocol/oracle')).toBe('protocol')
    expect(parseTabHash('#protocol/governance?tab=1')).toBe('protocol')
    expect(parseProtocolSectionHash('#protocol')).toBe('buyback')
    expect(parseProtocolSectionHash('#protocol/oracle')).toBe('oracle')
    expect(parseProtocolSectionHash('#protocol/governance')).toBe('governance')
    expect(parseProtocolSectionHash('#protocol/invalid')).toBe('buyback')

    expect(resolveInitialTab('')).toBe('trading')
    expect(resolveInitialTab('#')).toBe('trading')
    expect(resolveInitialTab('#unknown')).toBe('trading')
    expect(resolveInitialTab('#tx/0xabc')).toBe('trading')
    expect(resolveInitialTab('#assets')).toBe('assets')
    expect(resolveInitialTab('#docs_center/wallet-setup')).toBe('docs_center')
    expect(resolveInitialTab('#bridge/withdraw/FB')).toBe('bridge')
  })

  it('resolves html lang attribute cleanly', () => {
    expect(resolveHtmlLang('en')).toBe('en')
    expect(resolveHtmlLang('zh')).toBe('zh-CN')
    expect(resolveHtmlLang('zh-CN')).toBe('zh-CN')
  })

  it('formats all 17 tabs in both en and zh locales without raw keys', () => {
    expect(ALL_TABS).toHaveLength(17)
    for (const [locale, messages] of [['en', en], ['zh', zh]] as const) {
      const t = makeT(messages)
      for (const tab of ALL_TABS) {
        const title = formatPageTitle({ tab, tradingSubTab: 'spot', detailRoute: null, locale, t })
        expect(title).toMatch(/ · FrostBit$/)
        expect(title).not.toContain('nav.')
      }
    }
    expect(formatPageTitle({ tab: 'assets', tradingSubTab: 'spot', detailRoute: null, locale: 'en', t: makeT(en) })).toBe('My assets · FrostBit')
    expect(formatPageTitle({ tab: 'protocol', tradingSubTab: 'spot', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('协议看板 · FrostBit')
    expect(formatPageTitle({ tab: 'protocol', tradingSubTab: 'spot', protocolSection: 'buyback', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('FB 回购销毁 · FrostBit')
    expect(formatPageTitle({ tab: 'protocol', tradingSubTab: 'spot', protocolSection: 'oracle', detailRoute: null, locale: 'en', t: makeT(en) })).toBe('Price Feeds & Markets · FrostBit')
    expect(formatPageTitle({ tab: 'protocol', tradingSubTab: 'spot', protocolSection: 'governance', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('链上治理 · FrostBit')
    expect(formatPageTitle({ tab: 'docs_center', tradingSubTab: 'spot', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('文档中心 · FrostBit')
    expect(formatPageTitle({ tab: 'docs_center', tradingSubTab: 'spot', detailRoute: null, docTitle: 'Wallet Setup & Connection', locale: 'en', t: makeT(en) })).toBe('Wallet Setup & Connection · Docs · FrostBit')
    expect(formatPageTitle({ tab: 'bridge', tradingSubTab: 'spot', detailRoute: null, depositStatus: true, locale: 'zh', t: makeT(zh) })).toBe('充值状态 · FrostBit')
    expect(formatPageTitle({ tab: 'bridge', tradingSubTab: 'spot', detailRoute: null, depositStatus: true, locale: 'en', t: makeT(en) })).toBe('Deposit Status · FrostBit')
    expect(formatPageTitle({ tab: 'docs_center', tradingSubTab: 'spot', detailRoute: null, docTitle: '钱包与连接', locale: 'zh', t: makeT(zh) })).toBe('钱包与连接 · 文档中心 · FrostBit')
  })

  it('differentiates spot and perpetual trading sub-tabs', () => {
    expect(formatPageTitle({ tab: 'trading', tradingSubTab: 'spot', detailRoute: null, locale: 'en', t: makeT(en) })).toBe('Spot · FrostBit')
    expect(formatPageTitle({ tab: 'trading', tradingSubTab: 'futures', detailRoute: null, locale: 'en', t: makeT(en) })).toBe('Perpetual · FrostBit')
    expect(formatPageTitle({ tab: 'trading', tradingSubTab: 'spot', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('现货 · FrostBit')
    expect(formatPageTitle({ tab: 'trading', tradingSubTab: 'futures', detailRoute: null, locale: 'zh', t: makeT(zh) })).toBe('永续合约 · FrostBit')
  })

  it('formats all 9 detail kinds with numeric block, truncated hash, and invalid fallback', () => {
    const longHash = '0x' + 'a1b2c3d4'.repeat(8)
    expect(formatDetailShortId('block', '12345')).toBe('#12345')
    expect(formatDetailShortId('tx', longHash)).toBe('0xa1b2c3d4…b2c3d4')
    expect(formatDetailShortId('withdraw', 'w-9001')).toBe('w-9001')

    for (const kind of ALL_DETAILS) {
      const validEn = formatPageTitle({ tab: 'search', tradingSubTab: 'spot', detailRoute: { kind, id: kind === 'block' ? '42' : longHash, node: '', valid: true }, locale: 'en', t: makeT(en) })
      const validZh = formatPageTitle({ tab: 'search', tradingSubTab: 'spot', detailRoute: { kind, id: kind === 'block' ? '42' : longHash, node: '', valid: true }, locale: 'zh', t: makeT(zh) })
      const invalidEn = formatPageTitle({ tab: 'search', tradingSubTab: 'spot', detailRoute: { kind, id: 'bad/id', node: '', valid: false }, locale: 'en', t: makeT(en) })
      expect(validEn).toContain(kind === 'block' ? '#42' : '0xa1b2c3d4…b2c3d4')
      expect(validZh).toMatch(/ · FrostBit$/)
      expect(invalidEn).not.toContain('bad/id')
      expect(invalidEn).toMatch(/ · FrostBit$/)
    }
  })
})
