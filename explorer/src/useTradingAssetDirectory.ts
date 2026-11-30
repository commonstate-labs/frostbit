import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { APIRequestError, fetchMarketOrientation, fetchTokens, type TokenInfo } from './api'
import { enrichAsset } from './assetMetadata'
import { FB_ASSET_ID, GENESIS_ASSET_METADATA } from '../../shared/assetMetadata.mjs'

export const defaultQuoteID = GENESIS_ASSET_METADATA.find(asset => asset.metadata.icon_asset === 'ETH.USDT')?.address

export const TRADING_ASSET_PAGE_SIZE = 256

                                                                            
                                                                        
export function useTradingAssetDirectory(
  node: Ref<string>, base: Ref<string>, quote: Ref<string>,
  text: (zh: string, en: string) => string,
  active?: Ref<boolean>,
) {
  const pageTokens = ref<TokenInfo[]>([])
  const selectedTokens = ref<TokenInfo[]>([])
  const loading = ref(false)
  const error = ref('')
  const resolving = ref(false)
  const selectionError = ref('')
  const cursor = ref('')
  const nextCursor = ref('')
  let pageGeneration = 0
  let selectionGeneration = 0
  let pageController: AbortController | undefined
  let selectionController: AbortController | undefined
  let disposed = false

  const options = computed(() => [...new Map(
    [...pageTokens.value, ...selectedTokens.value].map(token => [token.address, token]),
  ).values()])
  const pageNumber = computed(() => Math.floor(Number(cursor.value || 0) / TRADING_ASSET_PAGE_SIZE) + 1)
  const hasPrevious = computed(() => Number(cursor.value || 0) > 0)

  function cancelSelection() {
    selectionGeneration++
    selectionController?.abort()
    resolving.value = false
  }

  function retainSelected() {
    const ids = new Set([base.value.trim(), quote.value.trim()])
    selectedTokens.value = options.value.filter(token => ids.has(token.address))
  }

  watch([base, quote], () => {
    cancelSelection()
    selectionError.value = ''
  }, { flush: 'sync' })
                                                                          
                                                                  
  watch([base, quote], retainSelected)

  async function loadPage(target = '') {
    pageController?.abort()
    cancelSelection()
    const generation = ++pageGeneration
    const currentNode = node.value
    if (!currentNode || disposed) return
    const controller = new AbortController()
    pageController = controller
    loading.value = true
    error.value = ''
    try {
      const result = await fetchTokens(currentNode, {
        type: 'all', limit: TRADING_ASSET_PAGE_SIZE, ...(target ? { cursor: target } : {}),
      }, controller.signal)
      if (disposed || controller.signal.aborted || generation !== pageGeneration || currentNode !== node.value) return
      if (result.error) throw new Error(result.error)
      if (result.tokens.length > TRADING_ASSET_PAGE_SIZE) throw new Error(text('资产目录超过单页上限', 'Asset page exceeds its limit'))
      const next = result.next_cursor || ''
      if (next && (!/^\d+$/.test(next) || !Number.isSafeInteger(Number(next)) || Number(next) <= Number(target || 0))) {
        throw new Error(text('资产目录分页无效', 'Invalid asset page cursor'))
      }
      retainSelected()
      pageTokens.value = result.tokens
      cursor.value = target
      nextCursor.value = next
      if (!base.value && pageTokens.value.length) {
        base.value = pageTokens.value.find(token => token.address === FB_ASSET_ID)?.address || pageTokens.value[0].address
      }
      if (!quote.value && pageTokens.value.length > 1) {
        quote.value = pageTokens.value.find(token => token.address !== base.value && token.address === defaultQuoteID)?.address
          || pageTokens.value.find(token => token.address !== base.value)?.address || ''
      }
      retainSelected()
    } catch (cause) {
      if (disposed || controller.signal.aborted || generation !== pageGeneration || currentNode !== node.value) return
      error.value = cause instanceof Error ? cause.message : text('资产加载失败', 'Unable to load assets')
    } finally {
      if (generation === pageGeneration) loading.value = false
    }
  }

  async function resolveSelection(): Promise<{ pair: string, base: string, quote: string } | null> {
    cancelSelection()
    selectionError.value = ''
    const currentNode = node.value
    const baseID = base.value.trim()
    const quoteID = quote.value.trim()
    if (!currentNode || !baseID || !quoteID || disposed) return null
    if (baseID === quoteID) {
      selectionError.value = text('两个资产不能相同', 'Assets must differ')
      return null
    }
    const generation = selectionGeneration
    const controller = new AbortController()
    selectionController = controller
    resolving.value = true
    try {
      const result = await fetchMarketOrientation(currentNode, baseID, quoteID, controller.signal)
      if (disposed || controller.signal.aborted || generation !== selectionGeneration || currentNode !== node.value
        || baseID !== base.value.trim() || quoteID !== quote.value.trim()) return null
      selectedTokens.value = result.tokens.map(token => enrichAsset(token))
      return { pair: result.pair, base: result.base_token, quote: result.quote_token }
    } catch (cause) {
      if (!disposed && !controller.signal.aborted && generation === selectionGeneration && currentNode === node.value) {
        selectionError.value = cause instanceof APIRequestError && cause.status === 404
          ? text('所选资产尚未登记，请检查完整资产 ID', 'Selected assets are not registered; check their full asset IDs')
          : cause instanceof Error ? cause.message : text('资产验证失败', 'Unable to verify assets')
      }
      return null
    } finally {
      if (generation === selectionGeneration) resolving.value = false
    }
  }

  watch(node, () => {
    pageGeneration++
    pageController?.abort()
    cancelSelection()
    pageTokens.value = []
    selectedTokens.value = []
    cursor.value = ''
    nextCursor.value = ''
    error.value = ''
    selectionError.value = ''
    loading.value = false
    base.value = ''
    quote.value = ''
    if (!active || active.value) void loadPage()
  }, { immediate: true, flush: 'sync' })

  if (active) {
    watch(active, on => { if (on) void loadPage(cursor.value) })
  }

  onScopeDispose(() => {
    disposed = true
    pageGeneration++
    pageController?.abort()
    cancelSelection()
  })

  return {
    pageTokens, options, loading, error, resolving, selectionError, pageNumber, hasPrevious, nextCursor,
    refresh: () => loadPage(cursor.value),
    retry: () => loadPage(),
    previous: () => loadPage(String(Math.max(0, Number(cursor.value || 0) - TRADING_ASSET_PAGE_SIZE))),
    next: () => nextCursor.value ? loadPage(nextCursor.value) : Promise.resolve(),
    resolveSelection,
  }
}
