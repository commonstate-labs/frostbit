import { ref, computed, watch } from 'vue'
import { baseWs, explorerStore } from './explorerStore'

type Callback = (data: any) => void

export function createSubscriptionTimeout(onTimeout: () => void, timeoutMs = 15_000) {
  let timer: ReturnType<typeof setTimeout> | null = null

  function clear() {
    if (timer === null) return
    clearTimeout(timer)
    timer = null
  }

  function restart() {
    clear()
    timer = setTimeout(() => {
      timer = null
      onTimeout()
    }, timeoutMs)
  }

  return { clear, restart }
}

                        
let ws: WebSocket | null = null
let reconnectTimer: number | null = null
let reconnectDelay = 1000
let connectionGeneration = 0
const connected = ref(false)

                                              
const subscriptions = new Map<string, { params: object; callbacks: Set<Callback>; lastHeight: number }>()

function getWSUrl(): string {
  return `${baseWs()}/api/ws`
}

                                                                                 
watch(() => explorerStore.current, () => {
                                                                            
  for (const sub of subscriptions.values()) {
    if ('preview_tickets' in sub.params) {
      const { preview_tickets, ...params } = sub.params
      sub.params = params
    }
  }
  const previous = ws
  connectionGeneration++
  ws = null
  connected.value = false
  reconnectDelay = 1000
  clearReconnect()
  if (previous) { try { previous.close() } catch {              } }
  connect()
}, { flush: 'sync' })

function clearReconnect() {
  if (reconnectTimer === null) return
  window.clearTimeout(reconnectTimer)
  reconnectTimer = null
}

function connect() {
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return
  clearReconnect()
  connected.value = false
  const generation = ++connectionGeneration
  const socket = new WebSocket(getWSUrl())
  ws = socket
  const isCurrent = () => ws === socket && generation === connectionGeneration

  socket.onopen = () => {
    if (!isCurrent()) return
    connected.value = true
    reconnectDelay = 1000
                                  
    for (const [topic, sub] of subscriptions) {
      sub.lastHeight = 0
      socket.send(JSON.stringify({ action: 'sub', topic, params: sub.params }))
    }
  }

  socket.onmessage = (e) => {
    if (!isCurrent()) return
    try {
      const msg = JSON.parse(e.data)
      const sub = subscriptions.get(msg.topic)
      if (!sub) return
                                                                            
                                                                         
      const params = sub.params as { optimistic?: string; node?: string; pair?: string }
      const preview = params.optimistic === '1'
      if (['snapshot', 'delta', 'finalized'].includes(msg.data?.kind) && typeof msg.data?.optimistic === 'boolean') {
        if (!preview || msg.data.node !== params.node || msg.data.pair !== params.pair) return
        if (msg.data.optimistic && msg.data.base_height < sub.lastHeight) return
        sub.callbacks.forEach(cb => cb(msg.data))
        return
      }
      if (typeof msg.height === 'number' && msg.height > 0) {
        if (msg.height < sub.lastHeight) return
        sub.lastHeight = msg.height
      }
      const payload = (msg.error || msg.code)
        ? (msg.data && typeof msg.data === 'object' && !Array.isArray(msg.data)
          ? { ...msg.data, error: msg.error || msg.data.error || msg.code, code: msg.code || msg.data.code }
          : { error: msg.error || msg.code, code: msg.code })
        : msg.data
      if (preview && msg.height && payload && !Array.isArray(payload)) payload.finalized_height = msg.height
      sub.callbacks.forEach(cb => cb(payload))
    } catch {              }
  }

  socket.onclose = () => {
    if (!isCurrent()) return
    connected.value = false
    ws = null
    scheduleReconnect(generation)
  }

  socket.onerror = () => {
    if (!isCurrent()) return
    socket.close()
  }
}

function scheduleReconnect(generation: number) {
  if (reconnectTimer !== null) return
  const jittered = Math.round(reconnectDelay * (0.75 + Math.random() * 0.5))
  const timer = window.setTimeout(() => {
    if (generation !== connectionGeneration || reconnectTimer !== timer) return
    reconnectTimer = null
    reconnectDelay = Math.min(reconnectDelay * 2, 15_000)
    connect()
  }, jittered)
  reconnectTimer = timer
}

function send(msg: object) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg))
}

export function preconnect() {
  connect()
}

export function subscribe(topic: string, params: object, callback: Callback) {
  updateSubscription(topic, params, callback, false)
}

export function refreshSubscription(topic: string, params: object, callback: Callback) {
  updateSubscription(topic, params, callback, true)
}

function updateSubscription(topic: string, params: object, callback: Callback, forceRefresh: boolean) {
  connect()
  let sub = subscriptions.get(topic)
  if (sub) {
                                  
    if (forceRefresh || JSON.stringify(sub.params) !== JSON.stringify(params)) {
      sub.params = params
      sub.lastHeight = 0
      send({ action: 'sub', topic, params })
    }
    sub.callbacks.add(callback)
  } else {
    subscriptions.set(topic, { params, callbacks: new Set([callback]), lastHeight: 0 })
    send({ action: 'sub', topic, params })
  }
}

export function unsubscribe(topic: string, callback?: Callback) {
  const sub = subscriptions.get(topic)
  if (!sub) return
  if (callback) {
    sub.callbacks.delete(callback)
    if (sub.callbacks.size > 0) return
  }
  subscriptions.delete(topic)
  send({ action: 'unsub', topic })
}

export function useWebSocket() {
  return { subscribe, refreshSubscription, unsubscribe, connected: computed(() => connected.value) }
}
