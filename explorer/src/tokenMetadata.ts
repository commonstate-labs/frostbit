export interface ChainTokenMetadata {
  version: number
  name: string
  symbol: string
  decimals?: number
  description?: string
  icon_uri?: string
                                                           
  icon_sha256?: string
}

const bytes = (value: string) => new TextEncoder().encode(value).length
const invalidUnicode = (value: string) => /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u.test(value)
function validIPv6(host: string): boolean {
  if (!/^[0-9a-f:]+$/i.test(host)) return false
  const halves = host.split('::')
  if (halves.length > 2) return false
  const groups = halves.flatMap(half => half ? half.split(':') : [])
  if (!groups.every(group => /^[0-9a-f]{1,4}$/i.test(group))) return false
  return halves.length === 2 ? groups.length < 8 : groups.length === 8
}
function validHost(host: string): boolean {
  const labels = host.split('.')
  if (labels.length === 4 && labels.every(label => /^(0|[1-9][0-9]{0,2})$/.test(label) && Number(label) <= 255)) return true
  return host.length <= 253 && /^[A-Za-z]/.test(labels[labels.length - 1]) && labels.every(label => /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/.test(label))
}
export function validateIconURI(uri: string): string {
  const invalid = () => new Error('Invalid HTTPS icon URL')
  if (!uri.startsWith('https://') || bytes(uri) > 512 || /[@#\\\p{White_Space}\p{Cc}\uFEFF]/u.test(uri) || invalidUnicode(uri)) throw invalid()
  const remainder = uri.slice(8)
  const boundary = remainder.search(/[/?]/)
  const authority = boundary < 0 ? remainder : remainder.slice(0, boundary)
  if (!authority || /[^\x21-\x7e]|%/.test(authority)) throw invalid()
  let port: string | undefined
  if (authority.startsWith('[')) {
    const end = authority.indexOf(']')
    if (end < 0 || !validIPv6(authority.slice(1, end))) throw invalid()
    const tail = authority.slice(end + 1)
    if (tail) { if (!tail.startsWith(':')) throw invalid(); port = tail.slice(1) }
  } else {
    const parts = authority.split(':')
    if (parts.length > 2 || !validHost(parts[0])) throw invalid()
    port = parts[1]
  }
  if (port !== undefined && (!/^[1-9][0-9]{0,4}$/.test(port) || Number(port) > 65535)) throw invalid()
  if (boundary >= 0 && /%(?![0-9a-f]{2})/i.test(remainder.slice(boundary))) throw invalid()
                                                                             
                                                                            
  return uri
}
export function hexToBase64(hex: string): string {
  if (!/^0x[0-9a-f]{64}$/i.test(hex)) throw new Error('Icon SHA-256 must contain 32 bytes (0x + 64 hex digits)')
  return btoa(String.fromCharCode(...hex.slice(2).match(/../g)!.map(value => parseInt(value, 16))))
}
export function base64ToHex(value: string): string {
  if (!/^[A-Za-z0-9+/]{43}=$/.test(value)) throw new Error('Invalid icon SHA-256')
  const raw = atob(value)
  if (raw.length !== 32 || btoa(raw) !== value) throw new Error('Invalid icon SHA-256')
  return '0x' + Array.from(raw, c => c.charCodeAt(0).toString(16).padStart(2, '0')).join('')
}
function readCoreMetadata(value: ChainTokenMetadata): ChainTokenMetadata {
  if (value.version !== 1) throw new Error('Unsupported token metadata version')
  if (typeof value.name !== 'string' || bytes(value.name) < 1 || bytes(value.name) > 128 || /\p{Cc}/u.test(value.name) || invalidUnicode(value.name)) throw new Error('Name must be 1–128 UTF-8 bytes without controls')
  if (typeof value.symbol !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$/.test(value.symbol)) throw new Error('Invalid token symbol')
  if (!Number.isInteger(value.decimals) || value.decimals! < 0 || value.decimals! > 18) throw new Error('Decimals must be an explicit integer from 0 to 18')
  const description = value.description ?? ''
  if (typeof description !== 'string' || bytes(description) > 1024 || /[\p{Cc}]/u.test(description.replace(/[\n\t]/g, '')) || invalidUnicode(description)) throw new Error('Invalid token description')
  return { version: 1, name: value.name, symbol: value.symbol, decimals: value.decimals, description }
}
export function readConfirmedTokenMetadata(value: ChainTokenMetadata): ChainTokenMetadata & { icon_error?: string } {
  const core = readCoreMetadata(value)
  const uri = value.icon_uri ?? '', hash = value.icon_sha256 ?? ''
  try {
    validateMetadataIcon(uri, hash)
    return { ...core, icon_uri: uri, icon_sha256: hash }
  } catch (error) {
                                                                            
                                                                              
    return { ...core, icon_uri: typeof uri === 'string' ? uri : '', icon_sha256: typeof hash === 'string' ? hash : '', icon_error: String(error) }
  }
}
function validateMetadataIcon(uri: string, hash: string) {
  if (typeof uri !== 'string' || typeof hash !== 'string') throw new Error('Invalid icon metadata')
  if (!!uri !== !!hash) throw new Error('Icon URL and SHA-256 are required together')
  if (uri) { validateIconURI(uri); base64ToHex(hash) }
}
export function validateTokenMetadata(value: ChainTokenMetadata): ChainTokenMetadata {
  const core = readCoreMetadata(value)
  const uri = value.icon_uri ?? '', hash = value.icon_sha256 ?? ''
  validateMetadataIcon(uri, hash)
                                                                           
                                                                             
  const lengths = [core.name, core.symbol, core.description!, uri].map(bytes)
  const size = 4 + lengths.reduce((sum, length) => sum + (length ? 1 + (length < 128 ? 1 : 2) + length : 0), 0) + (hash ? 34 : 0)
  if (size > 1800) throw new Error('Token metadata exceeds 1800 encoded bytes')
  return { ...core, icon_uri: uri, icon_sha256: hash }
}

export function tokenMetadataWalletFields(input: { name: string; symbol: string; decimals: unknown; description?: string; iconURI?: string; iconSHA256?: string }) {
  const iconURI = input.iconURI?.trim() || ''
  const iconSHA256 = input.iconSHA256?.trim().toLowerCase() || ''
  const metadata = validateTokenMetadata({ version: 1, name: input.name.trim(), symbol: input.symbol.trim(), decimals: input.decimals as number,
    description: input.description || '', icon_uri: iconURI, icon_sha256: iconSHA256 ? hexToBase64(iconSHA256) : '' })
  return { metadataVersion: 1, name: metadata.name, symbol: metadata.symbol, decimals: metadata.decimals!, description: metadata.description!, iconURI, iconSHA256 }
}
