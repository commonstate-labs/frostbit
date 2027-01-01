export const DOCS_LAST_UPDATED = '2027-01-01'
export const HOME_LAST_UPDATED = '2026-12-04'

export const DOC_PUBLIC_ADDRESSES = Object.freeze({
  orderbookLaunchAddress: '0x2432fbbc486c7f01f3960bbe3155f595d147ad07',
  incentivePoolAddress: '0x661420f2dda9d1da7377e25f943b56507d00a754',
  teamPublicAddresses: Object.freeze([
    '0x745d0b30ed62dd3fe4ed4106a75ab94b99d2557e',
    '0x032d138592fe190248bffe72e14b6ced124cd289',
    '0x957e29ecab784e599b846a66d29fbf352e122a78',
    '0x4da80af0a7d4e934a38c2855cff2363296e4ccde',
    '0x567fd24e69665f9597ded136c858db12e8645951',
    '0xb2c9bfd616002555c88a756e5866654aa6f4da5c',
    '0xd3730f690d2113405f6913cbcae91df4cb38df10',
    '0x642ad338fa74bc0e0abd41e1012c4feb55578618',
    '0x756e240fa6c563f75cc4e305927abad35254effe',
    '0x15115deafc0e47b0f0dbba561487359194be8d83',
    '0x31242e46307da96389e45a6ce483f2803b7d0d79',
    '0x116eb63908f992614433eb0673b723460bafac83',
    '0x3fe02931372c41a3db87147bf269b0660a764ecb',
    '0xd1093e9e7d07792282c29b147d16d47107d8c87b',
    '0x7a4ae0ae8012490e7e4a04e73f63d396b5e46211',
    '0xec53e2a9ab7bfaaa200ad6fcde6c979ef562a41b',
  ]),
})

export const zhDocTree = [
  {
    id: 'start',
    title: '快速开始',
    children: [
      { id: 'docs-home-node', title: '介绍', docId: 'docs-home' },
      { id: 'economic-model-node', title: '经济学模型', docId: 'economic-model' },
      { id: 'token-allocation-node', title: '代币分配', docId: 'token-allocation' },
      { id: 'first-use-node', title: '第一次使用：完成首笔操作', docId: 'first-use' },
      { id: 'parameter-cheatsheet-node', title: '参数速查', docId: 'parameter-cheatsheet' },
    ],
  },
  {
    id: 'account',
    title: '账户与资产',
    children: [
      { id: 'wallet-setup-node', title: '钱包与连接', docId: 'wallet-setup' },
      { id: 'asset-address-node', title: '资产与地址', docId: 'asset-address' },
      { id: 'account-rent-node', title: '账户租金', docId: 'account-rent' },
      { id: 'activation-fee-node', title: '账户激活费', docId: 'activation-fee' },
    ],
  },
  {
    id: 'trading',
    title: '交易使用',
    children: [
      {
        id: 'spot',
        title: '现货',
        children: [
          { id: 'spot-trading-node', title: '现货交易', docId: 'spot-trading' },
        ],
      },
      {
        id: 'futures',
        title: '永续合约',
        children: [
          { id: 'futures-trading-node', title: '永续合约', docId: 'futures-trading' },
          { id: 'funding-rate-node', title: '资金费率', docId: 'funding-rate' },
          { id: 'liquidation-risk-node', title: '强平风险', docId: 'liquidation-risk' },
        ],
      },
      { id: 'fees-rebates-node', title: '费用与返佣', docId: 'fees-rebates' },
    ],
  },
  {
    id: 'cross-chain',
    title: '跨链充值提现',
    children: [
      { id: 'deposit-flow-node', title: '充值流程', docId: 'deposit-flow' },
      { id: 'withdraw-flow-node', title: '提现流程', docId: 'withdraw-flow' },
      { id: 'vault-signing-node', title: '金库与签名', docId: 'vault-signing' },
      { id: 'cross-chain-status-node', title: '跨链进度查询', docId: 'cross-chain-status' },
      { id: 'cross-chain-challenge-node', title: '充值挑战与仲裁规则', docId: 'witness-mining-rewards-risk', alias: true },
    ],
  },
  {
    id: 'explorer-use',
    title: '浏览器使用',
    children: [
      { id: 'explorer-backend-node', title: '安装与运行 Explorer 后端', docId: 'explorer-backend' },
      { id: 'agent-api-node', title: 'API 与 AI Agent 接入', docId: 'agent-api' },
      { id: 'search-records-node', title: '查询交易、区块和账户', docId: 'search-records' },
      { id: 'node-health-node', title: '节点健康', docId: 'node-health' },
      { id: 'activity-history-node', title: '活动与历史', docId: 'activity-history' },
    ],
  },
  {
    id: 'miners',
    title: '矿工',
    children: [
      {
        id: 'witness-mining',
        title: '见证者挖矿',
        children: [
          { id: 'witness-mining-overview-node', title: '角色与参与条件', docId: 'witness-mining-overview' },
          { id: 'witness-mining-join-exit-node', title: '加入、质押与退出', docId: 'witness-mining-join-exit' },
          { id: 'witness-mining-workflow-node', title: '见证任务与投票', docId: 'witness-mining-workflow' },
          { id: 'witness-mining-rewards-risk-node', title: '奖励、挑战与罚没', docId: 'witness-mining-rewards-risk' },
          { id: 'witness-mining-operations-node', title: '日常值守与故障排查', docId: 'witness-mining-operations' },
        ],
      },
      {
        id: 'node-mining',
        title: '节点挖矿',
        children: [
          { id: 'node-mining-overview-node', title: '角色与参与条件', docId: 'node-mining-overview' },
          { id: 'node-mining-hardware-node', title: '推荐配置与容量规划', docId: 'node-mining-hardware' },
          { id: 'node-mining-deploy-join-node', title: '快速部署节点', docId: 'node-mining-deploy-join' },
          { id: 'node-mining-keystore-node', title: '矿工私钥加密与人工解锁', docId: 'node-mining-keystore' },
          { id: 'node-mining-consensus-rewards-node', title: '共识、出块与奖励', docId: 'node-mining-consensus-rewards' },
          { id: 'node-mining-sandwich-arbitrage-node', title: '夹子机器人与套利机制', docId: 'node-mining-sandwich-arbitrage' },
          { id: 'node-mining-operations-node', title: '日常值守与安全', docId: 'node-mining-operations' },
          { id: 'node-mining-maintenance-node', title: '升级、备份与换机恢复', docId: 'node-mining-maintenance' },
          { id: 'node-mining-sync-slow-node', title: '同步落后与出块变慢', docId: 'node-mining-sync-slow' },
          { id: 'node-mining-exit-incident-node', title: '退出挖矿与应急处理', docId: 'node-mining-exit-incident' },
        ],
      },
    ],
  },
  {
    id: 'risk-faq',
    title: '风险与 FAQ',
    children: [
      { id: 'faq-node', title: '常见问题', docId: 'faq' },
      { id: 'glossary-node', title: '术语表', docId: 'glossary' },
    ],
  },
]

export const englishTreeTitles = {
  start: 'Quick Start',
  'docs-home-node': 'Introduction',
  'economic-model-node': 'Economic Model',
  'token-allocation-node': 'Token Allocation',
  'first-use-node': 'First Use: Complete Your First Operation',
  'parameter-cheatsheet-node': 'Parameter Cheat Sheet',
  account: 'Accounts and Assets',
  'wallet-setup-node': 'Wallet Setup & Connection',
  'asset-address-node': 'Assets and Addresses',
  'account-rent-node': 'Account Rent',
  'activation-fee-node': 'Account Activation Fee',
  trading: 'Trading',
  spot: 'Spot',
  'spot-trading-node': 'Spot Trading',
  futures: 'Perpetual Futures',
  'futures-trading-node': 'Perpetual Futures',
  'funding-rate-node': 'Funding Rate',
  'liquidation-risk-node': 'Liquidation Risk',
  'fees-rebates-node': 'Fees and Rebates',
  'cross-chain': 'Cross-chain Deposits and Withdrawals',
  'deposit-flow-node': 'Deposit Flow',
  'withdraw-flow-node': 'Withdrawal Flow',
  'vault-signing-node': 'Vaults and Signing',
  'cross-chain-status-node': 'Track Cross-chain Progress',
  'cross-chain-challenge-node': 'Deposit Challenges and Arbitration',
  'explorer-use': 'Using the Explorer',
  'explorer-backend-node': 'Install and Run the Explorer Backend',
  'agent-api-node': 'API & AI Agent Integration',
  'search-records-node': 'Search Transactions, Blocks, and Accounts',
  'node-health-node': 'Node Health',
  'activity-history-node': 'Activity and History',
  miners: 'Miners',
  'witness-mining': 'Witness Mining',
  'witness-mining-overview-node': 'Role and Requirements',
  'witness-mining-join-exit-node': 'Join, Stake, and Exit',
  'witness-mining-workflow-node': 'Witness Tasks and Voting',
  'witness-mining-rewards-risk-node': 'Rewards, Challenges, and Slashing',
  'witness-mining-operations-node': 'Operations and Troubleshooting',
  'node-mining': 'Node Mining',
  'node-mining-overview-node': 'Role and Requirements',
  'node-mining-hardware-node': 'Hardware and Capacity Planning',
  'node-mining-deploy-join-node': 'Quick Node Deployment',
  'node-mining-keystore-node': 'Miner Key Encryption and Manual Unlock',
  'node-mining-consensus-rewards-node': 'Consensus, Blocks, and Rewards',
  'node-mining-sandwich-arbitrage-node': 'Sandwich Bot and Arbitrage',
  'node-mining-operations-node': 'Operations and Security',
  'node-mining-maintenance-node': 'Upgrades, Backups, and Migration',
  'node-mining-sync-slow-node': 'Lagging Sync and Slow Blocks',
  'node-mining-exit-incident-node': 'Exit and Incident Response',
  'risk-faq': 'Risk and FAQ',
  'faq-node': 'Frequently Asked Questions',
  'glossary-node': 'Glossary',
}

export function getLocalizedTree(lang) {
  if (lang !== 'en') return zhDocTree
  const localize = (node) => ({
    ...node,
    title: englishTreeTitles[node.id] || node.title,
    children: node.children?.map(localize),
  })
  return zhDocTree.map(localize)
}

export function findDocTrail(nodes, docId, { skipAlias = false } = {}, trail = []) {
  for (const node of nodes) {
    const nextTrail = [...trail, { id: node.id, title: node.title, docId: node.docId }]
    if (node.docId === docId && (!skipAlias || !node.alias)) return nextTrail
    if (node.children) {
      const found = findDocTrail(node.children, docId, { skipAlias }, nextTrail)
      if (found) return found
    }
  }
  return null
}

export function findDocPath(nodes, docId, options) {
  const trail = findDocTrail(nodes, docId, options)
  return trail ? trail.map((item) => item.title) : null
}

export function getCanonicalDocOrder(nodes = zhDocTree) {
  const seen = new Set()
  const order = []
  const walk = (list) => {
    for (const node of list) {
      if (node.docId && !node.alias && !seen.has(node.docId)) {
        seen.add(node.docId)
        order.push(node.docId)
      }
      if (node.children) walk(node.children)
    }
  }
  walk(nodes)
  return order
}

export const validDocIds = new Set(getCanonicalDocOrder(zhDocTree))

export function staticDocPath(lang, docId = '') {
  const base = lang === 'en' ? '/docs/' : '/zh/docs/'
  return docId ? `${base}${encodeURIComponent(docId)}/` : base
}

export function escapeTableCell(value) {
  return String(value).replace(/\|/g, '\\|').replace(/\r?\n/g, '<br>')
}

export function codeLanguage(label = '') {
  const normalized = String(label).toLowerCase()
  if (normalized.includes('json')) return 'json'
  if (normalized.includes('ini')) return 'ini'
  if (normalized.includes('typescript')) return 'typescript'
  return 'bash'
}

export function docToMarkdown(doc, lang) {
  const isEn = lang === 'en'
  const lines = [`# ${doc.title}`, '', `> ${doc.summary}`, '']

  if (doc.params?.length) {
    lines.push(
      `| ${isEn ? 'Item' : '项目'} | ${isEn ? 'Value' : '说明'} |`,
      '| --- | --- |',
      ...doc.params.map((item) => `| ${escapeTableCell(item.name)} | ${escapeTableCell(item.value)} |`),
      '',
    )
  }

  for (const section of doc.sections) {
    lines.push(`${'#'.repeat(section.level ?? 2)} ${section.heading}`, '')
    if (section.images?.length) {
      for (const img of section.images) {
        lines.push(`![${img.alt}](${img.src})`, '')
        if (img.caption) lines.push(`*${img.caption}*`, '')
      }
    }
    if (section.body) lines.push(section.body, '')
    if (section.bullets?.length) lines.push(...section.bullets.map((bullet) => `- ${bullet}`), '')
    if (section.code) lines.push(`\`\`\`${codeLanguage(section.codeLabel)}`, section.code, '```', '')
  }

  return lines.join('\n')
}
