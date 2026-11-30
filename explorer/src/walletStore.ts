import { reactive } from 'vue'
import { local20Wallet, connectLocal20Wallet, disconnectLocal20Wallet, sendLocal20WalletTransaction, type Local20WalletID, type Local20TransactionOptions } from './local20Wallet'
import type { WalletTransactionDescription } from './local20WalletActions'

                                                                             
                                                                              
export const wallet = reactive({
  get address() { return local20Wallet.address },
  get connected() { return !!local20Wallet.address },
})

export async function connectWallet(id: Local20WalletID): Promise<string> {
  await connectLocal20Wallet(id)
  return local20Wallet.address
}

export async function refreshWalletAccount(): Promise<string> {
  return local20Wallet.address
}

export const disconnectWallet = disconnectLocal20Wallet

export function walletAvailable(): boolean {
  return !!local20Wallet.address
}

export async function sendWalletTransaction(node: string, payload: WalletTransactionDescription, options?: Local20TransactionOptions) {
  return options ? sendLocal20WalletTransaction(node, payload, options) : sendLocal20WalletTransaction(node, payload)
}

export function shortAddr(addr: string) {
  return addr ? `${addr.slice(0, 8)}…${addr.slice(-6)}` : ''
}
