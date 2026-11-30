export const FB_ASSET_ID = '0x0000000000000000000000000000000000000000000000000000000000000001'

export function isAssetID(value) {
  return typeof value === 'string' && /^0x(?!0{64}$)[0-9a-f]{64}$/.test(value)
}

export function normalizeChain(value = '') {
  const chain = String(value || '').trim().toLowerCase()
  if (chain === 'bsc') return 'bnb'
  if (chain === 'arbitrum' || chain === 'arbitrum-one' || chain === 'arbitrum_one') return 'arb'
  return chain
}

export function normalizeContract(chain, value = '') {
  const contract = String(value || '').trim()
  return ['eth', 'bnb', 'base', 'arb'].includes(chain) ? contract.toLowerCase() : contract
}

export function nativeKey(chainValue = '', contractValue = '') {
  const chain = normalizeChain(chainValue)
  return `native:${chain}:${normalizeContract(chain, contractValue)}`
}

   
                                                                             
                                                                               
                                                                               
   
export const GENESIS_ASSET_METADATA = [
  { address: FB_ASSET_ID, metadata: { symbol: 'FB', name: 'Frostbit', decimals: 8, icon_asset: 'FB' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000003', native_chain: 'btc', metadata: { symbol: 'BTC', name: 'Bitcoin', decimals: 8, icon_asset: 'BTC' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000002', native_chain: 'eth', metadata: { symbol: 'ETH', name: 'Ether', decimals: 18, icon_asset: 'ETH' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000004', native_chain: 'bnb', metadata: { symbol: 'BNB', name: 'BNB', decimals: 18, icon_asset: 'BNB' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000006', native_chain: 'base', metadata: { symbol: 'ETH', name: 'Ether (Base)', decimals: 18, icon_asset: 'BASE.ETH' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000007', native_chain: 'arb', metadata: { symbol: 'ETH', name: 'Ether (Arbitrum)', decimals: 18, icon_asset: 'ARB.ETH' } },
  { address: '0x0000000000000000000000000000000000000000000000000000000000000005', native_chain: 'trx', metadata: { symbol: 'TRX', name: 'TRON', decimals: 6, icon_asset: 'TRX' } },
  { address: '0x000000000000000000000001dac17f958d2ee523a2206206994597c13d831ec7', native_chain: 'eth', native_contract: '0xdac17f958d2ee523a2206206994597c13d831ec7', metadata: { symbol: 'USDT', name: 'Tether USD (Ethereum)', decimals: 6, icon_asset: 'ETH.USDT' } },
  { address: '0x000000000000000000000001a0b86991c6218b36c1d19d4a2e9eb0ce3606eb48', native_chain: 'eth', native_contract: '0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48', metadata: { symbol: 'USDC', name: 'USD Coin (Ethereum)', decimals: 6, icon_asset: 'ETH.USDC' } },
  { address: '0x00000000000000002b6653dca614f803b6fd780986a42c78ec9c7f77e6ded13c', native_chain: 'trx', native_contract: 'TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t', metadata: { symbol: 'USDT', name: 'Tether USD (TRON)', decimals: 6, icon_asset: 'TRX.USDT' } },
  { address: '0x000000000000000000002105833589fcd6edb6e08f4c7c32d4f71b54bda02913', native_chain: 'base', native_contract: '0x833589fcd6edb6e08f4c7c32d4f71b54bda02913', metadata: { symbol: 'USDC', name: 'USD Coin (Base)', decimals: 6, icon_asset: 'BASE.USDC' } },
  { address: '0x00000000000000000000a4b1fd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9', native_chain: 'arb', native_contract: '0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9', metadata: { symbol: 'USDT', name: 'Tether USD (Arbitrum)', decimals: 6, icon_asset: 'ARB.USDT' } },
  { address: '0x00000000000000000000a4b1af88d065e77c8cc2239327c5edb3a432268e5831', native_chain: 'arb', native_contract: '0xaf88d065e77c8cc2239327c5edb3a432268e5831', metadata: { symbol: 'USDC', name: 'USD Coin (Arbitrum)', decimals: 6, icon_asset: 'ARB.USDC' } },
  { address: '0x0000000000000000000000016b175474e89094c44da98b954eedeac495271d0f', native_chain: 'eth', native_contract: '0x6b175474e89094c44da98b954eedeac495271d0f', metadata: { symbol: 'DAI', name: 'Dai Stablecoin (Ethereum)', decimals: 18, icon_asset: 'ETH.DAI' } },
  { address: '0x0000000000000000000000388ac76a51cc950d9822d68b83fe1ad97b32cd580d', native_chain: 'bnb', native_contract: '0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d', metadata: { symbol: 'USDC', name: 'USD Coin (BNB)', decimals: 18, icon_asset: 'BNB.USDC' } },
  { address: '0x00000000000000000000003855d398326f99059ff775485246999027b3197955', native_chain: 'bnb', native_contract: '0x55d398326f99059ff775485246999027b3197955', metadata: { symbol: 'USDT', name: 'Tether USD (BNB)', decimals: 18, icon_asset: 'BNB.USDT' } },
]

export const ADDITIONAL_BUILTIN_ASSETS = [
  { address: '', native_chain: 'eth', native_contract: '0x1f9840a85d5af5bf1d1762f925bdaddc4201f984', metadata: { symbol: 'UNI', name: 'Uniswap', decimals: 18, icon_asset: 'ETH.UNI' } },
]

const byAddress = new Map()
const byNative = new Map()
for (const asset of [...GENESIS_ASSET_METADATA, ...ADDITIONAL_BUILTIN_ASSETS]) {
  if (asset.address) byAddress.set(asset.address, asset)
  if (asset.native_chain) byNative.set(nativeKey(asset.native_chain, asset.native_contract), asset)
}

export function builtinAssetForAddress(address) {
  return byAddress.get(String(address ?? '').trim())
}

export function builtinAssetForNativeIdentity(chain, contract) {
  return chain ? byNative.get(nativeKey(chain, contract)) : undefined
}
