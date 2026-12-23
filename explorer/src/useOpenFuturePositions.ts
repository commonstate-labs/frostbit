import { ref, shallowRef, watch } from 'vue'
import { createSubscriptionTimeout, refreshSubscription, unsubscribe, useWebSocket } from './useWebSocket'

interface PositionContext {
  owner: string
  node: string
}

interface OpenPositionRequest extends PositionContext {
  id: string
}

interface OpenPositionsOptions {
  context: () => PositionContext | null
  message: (kind: 'timeout' | 'disconnected' | 'invalid') => string
  formatError: (error: string) => string
}

                                                                                
                                                                                 
export function useOpenFuturePositions<T extends { status: string }>(options: OpenPositionsOptions) {
  const positions = shallowRef<T[]>([])
  const loading = ref(false)
  const error = ref('')
  const prefix = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
  let sequence = 0
  let active: OpenPositionRequest | null = null
  let disposed = false
  const { connected } = useWebSocket()
  const timeout = createSubscriptionTimeout(() => {
    if (!isCurrent()) return
    loading.value = false
    error.value = options.message('timeout')
                                                                                
                                                                         
  })

  function isCurrent(requestID?: unknown) {
    const context = options.context()
    return !disposed && active !== null && context !== null &&
      active.owner === context.owner && active.node === context.node &&
      (requestID === undefined || requestID === active.id)
  }

  function receive(data: any) {
    if (typeof data?.request_id !== 'string' || !isCurrent(data.request_id)) return
    timeout.clear()
    loading.value = false
    if (typeof data.error === 'string' && data.error) {
      positions.value = []
      error.value = options.formatError(data.error)
    } else if (!Array.isArray(data.positions) || data.positions.some((position: unknown) =>
      !position || typeof position !== 'object' || typeof (position as { status?: unknown }).status !== 'string')) {
      positions.value = []
      error.value = options.message('invalid')
    } else {
      positions.value = data.positions.filter((position: T) => position.status === 'OPEN')
      error.value = ''
    }
  }

  function clear() {
    timeout.clear()
    active = null
    unsubscribe('my_positions', receive)
    positions.value = []
    loading.value = false
    error.value = ''
  }

  function refresh() {
    if (disposed) return
    const context = options.context()
    if (!context) {
      clear()
      return
    }
    active = { ...context, id: `${prefix}-${++sequence}` }
    loading.value = true
    error.value = ''
    timeout.restart()
    refreshSubscription('my_positions', {
      node: active.node, address: active.owner, status: 'OPEN',
      offset: '0', limit: '500', request_id: active.id, include_sessions: '1',
    }, receive)
  }

                                                                            
  const stopContext = watch(options.context, () => {
    clear()
    refresh()
  }, { immediate: true, flush: 'sync' })
  const stopConnection = watch(connected, (ready) => {
    if (!options.context() || disposed) return
    if (!ready) {
      timeout.clear()
      active = null
      positions.value = []
      loading.value = false
      error.value = options.message('disconnected')
    } else if (active) {
                                                                              
      if (loading.value) timeout.restart()
    } else {
      refresh()
    }
  })

  function dispose() {
    disposed = true
    stopContext()
    stopConnection()
    clear()
  }

  return { positions, loading, error, refresh, clear, dispose }
}
