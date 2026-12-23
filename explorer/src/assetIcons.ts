import arbIcon from './assets/token-icons/arb.png'
import baseIcon from './assets/token-icons/base.png'
import bnbIcon from './assets/token-icons/bnb.svg'
import bscIcon from './assets/token-icons/bsc.png'
import btcIcon from './assets/token-icons/btc.svg'
import daiIcon from './assets/token-icons/dai.svg'
import ethIcon from './assets/token-icons/eth.svg'
import fbIcon from './assets/fb.svg'
import trxIcon from './assets/token-icons/trx.svg'
import usdcIcon from './assets/token-icons/usdc.svg'
import usdtIcon from './assets/token-icons/usdt.svg'

const MARKET_ICON_MODULES = import.meta.glob('./assets/market-icons/*.{png,svg}', {
  eager: true,
  query: '?url',
  import: 'default',
}) as Record<string, string>

const MARKET_ICONS: Record<string, string> = {}
for (const [path, url] of Object.entries(MARKET_ICON_MODULES)) {
  const file = path.split('/').pop() || ''
  const key = file.replace(/\.(png|svg)$/i, '').toUpperCase()
  if (key && url) MARKET_ICONS[key] = url
}

const MARKET_ALIASES: Record<string, string> = {
  GOOG: 'GOOGL',
  'BRK.B': 'BRKB',
  'BRK-B': 'BRKB',
  GOLD: 'XAU',
  GLD: 'XAU',
  SILVER: 'XAG',
  SLV: 'XAG',
  OIL: 'WTI',
}

const ICONS: Record<string, string> = {
  ...MARKET_ICONS,
  ARB: arbIcon,
  ARBITRUM: arbIcon,
  BASE: baseIcon,
  BNB: bnbIcon,
  BSC: bscIcon,
  SMARTCHAIN: bscIcon,
  BTC: btcIcon,
  BITCOIN: btcIcon,
  DAI: daiIcon,
  ETH: ethIcon,
  ETHER: ethIcon,
  ETHEREUM: ethIcon,
  FB: fbIcon,
  FROSTBIT: fbIcon,
  TRX: trxIcon,
  TRON: trxIcon,
  USDC: usdcIcon,
  USDT: usdtIcon,
}

export interface AssetIconParts {
  chain?: string
  symbol: string
}

export function normalizeAssetKey(value?: string | number | null): string {
  const raw = String(value ?? '').trim()
  if (!raw) return ''
  const upper = raw.toUpperCase()
  if (upper === 'WETH') return 'ETH'
  if (upper === 'WBTC' || upper === 'BTCB') return 'BTC'
  if (upper === 'BNBCHAIN' || upper === 'BNB SMART CHAIN') return 'BSC'
  return MARKET_ALIASES[upper] || upper
}

export function parseAssetIconParts(asset?: string | number | null): AssetIconParts {
  const raw = String(asset ?? '').trim()
  if (!raw) return { symbol: '' }
  const normalized = raw.replace(/\//g, '_').toUpperCase()
  if (MARKET_ALIASES[normalized]) return { symbol: MARKET_ALIASES[normalized] }
  const dotParts = normalized.split('.').filter(Boolean)
  if (dotParts.length >= 2) {
    return {
      chain: normalizeAssetKey(dotParts[0]),
      symbol: normalizeAssetKey(dotParts[dotParts.length - 1]),
    }
  }
  return { symbol: normalizeAssetKey(normalized) }
}

export function hasMarketIcon(asset?: string | number | null): boolean {
  const key = normalizeAssetKey(asset)
  return Boolean(key && MARKET_ICONS[key])
}

export function assetIconUrl(asset?: string | number | null): string {
  const { symbol } = parseAssetIconParts(asset)
  return ICONS[symbol] || ''
}

export function assetChainIconUrl(asset?: string | number | null): string {
  const { chain, symbol } = parseAssetIconParts(asset)
  if (!chain || chain === symbol) return ''
  return ICONS[chain] || ''
}

export function assetFallbackText(asset?: string | number | null): string {
  const { symbol } = parseAssetIconParts(asset)
  return (symbol || '?').slice(0, 1)
}

export function assetDisplaySymbol(asset?: string | number | null): string {
  const { symbol } = parseAssetIconParts(asset)
  return symbol || String(asset ?? '').trim()
}

export function hasAssetIcon(asset?: string | number | null): boolean {
  const { symbol } = parseAssetIconParts(asset)
  return !!ICONS[symbol]
}
