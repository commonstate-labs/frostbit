import { reactive } from 'vue'
import { SigningKey, getBytes, hexlify, randomBytes, sha256 } from 'ethers'
import { isCanonicalSessionAddress } from './dexAccountAddress'
import { activeWalletChainId } from './local20Network'
import { local20WalletActionFeeRaw } from './local20WalletActions'
import { fetchSessionNonce, submitSessionRawTx, type SessionRecord } from './v11Api'

const SESSION_STORAGE_KEY = 'frostbit.session_keys.v1'
const SIGN_ALGO_SECP256K1_DEX = 1
export const SESSION_PENDING_GRACE_MS = 120_000
const utf8 = new TextEncoder()

export interface LocalSessionKeyEntry {
  owner: string
  sessionId: string
  sessionAddress: string
  privateKeyHex: string
  publicKeyHex: string                                           
  allowedPairs: string[]
  maxLeverage: number
  expiresAtHeight: number
  createdAt: number
  status?: 'pending' | 'active'
  createTxId?: string
}

                                                                                             

class ProtoWriter {
  private readonly chunks: Uint8Array[] = []
  private total = 0

  private push(bytes: Uint8Array) {
    if (!bytes.length) return
    this.chunks.push(bytes)
    this.total += bytes.length
  }

  private varint(value: number | bigint) {
    let v = typeof value === 'bigint' ? value : BigInt(value)
    if (v < 0n) v = BigInt.asUintN(64, v)
    const out: number[] = []
    while (v >= 0x80n) {
      out.push(Number((v & 0x7fn) | 0x80n))
      v >>= 7n
    }
    out.push(Number(v))
    this.push(Uint8Array.from(out))
  }

  private tag(fieldNo: number, wireType: number) {
    this.varint((fieldNo << 3) | wireType)
  }

  uint(fieldNo: number, value: number | bigint | undefined) {
    if (!value) return
    const v = typeof value === 'bigint' ? value : BigInt(value)
    if (v === 0n) return
    this.tag(fieldNo, 0)
    this.varint(v)
  }

  bool(fieldNo: number, value: boolean | undefined) {
    if (!value) return
    this.tag(fieldNo, 0)
    this.varint(1)
  }

  bytes(fieldNo: number, value: Uint8Array | undefined) {
    if (!value || !value.length) return
    this.tag(fieldNo, 2)
    this.varint(value.length)
    this.push(value)
  }

  string(fieldNo: number, value: string | undefined) {
    if (!value) return
    this.bytes(fieldNo, utf8.encode(value))
  }

  message(fieldNo: number, encoded: Uint8Array) {
    if (!encoded.length) return
    this.bytes(fieldNo, encoded)
  }

  finish(): Uint8Array {
    const out = new Uint8Array(this.total)
    let offset = 0
    for (const c of this.chunks) {
      out.set(c, offset)
      offset += c.length
    }
    return out
  }
}

function encodePublicKeys(compressedPubKey: Uint8Array): Uint8Array {
                                                                                                             
  const entry = new ProtoWriter()
  entry.uint(1, SIGN_ALGO_SECP256K1_DEX)
  entry.bytes(2, compressedPubKey)
  const pk = new ProtoWriter()
  pk.message(1, entry.finish())
  return pk.finish()
}

function encodeBaseMessage(params: {
  txId?: string
  fromAddress: string
  publicKey: Uint8Array
  signature?: Uint8Array
  fee: string
  nonce: bigint
  chainId: bigint
}): Uint8Array {
  const w = new ProtoWriter()
  w.string(1, params.txId)
  w.string(2, params.fromAddress)
  w.message(4, encodePublicKeys(params.publicKey))
  w.bytes(5, params.signature)
  w.string(6, params.fee)
  w.uint(8, params.nonce)
  w.uint(10, params.chainId)
  return w.finish()
}

export type SessionTxPayload =
  | {
      kind: 'order'
      baseToken: string
      quoteToken: string
      op?: 'ADD' | 'REMOVE'
      opTargetId?: string
      amount?: string
      price?: string
      side?: 'BUY' | 'SELL'
      isMarket?: boolean
      maxSlippageBps?: number
    }
  | {
      kind: 'future_order'
      pair: string
      side: 'BUY' | 'SELL'
      quantity: string
      price: string
      leverage: number
      isClose?: boolean
      closePositionId?: string
      isMarket?: boolean
      maxSlippageBps?: number
    }
  | { kind: 'future_order_cancel'; orderId: string }
  | { kind: 'future_add_margin'; positionId: string; amount: string }
  | { kind: 'future_remove_margin'; positionId: string; amount: string }

function encodeAnyTx(baseBytes: Uint8Array, payload: SessionTxPayload): Uint8Array {
  const inner = new ProtoWriter()
  inner.message(1, baseBytes)
  let oneofField: number
  switch (payload.kind) {
    case 'order':
      oneofField = 4
      inner.string(2, payload.baseToken)
      inner.string(3, payload.quoteToken)
      inner.uint(4, payload.op === 'REMOVE' ? 1 : 0)
      inner.string(5, payload.opTargetId)
      inner.string(6, payload.amount)
      inner.string(7, payload.price)
      inner.uint(8, payload.side === 'SELL' ? 1 : 0)
      inner.bool(12, payload.isMarket)
      inner.uint(13, payload.maxSlippageBps)
      break
    case 'future_order':
      oneofField = 30
      inner.string(2, payload.pair)
      inner.uint(3, payload.side === 'SELL' ? 2 : 1)
      inner.string(4, payload.quantity)
      inner.string(5, payload.price)
      inner.uint(6, payload.leverage)
      inner.bool(7, payload.isClose)
      inner.string(8, payload.closePositionId)
      inner.bool(9, payload.isMarket)
      inner.uint(10, payload.maxSlippageBps)
      break
    case 'future_add_margin':
      oneofField = 31
      inner.string(2, payload.positionId)
      inner.string(3, payload.amount)
      break
    case 'future_remove_margin':
      oneofField = 32
      inner.string(2, payload.positionId)
      inner.string(3, payload.amount)
      break
    case 'future_order_cancel':
      oneofField = 42
      inner.string(2, payload.orderId)
      break
  }
  const outer = new ProtoWriter()
  outer.message(oneofField, inner.finish())
  return outer.finish()
}

function bytesToBase64(bytes: Uint8Array): string {
  let binary = ''
  for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]!)
  return btoa(binary)
}

function uint64BE(value: bigint): Uint8Array {
  const buf = new Uint8Array(8)
  let v = value
  for (let i = 7; i >= 0; i--) {
    buf[i] = Number(v & 0xffn)
    v >>= 8n
  }
  return buf
}

                                                                                  
export function deriveSessionId(chainId: number | bigint, owner: string, ownerNonce: number | bigint, pubKeyHex: string, algo = SIGN_ALGO_SECP256K1_DEX): string {
  const domain = utf8.encode('FrostBit:SessionID:v1\0')
  const ownerBytes = utf8.encode(owner)
  const pubBytes = getBytes(pubKeyHex)
  const preimage = new Uint8Array(domain.length + 8 + ownerBytes.length + 1 + 8 + 1 + pubBytes.length)
  let o = 0
  preimage.set(domain, o); o += domain.length
  preimage.set(uint64BE(BigInt(chainId)), o); o += 8
  preimage.set(ownerBytes, o); o += ownerBytes.length
  preimage[o++] = 0
  preimage.set(uint64BE(BigInt(ownerNonce)), o); o += 8
  preimage[o++] = algo & 0xff
  preimage.set(pubBytes, o)
  return sha256(preimage).slice(2, 34)
}

export function generateEphemeralSessionKeypair(): { privateKeyHex: string; publicKeyHex: string } {
  const privBytes = randomBytes(32)
  const privateKeyHex = hexlify(privBytes)
  const key = new SigningKey(privateKeyHex)
  return { privateKeyHex, publicKeyHex: key.compressedPublicKey.toLowerCase() }
}

export function buildSignedSessionTx(params: {
  sessionAddress: string
  privateKeyHex: string
  chainId: number | bigint
  nonce: number | bigint
  fee?: string
  payload: SessionTxPayload
}): { txId: string; rawBytes: Uint8Array; rawBase64: string; publicKeyHex: string } {
  if (!isCanonicalSessionAddress(params.sessionAddress)) {
    throw new Error('Invalid session address')
  }
  const key = new SigningKey(params.privateKeyHex)
  const pubBytes = getBytes(key.compressedPublicKey)
  const fee = params.fee || local20WalletActionFeeRaw
  const chainId = BigInt(params.chainId)
  const nonce = BigInt(params.nonce)

  const preimageBase = encodeBaseMessage({
    fromAddress: params.sessionAddress,
    publicKey: pubBytes,
    fee,
    nonce,
    chainId,
  })
  const preimageAnyTx = encodeAnyTx(preimageBase, params.payload)
  const txId = sha256(preimageAnyTx).toLowerCase()

  const sigDigest = sha256(utf8.encode(txId))
  const sigObj = key.sign(sigDigest)
  const r = getBytes(sigObj.r)
  const s = getBytes(sigObj.s)
  const sig64 = new Uint8Array(64)
  sig64.set(r, 32 - r.length)
  sig64.set(s, 64 - s.length)

  const signedBase = encodeBaseMessage({
    txId,
    fromAddress: params.sessionAddress,
    publicKey: pubBytes,
    signature: sig64,
    fee,
    nonce,
    chainId,
  })
  const rawBytes = encodeAnyTx(signedBase, params.payload)
  return { txId, rawBytes, rawBase64: bytesToBase64(rawBytes), publicKeyHex: key.compressedPublicKey.toLowerCase() }
}

                                                                                                      

function loadFromSessionStorage(): LocalSessionKeyEntry[] {
  if (typeof window === 'undefined' || !window.sessionStorage) return []
  try {
    const raw = window.sessionStorage.getItem(SESSION_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter(
      (x): x is LocalSessionKeyEntry =>
        Boolean(x && typeof x.owner === 'string' && typeof x.sessionId === 'string'
          && isCanonicalSessionAddress(x.sessionAddress)
          && typeof x.privateKeyHex === 'string' && /^0x[0-9a-f]{64}$/i.test(x.privateKeyHex)
          && typeof x.publicKeyHex === 'string' && Array.isArray(x.allowedPairs)),
    )
  } catch {
    return []
  }
}

function persistToSessionStorage(entries: LocalSessionKeyEntry[]) {
  if (typeof window === 'undefined' || !window.sessionStorage) return
  try {
    if (!entries.length) window.sessionStorage.removeItem(SESSION_STORAGE_KEY)
    else window.sessionStorage.setItem(SESSION_STORAGE_KEY, JSON.stringify(entries))
  } catch {                                   }
}

export const sessionKeyStore = reactive({
  entries: loadFromSessionStorage() as LocalSessionKeyEntry[],
  quickTradeEnabled: true,
})

export function saveLocalSessionKey(entry: LocalSessionKeyEntry) {
  const next = sessionKeyStore.entries.filter(
    e => !(e.owner.toLowerCase() === entry.owner.toLowerCase() && e.sessionId === entry.sessionId),
  )
  next.unshift({ ...entry, owner: entry.owner.toLowerCase(), publicKeyHex: entry.publicKeyHex.toLowerCase() })
  sessionKeyStore.entries = next
  persistToSessionStorage(next)
}

export function removeLocalSessionKey(sessionId: string) {
  const next = sessionKeyStore.entries.filter(e => e.sessionId !== sessionId)
  sessionKeyStore.entries = next
  persistToSessionStorage(next)
}

export function clearLocalSessionKeys(owner?: string) {
  const next = owner
    ? sessionKeyStore.entries.filter(e => e.owner.toLowerCase() !== owner.toLowerCase())
    : []
  sessionKeyStore.entries = next
  persistToSessionStorage(next)
}

                                                                     
                                                                                                                                        
                                                         
                                                                                                                                        
export function reconcileLocalSessionKeys(
  owner: string,
  chainSessions: SessionRecord[],
  failedTxIds?: ReadonlySet<string>,
  nowMs = Date.now(),
): { failedEntries: LocalSessionKeyEntry[]; expiredEntries: LocalSessionKeyEntry[] } {
  const lowerOwner = owner.toLowerCase()
  const activeByPub = new Map<string, SessionRecord>()
  const activeById = new Map<string, SessionRecord>()
  const closingByPub = new Map<string, SessionRecord>()
  const closingById = new Map<string, SessionRecord>()
  for (const s of chainSessions) {
    const pubKey = (s.session_public_key || '').toLowerCase()
    if (s.status === 'active') {
      activeById.set(s.session_id, s)
      if (pubKey) activeByPub.set(pubKey, s)
    } else if (s.status === 'closing') {
      closingById.set(s.session_id, s)
      if (pubKey) closingByPub.set(pubKey, s)
    }
  }
  const next: LocalSessionKeyEntry[] = []
  const failedEntries: LocalSessionKeyEntry[] = []
  const expiredEntries: LocalSessionKeyEntry[] = []
  for (const entry of sessionKeyStore.entries) {
    if (entry.owner.toLowerCase() !== lowerOwner) {
      next.push(entry)
      continue
    }
    const pubKey = entry.publicKeyHex.toLowerCase()
    const matchedActive = activeById.get(entry.sessionId) || activeByPub.get(pubKey)
    if (matchedActive) {
      next.push({
        ...entry,
        sessionId: matchedActive.session_id,
        sessionAddress: matchedActive.session_address,
        allowedPairs: matchedActive.allowed_pairs || [],
        maxLeverage: matchedActive.max_leverage || 0,
        expiresAtHeight: matchedActive.expires_at_height || 0,
        status: 'active',
      })
      continue
    }
    if (closingById.has(entry.sessionId) || closingByPub.has(pubKey)) {
      continue
    }
                                                                                                                  
    if (entry.status === 'pending') {
      if (entry.createTxId && failedTxIds?.has(entry.createTxId)) {
        failedEntries.push(entry)
        continue
      }
      if (nowMs - (entry.createdAt || 0) >= SESSION_PENDING_GRACE_MS) {
        expiredEntries.push(entry)
        continue
      }
      next.push(entry)
    }
  }
  sessionKeyStore.entries = next
  persistToSessionStorage(next)
  return { failedEntries, expiredEntries }
}

export function findLocalSessionForPair(owner: string, pair: string, requireLeverage = false, currentHeight?: number): LocalSessionKeyEntry | undefined {
  if (!owner || !pair) return undefined
  const lowerOwner = owner.toLowerCase()
  return sessionKeyStore.entries.find(
    e => e.owner.toLowerCase() === lowerOwner
      && e.status !== 'pending'
      && e.allowedPairs.includes(pair)
      && (!requireLeverage || e.maxLeverage > 0)
      && (!(currentHeight && currentHeight > 0) || !e.expiresAtHeight || e.expiresAtHeight > currentHeight),
  )
}

export function findLocalSessionByAddress(owner: string, sessionAddress: string): LocalSessionKeyEntry | undefined {
  if (!owner || !sessionAddress) return undefined
  const lowerOwner = owner.toLowerCase()
  return sessionKeyStore.entries.find(
    e => e.owner.toLowerCase() === lowerOwner
      && e.status !== 'pending'
      && e.sessionAddress === sessionAddress,
  )
}

export function listPendingLocalSessions(owner: string): LocalSessionKeyEntry[] {
  if (!owner) return []
  const lowerOwner = owner.toLowerCase()
  return sessionKeyStore.entries.filter(
    e => e.owner.toLowerCase() === lowerOwner && e.status === 'pending',
  )
}

const SESSION_NONCE_TTL_MS = 60_000
const lastSubmittedSessionNonces = new Map<string, { nonce: number; chainId: number; at: number }>()

export async function sendSessionKeyTransaction(
  node: string,
  entry: LocalSessionKeyEntry,
  payload: SessionTxPayload,
  signal?: AbortSignal,
): Promise<{ txId: string; sessionAddress: string; previewTicket?: string }> {
  const nonceResp = await fetchSessionNonce(node, entry.sessionAddress, signal)
  const chainId = nonceResp.chain_id || activeWalletChainId()
  const nonceKey = `${node}|${entry.sessionAddress}`
  const cached = lastSubmittedSessionNonces.get(nonceKey)
                                                                                                                                    
  const now = Date.now()
  const nonce = cached && cached.chainId === chainId && now - cached.at < SESSION_NONCE_TTL_MS && nonceResp.nonce <= cached.nonce
    ? cached.nonce + 1
    : nonceResp.nonce
  const signed = buildSignedSessionTx({
    sessionAddress: entry.sessionAddress,
    privateKeyHex: entry.privateKeyHex,
    chainId,
    nonce,
    payload,
  })
  let previewTicket: string | undefined
  try {
    const result = await submitSessionRawTx(node, signed.rawBase64, signal)
    previewTicket = result?.preview_ticket
  } catch (e: unknown) {
    if (String((e as { message?: string })?.message ?? e).toLowerCase().includes('nonce')) {
      lastSubmittedSessionNonces.delete(nonceKey)
    }
    throw e
  }
  lastSubmittedSessionNonces.set(nonceKey, { nonce, chainId, at: now })
  return { txId: signed.txId, sessionAddress: entry.sessionAddress, previewTicket }
}
