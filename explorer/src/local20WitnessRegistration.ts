import { fetchWalletTransactionReceipt, type WalletTransactionReceipt } from './api'
import { activeWalletChainId, activeWalletNetworkName } from './local20Network'

interface RegistrationIntent {
  account: string
  amount: string
  fee: string
  nonce: string
  valid_until_height: string
}

const feeRaw = '1000'
const u64Limit = (1n << 64n) - 1n

function isUint64(value: unknown): value is string {
  return typeof value === 'string' && /^(0|[1-9]\d{0,19})$/.test(value) && BigInt(value) <= u64Limit
}

function isRawStake(value: unknown): value is string {
  return typeof value === 'string' && /^[1-9]\d{0,77}$/.test(value) && BigInt(value) < 1n << 256n
}

function formatSignedFB(raw: string): string {
  const digits = raw.padStart(9, '0')
  return `${digits.slice(0, -8)}.${digits.slice(-8)}`
}

function matchesJSON(actual: unknown, expected: unknown): boolean {
  if (actual === expected) return true
  if (!actual || !expected || typeof actual !== 'object' || typeof expected !== 'object') return false
  if (Array.isArray(actual) !== Array.isArray(expected)) return false
  const fields = Object.entries(expected)
  return Object.keys(actual).length === fields.length && fields.every(([key, value]) =>
    Object.prototype.hasOwnProperty.call(actual, key) && matchesJSON((actual as Record<string, unknown>)[key], value))
}

async function post<T>(action: 'prepare' | 'submit', data: object, signal: AbortSignal): Promise<T> {
  const response = await fetch(`/api/wallet/witness/${action}`, {
    method: 'POST',
    credentials: 'same-origin',
    redirect: 'error',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
    signal: AbortSignal.any([signal, AbortSignal.timeout(15_000)]),
  })
  const result = await response.json() as T & { error?: string }
  if (!response.ok || result?.error) throw new Error(result?.error || `Witness registration request failed (${response.status})`)
  return result
}

export async function prepareLocal20WitnessRegistration(node: string, account: string, amount: string, signal: AbortSignal) {
  if (!isRawStake(amount)) throw new Error('Invalid witness stake amount')
  const result = await post<{ intent?: Partial<RegistrationIntent>; typed_data?: unknown }>('prepare', {
    node, address: account, amount,
  }, signal)
  const { intent, typed_data: preparedData } = result ?? {}
  if (!intent || intent.account !== account || intent.amount !== amount || intent.fee !== feeRaw ||
      !isUint64(intent.nonce) || BigInt(intent.nonce) === u64Limit ||
      !isUint64(intent.valid_until_height) || intent.valid_until_height === '0') {
    throw new Error('The prepared witness registration does not match the request')
  }
  const validated: RegistrationIntent = {
    account, amount, fee: feeRaw, nonce: intent.nonce, valid_until_height: intent.valid_until_height,
  }
  const typedData = {
    domain: { name: activeWalletNetworkName(), version: '1', chainId: activeWalletChainId() },
    primaryType: 'RegisterWitness',
    types: {
      EIP712Domain: [
        { name: 'name', type: 'string' }, { name: 'version', type: 'string' }, { name: 'chainId', type: 'uint256' },
      ],
      RegisterWitness: [
        { name: 'account', type: 'address' }, { name: 'stakeFB', type: 'string' }, { name: 'feeFB', type: 'string' },
        { name: 'nonce', type: 'uint64' }, { name: 'validUntilHeight', type: 'uint64' },
      ],
    },
    message: {
      account, stakeFB: formatSignedFB(amount), feeFB: formatSignedFB(feeRaw),
      nonce: validated.nonce, validUntilHeight: validated.valid_until_height,
    },
  }
  if (!matchesJSON(preparedData, typedData)) throw new Error('Unexpected witness registration signature request')
  return { intent: validated, typedData }
}

export async function submitLocal20WitnessRegistration(node: string, intent: RegistrationIntent, signature: unknown, signal: AbortSignal) {
  if (typeof signature !== 'string' || !/^0x[0-9a-f]{130}$/i.test(signature)) throw new Error('Invalid wallet signature')
  const v = Number.parseInt(signature.slice(-2), 16)
  if (v !== 0 && v !== 1 && v !== 27 && v !== 28) throw new Error('Invalid wallet signature recovery ID')
  const canonicalSignature = signature.slice(0, -2).toLowerCase() + (v < 2 ? v + 27 : v).toString(16)
  const result = await post<{ tx_id?: string }>('submit', { node, intent, signature: canonicalSignature }, signal)
  if (typeof result?.tx_id !== 'string' || !/^0x[0-9a-f]{64}$/.test(result.tx_id)) {
    throw new Error('The witness registration response did not include a transaction ID')
  }
  return { txID: result.tx_id, validUntilHeight: BigInt(intent.valid_until_height) }
}

function pauseReceiptPoll(signal: AbortSignal): Promise<void> {
  return new Promise(resolve => {
    if (signal.aborted) return resolve()
    const finish = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', finish)
      resolve()
    }
    const timer = setTimeout(finish, 2_000)
    signal.addEventListener('abort', finish, { once: true })
  })
}

export async function pollLocal20WitnessReceipt(node: string, txID: string, signal: AbortSignal): Promise<WalletTransactionReceipt | null> {
  const pollSignal = AbortSignal.any([signal, AbortSignal.timeout(75_000)])
  for (let i = 0; i < 30 && !pollSignal.aborted; i++) {
    if (i > 0) await pauseReceiptPoll(pollSignal)
    if (pollSignal.aborted) break
    try {
      const receipt = await fetchWalletTransactionReceipt(node, txID, pollSignal)
      if (receipt?.tx_id === txID && (receipt.status === 'SUCCEED' || receipt.status === 'FAILED') &&
          typeof receipt.block_height === 'number' && Number.isSafeInteger(receipt.block_height) && receipt.block_height > 0) return receipt
    } catch {
                                                                                              
    }
  }
  signal.throwIfAborted()
  return null
}
