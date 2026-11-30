import { computed, onScopeDispose, ref, watch } from 'vue'
import { fetchToken, fetchTokens, type TokenInfo } from './api'
import type { TokenBalance } from './types'
import { wallet } from './walletStore'
import { baseHttp } from './explorerStore'
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'

function isBridgeToken(token: TokenInfo | undefined): token is TokenInfo {
  return Boolean(token && ['bridged', 'TOKEN_BRIDGED'].includes(token.type)
    && ['BTC', 'ETH', 'BNB', 'BASE', 'ARB', 'TRX'].includes(token.native_chain?.toUpperCase() || ''))
}

export async function fetchRegisteredBridgeToken(node: string, address: string, includeNetwork = false, signal?: AbortSignal): Promise<TokenInfo & { evm_chain_id?: string }> {
  const result = await fetchToken(node, address, { includeNetwork, signal })
  const token = result?.token
  if (result?.error) throw new Error(result.error)
  if (!isBridgeToken(token) || token.address !== address) {
    throw new Error('Asset is not a registered bridge token')
  }
  return { ...token, type: 'bridged' }
}

                                                                             
                                                                              
                                                                           
export function useBridgeHoldings(node: () => string, directory: () => TokenInfo[]) {
  const balances = ref<Record<string, TokenBalance> | null>(null)
  const tokens = ref<TokenInfo[]>([])
  const page = ref(0)
  const loading = ref(false)
  const error = ref('')
  const ids = computed(() => Object.entries(balances.value || {})
    .filter(([id, balance]) => id !== FB_ASSET_ID && /^\d+$/.test(balance?.balance || '') && BigInt(balance.balance!) > 0n)
    .map(([id]) => id).sort())
  const pages = computed(() => Math.max(1, Math.ceil(ids.value.length / 32)))
  const pageIDs = computed(() => ids.value.slice(page.value * 32, (page.value + 1) * 32))
  let controller: AbortController | undefined
  let generation = 0
  async function refresh() {
    controller?.abort()
    controller = new AbortController()
    const signal = controller.signal
    const seq = ++generation
    const currentNode = node()
    const known = new Map(directory().filter(isBridgeToken).map(token => [token.address, token]))
    const selected = [...pageIDs.value]
    tokens.value = selected.flatMap(id => known.has(id) ? [known.get(id)!] : [])
    error.value = ''
    const missing = selected.filter(id => !known.has(id))
    loading.value = missing.length > 0
    if (missing.length) {
      const unresolved = new Set(missing)
      try {
        const batch = await fetchTokens(currentNode, { addresses: missing }, signal)
        if (seq !== generation || signal.aborted) return
        for (const token of batch.tokens) {
          if (!unresolved.delete(token.address)) continue
          if (isBridgeToken(token)) tokens.value.push(token)
        }
      } catch {                                                                          }
      const direct = [...unresolved]
      for (let offset = 0; offset < direct.length; offset += 4) {
        if (seq !== generation || signal.aborted) return
        const group = direct.slice(offset, offset + 4)
        const results = await Promise.allSettled(group.map(id => fetchToken(currentNode, id, { includeNetwork: false, signal })))
        if (seq !== generation || signal.aborted) return
        for (const [index, result] of results.entries()) {
          const token = result.status === 'fulfilled' ? result.value?.token : undefined
          if (!token || token.address !== group[index]) {
            error.value = 'Could not verify registered bridge token'
          } else if (isBridgeToken(token)) {
            tokens.value.push({ ...token, type: 'bridged' })
          }
        }
      }
    }
    if (seq === generation) loading.value = false
  }
  watch(() => [node(), baseHttp(), wallet.address, wallet.connected], () => {
    controller?.abort(); generation++
    balances.value = null; tokens.value = []; page.value = 0; error.value = ''; loading.value = false
  }, { flush: 'sync' })
  watch(pages, count => { if (page.value >= count) page.value = count - 1 })
  watch(() => JSON.stringify([node(), baseHttp(), wallet.address, wallet.connected, pageIDs.value, directory().map(token => token.address)]), () => { void refresh() })
  onScopeDispose(() => { generation++; controller?.abort() })
  return { balances, tokens, page, pages, loading, error, refresh }
}
