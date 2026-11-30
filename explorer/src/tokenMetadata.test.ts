// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { fetchTokens } from './api'
import { assetDisplayLabel, assetMetadataForAddress, enrichAsset, enrichAssetPage, formatAssetAmount, saveAssetMetadata } from './assetMetadata'
import { clearDecimals, getKnownDecimals, toRawAmt } from './utils'
import { hexToBase64, readConfirmedTokenMetadata, tokenMetadataWalletFields, validateIconURI, validateTokenMetadata } from './tokenMetadata'
import { local20WalletActionTypedData, walletActionFields } from './local20WalletActions'
import uriCases from '../../shared/tokenMetadataUriCases.json'

const metadata = { version: 1, name: 'Example', symbol: 'SAME', decimals: 6, description: '<img src=x onerror=alert(1)>' }
beforeEach(() => { localStorage.clear(); clearDecimals() })
afterEach(() => vi.unstubAllGlobals())

it.each(uriCases)('matches shared Go/TS URI fixture: $name', ({ uri, valid }) => {
  if (valid) expect(validateIconURI(uri)).toBe(uri)
  else expect(() => validateIconURI(uri)).toThrow()
})

it.each(['javascript:alert(1)', 'data:image/png;base64,AA==', 'http://example.invalid/a.png', 'HTTPS://example.invalid/a', 'https://example.invalid:65536/a', 'https://user:pass@example.invalid/a', 'https://example.invalid/#a', 'https://example.invalid/white space', 'https:\\example.invalid', 'https://example.invalid/\n'])('rejects unsafe icon URI %s', uri => {
  expect(() => validateIconURI(uri)).toThrow()
})
it('validates zero precision, UTF8 bounds, controls and explicit precision presence', () => {
  expect(validateTokenMetadata({ ...metadata, decimals: 0 }).decimals).toBe(0)
  for (const decimals of [undefined, -1, 19, 1.1]) expect(() => validateTokenMetadata({ ...metadata, decimals })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, name: 'a\n' })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, name: '界'.repeat(43) })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, description: '\r' })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, symbol: '<script>' })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, icon_uri: 'https://example.invalid/icon.png' })).toThrow()
  expect(() => validateTokenMetadata({ ...metadata, description: 'a'.repeat(1024), name: 'x'.repeat(128), icon_uri: 'https://example.invalid/' + 'x'.repeat(489), icon_sha256: hexToBase64('0x' + '11'.repeat(32)) })).toThrow()
})
it('signs immutable metadata fields with IssueTokenV2 and preserves decimals zero', () => {
  const values = tokenMetadataWalletFields({ name: ' Example ', symbol: ' EX ', decimals: 0, iconURI: 'https://example.invalid/a.png', iconSHA256: '0x' + '11'.repeat(32) })
  const fields = walletActionFields({ type: 'issue_token', totalSupply: '123', ...values })
  const typed = local20WalletActionTypedData({ account: '0x' + '1'.repeat(40), action: 'issue_token', fields, nonce: '1', valid_until_height: '2' })
  expect(typed.primaryType).toBe('IssueTokenV2')
  expect(typed.message).toMatchObject({ metadataVersion: '1', name: 'Example', symbol: 'EX', decimals: '0', iconSHA256: '0x' + '11'.repeat(32) })
  expect(() => walletActionFields({ type: 'issue_token', name: 'X', symbol: 'X', totalSupply: '123' })).toThrow()
})
it('uses real API chain metadata ahead of poisoned local metadata with exact-ID decimal isolation', async () => {
  const ids = ['0x' + 'a'.repeat(64), '0x' + 'b'.repeat(64), '0x' + 'd'.repeat(64)]
  localStorage.setItem('frostbit.asset-metadata.v1', JSON.stringify(Object.fromEntries(ids.map(address => [`asset:${address}`, { symbol: 'FB', decimals: 8, icon_url: 'javascript:alert(1)' }]))))
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ tokens: ids.map((address, i) => ({ address, type: 'native', metadata: { ...metadata, decimals: [0, 6, 18][i] } })) }))))
  await fetchTokens('node', { addresses: ids })
  expect(toRawAmt('2', ids[0])).toBe('2')
  expect(toRawAmt('2', ids[1])).toBe('2000000')
  expect(toRawAmt('2', ids[2])).toBe('2000000000000000000')
  expect(assetDisplayLabel(ids[0])).toBe('SAME')
  expect(assetMetadataForAddress(ids[0])?.icon_url).toBeUndefined()
  saveAssetMetadata({ address: ids[0] }, { symbol: 'FB', decimals: 8 })
  expect(getKnownDecimals(ids[0])).toBe(0)
  expect(enrichAsset({ address: ids[0] }).source).toBe('chain')
  expect(enrichAsset({ address: ids[1], type: 'native' }).decimals).toBe(6)
  expect(getKnownDecimals(ids[0])).toBe(0)
  expect(getKnownDecimals(ids[1])).toBe(6)
  enrichAsset({ address: ids[2], type: 'native', metadata: { ...metadata, decimals: 100 } })
  expect(getKnownDecimals(ids[2])).toBeUndefined()
})
it('keeps old native tokens raw and disallows local precision guesses', () => {
  const address = '0x' + 'c'.repeat(64)
  localStorage.setItem('frostbit.asset-metadata.v1', JSON.stringify({ [`asset:${address}`]: { symbol: 'FB', decimals: 8 } }))
  const token = enrichAsset({ address, type: 'native', symbol: 'FB', decimals: 8 })
  expect(token.source).toBe('legacy')
  expect(token.decimals).toBeUndefined()
  expect(formatAssetAmount('100000000', address)).toBe('100000000 raw')
  expect(() => toRawAmt('1', address)).toThrow()
})

it.each(['https://example.invalid:4430/icon%', 'https://user@example.invalid/a', 'https://127.1/a', 'https://host:0/a', 'https://host:01/a', 'https://例子.com/a'])(
  'keeps confirmed names and precision when only icon policy rejects %s', icon_uri => {
    const address = `confirmed-icon-${icon_uri}`
    const value = { ...metadata, decimals: 0, icon_uri, icon_sha256: hexToBase64('0x' + '11'.repeat(32)) }
    expect(() => validateTokenMetadata(value)).toThrow()
    const display = readConfirmedTokenMetadata(value)
    expect(display).toMatchObject({ name: 'Example', symbol: 'SAME', decimals: 0, icon_uri })
    expect(display.icon_error).toBeTruthy()
    enrichAsset({ address, type: 'native', metadata: value })
    expect(assetMetadataForAddress(address)?.source).toBe('chain')
    expect(toRawAmt('2', address)).toBe('2')
  },
)
it('enriches 256 page-local chain metadata records without registering precision or identities', () => {
  const get = vi.fn(() => '{}')
  vi.stubGlobal('localStorage', { getItem: get })
  const tokens = Array.from({ length: 256 }, (_, i) => ({ address: `page-chain-${i}`, type: 'native', metadata }))
  const page = enrichAssetPage(tokens)
  expect(page.every(token => token.decimals === 6)).toBe(true)
  expect(get).toHaveBeenCalledTimes(1)
  for (const token of tokens) expect(getKnownDecimals(token.address)).toBeUndefined()
})

it('leaves a bare AssetID unclassified until its registered type and precision arrive', () => {
  const address = '0x000000000000000000000001' + 'f2'.repeat(20)
  localStorage.setItem('frostbit.asset-metadata.v1', JSON.stringify({ [`asset:${address}`]: { symbol: 'FB', decimals: 8 } }))
  expect(assetMetadataForAddress(address)).toBeUndefined()
  expect(enrichAsset({ address }).decimals).toBeUndefined()
  expect(formatAssetAmount('1000000', address)).toBe('1000000 raw')
  const registered = enrichAsset({ address, type: 'bridged', native_chain: 'eth', native_contract: '0x' + address.slice(-40),
    metadata: { version: 1, name: 'Dollar', symbol: 'USD', decimals: 6 } })
  expect(registered.native_token).toBe(false)
  expect(formatAssetAmount('1000000', address)).toBe('1')
})
