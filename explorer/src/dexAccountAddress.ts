import { getAddress } from 'ethers'

export function isCanonicalDexAccountAddress(address: unknown): boolean {
  return typeof address === 'string' && /^0x[0-9a-f]{40}$/.test(address)
}

export function normalizeDexAccountAddress(input: unknown): string | null {
  if (typeof input !== 'string') return null
  const address = input.trim()
  if (!/^0x[0-9a-fA-F]{40}$/.test(address)) return null
  try {
    return getAddress(address).toLowerCase()
  } catch {
    return null
  }
}
