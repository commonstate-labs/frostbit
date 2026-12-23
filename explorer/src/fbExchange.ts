import { ZeroAddress } from 'ethers'
import { FB_ASSET_ID } from '../../shared/assetMetadata.mjs'
import type { AddressResponse, FBExchangeAssetConfig, FBExchangeChainConfig, FBExchangeConfig } from './types'
import { isCanonicalDexAccountAddress } from './dexAccountAddress'
import { claimTronBase58, normalizeClaimAddress, unsignedInteger } from './withdrawClaim'

export const FB_EXCHANGE_DECIMALS = 8
export const FB_EXCHANGE_PRICE_SCALE_DECIMALS = 8
export const FB_EXCHANGE_MIN_RAW = 100_000_000n
export const FB_EXCHANGE_DEFAULT_MEMO_PREFIX = 'FB:'
export const FB_EXCHANGE_MEMO_BYTES = 45

const EVM_CHAINS = new Set(['eth', 'bnb', 'base', 'arb'])

export interface EncodedFBExchangeMemo {
  memoText: string
  memoHex: string
  memoRawHex: string
}

export interface EVMExchangeTx {
  chainID: string
  to: string
  value: string
  data: string
}

export interface TRONExchangeIntent {
  chain: 'trx'
  chainID?: string
  network?: string
  to: string
  amountRaw: string
  amountDisplay: string
  symbol: string
  memoText: string
}

export interface BTCExchangeOrder {
  chain: 'btc'
  network?: string
  receiveAddress: string
  amountRaw: string
  amountDisplay: string
  symbol: string
  memoText: string
  memoHex: string
  memoRawHex: string
  opReturnScriptHex: string
}

export function isEVMExchangeChain(chain: string): boolean {
  return EVM_CHAINS.has(chain.trim().toLowerCase())
}

export function tronChainIDForNetwork(network?: string): string | undefined {
  const key = (network || '').trim().toLowerCase()
  if (!key) return undefined
  if (key === 'mainnet' || key === 'main') return '728126428'
  if (key === 'shasta') return '2494104990'
  if (key === 'nile') return '3448148188'
  return /^[1-9]\d*$/.test(key) ? key : undefined
}

export function encodeFBExchangeMemo(dexReceiver: string, prefix = FB_EXCHANGE_DEFAULT_MEMO_PREFIX): EncodedFBExchangeMemo {
  if (!/^[\x20-\x7e]{3}$/.test(prefix)) throw new Error('Invalid FB exchange memo prefix')
  if (!isCanonicalDexAccountAddress(dexReceiver) || dexReceiver === ZeroAddress) {
    throw new Error('Invalid DEX receiver address')
  }
  const memoText = `${prefix}${dexReceiver}`
  const bytes = new TextEncoder().encode(memoText)
  if (bytes.length !== FB_EXCHANGE_MEMO_BYTES) throw new Error('Invalid FB exchange memo length')
  const memoRawHex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
  return { memoText, memoHex: `0x${memoRawHex}`, memoRawHex }
}

export function parseDecimalToScaled(value: string, decimals: number): bigint {
  if (!Number.isInteger(decimals) || decimals < 0 || decimals > 77) throw new Error('Invalid decimals')
  if (typeof value !== 'string') throw new Error('Invalid decimal amount')
  const text = value.trim()
  if (!/^\d+(?:\.\d+)?$/.test(text)) throw new Error('Invalid decimal amount')
  const [intPart, fracPart = ''] = text.split('.')
  if (fracPart.length > decimals) throw new Error(`Too many decimal places (max ${decimals})`)
  const scale = 10n ** BigInt(decimals)
  const raw = BigInt(intPart!) * scale + (decimals > 0 ? BigInt(fracPart.padEnd(decimals, '0')) : 0n)
  if (raw <= 0n) throw new Error('Amount must be positive')
  return raw
}

export function formatScaledDecimal(raw: bigint, decimals: number): string {
  if (raw < 0n || !Number.isInteger(decimals) || decimals < 0 || decimals > 77) throw new Error('Invalid scaled amount')
  if (decimals === 0) return raw.toString()
  const digits = raw.toString().padStart(decimals + 1, '0')
  const intPart = digits.slice(0, -decimals)
  const fracPart = digits.slice(-decimals).replace(/0+$/, '')
  return fracPart ? `${intPart}.${fracPart}` : intPart
}

export function resolveMinFBRaw(minFB?: string): bigint {
  if (!minFB) return FB_EXCHANGE_MIN_RAW
  const parsed = unsignedInteger(minFB, 'min FB', true)
  return parsed > FB_EXCHANGE_MIN_RAW ? parsed : FB_EXCHANGE_MIN_RAW
}

export function parseTargetFBRaw(fbAmountInput: string, minFBRaw: bigint = FB_EXCHANGE_MIN_RAW): bigint {
  const floor = minFBRaw > FB_EXCHANGE_MIN_RAW ? minFBRaw : FB_EXCHANGE_MIN_RAW
  const raw = parseDecimalToScaled(fbAmountInput, FB_EXCHANGE_DECIMALS)
  if (raw < floor) throw new Error(`Minimum purchase is ${formatScaledDecimal(floor, FB_EXCHANGE_DECIMALS)} FB`)
  return raw
}

export function quoteRequiredExternalAmount(
  targetFBRaw: bigint,
  asset: Pick<FBExchangeAssetConfig, 'decimals' | 'price_usd'>,
): bigint {
  if (targetFBRaw <= 0n) throw new Error('Target FB amount must be positive')
  if (!Number.isInteger(asset.decimals) || asset.decimals < 0 || asset.decimals > 77) throw new Error('Invalid asset decimals')
  const priceScaled = parseDecimalToScaled(asset.price_usd, FB_EXCHANGE_PRICE_SCALE_DECIMALS)
  const assetScale = 10n ** BigInt(asset.decimals)
  return (targetFBRaw * assetScale + priceScaled - 1n) / priceScaled
}

export function estimateFBRawFromExternal(
  amountRaw: bigint,
  asset: Pick<FBExchangeAssetConfig, 'decimals' | 'price_usd'>,
): bigint {
  if (amountRaw < 0n) throw new Error('External amount must be non-negative')
  if (!Number.isInteger(asset.decimals) || asset.decimals < 0 || asset.decimals > 77) throw new Error('Invalid asset decimals')
  const priceScaled = parseDecimalToScaled(asset.price_usd, FB_EXCHANGE_PRICE_SCALE_DECIMALS)
  const assetScale = 10n ** BigInt(asset.decimals)
  return (amountRaw * priceScaled) / assetScale
}

function assertMemoHex(memoHex: string): string {
  if (typeof memoHex !== 'string' || !/^0x[0-9a-f]{90}$/.test(memoHex)) {
    throw new Error('Invalid FB exchange memo hex')
  }
  return memoHex
}

export function buildEVMNativeExchangeTx(
  chainCfg: FBExchangeChainConfig,
  amountRaw: bigint,
  memoHex: string,
): EVMExchangeTx {
  if (amountRaw <= 0n) throw new Error('Transfer amount must be positive')
  const to = normalizeClaimAddress(chainCfg.receive_address, false)
  if (to === ZeroAddress) throw new Error('Invalid EVM receive address')
  return {
    chainID: unsignedInteger(chainCfg.evm_chain_id, 'EVM chain ID', true).toString(),
    to,
    value: amountRaw.toString(),
    data: assertMemoHex(memoHex),
  }
}

export function buildTRONExchangeIntent(
  chainCfg: FBExchangeChainConfig,
  asset: Pick<FBExchangeAssetConfig, 'chain' | 'decimals' | 'symbol'>,
  amountRaw: bigint,
  memoText: string,
): TRONExchangeIntent {
  if (asset.chain !== 'trx') throw new Error('TRON asset is required')
  if (amountRaw <= 0n) throw new Error('Transfer amount must be positive')
  const normalizedReceive = normalizeClaimAddress(chainCfg.receive_address, true)
  if (normalizedReceive === ZeroAddress) throw new Error('Invalid TRON receive address')
  if (!/^[\x20-\x7e]{45}$/.test(memoText)) throw new Error('Invalid TRON memo text')
  return {
    chain: 'trx',
    chainID: tronChainIDForNetwork(chainCfg.tron_network),
    network: chainCfg.tron_network,
    to: claimTronBase58(normalizedReceive),
    amountRaw: amountRaw.toString(),
    amountDisplay: formatScaledDecimal(amountRaw, asset.decimals),
    symbol: asset.symbol,
    memoText,
  }
}

export function buildBTCExchangeOrder(
  chainCfg: FBExchangeChainConfig,
  asset: Pick<FBExchangeAssetConfig, 'chain' | 'decimals' | 'symbol'>,
  amountRaw: bigint,
  dexReceiver: string,
  prefix = FB_EXCHANGE_DEFAULT_MEMO_PREFIX,
): BTCExchangeOrder {
  if (asset.chain !== 'btc') throw new Error('BTC asset is required')
  if (amountRaw <= 0n) throw new Error('Transfer amount must be positive')
  const receiveAddress = (chainCfg.receive_address || '').trim()
  if (!receiveAddress) throw new Error('Missing BTC receive address')
  const memo = encodeFBExchangeMemo(dexReceiver, prefix)
  return {
    chain: 'btc',
    network: chainCfg.network,
    receiveAddress,
    amountRaw: amountRaw.toString(),
    amountDisplay: formatScaledDecimal(amountRaw, asset.decimals),
    symbol: asset.symbol,
    memoText: memo.memoText,
    memoHex: memo.memoHex,
    memoRawHex: memo.memoRawHex,
    opReturnScriptHex: `6a2d${memo.memoRawHex}`,
  }
}

export function matchFBExchangeAsset(
  assets: readonly FBExchangeAssetConfig[],
  chain: string,
): FBExchangeAssetConfig | undefined {
  const key = chain.trim().toLowerCase()
  return key ? assets.find(item => item.chain === key) : undefined
}

export type AvailableFBCheckResult = 'zero' | 'positive' | 'unknown'

function classifyUintBalance(raw: unknown): AvailableFBCheckResult {
  if (raw === undefined || raw === null) return 'zero'
  if (typeof raw !== 'string') return 'unknown'
  const text = raw.trim()
  if (!text) return 'zero'
  if (!/^\d+$/.test(text)) return 'unknown'
  return BigInt(text) > 0n ? 'positive' : 'zero'
}

export function classifyAvailableFB(
  resp: AddressResponse | null | undefined,
  expectedAddress: string,
  fbAssetId?: string,
): AvailableFBCheckResult {
  const account = resp && !resp.error ? resp.account : undefined
  const expected = expectedAddress.trim().toLowerCase()
  if (!account || !expected || account.address?.trim().toLowerCase() !== expected) return 'unknown'
  if (account.exists === false) return 'zero'
  const balances = account.balances
  if (balances !== undefined && (typeof balances !== 'object' || balances === null || Array.isArray(balances))) return 'unknown'
  const fbID = fbAssetId?.trim() || FB_ASSET_ID
  const entry = balances?.[fbID] ?? (fbID !== FB_ASSET_ID ? balances?.[FB_ASSET_ID] : undefined)
  if (entry !== undefined) {
    if (!entry || typeof entry !== 'object') return 'unknown'
    return classifyUintBalance(entry.balance)
  }
  if (account.balances_complete === false) {
    const rentAvail = account.rent_status?.available_fb
    return typeof rentAvail === 'string' && /^\d+$/.test(rentAvail.trim())
      ? (BigInt(rentAvail.trim()) > 0n ? 'positive' : 'zero')
      : 'unknown'
  }
  return 'zero'
}

export interface PendingFBExchange {
  version: 1
  chain: string
  chainID: string
  receiver: string
  token: string
  fbTo: string
  fbCostRaw: string
  minFBRaw: string
  depositAmountRaw: string
  vault: string
  vaultID: number
  hash: string
}

export interface SameChainFBPlan {
  asset: FBExchangeAssetConfig
  chainCfg: FBExchangeChainConfig
  isToken: boolean
  minFBRaw: bigint
  minFBDisplay: string
  fbCostRaw: bigint
  fbCostDisplay: string
  inputRaw: bigint | null
  depositAmountRaw: bigint | null
  depositDisplay: string
  enough: boolean
  evmTx: EVMExchangeTx | null
  tronIntent: TRONExchangeIntent | null
}

const FB_PENDING_MAX_BYTES = 2048

export function fbPendingStorageKey(identity: string): string {
  return `dex-pending-fb-exchange-v1:${identity}`
}

export function resolveSameChainFBPlan(
  config: FBExchangeConfig | null | undefined,
  chain: string,
  contract: string,
  receiver: string,
  amountDisplay: string,
  decimals: number | null,
): SameChainFBPlan | null {
  if (!config?.enabled || !Array.isArray(config.assets)) return null
  const asset = matchFBExchangeAsset(config.assets, chain)
  const chainCfg = asset ? config.chains?.[asset.chain] : undefined
  const isEVM = Boolean(asset && isEVMExchangeChain(asset.chain))
  const isTRON = asset?.chain === 'trx'
  if (!asset || !chainCfg?.receive_address?.trim() || (!isEVM && !isTRON) || (isEVM && !chainCfg.evm_chain_id)) return null
  const isToken = Boolean(contract.trim())
  const minFBRaw = resolveMinFBRaw(config.min_fb)
  let fbCostRaw: bigint
  try { fbCostRaw = quoteRequiredExternalAmount(minFBRaw, asset) } catch { return null }
  const minFBDisplay = formatScaledDecimal(minFBRaw, FB_EXCHANGE_DECIMALS)
  const fbCostDisplay = formatScaledDecimal(fbCostRaw, asset.decimals)
  let inputRaw: bigint | null = null
  if (decimals !== null && Number.isInteger(decimals) && decimals >= 0) {
    try { inputRaw = parseDecimalToScaled(amountDisplay, decimals) } catch { inputRaw = null }
  }
  const enough = isToken ? Boolean(inputRaw && inputRaw > 0n) : Boolean(inputRaw && inputRaw > fbCostRaw)
  const depositAmountRaw = enough ? (isToken ? inputRaw! : inputRaw! - fbCostRaw) : null
  const depositDisplay = depositAmountRaw !== null && decimals !== null ? formatScaledDecimal(depositAmountRaw, decimals) : ''
  let evmTx: EVMExchangeTx | null = null
  let tronIntent: TRONExchangeIntent | null = null
  try {
    const memo = encodeFBExchangeMemo(receiver, config.memo_prefix || FB_EXCHANGE_DEFAULT_MEMO_PREFIX)
    if (isEVM) evmTx = buildEVMNativeExchangeTx(chainCfg, fbCostRaw, memo.memoHex)
    else tronIntent = buildTRONExchangeIntent(chainCfg, asset, fbCostRaw, memo.memoText)
  } catch {                                                                                 }
  return { asset, chainCfg, isToken, minFBRaw, minFBDisplay, fbCostRaw, fbCostDisplay, inputRaw, depositAmountRaw, depositDisplay, enough, evmTx, tronIntent }
}

export function parsePendingFBExchange(raw: string, expectedChain: string): PendingFBExchange {
  if (!raw || raw.length > FB_PENDING_MAX_BYTES) throw new Error('Invalid saved FB purchase record')
  const record = JSON.parse(raw) as Partial<PendingFBExchange>
  const chain = expectedChain.trim().toUpperCase()
  const tron = chain === 'TRX'
  if (!record || typeof record !== 'object' || Array.isArray(record) || record.version !== 1
    || record.chain !== chain || typeof record.receiver !== 'string' || !record.receiver || record.receiver.length > 256
    || !Number.isSafeInteger(record.vaultID) || record.vaultID! < 0 || record.vaultID! > 0xffffffff
    || typeof record.hash !== 'string' || typeof record.fbTo !== 'string' || typeof record.token !== 'string' || typeof record.vault !== 'string') {
    throw new Error('Invalid saved FB purchase record')
  }
  const chainID = unsignedInteger(record.chainID!, 'chain ID', true).toString()
  const fbCostRaw = unsignedInteger(record.fbCostRaw!, 'FB cost', true).toString()
  const minFBRaw = unsignedInteger(record.minFBRaw!, 'min FB', true).toString()
  const depositAmountRaw = unsignedInteger(record.depositAmountRaw!, 'deposit amount', true).toString()
  const token = normalizeClaimAddress(record.token, tron)
  const fbTo = normalizeClaimAddress(record.fbTo, tron)
  const vault = normalizeClaimAddress(record.vault, tron)
  const hash = normalizePendingHash(record.hash, tron)
  return { version: 1, chain, chainID, receiver: record.receiver, token, fbTo, fbCostRaw, minFBRaw, depositAmountRaw, vault, vaultID: record.vaultID!, hash }
}

function normalizePendingHash(hash: string, tron: boolean): string {
  if (!/^(?:0x)?[a-fA-F0-9]{64}$/.test(hash)) throw new Error('Invalid saved FB purchase hash')
  const clean = hash.replace(/^0x/, '').toLowerCase()
  return tron ? clean : `0x${clean}`
}
