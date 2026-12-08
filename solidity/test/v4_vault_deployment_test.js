const { expect } = require('chai');
const fs = require('fs');
const os = require('os');
const path = require('path');
const hre = require('hardhat');
const { Wallet, ethers } = require('ethers');
const tools = require('../scripts/vault_deployment');
const { guardianEnvironment } = require('./helpers/guardian-deployment');
const deployment = require('../scripts/deploy_schnorr_vault');

                                                                                            
function deriveTestSecpKey(secret) {
  const privHex = '0x' + secret.toString(16).padStart(64, '0');
  const compressed = ethers.SigningKey.computePublicKey(privHex, true);                      
  const xHex = compressed.slice(4);
  return {
    compressed,
    compressedNoPrefix: compressed.slice(2),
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

const OP_EVEN = findKeyWithParity(0x1001n, true);
const OP_ODD = findKeyWithParity(0x2001n, false);
const GUARDIAN_V4 = findKeyWithParity(0x3001n, true);
const GUARDIAN_V4_ALT = findKeyWithParity(0x4001n, false);
const GUARDIAN_BTC = findKeyWithParity(0x5001n, true);

                                                                                                
const GO_RECEIPT_ALLOWED_KEYS = new Set([
  'guardianPx', 'guardianPy', 'authorityProtocol', 'schemaVersion', 'status',
  'depositProtocol', 'dexChainId', 'blockNumber', 'minimumEnergy', 'network',
  'chainId', 'vaultId', 'initialEpoch', 'contract', 'address', 'deployer',
  'px', 'py', 'rawPy', 'legacyVault', 'protocol', 'compilerVersion',
  'compilerSettings', 'creationCodeHash', 'runtimeCodeHash', 'txHash',
  'deployedAt', 'nonstandardToken',
]);

describe('V4 EVM Vault deployment, validation and recovery (authorityProtocol=4)', function () {
  let directory, v4Artifact, v4TronArtifact, v3Artifact;

  before(async function () {
    v4Artifact = await tools.loadVaultArtifact(hre, 'SchnorrExampleV4');
    v4TronArtifact = await tools.loadVaultArtifact(hre, 'SchnorrExampleTronV4');
    v3Artifact = await tools.loadVaultArtifact(hre, 'SchnorrExampleV3');
  });

  beforeEach(function () {
    directory = fs.mkdtempSync(path.join(fs.realpathSync(os.tmpdir()), 'dex-v4-vault-'));
  });

  afterEach(function () {
    expect(path.dirname(directory)).to.equal(fs.realpathSync(os.tmpdir()));
    expect(path.basename(directory)).to.match(/^dex-v4-vault-/);
    fs.rmSync(directory, { recursive: true, force: true });
  });

  function writeFrostConfig(guardianObj, name = 'frost-v4-test.json') {
    const filename = path.join(directory, name);
    fs.writeFileSync(filename, JSON.stringify({ guardian: guardianObj }));
    return filename;
  }

  function v4Env(extra = {}) {
    return {
      VAULT_AUTHORITY_PROTOCOL: '4',
      VAULT_CHAIN_ID: '31337',
      VAULT_DEX_CHAIN_ID: '51025',
      VAULT_ID: '0',
      VAULT_EPOCH: '1',
      VAULT_GROUP_PUBKEY: OP_ODD.compressed,
      VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex,
      VAULT_LEGACY_VAULT: ethers.ZeroAddress,
      VAULT_OUTPUT: path.join(directory, 'vault-v4.json'),
      ...extra,
    };
  }

  function v4Options(extra = {}) {
    return deployment.parseOptions(v4Env(extra), 'hardhat');
  }

  async function localRPC(method, params) {
    if (method !== 'eth_getBlockReceipts') return hre.ethers.provider.send(method, params);
    const block = await hre.ethers.provider.send('eth_getBlockByNumber', [params[0], false]);
    return Promise.all(block.transactions.map(hash => hre.ethers.provider.send('eth_getTransactionReceipt', [hash])));
  }

  async function deployLocal(optionsOverride = {}, providerOverride = {}, config = v4Options()) {
    const signer = Wallet.createRandom().connect(hre.ethers.provider);
    await hre.ethers.provider.send('hardhat_setBalance', [signer.address, '0x1000000000000000000']);
    let broadcasts = 0;
    const provider = {
      getNetwork: () => hre.ethers.provider.getNetwork(),
      send: localRPC,
      broadcastTransaction: async raw => {
        const saved = JSON.parse(fs.readFileSync(config.output, 'utf8'));
        expect(saved.status).to.equal('pending');
        expect(saved.authorityProtocol).to.equal(4);
        expect(saved.txHash).to.equal(ethers.keccak256(raw));
        broadcasts++;
        return hre.ethers.provider.broadcastTransaction(raw);
      },
      getTransactionReceipt: hash => hre.ethers.provider.getTransactionReceipt(hash),
      getBlockNumber: () => hre.ethers.provider.getBlockNumber(),
      getTransactionCount: (addr, tag) => hre.ethers.provider.getTransactionCount(addr, tag),
      getTransaction: hash => hre.ethers.provider.getTransaction(hash),
      getCode: address => hre.ethers.provider.getCode(address),
      getBlock: number => hre.ethers.provider.getBlock(number),
      call: request => hre.ethers.provider.call(request),
      ...providerOverride,
    };
    const result = await deployment.run({ ...config, ...optionsOverride }, { artifact: v4Artifact, provider, signer });
    return { config, provider, signer, result, broadcasts: () => broadcasts };
  }

  describe('1. secp256k1 公钥、Guardian 配置与地址纯函数校验', function () {
    it('校验 validateSecp256k1XOnlyPubkey 的正负边界并输出偶 Y', function () {
      for (const input of [OP_EVEN.px, OP_EVEN.xOnlyHex, OP_EVEN.xOnlyHex.toUpperCase(), OP_EVEN.px.toString(10)]) {
        const { px, y } = tools.validateSecp256k1XOnlyPubkey(input);
        expect(px).to.equal(OP_EVEN.px);
        expect(y & 1n).to.equal(0n);
        expect((y * y) % tools.SECP256K1_P).to.equal((px * px % tools.SECP256K1_P * px + 7n) % tools.SECP256K1_P);
      }
      for (const bad of [
        0n, -1n, tools.SECP256K1_N, tools.SECP256K1_N + 1n, tools.SECP256K1_P,
        tools.SECP256K1_GX, 5n, 7n, '', '   ', '0x', '0xzz', '-1', '01', '1.5', '1e3',
        null, undefined, 1, '0x' + '00'.repeat(64),
      ]) {
        expect(() => tools.validateSecp256k1XOnlyPubkey(bad), `should reject ${String(bad)}`).to.throw();
      }
    });

    it('校验 parseSecp256k1GroupPubkey 支持 33B 压缩(02/03)与 32B x-only，拒绝 BN128/未压缩/非法前缀', function () {
      expect(tools.parseSecp256k1GroupPubkey(OP_EVEN.compressed)).to.deep.equal({ px: OP_EVEN.px, rawParity: 'even', inputBytes: 33 });
      expect(tools.parseSecp256k1GroupPubkey(OP_ODD.compressedNoPrefix)).to.deep.equal({ px: OP_ODD.px, rawParity: 'odd', inputBytes: 33 });
      expect(tools.parseSecp256k1GroupPubkey(OP_ODD.xOnlyHex)).to.deep.equal({ px: OP_ODD.px, rawParity: 'xonly', inputBytes: 32 });
      expect(tools.parseSecp256k1GroupPubkey(OP_EVEN.xOnlyNoPrefix)).to.deep.equal({ px: OP_EVEN.px, rawParity: 'xonly', inputBytes: 32 });
      const gxHex = tools.SECP256K1_GX.toString(16).padStart(64, '0');
      const nonCurveHex = '5'.padStart(64, '0');
      for (const bad of [
        '0x' + '11'.repeat(64),                        
        '04' + OP_EVEN.xOnlyNoPrefix + OP_ODD.xOnlyNoPrefix,                 
        '04' + OP_EVEN.xOnlyNoPrefix,                          
        '00' + OP_EVEN.xOnlyNoPrefix,                          
        '02' + gxHex,                                    
        '03' + nonCurveHex,                               
        '0x1234', '', null, 'zz'.repeat(32),
      ]) {
        expect(() => tools.parseSecp256k1GroupPubkey(bad), `should reject ${String(bad)}`).to.throw();
      }
    });

    it('校验 parseSecp256k1GuardianPubkey 仅接受 64 hex 或规范十进制，拒绝 33B 压缩与 64B BN128', function () {
      expect(tools.parseSecp256k1GuardianPubkey(GUARDIAN_V4.xOnlyHex)).to.equal(GUARDIAN_V4.px);
      expect(tools.parseSecp256k1GuardianPubkey(GUARDIAN_V4.xOnlyNoPrefix)).to.equal(GUARDIAN_V4.px);
      expect(tools.parseSecp256k1GuardianPubkey(GUARDIAN_V4.px.toString(10))).to.equal(GUARDIAN_V4.px);
      for (const bad of [
        GUARDIAN_V4.compressed,
        GUARDIAN_V4.compressedNoPrefix,
        OP_ODD.compressed,
        '0x' + '11'.repeat(64),
        '11'.repeat(64),
        '0x1234',
        '-1',
        '01234',
        '0x' + tools.SECP256K1_GX.toString(16).padStart(64, '0'),
        '5',
        '',
        null,
      ]) {
        expect(() => tools.parseSecp256k1GuardianPubkey(bad), `should reject ${String(bad)}`).to.throw();
      }
    });

    it('校验 guardianV4FromOptions 来源优先级、冲突阻断、绝不回退与 btcPublicKey 隔离', function () {
                              
      expect(tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_V4.px.toString(10) }, [])).to.deep.equal({ guardianPx: GUARDIAN_V4.px });
                               
      const cfg = writeFrostConfig({ accountSecp256k1PublicKey: GUARDIAN_V4.xOnlyHex, btcPublicKey: GUARDIAN_BTC.xOnlyNoPrefix });
      expect(tools.guardianV4FromOptions({ VAULT_FROST_CONFIG: cfg }, [])).to.deep.equal({ guardianPx: GUARDIAN_V4.px });
                                
      expect(tools.guardianV4FromOptions({}, ['node', 'script.js', '--frost-config', cfg])).to.deep.equal({ guardianPx: GUARDIAN_V4.px });
                                                                   
      expect(tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_V4.px.toString(10), VAULT_FROST_CONFIG: cfg }, [])).to.deep.equal({ guardianPx: GUARDIAN_V4.px });
                                                                                                                                    
      const immutableCfg = writeFrostConfig({
        accountPublicKey: '00'.repeat(31) + '01' + '00'.repeat(31) + '02',
        btcPublicKey: GUARDIAN_BTC.compressedNoPrefix,
      }, 'frost-immutable.json');
      expect(tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex, VAULT_FROST_CONFIG: immutableCfg }, [])).to.deep.equal({ guardianPx: GUARDIAN_V4.px });

                                                                          
      expect(() => tools.guardianV4FromOptions({ VAULT_FROST_CONFIG: immutableCfg }, [])).to.throw('VAULT_GUARDIAN_PX');
      expect(() => tools.guardianV4FromOptions({}, [])).to.throw('VAULT_GUARDIAN_PX');
                               
      expect(() => tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_V4_ALT.xOnlyHex, VAULT_FROST_CONFIG: cfg }, [])).to.throw('conflicts');
                                                                        
      const btcXOnlyCfg = writeFrostConfig({ btcPublicKey: GUARDIAN_BTC.xOnlyNoPrefix }, 'frost-btc-xonly.json');
      expect(() => tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_BTC.xOnlyHex, VAULT_FROST_CONFIG: btcXOnlyCfg }, [])).to.throw('btcPublicKey');
      expect(() => tools.guardianV4FromOptions({ VAULT_GUARDIAN_PX: GUARDIAN_BTC.xOnlyHex, VAULT_FROST_CONFIG: immutableCfg }, [])).to.throw('btcPublicKey');
      const sameAsBtcCfg = writeFrostConfig({ accountSecp256k1PublicKey: GUARDIAN_BTC.xOnlyNoPrefix, btcPublicKey: GUARDIAN_BTC.compressed }, 'frost-same-btc.json');
      expect(() => tools.guardianV4FromOptions({ VAULT_FROST_CONFIG: sameAsBtcCfg }, [])).to.throw('btcPublicKey');
                                           
      const compressedCfg = writeFrostConfig({ accountSecp256k1PublicKey: GUARDIAN_V4.compressed }, 'frost-compressed.json');
      expect(() => tools.guardianV4FromOptions({ VAULT_FROST_CONFIG: compressedCfg }, [])).to.throw('64 hex');
                                          
      expect(() => tools.guardianFromConfig({ ...guardianEnvironment(directory), VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex }, 3)).to.throw('only valid for V4');
    });

    it('校验 normalizeLegacyVault 对 EVM 与 TRON 严格隔离且不默认零地址', function () {
      expect(tools.normalizeLegacyVault(ethers.ZeroAddress, false)).to.equal(ethers.ZeroAddress);
      const lowerAddr = '0xab5801a7d398351b8be11c439e05c5b3259aec9b';
      expect(tools.normalizeLegacyVault(lowerAddr, false)).to.equal(ethers.getAddress(lowerAddr));
      const tronZero = 'T9yD14Nj9j7xAB4dbGeiX9h8unkKHxuWwb';
      expect(tools.normalizeLegacyVault(tronZero, true)).to.equal(tronZero);
      for (const bad of [undefined, null, '', '   ', '0x1234', tronZero, '410000000000000000000000000000000000000000', '0xAb5801a7d398351b8be11c439e05c5b3259aec9b']) {
        expect(() => tools.normalizeLegacyVault(bad, false), `EVM should reject ${String(bad)}`).to.throw();
      }
      for (const bad of [undefined, null, '', '   ', ethers.ZeroAddress, lowerAddr, '410000000000000000000000000000000000000000', 'TinvalidAddress']) {
        expect(() => tools.normalizeLegacyVault(bad, true), `TRON should reject ${String(bad)}`).to.throw();
      }
    });
  });

  describe('2. V4 ABI、Artifact、Immutable Patch 与 parseOptions 互斥边界', function () {
    it('校验 V4 协议版本、ABI 与 V3 严格不混用', async function () {
      expect(tools.authorityProtocol(4)).to.equal(4);
      expect(tools.authorityProtocol('4')).to.equal(4);
      expect(() => tools.authorityProtocol('5')).to.throw('3 or 4');
      expect(tools.vaultContractName(4, false)).to.equal('SchnorrExampleV4');
      expect(tools.vaultContractName(4, true)).to.equal('SchnorrExampleTronV4');
      expect(tools.contractProtocol('SchnorrExampleV4')).to.equal(4);
      expect(tools.contractProtocol('SchnorrExampleTronV4')).to.equal(4);
      expect(tools.validateVaultABI(v4Artifact.abi, 4)).to.equal(true);
      expect(tools.validateVaultABI(v4TronArtifact.abi, 4)).to.equal(true);
                               
      expect(() => tools.validateVaultABI(v3Artifact.abi, 4)).to.throw('missing withdrawBatch');
      expect(() => tools.validateVaultABI(v4Artifact.abi, 3)).to.throw('missing withdrawBatch');
                                                          
      expect(() => tools.validateVaultABI(v4Artifact.abi.filter(x => x.name !== 'receiveSweepFromLegacyVault'), 4)).to.throw('receiveSweepFromLegacyVault');
      expect(() => tools.validateVaultABI(v4Artifact.abi.filter(x => x.name !== 'legacyVault'), 4)).to.throw('legacyVault');
      expect(() => tools.validateVaultABI([...v4Artifact.abi, 'function changePub(uint256,uint256,uint256,uint256,uint256,uint256)'], 4)).to.throw('removed changePub');
                                                       
      const badSource = { ...await hre.artifacts.readArtifact('SchnorrExampleV4'), sourceName: 'contracts/SchnorrVaultV3.sol' };
      await expect(tools.loadVaultArtifact({ artifacts: { readArtifact: async () => badSource } }, 'SchnorrExampleV4')).to.be.rejectedWith('unexpected source');
    });

    it('精确 patch V4 EVM 的 3 个 immutable (G, dexChainId, legacyVault)', function () {
      expect(Object.values(v4Artifact.immutableNames).sort()).to.deep.equal(['G', 'dexChainId', 'legacyVault']);
      const base = tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px, legacyVault: ethers.ZeroAddress });
      const diffDomain = tools.expectedVaultRuntime(v4Artifact, 51026n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px, legacyVault: ethers.ZeroAddress });
      const diffGuardian = tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4_ALT.px, legacyVault: ethers.ZeroAddress });
      const diffLegacy = tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px, legacyVault: '0x1111111111111111111111111111111111111111' });
      expect(base).not.to.equal(diffDomain);
      expect(base).not.to.equal(diffGuardian);
      expect(base).not.to.equal(diffLegacy);
      expect(() => tools.expectedVaultRuntime(v4Artifact, 51025n)).to.throw();
      expect(() => tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px })).to.throw('legacyVault');
    });

    it('parseOptions 严格隔离 V3 与 V4 环境变量，支持 odd-Y 03... 与 VAULT_PX 回退', function () {
      const parsedOdd = v4Options({ VAULT_GROUP_PUBKEY: OP_ODD.compressed });
      expect(parsedOdd.authorityProtocol).to.equal(4);
      expect(parsedOdd.px).to.equal(OP_ODD.px);
      expect(parsedOdd.guardianPx).to.equal(GUARDIAN_V4.px);
      expect(parsedOdd.legacyVault).to.equal(ethers.ZeroAddress);
      expect(parsedOdd).not.to.have.property('py');
      expect(parsedOdd).not.to.have.property('rawPy');
      expect(parsedOdd).not.to.have.property('guardianPy');

      const parsedPx = v4Options({ VAULT_GROUP_PUBKEY: undefined, VAULT_PX: OP_EVEN.px.toString(10) });
      expect(parsedPx.px).to.equal(OP_EVEN.px);

                        
      expect(() => v4Options({ VAULT_PY: '2' })).to.throw('VAULT_PY');
      expect(() => v4Options({ VAULT_LEGACY_VAULT: undefined })).to.throw('VAULT_LEGACY_VAULT');
      expect(() => v4Options({ VAULT_LEGACY_VAULT: '' })).to.throw('VAULT_LEGACY_VAULT');
      expect(() => v4Options({ VAULT_EPOCH: '0' })).to.throw('V4 VAULT_EPOCH');
      expect(() => v4Options({ VAULT_GROUP_PUBKEY: undefined, VAULT_PX: undefined })).to.throw('VAULT_GROUP_PUBKEY or VAULT_PX');
      expect(() => v4Options({ VAULT_GROUP_PUBKEY: GUARDIAN_V4.xOnlyHex })).to.throw('distinct');
      expect(() => v4Options({ VAULT_GROUP_PUBKEY: '0x' + '11'.repeat(64) })).to.throw();

                                        
      const v3Base = { VAULT_CHAIN_ID: '31337', VAULT_DEX_CHAIN_ID: '51025', VAULT_ID: '0', VAULT_EPOCH: '1', VAULT_PX: '1', VAULT_PY: '2', VAULT_OUTPUT: path.join(directory, 'v3.json'), ...guardianEnvironment(directory) };
      expect(() => deployment.parseOptions({ ...v3Base, VAULT_LEGACY_VAULT: ethers.ZeroAddress }, 'hardhat')).to.throw('VAULT_LEGACY_VAULT');
      expect(() => deployment.parseOptions({ ...v3Base, VAULT_GUARDIAN_PX: GUARDIAN_V4.xOnlyHex }, 'hardhat')).to.throw('VAULT_GUARDIAN_PX');
    });
  });

  describe('3. 真实本地 Hardhat 部署：创世模式、升级模式、恢复、Rebroadcast 与冻结产物', function () {
    it('创世模式部署 odd-Y 03... 群公钥，校验链上状态、Go deploymentReceipt 同构性与无私钥幂等恢复', async function () {
      const actual = await deployLocal();
      expect(actual.broadcasts()).to.equal(1);
      expect(actual.result.status).to.equal('verified');
      expect(actual.result.authorityProtocol).to.equal(4);
      expect(actual.result.contract).to.equal('SchnorrExampleV4');
      expect(actual.result.protocol).to.equal('DEX_VAULT_MIXED_WITHDRAW_BATCH_V4');
      expect(actual.result.depositProtocol).to.equal('DEX_VAULT_DEPOSIT_V1');
      expect(actual.result.px).to.equal(OP_ODD.px.toString());
      expect(actual.result.guardianPx).to.equal(GUARDIAN_V4.px.toString());
      expect(actual.result.legacyVault).to.equal(ethers.ZeroAddress);

                                                                        
      for (const forbidden of ['py', 'rawPy', 'guardianPy', 'nonstandardToken']) {
        expect(actual.result).not.to.have.property(forbidden);
      }
      for (const key of Object.keys(actual.result)) {
        expect(GO_RECEIPT_ALLOWED_KEYS.has(key), `unexpected receipt field: ${key}`).to.equal(true);
      }

                                                                 
      const onchainCode = await hre.ethers.provider.getCode(actual.result.address);
      expect(onchainCode.toLowerCase()).to.equal(tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px, legacyVault: ethers.ZeroAddress }));
      const contract = new ethers.Contract(actual.result.address, v4Artifact.abi, hre.ethers.provider);
      expect(await contract.P()).to.equal(OP_ODD.px);
      expect(await contract.G()).to.equal(GUARDIAN_V4.px);
      expect(await contract.authorityNonce()).to.equal(1n);
      expect(await contract.dexChainId()).to.equal(51025n);
      expect(await contract.legacyVault()).to.equal(ethers.ZeroAddress);
      expect(await contract.AUTHORITY_PROTOCOL()).to.equal(4n);
      expect(await contract.MAX_HANDOVERS_PER_CALL()).to.equal(8n);
      expect(await contract.WITHDRAW_DOMAIN()).to.equal(ethers.keccak256(ethers.toUtf8Bytes(tools.WITHDRAW_PROTOCOL_V4)));
      expect(await contract.HANDOVER_DOMAIN()).to.equal(ethers.keccak256(ethers.toUtf8Bytes(tools.HANDOVER_PROTOCOL_V4)));

                                       
      const noSecret = { ...actual.config };
      Object.defineProperty(noSecret, 'privateKey', { enumerable: true, get() { throw new Error('recovery read a secret'); } });
      const recovered = await deployment.run(noSecret, { artifact: v4Artifact, provider: actual.provider });
      expect(recovered).to.deep.equal(actual.result);
      expect(actual.broadcasts()).to.equal(1);
    });

    it('升级模式绑定真实旧合约 legacyVault，验证运行时 immutable 与链上 getter', async function () {
      const [funder] = await hre.ethers.getSigners();
      const legacy = await (await hre.ethers.getContractFactory('SchnorrExampleV3', funder))
        .deploy(1n, 2n, 1368015179489954701390400359078579693043519447331113978918064868415326638035n, 9918110051302171585080402603319702774565515993150576347155970296011118125764n, 1n, 51025n);
      await legacy.waitForDeployment();
      const legacyAddr = await legacy.getAddress();

      const cfg = v4Options({ VAULT_LEGACY_VAULT: legacyAddr.toLowerCase(), VAULT_GROUP_PUBKEY: OP_EVEN.xOnlyNoPrefix });
      const actual = await deployLocal({}, {}, cfg);
      expect(actual.result.legacyVault).to.equal(ethers.getAddress(legacyAddr));
      expect(await hre.ethers.provider.getCode(actual.result.address)).to.equal(
        tools.expectedVaultRuntime(v4Artifact, 51025n, ethers.ZeroAddress, { guardianPx: GUARDIAN_V4.px, legacyVault: legacyAddr }),
      );
      const contract = new ethers.Contract(actual.result.address, v4Artifact.abi, hre.ethers.provider);
      expect(await contract.legacyVault()).to.equal(ethers.getAddress(legacyAddr));
    });

    it('在发交易前拦截无代码 EOA legacyVault 与自引用 predictedAddress', async function () {
                                                                                          
      let signed = false, broadcasts = 0;
      const eoaConfig = v4Options({ VAULT_LEGACY_VAULT: '0x1111111111111111111111111111111111111111' });
      const signer = Wallet.createRandom().connect(hre.ethers.provider);
      await hre.ethers.provider.send('hardhat_setBalance', [signer.address, '0x1000000000000000000']);
      const guardSigner = {
        getAddress: () => signer.getAddress(),
        populateTransaction: async tx => { signed = true; return signer.populateTransaction(tx); },
        signTransaction: async tx => { signed = true; return signer.signTransaction(tx); },
      };
      const provider = {
        getNetwork: () => hre.ethers.provider.getNetwork(),
        getBlockNumber: () => hre.ethers.provider.getBlockNumber(),
        getTransactionCount: (a, t) => hre.ethers.provider.getTransactionCount(a, t),
        getCode: a => hre.ethers.provider.getCode(a),
        broadcastTransaction: async () => { broadcasts++; throw new Error('must not broadcast'); },
      };
      await expect(deployment.run(eoaConfig, { artifact: v4Artifact, provider, signer: guardSigner }))
        .to.be.rejectedWith('no deployed contract code');
      expect(signed).to.equal(false);
      expect(broadcasts).to.equal(0);
      expect(fs.existsSync(eoaConfig.output)).to.equal(false);

                                                                                                  
      const predicted = ethers.getCreateAddress({ from: signer.address, nonce: await hre.ethers.provider.getTransactionCount(signer.address) });
      const selfConfig = v4Options({ VAULT_LEGACY_VAULT: predicted });
      await expect(deployment.run(selfConfig, { artifact: v4Artifact, provider: { ...provider, getCode: async () => '0x6000' }, signer: guardSigner }))
        .to.be.rejectedWith('predicted Vault address');
      expect(signed).to.equal(false);
      expect(broadcasts).to.equal(0);
      expect(fs.existsSync(selfConfig.output)).to.equal(false);
    });

    it('广播中断后保留 pending，无私钥恢复为 verified 且不重发', async function () {
      const cfg = v4Options();
      const signer = Wallet.createRandom().connect(hre.ethers.provider);
      await hre.ethers.provider.send('hardhat_setBalance', [signer.address, '0x1000000000000000000']);
      let broadcasts = 0;
      const failProvider = {
        getNetwork: () => hre.ethers.provider.getNetwork(),
        getBlockNumber: () => hre.ethers.provider.getBlockNumber(),
        getTransactionCount: (a, t) => hre.ethers.provider.getTransactionCount(a, t),
        broadcastTransaction: async raw => {
          broadcasts++;
          await hre.ethers.provider.broadcastTransaction(raw);
          throw new Error('network reset after broadcast');
        },
      };
      await expect(deployment.run(cfg, { artifact: v4Artifact, signer, provider: failProvider })).to.be.rejectedWith('network reset');
      const saved = JSON.parse(fs.readFileSync(cfg.output, 'utf8'));
      expect(saved.status).to.equal('pending');
      expect(saved.authorityProtocol).to.equal(4);

      const pruned = new Proxy(hre.ethers.provider, {
        get(target, prop) {
          if (prop === 'getTransactionReceipt' || prop === 'getTransaction') return async () => null;
          if (prop === 'send') return localRPC;
          const val = target[prop];
          return typeof val === 'function' ? val.bind(target) : val;
        },
      });
      const noSecret = { ...cfg };
      Object.defineProperty(noSecret, 'privateKey', { enumerable: true, get() { throw new Error('recovery read key'); } });
      const verified = await deployment.run(noSecret, { artifact: v4Artifact, provider: pruned });
      expect(verified.status).to.equal('verified');
      expect(verified.txHash).to.equal(saved.txHash);
      expect(broadcasts).to.equal(1);
    });

    it('支持 V4 原签名交易显式 rebroadcast，并拒绝被替换的交易字节', async function () {
      const cfg = v4Options({ VAULT_REBROADCAST_TX_FILE: path.join(directory, 'v4-original.tx') });
      const signer = Wallet.createRandom().connect(hre.ethers.provider);
      await hre.ethers.provider.send('hardhat_setBalance', [signer.address, '0x1000000000000000000']);
      const creation = await new ethers.ContractFactory(v4Artifact.abi, v4Artifact.bytecode)
        .getDeployTransaction(cfg.px, cfg.guardianPx, cfg.epoch, cfg.dexChainId, cfg.legacyVault);
      const raw = await signer.signTransaction(await signer.populateTransaction({ ...creation, value: 0n }));
      const tx = ethers.Transaction.from(raw);
      const existing = tools.writeVaultPending(cfg.output, tools.vaultIdentity(cfg, v4Artifact), {
        txHash: tx.hash, deployer: signer.address, address: ethers.getCreateAddress({ from: signer.address, nonce: tx.nonce }), searchFromBlock: 1,
      });
      fs.writeFileSync(cfg.rebroadcastTxFile, raw + '\n');

                              
      const summary = await deployment.validateRebroadcastTransaction(raw, cfg, v4Artifact, existing);
      expect(summary).to.include({ txHash: tx.hash, deployer: signer.address, nonce: tx.nonce });

                                                      
      const alteredCreation = await new ethers.ContractFactory(v4Artifact.abi, v4Artifact.bytecode)
        .getDeployTransaction(OP_EVEN.px, cfg.guardianPx, cfg.epoch, cfg.dexChainId, cfg.legacyVault);
      const alteredRaw = await signer.signTransaction(await signer.populateTransaction({ ...alteredCreation, value: 0n, nonce: tx.nonce }));
      await expect(deployment.validateRebroadcastTransaction(alteredRaw, cfg, v4Artifact, existing)).to.be.rejectedWith('differs from the original');

                                              
      let broadcasts = 0;
      const provider = {
        getNetwork: () => hre.ethers.provider.getNetwork(),
        send: localRPC,
        getTransactionReceipt: h => hre.ethers.provider.getTransactionReceipt(h),
        getTransaction: h => hre.ethers.provider.getTransaction(h),
        getBlockNumber: () => hre.ethers.provider.getBlockNumber(),
        getTransactionCount: (a, t) => hre.ethers.provider.getTransactionCount(a, t),
        getBalance: (a, t) => hre.ethers.provider.getBalance(a, t),
        getCode: a => hre.ethers.provider.getCode(a),
        getBlock: n => hre.ethers.provider.getBlock(n),
        call: r => hre.ethers.provider.call(r),
        broadcastTransaction: async value => {
          expect(value).to.equal(raw);
          broadcasts++;
          return hre.ethers.provider.broadcastTransaction(value);
        },
      };
      const noSecret = { ...cfg };
      Object.defineProperty(noSecret, 'privateKey', { enumerable: true, get() { throw new Error('rebroadcast read key'); } });
      const result = await deployment.run(noSecret, { artifact: v4Artifact, provider });
      expect(result.status).to.equal('verified');
      expect(result.txHash).to.equal(tx.hash);
      expect(broadcasts).to.equal(1);
    });

    it('支持 captureArtifacts 冻结 V4 产物并离线无私钥恢复', async function () {
      const actual = await deployLocal();
      const frozen = path.join(directory, 'frozen-v4-artifacts');
      tools.captureArtifacts(path.join(__dirname, '../artifacts'), frozen, ['SchnorrExampleV4']);
      const publicOnly = { ...actual.config, artifactsDir: frozen };
      Object.defineProperty(publicOnly, 'privateKey', { enumerable: true, get() { throw new Error('frozen recovery read key'); } });
      const blockedHre = { artifacts: { readArtifact() { throw new Error('must use frozen artifact'); } } };
      const recovered = await deployment.run(publicOnly, { provider: actual.provider, hre: blockedHre });
      expect(recovered).to.deep.equal(actual.result);
      expect(actual.broadcasts()).to.equal(1);
    });

    it('校验 V4 journal 防篡改（拒绝 BN128 Y 注入）及链上域/能力失配时保持 pending', async function () {
                                                                                 
      const cfg = v4Options();
      const identity = tools.vaultIdentity(cfg, v4Artifact);
      tools.writeVaultPending(cfg.output, identity, {
        txHash: '0x' + 'ab'.repeat(32),
        address: '0x1111111111111111111111111111111111111111',
        deployer: '0x2222222222222222222222222222222222222222',
      });
      const baseSaved = JSON.parse(fs.readFileSync(cfg.output, 'utf8'));
      for (const badField of ['py', 'rawPy', 'guardianPy']) {
        fs.writeFileSync(cfg.output, JSON.stringify({ ...baseSaved, [badField]: '2' }));
        expect(() => tools.loadVaultJournal(cfg.output, identity)).to.throw(badField);
      }
      fs.writeFileSync(cfg.output, JSON.stringify({ ...baseSaved, legacyVault: '0x3333333333333333333333333333333333333333' }));
      expect(() => tools.loadVaultJournal(cfg.output, identity)).to.throw('conflicts with legacyVault');
      fs.unlinkSync(cfg.output);

                                                                                                 
      const iface = new ethers.Interface(v4Artifact.abi);
      for (const [fnName, badEncoded] of [
        ['AUTHORITY_PROTOCOL', ethers.AbiCoder.defaultAbiCoder().encode(['uint256'], [3n])],
        ['MAX_HANDOVERS_PER_CALL', ethers.AbiCoder.defaultAbiCoder().encode(['uint256'], [9n])],
        ['WITHDRAW_DOMAIN', ethers.AbiCoder.defaultAbiCoder().encode(['bytes32'], [ethers.ZeroHash])],
        ['HANDOVER_DOMAIN', ethers.AbiCoder.defaultAbiCoder().encode(['bytes32'], [ethers.ZeroHash])],
      ]) {
        const subCfg = v4Options({ VAULT_OUTPUT: path.join(directory, `bad-${fnName}.json`) });
        const selector = iface.encodeFunctionData(fnName);
        await expect(deployLocal({}, {
          call: req => req.data === selector ? Promise.resolve(badEncoded) : hre.ethers.provider.call(req),
        }, subCfg)).to.be.rejected;
        expect(JSON.parse(fs.readFileSync(subCfg.output, 'utf8')).status).to.equal('pending');
      }
    });
  });
});
