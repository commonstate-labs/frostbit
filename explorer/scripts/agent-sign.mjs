#!/usr/bin/env node
                                                                                    
                                                                                           
                                                                      
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { SigningKey, Wallet, getBytes, sha256 } from 'ethers'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const SCHEMA_PATH = path.resolve(SCRIPT_DIR, '../../txverify/local20_wallet_actions.json')
const ACTION_SCHEMA = JSON.parse(fs.readFileSync(SCHEMA_PATH, 'utf8'))
const DEFAULT_FEE_RAW = '1000'
const SIGN_ALGO_SECP256K1_DEX = 1
const utf8 = new TextEncoder()

export function formatSignedFB(raw) {
  const digits = String(raw).padStart(9, '0')
  return `${digits.slice(0, -8)}.${digits.slice(-8)}`
}

export function buildEip712TypedData(intent, { chainId = 51025, networkName = 'FrostBit', feeRaw = DEFAULT_FEE_RAW } = {}) {
  const spec = ACTION_SCHEMA[intent.action]
  if (!spec) throw new Error(`Unsupported wallet action: ${intent.action}`)
  const types = [
    { name: 'account', type: 'address' },
    { name: 'feeFB', type: 'string' },
    { name: 'nonce', type: 'uint64' },
    { name: 'validUntilHeight', type: 'uint64' },
  ]
  const message = {
    account: intent.account,
    feeFB: formatSignedFB(feeRaw),
    nonce: String(intent.nonce),
    validUntilHeight: String(intent.valid_until_height),
  }
  for (const [name, , kind, fallback] of spec.fields) {
    const rawVal = intent.fields[name]
    const value = rawVal == null || (rawVal === '' && fallback !== '') ? fallback : String(rawVal)
    const fieldName = kind === 'fb' ? `${name}FB` : name
    types.push({ name: fieldName, type: 'string' })
    message[fieldName] = kind === 'fb' ? formatSignedFB(value) : value
  }
  return {
    domain: { name: networkName, version: '1', chainId: Number(chainId) },
    primaryType: spec.primaryType,
    types: { [spec.primaryType]: types },
    message,
  }
}

class ProtoWriter {
  constructor() { this.chunks = []; this.total = 0 }
  push(bytes) { if (bytes?.length) { this.chunks.push(bytes); this.total += bytes.length } }
  varint(value) {
    let v = typeof value === 'bigint' ? value : BigInt(value)
    if (v < 0n) v = BigInt.asUintN(64, v)
    const out = []
    while (v >= 0x80n) { out.push(Number((v & 0x7fn) | 0x80n)); v >>= 7n }
    out.push(Number(v))
    this.push(Uint8Array.from(out))
  }
  tag(fieldNo, wireType) { this.varint((fieldNo << 3) | wireType) }
  uint(fieldNo, value) {
    if (!value) return
    const v = typeof value === 'bigint' ? value : BigInt(value)
    if (v !== 0n) { this.tag(fieldNo, 0); this.varint(v) }
  }
  bool(fieldNo, value) { if (value) { this.tag(fieldNo, 0); this.varint(1) } }
  bytes(fieldNo, value) { if (value?.length) { this.tag(fieldNo, 2); this.varint(value.length); this.push(value) } }
  string(fieldNo, value) { if (value) this.bytes(fieldNo, utf8.encode(value)) }
  message(fieldNo, encoded) { if (encoded?.length) this.bytes(fieldNo, encoded) }
  finish() {
    const out = new Uint8Array(this.total)
    let off = 0
    for (const c of this.chunks) { out.set(c, off); off += c.length }
    return out
  }
}

function encodeBaseMessage({ txId, fromAddress, publicKey, signature, fee, nonce, chainId }) {
  const entry = new ProtoWriter()
  entry.uint(1, SIGN_ALGO_SECP256K1_DEX)
  entry.bytes(2, publicKey)
  const pk = new ProtoWriter()
  pk.message(1, entry.finish())
  const w = new ProtoWriter()
  w.string(1, txId)
  w.string(2, fromAddress)
  w.message(4, pk.finish())
  w.bytes(5, signature)
  w.string(6, fee)
  w.uint(8, nonce)
  w.uint(10, chainId)
  return w.finish()
}

function encodeSessionAnyTx(baseBytes, payload) {
  const inner = new ProtoWriter()
  inner.message(1, baseBytes)
  let oneofField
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
    default:
      throw new Error(`Unsupported session tx kind: ${payload.kind}`)
  }
  const outer = new ProtoWriter()
  outer.message(oneofField, inner.finish())
  return outer.finish()
}

export function buildSignedSessionTx({ sessionAddress, signingHex, chainId = 51025, nonce, fee = DEFAULT_FEE_RAW, payload }) {
  if (!/^session:[0-9a-f]{32}$/.test(sessionAddress)) throw new Error('Invalid session:<32-hex> address')
  const key = new SigningKey(signingHex)
  const pubBytes = getBytes(key.compressedPublicKey)
  const unsignedBase = encodeBaseMessage({ fromAddress: sessionAddress, publicKey: pubBytes, fee, nonce: BigInt(nonce), chainId: BigInt(chainId) })
  const txId = sha256(encodeSessionAnyTx(unsignedBase, payload)).toLowerCase()
  const sig = key.sign(sha256(utf8.encode(txId)))
  const sig64 = new Uint8Array(64)
  const r = getBytes(sig.r)
  const s = getBytes(sig.s)
  sig64.set(r, 32 - r.length)
  sig64.set(s, 64 - s.length)
  const signedBase = encodeBaseMessage({ txId, fromAddress: sessionAddress, publicKey: pubBytes, signature: sig64, fee, nonce: BigInt(nonce), chainId: BigInt(chainId) })
  const rawBytes = encodeSessionAnyTx(signedBase, payload)
  return { txId, rawBytes, rawBase64: Buffer.from(rawBytes).toString('base64'), publicKeyHex: key.compressedPublicKey.toLowerCase() }
}

function parseFlags(argv) {
  const flags = {}
  for (let i = 0; i < argv.length; i++) {
    const token = argv[i]
    if (!token.startsWith('--')) continue
    const key = token.slice(2)
    if (i + 1 < argv.length && !argv[i + 1].startsWith('--')) flags[key] = argv[++i]
    else flags[key] = 'true'
  }
  return flags
}

async function postJSON(url, body) {
  const resp = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(15_000),
  })
  const data = await resp.json()
  if (!resp.ok || data?.error) throw new Error(data?.error || `HTTP ${resp.status}`)
  return data
}

async function runCli(argv) {
  const [mode, ...rest] = argv
  const f = parseFlags(rest)
  const base = String(f.base || 'https://frostbit.io').replace(/\/+$/, '')
  const node = f.node || 'auto'
  const chainId = Number(f['chain-id'] || 51025)
  const dryRun = f['dry-run'] === 'true'
  const signingHex = process.env.AGENT_SIGN_KEY || ''
  if (!/^0x[0-9a-fA-F]{64}$/.test(signingHex)) {
    throw new Error('Set AGENT_SIGN_KEY=0x<64-hex> in the environment (never pass keys in argv)')
  }

  if (mode === 'eip712') {
    const account = String(f.account || '').toLowerCase()
    const action = String(f.action || '')
    const fields = JSON.parse(f.fields || '{}')
    const quote = dryRun
      ? { nonce: f.nonce || '0', valid_until_height: f['valid-until-height'] || '100' }
      : await postJSON(`${base}/api/wallet/action/prepare`, { node, account, action, fields })
    const intent = { account, action, fields, nonce: String(quote.nonce), valid_until_height: String(quote.valid_until_height) }
    const typed = buildEip712TypedData(intent, { chainId, networkName: f['network-name'] || 'FrostBit' })
    const signature = await new Wallet(signingHex).signTypedData(typed.domain, typed.types, typed.message)
    if (dryRun) {
      console.log(JSON.stringify({ intent, typed, signature }, null, 2))
      return
    }
    const result = await postJSON(`${base}/api/wallet/action/submit`, { node, intent, signature })
    console.log(JSON.stringify(result, null, 2))
    return
  }

  if (mode === 'session') {
    const sessionAddress = String(f['session-address'] || '')
    const kind = String(f.kind || '')
    const payload = { kind, ...JSON.parse(f.payload || '{}') }
    let nonce = f.nonce
    if (nonce === undefined) {
      if (dryRun) nonce = '0'
      else {
        const q = await postJSON(`${base}/api/wallet/nonce`, { node, address: sessionAddress })
        nonce = String(q.pending_nonce ?? q.nonce)
      }
    }
    const signed = buildSignedSessionTx({ sessionAddress, signingHex, chainId, nonce, fee: f.fee || DEFAULT_FEE_RAW, payload })
    if (dryRun) {
      console.log(JSON.stringify({ tx_id: signed.txId, tx_base64: signed.rawBase64, public_key: signed.publicKeyHex }, null, 2))
      return
    }
    const result = await postJSON(`${base}/api/session/submittx`, { node, tx: signed.rawBase64 })
    if (!result.ok) throw new Error(result.error || 'session tx rejected')
    console.log(JSON.stringify(result, null, 2))
    return
  }

  console.error('Usage: AGENT_SIGN_KEY=0x... node scripts/agent-sign.mjs <eip712|session> [flags]')
  process.exitCode = 1
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runCli(process.argv.slice(2)).catch((err) => {
    console.error(`error: ${err.message}`)
    process.exit(1)
  })
}
