import { reactive, watch, onUnmounted, type Ref } from 'vue'
import { wallet } from './walletStore'
import { baseHttp } from './explorerStore'
import { local20Wallet } from './local20Wallet'
import { activeWalletChainHex, isLocal20Node } from './local20Network'
import { cacheMessagePage, cachedGroup, messageScope, type MessagePage } from './userMessageCache'

export const messageHistory = reactive({ address: '', network: '', version: 0, gap: false, error: '', syncing: false })

                                                                              
                                                                              
export function useMessageHistory(node: Ref<string>) {
  let generation = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined
  const stop = watch([
    () => wallet.connected ? wallet.address : '',
    () => local20Wallet.chainId,
    () => activeWalletChainHex(),
    () => isLocal20Node(node.value),
    () => baseHttp(),
    node,
  ], () => {
    const current = ++generation
    clearTimeout(timer); controller?.abort()
    Object.assign(messageHistory, { address: '', network: '', gap: false, error: '', syncing: false })
    const address = wallet.connected ? wallet.address.toLowerCase() : ''
    const backend = baseHttp()
    const chainHex = activeWalletChainHex()
    if (!address || local20Wallet.chainId !== chainHex || !isLocal20Node(node.value) || (backend && backend !== window.location.origin)) return
    messageHistory.address = address
    const bookmark = `frostbit-message-network/${backend || window.location.origin}/${chainHex}/${address}`
    try { messageHistory.network = localStorage.getItem(bookmark) || '' } catch {                                                 }
    messageHistory.version++
    async function get(params: Record<string, string>): Promise<MessagePage> {
      controller = new AbortController()
      const timeout = setTimeout(() => controller?.abort(), 8000)
      try {
        const response = await fetch(`${backend}/api/user/activity?${new URLSearchParams({ address, ...params })}`, { signal: controller.signal })
        if (!response.ok) throw new Error(`Message sync HTTP ${response.status}`)
        return await response.json() as MessagePage
      } finally { clearTimeout(timeout) }
    }
    async function poll() {
      messageHistory.syncing = true
      try {
        const catalog = await get({ catalog: '1' })
        if (current !== generation) return
        if (catalog.address.toLowerCase() !== address || !catalog.network_id || !Array.isArray(catalog.groups)) return
        if (messageHistory.network !== catalog.network_id) { messageHistory.network = catalog.network_id; messageHistory.gap = false; messageHistory.version++ }
        try { localStorage.setItem(bookmark, catalog.network_id) } catch {                                       }
        messageHistory.gap ||= catalog.partial
        const scope = messageScope(catalog.network_id, address)
        for (const group of catalog.groups) {
          const previous = await cachedGroup(scope, group.kind)
          if (current !== generation) return
          messageHistory.gap ||= !!previous?.gap
          if (previous?.last === group.last) continue
          const page = await get({ kind: group.kind, limit: '100' })
          if (current !== generation) return
          if (page.network_id !== catalog.network_id || page.address.toLowerCase() !== address) throw new Error('Message network changed; retrying')
          const coverage = page.groups.find(g => g.kind === group.kind)
          if (!coverage) throw new Error('Missing message coverage')
          const gap = await cacheMessagePage(page, coverage)
          messageHistory.gap ||= gap
          messageHistory.version++
        }
        messageHistory.error = ''
      } catch {
        if (current === generation) messageHistory.error = 'userActivity.cacheUnavailable'
      } finally {
        if (current === generation) { messageHistory.syncing = false; timer = setTimeout(poll, 10000) }
      }
    }
    void poll()
  }, { immediate: true })
  onUnmounted(() => { generation++; stop(); clearTimeout(timer); controller?.abort() })
}
