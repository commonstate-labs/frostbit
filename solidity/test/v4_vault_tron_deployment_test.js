const { expect } = require('chai');
const fs = require('fs');
const os = require('os');
const path = require('path');
const hre = require('hardhat');
const { ethers } = require('ethers');
const { TronWeb } = require('tronweb');
const tools = require('../scripts/vault_deployment');
const { guardianEnvironment } = require('./helpers/guardian-deployment');
const tronDeploy = require('../scripts/deploy_schnorr_vault_tron');

const {
  parseOptions, run, deployTronVault, previewTronEnergyPlan,
  constructorBytecodeV4, expectedDeploymentBytecode,
  validateUnsignedCreateSmartContract, validateRecoveredDeploymentTransaction,
  normalizeRecoveryTxHash,
  ZERO_TRON_ADDRESS, TRON_MAINNET_CHAIN_ID, TRON_MAINNET_USDT,
  MAX_VAULT_FEE_LIMIT_SUN, TX_EXPIRATION_MS,
} = tronDeploy;

                                                                                            
function deriveTestSecpKey(secret) {
  const privHex = '0x' + secret.toString(16).padStart(64, '0');
  const compressed = ethers.SigningKey.computePublicKey(privHex, true);
  const xHex = compressed.slice(4);
  return {
    compressed,
    xOnlyHex: '0x' + xHex,
    xOnlyNoPrefix: xHex,
    px: BigInt('0x' + xHex),
    isEvenY: compressed.startsWith('0x02'),
  };
}
function findKeyWithParity(start, wantEven) {
  for (let s = start; s < start + 64n; s++) {
    const k = deriveTestSecpKey(s);
    if (k.isEvenY === wantEven && k.px !== tools.SECP256K1_GX) return k;
  }
  throw new Error('未能找到测试 secp256k1 密钥');
}

const OP_EVEN = findKeyWithParity(0x6001n, true);
const OP_ODD = findKeyWithParity(0x7001n, false);
const GUARDIAN_V4 = findKeyWithParity(0x8001n, true);
const GUARDIAN_V4_ALT = findKeyWithParity(0x9001n, false);

const SYNTHETIC_LEGACY_TRON = TronWeb.address.fromHex('41' + '22'.repeat(20));
const SYNTHETIC_TOKEN_TRON = TronWeb.address.fromHex('41' + '33'.repeat(20));
const WITHDRAW_DOMAIN_V4 = ethers.keccak256(ethers.toUtf8Bytes(tools.WITHDRAW_PROTOCOL_V4));
const HANDOVER_DOMAIN_V4 = ethers.keccak256(ethers.toUtf8Bytes(tools.HANDOVER_PROTOCOL_V4));

describe('V4 TRON Vault deployment, energy safety and recovery (offline)', function () {
  this.timeout(30000);
  let v4Artifact, v3Artifact;
  const directories = [];

  before(async function () {
    v4Artifact = await tools.loadVaultArtifact(hre, 'SchnorrExampleTronV4');
    v3Artifact = await tools.loadVaultArtifact(hre, 'SchnorrExampleTronV3');
  });

  afterEach(function () {
    for (const dir of directories.splice(0)) {
      const target = path.resolve(dir);
      if (path.dirname(target) !== path.resolve(fs.realpathSync(os.tmpdir())) || !path.basename(target).startsWith('dex-v4-tron-')) {
        throw new Error('unexpected test cleanup target');
      }
      fs.rmSync(target, { recursive: true, force: true });
    }
  });

  function makeDir() {
    const dir = fs.mkdtempSync(path.join(fs.realpathSync(os.tmpdir()), 'dex-v4-tron-'));
    directories.push(dir);
    return dir;
  }

  function denyKey(options) {
    Object.defineProperty(options, 'privateKey', { configurable: true, get() { throw new Error('recovery read privateKey'); } });
  }

  function fixture(overrides = {}) {
    const directory = makeDir();
    const legacyVault = overrides.legacyVault ?? ZERO_TRON_ADDRESS;
    const nonstandardToken = overrides.nonstandardToken ?? ZERO_TRON_ADDRESS;
    const options = {
      authorityProtocol: 4,
      network: 'tron',
      chainId: 99n,
      dexChainId: 51025n,
      epoch: 7n,
      vaultId: 0n,
      px: OP_ODD.px,
      guardianPx: GUARDIAN_V4.px,
      legacyVault,
      nonstandardToken,
      jsonRPCURL: 'http://json.invalid/jsonrpc',
      fullHost: 'http://native.invalid',
      privateKey: '1'.padStart(64, '0'),
      feeLimit: 2_000_000_000,
      originEnergyLimit: 10_000_000,
      timeoutMs: 30000,
      output: path.join(directory, 'vault-v4.json'),
      ...overrides.options,
    };
    const state = {
      nowMs: Date.now(),
      builds: 0,
      signs: 0,
      broadcasts: 0,
      constructions: [],
      pending: [],
      onchain: null,
      funded: true,
      receiptResult: 'SUCCESS',
      px: options.px,
      guardianPx: options.guardianPx,
      epoch: options.epoch,
      domain: options.dexChainId,
      legacy: options.legacyVault,
      token: options.nonstandardToken,
      authorityProtocol: 4,
      maxHandovers: 8,
      withdrawDomain: WITHDRAW_DOMAIN_V4,
      handoverDomain: HANDOVER_DOMAIN_V4,
      legacyRuntimeCode: '6080604052',                               
      legacyGetInfoCalls: 0,
      runtime: tools.expectedVaultRuntime(v4Artifact, options.dexChainId, options.nonstandardToken, {
        guardianPx: options.guardianPx, legacyVault: options.legacyVault,
      }),
      mutateUnsigned: null,
      broadcastError: null,
      estimateEnergy: 4_200_000,
      estimateRequests: [],
      delegatedEnergy: 10_000_000,
      balanceSun: 500_000_000,
      energyFee: 420,
      transactionFee: 1000,
      rentalSigns: 0,
      rentalBroadcasts: 0,
      payments: new Map(),
      delegationDelayMs: 0,
      ...overrides.state,
    };
    const tw = new TronWeb({ fullHost: options.fullHost, privateKey: options.privateKey });
    const build = tw.transactionBuilder.createSmartContract.bind(tw.transactionBuilder);
    const sign = tw.trx.sign.bind(tw.trx);
    tw.transactionBuilder.createSmartContract = async (...args) => {
      state.builds++;
      const unsigned = await build(...args);
      if (state.mutateUnsigned) state.mutateUnsigned(unsigned);
      return unsigned;
    };
    tw.trx.sign = async (...args) => {
      if (args[0]?.raw_data?.contract?.[0]?.type === 'TransferContract') state.rentalSigns++;
      else state.signs++;
      return sign(...args);
    };
    tw.trx.sendRawTransaction = async signed => {
      if (signed.raw_data.contract[0].type === 'TransferContract') {
        expect(fs.existsSync(path.join(options.output + '.energy', 'plan.json'))).to.equal(true);
        state.rentalBroadcasts++;
        const onchain = JSON.parse(JSON.stringify(signed));
        delete onchain.visible;
        onchain.ret = [{ contractRet: 'SUCCESS' }];
        state.payments.set(signed.txID, { onchain, deliversAt: state.nowMs + state.delegationDelayMs, delivered: false });
        state.balanceSun -= 6_000_000;
        return { result: true, txid: signed.txID };
      }
      state.pending.push(JSON.parse(fs.readFileSync(options.output, 'utf8')));
      expect(state.pending.at(-1).status).to.equal('pending');
      expect(state.pending.at(-1).authorityProtocol).to.equal(4);
      state.broadcasts++;
      state.onchain = JSON.parse(JSON.stringify(signed));
      delete state.onchain.visible;
      state.onchain.ret = [{ contractRet: 'SUCCESS' }];
      if (state.broadcastError) throw new Error(state.broadcastError);
      return { result: true, txid: signed.txID };
    };
    tw.trx.getContractInfo = async addr => {
      if (options.legacyVault !== ZERO_TRON_ADDRESS && tronDeploy.sameTronAddress(tw, addr, options.legacyVault)) {
        state.legacyGetInfoCalls++;
        return state.legacyRuntimeCode ? { runtimecode: state.legacyRuntimeCode } : {};
      }
      return { runtimecode: state.runtime.slice(2) };
    };
    tw.contract = async () => ({
      P: () => ({ call: async () => state.px }),
      G: () => ({ call: async () => state.guardianPx }),
      authorityNonce: () => ({ call: async () => state.epoch }),
      dexChainId: () => ({ call: async () => state.domain }),
      legacyVault: () => ({ call: async () => tw.address.toHex(state.legacy) }),
      nonstandardToken: () => ({ call: async () => tw.address.toHex(state.token) }),
      AUTHORITY_PROTOCOL: () => ({ call: async () => state.authorityProtocol }),
      MAX_HANDOVERS_PER_CALL: () => ({ call: async () => state.maxHandovers }),
      WITHDRAW_DOMAIN: () => ({ call: async () => state.withdrawDomain }),
      HANDOVER_DOMAIN: () => ({ call: async () => state.handoverDomain }),
    });
    const genesisID = '0'.repeat(56) + options.chainId.toString(16).padStart(8, '0');
    const anchorID = '0000000000000064' + 'ab'.repeat(24);
    const block = number => ({
      blockID: number === 0 ? genesisID : anchorID,
      block_header: { raw_data: number === 0 ? {} : { number, timestamp: state.nowMs - 3000 } },
    });
    const deps = {
      artifact: v4Artifact,
      now: () => state.nowMs,
      createTronWeb: cfg => { state.constructions.push(cfg); return tw; },
      jsonRPC: async (_url, method, params) => {
        if (method === 'eth_chainId') return '0x63';
        if (method === 'eth_blockNumber') return '0x64';
        if (method === 'eth_getBlockByNumber') return { number: params[0], hash: `0x${params[0] === '0x0' ? genesisID : anchorID}` };
        throw new Error(`unexpected JSON RPC ${method}`);
      },
      nativeRPC: async (_host, route, payload) => {
        if (route === 'wallet/getnowblock') return block(100);
        if (route === 'wallet/getnodeinfo') return { block: `Num:100,ID:${anchorID}`, solidityBlock: `Num:100,ID:${anchorID}`, configNodeInfo: { codeVersion: '4.8.2' } };
        if (route === 'wallet/getblockbynum') return block(payload.num);
        if (route === 'wallet/getchainparameters') {
          return { chainParameter: [
            { key: 'getMaintenanceTimeInterval', value: 21_600_000 },
            { key: 'getEnergyFee', value: state.energyFee },
            { key: 'getTransactionFee', value: state.transactionFee },
          ] };
        }
        if (route === 'wallet/estimateenergy') {
          state.estimateRequests.push(payload);
          return { result: { result: true }, energy_required: state.estimateEnergy };
        }
        if (route === 'wallet/getaccount') return { balance: state.funded ? state.balanceSun : 0 };
        if (route === 'wallet/getaccountresource') {
          for (const payment of state.payments.values()) {
            if (!payment.delivered && state.nowMs >= payment.deliversAt) {
              payment.delivered = true;
              state.delegatedEnergy += 130_000;
            }
          }
          return state.funded ? { EnergyLimit: state.delegatedEnergy, freeNetLimit: 10000 } : { freeNetLimit: 100000 };
        }
        if (route === 'wallet/gettransactionbyid') return state.payments.get(payload.value)?.onchain || state.onchain || {};
        if (route === 'wallet/gettransactioninfobyid' && state.payments.has(payload.value)) return { id: payload.value, blockNumber: 99, receipt: { result: 'SUCCESS' } };
        if (route === 'wallet/gettransactioninfobyid') {
          return { id: payload.value, blockNumber: 99, contract_address: state.onchain.contract_address, receipt: { result: state.receiptResult } };
        }
        throw new Error(`unexpected native RPC ${route}`);
      },
      sleep: async ms => { state.nowMs += ms; },
    };
    return { directory, options, state, tw, deps };
  }

  it('constructorBytecodeV4 6 参编码与真实 TronWeb createSmartContract 完全一致，并校验 4 个 immutable patch', async function () {
    expect(Object.values(v4Artifact.immutableNames).sort()).to.deep.equal(['G', 'dexChainId', 'legacyVault', 'nonstandardToken']);
    const baseRuntime = tools.expectedVaultRuntime(v4Artifact, 51025n, ZERO_TRON_ADDRESS, { guardianPx: GUARDIAN_V4.px, legacyVault: ZERO_TRON_ADDRESS });
    const diffG = tools.expectedVaultRuntime(v4Artifact, 51025n, ZERO_TRON_ADDRESS, { guardianPx: GUARDIAN_V4_ALT.px, legacyVault: ZERO_TRON_ADDRESS });
    const diffDomain = tools.expectedVaultRuntime(v4Artifact, 51026n, ZERO_TRON_ADDRESS, { guardianPx: GUARDIAN_V4.px, legacyVault: ZERO_TRON_ADDRESS });
    const diffLegacy = tools.expectedVaultRuntime(v4Artifact, 51025n, ZERO_TRON_ADDRESS, { guardianPx: GUARDIAN_V4.px, legacyVault: SYNTHETIC_LEGACY_TRON });
    const diffToken = tools.expectedVaultRuntime(v4Artifact, 51025n, SYNTHETIC_TOKEN_TRON, { guardianPx: GUARDIAN_V4.px, legacyVault: ZERO_TRON_ADDRESS });
    expect(new Set([baseRuntime, diffG, diffDomain, diffLegacy, diffToken]).size).to.equal(5);

    const tw = new TronWeb({ fullHost: 'http://127.0.0.1:8090', privateKey: '1'.padStart(64, '0') });
    const nowMs = Date.now();
    const blockHeader = { ref_block_bytes: '1234', ref_block_hash: '0123456789abcdef', timestamp: nowMs - 3000, expiration: nowMs - 3000 + TX_EXPIRATION_MS };
    const request = {
      artifact: v4Artifact,
      contractName: 'SchnorrExampleTronV4',
      deployer: tw.defaultAddress.base58,
      px: OP_ODD.px,
      guardianPx: GUARDIAN_V4.px,
      epoch: 7n,
      dexChainId: 51025n,
      legacyVault: SYNTHETIC_LEGACY_TRON,
      nonstandardToken: SYNTHETIC_TOKEN_TRON,
      feeLimit: MAX_VAULT_FEE_LIMIT_SUN,
      originEnergyLimit: 10_000_000,
      blockHeader,
      nowMs,
    };
    const expectedCode = constructorBytecodeV4(tw, v4Artifact, OP_ODD.px, GUARDIAN_V4.px, 7n, 51025n, SYNTHETIC_LEGACY_TRON, SYNTHETIC_TOKEN_TRON);
    expect(expectedDeploymentBytecode(tw, request)).to.equal(expectedCode);
    expect(() => expectedDeploymentBytecode(tw, { ...request, contractName: 'SchnorrExampleV4' })).to.throw('unsupported');
    expect(() => constructorBytecodeV4(tw, v4Artifact, OP_ODD.px, GUARDIAN_V4.px, 0n, 51025n, SYNTHETIC_LEGACY_TRON, SYNTHETIC_TOKEN_TRON)).to.throw('nonzero uint64');

    const unsigned = await tw.transactionBuilder.createSmartContract({
      abi: v4Artifact.abi,
      bytecode: v4Artifact.bytecode,
      name: 'SchnorrExampleTronV4',
      feeLimit: request.feeLimit,
      callValue: 0,
      userFeePercentage: 100,
      originEnergyLimit: request.originEnergyLimit,
      parameters: [OP_ODD.px.toString(), GUARDIAN_V4.px.toString(), '7', '51025', SYNTHETIC_LEGACY_TRON, SYNTHETIC_TOKEN_TRON],
      blockHeader,
    }, request.deployer);
    const validated = validateUnsignedCreateSmartContract(tw, unsigned, request);
    expect(validated.txID).to.equal(unsigned.txID.toLowerCase());
    expect(() => validateUnsignedCreateSmartContract(tw, unsigned, { ...request, legacyVault: ZERO_TRON_ADDRESS })).to.throw('constructor arguments');
    expect(() => validateUnsignedCreateSmartContract(tw, unsigned, { ...request, guardianPx: GUARDIAN_V4_ALT.px })).to.throw('constructor arguments');

                               
    const onchain = JSON.parse(JSON.stringify(unsigned));
    delete onchain.visible;
    onchain.signature = ['1'.repeat(130)];
    onchain.ret = [{ contractRet: 'SUCCESS' }];
    const recovered = validateRecoveredDeploymentTransaction(tw, onchain, normalizeRecoveryTxHash(onchain.txID), request);
    expect(recovered.validated.txID).to.equal(unsigned.txID.toLowerCase());
  });

  it('parseOptions 严格解析 TRON V4 参数、支持 odd-Y 归一化并阻断非法地址与 V3/V4 混用', function () {
    const baseEnv = {
      VAULT_AUTHORITY_PROTOCOL: '4',
      VAULT_CHAIN_ID: '99',
      VAULT_DEX_CHAIN_ID: '51025',
      VAULT_EPOCH: '7',
      VAULT_ID: '0',
      VAULT_GROUP_PUBKEY: OP_ODD.compressed,
      VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex,
      VAULT_LEGACY_VAULT: SYNTHETIC_LEGACY_TRON,
      TRON_JSON_RPC_URL: 'http://json.invalid',
      TRON_FULL_HOST: 'http://native.invalid',
    };
    Object.defineProperty(baseEnv, 'DEPLOYER_PRIVATE_KEY', { get() { throw new Error('parse accessed private key'); } });
    const parsed = parseOptions(baseEnv);
    expect(parsed.authorityProtocol).to.equal(4);
    expect(parsed.px).to.equal(OP_ODD.px);
    expect(parsed.guardianPx).to.equal(GUARDIAN_V4.px);
    expect(parsed.legacyVault).to.equal(SYNTHETIC_LEGACY_TRON);
    expect(parsed.nonstandardToken).to.equal(ZERO_TRON_ADDRESS);
    expect(parsed).not.to.have.property('py');
    expect(parsed).not.to.have.property('rawPy');
    expect(parsed).not.to.have.property('guardianPy');

                               
    const mainnetParsed = parseOptions({ ...baseEnv, VAULT_CHAIN_ID: TRON_MAINNET_CHAIN_ID.toString() });
    expect(mainnetParsed.network).to.equal('tron-mainnet');
    expect(mainnetParsed.nonstandardToken).to.equal(TRON_MAINNET_USDT);

                   
    expect(() => parseOptions({ ...baseEnv, VAULT_PY: '2' })).to.throw('VAULT_PY');
    expect(() => parseOptions({ ...baseEnv, VAULT_EPOCH: '0' })).to.throw('V4 VAULT_EPOCH');
    expect(() => parseOptions({ ...baseEnv, VAULT_LEGACY_VAULT: undefined })).to.throw('VAULT_LEGACY_VAULT');
    expect(() => parseOptions({ ...baseEnv, VAULT_LEGACY_VAULT: ethers.ZeroAddress })).to.throw('Base58');
    expect(() => parseOptions({ ...baseEnv, VAULT_LEGACY_VAULT: '41' + '22'.repeat(20) })).to.throw('Base58');
    expect(() => parseOptions({ ...baseEnv, VAULT_GROUP_PUBKEY: GUARDIAN_V4.xOnlyHex })).to.throw('distinct');
    expect(() => parseOptions({ ...baseEnv, VAULT_GROUP_PUBKEY: undefined, VAULT_PX: undefined })).to.throw('VAULT_GROUP_PUBKEY or VAULT_PX');

                                      
    const dir = makeDir();
    const v3Env = {
      VAULT_CHAIN_ID: '99', VAULT_DEX_CHAIN_ID: '51025', VAULT_EPOCH: '7', VAULT_ID: '0',
      VAULT_PX: '1', VAULT_PY: '2', TRON_JSON_RPC_URL: 'http://json.invalid', TRON_FULL_HOST: 'http://native.invalid',
      ...guardianEnvironment(dir),
    };
    expect(() => parseOptions({ ...v3Env, VAULT_LEGACY_VAULT: ZERO_TRON_ADDRESS })).to.throw('VAULT_LEGACY_VAULT');
    expect(() => parseOptions({ ...v3Env, VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex })).to.throw('VAULT_GUARDIAN_PX');
  });

  it('离线部署 V4 TRON（创世模式 + 升级模式），校验无私钥恢复与冻结产物恢复', async function () {
                                                        
    const genesis = fixture({ legacyVault: ZERO_TRON_ADDRESS });
    delete genesis.deps.artifact;                                         
    const deployed = await run(genesis.options, genesis.deps);
    expect([genesis.state.builds, genesis.state.signs, genesis.state.broadcasts]).to.deep.equal([1, 1, 1]);
    expect(genesis.state.legacyGetInfoCalls).to.equal(0);
    expect(deployed).to.include({
      status: 'verified',
      authorityProtocol: 4,
      contract: 'SchnorrExampleTronV4',
      protocol: 'DEX_VAULT_MIXED_WITHDRAW_BATCH_V4',
      depositProtocol: 'DEX_VAULT_DEPOSIT_V1',
      dexChainId: '51025',
      px: OP_ODD.px.toString(),
      guardianPx: GUARDIAN_V4.px.toString(),
      legacyVault: ZERO_TRON_ADDRESS,
      nonstandardToken: ZERO_TRON_ADDRESS,
    });
    for (const forbidden of ['py', 'rawPy', 'guardianPy']) {
      expect(deployed).not.to.have.property(forbidden);
    }

                                                                               
    denyKey(genesis.options);
    expect(await run(genesis.options, genesis.deps)).to.deep.equal(deployed);

    const frozen = path.join(genesis.directory, 'frozen-tron-v4');
    tools.captureArtifacts(path.join(__dirname, '../artifacts'), frozen, ['SchnorrExampleTronV4']);
    genesis.options.artifactsDir = frozen;
    expect(await run(genesis.options, genesis.deps)).to.deep.equal(deployed);
    delete genesis.options.artifactsDir;

    genesis.options.output = path.join(genesis.directory, 'explicit-v4.json');
    genesis.options.recoverTxHash = deployed.txHash;
    expect((await run(genesis.options, genesis.deps)).txHash).to.equal(deployed.txHash);
    expect([genesis.state.builds, genesis.state.signs, genesis.state.broadcasts]).to.deep.equal([1, 1, 1]);

                                                                                 
    const upgrade = fixture({ legacyVault: SYNTHETIC_LEGACY_TRON, nonstandardToken: SYNTHETIC_TOKEN_TRON, options: { px: OP_EVEN.px } });
    const upResult = await run(upgrade.options, upgrade.deps);
    expect(upgrade.state.legacyGetInfoCalls).to.equal(1);
    expect(upResult.legacyVault).to.equal(SYNTHETIC_LEGACY_TRON);
    expect(upResult.nonstandardToken).to.equal(SYNTHETIC_TOKEN_TRON);
    expect(upResult.status).to.equal('verified');
    expect([upgrade.state.builds, upgrade.state.signs, upgrade.state.broadcasts]).to.deep.equal([1, 1, 1]);
  });

  it('支持 TRON V4 能量预览与按核准计划采购能量后完成部署', async function () {
    const f = fixture({ legacyVault: SYNTHETIC_LEGACY_TRON });
    f.options.deployerAddress = f.tw.defaultAddress.base58;
                                                                                       
    f.state.delegatedEnergy = 4_910_000;
    f.state.delegationDelayMs = 65_000;
    denyKey(f.options);
    const plan = await previewTronEnergyPlan(f.options, v4Artifact, f.deps);
    expect(plan.targetEnergy).to.equal('5040000');
    expect(plan.purchaseUnits).to.equal(1);
    expect([f.state.builds, f.state.signs, f.state.broadcasts, f.state.rentalBroadcasts]).to.deep.equal([0, 0, 0, 0]);
    expect(f.state.estimateRequests).to.have.length(1);
    expect(f.state.estimateRequests[0].data).to.equal(
      constructorBytecodeV4(f.tw, v4Artifact, f.options.px, f.options.guardianPx, f.options.epoch, f.options.dexChainId, f.options.legacyVault, f.options.nonstandardToken),
    );

                                                                   
    delete f.options.privateKey;
    f.options.privateKey = '1'.padStart(64, '0');
    f.options.energyPlanJSON = JSON.stringify(plan);
    const deployed = await run(f.options, f.deps);
    expect(deployed.status).to.equal('verified');
    expect([f.state.rentalSigns, f.state.rentalBroadcasts, f.state.builds, f.state.signs, f.state.broadcasts]).to.deep.equal([1, 1, 1, 1, 1]);
  });

  it('升级模式 legacyVault 为 EOA/无代码时，必须在能量采购前中止且零能量花费 (rentalBroadcasts === 0)', async function () {
                                                                                                             
    const previewFix = fixture({ legacyVault: SYNTHETIC_LEGACY_TRON });
    previewFix.options.deployerAddress = previewFix.tw.defaultAddress.base58;
    previewFix.state.delegatedEnergy = 4_910_000;
    const plan = await previewTronEnergyPlan(previewFix.options, v4Artifact, previewFix.deps);
    expect(plan.purchaseUnits).to.equal(1);

                                                                                                                          
    const eoaFix = fixture({
      legacyVault: SYNTHETIC_LEGACY_TRON,
      state: { legacyRuntimeCode: '', delegatedEnergy: 4_910_000 },
      options: {
        deployerAddress: previewFix.tw.defaultAddress.base58,
        energyPlanJSON: JSON.stringify(plan),
      },
    });
    await expect(run(eoaFix.options, eoaFix.deps)).to.be.rejectedWith('no deployed contract runtime code');
    expect(eoaFix.state.legacyGetInfoCalls).to.equal(1);
    expect(eoaFix.state.rentalSigns).to.equal(0);
    expect(eoaFix.state.rentalBroadcasts).to.equal(0);
    expect(eoaFix.state.estimateRequests).to.have.length(0);
    expect([eoaFix.state.builds, eoaFix.state.signs, eoaFix.state.broadcasts]).to.deep.equal([0, 0, 0]);
    expect(fs.existsSync(eoaFix.options.output)).to.equal(false);
    expect(fs.existsSync(eoaFix.options.output + '.energy')).to.equal(false);
  });

  it('派生合约地址等于 legacyVault 时签名前中止，校验阶段任一字段/域失配时保留 pending', async function () {
                                                       
    const wrongArt = fixture({ legacyVault: SYNTHETIC_LEGACY_TRON });
    await expect(deployTronVault(wrongArt.options, v3Artifact, null, async () => {}, wrongArt.deps))
      .to.be.rejectedWith('expected unified TRON Vault artifact');

                                                                                                       
    const selfRef = fixture({ legacyVault: SYNTHETIC_LEGACY_TRON });
    let capturedHex = null;
    selfRef.state.mutateUnsigned = tx => { capturedHex = tx.contract_address.toLowerCase(); };
    const origFromHex = selfRef.tw.address.fromHex.bind(selfRef.tw.address);
    selfRef.tw.address.fromHex = hex => (capturedHex && String(hex).toLowerCase() === capturedHex ? SYNTHETIC_LEGACY_TRON : origFromHex(hex));
    await expect(run(selfRef.options, selfRef.deps)).to.be.rejectedWith('derived Vault address');
    expect([selfRef.state.builds, selfRef.state.signs, selfRef.state.broadcasts]).to.deep.equal([1, 0, 0]);
    expect(fs.existsSync(selfRef.options.output)).to.equal(false);

                                                                     
    const interrupted = fixture({ legacyVault: ZERO_TRON_ADDRESS, state: { broadcastError: 'socket closed after send' } });
    await expect(run(interrupted.options, interrupted.deps)).to.be.rejectedWith('socket closed');
    expect(JSON.parse(fs.readFileSync(interrupted.options.output, 'utf8')).status).to.equal('pending');
    interrupted.state.broadcastError = null;
    denyKey(interrupted.options);
    const recovered = await run(interrupted.options, interrupted.deps);
    expect(recovered.status).to.equal('verified');
    expect([interrupted.state.builds, interrupted.state.signs, interrupted.state.broadcasts]).to.deep.equal([1, 1, 1]);

                                                                            
    for (const mutate of [
      state => { state.authorityProtocol = 3; },
      state => { state.maxHandovers = 9; },
      state => { state.withdrawDomain = ethers.ZeroHash; },
      state => { state.handoverDomain = ethers.ZeroHash; },
      state => { state.legacy = SYNTHETIC_LEGACY_TRON; },
      state => { state.guardianPx = GUARDIAN_V4_ALT.px; },
      state => { state.px = OP_EVEN.px; },
      state => { state.runtime = tools.expectedVaultRuntime(v4Artifact, 51025n, ZERO_TRON_ADDRESS, { guardianPx: GUARDIAN_V4_ALT.px, legacyVault: ZERO_TRON_ADDRESS }); },
    ]) {
      const bad = fixture({ legacyVault: ZERO_TRON_ADDRESS });
      mutate(bad.state);
      await expect(run(bad.options, bad.deps)).to.be.rejected;
      expect(JSON.parse(fs.readFileSync(bad.options.output, 'utf8')).status).to.equal('pending');
      expect(bad.state.broadcasts).to.equal(1);
    }
  });
});
