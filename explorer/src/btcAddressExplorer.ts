                                                                                 
                                                                                 
export function normalizeBtcNetwork(network?: string): '' | 'mainnet' | 'testnet3' | 'signet' | 'regtest' {
  const n = typeof network === 'string' ? network.trim().toLowerCase() : ''
  if (n === 'testnet') return 'testnet3'
  return n === 'mainnet' || n === 'testnet3' || n === 'signet' || n === 'regtest' ? n : ''
}

export function btcMempoolBaseURL(network?: string): string {
  const n = normalizeBtcNetwork(network)
  return n === 'mainnet' ? 'https://mempool.space' : n === 'testnet3' ? 'https://mempool.space/testnet' : n === 'signet' ? 'https://mempool.space/signet' : ''
}

export function btcCustodyAddress(address?: string, network?: string): string {
  const n = normalizeBtcNetwork(network)
  if (typeof address !== 'string' || address.length > 90 || !n) return ''
  const bech32 = address === address.toLowerCase() || address === address.toUpperCase()
    ? address.toLowerCase() : ''
  const mainnet = n === 'mainnet'
  const prefix = mainnet ? 'bc' : n === 'regtest' ? 'bcrt' : 'tb'
  if (new RegExp(`^${prefix}1[ac-hj-np-z02-9]{11,87}$`).test(bech32)) return address
  const base58 = mainnet ? /^[13][1-9A-HJ-NP-Za-km-z]{25,34}$/ : /^[mn2][1-9A-HJ-NP-Za-km-z]{25,34}$/
  return base58.test(address) ? address : ''
}

export function btcAddressExplorerURL(address?: string, network?: string): string {
  const value = btcCustodyAddress(address, network)
  const base = btcMempoolBaseURL(network)
  return value && base ? `${base}/address/${encodeURIComponent(value)}` : ''
}
