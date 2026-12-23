import { ref } from 'vue'

interface Local20Network {
  chainId: number
  chainHex: string
  networkName: string
  explorerPort: number
  rpcOrigin: string
  explorerOrigin: string
  nativeNode?: RegExp
  walletNode?: string
  expectedNodeAddress?: string
  verifyLedger: boolean
}

const KNOWN_WALLET_CHAINS: Record<number, string> = {
  50120: 'FrostBit Local20',
  51025: 'FrostBit',
}

                                                                             
                                                                        
const networks: readonly Local20Network[] = [
  {
    chainId: 50120,
    chainHex: '0xc3c8',
    networkName: 'FrostBit Local20',
    explorerPort: 18548,
    rpcOrigin: 'http://127.0.0.1:18546',
    explorerOrigin: 'http://127.0.0.1:18548',
    nativeNode: /^127\.0\.0\.1:160(?:0[0-9]|1[0-9])$/,
    verifyLedger: false,
  },
  {
    chainId: 50120,
    chainHex: '0xc3c8',
    networkName: 'FrostBit Local20',
    explorerPort: 22548,
    rpcOrigin: 'http://127.0.0.1:22546',
    explorerOrigin: 'http://127.0.0.1:22548',
    nativeNode: /^127\.0\.0\.1:2260[0-3]$/,
    verifyLedger: true,
  },
  {
    chainId: 50120,
    chainHex: '0xc3c8',
    networkName: 'FrostBit Local20',
    explorerPort: 22558,
    rpcOrigin: 'http://127.0.0.1:22556',
    explorerOrigin: 'http://127.0.0.1:22558',
    nativeNode: /^192\.168\.1\.4:246(?:0[0-9]|1[0-9]|2[01])$/,
    verifyLedger: true,
  },
]

const legacyNetwork = typeof window === 'undefined' ? undefined : networks.find(network => (
  window.location?.origin === network.explorerOrigin
  || window.location?.origin === `http://localhost:${network.explorerPort}`
))

export let local20Network: Readonly<Local20Network> | undefined = legacyNetwork
export let local20NetworkConfigured = !!local20Network
export let local20ChainId: string = legacyNetwork?.chainHex ?? '0xc3c8'
const networkRevision = ref(0)
let initialization: Promise<void> | undefined
const observationNodes = new Set<string>()
let defaultObservationNode = ''
let lastObservationNodes: string[] = []
let lastObservationSameOrigin = false

export function isLocal20NetworkConfigured(): boolean {
  void networkRevision.value
  return local20NetworkConfigured
}

export function getLocal20Network(): Readonly<Local20Network> | undefined {
  void networkRevision.value
  return local20Network
}

export function activeWalletChainId(): number {
  void networkRevision.value
  return local20Network?.chainId ?? 50120
}

export function activeWalletChainHex(): string {
  void networkRevision.value
  return local20Network?.chainHex ?? '0xc3c8'
}

export function activeWalletNetworkName(): string {
  void networkRevision.value
  return local20Network?.networkName ?? 'FrostBit Local20'
}

function applyObservationNodes(): boolean {
  if (!local20Network) return false
  const prevDefault = defaultObservationNode
  const prevNodes = Array.from(observationNodes)
  if (local20Network.walletNode) {
    observationNodes.clear()
    observationNodes.add(local20Network.walletNode)
    defaultObservationNode = local20Network.walletNode
    if (lastObservationSameOrigin) for (const node of lastObservationNodes) if (validNode(node)) observationNodes.add(node)
  } else {
    defaultObservationNode = lastObservationSameOrigin
      ? (lastObservationNodes.find(node => local20Network?.nativeNode?.test(node)) ?? '')
      : ''
  }
  return defaultObservationNode !== prevDefault
    || observationNodes.size !== prevNodes.length
    || prevNodes.some(node => !observationNodes.has(node))
}

function setNetwork(network: Readonly<Local20Network> | undefined) {
  if (!network && !local20Network) return
  local20Network = network
  local20NetworkConfigured = !!network
  local20ChainId = network?.chainHex ?? '0xc3c8'
  observationNodes.clear()
  defaultObservationNode = network?.walletNode ?? ''
  if (network?.walletNode) observationNodes.add(network.walletNode)
  if (network) applyObservationNodes()
  networkRevision.value++
}

function validNode(node: unknown): node is string {
  if (typeof node !== 'string' || node.length > 260) return false
  try {
    const url = new URL(`https://${node}`)
    return !!url.port && url.host === node && url.pathname === '/' && !url.username && !url.password && !url.search && !url.hash
  } catch { return false }
}

function runtimeNetwork(value: unknown): Readonly<Local20Network> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('Invalid wallet network')
  const config = value as Record<string, unknown>
  if (config.enabled === false) return legacyNetwork
  const expectedName = typeof config.chain_id === 'number' ? KNOWN_WALLET_CHAINS[config.chain_id] : undefined
  if (config.enabled !== true || !expectedName || typeof config.public_origin !== 'string'
    || typeof config.rpc_url !== 'string' || !validNode(config.wallet_node)
    || (config.network_name !== undefined && config.network_name !== expectedName)
    || typeof config.expected_node_address !== 'string' || !/^0x[0-9a-f]{40}$/.test(config.expected_node_address)
    || /^0x0{40}$/.test(config.expected_node_address)) throw new Error('Invalid wallet network')
  const origin = new URL(config.public_origin)
  const rpc = new URL(config.rpc_url)
  if (!['http:', 'https:'].includes(origin.protocol) || origin.origin !== config.public_origin
    || origin.origin !== window.location.origin || rpc.href !== config.rpc_url
    || rpc.origin !== origin.origin || rpc.pathname !== '/rpc' || rpc.search || rpc.hash || rpc.username || rpc.password) {
    throw new Error('Wallet network must use the current Explorer origin')
  }
  const chainId = config.chain_id as number
  return Object.freeze({
    chainId,
    chainHex: `0x${chainId.toString(16)}`,
    networkName: expectedName,
    explorerPort: Number(origin.port || (origin.protocol === 'https:' ? 443 : 80)),
    explorerOrigin: origin.origin,
    rpcOrigin: rpc.href,
    walletNode: config.wallet_node,
    expectedNodeAddress: config.expected_node_address,
    verifyLedger: true,
  })
}

                                                                              
                                                          
export function loadLocal20Network(): Promise<void> {
  if (initialization) return initialization
  setNetwork(undefined)
  initialization = (async () => {
    try {
      const response = await fetch('/api/wallet/network', {
        credentials: 'same-origin', redirect: 'error', cache: 'no-store', signal: AbortSignal.timeout(5_000),
      })
      if (!response.ok) throw new Error('Wallet network unavailable')
      const raw = await response.text()
      if (raw.length > 8_192) throw new Error('Oversized wallet network')
      setNetwork(runtimeNetwork(JSON.parse(raw)))
    } catch {
                                                                              
      setNetwork(undefined)
    }
  })()
  return initialization
}

                                                                                   
export function setLocal20ObservationNodes(nodes: readonly string[], sameOrigin: boolean) {
  lastObservationNodes = [...nodes]
  lastObservationSameOrigin = sameOrigin
  if (applyObservationNodes()) networkRevision.value++
}

export function isLocal20Node(node: string): boolean {
  void networkRevision.value
  if (!local20Network || !node) return false
  if (node === 'auto') {
    return local20Network.walletNode ? observationNodes.size > 0 : Boolean(defaultObservationNode)
  }
  return local20Network.walletNode ? observationNodes.has(node) : local20Network.nativeNode?.test(node) ?? false
}

export function local20WalletNode(selectedNode: string): string {
  if (local20Network?.walletNode) return local20Network.walletNode
  if (selectedNode === 'auto' && defaultObservationNode) return defaultObservationNode
  return selectedNode
}
