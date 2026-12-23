// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import DocsCenterPanel from './components/DocsCenterPanel.vue'

vi.mock('md-editor-v3', () => ({
  MdPreview: {
    props: { modelValue: String, noMermaid: Boolean, noHighlight: Boolean, noKatex: Boolean, noEcharts: Boolean },
    template: '<div data-markdown :data-no-cdn="String(noMermaid && noHighlight && noKatex && noEcharts)">{{ modelValue }}</div>',
  },
  MdCatalog: { template: '<div />' },
}))

let app: App | undefined
let root: HTMLElement
const clipboardWrite = vi.fn()
async function flush() {
  await nextTick()
  await vi.waitFor(() => expect(root.querySelector('.doc-loading')).toBeNull())
  await nextTick()
}
function mount(locale = 'zh') {
  root = document.createElement('div')
  document.body.append(root)
  const i18n = createI18n({ legacy: false, locale, messages: { zh: {}, en: {} } })
  app = createApp({ render: () => h(DocsCenterPanel) })
  app.use(i18n)
  app.mount(root)
  return i18n
}
function article() { return root.querySelector('article')! }
async function search(value: string) {
  const input = root.querySelector<HTMLInputElement>('input[type="search"]')!
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
}
async function click(label: string) {
  const target = Array.from(root.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.trim() === label)
  expect(target, `Missing button ${label}`).toBeDefined()
  target!.click()
  await flush()
}

describe('documentation navigation', () => {
  beforeEach(() => {
    history.replaceState(null, '', '/docs_center')
    clipboardWrite.mockReset().mockResolvedValue(undefined)
    vi.spyOn(navigator.clipboard, 'writeText').mockImplementation(clipboardWrite)
    vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {})
  })
  afterEach(() => { app?.unmount(); root?.remove(); vi.restoreAllMocks() })

  it.each(['/docs_center', '/docs_center/docs-home'])('opens the project introduction at %s in both languages', async (path) => {
    history.replaceState(null, '', path)
    const i18n = mount()
    for (const [locale, title, headings, features] of [
      ['zh', '介绍', ['定位', '特色', '愿景'], ['资产托管的完全去中心化', '高 TPS', '订单簿式撮合']],
      ['en', 'Introduction', ['What FrostBit is for', 'Key features', 'Vision'], ['fully decentralized asset custody', 'high TPS', 'order book matching']],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      expect(root.querySelector('.tree-row[aria-current="page"]')?.textContent?.trim()).toBe(title)
      const preview = article().querySelector('[data-markdown]')
      expect(preview?.getAttribute('data-no-cdn')).toBe('true')
      const markdown = preview?.textContent
      for (const heading of headings) expect(markdown).toContain('## ' + heading)
      for (const feature of features) expect(markdown).toContain(feature)
      expect(location.pathname).toBe(path)
    }
  })

  it('opens a shared article and keeps it selected when changing language', async () => {
    history.replaceState(null, '', '/docs_center/node-mining-hardware')
    const i18n = mount()
    await flush()
    expect(article().textContent).toContain('4 核')
    expect(article().textContent).toContain('8 GB')
    expect(article().textContent).toContain('200 GB SSD')
    expect(article().textContent).toContain('1.5')
    expect(article().textContent).toContain('SSD')
    expect(article().getAttribute('aria-label')).toBe('推荐配置与容量规划')
    i18n.global.locale.value = 'en'
    await flush()
    expect(article().textContent).toContain('4 vCPU')
    expect(article().textContent).toContain('8 GB RAM')
    expect(article().textContent).toContain('200 GB SSD')
    expect(article().textContent).toContain('1.5')
    expect(article().getAttribute('aria-label')).toBe('Recommended Hardware and Capacity')
    expect(location.pathname).toBe('/docs_center/node-mining-hardware')
  })

  it('opens the economic model as the second Quick Start article in both languages', async () => {
    const path = '/docs_center/economic-model'
    history.replaceState(null, '', path)
    const i18n = mount()
    for (const [locale, title, group, previous, account] of [
      ['zh', '经济学模型', '快速开始', '介绍', '独立套利账户'],
      ['en', 'Economic Model', 'Quick Start', 'Introduction', 'separate arbitrage account'],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      expect(root.querySelector('.doc-breadcrumb')?.textContent).toBe(`${group} / ${title}`)
      const leaf = root.querySelector('.tree-row.leaf[aria-current="page"]')
      expect(leaf?.previousElementSibling?.textContent?.trim()).toBe(previous)
      const markdown = article().querySelector('[data-markdown]')?.textContent
      for (const term of ['0.01 FB', '10 FB', '45%', '20%', 'SchnorrVault', account, locale === 'zh' ? '夹子机器人' : 'Sandwich bots']) {
        expect(markdown).toContain(term)
      }
      expect(markdown).toContain('#docs_center/node-mining-sandwich-arbitrage')
      expect(location.pathname).toBe(path)
    }
  })

  it('opens the standalone sandwich bot and arbitrage guide under Node Mining in both languages', async () => {
    const path = '/docs_center/node-mining-sandwich-arbitrage'
    history.replaceState(null, '', path)
    const i18n = mount()
    for (const [locale, title, breadcrumb, previous, terms] of [
      ['zh', '夹子机器人与套利机制', '矿工 / 节点挖矿 / 夹子机器人与套利机制', '共识、出块与奖励', ['夹子', '20%', 'VRF', 'only_proposer', 'target_height', '--arbitrage-private-key-fd', 'minProfitBps', '独立套利账户']],
      ['en', 'Sandwich Bot and Arbitrage', 'Miners / Node Mining / Sandwich Bot and Arbitrage', 'Consensus, Blocks, and Rewards', ['sandwich', '20%', 'VRF', 'only_proposer', 'target_height', '--arbitrage-private-key-fd', 'minProfitBps', 'separate arbitrage account']],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      expect(root.querySelector('.doc-breadcrumb')?.textContent).toBe(breadcrumb)
      const leaf = root.querySelector('.tree-row.leaf[aria-current="page"]')
      expect(leaf?.previousElementSibling?.textContent?.trim()).toBe(previous)
      const markdown = article().querySelector('[data-markdown]')?.textContent
      for (const term of terms) expect(markdown).toContain(term)
      expect(location.pathname).toBe(path)
    }
  })

  it('opens the token allocation article after economic model in both languages', async () => {
    const path = '/docs_center/token-allocation'
    history.replaceState(null, '', path)
    const i18n = mount()
    for (const [locale, title, group, previous] of [
      ['zh', '代币分配', '快速开始', '经济学模型'],
      ['en', 'Token Allocation', 'Quick Start', 'Economic Model'],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      expect(root.querySelector('.doc-breadcrumb')?.textContent).toBe(`${group} / ${title}`)
      const leaf = root.querySelector('.tree-row.leaf[aria-current="page"]')
      expect(leaf?.previousElementSibling?.textContent?.trim()).toBe(previous)
      const markdown = article().querySelector('[data-markdown]')?.textContent
      for (const term of [
        '200,000,000 FB', '129,000,000', '50,000,000', '16,000,000', '5,000,000', '25,000,000',
        'FB/ETH.DAI', '$0.02', '$1.20', '$108,700,000',
      ]) {
        expect(markdown).toContain(term)
      }
      expect(markdown).not.toContain('USDT')
      expect(markdown).not.toContain('0x2432fbbc486c7f01f3960bbe3155f595d147ad07')
      expect(markdown).not.toContain('0x661420f2dda9d1da7377e25f943b56507d00a754')
      expect(article().querySelector('.team-addr-popover')).toBeNull()
      const wrap = article().querySelector<HTMLElement>('.team-addr-pop-wrap')!
      wrap.dispatchEvent(new MouseEvent('mouseenter'))
      await flush()
      const pop = article().querySelector('.team-addr-popover')!
      expect(pop.textContent).toContain('0x2432fbbc486c7f01f3960bbe3155f595d147ad07')
      expect(pop.textContent).toContain('0x661420f2dda9d1da7377e25f943b56507d00a754')
      expect(pop.textContent).toContain(locale === 'zh' ? '团队地址（16,000,000 FB）' : 'Team addresses (16,000,000 FB)')
      expect(pop.textContent).not.toContain('16 · ')
      expect(pop.textContent).not.toContain('16 个 · ')
      expect(pop.querySelectorAll('li').length).toBe(16)
      expect(pop.textContent).toContain('0x745d0b30ed62dd3fe4ed4106a75ab94b99d2557e')
      expect(pop.textContent).toContain('0xec53e2a9ab7bfaaa200ad6fcde6c979ef562a41b')
      wrap.dispatchEvent(new MouseEvent('mouseleave'))
      await flush()
      expect(article().querySelector('.team-addr-popover')).toBeNull()
      expect(location.pathname).toBe(path)
    }
  })

  it('keeps miner exit guidance on the host CLI in both languages', async () => {
    history.replaceState(null, '', '/docs_center/node-mining-exit-incident')
    const i18n = mount()
    await flush()
    expect(article().textContent).toContain('无需连接钱包')
    expect(article().textContent).toContain('sudo ./frostbit-node exit --wait=2m')
    expect(article().textContent).toContain('不会暂停共识或关闭节点')
    i18n.global.locale.value = 'en'
    await flush()
    expect(article().textContent).toContain('without a connected wallet')
    expect(article().textContent).toContain('sudo ./frostbit-node exit --wait=2m')
    expect(article().textContent).toContain('does not pause consensus or stop the process')
    expect(article().textContent).not.toContain('Select **Redeem**')
  })

  it('opens the Explorer backend guide in both languages', async () => {
    history.replaceState(null, '', '/docs_center/explorer-backend')
    const i18n = mount()
    for (const [locale, title] of [
      ['zh', '安装与运行 Explorer 后端'],
      ['en', 'Install and Run the Explorer Backend'],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      expect(article().textContent).toContain('/api/sync/status')
      expect(article().textContent).toContain('./cmd/explorer')
      expect(location.pathname).toBe('/docs_center/explorer-backend')
    }
  })

  it('opens separate MetaMask and OKX mainnet instructions at the shared wallet URL', async () => {
    history.replaceState(null, '', '/docs_center/wallet-setup')
    const i18n = mount()
    for (const [locale, title, group, extension, explorerField, rpcStatus, oneClickHeading, decimalNote] of [
      ['zh', '钱包与连接', '账户与资产', '浏览器扩展', '区块浏览器 URL', '已上线', '网页一键连接（推荐）', '8 位小数'],
      ['en', 'Wallet Setup & Connection', 'Accounts and Assets', 'browser extension', 'Block explorer URL', 'live', 'One-click connect on frostbit.io (Recommended)', '8 decimal places'],
    ] as const) {
      i18n.global.locale.value = locale
      await flush()
      expect(article().getAttribute('aria-label')).toBe(title)
      const walletNode = root.querySelector<HTMLButtonElement>('.tree-row.leaf[aria-current="page"]')
      expect(walletNode?.textContent?.trim()).toBe(title)
      expect(walletNode?.style.paddingLeft).toBe('28px')
      expect(root.querySelector('.doc-breadcrumb')?.textContent).toBe(`${group} / ${title}`)
      const markdown = article().querySelector('[data-markdown]')?.textContent
      expect(markdown).toContain(`## ${oneClickHeading}\n`)
      expect(markdown).toContain(`## MetaMask ${extension}\n`)
      expect(markdown).toContain(`## OKX Wallet ${extension}\n`)
      for (const field of ['51025', '0xc751', 'FB', rpcStatus, decimalNote]) {
        expect(markdown).toContain(field)
      }
      expect(markdown).toContain('| RPC URL | `https://frostbit.io/rpc`')
      expect(markdown).toContain(`| ${explorerField} | [https://frostbit.io](https://frostbit.io) |`)
      expect(location.pathname).toBe('/docs_center/wallet-setup')
    }
  })

  it('explains the 51025 deposit bond and net credit in both languages', async () => {
    history.replaceState(null, '', '/docs_center/deposit-flow')
    const i18n = mount()
    await flush()
    expect(article().textContent).toContain('0.01 FB')
    expect(article().textContent).toContain('10 FB')
    expect(article().textContent).toContain('归 operator')
    expect(article().textContent).toContain('净入账')
    expect(article().textContent).toContain('300')
    expect(article().textContent).toContain('tip - 1')
    expect(article().textContent).toContain('op-node safe')
    expect(article().textContent).toContain('Arbitrum (ARB)')
    i18n.global.locale.value = 'en'
    await flush()
    expect(article().textContent).toContain('10 FB')
    expect(article().textContent).toContain('floor(gross / 10,000)')
    expect(article().textContent).toContain('belongs to the operator')
    expect(article().textContent).toContain('300')
    expect(article().textContent).toContain('tip - 1')
    expect(article().textContent).toContain('op-node safe')
    expect(article().textContent).toContain('Arbitrum (ARB)')
  })

  it('documents witness PASS evidence depths, 300-block challenge window, and wallet boundaries in both languages', async () => {
    const i18n = mount()
    const cases: {
      docId: string
      zh: string[]
      en: string[]
    }[] = [
      {
        docId: 'parameter-cheatsheet',
        zh: ['BTC 2 块', 'tip - 1', '3 确认', 'ETH / BNB / Base / Arbitrum 64 块', 'TRON 20 块', '默认 300 块'],
        en: ['BTC: 2 blocks', 'tip - 1', '3 confirmations', 'ETH / BNB / Base / Arbitrum: 64 blocks', 'TRON: 20 blocks', '300 blocks by default'],
      },
      {
        docId: 'witness-mining-overview',
        zh: ['原见证 PASS 可由连接同步外链节点的自动化程序提交，也可在核对外链规范链后通过网页钱包手动填齐四项区块证据签名提交', '罚没本案 10 FB 担保'],
        en: ['Original witness PASS votes must commit external-chain block evidence', 'manually signed through the web wallet after verifying the canonical external chain and filling all four block-evidence fields', '10 FB'],
      },
      {
        docId: 'witness-mining-workflow',
        zh: ['referenceHeight - rechargeHeight + 1 >= K', '| BTC | 2 | tip - 1 | tip |', '3 确认', '64', '20', '300 块公示期', 'EIP-712', 'Explorer 前置校验'],
        en: ['referenceHeight - rechargeHeight + 1 >= K', '| BTC | 2 | tip - 1 | tip |', '3 confirmations', '64', '20', 'default 300-block public challenge period', 'EIP-712 clear signing', 'Explorer pre-submission checks'],
      },
      {
        docId: 'witness-mining-rewards-risk',
        zh: ['默认 300 块', '无群众出资仲裁', '所有已冻结原见证 PASS 立场的地址均按错票各扣减本案担保（10 FB）'],
        en: ['300 blocks by default', 'automatic protocol arbitration with no public funding', 'every address with a frozen original-witness PASS position forfeits its case collateral (10 FB)'],
      },
      {
        docId: 'witness-mining-operations',
        zh: ['原见证 PASS 提交失败并扣运行费', 'BTC 已 2 确认但自动见证未投 PASS', 'tip - 1', '3 确认', 'K = 2'],
        en: ['Original witness PASS fails and charges runtime fee', 'BTC has 2 confirmations but automated witness has not voted PASS', 'tip - 1', '3 confirmations', 'K = 2'],
      },
    ]

    for (const c of cases) {
      history.replaceState(null, '', `/docs_center/${c.docId}`)
      window.dispatchEvent(new PopStateEvent('popstate'))
      for (const [locale, expected, dateText] of [
        ['zh', c.zh, '文档更新于 2026-11-22'],
        ['en', c.en, 'Documentation updated 2026-11-22'],
      ] as const) {
        i18n.global.locale.value = locale
        await flush()
        expect(article().textContent).toContain(dateText)
        const markdown = article().querySelector('[data-markdown]')?.textContent || ''
        for (const term of expected) expect(markdown).toContain(term)
      }
    }
  })

  it('explains spot fees, which assets pay, and who receives them', async () => {
    history.replaceState(null, '', '/docs_center/spot-trading')
    const i18n = mount()
    await flush()
    expect(article().textContent).toContain('吃单 0.05%、挂单 0%（获 0.04% 返佣）')
    expect(article().textContent).toContain('买方扣买到的币，卖方扣收到的报价币')
    expect(article().textContent).toContain('直接返佣给对手挂单方')
    expect(article().textContent).toContain('归本块出块矿工奖励地址')

    i18n.global.locale.value = 'en'
    await flush()
    expect(article().textContent).toContain('Taker 0.05% and maker 0% (+0.04% maker rebate)')
    expect(article().textContent).toContain('base for a buyer, quote for a seller')
    expect(article().textContent).toContain('goes to the counterparty maker')
    expect(article().textContent).toContain('goes to the block proposer’s reward address')
  })

  it('presents quick deployment as one preparation and two guarded commands', async () => {
    history.replaceState(null, '', '/docs_center/node-mining-deploy-join')
    const i18n = mount()
    await flush()
    expect(article().textContent).toContain('准备（只做一次）')
    expect(article().textContent).toContain('./frostbit-node up')
    expect(article().textContent).toContain('--image "${FROSTBIT_NODE_IMAGE:?}"')
    expect(article().textContent).toMatch(/sha-?256 digest/i)
    expect(article().textContent).toContain('./frostbit-node register --confirm-ready')
    expect(article().textContent).toContain('同一笔已签名原始交易')
    expect(article().textContent).not.toContain('--allow-dirty')
    expect(article().textContent).not.toContain('脏工作区')
    expect(article().textContent).not.toContain('docker build')
    expect(article().textContent).not.toContain("MINER_ADDRESS='replace-with")
    expect(article().textContent).not.toContain('golang:1.24 go build')

    i18n.global.locale.value = 'en'
    await flush()
    expect(article().textContent).toContain('Prepare once')
    expect(article().textContent).toContain('./frostbit-node up')
    expect(article().textContent).toContain('./frostbit-node register --confirm-ready')
    expect(article().textContent).toContain('identical raw transaction')
    expect(article().textContent).not.toContain('dirty checkout')
  })

  it('searches body parameters and opens the selected result with a shareable URL', async () => {
    mount()
    await flush()
    await search('Xeon 5115')
    const results = root.querySelectorAll<HTMLButtonElement>('.search-result')
    expect(results.length).toBeGreaterThan(0)
    const hardware = Array.from(results).find(button => button.textContent?.includes('推荐配置与容量规划'))!
    expect(hardware).toBeDefined()
    hardware.click()
    await flush()
    expect(location.pathname).toBe('/docs_center/node-mining-hardware')
    expect(article().textContent).toContain('SSD')
    await search('nothing-matches-this-document')
    expect(root.querySelector('[role="status"]')?.textContent).toContain('0')
    expect(root.querySelector('.search-empty')).not.toBeNull()
    const input = root.querySelector('input')!
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flush()
    expect(root.querySelector('.tree-list')).not.toBeNull()
  })

  it('follows hash and history navigation without resetting to the introduction', async () => {
    mount()
    await click('推荐配置与容量规划')
    expect(location.pathname).toBe('/docs_center/node-mining-hardware')
    history.replaceState(null, '', '/docs_center/withdraw-flow')
    window.dispatchEvent(new PopStateEvent('popstate'))
    await flush()
    expect(article().getAttribute('aria-label')).toBe('提现流程')
    history.replaceState(null, '', '/docs_center/faq')
    window.dispatchEvent(new PopStateEvent('popstate'))
    await flush()
    expect(article().getAttribute('aria-label')).toBe('常见问题与故障处理')
  })

  it('copies an article URL and provides a usable link when clipboard permission is denied', async () => {
    mount()
    await click('升级、备份与换机恢复')
    await click('复制链接')
    expect(clipboardWrite).toHaveBeenCalledWith(expect.stringContaining('/docs_center/node-mining-maintenance'))
    clipboardWrite.mockRejectedValueOnce(new Error('Denied'))
    await click('复制链接')
    expect(article().querySelector('a')?.getAttribute('href')).toBe('/docs_center/node-mining-maintenance')
  })

  it('renders all article destinations in both languages and handles an unknown article', async () => {
    history.replaceState(null, '', '/docs_center/unknown-article')
    const i18n = mount()
    await flush()
    expect(article().getAttribute('aria-label')).toBe('介绍')
    for (const locale of ['zh', 'en'] as const) {
      i18n.global.locale.value = locale
      await flush()
      const homeTitle = locale === 'zh' ? '介绍' : 'Introduction'
      for (const button of Array.from(root.querySelectorAll<HTMLButtonElement>('.tree-row.leaf'))) {
        button.click()
        await flush()
        if (button.textContent?.trim() !== homeTitle) {
          expect(article().getAttribute('aria-label')).not.toBe(homeTitle)
        }
        const markdown = article().querySelector('[data-markdown]')!.textContent
        expect(markdown.length).toBeGreaterThan(100)
        expect(markdown).not.toMatch(/Local20|\b(?:50120|0xc3c8|devnet|regtest|test[ -]?net(?:work)?|LAN)\b|测试网|测试链|局域网/i)
        expect(markdown).not.toMatch(/\blocalhost\b|\[::1\]|\b(?:127|10)\.\d+\.\d+\.\d+\b|\b(?:192\.168|172\.(?:1[6-9]|2\d|3[01]))\.\d+\.\d+\b/i)
      }
    }
  })

  it('toggles mobile navigation drawer and closes it after selecting an article or pressing Escape', async () => {
    mount()
    const trigger = root.querySelector<HTMLButtonElement>('.docs-mobile-trigger')!
    const tree = root.querySelector<HTMLElement>('.docs-tree')!
    expect(tree.classList.contains('is-mobile-open')).toBe(false)

    trigger.click()
    await flush()
    expect(tree.classList.contains('is-mobile-open')).toBe(true)
    expect(root.querySelector('.docs-tree-backdrop')).not.toBeNull()

    await click('提现流程')
    expect(article().getAttribute('aria-label')).toBe('提现流程')
    expect(tree.classList.contains('is-mobile-open')).toBe(false)

    trigger.click()
    await flush()
    expect(tree.classList.contains('is-mobile-open')).toBe(true)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flush()
    expect(tree.classList.contains('is-mobile-open')).toBe(false)
  })
})
