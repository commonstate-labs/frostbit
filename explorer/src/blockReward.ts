import { FB_ASSET_ID, builtinAssetForAddress } from '../../shared/assetMetadata.mjs'
import { fmtAmt } from './utils'

                                                                            
const fbDecimals = builtinAssetForAddress(FB_ASSET_ID)?.metadata.decimals

export function formatBlockReward(block: { block_reward?: string; accumulated_reward?: string }): string {
  return fmtAmt(block.block_reward || block.accumulated_reward, fbDecimals)
}
