import { getAddress } from 'ethers'

const BECH32_CHARSET = 'qpzry9x8gf2tvdw0s3jn54khce6mua7l'
const BECH32_REV: Record<string, number> = Object.fromEntries(
  Array.from(BECH32_CHARSET).map((ch, idx) => [ch, idx]),
)
const BECH32_GEN = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3]
const BECH32M_CONST = 0x2bc830a3
const PQ_HRP = 'pq'
const PQ_HRP_EXPANDED = [3, 3, 0, 16, 17]
export const PQ_ADDRESS_VERSION_MLDSA65 = 0
export const PQ_ADDRESS_LENGTH = 62
export const SESSION_ADDRESS_PREFIX = 'session:'
export const SESSION_ADDRESS_LENGTH = 40

function bech32Polymod(values: number[]): number {
  let chk = 1
  for (const v of values) {
    const b = chk >>> 25
    chk = (((chk & 0x1ffffff) << 5) ^ v) >>> 0
    for (let i = 0; i < 5; i++) {
      if ((b >>> i) & 1) chk = (chk ^ BECH32_GEN[i]!) >>> 0
    }
  }
  return chk >>> 0
}

function convertBits(data: Uint8Array | number[], fromBits: number, toBits: number, pad: boolean): number[] | null {
  let acc = 0
  let bits = 0
  const maxv = (1 << toBits) - 1
  const out: number[] = []
  for (const val of data) {
    if (val < 0 || (val >>> fromBits) !== 0) return null
    acc = (acc << fromBits) | val
    bits += fromBits
    while (bits >= toBits) {
      bits -= toBits
      out.push((acc >>> bits) & maxv)
    }
  }
  if (pad) {
    if (bits > 0) out.push((acc << (toBits - bits)) & maxv)
  } else if (bits >= fromBits || ((acc << (toBits - bits)) & maxv) !== 0) {
    return null
  }
  return out
}

export function encodePqAddress(version: number, digest32: Uint8Array): string | null {
  if (!Number.isInteger(version) || version < 0 || version > 31 || digest32.length !== 32) return null
  const five = convertBits(digest32, 8, 5, true)
  if (!five || five.length !== 52) return null
  const data = [version, ...five]
  const mod = (bech32Polymod([...PQ_HRP_EXPANDED, ...data, 0, 0, 0, 0, 0, 0]) ^ BECH32M_CONST) >>> 0
  let out = `${PQ_HRP}1`
  for (const d of data) out += BECH32_CHARSET[d]
  for (let i = 0; i < 6; i++) out += BECH32_CHARSET[(mod >>> (5 * (5 - i))) & 31]
  return out
}

export function decodePqAddress(address: unknown): { version: number; digest: Uint8Array } | null {
  if (typeof address !== 'string' || address.length !== PQ_ADDRESS_LENGTH || !address.startsWith('pq1')) return null
  const raw: number[] = new Array(PQ_ADDRESS_LENGTH - 3)
  for (let i = 3; i < PQ_ADDRESS_LENGTH; i++) {
    const v = BECH32_REV[address[i]!]
    if (v === undefined) return null
    raw[i - 3] = v
  }
  if (bech32Polymod([...PQ_HRP_EXPANDED, ...raw]) !== BECH32M_CONST) return null
  const data = raw.slice(0, -6)
  if (data.length !== 53) return null
  const eight = convertBits(data.slice(1), 5, 8, false)
  if (!eight || eight.length !== 32) return null
  return { version: data[0]!, digest: Uint8Array.from(eight) }
}

export function isCanonicalEvmAddress(address: unknown): boolean {
  return typeof address === 'string' && /^0x[0-9a-f]{40}$/.test(address)
}

export function isCanonicalPqAddress(address: unknown): boolean {
  const decoded = decodePqAddress(address)
  return decoded !== null && decoded.version === PQ_ADDRESS_VERSION_MLDSA65
}

export function isCanonicalSessionAddress(address: unknown): boolean {
  return typeof address === 'string'
    && address.length === SESSION_ADDRESS_LENGTH
    && address.startsWith(SESSION_ADDRESS_PREFIX)
    && /^[0-9a-f]{32}$/.test(address.slice(SESSION_ADDRESS_PREFIX.length))
}

export function isCanonicalUserAddress(address: unknown): boolean {
  return isCanonicalEvmAddress(address) || isCanonicalPqAddress(address)
}

export function isCanonicalDexAccountAddress(address: unknown): boolean {
  return isCanonicalUserAddress(address)
}

export function normalizeDexAccountAddress(input: unknown): string | null {
  if (typeof input !== 'string') return null
  const address = input.trim()
  if (isCanonicalPqAddress(address)) return address
  if (!/^0x[0-9a-fA-F]{40}$/.test(address)) return null
  try {
    return getAddress(address).toLowerCase()
  } catch {
    return null
  }
}
