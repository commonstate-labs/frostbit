                                                                                      
const fs = require('fs');
const path = require('path');
const { isDeepStrictEqual } = require('util');
const { ethers } = require('ethers');
const { TronWeb } = require('tronweb');

const DEPOSIT_PROTOCOL = 'DEX_VAULT_DEPOSIT_V1';
const WITHDRAW_PROTOCOL = 'DEX_VAULT_MIXED_WITHDRAW_BATCH_V1';
const WITHDRAW_PROTOCOL_V4 = 'DEX_VAULT_MIXED_WITHDRAW_BATCH_V4';
const HANDOVER_PROTOCOL_V4 = 'DEX_VAULT_AUTHORITY_HANDOVER_V4';
const SECP256K1_P = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2Fn;
const SECP256K1_N = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141n;
const SECP256K1_GX = 0x79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798n;
const REQUIRED_WITHDRAW_ABI = [
 'withdrawBatch((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256,uint256),(uint256,uint256,uint256))',
 'claimReward(address,address)', 'G()',
 'withdrawBatchWithHandovers((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256,uint256),(uint256,uint256,uint256),(uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])',
 'catchUpAuthority((uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])',
 'AUTHORITY_PROTOCOL()', 'MAX_HANDOVERS_PER_CALL()',
];
const REQUIRED_WITHDRAW_ABI_V4 = [
 'withdrawBatch((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256),(uint256,uint256))',
 'withdrawBatchWithHandovers((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256),(uint256,uint256),(uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])',
 'catchUpAuthority((uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])',
 'claimReward(address,address)', 'G()', 'legacyVault()', 'receiveSweepFromLegacyVault(bytes,address[])',
 'AUTHORITY_PROTOCOL()', 'MAX_HANDOVERS_PER_CALL()',
];
const REQUIRED_V2_ABI = REQUIRED_WITHDRAW_ABI;
const REMOVED_WITHDRAW_ABI_NAMES = new Set(['withdraw', 'withdrawWithHandover', 'changePub','withdrawBatchWithHandover']);

function modPow(base, exp, mod) {
  let result = 1n, b = ((base % mod) + mod) % mod, e = exp;
  while (e > 0n) { if (e & 1n) result = (result * b) % mod; b = (b * b) % mod; e >>= 1n; }
  return result;
}
function validateSecp256k1XOnlyPubkey(pxInput) {
  let px;
  if (typeof pxInput === 'bigint') {
    px = pxInput;
  } else if (typeof pxInput === 'string') {
    const raw = pxInput.trim();
    if (/^0[xX][0-9a-fA-F]{1,64}$/.test(raw) || /^(0|[1-9][0-9]*)$/.test(raw)) px = BigInt(raw);
    else throw new Error('VAULT secp256k1 x-only public key must be a bigint, 0x hex, or decimal uint256');
  } else {
    throw new Error('VAULT secp256k1 x-only public key must be a bigint, 0x hex, or decimal uint256');
  }
  if (px <= 0n || px >= SECP256K1_N || px === SECP256K1_GX) {
    throw new Error('VAULT secp256k1 public key must be in (0, N) and not Gx');
  }
  const rhs = (modPow(px, 3n, SECP256K1_P) + 7n) % SECP256K1_P;
  let y = modPow(rhs, (SECP256K1_P + 1n) / 4n, SECP256K1_P);
  if ((y * y) % SECP256K1_P !== rhs) throw new Error('VAULT secp256k1 public key must be a valid curve point');
  if (y & 1n) y = SECP256K1_P - y;
  return { px, y };
}
function parseSecp256k1GroupPubkey(rawInput) {
  if (typeof rawInput !== 'string') throw new Error('VAULT_GROUP_PUBKEY must be a hex string');
  const hex = rawInput.trim().replace(/^0[xX]/, '');
  if (!/^[0-9a-fA-F]+$/.test(hex)) throw new Error('VAULT_GROUP_PUBKEY must be valid hex');
  if (hex.length === 66) {
    const prefix = hex.slice(0, 2);
    if (prefix !== '02' && prefix !== '03') throw new Error('33-byte compressed secp256k1 public key must start with 02 or 03');
    const { px } = validateSecp256k1XOnlyPubkey('0x' + hex.slice(2));
    return { px, rawParity: prefix === '02' ? 'even' : 'odd', inputBytes: 33 };
  }
  if (hex.length === 64) {
    const { px } = validateSecp256k1XOnlyPubkey('0x' + hex);
    return { px, rawParity: 'xonly', inputBytes: 32 };
  }
  throw new Error('V4 VAULT_GROUP_PUBKEY must be 32-byte x-only or 33-byte compressed secp256k1 hex');
}
function parseSecp256k1GuardianPubkey(rawInput) {
  if (typeof rawInput !== 'string') throw new Error('V4 guardian public key must be a string');
  const raw = rawInput.trim();
  if (/^0[xX][0-9a-fA-F]{64}$/.test(raw)) return validateSecp256k1XOnlyPubkey(raw).px;
  if (/^0[xX]/.test(raw)) throw new Error('V4 guardian hex public key must be 32 bytes (64 hex chars)');
  if (/^[0-9a-fA-F]{64}$/.test(raw)) return validateSecp256k1XOnlyPubkey('0x' + raw).px;
  if (/^(0|[1-9][0-9]*)$/.test(raw)) return validateSecp256k1XOnlyPubkey(raw).px;
  throw new Error('V4 guardian public key must be 32-byte x-only hex or canonical decimal uint256');
}
function normalizeLegacyVault(value, tron = false) {
  if (typeof value !== 'string' || !value.trim()) throw new Error('VAULT_LEGACY_VAULT is required for V4 (explicit zero address for genesis)');
  if (tron) {
    if (!value.startsWith('T') || !TronWeb.isAddress(value) || TronWeb.address.fromHex(TronWeb.address.toHex(value)) !== value) {
      throw new Error('V4 TRON VAULT_LEGACY_VAULT must be a canonical Base58 TRON address');
    }
    return value;
  }
  if (!/^0x[0-9a-fA-F]{40}$/.test(value)) throw new Error('V4 EVM VAULT_LEGACY_VAULT must be a 0x-prefixed 20-byte address');
  return ethers.getAddress(value);
}
function guardianV4FromOptions(env = process.env, argv = process.argv) {
  const hasValue = value => value !== undefined && value !== null && String(value).trim() !== '';
  const envPx = hasValue(env.VAULT_GUARDIAN_PX) ? parseSecp256k1GuardianPubkey(env.VAULT_GUARDIAN_PX) : null;
  const i = Array.isArray(argv) ? argv.indexOf('--frost-config') : -1;
  const filename = hasValue(env.VAULT_FROST_CONFIG) ? String(env.VAULT_FROST_CONFIG).trim() : (i >= 0 && hasValue(argv[i + 1]) ? String(argv[i + 1]).trim() : null);
  let cfgPx = null, btcPx = null;
  if (filename) {
    const config = JSON.parse(fs.readFileSync(path.resolve(filename), 'utf8'));
    const rawAccountSecp = config.guardian?.accountSecp256k1PublicKey;
    if (hasValue(rawAccountSecp)) {
      if (typeof rawAccountSecp !== 'string' || !/^(?:0[xX])?[0-9a-fA-F]{64}$/.test(rawAccountSecp.trim())) {
        throw new Error('guardian.accountSecp256k1PublicKey must be a canonical 32-byte (64 hex) secp256k1 x-only public key');
      }
      cfgPx = validateSecp256k1XOnlyPubkey('0x' + rawAccountSecp.trim().replace(/^0[xX]/, '')).px;
    }
    const rawBtc = config.guardian?.btcPublicKey;
    if (hasValue(rawBtc) && typeof rawBtc === 'string') {
      const btcHex = rawBtc.trim().replace(/^0[xX]/, '');
      if (/^[0-9a-fA-F]{64}$/.test(btcHex)) btcPx = BigInt('0x' + btcHex);
      else if (/^(?:02|03)[0-9a-fA-F]{64}$/.test(btcHex)) btcPx = BigInt('0x' + btcHex.slice(2));
    }
  }
  if (envPx !== null && cfgPx !== null && envPx !== cfgPx) throw new Error('VAULT_GUARDIAN_PX conflicts with guardian.accountSecp256k1PublicKey');
  const guardianPx = envPx !== null ? envPx : cfgPx;
  if (guardianPx === null) throw new Error('V4 requires VAULT_GUARDIAN_PX or guardian.accountSecp256k1PublicKey in --frost-config / VAULT_FROST_CONFIG');
  if (btcPx !== null && btcPx === guardianPx) throw new Error('V4 guardian secp256k1 public key must differ from guardian.btcPublicKey');
  return { guardianPx };
}
function guardianFromConfig(env=process.env, protocol=3) {
 const p = authorityProtocol(protocol);
 if (p === 4) return guardianV4FromOptions(env);
 if (env.VAULT_GUARDIAN_PX !== undefined && env.VAULT_GUARDIAN_PX !== null && String(env.VAULT_GUARDIAN_PX).trim() !== '') {
  throw new Error('VAULT_GUARDIAN_PX is only valid for V4');
 }
 const i=process.argv.indexOf('--frost-config');
 const filename=env.VAULT_FROST_CONFIG || (i>=0?process.argv[i+1]:null);
 if (!filename) throw new Error('supply --frost-config or VAULT_FROST_CONFIG; guardian public key is read only from that configuration');
 const config=JSON.parse(fs.readFileSync(path.resolve(filename),'utf8'));
 const raw=config.guardian?.accountPublicKey?.replace(/^0x/,'');
 if(typeof raw!=='string'||!/^[0-9a-fA-F]{128}$/.test(raw))throw new Error('guardian.accountPublicKey must be a nonempty 64-byte BN128 public key');
 const pt=validatePubkey('0x'+raw.slice(0,64),'0x'+raw.slice(64));
 if(pt.rawPy!==pt.py)throw new Error('guardian.accountPublicKey must use canonical BN128 encoding');
 return {guardianPx:pt.px,guardianPy:pt.py};
}
function safeArtifactPath(value, directory = false) {
  const absolute = path.resolve(value), stat = fs.lstatSync(absolute);
  const same = text => process.platform === 'win32' ? text.toLowerCase() : text;
  if (stat.isSymbolicLink() || (directory ? !stat.isDirectory() : !stat.isFile() || stat.nlink !== 1 || stat.size > 64 * 1024 * 1024) || same(fs.realpathSync(absolute)) !== same(absolute)) throw new Error('unsafe Vault artifacts path');
  return absolute;
}
function resolveVaultArtifactsDirectory(value) { return safeArtifactPath(value, true); }
function vaultArtifactStore(directory) {
  const root = resolveVaultArtifactsDirectory(directory);
  const store = new (require('hardhat/internal/artifacts').Artifacts)(root), allowed = new Set();
  return { artifacts: {
    readArtifact: async name => {
      const version = contractProtocol(name);
      const source = version === 4 ? 'SchnorrVaultV4.sol' : 'SchnorrVaultV3.sol';
      const filename = safeArtifactPath(path.join(root, 'contracts', source, name + '.json'));
      const debugFile = safeArtifactPath(filename.replace(/\.json$/, '.dbg.json'));
      const debug = JSON.parse(fs.readFileSync(debugFile, 'utf8'));
      if (typeof debug.buildInfo !== 'string') throw new Error('invalid Vault artifact build-info reference');
      const build = path.resolve(path.dirname(filename), debug.buildInfo), relative = path.relative(root, build);
      if (path.isAbsolute(relative) || relative.startsWith('..')) throw new Error('Vault build-info escapes artifacts');
      safeArtifactPath(build);
      const artifact = await store.readArtifact(name);
      if (artifact.sourceName !== `contracts/${source}` || artifact.contractName !== name) throw new Error('Vault artifact factory/source mismatch');
      allowed.add(`${artifact.sourceName}:${name}`);
      return artifact;
    },
    getBuildInfo: async name => {
      if (!allowed.has(name)) throw new Error('unvalidated Vault artifact build-info');
      return store.getBuildInfo(name);
    },
  } };
}
function authorityProtocol(value) {
  if (value === undefined || value === 3 || value === '3') return 3;
  if (value === 4 || value === '4') return 4;
  throw new Error('VAULT_AUTHORITY_PROTOCOL must be 3 or 4');
}
function vaultContractName(protocol, tron = false) { return `SchnorrExample${tron ? 'Tron' : ''}V${authorityProtocol(protocol)}`; }
function contractProtocol(name) {
  if (name === 'SchnorrExampleV3' || name === 'SchnorrExampleTronV3') return 3;
  if (name === 'SchnorrExampleV4' || name === 'SchnorrExampleTronV4') return 4;
  throw new Error('unsupported dual-authority Vault contract');
}
function isTronContract(name) { contractProtocol(name); return name.includes('Tron'); }
function validateVaultCapabilities(protocol, actualProtocol, limit) {
  const p = authorityProtocol(protocol);
  if (BigInt(actualProtocol) !== BigInt(p) || BigInt(limit) !== 8n) throw new Error(`deployed Vault authority protocol/capabilities differ from V${p}`);
}
const FIELD = 21888242871839275222246405745257275088696311157297823662689037894645226208583n;
function uint64(value, name, positive = false) {
  if (typeof value === 'number' && !Number.isSafeInteger(value)) throw new Error(`${name} cannot be an unsafe JavaScript number`);
  const raw = String(value === undefined ? '' : value);
  if (!/^(0|[1-9][0-9]*)$/.test(raw) || BigInt(raw) >= 1n << 64n || (positive && BigInt(raw) === 0n)) throw new Error(`${name} must be a ${positive ? 'nonzero ' : ''}decimal uint64`);
  return BigInt(raw);
}
function validatePubkey(pxInput, pyInput) {
  const px = BigInt(pxInput), rawPy = BigInt(pyInput);
  if (px < 0n || rawPy < 0n || px >= FIELD || rawPy >= FIELD || (px === 0n && rawPy === 0n) || rawPy * rawPy % FIELD !== (px * px % FIELD * px + 3n) % FIELD) throw new Error('VAULT public key must be a non-infinity BN128 curve point');
  return { px, rawPy, py: rawPy > FIELD / 2n ? FIELD - rawPy : rawPy };
}
function tokenHex(value) {
  if (typeof value === 'string' && (value.startsWith('T') || /^41[0-9a-fA-F]{40}$/.test(value))) value = `0x${TronWeb.address.toHex(value).slice(2)}`;
  return ethers.getAddress(value).toLowerCase();
}
function validateVaultABI(abi, protocol = 3) {
  const p = authorityProtocol(protocol);
  let iface;
  try { iface = new ethers.Interface(abi); } catch (_) { throw new Error('invalid unified Vault ABI'); }
  for (const signature of (p === 4 ? REQUIRED_WITHDRAW_ABI_V4 : REQUIRED_WITHDRAW_ABI)) {
    const fragment = iface.getFunction(signature);
    if (!fragment || fragment.format('sighash') !== signature) throw new Error(`unified Vault ABI is missing ${signature}`);
  }
  for (const fragment of iface.fragments) {
    if (fragment.type === 'function' && REMOVED_WITHDRAW_ABI_NAMES.has(fragment.name)) {
      throw new Error(`unified Vault ABI still exposes removed ${fragment.name}`);
    }
  }
  return true;
}
async function loadVaultArtifact(hre, contractName) {
  const protocol = contractProtocol(contractName);
  const artifact = await hre.artifacts.readArtifact(contractName);
  const expectedSource = protocol === 4 ? 'contracts/SchnorrVaultV4.sol' : 'contracts/SchnorrVaultV3.sol';
  if (artifact.sourceName !== expectedSource) throw new Error(`V${protocol} Vault artifact has unexpected source`);
  const info = await hre.artifacts.getBuildInfo(`${artifact.sourceName}:${contractName}`);
  if (!info) throw new Error('missing compiler build info; compile before deployment');
  const compiled = info.output.contracts[artifact.sourceName][contractName];
  if (artifact.bytecode !== `0x${compiled.evm.bytecode.object}` || artifact.deployedBytecode !== `0x${compiled.evm.deployedBytecode.object}` || !isDeepStrictEqual(artifact.abi, compiled.abi)) throw new Error('Vault artifact differs from its compiler build info');
  const refs = compiled.evm.deployedBytecode.immutableReferences;
  const names = {};
  function visit(node) {
    if (!node || typeof node !== 'object') return;
    if (node.nodeType === 'VariableDeclaration' && node.mutability === 'immutable' && Object.hasOwn(refs, String(node.id))) names[String(node.id)] = node.name;
    for (const value of Object.values(node)) {
      if (Array.isArray(value)) value.forEach(visit);
      else if (value && typeof value === 'object') visit(value);
    }
  }
  for (const source of Object.values(info.output.sources)) visit(source.ast);
  const tron = isTronContract(contractName);
  const types = protocol === 4
    ? (tron ? ['uint256', 'uint256', 'uint256', 'uint256', 'address', 'address'] : ['uint256', 'uint256', 'uint256', 'uint256', 'address'])
    : (tron ? ['uint256', 'uint256', 'uint256', 'uint256', 'uint256', 'uint256', 'address'] : ['uint256', 'uint256', 'uint256', 'uint256', 'uint256', 'uint256']);
  const ctor = artifact.abi.find(item => item.type === 'constructor');
  if (!ctor || !isDeepStrictEqual(ctor.inputs.map(item => item.type), types)) throw new Error('artifact is not the unified Vault constructor ABI');
  validateVaultABI(artifact.abi, protocol);
  const result = { contract: contractName, abi: artifact.abi, bytecode: artifact.bytecode, deployedBytecode: artifact.deployedBytecode,
    runtimeTemplate: artifact.deployedBytecode, immutableReferences: refs, immutableNames: names,
    compilerVersion: info.solcVersion, compilerSettings: info.input.settings, creationCodeHash: ethers.keccak256(artifact.bytecode) };
  if (protocol === 4) expectedVaultRuntime(result, 1n, ethers.ZeroAddress, { guardianPx: 1n, legacyVault: ethers.ZeroAddress });
  else expectedVaultRuntime(result, 1n, ethers.ZeroAddress);
  return result;
}
function expectedVaultRuntime(artifact, dexChainId, nonstandardToken = ethers.ZeroAddress, extra = {}) {
  const domain = uint64(dexChainId, 'VAULT_DEX_CHAIN_ID', true);
  const protocol = contractProtocol(artifact.contract);
  const tron = isTronContract(artifact.contract);
  const expectedNames = protocol === 4
    ? (tron ? ['G', 'dexChainId', 'legacyVault', 'nonstandardToken'] : ['G', 'dexChainId', 'legacyVault'])
    : (tron ? ['dexChainId', 'nonstandardToken'] : ['dexChainId']);
  const refs = artifact.immutableReferences || {}, names = artifact.immutableNames || {};
  if (!isDeepStrictEqual(Object.values(names).sort(), expectedNames) || !isDeepStrictEqual(Object.keys(refs).sort(), Object.keys(names).sort())) throw new Error('unified Vault immutable names differ from expected fields');
  const code = ethers.getBytes(artifact.runtimeTemplate);
  const occupied = new Set();
  const words = { dexChainId: ethers.getBytes(ethers.zeroPadValue(ethers.toBeHex(domain), 32)), nonstandardToken: ethers.getBytes(ethers.zeroPadValue(tokenHex(nonstandardToken), 32)) };
  if (protocol === 4) {
    const opts = extra || {};
    const guardianPx = validateSecp256k1XOnlyPubkey(opts.guardianPx).px;
    if (typeof opts.legacyVault !== 'string' || !opts.legacyVault.trim()) throw new Error('V4 expectedVaultRuntime requires legacyVault');
    words.G = ethers.getBytes(ethers.zeroPadValue(ethers.toBeHex(guardianPx), 32));
    words.legacyVault = ethers.getBytes(ethers.zeroPadValue(tokenHex(opts.legacyVault), 32));
  }
  for (const [id, ranges] of Object.entries(refs)) {
    if (!Array.isArray(ranges) || ranges.length === 0) throw new Error('missing unified Vault immutable references');
    for (const { start, length } of ranges) {
      if (!Number.isSafeInteger(start) || start < 0 || length !== 32 || start + length > code.length) throw new Error('invalid unified Vault immutable slot');
      for (let i = start; i < start + length; i++) {
        if (occupied.has(i) || code[i] !== 0) throw new Error('overlapping or nonzero unified Vault immutable slot');
        occupied.add(i);
      }
      code.set(words[names[id]], start);
    }
  }
  return ethers.hexlify(code);
}
function resolveVaultOutput(env, network, chainId, dexChainId, vaultId) {
  if (!/^[a-zA-Z0-9-]+$/.test(network)) throw new Error('invalid deployment network name');
  const directory = path.resolve(env.VAULT_DEPLOYMENTS_DIR || path.join(__dirname, '../vault-deployments'));
  return path.resolve(env.VAULT_OUTPUT || path.join(directory, `${network}-${chainId}-${dexChainId}-${vaultId}.json`));
}
function vaultIdentity(options, artifact) {
  const protocol = authorityProtocol(options.authorityProtocol);
  if (contractProtocol(artifact.contract) !== protocol) throw new Error('Vault artifact authority protocol differs from requested protocol');
  const tron = isTronContract(artifact.contract);
  if (protocol === 4) {
    if (options.py !== undefined || options.rawPy !== undefined || options.guardianPy !== undefined) {
      throw new Error('V4 Vault identity must not include BN128 Y coordinates');
    }
    const initialEpoch = uint64(options.epoch, 'V4 VAULT_EPOCH', true);
    const point = validateSecp256k1XOnlyPubkey(options.px);
    const guardian = validateSecp256k1XOnlyPubkey(options.guardianPx);
    if (guardian.px === point.px) throw new Error('guardian key must be distinct from operator');
    const legacyVault = normalizeLegacyVault(options.legacyVault, tron);
    const result = { schemaVersion: 1, network: options.network, chainId: uint64(options.chainId, 'VAULT_CHAIN_ID', true).toString(),
      vaultId: uint64(options.vaultId, 'VAULT_ID').toString(), initialEpoch: initialEpoch.toString(),
      dexChainId: uint64(options.dexChainId, 'VAULT_DEX_CHAIN_ID', true).toString(), contract: artifact.contract,
      px: point.px.toString(), guardianPx: guardian.px.toString(), legacyVault, protocol: WITHDRAW_PROTOCOL_V4, depositProtocol: DEPOSIT_PROTOCOL,
      authorityProtocol: 4, compilerVersion: artifact.compilerVersion, compilerSettings: artifact.compilerSettings, creationCodeHash: artifact.creationCodeHash };
    if (tron) result.nonstandardToken = TronWeb.address.fromHex(`41${tokenHex(options.nonstandardToken).slice(2)}`);
    expectedVaultRuntime(artifact, options.dexChainId, options.nonstandardToken, { guardianPx: guardian.px, legacyVault });
    return result;
  }
  if (protocol === 3) uint64(options.epoch, 'V3 VAULT_EPOCH', true);
  const point = validatePubkey(options.px, options.rawPy);
  const guardian=validatePubkey(options.guardianPx,options.guardianPy);
  if(guardian.rawPy!==guardian.py||guardian.px===point.px&&guardian.py===point.py)throw new Error("guardian key must be canonical and distinct from operator");
  if (BigInt(options.py) !== point.py) throw new Error('canonical Vault public key differs from raw key');
  const result = { schemaVersion: 1, network: options.network, chainId: uint64(options.chainId, 'VAULT_CHAIN_ID', true).toString(),
    vaultId: uint64(options.vaultId, 'VAULT_ID').toString(), initialEpoch: uint64(options.epoch, 'VAULT_EPOCH').toString(),
    dexChainId: uint64(options.dexChainId, 'VAULT_DEX_CHAIN_ID', true).toString(), contract: artifact.contract,
    px: point.px.toString(), py: point.py.toString(), rawPy: point.rawPy.toString(), guardianPx:guardian.px.toString(),guardianPy:guardian.py.toString(), protocol: WITHDRAW_PROTOCOL, depositProtocol: DEPOSIT_PROTOCOL,
    compilerVersion: artifact.compilerVersion, compilerSettings: artifact.compilerSettings, creationCodeHash: artifact.creationCodeHash };
  if (protocol === 3) result.authorityProtocol = 3;
  if (tron) result.nonstandardToken = TronWeb.address.fromHex(`41${tokenHex(options.nonstandardToken).slice(2)}`);
  expectedVaultRuntime(artifact, options.dexChainId, options.nonstandardToken);
  return result;
}
function canonicalTxHash(hash, identity) {
  const tron = isTronContract(identity.contract);
  if (typeof hash !== 'string' || !(tron ? /^[0-9a-f]{64}$/ : /^0x[0-9a-f]{64}$/).test(hash) || /^0+$/.test(hash.replace(/^0x/, ''))) throw new Error('invalid canonical deployment transaction hash');
  return hash;
}
function deploymentBlockNumber(value, name) {
  if (!Number.isSafeInteger(value) || value <= 0) throw new Error(`${name} must be a positive safe block number`);
  return value;
}
function validateDetails(details, identity) {
  canonicalTxHash(details.txHash, identity);
  for (const field of ['address', 'deployer']) {
    const value = details[field];
    if (isTronContract(identity.contract)) {
      if (!TronWeb.isAddress(value) || TronWeb.address.fromHex(TronWeb.address.toHex(value)) !== value || tokenHex(value) === ethers.ZeroAddress) throw new Error(`invalid deployment ${field}`);
    } else if (typeof value !== 'string' || ethers.getAddress(value) === ethers.ZeroAddress) throw new Error(`invalid deployment ${field}`);
  }
}
function loadVaultJournal(output, expected) {
  if (!fs.existsSync(output)) return null;
  const stat = fs.lstatSync(output);
  if (!stat.isFile() || stat.isSymbolicLink() || stat.size > 1024 * 1024) throw new Error('unsafe deployment journal');
  const saved = JSON.parse(fs.readFileSync(output, 'utf8'));
  if (authorityProtocol(saved.authorityProtocol) !== contractProtocol(expected.contract)) throw new Error('deployment journal conflicts with authorityProtocol');
  if (contractProtocol(expected.contract) === 4) {
    for (const forbidden of ['py', 'rawPy', 'guardianPy']) {
      if (Object.hasOwn(saved, forbidden)) throw new Error(`V4 deployment journal must not contain ${forbidden}`);
    }
  }
  if (!['pending', 'verified'].includes(saved.status)) throw new Error('invalid deployment journal status');
  for (const [key, value] of Object.entries(expected)) if (!isDeepStrictEqual(saved[key], value)) throw new Error(`deployment journal conflicts with ${key}`);
  validateDetails(saved, expected);
  if (saved.searchFromBlock !== undefined) deploymentBlockNumber(saved.searchFromBlock, 'pending searchFromBlock');
  if (saved.status === 'verified' && (!/^0x[0-9a-f]{64}$/.test(saved.runtimeCodeHash || '') || !Number.isSafeInteger(saved.blockNumber) || saved.blockNumber <= 0)) throw new Error('incomplete verified deployment journal');
  return saved;
}
function writeExclusive(output, value) {
  fs.mkdirSync(path.dirname(output), { recursive: true });
  const fd = fs.openSync(output, 'wx', 0o600);
  try { fs.writeFileSync(fd, JSON.stringify(value, null, 2) + '\n'); fs.fsyncSync(fd); } finally { fs.closeSync(fd); }
}
function writeVaultPending(output, identity, details) {
  validateDetails(details, identity);
  const pending = { ...identity, status: 'pending', txHash: details.txHash, address: details.address, deployer: details.deployer };
  if (details.searchFromBlock !== undefined) pending.searchFromBlock = deploymentBlockNumber(details.searchFromBlock, 'pending searchFromBlock');
  writeExclusive(output, pending);
  return pending;
}
function writeVaultVerified(output, identity, details, existing) {
  validateDetails(details, identity);
  if (!/^0x[0-9a-f]{64}$/.test(details.runtimeCodeHash || '') || !Number.isSafeInteger(details.blockNumber) || details.blockNumber <= 0) throw new Error('incomplete verified deployment result');
  const result = { ...identity, status: 'verified' };
  for (const key of ['txHash', 'address', 'deployer', 'runtimeCodeHash', 'blockNumber', 'deployedAt', 'minimumEnergy']) if (details[key] !== undefined) result[key] = details[key];
  if (!existing) { writeExclusive(output, result); return result; }
  let temp;
  try {
                                                                              
                                                                            
                                                                                      
    if (!isDeepStrictEqual(loadVaultJournal(output, identity), existing)) throw new Error('deployment journal changed during verification');
    if (existing.txHash !== details.txHash || tokenHex(existing.address) !== tokenHex(details.address) || tokenHex(existing.deployer) !== tokenHex(details.deployer)) throw new Error('verified deployment differs from pending transaction');
    temp = output + '.verified-' + process.pid + '-' + Date.now();
    writeExclusive(temp, result);
    fs.renameSync(temp, output);
    return result;
  } finally {
    if (temp && fs.existsSync(temp)) fs.unlinkSync(temp);
  }
}

function ensureSafeArtifactDir(directory) {
  if (!fs.existsSync(directory)) { ensureSafeArtifactDir(path.dirname(directory)); fs.mkdirSync(directory); }
  safeArtifactPath(directory, true);
}
function readArtifactJSON(filename) {
  safeArtifactPath(filename);
  const stat = fs.lstatSync(path.resolve(filename));
  if (stat.size === 0 || stat.size > 32 * 1024 * 1024) throw new Error('invalid public JSON size');
  return JSON.parse(fs.readFileSync(filename, 'utf8').replace(/^\uFEFF/, ''));
}
function saveFrozenJSON(filename, value) {
  ensureSafeArtifactDir(path.dirname(filename));
  if (fs.existsSync(filename)) {
    if (!isDeepStrictEqual(readArtifactJSON(filename), value)) throw new Error(`frozen material differs; refusing overwrite: ${filename}`);
  } else fs.writeFileSync(filename, JSON.stringify(value, null, 2) + '\n', { flag: 'wx' });
}
function captureArtifacts(source, destination, names = ['SchnorrExampleV3', 'SchnorrExampleTronV3']) {
  safeArtifactPath(source, true);
  const frozenFiles = new Set();
  for (const name of names) {
    const protocol = contractProtocol(name);
    const relative = path.join('contracts', protocol === 4 ? 'SchnorrVaultV4.sol' : 'SchnorrVaultV3.sol', name + '.json');
    const debugRelative = relative.replace(/\.json$/, '.dbg.json');
    const artifact = readArtifactJSON(path.join(source, relative)), debug = readArtifactJSON(path.join(source, debugRelative));
    const build = path.resolve(source, path.dirname(relative), debug.buildInfo);
    const buildRelative = path.relative(path.resolve(source), build);
    if (path.isAbsolute(buildRelative) || buildRelative.startsWith('..')) throw new Error('build-info escapes artifacts');
    const info = readArtifactJSON(build);
    const compiled = info.output?.contracts?.[artifact.sourceName]?.[name];
    if (artifact.contractName !== name || artifact._format !== 'hh-sol-artifact-1' ||
        artifact.bytecode !== '0x' + compiled?.evm?.bytecode?.object || artifact.deployedBytecode !== '0x' + compiled?.evm?.deployedBytecode?.object) throw new Error('artifact/build-info mismatch');
    for (const item of [relative, debugRelative, buildRelative]) frozenFiles.add(item);
    saveFrozenJSON(path.join(destination, relative), artifact);
    saveFrozenJSON(path.join(destination, debugRelative), debug);
    saveFrozenJSON(path.join(destination, buildRelative), info);
  }
  const same = value => process.platform === 'win32' ? path.resolve(value).toLowerCase() : path.resolve(value);
  if (same(source) === same(destination)) {
    const visit = relative => {
      for (const entry of fs.readdirSync(path.join(destination, relative), { withFileTypes: true })) {
        const child = path.join(relative, entry.name);
        if (entry.isDirectory()) {
          safeArtifactPath(path.join(destination, child), true);
          if (![...frozenFiles].some(file => file.startsWith(child + path.sep))) throw new Error('unexpected file in frozen artifacts');
          visit(child);
        } else {
          safeArtifactPath(path.join(destination, child));
          if (!frozenFiles.has(child)) throw new Error('unexpected file in frozen artifacts');
        }
      }
    };
    visit('');
  }
}

module.exports = { guardianFromConfig, guardianV4FromOptions, validateSecp256k1XOnlyPubkey, parseSecp256k1GroupPubkey, parseSecp256k1GuardianPubkey, normalizeLegacyVault,
  resolveVaultArtifactsDirectory, vaultArtifactStore, captureArtifacts, authorityProtocol, vaultContractName, contractProtocol, isTronContract, validateVaultCapabilities,
  DEPOSIT_PROTOCOL, WITHDRAW_PROTOCOL, WITHDRAW_PROTOCOL_V4, HANDOVER_PROTOCOL_V4, SECP256K1_P, SECP256K1_N, SECP256K1_GX, REQUIRED_WITHDRAW_ABI_V4,
  validateVaultABI, uint64, validatePubkey, tokenHex, loadVaultArtifact, expectedVaultRuntime, deploymentBlockNumber,
  resolveVaultOutput, vaultIdentity, canonicalTxHash, loadVaultJournal, writeVaultPending, writeVaultVerified };
