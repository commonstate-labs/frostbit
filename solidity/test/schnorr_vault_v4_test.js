const { expect } = require('chai');
const { ethers } = require('hardhat');
const v3 = require('./helpers/schnorr');

                                                                                         
const SECP256K1_P = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2Fn;
const SECP256K1_N = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141n;
const SECP256K1_GX = 0x79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798n;

const V4_WITHDRAW_DOMAIN = ethers.id('DEX_VAULT_MIXED_WITHDRAW_BATCH_V4');
const V4_HANDOVER_DOMAIN = ethers.id('DEX_VAULT_AUTHORITY_HANDOVER_V4');
const V3_WORST_CASE_GAS_BASELINE = 11308123n;
const EIP7825_GATE_80PCT = 13421772n;

const OP_SECRET_1 = 0x11112222333344445555666677778888n;
const GUARDIAN_SECRET_V4 = 0x99998888777766665555444433332222n;
const coder = ethers.AbiCoder.defaultAbiCoder();

function modPow(base, exp, mod) {
  let result = 1n;
  let b = ((base % mod) + mod) % mod;
  let e = exp;
  while (e > 0n) {
    if (e & 1n) result = (result * b) % mod;
    b = (b * b) % mod;
    e >>= 1n;
  }
  return result;
}

function findNonCurveX(start = 5n) {
  const exp = (SECP256K1_P - 1n) / 2n;
  for (let x = start; x < start + 100n; x++) {
    const rhs = (modPow(x, 3n, SECP256K1_P) + 7n) % SECP256K1_P;
    if (modPow(rhs, exp, SECP256K1_P) === SECP256K1_P - 1n) return x;
  }
  throw new Error('未能找到非曲线点 x');
}

function scalarHex(k) {
  const norm = ((k % SECP256K1_N) + SECP256K1_N) % SECP256K1_N;
  if (norm === 0n) throw new Error('零标量');
  return '0x' + norm.toString(16).padStart(64, '0');
}

function secpPoint(secret) {
  const pub = ethers.SigningKey.computePublicKey(scalarHex(secret), false);
  const x = BigInt('0x' + pub.slice(4, 68));
  const y = BigInt('0x' + pub.slice(68, 132));
  return { x, y, addr: ethers.computeAddress(pub), isEvenY: (y & 1n) === 0n };
}

function evenKey(secret) {
  const pt = secpPoint(secret);
  const norm = ((secret % SECP256K1_N) + SECP256K1_N) % SECP256K1_N;
  return { px: pt.x, d: pt.isEvenY ? norm : SECP256K1_N - norm, origIsEvenY: pt.isEvenY };
}

function signV4(digest, secret, nonce = 17n) {
  const { px, d } = evenKey(secret);
  const r = secpPoint(nonce);
  const e = BigInt(ethers.solidityPackedKeccak256(['address', 'uint256', 'bytes32'], [r.addr, px, digest])) % SECP256K1_N;
  const s = (nonce + e * d) % SECP256K1_N;
  if (e === 0n || s === 0n) throw new Error('退化 nonce');
  return { e, s, r, px, ep: (e * px) % SECP256K1_N };
}

function epochSecretV4(epoch) {
  return OP_SECRET_1 + BigInt(epoch - 1) * 131n;
}

function v4BatchDigest(batch) {
  return ethers.keccak256(coder.encode([v3.BATCH_TYPE], [batch]));
}

function v4BatchSig(batch, secret = OP_SECRET_1, nonce = 17n) {
  const { e, s } = signV4(v4BatchDigest(batch), secret, nonce);
  return { e, s };
}

function v4GuardianSig(batch, nonce = 7919n) {
  return v4BatchSig(batch, GUARDIAN_SECRET_V4, nonce);
}

async function v4Batch(vault, to, overrides = {}) {
  return v3.batch(vault, to, { domain: V4_WITHDRAW_DOMAIN, ...overrides });
}

async function v4CertDigest(vault, c, scope = {}) {
  return ethers.keccak256(coder.encode(
    ['bytes32', 'uint256', 'uint256', 'address', 'uint256', 'uint256', 'uint256', 'uint256'],
    [
      scope.domain ?? V4_HANDOVER_DOMAIN,
      scope.dexChainId ?? await vault.dexChainId(),
      scope.chainId ?? (await ethers.provider.getNetwork()).chainId,
      scope.vault ?? await vault.getAddress(),
      c.fromEpoch,
      c.toEpoch,
      c.newPx,
      c.frozenNextBatchSeq,
    ],
  ));
}

async function v4Certificate(vault, from, cutoff, scope = {}) {
  const nextPx = scope.newPx ?? evenKey(epochSecretV4(from + 1)).px;
  const c = {
    fromEpoch: BigInt(from),
    toEpoch: BigInt(from + 1),
    newPx: nextPx,
    frozenNextBatchSeq: cutoff ?? await vault.nextBatchSeq(),
  };
  const digest = await v4CertDigest(vault, c, scope);
  const op = signV4(digest, scope.opSecret ?? epochSecretV4(from), BigInt(101 + from));
  const g = signV4(digest, scope.guardianSecret ?? GUARDIAN_SECRET_V4, BigInt(7919 + from));
  return { ...c, e: op.e, s: op.s, guardianE: g.e, guardianS: g.s };
}

async function v4Certificates(vault, count, cutoff = 1n, first = 1) {
  const list = [];
  for (let i = first; i < first + count; i++) list.push(await v4Certificate(vault, i, cutoff));
  return list;
}

async function deploy(name, ...args) {
  const Factory = await ethers.getContractFactory(name);
  const contract = await Factory.deploy(...args);
  await contract.waitForDeployment();
  return contract;
}

function sortAddresses(addrs) {
  return [...addrs].sort((a, b) => (BigInt(a) < BigInt(b) ? -1 : BigInt(a) > BigInt(b) ? 1 : 0));
}

function calcFee(gross) {
  return gross / 10000n + (gross % 10000n !== 0n ? 1n : 0n);
}

describe('SchnorrVaultV4 合约核心密码学、原子扫尾与 Gas 验收 (local EVM)', function () {
  let owner, broadcaster, recipient;
  let vault;
  const opPx = evenKey(OP_SECRET_1).px;
  const gPx = evenKey(GUARDIAN_SECRET_V4).px;

  beforeEach(async function () {
    [owner, broadcaster, recipient] = await ethers.getSigners();
    vault = await deploy('SchnorrExampleV4', opPx, gPx, 1n, 51025n, ethers.ZeroAddress);
    await owner.sendTransaction({ to: await vault.getAddress(), value: ethers.parseEther('10') });
  });

  describe('1. 密码学库 SchnorrSecp256k1EVM 与构造边界', function () {
    it('暴露正确的 V4 常量并拒绝非法构造参数（零值/超界/G/非曲线/P==G/自引用 legacyVault）', async function () {
      expect(await vault.AUTHORITY_PROTOCOL()).to.equal(4n);
      expect(await vault.MAX_WITHDRAWALS_PER_BATCH()).to.equal(64n);
      expect(await vault.MAX_HANDOVERS_PER_CALL()).to.equal(8n);
      expect(await vault.TOKEN_CALL_GAS()).to.equal(100000n);
      expect(await vault.NATIVE_CALL_GAS()).to.equal(50000n);
      expect(await vault.TOKEN_ATTEMPT_GAS()).to.equal(125000n);
      expect(await vault.WITHDRAW_DOMAIN()).to.equal(V4_WITHDRAW_DOMAIN);
      expect(await vault.HANDOVER_DOMAIN()).to.equal(V4_HANDOVER_DOMAIN);
      expect(await vault.P()).to.equal(opPx);
      expect(await vault.G()).to.equal(gPx);

      const Factory = await ethers.getContractFactory('SchnorrExampleV4');
      const nonCurveX = findNonCurveX();

      for (const badPx of [0n, SECP256K1_N, SECP256K1_N + 1n, SECP256K1_GX, nonCurveX]) {
        await expect(Factory.deploy(badPx, gPx, 1n, 51025n, ethers.ZeroAddress))
          .to.be.revertedWith('Vault: invalid public key');
        await expect(Factory.deploy(opPx, badPx, 1n, 51025n, ethers.ZeroAddress))
          .to.be.revertedWith('Vault: invalid guardian key');
      }
      await expect(Factory.deploy(opPx, opPx, 1n, 51025n, ethers.ZeroAddress))
        .to.be.revertedWith('Vault: operator equals guardian');
      await expect(Factory.deploy(opPx, gPx, 0n, 51025n, ethers.ZeroAddress))
        .to.be.revertedWith('Vault: invalid epoch');
      await expect(Factory.deploy(opPx, gPx, (1n << 64n), 51025n, ethers.ZeroAddress))
        .to.be.revertedWith('Vault: invalid epoch');
      await expect(Factory.deploy(opPx, gPx, 1n, 0n, ethers.ZeroAddress))
        .to.be.revertedWith('Vault: invalid DEX chain');
      await expect(Factory.deploy(opPx, gPx, 1n, (1n << 64n), ethers.ZeroAddress))
        .to.be.revertedWith('Vault: invalid DEX chain');

                                                                                                              
      const nextNonce = await ethers.provider.getTransactionCount(owner.address);
      const predictedSelf = ethers.getCreateAddress({ from: owner.address, nonce: nextNonce });
      await expect(Factory.deploy(opPx, gPx, 1n, 51025n, predictedSelf))
        .to.be.revertedWith('Vault: invalid legacy vault');
    });

    it('完整覆盖奇/偶 P.y、奇/偶 R.y 以及 ep > N/2 与 ep <= N/2 验签', async function () {
      const digest = ethers.id('v4-crypto-parity-and-high-s');

                                                                 
      let evenSecret, oddSecret;
      for (let k = 2n; k < 200n && (!evenSecret || !oddSecret); k++) {
        const pt = secpPoint(k);
        if (pt.x !== SECP256K1_GX && pt.x < SECP256K1_N) {
          if (pt.isEvenY && !evenSecret) evenSecret = k;
          if (!pt.isEvenY && !oddSecret) oddSecret = k;
        }
      }
      expect(evenKey(evenSecret).origIsEvenY).to.equal(true);
      expect(evenKey(oddSecret).origIsEvenY).to.equal(false);

                                                                                                                  
      for (const secret of [evenSecret, oddSecret]) {
        const sig = signV4(digest, secret, 37n);
        expect(await vault.verifySignature(sig.px, sig.e, sig.s, digest)).to.equal(true);
      }
      const oddPt = secpPoint(oddSecret);
      const rPt = secpPoint(37n);
      const unnormE = BigInt(ethers.solidityPackedKeccak256(['address', 'uint256', 'bytes32'], [rPt.addr, oddPt.x, digest])) % SECP256K1_N;
      const unnormS = (37n + unnormE * oddSecret) % SECP256K1_N;
      expect(await vault.verifySignature(oddPt.x, unnormE, unnormS, digest)).to.equal(false);

                                                                         
      const halfN = SECP256K1_N / 2n;
      let rEvenSig, rOddSig, epHighSig, epLowSig;
      for (let nonce = 2n; nonce < 200n; nonce++) {
        const sig = signV4(digest, OP_SECRET_1, nonce);
        if (sig.r.isEvenY && !rEvenSig) rEvenSig = sig;
        if (!sig.r.isEvenY && !rOddSig) rOddSig = sig;
        if (sig.ep > halfN && !epHighSig) epHighSig = sig;
        if (sig.ep <= halfN && !epLowSig) epLowSig = sig;
        if (rEvenSig && rOddSig && epHighSig && epLowSig) break;
      }
      expect(rEvenSig.r.isEvenY).to.equal(true);
      expect(rOddSig.r.isEvenY).to.equal(false);
      expect(epHighSig.ep > halfN).to.equal(true);
      expect(epLowSig.ep <= halfN).to.equal(true);

      for (const sig of [rEvenSig, rOddSig, epHighSig, epLowSig]) {
        expect(await vault.verifySignature(opPx, sig.e, sig.s, digest)).to.equal(true);
      }

                                                                                                                         
      for (const [idx, wantHigh] of [[1, true], [2, false]]) {
        const b = await v4Batch(vault, recipient.address, {
          items: [v3.item(recipient.address, { requestId: ethers.id(`ep-half-${idx}`) })],
        });
        const d = v4BatchDigest(b);
        let opSig, gSig;
        for (let n = 2n; n < 200n && (!opSig || !gSig); n++) {
          const s1 = signV4(d, OP_SECRET_1, n);
          const s2 = signV4(d, GUARDIAN_SECRET_V4, n + 500n);
          if ((s1.ep > halfN) === wantHigh && !opSig) opSig = s1;
          if ((s2.ep > halfN) === wantHigh && !gSig) gSig = s2;
        }
        expect(opSig.ep > halfN).to.equal(wantHigh);
        expect(gSig.ep > halfN).to.equal(wantHigh);
        await vault.connect(broadcaster).withdrawBatch(b, { e: opSig.e, s: opSig.s }, { e: gSig.e, s: gSig.s });
        expect(await vault.consumed(ethers.id(`ep-half-${idx}`))).to.equal(true);
      }
    });

    it('拒绝所有非法输入、边界值与延展性攻击，并在换届时拒绝 newPx == G', async function () {
      const digest = ethers.id('v4-negative-verify');
      const good = signV4(digest, OP_SECRET_1, 41n);
      const nonCurveX = findNonCurveX();

                     
      for (const badPx of [0n, SECP256K1_N, SECP256K1_GX, nonCurveX]) {
        expect(await vault.verifySignature(badPx, good.e, good.s, digest)).to.equal(false);
      }
                     
      for (const [badE, badS] of [
        [0n, good.s],
        [SECP256K1_N, good.s],
        [good.e, 0n],
        [good.e, SECP256K1_N],
      ]) {
        expect(await vault.verifySignature(opPx, badE, badS, digest)).to.equal(false);
      }
                                              
      expect(await vault.verifySignature(opPx, good.e, SECP256K1_N - good.s, digest)).to.equal(false);
      expect(await vault.verifySignature(opPx, SECP256K1_N - good.e, good.s, digest)).to.equal(false);
      expect(await vault.verifySignature(opPx, SECP256K1_N - good.e, SECP256K1_N - good.s, digest)).to.equal(false);
      expect(await vault.verifySignature(opPx, good.e, good.s, ethers.id('tampered'))).to.equal(false);
      expect(await vault.verifySignature(gPx, good.e, good.s, digest)).to.equal(false);

                                                                                                
      const eqGuardianCert = await v4Certificate(vault, 1, 1n, { newPx: gPx });
      await expect(vault.catchUpAuthority([eqGuardianCert]))
        .to.be.revertedWith('Vault: operator equals guardian');
      expect(await vault.P()).to.equal(opPx);
      expect(await vault.authorityNonce()).to.equal(1n);
    });
  });

  describe('2. 零信任原子无损扫尾 receiveSweepFromLegacyVault (INV-P0-09)', function () {
    it('端到端 EVM：真实 SchnorrExampleV3 -> SchnorrExampleV4 原子无损归集 ETH + ERC20 + NoReturnToken（不发 Deposited）', async function () {
      const legacy = await deploy('SchnorrExampleV3', ...await v3.point(v3.SECRET_A), ...await v3.guardianPoint(), 1n, 51025n);
      const legacyAddr = await legacy.getAddress();
      const targetV4 = await deploy('SchnorrExampleV4', opPx, gPx, 1n, 51025n, legacyAddr);
      const v4Addr = await targetV4.getAddress();

      const erc20 = await deploy('StandardToken');
      const noRet = await deploy('NoReturnToken');
      const erc20Addr = await erc20.getAddress();
      const noRetAddr = await noRet.getAddress();

      const ethGross = ethers.parseEther('3.14159');
      const erc20Gross = 25000001n;
      const noRetGross = 1000000000000000007n;

      await owner.sendTransaction({ to: legacyAddr, value: ethGross });
      await erc20.mint(legacyAddr, erc20Gross);
      await noRet.mint(legacyAddr, noRetGross);

      const rewardTokens = sortAddresses([ethers.ZeroAddress, erc20Addr, noRetAddr]);
      const idxMap = new Map(rewardTokens.map((t, i) => [t.toLowerCase(), BigInt(i)]));
      const sweepBatch = await v3.batch(legacy, v4Addr, {
        rewardTokens,
        items: [
          v3.item(v4Addr, { requestId: ethers.id('sweep-eth'), token: ethers.ZeroAddress, grossAmount: ethGross, rewardIndex: idxMap.get(ethers.ZeroAddress) }),
          v3.item(v4Addr, { requestId: ethers.id('sweep-erc20'), token: erc20Addr, grossAmount: erc20Gross, rewardIndex: idxMap.get(erc20Addr.toLowerCase()) }),
          v3.item(v4Addr, { requestId: ethers.id('sweep-noret'), token: noRetAddr, grossAmount: noRetGross, rewardIndex: idxMap.get(noRetAddr.toLowerCase()) }),
        ],
      });
      const legacyCalldata = legacy.interface.encodeFunctionData('withdrawBatch', [
        sweepBatch,
        await v3.batchSignature(sweepBatch, v3.SECRET_A),
        await v3.guardianSignature(sweepBatch),
      ]);

      const tx = await targetV4.connect(broadcaster).receiveSweepFromLegacyVault(legacyCalldata, rewardTokens);
      const receipt = await tx.wait();

                                                               
      expect(await ethers.provider.getBalance(legacyAddr)).to.equal(0n);
      expect(await erc20.balanceOf(legacyAddr)).to.equal(0n);
      expect(await noRet.balanceOf(legacyAddr)).to.equal(0n);
      for (const tok of rewardTokens) {
        expect(await legacy.claimableReward(tok, v4Addr)).to.equal(0n);
      }

                                                                           
      expect(await ethers.provider.getBalance(v4Addr)).to.equal(ethGross);
      expect(await erc20.balanceOf(v4Addr)).to.equal(erc20Gross);
      expect(await noRet.balanceOf(v4Addr)).to.equal(noRetGross);

                                                                                      
      const grossByTok = new Map([
        [ethers.ZeroAddress, ethGross],
        [erc20Addr.toLowerCase(), erc20Gross],
        [noRetAddr.toLowerCase(), noRetGross],
      ]);
      const parsedLogs = receipt.logs
        .filter(l => l.address.toLowerCase() === v4Addr.toLowerCase())
        .map(l => { try { return targetV4.interface.parseLog(l); } catch (_) { return null; } })
        .filter(Boolean);
      const sweepLogs = parsedLogs.filter(l => l.name === 'LegacySweepReceived');
      const depositLogs = parsedLogs.filter(l => l.name === 'Deposited');
      expect(depositLogs.length).to.equal(0);
      expect(sweepLogs.length).to.equal(3);
      for (let i = 0; i < rewardTokens.length; i++) {
        const tok = rewardTokens[i];
        const gross = grossByTok.get(tok.toLowerCase());
        const fee = calcFee(gross);
        const net = gross - fee;
        expect(sweepLogs[i].args.legacyVault).to.equal(legacyAddr);
        expect(sweepLogs[i].args.token).to.equal(tok);
        expect(sweepLogs[i].args.grossAmount).to.equal(gross);
        expect(sweepLogs[i].args.netAmount).to.equal(net);
        expect(sweepLogs[i].args.rewardAmount).to.equal(fee);
      }

                                                                   
      const depositTopic = targetV4.interface.getEvent('Deposited').topicHash;
      expect(receipt.logs.filter(l => l.topics[0] === depositTopic).length).to.equal(0);

                                                                                                    
      const extraEth = 500001n;
      await owner.sendTransaction({ to: legacyAddr, value: extraEth });
      const nextKeyV3 = await v3.point(v3.SECRET_B);
      const handoverV3 = await v3.dualHandover(legacy, nextKeyV3, 2n);
      const secondBatch = await v3.batch(legacy, v4Addr, {
        epoch: 2n,
        items: [v3.item(v4Addr, { requestId: ethers.id('sweep-after-handover'), grossAmount: extraEth })],
      });
      const handoverCalldata = legacy.interface.encodeFunctionData('withdrawBatchWithHandovers', [
        secondBatch,
        await v3.batchSignature(secondBatch, v3.SECRET_B),
        await v3.guardianSignature(secondBatch),
        [handoverV3],
      ]);
      await expect(targetV4.receiveSweepFromLegacyVault(handoverCalldata, [ethers.ZeroAddress]))
        .to.emit(targetV4, 'LegacySweepReceived')
        .withArgs(legacyAddr, ethers.ZeroAddress, extraEth, extraEth - calcFee(extraEth), calcFee(extraEth));
      expect(await ethers.provider.getBalance(legacyAddr)).to.equal(0n);
      expect(await ethers.provider.getBalance(v4Addr)).to.equal(ethGross + extraEth);
    });

    it('端到端 TRON：真实 SchnorrExampleTronV3 -> SchnorrExampleTronV4 原子无损归集 ETH + ERC20 + false-return USDT', async function () {
      const tronUsdt = await deploy('FalseReturnToken', 0n);
      const erc20 = await deploy('StandardToken');
      const usdtAddr = await tronUsdt.getAddress();
      const erc20Addr = await erc20.getAddress();

      const legacyTron = await deploy(
        'SchnorrExampleTronV3',
        ...await v3.point(v3.SECRET_A),
        ...await v3.guardianPoint(),
        1n,
        51025n,
        usdtAddr,
      );
      const legacyAddr = await legacyTron.getAddress();
      const tronV4 = await deploy('SchnorrExampleTronV4', opPx, gPx, 1n, 51025n, legacyAddr, usdtAddr);
      const tronV4Addr = await tronV4.getAddress();

      const trxGross = 123456789n;
      const erc20Gross = 987654321n;
      const usdtGross = 555555555n;
      await owner.sendTransaction({ to: legacyAddr, value: trxGross });
      await erc20.mint(legacyAddr, erc20Gross);
      await tronUsdt.mint(legacyAddr, usdtGross);

      const rewardTokens = sortAddresses([ethers.ZeroAddress, erc20Addr, usdtAddr]);
      const idxMap = new Map(rewardTokens.map((t, i) => [t.toLowerCase(), BigInt(i)]));
      const sweepBatch = await v3.batch(legacyTron, tronV4Addr, {
        rewardTokens,
        items: [
          v3.item(tronV4Addr, { requestId: ethers.id('tron-sweep-trx'), token: ethers.ZeroAddress, grossAmount: trxGross, rewardIndex: idxMap.get(ethers.ZeroAddress) }),
          v3.item(tronV4Addr, { requestId: ethers.id('tron-sweep-erc20'), token: erc20Addr, grossAmount: erc20Gross, rewardIndex: idxMap.get(erc20Addr.toLowerCase()) }),
          v3.item(tronV4Addr, { requestId: ethers.id('tron-sweep-usdt'), token: usdtAddr, grossAmount: usdtGross, rewardIndex: idxMap.get(usdtAddr.toLowerCase()) }),
        ],
      });
      const legacyCalldata = legacyTron.interface.encodeFunctionData('withdrawBatch', [
        sweepBatch,
        await v3.batchSignature(sweepBatch, v3.SECRET_A),
        await v3.guardianSignature(sweepBatch),
      ]);

      const receipt = await (await tronV4.connect(broadcaster).receiveSweepFromLegacyVault(legacyCalldata, rewardTokens)).wait();
      expect(await ethers.provider.getBalance(legacyAddr)).to.equal(0n);
      expect(await erc20.balanceOf(legacyAddr)).to.equal(0n);
      expect(await tronUsdt.balanceOf(legacyAddr)).to.equal(0n);
      expect(await ethers.provider.getBalance(tronV4Addr)).to.equal(trxGross);
      expect(await erc20.balanceOf(tronV4Addr)).to.equal(erc20Gross);
      expect(await tronUsdt.balanceOf(tronV4Addr)).to.equal(usdtGross);
      const depositTopic = tronV4.interface.getEvent('Deposited').topicHash;
      expect(receipt.logs.filter(l => l.topics[0] === depositTopic).length).to.equal(0);

                                                                                                   
      const userOut = await v4Batch(tronV4, recipient.address, {
        token: usdtAddr,
        items: [v3.item(recipient.address, { requestId: ethers.id('tron-v4-out'), token: usdtAddr, grossAmount: 10001n })],
      });
      await expect(tronV4.connect(broadcaster).withdrawBatch(userOut, v4BatchSig(userOut), v4GuardianSig(userOut)))
        .to.emit(tronV4, 'WithdrawalAttempted')
        .withArgs(ethers.id('tron-v4-out'), recipient.address, usdtAddr, 10001n, 2n, 9999n, true);
      expect(await tronUsdt.balanceOf(recipient.address)).to.equal(9999n);
      await tronV4.connect(broadcaster).claimReward(usdtAddr, broadcaster.address);
      expect(await tronUsdt.balanceOf(broadcaster.address)).to.equal(2n);
    });

    it('负向测试：拒绝非白名单 selector、无 legacyVault、未排序/重复 rewardTokens、重入攻击与 1 wei 粉尘', async function () {
      const legacy = await deploy('SchnorrExampleV3', ...await v3.point(v3.SECRET_A), ...await v3.guardianPoint(), 1n, 51025n);
      const legacyAddr = await legacy.getAddress();
      const targetV4 = await deploy('SchnorrExampleV4', opPx, gPx, 1n, 51025n, legacyAddr);
      const v4Addr = await targetV4.getAddress();

                                                            
      await expect(vault.receiveSweepFromLegacyVault('0x12345678', [ethers.ZeroAddress]))
        .to.be.revertedWith('Vault: no legacy vault');
      const eoaLegacyV4 = await deploy('SchnorrExampleV4', opPx, gPx, 1n, 51025n, recipient.address);
      await expect(eoaLegacyV4.receiveSweepFromLegacyVault('0x12345678', [ethers.ZeroAddress]))
        .to.be.revertedWith('Vault: no legacy vault');

                                                                                                     
      await expect(targetV4.receiveSweepFromLegacyVault('0x123456', [ethers.ZeroAddress]))
        .to.be.revertedWith('Vault: invalid legacy calldata');
      for (const badCalldata of [
        legacy.interface.encodeFunctionData('claimReward', [ethers.ZeroAddress, v4Addr]),
        legacy.interface.encodeFunctionData('catchUpAuthority', [[]]),
        legacy.interface.encodeFunctionData('depositNative', ['0x1111111111111111111111111111111111111111']),
      ]) {
        await expect(targetV4.receiveSweepFromLegacyVault(badCalldata, [ethers.ZeroAddress]))
          .to.be.revertedWith('Vault: disallowed legacy selector');
      }

                                                          
      const dummyWithdraw = legacy.interface.encodeFunctionData('withdrawBatch', [
        await v3.batch(legacy, v4Addr),
        [1n, 2n, 3n],
        [1n, 2n, 3n],
      ]);
      const tokA = await (await deploy('StandardToken')).getAddress();
      const tokB = await (await deploy('StandardToken')).getAddress();
      const [low, high] = sortAddresses([tokA, tokB]);
      await expect(targetV4.receiveSweepFromLegacyVault(dummyWithdraw, []))
        .to.be.revertedWith('Vault: invalid reward tokens');
      await expect(targetV4.receiveSweepFromLegacyVault(dummyWithdraw, [high, low]))
        .to.be.revertedWith('Vault: reward tokens not sorted');
      await expect(targetV4.receiveSweepFromLegacyVault(dummyWithdraw, [low, low]))
        .to.be.revertedWith('Vault: reward tokens not sorted');
      const tooManyTokens = Array.from({ length: 65 }, (_, i) => ethers.getAddress(`0x${(i + 1).toString(16).padStart(40, '0')}`));
      await expect(targetV4.receiveSweepFromLegacyVault(dummyWithdraw, tooManyTokens))
        .to.be.revertedWith('Vault: invalid reward tokens');

                                                                        
      await owner.sendTransaction({ to: legacyAddr, value: 1n });
      const dustBatch = await v3.batch(legacy, v4Addr, {
        items: [v3.item(v4Addr, { requestId: ethers.id('dust-1wei'), grossAmount: 1n })],
      });
      const dustCalldata = legacy.interface.encodeFunctionData('withdrawBatch', [
        dustBatch,
        await v3.batchSignature(dustBatch, v3.SECRET_A),
        await v3.guardianSignature(dustBatch),
      ]);
      await expect(targetV4.receiveSweepFromLegacyVault(dustCalldata, [ethers.ZeroAddress]))
        .to.be.revertedWith('Vault: invalid payment');
      expect(await ethers.provider.getBalance(legacyAddr)).to.equal(1n);
      expect(await ethers.provider.getBalance(v4Addr)).to.equal(0n);

                                                                                                                                                                        
      const reentToken = await deploy('ReentrantToken');
      const reentAddr = await reentToken.getAddress();
      await reentToken.mint(legacyAddr, 50000n);
      await owner.sendTransaction({ to: v4Addr, value: 5000n });
      const nestedV4Batch = await v4Batch(targetV4, recipient.address, {
        items: [v3.item(recipient.address, { requestId: ethers.id('reent-nested-v4'), grossAmount: 1001n })],
      });
      const nestedV4Call = targetV4.interface.encodeFunctionData('withdrawBatch', [
        nestedV4Batch,
        v4BatchSig(nestedV4Batch),
        v4GuardianSig(nestedV4Batch),
      ]);
      await reentToken.configure(v4Addr, nestedV4Call);

      const reentBatch = await v3.batch(legacy, v4Addr, {
        token: reentAddr,
        items: [v3.item(v4Addr, { requestId: ethers.id('reent-sweep'), token: reentAddr, grossAmount: 50000n })],
      });
      const reentCalldata = legacy.interface.encodeFunctionData('withdrawBatch', [
        reentBatch,
        await v3.batchSignature(reentBatch, v3.SECRET_A),
        await v3.guardianSignature(reentBatch),
      ]);

      await targetV4.receiveSweepFromLegacyVault(reentCalldata, [reentAddr]);
      expect(await reentToken.callbackSucceeded()).to.equal(false);
      expect(await targetV4.consumed(ethers.id('reent-nested-v4'))).to.equal(false);
      expect(await reentToken.balanceOf(legacyAddr)).to.equal(0n);
      expect(await reentToken.balanceOf(v4Addr)).to.equal(50000n);

                                                                                              
      await targetV4.withdrawBatch(nestedV4Batch, v4BatchSig(nestedV4Batch), v4GuardianSig(nestedV4Batch));
      expect(await targetV4.consumed(ethers.id('reent-nested-v4'))).to.equal(true);

                                                                                                                          
      await owner.sendTransaction({ to: legacyAddr, value: 10000n });
      const seqBefore = await legacy.nextBatchSeq();
      const v4BalBefore = await ethers.provider.getBalance(v4Addr);
      const mismatchBatch = await v3.batch(legacy, v4Addr, {
        items: [v3.item(v4Addr, { requestId: ethers.id('mismatch-reward-tok'), grossAmount: 10000n })],
      });
      const mismatchCalldata = legacy.interface.encodeFunctionData('withdrawBatch', [
        mismatchBatch,
        await v3.batchSignature(mismatchBatch, v3.SECRET_A),
        await v3.guardianSignature(mismatchBatch),
      ]);
      await expect(targetV4.receiveSweepFromLegacyVault(mismatchCalldata, [low]))
        .to.be.revertedWith('Vault: no reward');
      expect(await legacy.nextBatchSeq()).to.equal(seqBefore);
      expect(await ethers.provider.getBalance(legacyAddr)).to.equal(10001n);
      expect(await ethers.provider.getBalance(v4Addr)).to.equal(v4BalBefore);
    });
  });

  describe('3. V4 连续交接、业务安全边界与 returnbomb 防护', function () {
    it('支持 7/8 代连续双签交接、拒绝 9 代并支持分段 catchUpAuthority 与 cutoff 约束', async function () {
      for (const count of [7, 8, 9]) {
        const local = await deploy('SchnorrExampleV4', opPx, gPx, 1n, 51025n, ethers.ZeroAddress);
        await owner.sendTransaction({ to: await local.getAddress(), value: ethers.parseEther('1') });
        const certs = await v4Certificates(local, count, 1n, 1);
        const b = await v4Batch(local, recipient.address, { epoch: BigInt(count + 1) });
        const opSig = v4BatchSig(b, epochSecretV4(count + 1));
        const gSig = v4GuardianSig(b);
        if (count > 8) {
          await expect(local.connect(broadcaster).withdrawBatchWithHandovers(b, opSig, gSig, certs))
            .to.be.revertedWith('Vault: too many handovers');
          expect(await local.authorityNonce()).to.equal(1n);
          expect(await local.nextBatchSeq()).to.equal(1n);
          continue;
        }
        const before = await ethers.provider.getBalance(recipient.address);
        const receipt = await (await local.connect(broadcaster).withdrawBatchWithHandovers(b, opSig, gSig, certs)).wait();
        console.log(`    [V4 gas] withdrawBatchWithHandovers proofs=${count} (1 native) gas=${receipt.gasUsed}`);
        expect(await local.authorityNonce()).to.equal(BigInt(count + 1));
        expect(await local.P()).to.equal(evenKey(epochSecretV4(count + 1)).px);
        expect(await local.nextBatchSeq()).to.equal(2n);
        expect(await ethers.provider.getBalance(recipient.address) - before).to.equal(1000n);
      }

                                                                                
      const certs9 = await v4Certificates(vault, 9, 1n, 1);
      const catchupReceipt = await (await vault.connect(broadcaster).catchUpAuthority(certs9.slice(0, 8))).wait();
      console.log(`    [V4 gas] catchUpAuthority proofs=8 gas=${catchupReceipt.gasUsed}`);
      expect(await vault.authorityNonce()).to.equal(9n);
      expect(await vault.nextBatchSeq()).to.equal(1n);

                                          
      await vault.catchUpAuthority(certs9.slice(0, 2));
      const tampered = certs9.slice(0, 2).map(c => ({ ...c }));
      tampered[0].frozenNextBatchSeq = 2n;
      await expect(vault.catchUpAuthority(tampered)).to.be.revertedWith('Vault: conflicting certificate');

                                                                
      const b10 = await v4Batch(vault, recipient.address, { epoch: 10n });
      await vault.connect(broadcaster).withdrawBatchWithHandovers(b10, v4BatchSig(b10, epochSecretV4(10)), v4GuardianSig(b10), certs9.slice(8));
      expect(await vault.authorityNonce()).to.equal(10n);
      expect(await vault.nextBatchSeq()).to.equal(2n);

                                                                       
      const cert11 = await v4Certificate(vault, 10, 3n);
      await expect(vault.catchUpAuthority([cert11])).to.be.revertedWith('Vault: pending old batches');
      const b10Second = await v4Batch(vault, recipient.address, {
        epoch: 10n,
        items: [v3.item(recipient.address, { requestId: ethers.id('before-cutoff') })],
      });
      await vault.withdrawBatch(b10Second, v4BatchSig(b10Second, epochSecretV4(10)), v4GuardianSig(b10Second));
      await vault.catchUpAuthority([cert11]);
      expect(await vault.authorityNonce()).to.equal(11n);
    });

    it('精确执行 ceil(gross/10000) 费率（含 MaxUint256 无溢出）、存款事件兼容与重入拦截', async function () {
                                                              
      const token = await deploy('DepositTokenMock');
      const tokenAddr = await token.getAddress();
      await token.mint(owner.address, 5000n);
      await token.approve(await vault.getAddress(), 5000n);
      const dexReceiver = '0x1111111111111111111111111111111111111111';
      await expect(vault.depositNative(dexReceiver, { value: 1234n }))
        .to.emit(vault, 'Deposited').withArgs(51025n, await vault.getAddress(), ethers.ZeroAddress, dexReceiver, 1234n);
      await expect(vault.depositToken(tokenAddr, 5000n, dexReceiver))
        .to.emit(vault, 'Deposited').withArgs(51025n, await vault.getAddress(), tokenAddr, dexReceiver, 5000n);

                                         
      const gross = [2n, 9999n, 10000n, 10001n, ethers.MaxUint256];
      const expected = gross.map(calcFee);
      const feeBatch = await v4Batch(vault, recipient.address, {
        items: gross.map((grossAmount, i) => v3.item(recipient.address, { requestId: ethers.id(`v4-fee-${i}`), grossAmount })),
      });
      const receipt = await (await vault.withdrawBatch(feeBatch, v4BatchSig(feeBatch), v4GuardianSig(feeBatch))).wait();
      const attempts = receipt.logs
        .map(l => { try { return vault.interface.parseLog(l); } catch (_) { return null; } })
        .filter(l => l?.name === 'WithdrawalAttempted');
      expect(attempts.map(l => l.args.fee)).to.deep.equal(expected);
      expect(await vault.claimableReward(ethers.ZeroAddress, owner.address)).to.equal(expected.reduce((a, b) => a + b, 0n));

                                                  
      const reent = await deploy('ReentrantToken');
      const reentAddr = await reent.getAddress();
      await reent.mint(await vault.getAddress(), 10000n);
      const nested = await v4Batch(vault, recipient.address, {
        token: reentAddr,
        items: [v3.item(recipient.address, { requestId: ethers.id('v4-nested'), token: reentAddr })],
      });
      await reent.configure(
        await vault.getAddress(),
        vault.interface.encodeFunctionData('withdrawBatch', [nested, v4BatchSig(nested), v4GuardianSig(nested)]),
      );
      const outer = await v4Batch(vault, recipient.address, {
        token: reentAddr,
        items: [v3.item(recipient.address, { requestId: ethers.id('v4-outer'), token: reentAddr })],
      });
      await vault.withdrawBatch(outer, v4BatchSig(outer), v4GuardianSig(outer));
      expect(await reent.callbackSucceeded()).to.equal(false);
      expect(await reent.balanceOf(recipient.address)).to.equal(1000n);
      expect(await vault.consumed(ethers.id('v4-outer'))).to.equal(true);
      expect(await vault.consumed(ethers.id('v4-nested'))).to.equal(false);
    });

    it('原生币 return/revert returnbomb 防护：零拷贝内联汇编限制 gas 增量 < 2000', async function () {
      const returnBomb = await deploy('NativeReturnBombReceiver', false);
      const revertBomb = await deploy('NativeReturnBombReceiver', true);
      const returnBurner = await deploy('NativeGasBurnerReceiver', false);
      const revertBurner = await deploy('NativeGasBurnerReceiver', true);
      const returnBombAddr = await returnBomb.getAddress();
      const revertBombAddr = await revertBomb.getAddress();

      const mixed = await v4Batch(vault, recipient.address, {
        items: [
          v3.item(returnBombAddr, { requestId: ethers.id('v4-ret-bomb') }),
          v3.item(revertBombAddr, { requestId: ethers.id('v4-rev-bomb') }),
          v3.item(recipient.address, { requestId: ethers.id('v4-after-bombs') }),
        ],
      });
      const before = await ethers.provider.getBalance(recipient.address);
      await expect(vault.connect(broadcaster).withdrawBatch(mixed, v4BatchSig(mixed), v4GuardianSig(mixed)))
        .to.emit(vault, 'WithdrawalAttempted').withArgs(ethers.id('v4-ret-bomb'), returnBombAddr, ethers.ZeroAddress, 1001n, 1n, 1000n, true)
        .and.to.emit(vault, 'WithdrawalAttempted').withArgs(ethers.id('v4-rev-bomb'), revertBombAddr, ethers.ZeroAddress, 1001n, 1n, 1000n, false)
        .and.to.emit(vault, 'WithdrawalAttempted').withArgs(ethers.id('v4-after-bombs'), recipient.address, ethers.ZeroAddress, 1001n, 1n, 1000n, true);
      expect(await ethers.provider.getBalance(returnBombAddr)).to.equal(1000n);
      expect(await ethers.provider.getBalance(revertBombAddr)).to.equal(0n);
      expect(await ethers.provider.getBalance(recipient.address) - before).to.equal(1000n);

      await expect(vault.connect(broadcaster).claimReward(ethers.ZeroAddress, revertBombAddr, { gasLimit: 120000n }))
        .to.be.revertedWith('Vault: reward transfer failed');
      const claimBombR = await (await vault.connect(broadcaster).claimReward(ethers.ZeroAddress, returnBombAddr)).wait();
      const seedBatch = await v4Batch(vault, recipient.address, { items: [v3.item(recipient.address, { requestId: ethers.id('v4-seed') })] });
      await vault.connect(broadcaster).withdrawBatch(seedBatch, v4BatchSig(seedBatch), v4GuardianSig(seedBatch));
      const claimBurnerR = await (await vault.connect(broadcaster).claimReward(ethers.ZeroAddress, await returnBurner.getAddress())).wait();
      const claimDelta = claimBombR.gasUsed > claimBurnerR.gasUsed ? claimBombR.gasUsed - claimBurnerR.gasUsed : claimBurnerR.gasUsed - claimBombR.gasUsed;
      console.log(`    [V4 gas] claimReward returnBomb=${claimBombR.gasUsed}, gasBurner=${claimBurnerR.gasUsed}, delta=${claimDelta}`);
      expect(claimDelta).to.be.lessThan(2000n);

      const b1 = await v4Batch(vault, recipient.address, { items: [v3.item(revertBombAddr, { requestId: ethers.id('v4-cmp-bomb') })] });
      const r1 = await (await vault.connect(owner).withdrawBatch(b1, v4BatchSig(b1), v4GuardianSig(b1))).wait();
      const b2 = await v4Batch(vault, recipient.address, { items: [v3.item(await revertBurner.getAddress(), { requestId: ethers.id('v4-cmp-burner') })] });
      const r2 = await (await vault.connect(broadcaster).withdrawBatch(b2, v4BatchSig(b2), v4GuardianSig(b2))).wait();
      const batchDelta = r1.gasUsed > r2.gasUsed ? r1.gasUsed - r2.gasUsed : r2.gasUsed - r1.gasUsed;
      console.log(`    [V4 gas] single native revertBomb=${r1.gasUsed}, revertBurner=${r2.gasUsed}, delta=${batchDelta}`);
      expect(batchDelta).to.be.lessThan(2000n);
    });

    it('校验交接域隔离、链断链/原子回滚、恶意代币隔离、跨纪元防重放与 TRON 短付拒绝', async function () {
                                   
      const goodCert = await v4Certificate(vault, 1, 1n);
      expect(await vault.handoverDigest(goodCert)).to.equal(await v4CertDigest(vault, goodCert));
      for (const scope of [
        { domain: ethers.id('DEX_VAULT_AUTHORITY_HANDOVER_V3') },
        { dexChainId: 51026n },
        { chainId: 1n },
        { vault: recipient.address },
      ]) {
        await expect(vault.catchUpAuthority([await v4Certificate(vault, 1, 1n, scope)]))
          .to.be.revertedWith('Vault: invalid pubupdate signature');
      }

                                                                     
      const certs3 = await v4Certificates(vault, 3, 1n, 1);
      await expect(vault.catchUpAuthority(certs3.slice(1))).to.be.revertedWith('Vault: missing prior handover');
      await expect(vault.catchUpAuthority([certs3[0], certs3[2]])).to.be.revertedWith('Vault: broken handover chain');
      await expect(vault.catchUpAuthority([{ ...certs3[0], toEpoch: 3n }])).to.be.revertedWith('Vault: nonconsecutive handover');
      const badSecond = certs3.slice(0, 2).map(c => ({ ...c }));
      badSecond[1].s = (badSecond[1].s % (SECP256K1_N - 2n)) + 1n;
      await expect(vault.catchUpAuthority(badSecond)).to.be.revertedWith('Vault: invalid pubupdate signature');
      expect(await vault.authorityNonce()).to.equal(1n);
      expect(await vault.appliedCertificateDigest(2n)).to.equal(ethers.ZeroHash);

                                                               
      for (const [name, args] of [
        ['FalseReturnToken', [0n]],
        ['MalformedReturnToken', []],
        ['RevertingToken', []],
        ['HugeReturnToken', []],
        ['GasBurnerToken', []],
      ]) {
        const tok = await deploy(name, ...args);
        const tokAddr = await tok.getAddress();
        if (tok.mint) await tok.mint(await vault.getAddress(), 5000n);
        const rid = ethers.id(`v4-mal-${name}`);
        const b = await v4Batch(vault, recipient.address, { token: tokAddr, items: [v3.item(recipient.address, { requestId: rid, token: tokAddr })] });
        await expect(vault.withdrawBatch(b, v4BatchSig(b), v4GuardianSig(b)))
          .to.emit(vault, 'WithdrawalAttempted').withArgs(rid, recipient.address, tokAddr, 1001n, 1n, 1000n, false);
        expect(await vault.consumed(rid)).to.equal(true);
      }
      const dupBatch = await v4Batch(vault, recipient.address, { items: [v3.item(recipient.address), v3.item(recipient.address)] });
      await expect(vault.withdrawBatch(dupBatch, v4BatchSig(dupBatch), v4GuardianSig(dupBatch)))
        .to.be.revertedWith('Vault: duplicate request');
      const tooMany = await v4Batch(vault, recipient.address, {
        items: Array.from({ length: 65 }, (_, i) => v3.item(recipient.address, { requestId: ethers.id(`v4-65-${i}`) })),
      });
      await expect(vault.withdrawBatch(tooMany, { e: 1n, s: 1n }, { e: 1n, s: 1n }))
        .to.be.revertedWith('Vault: invalid batch size');

                                                           
      const usedRid = ethers.id('v4-mal-RevertingToken');
      const c2 = await v4Certificate(vault, 1, await vault.nextBatchSeq());
      await vault.catchUpAuthority([c2]);
      const replayBatch = await v4Batch(vault, recipient.address, { epoch: 2n, items: [v3.item(recipient.address, { requestId: usedRid })] });
      await expect(vault.withdrawBatch(replayBatch, v4BatchSig(replayBatch, epochSecretV4(2)), v4GuardianSig(replayBatch)))
        .to.be.revertedWith('Vault: already consumed');

                                                                                                               
      const shortTok = await deploy('FalseReturnToken', 1n);
      const shortAddr = await shortTok.getAddress();
      const tronShort = await deploy('SchnorrExampleTronV4', opPx, gPx, 1n, 51025n, ethers.ZeroAddress, shortAddr);
      await shortTok.mint(await tronShort.getAddress(), 5000n);
      const sb = await v4Batch(tronShort, recipient.address, { token: shortAddr, items: [v3.item(recipient.address, { requestId: ethers.id('tron-short'), token: shortAddr })] });
      await expect(tronShort.connect(broadcaster).withdrawBatch(sb, v4BatchSig(sb), v4GuardianSig(sb)))
        .to.emit(tronShort, 'WithdrawalAttempted').withArgs(ethers.id('tron-short'), recipient.address, shortAddr, 1001n, 1n, 1000n, false);
      expect(await shortTok.balanceOf(recipient.address)).to.equal(0n);
      await expect(tronShort.connect(broadcaster).claimReward(shortAddr, broadcaster.address))
        .to.be.revertedWith('Vault: reward transfer failed');
    });
  });

  describe('4. 最坏规模 Gas 基准对比（64 恶意回退 Token + 8 代双签交接 vs V3 11,308,123 gas）', function () {
    it('测量 64 笔不同 GasBurnerToken + 64 冷 reward + 8 代双签交接总 Gas，断言显著低于 V3 基准', async function () {
      this.timeout(120000);
      const tokenAddrs = [];
      for (let i = 0; i < 64; i++) tokenAddrs.push(await (await deploy('GasBurnerToken')).getAddress());
      const rewardTokens = sortAddresses(tokenAddrs);
      const items = rewardTokens.map((token, i) => v3.item(
        ethers.getAddress(`0x${(22000 + i).toString(16).padStart(40, '0')}`),
        { requestId: ethers.id(`v4-worst-${i}`), token, rewardIndex: BigInt(i) },
      ));
      const certs = await v4Certificates(vault, 8, 1n, 1);
      const worstBatch = await v4Batch(vault, recipient.address, { epoch: 9n, rewardTokens, items });
      const receipt = await (await vault.connect(broadcaster).withdrawBatchWithHandovers(
        worstBatch,
        v4BatchSig(worstBatch, epochSecretV4(9)),
        v4GuardianSig(worstBatch),
        certs,
        { gasLimit: 16777216n },
      )).wait();

      const saved = V3_WORST_CASE_GAS_BASELINE - receipt.gasUsed;
      console.log(
        `    [V4 gas] 64 GasBurnerToken + 64 cold rewards + 8 handovers = ${receipt.gasUsed} ` +
        `(vs V3 baseline ${V3_WORST_CASE_GAS_BASELINE}, saved=${saved} gas)`,
      );
      expect(receipt.gasUsed).to.be.lessThan(V3_WORST_CASE_GAS_BASELINE - 200000n);
      expect(receipt.gasUsed).to.be.at.most(EIP7825_GATE_80PCT);
      expect(await vault.authorityNonce()).to.equal(9n);
      expect(await vault.nextBatchSeq()).to.equal(2n);
      for (let i = 0; i < 64; i++) {
        expect(await vault.consumed(ethers.id(`v4-worst-${i}`))).to.equal(true);
        expect(await vault.claimableReward(rewardTokens[i], broadcaster.address)).to.equal(1n);
      }
    });

    it('测量单笔 withdrawBatch 与 64 笔原生币 returnbomb + 8 代双签交接 Gas 远低于 80% 门槛', async function () {
      this.timeout(120000);
      const single = await v4Batch(vault, recipient.address, {
        items: [v3.item(recipient.address, { requestId: ethers.id('v4-single-gas') })],
      });
      const singleR = await (await vault.connect(broadcaster).withdrawBatch(single, v4BatchSig(single), v4GuardianSig(single))).wait();
      console.log(`    [V4 gas] single native withdrawBatch = ${singleR.gasUsed}`);

      const receivers = [];
      for (let i = 0; i < 64; i++) receivers.push(await (await deploy('NativeReturnBombReceiver', true)).getAddress());
      const items = receivers.map((to, i) => v3.item(to, { requestId: ethers.id(`v4-bomb64-${i}`) }));
      const certs = await v4Certificates(vault, 8, 2n, 1);
      const b = await v4Batch(vault, recipient.address, { epoch: 9n, items });
      const r = await (await vault.connect(broadcaster).withdrawBatchWithHandovers(
        b, v4BatchSig(b, epochSecretV4(9)), v4GuardianSig(b), certs, { gasLimit: 16777216n },
      )).wait();
      console.log(`    [V4 gas] 64 native revert returnbombs + 8 handovers = ${r.gasUsed}`);
      expect(r.gasUsed).to.be.at.most(EIP7825_GATE_80PCT);
      expect(await vault.authorityNonce()).to.equal(9n);
    });
  });
});
