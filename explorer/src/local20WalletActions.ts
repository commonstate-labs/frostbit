import schema from '../../txverify/local20_wallet_actions.json'
import { activeWalletChainId, activeWalletNetworkName } from './local20Network'
import { tokenMetadataWalletFields } from './tokenMetadata'

export interface WalletTransactionDescription {
  type: string
  [key: string]: unknown
}

const actionSchema: Record<string, { primaryType: string; fields: string[][] }> = schema
const maxUint64 = (1n << 64n) - 1n
export const local20WalletActionFeeRaw = '1000'

export function isWalletUint64(value: unknown): value is string {
  return typeof value === 'string' && /^(0|[1-9]\d{0,19})$/.test(value) && BigInt(value) <= maxUint64
}

export function formatSignedFB(raw: string): string {
  const digits = raw.padStart(9, '0')
  return `${digits.slice(0, -8)}.${digits.slice(-8)}`
}

export interface WalletActionIntent {
  account: string
  action: string
  fields: Record<string, string>
  nonce: string
  valid_until_height: string
}

function actionSpec(action: string) {
  if (!Object.prototype.hasOwnProperty.call(actionSchema, action)) throw new Error('Unsupported Local20 wallet action')
  return actionSchema[action]
}

export function walletActionFields(description: WalletTransactionDescription): Record<string, string> {
  if (description.type === 'issue_token') {
    description = { ...description, ...tokenMetadataWalletFields({ name: description.name as string, symbol: description.symbol as string,
      decimals: description.decimals, description: description.description as string, iconURI: description.iconURI as string, iconSHA256: description.iconSHA256 as string }) }
  } else if (description.type === 'witness_vote' && description.vote != null && description.vote !== 'PASS') {
    description = { ...description, rechargeBlockHeight: '0', rechargeBlockHash: '', referenceBlockHeight: '0', referenceBlockHash: '' }
  }
  const spec = actionSpec(description.type)
  const fields: Record<string, string> = {}
  for (const [name, , kind, fallback] of spec.fields) {
    const value = description[name]
    if (value == null || (value === '' && fallback !== '')) {
      fields[name] = fallback
      continue
    }
    if (kind === 'bool' && typeof value === 'boolean') {
      fields[name] = String(value)
      continue
    }
    if ((kind === 'uint' || kind === 'positiveUint') && typeof value === 'number' && Number.isSafeInteger(value) && value >= 0) {
      fields[name] = String(value)
      continue
    }
    if (typeof value !== 'string') throw new Error(`Invalid wallet parameter ${name}`)
    fields[name] = kind === 'hex' ? '0x' + value.replace(/^0x/i, '').toLowerCase() : value
  }
  return fields
}

export function local20WalletActionTypedData(intent: WalletActionIntent) {
  const spec = actionSpec(intent.action)
  const fields = [
    { name: 'account', type: 'address' }, { name: 'feeFB', type: 'string' },
    { name: 'nonce', type: 'uint64' }, { name: 'validUntilHeight', type: 'uint64' },
  ]
  const message: Record<string, string> = {
    account: intent.account, feeFB: formatSignedFB(local20WalletActionFeeRaw),
    nonce: intent.nonce, validUntilHeight: intent.valid_until_height,
  }
  for (const [name, , kind] of spec.fields) {
    const value = intent.fields[name]
    const displayName = kind === 'fb' ? name + 'FB' : name
    fields.push({ name: displayName, type: 'string' })
    message[displayName] = kind === 'fb' ? formatSignedFB(value) : value
  }
  return {
    domain: { name: activeWalletNetworkName(), version: '1', chainId: activeWalletChainId() },
    primaryType: spec.primaryType,
    types: {
      EIP712Domain: [
        { name: 'name', type: 'string' }, { name: 'version', type: 'string' }, { name: 'chainId', type: 'uint256' },
      ],
      [spec.primaryType]: fields,
    },
    message,
  }
}

async function postWalletAction(path: 'prepare' | 'submit', body: object): Promise<Record<string, unknown>> {
  const response = await fetch(`/api/wallet/action/${path}`, {
    method: 'POST',
    credentials: 'same-origin',
    redirect: 'error',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(15_000),
  })
  const data = await response.json()
  if (!response.ok || data?.error) throw new Error(data?.error || `Wallet request failed (${response.status})`)
  return data
}

export async function prepareLocal20WalletAction(node: string, account: string, description: WalletTransactionDescription) {
  const action = description.type
  const fields = walletActionFields(description)
  const quote = await postWalletAction('prepare', { node, account, action, fields })
  if (!isWalletUint64(quote?.nonce) || BigInt(quote.nonce) === maxUint64 ||
      !isWalletUint64(quote?.valid_until_height) || quote.valid_until_height === '0') {
    throw new Error('The wallet quote contains an invalid nonce or expiry')
  }
  return { account, action, fields, nonce: quote.nonce, valid_until_height: quote.valid_until_height }
}

export async function submitLocal20WalletAction(node: string, intent: WalletActionIntent, signature: unknown, onSubmitting?: () => void) {
  if (typeof signature !== 'string' || !/^0x[0-9a-f]{130}$/i.test(signature)) throw new Error('Invalid wallet signature')
                                                                             
                                                                              
  onSubmitting?.()
  const result = await postWalletAction('submit', { node, intent, signature })
  if (typeof result?.tx_id !== 'string' || !/^0x[0-9a-f]{64}$/.test(result.tx_id)) {
    throw new Error('The wallet response did not include a transaction ID')
  }
  return { txId: result.tx_id, tx_id: result.tx_id, previewTicket: typeof result.preview_ticket === 'string' ? result.preview_ticket : undefined }
}
