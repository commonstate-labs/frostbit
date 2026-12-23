// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App, type Ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { ZeroAddress, id, keccak256, toUtf8Bytes } from 'ethers'
import en from './locales/en'
import { needsAssetIdentity } from './assetMetadata'
import WithdrawClaimPanel from './components/frost/WithdrawClaimPanel.vue'
import { signedResult, signedV4Result } from './withdrawClaimFixtures.test-helper'
import { bitcoinTransactionID, RECEIVE_SWEEP_INTERFACE, WITHDRAW_INTERFACE, WITHDRAW_WITH_HANDOVERS_INTERFACE } from './withdrawClaim'
import { ExternalWalletConnectionError } from './externalWallet'
import { bridgeTaskState, isBridgeTaskActive, isBridgeTaskNeedsPoll, resetBridgeTasksForTest, setBridgeCapsuleContext, upsertBridgeTask } from './bridgeTaskStore'

const mocks = vi.hoisted(() => ({
  fetch: vi.fn(), detail: vi.fn(), parts: vi.fn(), part: vi.fn(), receipt: vi.fn(), connect: vi.fn(), submit: vi.fn(), execution: vi.fn(), btcBroadcast: vi.fn(), cancel: vi.fn(), confirm: vi.fn(),
  okxReady: { value: false },
  wallet: { address: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', connected: true },
}))
vi.mock('./api', () => ({ fetchWithdrawResult: mocks.fetch, fetchFrostWithdrawDetail: mocks.detail, fetchBTCWithdrawPart: mocks.part, fetchBTCParts: mocks.parts, fetchWalletTransactionReceipt: mocks.receipt }))
vi.mock('./externalWalletGateway', async importOriginal => {
  const original = await importOriginal<any>()
  return {
    ...original,
    externalWalletGateway: {
      ...original.externalWalletGateway,
      wallets: { ...original.externalWalletGateway.wallets, connect: mocks.connect },
      withdrawal: {
        ...original.externalWalletGateway.withdrawal,
        submit: mocks.submit,
        readExecution: mocks.execution,
        readV2State: async () => ({epoch: "9007199254740993", nextBatchSeq: "7"}),
        readSubmission: async () => undefined,
        submitV2Step: mocks.submit,
      },
      bitcoin: {
        ...original.externalWalletGateway.bitcoin,
        canBroadcast: () => mocks.okxReady.value,
        broadcast: mocks.btcBroadcast,
      },
    },
  }
})
vi.mock('./explorerStore', () => ({ baseHttp: () => 'http://test' }))
vi.mock('./walletStore', () => ({ wallet: mocks.wallet, walletAvailable: () => true, sendWalletTransaction: mocks.cancel }))
vi.mock('./local20Wallet', () => ({}))

function all(root: HTMLElement): HTMLElement[] { return Array.from(root.querySelectorAll<HTMLElement>('*')) }
function text(root: HTMLElement): string { return root.textContent || '' }
async function flush() { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }
let app: App<Element> | undefined
function mount(id: string | Ref<string> = 'withdraw-alice-1', node = 'node-1') {
  const root = document.createElement('div')
  app = createApp({ render: () => h(WithdrawClaimPanel, { node, withdrawId: typeof id === 'string' ? id : id.value }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  return root
}
function mountRequest(requestTxId = 'request-alice') {
  const root = document.createElement('div')
  app = createApp({ render: () => h(WithdrawClaimPanel, { node: 'node-1', requestTxId }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  return root
}
function button(root: HTMLElement, label: string): HTMLButtonElement {
  const found = Array.from(root.querySelectorAll('button')).find(child => text(child).includes(label))
  if (!found) throw new Error(`Button not found: ${label}`)
  return found
}
async function click(target: HTMLButtonElement) { target.click(); await flush() }

describe('two-stage withdrawal UI', () => {
  beforeEach(() => {
    mocks.fetch.mockReset(); mocks.detail.mockReset(); mocks.receipt.mockReset(); mocks.connect.mockReset(); mocks.submit.mockReset(); mocks.execution.mockReset(); mocks.btcBroadcast.mockReset(); mocks.cancel.mockReset(); mocks.confirm.mockReset()
    mocks.detail.mockResolvedValue({
      withdraw_id: 'withdraw-alice-1', chain: 'ETH', status: 'SIGNING', amount: '1', receiver: '0x1', height: 10,
      signing_progress: { scope: 'single', chain_status: 'SIGNING', authority_basis: 'unobserved', operator: { state: 'SIGNING' }, guardian: { state: 'WAITING_OPERATOR' } },
    })
    mocks.okxReady.value = false
    mocks.wallet.address = '0x215fbd5987f71575ea8324ed91994a0a58a18de8'; mocks.wallet.connected = true
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn() })
    vi.stubGlobal('confirm', mocks.confirm)
    mocks.confirm.mockReturnValue(true)
    mocks.cancel.mockResolvedValue({ txId: 'cancel-alice' })
    mocks.receipt.mockResolvedValue({ tx_id: 'request-alice', status: 'SUCCESS', block_height: 10 })
    mocks.connect.mockResolvedValue({ account: `0x${'44'.repeat(20)}`, kind: 'evm', provider: {}, legacy: false })
    mocks.submit.mockResolvedValue(`0x${'aa'.repeat(32)}`)
    mocks.execution.mockResolvedValue({ state: 'unclaimed' })
  })
  afterEach(() => { app?.unmount(); resetBridgeTasksForTest(); vi.useRealTimers(); vi.unstubAllGlobals() })
  it('shows v3 parent buckets and pages child links without treating the aggregate as one BTC artifact', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), chain: 'BTC', asset: 'br_btc', btc_protocol_version: 3, unallocated_amount: '0', claimed_amount: '0', signed_amount: '100000000', refunded_amount: '0', max_total_fee: '10000', committed_fee: '2000', max_parts: 4, next_part_seq: '5', raw_tx_hex: undefined, artifact_id: undefined })
    mocks.parts.mockResolvedValue({ parent_id: 'withdraw-alice-1', items: [{ job_id: 'btc-part-1', parent_id: 'withdraw-alice-1', part_seq: '1', status: 'SIGNED', gross_amount: '25000000', fee_amount: '500', vault_id: 0 }], limit: 50, has_more: false })
    const root = mount(); await flush()
    expect(text(root)).toContain('100000000 / 0 sat')
    expect(text(root)).toContain('does not confirm BTC payment')
    expect(root.querySelector('a[href*="withdraw-part/btc-part-1"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="withdraw-step-two"]')).toBeNull()
    expect(mocks.parts).toHaveBeenCalledOnce()
    expect(mocks.part).not.toHaveBeenCalled()
    expect(text(root)).not.toContain('No complete signed withdrawal result')
  })
  it('shows both steps without fetching a result before a request exists', async () => {
    const root = mount(''); await flush()
    expect(root.querySelector('[data-testid="withdraw-step-one"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.textContent).toContain('Complete step 1')
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.getAttribute('aria-current')).toBeNull()
    expect(mocks.fetch).not.toHaveBeenCalled()
    expect(mocks.connect).not.toHaveBeenCalled()
  })
  it('clears the old claim and ignores its pending fetch when starting a new request', async () => {
    let finish!: (value: unknown) => void
    mocks.fetch.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const selected = ref('withdraw-alice-1')
    const root = mount(selected); await flush()
    selected.value = ''; await flush()
    finish(signedResult()); await flush()
    expect(text(root)).toContain('Complete step 1')
    expect(text(root)).not.toContain('Signed result generated')
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
  })
  it('automatically advances from signing progress to a usable claim action without claiming payment', async () => {
    vi.useFakeTimers()
    mocks.fetch.mockResolvedValueOnce({ ...signedResult(), status: 'SIGNING', calldata: undefined }).mockResolvedValueOnce(signedResult())
    const root = mount(); await flush()
    const signingProgress = root.querySelector<HTMLElement>('[data-testid="frost-signing-progress"]')!
    expect(signingProgress.textContent).toContain('Waiting for operator threshold and guardian authorization')
    expect(root.querySelector('[data-testid="withdraw-dual-signatures"]')).toBeNull()
    expect(signingProgress.querySelector('[role="progressbar"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.textContent).toContain('signed result is not ready')
    expect(all(root).some(child => child.tagName === 'BUTTON' && text(child).includes('Pay fees'))).toBe(false)
    expect(all(root).some(child => child.tagName === 'BUTTON' && text(child).includes('Refresh DEX result'))).toBe(false)
    await vi.advanceTimersByTimeAsync(2_500); await flush()
    expect(text(root)).toContain('Signed result generated')
    const signatures = root.querySelector('[data-testid="withdraw-dual-signatures"]')!
    expect(signatures.textContent).toContain('Operator committee threshold signature')
    expect(signatures.textContent).toContain('Guardian signature')
    expect(signatures.textContent).toContain('rx: 1')
    expect(signatures.textContent).toContain('rx: 4')
    expect(signatures.textContent).toContain('permanently stored with the finalized DEX signing result')
    expect(signatures.textContent).toContain('signed-1')
    expect(root.querySelector('[data-testid="frost-signing-progress"]')).toBeNull()
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.getAttribute('aria-current')).toBe('step')
    expect(text(root)).toContain('123.456789012345678901')
    expect(text(root)).toContain('Earlier signed obligations remain protected')
    await click(button(root, 'Connect Browser EVM wallet'))
    await click(button(root, 'Prepare next action'))
    await click(button(root, 'Confirm and send'))
    expect(text(root)).toContain('Wallet returned transaction hash')
    expect(text(root)).toContain('waiting for on-chain execution')
    expect(mocks.submit).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
    expect(text(root)).toContain('read directly from the target-chain Vault')
  })
  it('warns when the executable calldata carries an idempotent vault handover proof', async () => {
    const result = signedResult({ includes_handover: true })
    const ordinary = WITHDRAW_INTERFACE.decodeFunctionData('withdrawBatch', result.calldata!)
    result.calldata = WITHDRAW_WITH_HANDOVERS_INTERFACE.encodeFunctionData('withdrawBatchWithHandovers', [
      ordinary[0], [1n, 2n, 3n], ordinary[2], [[BigInt(result.epoch!) - 1n, BigInt(result.epoch!), 1n, 2n, 7n, 4n, 5n, 6n, 7n, 8n, 9n]],
    ])
    mocks.fetch.mockResolvedValue(result)
    const root = mount(); await flush()
    const notice = root.querySelector<HTMLElement>('[data-testid="withdraw-handover-notice"]')
    expect(notice?.textContent).toContain('adding two verifications per epoch')
    expect(notice?.textContent).toContain('bounded preceding actions')
  })
  it('shows mixed-token gross, reward and net amounts for the whole batch', async () => {
    const result = signedResult()
    const token = `0x${'33'.repeat(20)}`
    const secondID = keccak256(toUtf8Bytes('withdraw-bob-2'))
    const batch = {
      domain: id('DEX_VAULT_MIXED_WITHDRAW_BATCH_V1'), chainId: result.chain_id, vault: result.vault_address,
      epoch: result.epoch, batchSeq: result.batch_seq, rewardTokens: [ZeroAddress, token],
      items: [
        { requestId: result.request_id, token: ZeroAddress, to: result.receiver, grossAmount: result.gross_amount, rewardIndex: 0 },
        { requestId: secondID, token, to: `0x${'44'.repeat(20)}`, grossAmount: '20001', rewardIndex: 1 },
      ],
    }
    result.reward_tokens = [ZeroAddress, token]
    result.items = [result.items![0]!, {
      withdraw_id: 'withdraw-bob-2', request_id: secondID, token, to: `0x${'44'.repeat(20)}`,
      gross_amount: '20001', broadcast_fee: '3', net_amount: '19998', reward_index: 1,
    }]
    result.calldata = WITHDRAW_INTERFACE.encodeFunctionData('withdrawBatch', [batch, [1n, 2n, 3n], [4n, 5n, 6n]])
    mocks.fetch.mockResolvedValue(result)
    const root = mount(); await flush()
    const details = root.querySelector<HTMLElement>('[data-testid="withdraw-batch-details"]')!
    expect(details.textContent).toContain('Mixed-asset batch #7 · 2 withdrawals')
    expect(details.textContent).toContain(token)
    expect(details.textContent).toContain('20001 base units')
    expect(details.textContent).toContain('3 base units')
    expect(details.textContent).toContain('19998 base units')
  })
  it('blocks a later batch and identifies the expected and provided sequence numbers', async () => {
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.execution.mockResolvedValue({ state: 'unclaimed', expectedBatchSeq: '6', providedBatchSeq: '7' })
    const root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    const warning = root.querySelector<HTMLElement>('[data-testid="batch-sequence-warning"]')!
    expect(warning.textContent).toContain('provides batchSeq 7')
    expect(warning.textContent).toContain('expects batchSeq 6')
    expect(warning.textContent).toContain('artifact for batchSeq 6')
    expect(button(root, 'Prepare next action').disabled).toBe(false)
    expect(mocks.submit).not.toHaveBeenCalled()
  })
  it('does not report a sequence blocker after this batch is already consumed', async () => {
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.execution.mockResolvedValue({ state: 'executed', expectedBatchSeq: '8', providedBatchSeq: '7' })
    const root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(root.querySelector('[data-testid="batch-sequence-warning"]')).toBeNull()
    expect(text(root)).toContain(en.withdrawClaim.externalExecuted)
  })
  it('shows an animated green wait state until the DEX transaction is packed, then a green check and keeps polling', async () => {
    vi.useFakeTimers()
    mocks.receipt
      .mockResolvedValueOnce({ tx_id: 'request-alice', error: 'receipt not found' })
      .mockResolvedValueOnce({ tx_id: 'request-alice', status: 'SUCCESS', block_height: 11 })
    mocks.fetch
      .mockResolvedValueOnce({ ...signedResult(), status: 'SIGNING', calldata: undefined })
      .mockResolvedValueOnce(signedResult())
    const root = mountRequest(); await flush()
    const status = root.querySelector<HTMLElement>('[data-testid="dex-withdraw-status"]')!
    expect(status.textContent).toContain('Waiting for the DEX withdrawal transaction to be confirmed')
    expect(status.classList.contains('failed')).toBe(false)
    expect(status.querySelector('.dex-status-spinner')).not.toBeNull()
    expect(root.querySelector('.claim-error')).toBeNull()
    expect(mocks.fetch).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(2_500); await flush()
    expect(status.textContent).toContain('DEX on-chain confirmation complete')
    expect(status.querySelector('.dex-status-check')).not.toBeNull()
    expect(root.querySelector('[data-testid="frost-signing-progress"]')?.textContent).toContain('Waiting for operator threshold and guardian authorization')

    await vi.advanceTimersByTimeAsync(2_500); await flush()
    expect(text(root)).toContain('Signed result generated')
    expect(root.querySelector('[data-testid="frost-signing-progress"]')).toBeNull()
    expect(mocks.receipt).toHaveBeenCalledTimes(2)
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
  })
  it('keeps a finalized DEX failure red and does not poll for a signing result', async () => {
    vi.useFakeTimers()
    mocks.receipt.mockResolvedValue({ tx_id: 'request-alice', status: 'FAILED', error: 'insufficient balance' })
    const root = mountRequest(); await flush()
    const status = root.querySelector<HTMLElement>('[data-testid="dex-withdraw-status"]')!
    expect(status.classList.contains('failed')).toBe(true)
    expect(status.querySelector('.dex-status-failed')).not.toBeNull()
    expect(text(root)).toContain('insufficient balance')
    await vi.advanceTimersByTimeAsync(10_000); await flush()
    expect(mocks.receipt).toHaveBeenCalledTimes(1)
    expect(mocks.fetch).not.toHaveBeenCalled()
  })
  it('fails closed for a mismatched response and never connects a wallet', async () => {
    mocks.fetch.mockResolvedValue(signedResult({ withdraw_id: 'other-id' }))
    const root = mount(); await flush()
    expect(text(root)).toContain('result does not match')
    expect(all(root).some(child => child.tagName === 'BUTTON' && text(child).includes('Pay fees'))).toBe(false)
    expect(mocks.connect).not.toHaveBeenCalled()
  })
  it('delivers BTC raw transaction and dependencies without wallet controls', async () => {
    const base = `01${'11'.repeat(32)}0000000000ffffffff0101000000000000000151`
    const raw = `020000000001${base}0101aa00000000`
    mocks.fetch.mockResolvedValue({ ...signedResult(), chain: 'BTC', amount: '3000', requested_amount: '3000', network_fee: '1000', received_amount: '2000', raw_tx_hex: raw, txid: bitcoinTransactionID(raw), dependencies: [] })
    const root = mount(); await flush()
    expect(text(root)).toContain('Complete signed transaction')
    expect(root.querySelector('[data-testid="btc-dual-signature-hint"]')?.textContent).toContain('operator threshold signature and a fixed guardian signature')
    expect(root.querySelector('[data-testid="btc-dual-signature-hint"]')?.textContent).toContain('DEX signing does not mean BTC confirmation')
    expect(text(root)).toContain('Requested debit')
    expect(text(root)).toContain('Miner fee share')
    expect(text(root)).toContain('Recipient amount')
    expect(root.querySelector('textarea')?.value).toBe(raw)
    expect(all(root).some(child => child.tagName === 'BUTTON' && text(child).includes('wallet'))).toBe(false)
    expect(text(root)).not.toContain('signatures become invalid')
  })
  it('uses OKX pushTx as an explicit BTC broadcast fallback', async () => {
    const base = `01${'11'.repeat(32)}0000000000ffffffff0101000000000000000151`
    const raw = `020000000001${base}0101aa00000000`
    const txid = bitcoinTransactionID(raw)
    mocks.okxReady.value = true
    mocks.btcBroadcast.mockResolvedValue(txid)
    mocks.fetch.mockResolvedValue({ ...signedResult(), chain: 'BTC', btc_network: 'mainnet', amount: '3000', requested_amount: '3000', network_fee: '1000', received_amount: '2000', raw_tx_hex: raw, txid, dependencies: [] })
    const root = mount(); await flush()
    await click(button(root, 'Broadcast with OKX Wallet'))
    expect(mocks.btcBroadcast).toHaveBeenCalledTimes(1)
    expect(text(root)).toContain('OKX Wallet returned TXID')
    expect(text(root)).toContain(txid)
  })
  it('ignores a late result after the selected request changes', async () => {
    let finishOld!: (value: unknown) => void
    mocks.fetch.mockReturnValueOnce(new Promise(resolve => { finishOld = resolve })).mockResolvedValueOnce(signedResult({ withdraw_id: 'withdraw-bob-2' }))
    const selected = ref('withdraw-alice-1')
    const root = mount(selected); await flush()
    selected.value = 'withdraw-bob-2'; await flush()
    finishOld(signedResult()); await flush()
    expect(text(root)).toContain('withdraw-bob-2')
    expect(text(root)).not.toContain('withdraw-alice-1')
    expect(text(root)).toContain('Signed result generated')
  })
  it('keeps the signature and retry action after a wallet refusal', async () => {
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.submit.mockRejectedValueOnce(new Error('User rejected transaction'))
    const root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    await click(button(root, 'Prepare next action'))
    await click(button(root, 'Confirm and send'))
    expect(text(root)).toContain('User rejected transaction')
    expect(text(root)).toContain('Signed result generated')
    expect(button(root, 'Prepare next action').disabled).toBe(false)
    expect(mocks.fetch).toHaveBeenCalledTimes(1)
  })
  it('uses the shared wallet registry for OKX and translates missing-account failures', async () => {
    vi.stubGlobal('okxwallet', { request: vi.fn() })
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.connect.mockRejectedValue(new ExternalWalletConnectionError('accountUnavailable', 'OKX Wallet', 'Unable to find any account for 60'))
    const root = mount(); await flush()
    expect(root.querySelector('select')?.value).toBe('okx')
    await click(button(root, 'Connect OKX Wallet'))
    expect(mocks.connect).toHaveBeenCalledWith(expect.objectContaining({ kind: 'evm' }), 'okx')
    expect(text(root)).toContain('OKX Wallet did not provide an EVM account')
    expect(text(root)).not.toContain('Unable to find any account for 60')
  })
  it.each([
    ['consumed', en.withdrawClaim.externalConsumed],
    ['payment_failed', en.withdrawClaim.externalPaymentFailed],
  ])('blocks %s without falsely displaying verified payment', async (state, message) => {
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.execution.mockResolvedValue({ state, expectedBatchSeq: '8', providedBatchSeq: '7' })
    const root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(mocks.execution).toHaveBeenCalledWith(expect.objectContaining({ kind: 'evm' }), expect.objectContaining({ kind: 'evm' }), undefined)
    expect(root.querySelector('[data-testid="external-withdraw-status"]')?.textContent).toContain(message)
    expect(root.querySelector('[data-testid="handover-v2-actions"]')).toBeNull()
    expect(localStorage.setItem).toHaveBeenCalledWith(expect.stringContaining('dex-withdraw-external-v2'), expect.stringContaining(`"state":"${state}"`))
    expect(mocks.submit).not.toHaveBeenCalled()
  })
  it('replaces an older failed hash with the active batch journal hash returned by the facade', async () => {
    const oldHash = `0x${'aa'.repeat(32)}`, activeHash = `0x${'bb'.repeat(32)}`
    vi.stubGlobal('localStorage', { getItem: (key: string) => key.startsWith('dex-withdraw-external-v2:') ? JSON.stringify({ version: 3, hash: oldHash, state: 'failed', checkedAt: 1 }) : null, setItem: vi.fn() })
    mocks.fetch.mockResolvedValue(signedResult())
    mocks.execution.mockResolvedValue({ state: 'pending', transactionHash: activeHash })
    const root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(root.querySelector('.claim-hash')?.textContent).toContain(activeHash)
    expect(root.querySelector('.claim-hash')?.textContent).not.toContain(oldHash)
    expect(mocks.submit).not.toHaveBeenCalled()
  })
  it('keeps unknown token amounts in exact base units', async () => {
    mocks.fetch.mockResolvedValue(signedResult({ asset: 'br_unknown_token', token_address: `0x${'33'.repeat(20)}`, is_native: false }))
    const root = mount(); await flush()
    expect(text(root)).toContain('123456789012345678901 base units')
    expect(text(root)).toContain('Unrecognized token')
    expect(text(root)).toContain(`0x${'33'.repeat(20)}`)
    expect(text(root)).not.toContain('123.456789012345678901')
    expect(needsAssetIdentity('br_unknown_token')).toBe(true)
  })
  it('renders a minimal pending TRX response without token metadata', async () => {
    mocks.fetch.mockResolvedValue({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', chain: 'TRX', asset: 'br_pending_trx_token', amount: '1000000', receiver: 'T-pending-recipient', is_native: false })
    const root = mount(); await flush()
    expect(text(root)).toContain('Waiting for DEX to process the request')
    expect(text(root)).toContain('1000000 base units')
    expect(text(root)).not.toContain('Unrecognized token')
    expect(mocks.connect).not.toHaveBeenCalled()
  })
  it('lets only the requester cancel a queued withdrawal and closes signing after confirmation', async () => {
    mocks.fetch
      .mockResolvedValueOnce({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', requester: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
      .mockResolvedValueOnce({ version: 1, status: 'CANCELLED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', requester: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
    mocks.receipt.mockResolvedValue({ tx_id: 'cancel-alice', status: 'SUCCESS', block_height: 12 })
    const root = mount(); await flush()

    expect(text(root)).toContain('charges a runtime fee')
    await click(button(root, 'Cancel withdrawal'))

    expect(mocks.confirm).toHaveBeenCalledWith(en.withdrawClaim.cancelConfirm)
    expect(mocks.cancel).toHaveBeenCalledExactlyOnceWith('node-1', { type: 'frost_withdraw_cancel', withdrawId: 'withdraw-alice-1' })
    expect(text(root)).toContain('This withdrawal was cancelled')
    expect(root.querySelector('[data-testid="cancel-withdrawal"]')).toBeNull()
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.textContent).toContain('FROST signing will not start')
    expect(mocks.fetch).toHaveBeenCalledTimes(2)
  })
  it('uses the recorded owner when cancelling a queued withdrawal with historical proof metadata', async () => {
    const originalRequestTx = '0x0a04deadbeef'
    mocks.fetch
      .mockResolvedValueOnce({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', requester: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', original_request_tx: originalRequestTx, chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
      .mockResolvedValueOnce({ version: 1, status: 'CANCELLED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', requester: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
    mocks.receipt.mockResolvedValue({ tx_id: 'cancel-alice', status: 'SUCCESS', block_height: 12 })
    const root = mount(); await flush()
    await click(button(root, 'Cancel withdrawal'))
    expect(mocks.cancel).toHaveBeenCalledExactlyOnceWith('node-1', { type: 'frost_withdraw_cancel', withdrawId: 'withdraw-alice-1' })
  })
  it('cancels a Local20 queued withdrawal by its recorded 0x requester without the legacy proof', async () => {
    mocks.wallet.address = `0x${'a1'.repeat(20)}`
    mocks.fetch.mockResolvedValue({
      version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice',
      requester: mocks.wallet.address, chain: 'BTC', asset: 'br_btc', amount: '10000',
      receiver: 'bc1qrecipient', original_request_tx: '0x0102',
    })
    const root = mount('withdraw-alice-1', '127.0.0.1:16000'); await flush()
    await click(button(root, 'Cancel withdrawal'))
    expect(mocks.cancel).toHaveBeenCalledExactlyOnceWith('127.0.0.1:16000', { type: 'frost_withdraw_cancel', withdrawId: 'withdraw-alice-1' })
  })
  it('fails closed when the connected wallet is not the queued withdrawal requester', async () => {
    mocks.fetch.mockResolvedValue({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', requester: '0x267fdff841b3fce78b0a1d977be4cce55d59d7f1', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="cancel-withdrawal"]')).toBeNull()
    expect(all(root).some(child => child.tagName === 'BUTTON' && text(child).includes('Cancel withdrawal'))).toBe(false)
    expect(mocks.cancel).not.toHaveBeenCalled()
  })
  it('fails closed when a legacy queued withdrawal has no verifiable requester', async () => {
    mocks.fetch.mockResolvedValue({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-alice-1', request_tx_id: 'request-alice', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="cancel-withdrawal"]')).toBeNull()
    expect(mocks.cancel).not.toHaveBeenCalled()
  })
  it('does not offer cancellation once FROST signing has started', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', requester: '0x215fbd5987f71575ea8324ed91994a0a58a18de8', calldata: undefined })
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="cancel-withdrawal"]')).toBeNull()
    expect(mocks.cancel).not.toHaveBeenCalled()
  })
  it('separates operator threshold and guardian signing cards without exposing raw runtime errors or unlocking step two', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', calldata: undefined })
    mocks.detail.mockResolvedValue({
      withdraw_id: 'withdraw-alice-1', chain: 'BTC', status: 'SIGNING', amount: '100000', receiver: 'tb1pdest', height: 100,
      derived_status: 'WAIT_GUARDIAN',
      signing_progress: {
        scope: 'single', chain_status: 'SIGNING', authority_basis: 'runtime_observed',
        operator: { state: 'OBSERVED_DONE', timestamp: 2000 },
        guardian: { state: 'BLOCKED', timestamp: 2000 },
        updated_at: 2000,
      },
    })
    const root = mount(); await flush()
    const opCard = root.querySelector<HTMLElement>('[data-testid="operator-signing-card"]')!
    const guardCard = root.querySelector<HTMLElement>('[data-testid="guardian-signing-card"]')!
    expect(opCard.textContent).toContain('Operator threshold signature')
    expect(opCard.textContent).toContain('Completed (pending on-chain)')
    expect(guardCard.textContent).toContain('Guardian signature')
    expect(guardCard.textContent).toContain('Waiting for guardian readiness')
    expect(root.querySelector('.signing-party-reason')).toBeNull()
    expect(root.textContent).not.toContain('HTTP 503')
    expect(root.textContent).not.toContain('test signing barrier')
    expect(root.querySelector('[data-testid="dual-signing-basis"]')?.textContent).toContain('non-consensus')
    expect(root.querySelector('[data-testid="withdraw-step-two"]')?.textContent).toContain('signed result is not ready')
    expect(root.textContent).not.toContain('Individual signer completion is not available')
  })
  it('shows auto-retrying label when operator threshold signing is temporarily delayed', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', calldata: undefined })
    mocks.detail.mockResolvedValue({
      withdraw_id: 'withdraw-alice-1', chain: 'BTC', status: 'SIGNING', amount: '100000', receiver: 'tb1pdest', height: 100,
      derived_status: 'SIGN_FAILED',
      signing_progress: {
        scope: 'single', chain_status: 'SIGNING', authority_basis: 'runtime_observed',
        operator: { state: 'BLOCKED', timestamp: 2000 },
        guardian: { state: 'WAITING_OPERATOR', timestamp: 2000 },
      },
    })
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="operator-signing-card"]')?.textContent).toContain('Temporarily delayed (auto-retrying)')
    expect(root.querySelector('[data-testid="guardian-signing-card"]')?.textContent).toContain('Waiting for operator threshold')
  })
  it('degrades gracefully when /detail fails during signing without marking the withdrawal failed', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', calldata: undefined })
    mocks.detail.mockRejectedValue(Object.assign(new Error('context deadline exceeded'), { status: 502 }))
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="frost-signing-progress"]')).not.toBeNull()
    expect(root.querySelector('[data-testid="operator-signing-card"]')?.textContent).toContain('Progress unavailable')
    expect(root.querySelector('[data-testid="guardian-signing-card"]')?.textContent).toContain('Progress unavailable')
    expect(root.querySelector('[data-testid="dual-signing-basis"]')?.textContent).toContain('temporarily unavailable')
    expect(root.querySelector('.claim-error')).toBeNull()
  })
  it('shows independent parts guidance for non-terminal BTC v3 parent without fetching detail', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', chain: 'BTC', asset: 'br_btc', btc_protocol_version: 3, unallocated_amount: '5000', claimed_amount: '5000', signed_amount: '0', refunded_amount: '0', max_total_fee: '1000', committed_fee: '200', max_parts: 4, next_part_seq: '2', raw_tx_hex: undefined, artifact_id: undefined })
    mocks.parts.mockResolvedValue({ parent_id: 'withdraw-alice-1', items: [], limit: 50, has_more: false })
    const root = mount(); await flush()
    expect(root.querySelector('[data-testid="frost-signing-progress"]')?.textContent).toContain('independent parts per registered UTXO')
    expect(root.querySelector('[data-testid="operator-signing-card"]')).toBeNull()
    expect(mocks.detail).not.toHaveBeenCalled()
  })
  it('skips standalone /detail requests when parent manages detail state', async () => {
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'SIGNING', calldata: undefined })
    const managedDetail = {
      withdraw_id: 'withdraw-alice-1', chain: 'BTC', status: 'SIGNING', amount: '100000', receiver: 'tb1pdest', height: 100,
      derived_status: 'WAIT_GUARDIAN',
      signing_progress: {
        scope: 'single' as const, chain_status: 'SIGNING', authority_basis: 'runtime_observed' as const,
        operator: { state: 'OBSERVED_DONE' as const },
        guardian: { state: 'BLOCKED' as const },
      },
    }
    const root = document.createElement('div')
    app = createApp({ render: () => h(WithdrawClaimPanel, { node: 'node-1', withdrawId: 'withdraw-alice-1', detailManaged: true, detail: managedDetail }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(root)
    await flush()
    expect(mocks.detail).not.toHaveBeenCalled()
    expect(root.querySelector('[data-testid="operator-signing-card"]')?.textContent).toContain('Completed (pending on-chain)')
    expect(root.querySelector('[data-testid="guardian-signing-card"]')?.textContent).toContain('Waiting for guardian readiness')
  })
  it('explains the 100-block batch aggregation window and live progress while QUEUED', async () => {
    mocks.receipt.mockResolvedValue({ tx_id: 'request-alice', status: 'SUCCESS', block_height: 2724 })
    mocks.fetch.mockResolvedValue({ ...signedResult(), status: 'QUEUED', calldata: undefined })
    const currentHeight = ref(2759)
    const root = document.createElement('div')
    app = createApp({ render: () => h(WithdrawClaimPanel, { node: 'node-1', requestTxId: 'request-alice', currentHeight: currentHeight.value }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(root)
    await flush()
    const box = root.querySelector('[data-testid="frost-signing-progress"]')!
    expect(box.textContent).toContain('Waiting for batch aggregation (signing not started)')
    expect(box.textContent).toContain('up to 64 requests or triggers dual signing after 100 DEX blocks')
    expect(root.querySelector('[data-testid="withdraw-batch-progress"]')?.textContent).toContain('35 / 100 blocks (target #2824, at most 65 left')
    currentHeight.value = 2824; await flush()
    expect(root.querySelector('[data-testid="withdraw-batch-progress"]')?.textContent).toContain('Batch target #2824 reached')
  })
  it('uses the 256-request batch size hint for queued legacy BTC withdrawals', async () => {
    mocks.fetch.mockResolvedValue({ version: 1, status: 'QUEUED', withdraw_id: 'withdraw-btc-1', request_tx_id: 'request-btc', chain: 'BTC', asset: 'br_btc', amount: '10000', receiver: 'bc1qrecipient' })
    const root = mount('withdraw-btc-1'); await flush()
    expect(root.querySelector('[data-testid="frost-signing-progress"]')?.textContent).toContain('up to 256 requests')
  })
  it('renders V4 (e, s) dual signatures and V4 handover claiming actions', async () => {
    mocks.fetch.mockResolvedValue(signedV4Result())
    const root = mount('withdraw-v4-1'); await flush()
    const sigs = root.querySelector('[data-testid="withdraw-dual-signatures"]')!
    expect(sigs.textContent).toContain('e: 11')
    expect(sigs.textContent).toContain('s: 22')
    expect(sigs.textContent).toContain('e: 33')
    expect(sigs.textContent).toContain('s: 44')
    expect(sigs.textContent).not.toContain('rx:')
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(root.querySelector('[data-testid="handover-v2-actions"]')).not.toBeNull()
  })
  it('renders V4 receiveSweepFromLegacyVault calldata for a legacy V3 vault sweep batch', async () => {
    const targetV4 = `0x${'44'.repeat(20)}`
    const sweep = signedResult({ receiver: targetV4, is_vault_sweep: true, sweep_target_vault_id: 1, sweep_target_vault_address: targetV4 })
    sweep.receive_sweep_calldata = RECEIVE_SWEEP_INTERFACE.encodeFunctionData('receiveSweepFromLegacyVault', [sweep.calldata!, sweep.reward_tokens!])
    mocks.fetch.mockResolvedValue(sweep)
    const root = mount(); await flush()
    const box = root.querySelector('[data-testid="withdraw-sweep-calldata"]')!
    expect(box.textContent).toContain('Vault #1')
    expect(box.textContent).toContain(targetV4)
    expect(box.querySelector('textarea')?.value).toBe(sweep.receive_sweep_calldata)
  })

  it('tracks own withdrawals in bridge capsule and never stores foreign withdrawals (and purges polluted cache)', async () => {
    const owner = mocks.wallet.address
    const other = '0x6130fba777fd8cd79fdf78039e27721a258f5ad0'
    const raw = `02000000000101${'11'.repeat(32)}0000000000ffffffff01010000000000000001510101aa00000000`
    const txid = bitcoinTransactionID(raw)
    setBridgeCapsuleContext({ address: owner, node: 'node-1', activeTab: 'overview', origin: 'http://test' })

                                                                                     
    upsertBridgeTask({ id: 'wd-req-foreign', kind: 'withdraw', chain: 'BTC', withdrawId: 'withdraw-foreign', requestTxId: 'req-foreign', phase: 'signed_btc' })
    expect(bridgeTaskState.tasks).toHaveLength(1)
    mocks.fetch.mockResolvedValue({
      ...signedResult(), status: 'SIGNED', withdraw_id: 'withdraw-foreign', request_tx_id: 'req-foreign', requester: other,
      chain: 'BTC', asset: 'btc', amount: '10000', requested_amount: '10000', network_fee: '2687', received_amount: '7313',
      receiver: 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc', btc_network: 'mainnet', raw_tx_hex: raw, txid, dependencies: [],
    })
    mount('withdraw-foreign'); await flush()
    expect(bridgeTaskState.tasks).toHaveLength(0)

                                                                                                                
    app?.unmount()
    mocks.fetch.mockResolvedValue({
      ...signedResult(), status: 'SIGNED', withdraw_id: 'withdraw-own', request_tx_id: 'req-own', requester: owner.toUpperCase(),
      chain: 'BTC', asset: 'btc', amount: '10000', requested_amount: '10000', network_fee: '2687', received_amount: '7313',
      receiver: 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc', btc_network: 'mainnet', raw_tx_hex: raw, txid, dependencies: [],
    })
    mount('withdraw-own'); await flush()
    expect(bridgeTaskState.tasks).toHaveLength(1)
    expect(bridgeTaskState.tasks[0]!.phase).toBe('signed_btc')
    expect(isBridgeTaskActive(bridgeTaskState.tasks[0]!)).toBe(true)
    expect(isBridgeTaskNeedsPoll(bridgeTaskState.tasks[0]!)).toBe(false)
  })

  it('guards external execution, failed receipts, missing requester, and BTC v3 child views against capsule pollution', async () => {
    const owner = mocks.wallet.address
    const other = '0x6130fba777fd8cd79fdf78039e27721a258f5ad0'
    setBridgeCapsuleContext({ address: owner, node: 'node-1', activeTab: 'overview', origin: 'http://test' })

                                                           
    mocks.fetch.mockResolvedValue(signedResult({ requester: other }))
    mocks.execution.mockResolvedValue({ state: 'executed' })
    let root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(bridgeTaskState.tasks).toHaveLength(0)

                                                                           
    app?.unmount()
    upsertBridgeTask({ id: 'wd-request-alice', kind: 'withdraw', chain: 'ETH', withdrawId: 'withdraw-alice-1', requestTxId: 'request-alice', phase: 'ready_to_claim' })
    mocks.fetch.mockResolvedValue(signedResult({ requester: owner }))
    root = mount(); await flush()
    await click(button(root, 'Connect Browser EVM wallet'))
    expect(bridgeTaskState.tasks[0]!.phase).toBe('completed')

                                                                                             
    app?.unmount(); resetBridgeTasksForTest()
    setBridgeCapsuleContext({ address: owner, node: 'node-1', activeTab: 'overview', origin: 'http://test' })
    mocks.receipt.mockResolvedValue({ tx_id: 'request-foreign-fail', status: 'FAILED', error: 'insufficient balance' })
    mountRequest('request-foreign-fail'); await flush()
    expect(bridgeTaskState.tasks).toHaveLength(0)

    app?.unmount()
    upsertBridgeTask({ id: 'wd-request-own-fail', kind: 'withdraw', chain: 'ETH', requestTxId: 'request-own-fail', phase: 'submitted' })
    mocks.receipt.mockResolvedValue({ tx_id: 'request-own-fail', status: 'FAILED', error: 'reverted' })
    mountRequest('request-own-fail'); await flush()
    expect(bridgeTaskState.tasks[0]!.phase).toBe('failed')

                                                                                        
    app?.unmount(); resetBridgeTasksForTest()
    setBridgeCapsuleContext({ address: owner, node: 'node-1', activeTab: 'overview', origin: 'http://test' })
    mocks.fetch.mockResolvedValue({ version: 1, status: 'SIGNING', withdraw_id: 'legacy-no-req', request_tx_id: 'req-legacy', chain: 'BTC', asset: 'btc', amount: '10000', receiver: 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc' })
    mount('legacy-no-req'); await flush()
    expect(bridgeTaskState.tasks).toHaveLength(0)

    app?.unmount()
    upsertBridgeTask({ id: 'wd-req-legacy', kind: 'withdraw', chain: 'BTC', withdrawId: 'legacy-no-req', requestTxId: 'req-legacy', phase: 'queued' })
    mount('legacy-no-req'); await flush()
    expect(bridgeTaskState.tasks[0]!.phase).toBe('processing')

                                                                           
    app?.unmount(); resetBridgeTasksForTest()
    setBridgeCapsuleContext({ address: owner, node: 'node-1', activeTab: 'overview', origin: 'http://test' })
    upsertBridgeTask({ id: 'wd-req-parent', kind: 'withdraw', chain: 'BTC', withdrawId: 'withdraw-parent', requestTxId: 'req-parent', phase: 'processing' })
    mocks.part.mockResolvedValue({
      version: 1, btc_protocol_version: 3, status: 'CLAIMED', withdraw_id: 'withdraw-parent', request_tx_id: 'req-parent',
      job_id: 'part-job-1', requester: owner, chain: 'BTC', asset: 'btc', amount: '5000',
      receiver: 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc', btc_network: 'mainnet',
    })
    const partRoot = document.createElement('div')
    app = createApp({ render: () => h(WithdrawClaimPanel, { node: 'node-1', jobId: 'part-job-1' }) })
    app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
    app.mount(partRoot)
    await flush()
    expect(bridgeTaskState.tasks).toHaveLength(1)
    expect(bridgeTaskState.tasks[0]!.phase).toBe('processing')
  })

  it('links BTC receiver address to mempool.space when network is valid and falls back to plain text otherwise', async () => {
    const mainAddr = 'bc1qrfkvflhv24x9gmuznrk34zqs086ryyjd3suadc'
    const testAddr = 'tb1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq0l98cr'
    mocks.fetch.mockResolvedValue({
      version: 1, status: 'QUEUED', withdraw_id: 'btc-main', request_tx_id: 'req-main', chain: 'BTC', asset: 'btc',
      amount: '10000', receiver: mainAddr, btc_network: 'mainnet',
    })
    let root = mount('btc-main'); await flush()
    const mainLink = root.querySelector<HTMLAnchorElement>(`a[href="https://mempool.space/address/${mainAddr}"]`)
    expect(mainLink).not.toBeNull()
    expect(mainLink?.getAttribute('target')).toBe('_blank')
    expect(mainLink?.getAttribute('rel')).toBe('noopener noreferrer')
    expect(mainLink?.textContent).toBe(mainAddr)

    app?.unmount()
    mocks.fetch.mockResolvedValue({
      version: 1, status: 'QUEUED', withdraw_id: 'btc-test', request_tx_id: 'req-test', chain: 'BTC', asset: 'btc',
      amount: '10000', receiver: testAddr, btc_network: 'testnet',
    })
    root = mount('btc-test'); await flush()
    expect(root.querySelector(`a[href="https://mempool.space/testnet/address/${testAddr}"]`)).not.toBeNull()

                                                                                        
    for (const [id, payload] of [
      ['btc-nonet', { version: 1, status: 'QUEUED', withdraw_id: 'btc-nonet', chain: 'BTC', asset: 'btc', amount: '10000', receiver: mainAddr }],
      ['btc-regtest', { version: 1, status: 'QUEUED', withdraw_id: 'btc-regtest', chain: 'BTC', asset: 'btc', amount: '10000', receiver: 'bcrt1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqdku202', btc_network: 'regtest' }],
      ['withdraw-alice-1', signedResult()],
    ] as const) {
      app?.unmount()
      mocks.fetch.mockResolvedValue(payload)
      root = mount(id); await flush()
      expect(root.querySelector('a[href*="mempool.space/address/"]')).toBeNull()
    }
  })
})
