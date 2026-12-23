// @vitest-environment happy-dom
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import ExplorerApp from './App.vue'
import en from './locales/en'
import { explorerStore } from './explorerStore'
import { closeTxModal, openTxModal } from './txModal'

const mocks = vi.hoisted(() => ({
  nodes: vi.fn(),
  tx: vi.fn(),
  block: vi.fn(),
  address: vi.fn(),
  tokens: vi.fn(),
  history: vi.fn(),
  subscribe: vi.fn(),
  unsubscribe: vi.fn(),
  refreshSubscription: vi.fn(),
}))

vi.mock('./api', async original => ({
  ...(await original<object>()),
  fetchNodes: mocks.nodes,
  fetchTx: mocks.tx,
  fetchBlock: mocks.block,
  fetchAddress: mocks.address,
  fetchTokens: mocks.tokens,
  fetchTxHistory: mocks.history,
}))
vi.mock('./useWebSocket', async original => ({
  ...(await original<object>()),
  subscribe: mocks.subscribe,
  unsubscribe: mocks.unsubscribe,
  refreshSubscription: mocks.refreshSubscription,
}))
vi.mock('./components/Local20WalletConnector.vue', () => ({
  __esModule: true,
  default: { template: '<span data-testid="third-party-wallet" />' },
}))

let app: App | undefined
let root: HTMLDivElement | undefined
const txA = `0x${'aa'.repeat(32)}`
const txB = `0x${'bb'.repeat(32)}`
const addrA = '0x24573062478bc223e69a305387a7af4b486261c0'

function route(path: string) {
  history.replaceState(null, '', path.startsWith('/') ? path : '/' + path.replace(/^#/, ''))
  window.dispatchEvent(new PopStateEvent('popstate'))
}

async function flush() {
  for (let i = 0; i < 12; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

async function mount(hash: string) {
  route(hash)
  root = document.createElement('div')
  document.body.append(root)
  app = createApp(ExplorerApp)
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en }, missingWarn: false, fallbackWarn: false }))
  app.mount(root)
  await flush()
}

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset()
  localStorage.clear()
  explorerStore.current = ''
  closeTxModal()
  mocks.nodes.mockResolvedValue({ nodes: ['node-1', 'node-2'], count: 2, base_port: 19000 })
  mocks.tx.mockImplementation(async ({ tx_id }) => ({
    transaction: {
      tx_id,
      tx_type: 'Transaction',
      status: 'SUCCEED',
      executed_height: 12,
      from_address: addrA,
      value: '100',
      details: { token_address: FB_ASSET_ID },
    },
  }))
  mocks.block.mockResolvedValue({
    block: { height: 12, block_hash: 'block-12', block_reward: '1000000000', transactions: [{ tx_id: txA, tx_type: 'Transaction', status: 'SUCCEED' }], txs: [] },
  })
  mocks.address.mockResolvedValue({ account: { address: addrA, balances: {}, nonce: 0 } })
  mocks.tokens.mockResolvedValue({ tokens: [{ address: FB_ASSET_ID, symbol: 'FB', decimals: 8 }] })
  mocks.history.mockResolvedValue({ txs: [], total_count: 0 })
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  root = undefined
  closeTxModal()
  explorerStore.current = ''
  route('#search')
})

describe('global tx detail modal & detail back trail', () => {
  it('opens tx modal over the active tab without unmounting it, dropping WS, or changing hash', async () => {
    await mount('#recent_txs')
    await vi.waitFor(() => expect(mocks.subscribe).toHaveBeenCalledWith('recent_txs', expect.anything(), expect.any(Function)))
    const push = mocks.subscribe.mock.calls.find(call => call[0] === 'recent_txs')![2] as (data: any) => void
    push({ txs: [{ tx_id: txA, tx_type: 'Transaction', status: 'SUCCEED', from_address: addrA, executed_height: 12 }] })
    await flush()

    const row = root!.querySelector<HTMLTableRowElement>('.rtp-row')!
    row.tabIndex = 0
    row.focus()
    row.click()

    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] h1')?.textContent).toBe(txA))
    const dialog = root!.querySelector<HTMLDialogElement>('[data-testid="global-tx-modal"]')!
    expect(dialog.open).toBe(true)
    expect(window.location.pathname).toBe('/recent_txs')
    expect(root!.querySelector('.rtp-row')).toBe(row)
    expect(mocks.unsubscribe).not.toHaveBeenCalled()
    expect(mocks.tx).toHaveBeenCalledTimes(1)
    expect(mocks.tx.mock.calls[0]![0]).toEqual({ node: 'auto', tx_id: txA })
    expect(dialog.querySelector('select')).toBeNull()
    expect(dialog.querySelector<HTMLAnchorElement>('[data-testid="global-tx-standalone"]')?.getAttribute('href')).toBe(`/tx/${txA}`)

                                             
    dialog.querySelector<HTMLButtonElement>('[data-testid="global-tx-close"]')!.click()
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    expect(document.activeElement).toBe(row)
    expect(window.location.pathname).toBe('/recent_txs')
    expect(mocks.unsubscribe).not.toHaveBeenCalled()
  })

  it('intercepts plain left-click on #tx links, preserves modifier/middle clicks, and layers above native dialogs', async () => {
    await mount('#recent_txs')
    await flush()

                                                                          
    const hostDialog = document.createElement('dialog')
    const link = document.createElement('a')
    link.href = `/tx/${txA}?node=node-1`
    link.textContent = txA
    hostDialog.appendChild(link)
    root!.appendChild(hostDialog)
    hostDialog.showModal()

                                                                              
    for (const init of [{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      let reachedTarget = false
      let intercepted = false
      link.addEventListener('click', e => { reachedTarget = true; intercepted = e.defaultPrevented; e.preventDefault() }, { once: true })
      link.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, ...init }))
      expect(reachedTarget).toBe(true)
      expect(intercepted).toBe(false)
      expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    }

                                                                                 
    const plainEv = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 })
    link.dispatchEvent(plainEv)
    expect(plainEv.defaultPrevented).toBe(true)
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] h1')?.textContent).toBe(txA))
    const txDialog = root!.querySelector<HTMLDialogElement>('[data-testid="global-tx-modal"]')!
    expect(txDialog.open).toBe(true)
    expect(hostDialog.open).toBe(true)

                                                                                            
    const heading = txDialog.querySelector('h1')!
    heading.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    txDialog.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).not.toBeNull()

                                                                                             
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    expect(hostDialog.open).toBe(true)

                                                              
    openTxModal(txB, 'node-1')
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] h1')?.textContent).toBe(txB))
    const reopened = root!.querySelector<HTMLDialogElement>('[data-testid="global-tx-modal"]')!
    reopened.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    expect(hostDialog.open).toBe(true)
    hostDialog.close()

                                                                                            
    const invalidLink = document.createElement('a')
    invalidLink.href = '/tx/bad'
    root!.appendChild(invalidLink)
    let invalidReached = false
    let invalidIntercepted = false
    invalidLink.addEventListener('click', e => { invalidReached = true; invalidIntercepted = e.defaultPrevented; e.preventDefault() }, { once: true })
    invalidLink.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))
    expect(invalidReached).toBe(true)
    expect(invalidIntercepted).toBe(false)
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
  })

  it('closes the modal on same-hash link click, standalone link navigation, and explorer backend switch', async () => {
    await mount('#block/12?node=node-1')
    await vi.waitFor(() => expect(root!.querySelector('.table-row')).not.toBeNull())

                                                                                                      
    root!.querySelector<HTMLTableRowElement>('.table-row')!.click()
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] h1')?.textContent).toBe(txA))
    expect(window.location.pathname + window.location.search).toBe('/block/12?node=node-1')
    expect(root!.querySelector('[data-detail-kind="block"]')).not.toBeNull()

                                                                                                  
    const sameBlockLink = root!.querySelector<HTMLAnchorElement>('[data-testid="global-tx-modal"] a[href="/block/12?node=node-1"]')!
    expect(sameBlockLink).not.toBeNull()
    sameBlockLink.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()

                                                                                                                         
    root!.querySelector<HTMLTableRowElement>('.table-row')!.click()
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-standalone"]')).not.toBeNull())
    const permalink = root!.querySelector<HTMLAnchorElement>('[data-testid="global-tx-standalone"]')!
    const permEv = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 })
    permalink.dispatchEvent(permEv)
    expect(permEv.defaultPrevented).toBe(true)
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    expect(root!.querySelector('[data-detail-kind="tx"]')).not.toBeNull()
    expect(root!.querySelector('.detail-toolbar select')).toBeNull()
    expect(root!.querySelector('.detail-toolbar a[data-tx-standalone]')?.getAttribute('href')).toBe(`/tx/${txA}?node=node-1`)
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/block/12?node=node-1')

                                                                                                    
    route(`#tx/${txB}?node=auto`)
    await vi.waitFor(() => expect(mocks.tx).toHaveBeenLastCalledWith({ node: 'auto', tx_id: txB }, expect.any(AbortSignal)))
    expect(root!.querySelector('.detail-toolbar select')).toBeNull()
    expect(root!.querySelector('.detail-toolbar a[data-tx-standalone]')?.getAttribute('href')).toBe(`/tx/${txB}`)

                                                                                
    openTxModal(txB, 'node-1')
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"]')).not.toBeNull())
    explorerStore.current = 'https://explorer-2.example'
    await flush()
    expect(root!.querySelector('[data-testid="global-tx-modal"]')).toBeNull()
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/search')
  })

  it('rejects invalid tx ids and unknown nodes in the modal without issuing fetchTx', async () => {
    await mount('#recent_txs')
    await flush()

    openTxModal('not-a-tx', 'node-1')
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] [role="alert"]')?.textContent).toContain('Invalid transaction ID'))
    expect(mocks.tx).not.toHaveBeenCalled()

    openTxModal(txA, 'unknown:19000')
    await vi.waitFor(() => expect(root!.querySelector('[data-testid="global-tx-modal"] [role="alert"]')?.textContent).toContain('Node is unavailable'))
    expect(mocks.tx).not.toHaveBeenCalled()

    closeTxModal()
    route(`#tx/${txA}?node=unknown:19000`)
    await vi.waitFor(() => expect(root!.querySelector('[data-detail-kind="tx"] [role="alert"]')?.textContent).toContain('Node is unavailable'))
    expect(root!.querySelector('.detail-toolbar select')).toBeNull()
    expect(mocks.tx).not.toHaveBeenCalled()
  })

  it('tracks multi-hop standalone detail returns without overwriting origin on node switch', async () => {
    await mount('#recent_txs')
    await flush()

    route('#block/12?node=node-1')
    await vi.waitFor(() => expect(root!.querySelector('[data-detail-kind="block"]')).not.toBeNull())
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/recent_txs')
    expect(root!.querySelector('.detail-toolbar a')?.textContent).toContain('Back')
    expect(root!.querySelector('.detail-toolbar a')?.textContent).not.toContain('Back to list')

                                                            
    route('#block/12?node=node-2')
    await flush()
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/recent_txs')

                                                                             
    route(`#address/${addrA}?node=node-2`)
    await vi.waitFor(() => expect(root!.querySelector('[data-detail-kind="address"]')).not.toBeNull())
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/block/12?node=node-2')

    route('#block/12?node=node-2')
    await flush()
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/recent_txs')

                                                                                    
    const assetsTab = Array.from(root!.querySelectorAll<HTMLButtonElement>('.nav-btn'))
      .find(btn => btn.textContent?.includes('My assets'))!
    expect(assetsTab).toBeDefined()
    assetsTab.click()
    await flush()
    route('#block/12?node=node-2')
    await vi.waitFor(() => expect(root!.querySelector('[data-detail-kind="block"]')).not.toBeNull())
    expect(root!.querySelector('.detail-toolbar a')?.getAttribute('href')).toBe('/assets')
  })
})
