import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { IDBFactory } from 'fake-indexeddb'
import { Interface, hexlify, sha256, toUtf8Bytes } from 'ethers'
import { readExternalV2State, readExternalV2StepAttempt, submitExternalV2Step, readExternalV2Attempt, submitExternalWithdrawal, type ExternalWalletConnection } from './externalWallet'
import { handoverCertificateDigest, WITHDRAWAL_EVENTS_V4 } from './externalWithdrawalExecution'
import { certificateTuple, prepareClaimStep, type HandoverPage } from './handoverClaim'
import { validateWithdrawResult, WITHDRAW_V4_INTERFACE, WITHDRAW_WITH_HANDOVERS_INTERFACE, WITHDRAW_WITH_HANDOVERS_V4_INTERFACE } from './withdrawClaim'
import { signedResult, signedV4Result } from './withdrawClaimFixtures.test-helper'
const status = new Interface(['function consumed(bytes32) view returns(bool)', 'function authorityNonce() view returns(uint256)', 'function P() view returns(uint256,uint256)', 'function AUTHORITY_PROTOCOL() view returns(uint256)', 'function MAX_HANDOVERS_PER_CALL() view returns(uint256)', 'function nextBatchSeq() view returns(uint256)'])
beforeEach(() => vi.stubGlobal('indexedDB', new IDBFactory()))
afterEach(() => vi.unstubAllGlobals())
const payer = `0x${'44'.repeat(20)}`, hash = `0x${'aa'.repeat(32)}`
function setup(options: { epoch?: number; seq?: number; protocol?: number; limit?: number; wrongChain?: boolean } = {}) {
  const request = vi.fn(async ({ method, params }: any) => {
    if (method === 'eth_chainId') return options.wrongChain ? '0x1' : '0x7a69'
    if (method === 'wallet_switchEthereumChain') throw new Error('Wallet refused expected chain')
    if (method === 'eth_requestAccounts' || method === 'eth_accounts') return [payer]
    if (method === 'eth_call') {
      const name = status.parseTransaction({ data: params[0].data })!.name
      const values: Record<string, number[]> = { authorityNonce: [options.epoch ?? 1], P: [1,2], AUTHORITY_PROTOCOL: [options.protocol ?? 3], MAX_HANDOVERS_PER_CALL: [options.limit ?? 8], nextBatchSeq: [options.seq ?? 7] }
      return status.encodeFunctionResult(name, name === 'consumed' ? [false] : values[name]!)
    }
    if (method === 'eth_sendTransaction') return hash
    if (method === 'eth_getTransactionReceipt') return { transactionHash: params[0], status: '0x0' }
    throw new Error(method)
  })
  const connection: ExternalWalletConnection = { kind: 'evm', provider: { request }, legacy: false, account: payer }
  return { connection, request }
}
const result = () => signedResult({ authority_protocol: 3, dex_chain_id: '51025', epoch: '2' })
async function action() {
  const page: HandoverPage = { authority_protocol: 3, dex_chain_id: '51025', chain_id: '31337', contract: `0x${'11'.repeat(20)}`, chain: 'ETH', vault_id: 1, from_epoch: '1', target_epoch: '2', next_epoch: '2', has_more: false, certificates: [{ from_epoch: '1', to_epoch: '2', new_px: '1', new_py: '2', frozen_next_batch_seq: '7', rx:'3', ry:'4', s:'5',guardian_rx:'6',guardian_ry:'7',guardian_s:'8' }] }
  return prepareClaimStep(result(), { epoch: '1', nextBatchSeq: '7' }, { page: async () => page, batch: vi.fn() })
}
const sent = (request: ReturnType<typeof vi.fn>) => request.mock.calls.filter(([call]: any) => call.method === 'eth_sendTransaction')
describe('V2 wallet submission checks', () => {
  it('probes protocol and fixed per-call limit on the explicitly selected contract', async () => {
    const { connection, request } = setup()
    expect(await readExternalV2State(connection, validateWithdrawResult(result()))).toMatchObject({ epoch: '1', nextBatchSeq: '7' })
    for (const [call] of request.mock.calls as any) if (call.method === 'eth_call') expect(call.params[0].to).toBe(result().vault_address)
  })
  it.each([{protocol:1}, {protocol:4}, {limit:9}, {wrongChain:true}])('refuses capabilities or wrong network %o without sending', async options => {
    const { connection, request } = setup(options)
    await expect(submitExternalV2Step(connection, await action())).rejects.toThrow()
    expect(sent(request)).toHaveLength(0)
  })
  it.each([{epoch:2}, {seq:8}])('rejects stale prepared state and permits explicit fresh preparation %o', async options => {
    const { connection, request } = setup(options)
    await expect(submitExternalV2Step(connection, await action())).rejects.toThrow('state changed')
    expect(sent(request)).toHaveLength(0)
  })
  it('sends exactly one immutable batch plus public certificates', async () => {
    const { connection, request } = setup(), step = await action()
    await expect(submitExternalV2Step(connection, step)).resolves.toBe(hash)
    expect(sent(request)).toHaveLength(1)
    expect(sent(request)[0]![0].params[0]).toMatchObject({ data: step.calldata, value:'0x0', to: result().vault_address })
  })
  it('rejects changed withdrawal recipients/signature before requesting a transaction', async () => {
    const { connection, request } = setup(), step = await action()
    const args = WITHDRAW_WITH_HANDOVERS_INTERFACE.decodeFunctionData('withdrawBatchWithHandovers', step.calldata)
    step.calldata = WITHDRAW_WITH_HANDOVERS_INTERFACE.encodeFunctionData('withdrawBatchWithHandovers', [args[0], [99,2,3], args[2], args[3]])
    await expect(submitExternalV2Step(connection, step)).rejects.toThrow('intent changed')
    expect(sent(request)).toHaveLength(0)
  })
  it('reports a reverted attempt for retry, never treats a receipt as applied state', async () => {
    const { connection } = setup()
    await expect(readExternalV2Attempt(connection, validateWithdrawResult(result()), hash)).resolves.toBe('failed')
  })
})

describe('V4 wallet submission checks (EVM and TRON)', () => {
  const statusV4 = new Interface([
    'function consumed(bytes32) view returns(bool)',
    'function authorityNonce() view returns(uint256)',
    'function P() view returns(uint256)',
    'function AUTHORITY_PROTOCOL() view returns(uint256)',
    'function MAX_HANDOVERS_PER_CALL() view returns(uint256)',
    'function nextBatchSeq() view returns(uint256)',
    'function appliedCertificateDigest(uint256) view returns(bytes32)',
  ])
  const v4Result = (epoch = '2', chain = 'ETH', chainID = '31337') => signedV4Result({ dex_chain_id: '51025', epoch, chain, chain_id: chainID })
  const v4Page = (from: string, to: string, chain = 'ETH', chainID = '31337'): HandoverPage => {
    const certificates = []
    let cursor = BigInt(from)
    while (cursor < BigInt(to) && certificates.length < 8) {
      certificates.push({
        from_epoch: String(cursor), to_epoch: String(cursor + 1n), new_px: '123456',
        frozen_next_batch_seq: '7', e: '11', s: '22', guardian_e: '33', guardian_s: '44',
      })
      cursor++
    }
    return {
      authority_protocol: 4, dex_chain_id: '51025', chain_id: chainID, contract: `0x${'44'.repeat(20)}`,
      chain, vault_id: 1, from_epoch: from, target_epoch: to, next_epoch: String(cursor),
      has_more: cursor < BigInt(to), certificates,
      calldata: WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.encodeFunctionData('catchUpAuthority', [certificates.map(c => certificateTuple(c, 4))]),
    }
  }

  function setupV4(options: { epoch?: number; seq?: number; protocol?: number; limit?: number; digests?: Map<string, string>; receipt?: any } = {}) {
    let epoch = options.epoch ?? 1
    let receipt: any = options.receipt ?? null
    const digests = options.digests ?? new Map<string, string>()
    const request = vi.fn(async ({ method, params }: any) => {
      if (method === 'eth_chainId') return '0x7a69'
      if (method === 'eth_requestAccounts' || method === 'eth_accounts') return [payer]
      if (method === 'eth_call') {
        const parsed = statusV4.parseTransaction({ data: params[0].data })!
        if (parsed.name === 'appliedCertificateDigest') {
          return statusV4.encodeFunctionResult(parsed.name, [digests.get(parsed.args[0].toString()) || `0x${'00'.repeat(32)}`])
        }
        const values: Record<string, unknown[]> = {
          consumed: [false], authorityNonce: [epoch], P: [123456],
          AUTHORITY_PROTOCOL: [options.protocol ?? 4], MAX_HANDOVERS_PER_CALL: [options.limit ?? 8], nextBatchSeq: [options.seq ?? 7],
        }
        return statusV4.encodeFunctionResult(parsed.name, values[parsed.name]!)
      }
      if (method === 'eth_sendTransaction') return hash
      if (method === 'eth_getTransactionReceipt') return receipt
      throw new Error(method)
    })
    const connection: ExternalWalletConnection = { kind: 'evm', provider: { request }, legacy: false, account: payer }
    return { connection, request, digests, setEpoch(v: number) { epoch = v }, setReceipt(v: unknown) { receipt = v } }
  }

  it('probes V4 1-word P() and AUTHORITY_PROTOCOL==4 and refuses V3 contracts', async () => {
    const ok = setupV4()
    expect(await readExternalV2State(ok.connection, validateWithdrawResult(v4Result()))).toMatchObject({ epoch: '1', publicKeyX: '123456', publicKeyY: '', nextBatchSeq: '7' })

    const mismatch = setupV4({ protocol: 3 })
    await expect(readExternalV2State(mismatch.connection, validateWithdrawResult(v4Result()))).rejects.toThrow('mismatch')
  })

  it('submits V4 catchUpAuthority and verifies 2-param PubChanged + V4 handoverCertificateDigest', async () => {
    const env = setupV4()
    const target = validateWithdrawResult(v4Result('10'))
    const catchup = await prepareClaimStep(target.result, { epoch: '1', nextBatchSeq: '7' }, { batch: vi.fn(), page: async (f, t) => v4Page(f, t) })
    expect(catchup.kind).toBe('catchup')
    await expect(submitExternalV2Step(env.connection, catchup)).resolves.toBe(hash)

    env.setEpoch(9)
    const certs = WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.decodeFunctionData('catchUpAuthority', catchup.calldata)[0]
    for (const c of certs) env.digests.set(c.toEpoch.toString(), handoverCertificateDigest(target, c))
    env.setReceipt({
      transactionHash: hash, status: '0x1',
      logs: [{ address: target.vaultAddress, ...WITHDRAWAL_EVENTS_V4.encodeEventLog(WITHDRAWAL_EVENTS_V4.getEvent('PubChanged')!, [999n, 123456n]) }],
    })
    await expect(readExternalV2StepAttempt(env.connection, catchup)).resolves.toBe('confirmed')
  })

  it('submits V4 withdrawBatch and withdrawBatchWithHandovers on TRON with exact V4 sighashes', async () => {
    const varint = (v: number) => { let n = BigInt(v), out = ''; while (n >= 0x80n) { out += Number((n & 0x7fn) | 0x80n).toString(16).padStart(2, '0'); n >>= 7n } return out + Number(n).toString(16).padStart(2, '0') }
    const pbBytes = (f: number, hex: string) => varint((f << 3) | 2) + varint(hex.length / 2) + hex
    const pbInt = (f: number, v: number) => varint(f << 3) + varint(v)
    const makeTronTx = (vault: string, calldata: string) => {
      const trigger = pbBytes(1, `41${payer.slice(2)}`) + pbBytes(2, `41${vault.slice(2)}`) + pbBytes(4, calldata.slice(2))
      const param = pbBytes(1, hexlify(toUtf8Bytes('type.googleapis.com/protocol.TriggerSmartContract')).slice(2)) + pbBytes(2, trigger)
      const raw = pbBytes(11, pbInt(1, 31) + pbBytes(2, param)) + pbInt(18, 100_000_000)
      return { raw_data_hex: raw, txID: sha256(`0x${raw}`).slice(2) }
    }

    const r = v4Result('2', 'TRX', '728126428')
    const call = validateWithdrawResult(r)
    const step = await prepareClaimStep(r, { epoch: '1', nextBatchSeq: '7' }, { batch: vi.fn(), page: async (f, t) => v4Page(f, t, 'TRX', '728126428') })
    const txStep = makeTronTx(call.vaultAddress, step.calldata)
    const txDirect = makeTronTx(call.vaultAddress, call.calldata)
    let currentTx = txStep
    const fullNode = {
      request: vi.fn(async (path: string, body: any) => {
        if (path === 'wallet/getblockbynum') return { blockID: `${'00'.repeat(28)}2b6653dc` }
        if (path === 'wallet/triggerconstantcontract') {
          const parsed = statusV4.parseTransaction({ data: `0x${body.data}` })!
          const vals: Record<string, unknown[]> = {
            consumed: [false], authorityNonce: [1], P: [123456],
            AUTHORITY_PROTOCOL: [4], MAX_HANDOVERS_PER_CALL: [8], nextBatchSeq: [7],
          }
          return { result: { result: true }, constant_result: [statusV4.encodeFunctionResult(parsed.name, vals[parsed.name]!).slice(2)] }
        }
        throw new Error(path)
      }),
    }
    const triggerSmartContract = vi.fn(async () => ({ result: { result: true }, transaction: currentTx }))
    const tronWeb = {
      fullNode,
      defaultAddress: { base58: `41${payer.slice(2)}` },
      transactionBuilder: { triggerSmartContract },
      trx: {
        sign: vi.fn(async (tx: any) => ({ ...tx, signature: ['sig'] })),
        sendRawTransaction: vi.fn(async (tx: any) => ({ result: true, txid: tx.txID })),
      },
    }
    const provider = { request: vi.fn(async ({ method }: any) => method === 'eth_requestAccounts' ? [tronWeb.defaultAddress.base58] : null), tronWeb }
    vi.stubGlobal('window', { tron: provider, addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn() })
    const connection: ExternalWalletConnection = { kind: 'tron', provider, account: tronWeb.defaultAddress.base58, legacy: false, walletID: 'tronlink', walletName: 'TronLink' }

    await expect(submitExternalV2Step(connection, step)).resolves.toBe(txStep.txID)
    expect(triggerSmartContract).toHaveBeenLastCalledWith(
      `41${call.vaultAddress.slice(2)}`,
      WITHDRAW_WITH_HANDOVERS_V4_INTERFACE.getFunction('withdrawBatchWithHandovers')!.format('sighash'),
      { callValue: 0, feeLimit: 100_000_000, rawParameter: step.calldata.slice(10) },
      [],
      tronWeb.defaultAddress.base58,
    )

    vi.stubGlobal('indexedDB', new IDBFactory())
    currentTx = txDirect
    await expect(submitExternalWithdrawal(connection, call)).resolves.toBe(txDirect.txID)
    expect(triggerSmartContract).toHaveBeenLastCalledWith(
      `41${call.vaultAddress.slice(2)}`,
      WITHDRAW_V4_INTERFACE.getFunction('withdrawBatch')!.format('sighash'),
      { callValue: 0, feeLimit: 100_000_000, rawParameter: call.calldata.slice(10) },
      [],
      tronWeb.defaultAddress.base58,
    )
  })
})
