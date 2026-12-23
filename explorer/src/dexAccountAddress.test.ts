import { describe, expect, it } from 'vitest'
import {
  decodePqAddress,
  encodePqAddress,
  isCanonicalDexAccountAddress,
  isCanonicalEvmAddress,
  isCanonicalPqAddress,
  isCanonicalSessionAddress,
  isCanonicalUserAddress,
  normalizeDexAccountAddress,
} from './dexAccountAddress'

                                                                                   
const GOLDEN_DIGEST = Uint8Array.from({ length: 32 }, (_, i) => i + 1)
const GOLDEN_PQ_ADDR = 'pq1qqypqxpq9qcrsszg2pvxq6rs0zqg3yyc5z5tpwxqergd3c8g7rusq35ne53'
const VALID_EVM = '0x1111111111111111111111111111111111111111'
const VALID_SESSION = 'session:9e3d7d06db38eb8e889ad3aa60e63de9'

describe('dexAccountAddress v1.1 (EVM + BIP-350 Bech32m PQ + Session)', () => {
  it('matches Go protocol.EncodePQAddress golden vector byte-for-byte', () => {
    const encoded = encodePqAddress(0, GOLDEN_DIGEST)
    expect(encoded).toBe(GOLDEN_PQ_ADDR)
    expect(encoded).toHaveLength(62)

    const decoded = decodePqAddress(GOLDEN_PQ_ADDR)
    expect(decoded).not.toBeNull()
    expect(decoded?.version).toBe(0)
    expect(decoded?.digest).toEqual(GOLDEN_DIGEST)
    expect(isCanonicalPqAddress(GOLDEN_PQ_ADDR)).toBe(true)
    expect(isCanonicalUserAddress(GOLDEN_PQ_ADDR)).toBe(true)
    expect(isCanonicalDexAccountAddress(GOLDEN_PQ_ADDR)).toBe(true)
    expect(normalizeDexAccountAddress(`  ${GOLDEN_PQ_ADDR}  `)).toBe(GOLDEN_PQ_ADDR)
  })

  it('strictly rejects corrupted checksum, legacy Bech32 constant, uppercase, wrong version, and bad length', () => {
                                                 
    const flipped = GOLDEN_PQ_ADDR.slice(0, -1) + (GOLDEN_PQ_ADDR.endsWith('3') ? '4' : '3')
    expect(isCanonicalPqAddress(flipped)).toBe(false)
    expect(normalizeDexAccountAddress(flipped)).toBeNull()

                                                     
    expect(isCanonicalPqAddress(GOLDEN_PQ_ADDR.toUpperCase())).toBe(false)
    expect(normalizeDexAccountAddress(GOLDEN_PQ_ADDR.toUpperCase())).toBeNull()

                                        
    const v1 = encodePqAddress(1, GOLDEN_DIGEST)
    expect(v1).toBeTruthy()
    expect(decodePqAddress(v1)?.version).toBe(1)
    expect(isCanonicalPqAddress(v1)).toBe(false)
    expect(isCanonicalUserAddress(v1)).toBe(false)
    expect(normalizeDexAccountAddress(v1)).toBeNull()

                                        
    expect(isCanonicalPqAddress(GOLDEN_PQ_ADDR.slice(0, -1))).toBe(false)
    expect(isCanonicalPqAddress('bc1' + GOLDEN_PQ_ADDR.slice(3))).toBe(false)
    expect(isCanonicalPqAddress('pq1' + 'q'.repeat(58))).toBe(false)
  })

  it('validates session addresses separately and excludes them from user/transfer destinations', () => {
    expect(isCanonicalSessionAddress(VALID_SESSION)).toBe(true)
    expect(isCanonicalSessionAddress('session:' + 'A'.repeat(32))).toBe(false)
    expect(isCanonicalSessionAddress('session:' + 'a'.repeat(31))).toBe(false)
    expect(isCanonicalSessionAddress('session:' + 'g'.repeat(32))).toBe(false)

                                                                            
    expect(isCanonicalUserAddress(VALID_SESSION)).toBe(false)
    expect(isCanonicalDexAccountAddress(VALID_SESSION)).toBe(false)
    expect(normalizeDexAccountAddress(VALID_SESSION)).toBeNull()
  })

  it('validates and normalizes canonical EVM addresses', () => {
    expect(isCanonicalEvmAddress(VALID_EVM)).toBe(true)
    expect(isCanonicalEvmAddress(VALID_EVM.toUpperCase())).toBe(false)
    expect(isCanonicalUserAddress(VALID_EVM)).toBe(true)
    expect(normalizeDexAccountAddress('0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed')).toBe(
      '0x5aaeb6053f3e94c9b9a09f33669435e7ef1beaed',
    )
    expect(normalizeDexAccountAddress('not-an-address')).toBeNull()
  })
})
