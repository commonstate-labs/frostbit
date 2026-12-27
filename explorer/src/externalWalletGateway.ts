import {
  approveDepositToken,
  checkDepositBalances,
  readDepositProof,
  readDepositTokenDecimals,
  readDepositTokenMetadata,
  readExternalFinalityProgress,
  verifyDepositVault,
} from './deposit'
import { externalWalletCore } from './externalWallet'

export {
  ExternalWalletConnectionError,
  externalWalletErrorMessage,
  type BTCBroadcastTransaction,
  type EVMExchangeTransferParams,
  type ExternalWalletConnection,
  type ExternalWalletID,
  type ExternalWalletKind,
  type ExternalVaultAuthority,
  type ExternalVaultAuthorityCall,
  type ExternalWithdrawalCacheIdentity,
  type ExternalWithdrawalExecution,
  type ExternalWithdrawalExecutionState,
  type TRONExchangeTransferParams,
} from './externalWallet'

                                                                        
                                                                              
                                                                            
                                                       
export const externalWalletGateway = {
  ...externalWalletCore,
  tokens: {
    readDecimals: readDepositTokenDecimals,
    readMetadata: readDepositTokenMetadata,
  },
  deposit: {
    readTokenDecimals: readDepositTokenDecimals,
    readTokenMetadata: readDepositTokenMetadata,
    verifyVault: verifyDepositVault,
    checkBalances: checkDepositBalances,
    approveToken: approveDepositToken,
    readProof: readDepositProof,
    readFinalityProgress: readExternalFinalityProgress,
  },
} as const
