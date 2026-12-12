import { reactive, readonly } from 'vue'
import type { InjectedProvider } from './externalWallet'
import { baseHttp } from './explorerStore'
import { activeWalletChainId, activeWalletNetworkName, isLocal20Node, local20ChainId, local20Network, local20NetworkConfigured, local20WalletNode } from './local20Network'
import { prepareLocal20WitnessRegistration, submitLocal20WitnessRegistration } from './local20WitnessRegistration'
import { local20WalletActionTypedData, prepareLocal20WalletAction, submitLocal20WalletAction, type WalletTransactionDescription } from './local20WalletActions'

export type Local20WalletID = string

export interface DiscoveredLocal20Wallet {
  id: Local20WalletID
  name: string
  rdns?: string
  icon?: string
}

export interface Local20TransactionOptions {
  signal?: AbortSignal
  onSubmitting?: () => void
}

export interface Local20ImportAsset {
  address: string
  symbol: string
  decimals: number
  image?: string
}

export interface Local20BatchProgress {
  total: number
  completed: number
  accepted: number
  failed: number
}

export interface Local20BatchResult extends Local20BatchProgress {
  stopped: boolean
  error?: unknown
}

export { local20ChainId, local20NetworkConfigured } from './local20Network'

export const local20WalletNames: Record<string, string> = { metamask: 'MetaMask', okx: 'OKX Wallet', injected: 'Browser Wallet' }

const state = reactive({ address: '', chainId: '', walletId: '' as Local20WalletID, busy: false })
export const local20Wallet = readonly(state)

type EvmProvider = InjectedProvider & {
  providers?: EvmProvider[]
  isMetaMask?: boolean
  isOkxWallet?: boolean
  isOKXWallet?: boolean
  isRabby?: boolean
  isTrust?: boolean
  isPhantom?: boolean
}

const announcedProviders = new Map<string, EvmProvider>()
const discoveredMeta = reactive<DiscoveredLocal20Wallet[]>([])
export const discoveredLocal20Wallets = readonly(discoveredMeta)
const MAX_WALLET_ICON_BYTES = 65536
const RASTER_ICON_RE = /^data:image\/(?:png|jpeg|webp|gif);base64,[A-Za-z0-9+/=]+$/i
const SVG_ICON_RE = /^data:image\/svg\+xml;base64,([A-Za-z0-9+/=]+)$/i
const UNSAFE_SVG_RE = /<(?:script|foreignobject|iframe|object|embed)\b|javascript:|vbscript:|\son[a-z]+\s*=|href\s*=\s*["']\s*https?:/i
const SAFE_RDNS_RE = /^[a-z0-9](?:[a-z0-9.-]{0,126}[a-z0-9])?$/i
const SAFE_WALLET_ID_RE = /^[a-z0-9](?:[a-z0-9._-]{0,126}[a-z0-9])?$/i

export function sanitizeWalletIconDataUri(raw: unknown): string | undefined {
  if (typeof raw !== 'string') return undefined
  const trimmed = raw.trim()
  if (!trimmed || trimmed.length > MAX_WALLET_ICON_BYTES) return undefined
  if (RASTER_ICON_RE.test(trimmed)) return trimmed
  const svgMatch = SVG_ICON_RE.exec(trimmed)
  if (!svgMatch) return undefined
  try {
    const decoded = atob(svgMatch[1])
    if (UNSAFE_SVG_RE.test(decoded)) return undefined
    return trimmed
  } catch {
    return undefined
  }
}

export function getLocal20WalletName(id: string): string {
  if (!id) return ''
  const found = discoveredMeta.find(w => w.id === id)
  if (found?.name) return found.name
  return local20WalletNames[id] ?? id
}

export function getLocal20WalletIcon(id: string): string | undefined {
  return discoveredMeta.find(w => w.id === id)?.icon
}

function upsertDiscoveredMeta(entry: DiscoveredLocal20Wallet) {
  const idx = discoveredMeta.findIndex(w => w.id === entry.id)
  if (idx >= 0) discoveredMeta[idx] = { ...discoveredMeta[idx], ...entry, icon: entry.icon ?? discoveredMeta[idx].icon }
  else discoveredMeta.push(entry)
}
const STORAGE_KEY = 'dex_local20_wallet_id'
const RECOVERY_DELAYS_MS = [300, 1000, 2500] as const
const WAKE_THROTTLE_MS = 1500
let discoveryStarted = false
let unbind: (() => void) | undefined
let generation = 0
let restoreEpoch = 0
let selectedProvider: EvmProvider | undefined
let preferredWalletId: Local20WalletID | '' = ''
let restoreInFlight = false
let recoveryPending = false
let retryStep = 0
let retryTimer: ReturnType<typeof setTimeout> | undefined
let detachTemporaryConnect: (() => void) | undefined
let lastWakeRestoreAt = 0
let sessionMountCount = 0
let unbindSessionEvents: (() => void) | undefined

function isProvider(value: unknown): value is EvmProvider {
  return typeof value === 'object' && value !== null && typeof (value as EvmProvider).request === 'function'
}

function isWalletID(value: unknown): value is Local20WalletID {
  return typeof value === 'string' && SAFE_WALLET_ID_RE.test(value)
}

function normalizeEip6963Id(rdns: unknown): string {
  if (typeof rdns !== 'string') return ''
  const clean = rdns.trim().toLowerCase()
  if (!SAFE_RDNS_RE.test(clean)) return ''
  if (clean === 'io.metamask') return 'metamask'
  if (clean === 'com.okx.wallet') return 'okx'
  return clean
}

function readStoredWallet(): Local20WalletID | '' {
  try {
    if (typeof localStorage === 'undefined') return ''
    const raw = localStorage.getItem(STORAGE_KEY)
    return isWalletID(raw) ? raw : ''
  } catch { return '' }
}

function writeStoredWallet(id: Local20WalletID | '') {
  try {
    if (typeof localStorage === 'undefined') return
    if (id) localStorage.setItem(STORAGE_KEY, id)
    else localStorage.removeItem(STORAGE_KEY)
  } catch {                                                          }
}

function stopRecovery() {
  if (retryTimer !== undefined) { clearTimeout(retryTimer); retryTimer = undefined }
  retryStep = 0
  detachTemporaryConnect?.()
  detachTemporaryConnect = undefined
  recoveryPending = false
}

export function discoverLocal20Wallets() {
  if (!discoveryStarted) {
    discoveryStarted = true
    window.addEventListener('eip6963:announceProvider', (event: Event) => {
      const detail = (event as CustomEvent<{ info?: { rdns?: string; name?: string; icon?: string }; provider?: unknown }>).detail
      if (!isProvider(detail?.provider)) return
      const id = normalizeEip6963Id(detail.info?.rdns)
      if (!id) return
      if (!announcedProviders.has(id)) announcedProviders.set(id, detail.provider)
      const rawName = typeof detail.info?.name === 'string' ? detail.info.name.trim().slice(0, 48) : ''
      upsertDiscoveredMeta({
        id,
        rdns: detail.info?.rdns?.trim().toLowerCase(),
        name: local20WalletNames[id] ?? (rawName || id),
        icon: sanitizeWalletIconDataUri(detail.info?.icon),
      })
      if (local20NetworkConfigured && recoveryPending && !selectedProvider && !state.busy && preferredWalletId === id) {
        void trySilentRestore(id).then(result => { if (result === 'empty') stopRecovery() })
      }
    })
  }
  window.dispatchEvent(new Event('eip6963:requestProvider'))
}

function findFallbackInjectedProvider(): EvmProvider | undefined {
  const injected = window.ethereum as EvmProvider | undefined
  if (!isProvider(injected)) return undefined
  if (injected === window.okxwallet) return undefined
  for (const known of announcedProviders.values()) {
    if (known === injected) return undefined
  }
  const candidates = [...new Set(injected.providers ?? [injected])].filter(isProvider)
  const nonMetaMaskOrOkx = candidates.filter(p => (
    p !== window.okxwallet && !p.isOkxWallet && !p.isOKXWallet && !Array.from(announcedProviders.values()).includes(p)
  ))
  return nonMetaMaskOrOkx.length === 1 && !nonMetaMaskOrOkx[0].isMetaMask ? nonMetaMaskOrOkx[0] : undefined
}

export function listAvailableLocal20Wallets(): DiscoveredLocal20Wallet[] {
  discoverLocal20Wallets()
  const result: DiscoveredLocal20Wallet[] = [
    { id: 'metamask', name: local20WalletNames.metamask },
    { id: 'okx', name: local20WalletNames.okx },
  ]
  const seen = new Set<string>(['metamask', 'okx'])
  for (const w of discoveredMeta) {
    if (seen.has(w.id)) continue
    seen.add(w.id)
    result.push({ ...w })
  }
  if (!seen.has('injected') && findFallbackInjectedProvider()) {
    result.push({ id: 'injected', name: local20WalletNames.injected })
  }
  return result
}

function findProvider(id: Local20WalletID): EvmProvider | undefined {
  discoverLocal20Wallets()
  const announced = announcedProviders.get(id)
  if (announced) return announced
  if (id === 'okx') return isProvider(window.okxwallet) ? window.okxwallet : undefined
  if (id === 'injected') return findFallbackInjectedProvider()
  if (id !== 'metamask') return undefined
  const injected = window.ethereum as EvmProvider | undefined
  const candidates = [...new Set(injected?.providers ?? [injected])].filter(provider => (
    isProvider(provider) && provider.isMetaMask && provider !== window.okxwallet
    && !provider.isOkxWallet && !provider.isOKXWallet && !provider.isRabby && !provider.isTrust && !provider.isPhantom
  ))
  return candidates.length === 1 ? candidates[0] : undefined
}

function getProvider(id: Local20WalletID): EvmProvider {
  const provider = findProvider(id)
  if (provider) return provider
  throw new Local20WalletError('missing', id)
}

type WalletErrorKind = 'disabled' | 'busy' | 'missing' | 'account' | 'chain' | 'changed' | 'asset' | 'ledger' | 'rpc'

class Local20WalletError extends Error {
  constructor(readonly kind: WalletErrorKind, readonly id?: Local20WalletID) {
    super(kind)
  }
}

function errorCode(error: unknown): number {
  if (!error || typeof error !== 'object') return 0
  const record = error as { code?: unknown; data?: { code?: unknown; originalError?: { code?: unknown } } }
  return Number(record.data?.originalError?.code ?? record.data?.code ?? record.code ?? 0)
}

export function local20WalletErrorMessage(error: unknown, english: boolean): string {
  const code = errorCode(error)
  if (code === 4001) return english ? 'Request cancelled in wallet.' : '已在钱包中取消。'
  if (code === 4100) {
    return english
      ? 'Wallet is not authorized for this account. Unlock or reconnect your wallet and try again.'
      : '钱包尚未授权当前账户签名，请在钱包扩展中解锁或重新连接后重试。'
  }
  if (error instanceof Local20WalletError) {
    switch (error.kind) {
      case 'disabled': return english ? 'Wallet transactions are not configured for this Explorer network.' : '当前 Explorer 网络尚未配置钱包交易。'
      case 'busy': return english ? 'Finish the current wallet request first.' : '请先完成当前钱包请求。'
      case 'missing': {
        const name = error.id ? getLocal20WalletName(error.id) : ''
        return english ? `${name} browser extension was not detected.` : `未检测到 ${name} 浏览器扩展。`
      }
      case 'account': return english ? 'Select an Ethereum account in the wallet.' : '请在钱包里选一个以太坊账户。'
      case 'chain': {
        const net = activeWalletNetworkName()
        const cid = activeWalletChainId()
        return english ? `Switch the wallet to ${net} (${cid}).` : `请将钱包切换到 ${net}（${cid}）。`
      }
      case 'ledger': {
        const net = activeWalletNetworkName()
        return english
          ? `The wallet could not verify this ${net} ledger. Set its RPC to ${local20Network?.rpcOrigin} and retry.`
          : `无法确认钱包连接到当前 ${net} 账本。请在钱包中将 RPC 改为 ${local20Network?.rpcOrigin} 后重试。`
      }
      case 'rpc': return english ? `This ${activeWalletNetworkName()} RPC is unavailable. Try again shortly.` : `当前 ${activeWalletNetworkName()} RPC 暂不可用，请稍后重试。`
      case 'changed': return english ? 'The wallet account or network changed. Try again.' : '钱包账户或网络已变更，请重试。'
      case 'asset': return english ? 'The asset has incomplete wallet metadata.' : '该资产的钱包导入信息不完整。'
    }
  }
  const message = error && typeof error === 'object' ? (error as { message?: unknown }).message : error
  return typeof message === 'string' && message.trim()
    ? message.trim().slice(0, 240)
    : english ? 'Wallet request failed.' : '钱包请求失败。'
}

function accountOf(accounts: unknown): string {
  const first = Array.isArray(accounts) ? accounts[0] : undefined
  return typeof first === 'string' && /^0x[\da-f]{40}$/i.test(first) ? first.toLowerCase() : ''
}

function chainOf(chain: unknown): string {
  return typeof chain === 'string' && /^0x[\da-f]{1,16}$/i.test(chain)
    ? `0x${BigInt(chain).toString(16)}`
    : ''
}

async function readChain(provider: EvmProvider): Promise<string> {
  return chainOf(await provider.request({ method: 'eth_chainId' }))
}

async function switchLocal20Chain(provider: EvmProvider) {
  if (!local20Network) throw new Local20WalletError('disabled')
  if (await readChain(provider) === local20ChainId) return
  const switchRequest = { method: 'wallet_switchEthereumChain', params: [{ chainId: local20ChainId }] }
  try {
    await provider.request(switchRequest)
  } catch (error) {
    if (errorCode(error) !== 4902) throw error
    await provider.request({
      method: 'wallet_addEthereumChain',
      params: [{
        chainId: local20ChainId,
        chainName: activeWalletNetworkName(),
        nativeCurrency: { name: 'FrostBit', symbol: 'FB', decimals: 18 },
        rpcUrls: [local20Network.rpcOrigin],
        blockExplorerUrls: [local20Network.explorerOrigin],
      }],
    })
    if (await readChain(provider) !== local20ChainId) await provider.request(switchRequest)
  }
  if (await readChain(provider) !== local20ChainId) throw new Local20WalletError('chain')
}

function finalizedBlock(value: unknown) {
  if (!value || typeof value !== 'object') return undefined
  const { number, hash } = value as { number?: unknown; hash?: unknown }
  if (typeof number !== 'string' || !/^0x[1-9a-f][0-9a-f]{0,15}$/i.test(number)
    || typeof hash !== 'string' || !/^0x[0-9a-f]{64}$/i.test(hash)) return undefined
  return { number: number.toLowerCase(), hash: hash.toLowerCase() }
}

async function checkWalletLedger(provider: EvmProvider) {
  if (!local20Network?.verifyLedger) return
                                                                                
                                                
  let expected: ReturnType<typeof finalizedBlock>
  try {
    const response = await fetch(local20Network.rpcOrigin, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'eth_getBlockByNumber', params: ['latest', false] }),
      credentials: 'omit',
      redirect: 'error',
      signal: AbortSignal.timeout(5_000),
    })
    if (response.ok) expected = finalizedBlock((await response.json())?.result)
  } catch {                                                            }
  if (!expected) throw new Local20WalletError('rpc')

  let actual: ReturnType<typeof finalizedBlock>
  try {
    actual = finalizedBlock(await provider.request({
      method: 'eth_getBlockByNumber', params: [expected.number, false],
    }))
  } catch {                                                         }
  if (actual?.number !== expected.number || actual.hash !== expected.hash) throw new Local20WalletError('ledger')
}

function detachSession() {
  generation++
  unbind?.()
  unbind = undefined
  selectedProvider = undefined
  state.address = ''
  state.chainId = ''
  state.walletId = ''
}

function bindProvider(id: Local20WalletID, provider: EvmProvider, address: string, chainId: string) {
  unbind?.()
  const active = ++generation
  const accountsChanged = (accounts: unknown) => {
    if (active === generation) state.address = accountOf(accounts)
  }
  const chainChanged = (chain: unknown) => {
    if (active === generation) state.chainId = chainOf(chain)
  }
  const disconnected = () => {
    if (active !== generation) return
    detachSession()
    if (local20NetworkConfigured && preferredWalletId === id) startRecovery(id, provider)
  }
  provider.on?.('accountsChanged', accountsChanged)
  provider.on?.('chainChanged', chainChanged)
  provider.on?.('disconnect', disconnected)
  unbind = () => {
    provider.removeListener?.('accountsChanged', accountsChanged)
    provider.removeListener?.('chainChanged', chainChanged)
    provider.removeListener?.('disconnect', disconnected)
  }
  state.walletId = id
  state.chainId = chainId
  state.address = address
  selectedProvider = provider
}

async function trySilentRestore(id: Local20WalletID): Promise<'connected' | 'empty' | 'retryable' | 'aborted'> {
  if (!local20NetworkConfigured || state.busy || restoreInFlight || preferredWalletId !== id) return 'aborted'
  const startGen = generation
  const startRestore = restoreEpoch
  restoreInFlight = true
  try {
    const provider = findProvider(id)
    if (!provider) return 'retryable'
    const address = accountOf(await provider.request({ method: 'eth_accounts' }))
    if (generation !== startGen || restoreEpoch !== startRestore || state.busy || preferredWalletId !== id) return 'aborted'
    if (!address) return 'empty'
    const chainId = await readChain(provider)
    if (generation !== startGen || restoreEpoch !== startRestore || state.busy || preferredWalletId !== id) return 'aborted'
    if (!chainId) return 'retryable'
    stopRecovery()
    bindProvider(id, provider, address, chainId)
    return 'connected'
  } catch {
    return 'retryable'
  } finally {
    restoreInFlight = false
  }
}

function scheduleRecoveryRetry(id: Local20WalletID) {
  if (!recoveryPending || retryTimer !== undefined || state.busy || preferredWalletId !== id || selectedProvider) return
  if (retryStep >= RECOVERY_DELAYS_MS.length) { stopRecovery(); return }
  const delay = RECOVERY_DELAYS_MS[retryStep++]
  retryTimer = setTimeout(() => {
    retryTimer = undefined
    if (!recoveryPending || preferredWalletId !== id || selectedProvider) return
    void trySilentRestore(id).then(result => {
      if (result === 'empty') { stopRecovery(); return }
      if (result === 'retryable' && recoveryPending && preferredWalletId === id && !selectedProvider) {
        scheduleRecoveryRetry(id)
      }
    })
  }, delay)
}

function startRecovery(id: Local20WalletID, lostProvider?: EvmProvider) {
  stopRecovery()
  recoveryPending = true
  retryStep = 0
  if (lostProvider?.on && lostProvider?.removeListener) {
    const onConnect = () => {
      if (!recoveryPending || preferredWalletId !== id || selectedProvider || state.busy) return
      void trySilentRestore(id).then(result => { if (result === 'empty') stopRecovery() })
    }
    lostProvider.on('connect', onConnect)
    detachTemporaryConnect = () => lostProvider.removeListener?.('connect', onConnect)
  }
  if (!state.busy) scheduleRecoveryRetry(id)
}

async function withWalletRequest<T>(action: () => Promise<T>): Promise<T> {
  if (!local20NetworkConfigured) throw new Local20WalletError('disabled')
  if (state.busy) throw new Local20WalletError('busy')
  state.busy = true
  try {
    return await action()
  } finally {
    state.busy = false
    if (local20NetworkConfigured && recoveryPending && !selectedProvider && retryTimer === undefined && preferredWalletId) {
      scheduleRecoveryRetry(preferredWalletId)
    }
  }
}

async function checkWalletContext(provider: EvmProvider, address: string) {
  const accounts = await provider.request({ method: 'eth_accounts' })
  if (accountOf(accounts) !== address || await readChain(provider) !== local20ChainId) {
    throw new Local20WalletError('changed')
  }
}

async function readOrRequestWalletAccount(provider: EvmProvider): Promise<string> {
  const current = accountOf(await provider.request({ method: 'eth_accounts' }))
  const address = current || accountOf(await provider.request({ method: 'eth_requestAccounts' }))
  if (!address) throw new Local20WalletError('account')
  return address
}

function validateImportAsset(asset: Local20ImportAsset) {
  if (!/^0x[\da-f]{40}$/i.test(asset.address) || !asset.symbol.trim() || asset.symbol.length > 11
    || !Number.isInteger(asset.decimals) || asset.decimals < 0 || asset.decimals > 255) {
    throw new Local20WalletError('asset')
  }
}

async function watchLocal20Asset(provider: EvmProvider, asset: Local20ImportAsset): Promise<boolean> {
  return await provider.request({
    method: 'wallet_watchAsset',
    params: {
      type: 'ERC20',
      options: {
        address: asset.address,
        symbol: asset.symbol,
        decimals: asset.decimals,
        ...(asset.image ? { image: asset.image } : {}),
      },
    },
  }) === true
}

export async function connectLocal20Wallet(id: Local20WalletID): Promise<void> {
  return withWalletRequest(async () => {
    restoreEpoch++
    stopRecovery()
    const start = generation
    const provider = getProvider(id)
    const address = accountOf(await provider.request({ method: 'eth_requestAccounts' }))
    if (!address) throw new Local20WalletError('account')
    await switchLocal20Chain(provider)
    await checkWalletLedger(provider)
    await checkWalletContext(provider, address)
    if (generation !== start) throw new Local20WalletError('changed')
    preferredWalletId = id
    writeStoredWallet(id)
    restoreEpoch++
    bindProvider(id, provider, address, local20ChainId)
  })
}

export async function restoreLocal20Wallet(): Promise<boolean> {
  if (!local20NetworkConfigured) return false
  const id = preferredWalletId || readStoredWallet()
  if (!id) return false
  preferredWalletId = id
  return (await trySilentRestore(id)) === 'connected'
}

export function mountLocal20WalletSession(): () => void {
  if (!local20NetworkConfigured) return () => {}
  sessionMountCount++
  if (!unbindSessionEvents) {
    const onWake = () => {
      if (!local20NetworkConfigured || state.address || state.busy || restoreInFlight) return
      const now = Date.now()
      if (now - lastWakeRestoreAt < WAKE_THROTTLE_MS) return
      const id = preferredWalletId || readStoredWallet()
      if (!id) return
      lastWakeRestoreAt = now
      preferredWalletId = id
      void trySilentRestore(id)
    }
    const onVisible = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible') onWake()
    }
    window.addEventListener('focus', onWake)
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisible)
    unbindSessionEvents = () => {
      window.removeEventListener('focus', onWake)
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisible)
    }
  }
  discoverLocal20Wallets()
  const pref = preferredWalletId || readStoredWallet()
  if (pref && !selectedProvider && !state.busy) {
    preferredWalletId = pref
    void trySilentRestore(pref).then(result => {
      if (result === 'retryable' && preferredWalletId === pref && !selectedProvider && sessionMountCount > 0) {
        startRecovery(pref)
      }
    })
  }
  let disposed = false
  return () => {
    if (disposed) return
    disposed = true
    if (--sessionMountCount <= 0) {
      sessionMountCount = 0
      unbindSessionEvents?.()
      unbindSessionEvents = undefined
      stopRecovery()
    }
  }
}

export function disconnectLocal20Wallet() {
  restoreEpoch++
  stopRecovery()
  preferredWalletId = ''
  writeStoredWallet('')
  detachSession()
}

async function withLocal20SigningContext<T>(
  node: string | undefined,
  address: string,
  options: { signal?: AbortSignal; switchNetwork?: boolean },
  operation: (provider: EvmProvider, assertActive: () => void) => Promise<T>,
): Promise<T> {
  return withWalletRequest(async () => {
    const { signal } = options
    const provider = selectedProvider
    if (!provider || !state.walletId || !address) throw new Local20WalletError('account')
    const start = generation
    const backend = baseHttp()
    if ((node !== undefined && !isLocal20Node(node)) || (backend && backend !== window.location.origin)) {
      throw new Local20WalletError('disabled')
    }
    let changed = false
    let requireLocalChain = !options.switchNetwork
    const listeners: [string, (value: unknown) => void][] = [
      ['disconnect', () => { changed = true }],
      ['accountsChanged', value => { if (accountOf(value) !== address) changed = true }],
      ['chainChanged', value => { if (requireLocalChain && chainOf(value) !== local20ChainId) changed = true }],
    ]
    function assertActive() {
      signal?.throwIfAborted()
      if (changed || generation !== start || state.address !== address || (requireLocalChain && state.chainId !== local20ChainId) || baseHttp() !== backend) {
        throw new Local20WalletError('changed')
      }
    }
    const watchContext = provider.on && provider.removeListener
    try {
      if (watchContext) for (const [event, listener] of listeners) provider.on?.(event, listener)
      assertActive()
      if (options.switchNetwork) {
        await switchLocal20Chain(provider)
        await checkWalletContext(provider, address)
        assertActive()
        state.chainId = local20ChainId
        requireLocalChain = true
      }
      await checkWalletLedger(provider)
      assertActive()
      return await operation(provider, assertActive)
    } finally {
      if (watchContext) for (const [event, listener] of listeners) provider.removeListener?.(event, listener)
    }
  })
}

async function signTypedDataWithReauth(
  provider: EvmProvider,
  address: string,
  payloadJson: string,
  assertActive: () => void,
): Promise<unknown> {
  try {
    return await provider.request({ method: 'eth_signTypedData_v4', params: [address, payloadJson] })
  } catch (err) {
    if (errorCode(err) !== 4100) throw err
    assertActive()
    const authorized = accountOf(await provider.request({ method: 'eth_requestAccounts' }))
    if (!authorized) throw err
    if (authorized !== address) throw new Local20WalletError('changed')
    assertActive()
    await checkWalletContext(provider, address)
    assertActive()
    return provider.request({ method: 'eth_signTypedData_v4', params: [address, payloadJson] })
  }
}

export async function registerLocal20Witness(
  node: string,
  address: string,
  amount: string,
  options: { signal: AbortSignal; onSigning?: () => void; onSubmitting?: () => void },
) {
  node = local20WalletNode(node)
  return withLocal20SigningContext(node, address, options, async (provider, assertActive) => {
    const { signal } = options
    const { intent, typedData } = await prepareLocal20WitnessRegistration(node, address, amount, signal)
    assertActive()
    await checkWalletContext(provider, address)
    assertActive()
    options.onSigning?.()
    assertActive()
    const signature = await signTypedDataWithReauth(provider, address, JSON.stringify(typedData), assertActive)
    assertActive()
    await checkWalletContext(provider, address)
    assertActive()
    options.onSubmitting?.()
    assertActive()
    return submitLocal20WitnessRegistration(node, intent, signature, signal)
  })
}

export async function sendLocal20WalletTransaction(node: string, description: WalletTransactionDescription, options: Local20TransactionOptions = {}) {
  node = local20WalletNode(node)
  const address = state.address
  return withLocal20SigningContext(node, address, { ...options, switchNetwork: true }, async (provider, assertActive) => {
    const intent = await prepareLocal20WalletAction(node, address, description)
    assertActive()
    await checkWalletContext(provider, address)
    assertActive()
    const signature = await signTypedDataWithReauth(
      provider, address, JSON.stringify(local20WalletActionTypedData(intent)), assertActive,
    )
    assertActive()
    await checkWalletContext(provider, address)
    assertActive()
    return submitLocal20WalletAction(node, intent, signature, () => {
      assertActive()
      options.onSubmitting?.()
      assertActive()
    })
  })
}

export async function importLocal20Assets(
  id: Local20WalletID,
  assets: readonly Local20ImportAsset[],
  options: { signal?: AbortSignal; onProgress?: (progress: Local20BatchProgress) => void } = {},
): Promise<Local20BatchResult> {
  return withWalletRequest(async () => {
    const pending = new Map<string, Local20ImportAsset>()
    for (const asset of assets) {
      validateImportAsset(asset)
      const address = asset.address.toLowerCase()
      if (!pending.has(address)) pending.set(address, { ...asset })
    }

    const progress = { total: pending.size, completed: 0, accepted: 0, failed: 0 }
    const finish = (stopped: boolean, error?: unknown): Local20BatchResult => (
      { ...progress, stopped, ...(error === undefined ? {} : { error }) }
    )
    if (options.signal?.aborted) return finish(true)
    const provider = getProvider(id)
    const start = generation
    let account = ''
    let chainSelected = false
    let changed = false
    const listeners: [string, (value: unknown) => void][] = [
      ['disconnect', () => { changed = true }],
      ['accountsChanged', value => { if (account && accountOf(value) !== account) changed = true }],
      ['chainChanged', value => { if (chainSelected && chainOf(value) !== local20ChainId) changed = true }],
    ]
    function checkActive() {
      options.signal?.throwIfAborted()
      if (changed || generation !== start) throw new Local20WalletError('changed')
    }
    const guarded: EvmProvider = {
      request(args) {
        checkActive()
        return provider.request(args)
      },
    }

    const watchContext = provider.on && provider.removeListener
    try {
      if (watchContext) for (const [event, listener] of listeners) provider.on?.(event, listener)
      account = await readOrRequestWalletAccount(guarded)
      await switchLocal20Chain(guarded)
      chainSelected = true
      await checkWalletLedger(guarded)
      checkActive()
      if (!pending.size) await checkWalletContext(guarded, account)

      async function prompt(asset: Local20ImportAsset) {
        let accepted = false
        let stopped = false
        let error: unknown
        try {
          accepted = await watchLocal20Asset(provider, asset)
          stopped = !accepted
          if (stopped) error = { code: 4001 }
        } catch (failure) {
          error = failure
          stopped = [4001, 4100, 4200, 4900, 4901, -32601, -32002, -32004].includes(errorCode(failure))
        }
        progress.completed++
        if (accepted) progress.accepted++
        else progress.failed++
        options.onProgress?.({ ...progress })
        return { stopped, error }
      }

      let lastError: unknown
      if (id === 'metamask' && pending.size) {
        await checkWalletContext(guarded, account)
        checkActive()
                                                                              
                                                                                
        const group = await Promise.allSettled(Array.from(pending.values(), prompt))
        for (const result of group) {
          if (result.status === 'rejected') return finish(true, result.reason)
          if (result.value.stopped) return finish(true, result.value.error)
          lastError = result.value.error ?? lastError
        }
        checkActive()
      } else {
        for (const asset of pending.values()) {
          await checkWalletContext(guarded, account)
          checkActive()
          const result = await prompt(asset)
          if (result.stopped) return finish(true, result.error)
          lastError = result.error ?? lastError
          checkActive()
        }
      }
      return finish(false, lastError)
    } catch (error) {
      return finish(true, options.signal?.aborted ? undefined : error)
    } finally {
      if (watchContext) for (const [event, listener] of listeners) provider.removeListener?.(event, listener)
    }
  })
}
