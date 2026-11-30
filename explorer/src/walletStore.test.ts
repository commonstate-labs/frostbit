import { beforeEach, describe, expect, it, vi } from 'vitest'

const calls = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(), send: vi.fn() }))
vi.mock('./local20Wallet', async () => {
  const { reactive } = await import('vue')
  return {
    local20Wallet: reactive({ address: '', walletId: '', chainId: '' }),
    connectLocal20Wallet: calls.connect,
    disconnectLocal20Wallet: calls.disconnect,
    sendLocal20WalletTransaction: calls.send,
  }
})

describe('shared third-party wallet identity', () => {
  beforeEach(async () => {
    vi.clearAllMocks()
    const { local20Wallet } = await import('./local20Wallet')
    Object.assign(local20Wallet, { address: '', walletId: '', chainId: '' })
  })

  it('connects only the explicitly selected provider', async () => {
    const { local20Wallet } = await import('./local20Wallet')
    const { connectWallet, wallet } = await import('./walletStore')
    calls.connect.mockImplementation(async id => Object.assign(local20Wallet, { walletId: id, address: '0x1111111111111111111111111111111111111111' }))
    await expect(connectWallet('okx')).resolves.toBe('0x1111111111111111111111111111111111111111')
    expect(calls.connect).toHaveBeenCalledExactlyOnceWith('okx')
    expect(wallet.connected).toBe(true)
  })

  it('shares account changes without a second provider or background polling', async () => {
    const { local20Wallet } = await import('./local20Wallet')
    const { refreshWalletAccount, wallet } = await import('./walletStore')
    Object.assign(local20Wallet, { address: '0x2222222222222222222222222222222222222222' })
    expect(wallet.address).toBe(local20Wallet.address)
    await expect(refreshWalletAccount()).resolves.toBe(local20Wallet.address)
    expect(calls.connect).not.toHaveBeenCalled()
  })

  it('delegates disconnect and typed transactions to the selected wallet', async () => {
    const { disconnectWallet, sendWalletTransaction } = await import('./walletStore')
    disconnectWallet()
    expect(calls.disconnect).toHaveBeenCalledOnce()
    const intent = { type: 'transfer', to: '0x1111111111111111111111111111111111111111', amount: '1', token: 'FB' }
    await sendWalletTransaction('127.0.0.1:22600', intent)
    expect(calls.send).toHaveBeenCalledExactlyOnceWith('127.0.0.1:22600', intent)
  })

  it('forwards cancellation to the selected wallet transaction flow', async () => {
    const { sendWalletTransaction } = await import('./walletStore')
    const intent = { type: 'transfer', to: '0x1111111111111111111111111111111111111111', amount: '1', token: 'FB' }
    const options = { signal: new AbortController().signal, onSubmitting: vi.fn() }
    await sendWalletTransaction('127.0.0.1:22600', intent, options)
    expect(calls.send).toHaveBeenCalledExactlyOnceWith('127.0.0.1:22600', intent, options)
  })
})
