// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

import {Test} from "forge-std/Test.sol";
import {CommonBase} from "forge-std/Base.sol";
import {Vm} from "forge-std/Vm.sol";
import {StdInvariant} from "forge-std/StdInvariant.sol";
import {SchnorrVault} from "../contracts/SchnorrVault.sol";
import {SchnorrExampleV3, SchnorrExampleTronV3, SchnorrVaultV3} from "../contracts/SchnorrVaultV3.sol";
import {FormalDualCustodyFixture} from "../formal-src/DualCustodyFixture.sol";
import {FormalPayoutToken} from "../formal-src/FormalPayoutToken.sol";
import {
    FormalNativeReturnBombFactory,
    FormalReentrantNativeReceiver,
    FormalZeroReturnGasBurner,
    FormalZeroRevertGasBurner
} from "../formal-src/FormalNativeReturnBomb.sol";

contract FormalRejectingNativeReceiver {
    receive() external payable { revert("reject native transfer"); }
}

bytes32 constant FORMAL_ATTEMPT_TOPIC =
    keccak256("WithdrawalAttempted(bytes32,address,address,uint256,uint256,uint256,bool)");

                                                                                    
function formalAttemptFlags(Vm.Log[] memory logs, address vault) pure returns (bool[] memory flags) {
    uint256 count;
    for (uint256 i; i < logs.length; ++i) {
        if (logs[i].emitter == vault && logs[i].topics[0] == FORMAL_ATTEMPT_TOPIC) ++count;
    }
    flags = new bool[](count);
    count = 0;
    for (uint256 i; i < logs.length; ++i) {
        if (logs[i].emitter == vault && logs[i].topics[0] == FORMAL_ATTEMPT_TOPIC) {
            (,,, flags[count++]) = abi.decode(logs[i].data, (uint256, uint256, uint256, bool));
        }
    }
}

contract SchnorrVaultBatchHandler is CommonBase, FormalDualCustodyFixture {
    FormalRejectingNativeReceiver public immutable rejectingReceiver;
    address public immutable returnBombReceiver;
    address public immutable revertBombReceiver;
    uint256 public immutable initialVaultBalance;
    uint256 public expectedEpoch = 1;
    uint256 public expectedBatchSeq = 1;
    uint256 public successfulNet;
    uint256 public totalFees;
    uint256 public rewardsPaid;
    uint256 public returnBombPaid;
    uint256 public requestSequence;
    uint256 public handoverApplications;
    bytes32 internal lastId;
    uint256 internal lastEpoch;
    uint256 internal lastSeq;
    uint256 internal lastGross;
    address internal lastRecipient;
    bool public duplicateSpendObserved;
    bool public invalidBatchAccepted;
    bool public failedRewardClaimLostCredit;
    bool public standaloneAuthorityChangeAccepted;
    bool public unpayableTargetBlocked;
    bool public unpayableTargetReportedPaid;
    bool public returnBombUnexpectedOutcome;
    uint256 public immutable guardianX;
    uint256 public immutable guardianY;

    constructor(SchnorrExampleV3 target) {
        vault = target;
        rejectingReceiver = new FormalRejectingNativeReceiver();
        returnBombReceiver = FormalNativeReturnBombFactory.deployMaxReturnBomb();
        revertBombReceiver = FormalNativeReturnBombFactory.deployMaxRevertBomb();
        initialVaultBalance = address(target).balance;
        (guardianX, guardianY) = target.G();
    }
    receive() external payable {}

    function executeFresh(uint96 rawGross, bool rejectPayment) external {
        uint256 gross = _boundedGross(rawGross);
        if (gross == 0) return;
        address recipient = rejectPayment ? address(rejectingReceiver) : address(this);
        SchnorrVault.WithdrawalBatch memory batch = _batch(expectedEpoch, expectedBatchSeq, _nextId(), gross, recipient);
        bytes32 digest = keccak256(abi.encode(batch));
        vault.withdrawBatch(batch, _op(digest), _guard(digest));
        _accepted(batch, rejectPayment);
    }

    function executeHandoverFresh(uint96 rawGross, bool rejectPayment) external {
        uint256 gross = _boundedGross(rawGross);
        if (gross == 0 || expectedEpoch == type(uint64).max) return;
        address recipient = rejectPayment ? address(rejectingReceiver) : address(this);
        SchnorrVault.WithdrawalBatch memory batch = _batch(expectedEpoch + 1, expectedBatchSeq, _nextId(), gross, recipient);
        bytes32 digest = keccak256(abi.encode(batch));
        vault.withdrawBatchWithHandovers(batch, _op(digest), _guard(digest), _certificates(expectedEpoch, expectedEpoch + 1, expectedBatchSeq));
        expectedEpoch++; handoverApplications++;
        _accepted(batch, rejectPayment);
    }

                                                                           
                                                                                 
    function executeUnpayableTarget(uint96 rawGross, bool selfTarget) external {
        uint256 gross = _boundedGross(rawGross);
        if (gross == 0) return;
        address recipient = selfTarget ? address(vault) : address(0);
        SchnorrVault.WithdrawalBatch memory batch = _batch(expectedEpoch, expectedBatchSeq, _nextId(), gross, recipient);
        bytes32 digest = keccak256(abi.encode(batch));
        uint256 beforeBalance = address(vault).balance;
        vm.recordLogs();
        try vault.withdrawBatch(batch, _op(digest), _guard(digest)) {
            bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(vault));
            if (flags.length != 1 || flags[0] || address(vault).balance != beforeBalance) unpayableTargetReportedPaid = true;
            _accepted(batch, true);
        } catch {
            unpayableTargetBlocked = true;
        }
    }

    function executeReturnBomb(uint96 rawGross, bool revertBomb, bool withHandover) external {
        uint256 gross = _boundedGross(rawGross);
        if (gross == 0 || (withHandover && expectedEpoch == type(uint64).max)) return;
        address recipient = revertBomb ? revertBombReceiver : returnBombReceiver;
        uint256 epoch = withHandover ? expectedEpoch + 1 : expectedEpoch;
        SchnorrVault.WithdrawalBatch memory batch = _batch(epoch, expectedBatchSeq, _nextId(), gross, recipient);
        bytes32 digest = keccak256(abi.encode(batch));
        uint256 vaultBefore = address(vault).balance;
        uint256 recipientBefore = recipient.balance;
        vm.recordLogs();
        if (withHandover) {
            vault.withdrawBatchWithHandovers(
                batch, _op(digest), _guard(digest), _certificates(expectedEpoch, expectedEpoch + 1, expectedBatchSeq)
            );
            expectedEpoch++; handoverApplications++;
        } else {
            vault.withdrawBatch(batch, _op(digest), _guard(digest));
        }
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(vault));
        uint256 fee = gross / 10000 + (gross % 10000 == 0 ? 0 : 1);
        uint256 expectedDelta = revertBomb ? 0 : gross - fee;
        if (
            flags.length != 1 || flags[0] != !revertBomb ||
            recipient.balance != recipientBefore + expectedDelta ||
            address(vault).balance != vaultBefore - expectedDelta
        ) returnBombUnexpectedOutcome = true;
        if (!revertBomb) returnBombPaid += expectedDelta;
        _accepted(batch, revertBomb);
    }

    function claimRewardToReturnBomb(bool revertBomb) external {
        uint256 credit = vault.claimableReward(address(0), address(this));
        if (credit == 0) return;
        if (!revertBomb) {
            uint256 beforeBal = returnBombReceiver.balance;
            try vault.claimReward(address(0), returnBombReceiver) {
                rewardsPaid += credit; returnBombPaid += credit;
                if (returnBombReceiver.balance != beforeBal + credit || vault.claimableReward(address(0), address(this)) != 0) {
                    returnBombUnexpectedOutcome = true;
                }
            } catch {
                returnBombUnexpectedOutcome = true;
            }
            return;
        }
        try vault.claimReward(address(0), revertBombReceiver) {
            invalidBatchAccepted = true;
        } catch (bytes memory reason) {
            if (
                keccak256(reason) != keccak256(abi.encodeWithSignature("Error(string)", "Vault: reward transfer failed")) ||
                vault.claimableReward(address(0), address(this)) != credit
            ) failedRewardClaimLostCredit = true;
        }
    }

    function replayLatest() external {
        if (lastId == bytes32(0)) return;
        SchnorrVault.WithdrawalBatch memory batch = _batch(lastEpoch, lastSeq, lastId, lastGross, lastRecipient);
        bytes32 digest = keccak256(abi.encode(batch));
        try vault.withdrawBatch(batch, _op(digest), _guard(digest)) { duplicateSpendObserved = true; } catch {}
    }

    function invalidOrSingleSignatureCannotConsume(uint8 mode) external {
        SchnorrVault.WithdrawalBatch memory batch = _batch(expectedEpoch, expectedBatchSeq, _nextId(), 2, address(this));
        if (mode % 4 == 0) batch.batchSeq++;
        if (mode % 4 == 1) batch.domain = bytes32(0);
        bytes32 digest = keccak256(abi.encode(batch));
        SchnorrVault.Signature memory op = mode % 4 == 2 ? SchnorrVault.Signature(0, 0, 0) : _op(digest);
        SchnorrVault.Signature memory guard = mode % 4 == 3 ? SchnorrVault.Signature(0, 0, 0) : _guard(digest);
        try vault.withdrawBatch(batch, op, guard) { invalidBatchAccepted = true; } catch {
            if (vault.consumed(batch.items[0].requestId)) invalidBatchAccepted = true;
        }
    }

    function singlePartyCannotRotate(bool removeGuardian) external {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(expectedEpoch, expectedEpoch + 1, expectedBatchSeq);
        if (removeGuardian) certs[0].guardianS = 0; else certs[0].s = 0;
        try vault.catchUpAuthority(certs) { invalidBatchAccepted = true; } catch {}
    }

    function claimReward() external {
        uint256 amount = vault.claimableReward(address(0), address(this));
        if (amount == 0) return;
        vault.claimReward(address(0), address(this)); rewardsPaid += amount;
    }
    function failRewardClaim() external {
        uint256 credit = vault.claimableReward(address(0), address(this));
        if (credit == 0) return;
        try vault.claimReward(address(0), address(rejectingReceiver)) { invalidBatchAccepted = true; } catch {
            if (vault.claimableReward(address(0), address(this)) != credit) failedRewardClaimLostCredit = true;
        }
    }
    function standaloneChangePubCannotExist() external {
        (bool ok,) = address(vault).call(abi.encodeWithSignature("changePub(uint256,uint256,uint256,uint256,uint256,uint256)", 1, 2, expectedEpoch + 1, 1, 2, 1));
        if (ok) standaloneAuthorityChangeAccepted = true;
    }
    function _boundedGross(uint96 rawGross) internal view returns (uint256) {
        uint256 outstanding = totalFees - rewardsPaid;
        uint256 balance = address(vault).balance;
        if (balance <= outstanding + 1) return 0;
        uint256 ceiling = balance - outstanding;
        if (ceiling > 1 ether) ceiling = 1 ether;
        return 2 + uint256(rawGross) % (ceiling - 1);
    }
    function _accepted(SchnorrVault.WithdrawalBatch memory batch, bool rejected) internal {
        SchnorrVault.WithdrawalItem memory item = batch.items[0];
        uint256 fee = item.grossAmount / 10000 + (item.grossAmount % 10000 == 0 ? 0 : 1);
        if (!vault.consumed(item.requestId)) invalidBatchAccepted = true;
        if (!rejected) successfulNet += item.grossAmount - fee;
        totalFees += fee; expectedBatchSeq++;
        lastId = item.requestId; lastEpoch = batch.epoch; lastSeq = batch.batchSeq;
        lastGross = item.grossAmount; lastRecipient = item.to;
    }
    function _nextId() internal returns (bytes32) { return keccak256(abi.encode("DEX_FORMAL_DUAL", ++requestSequence)); }
}

contract SchnorrVaultBatchInvariantTest is StdInvariant, Test, FormalDualCustodyFixture {
    SchnorrVaultBatchHandler internal handler;
    function setUp() public {
        vault = _deploy(); vm.deal(address(vault), 100 ether);
        handler = new SchnorrVaultBatchHandler(vault); targetContract(address(handler));
    }
    function invariant_nativeCustodyConservedAcrossFailedAttemptsAndRewards() public view {
        assertEq(address(vault).balance + handler.successfulNet() + handler.rewardsPaid(), handler.initialVaultBalance());
    }
    function invariant_rewardCreditEqualsAcceptedFeesMinusClaims() public view {
        assertEq(vault.claimableReward(address(0), address(handler)), handler.totalFees() - handler.rewardsPaid());
    }
    function invariant_dualAuthoritySequenceAndGuardian() public view {
        assertEq(vault.authorityNonce(), handler.expectedEpoch());
        assertEq(vault.authorityNonce(), 1 + handler.handoverApplications());
        assertEq(vault.nextBatchSeq(), handler.expectedBatchSeq());
        (uint256 gx, uint256 gy) = vault.G();
        assertEq(gx, handler.guardianX()); assertEq(gy, handler.guardianY());
    }
    function invariant_unpayableTargetsNeverBlockOrPay() public view {
        assertFalse(handler.unpayableTargetBlocked()); assertFalse(handler.unpayableTargetReportedPaid());
    }
    function invariant_returnBombTargetsConservedAndIsolated() public view {
        assertFalse(handler.returnBombUnexpectedOutcome());
        assertEq(handler.returnBombReceiver().balance, handler.returnBombPaid());
        assertEq(handler.revertBombReceiver().balance, 0);
    }
    function invariant_replayInvalidInputAndClaimFailureAreStateSafe() public view {
        assertFalse(handler.duplicateSpendObserved()); assertFalse(handler.invalidBatchAccepted());
        assertFalse(handler.failedRewardClaimLostCredit()); assertFalse(handler.standaloneAuthorityChangeAccepted());
    }
}

contract SchnorrVaultBatchFormalUnitTest is Test, FormalDualCustodyFixture {
    FormalRejectingNativeReceiver internal rejecting;
    receive() external payable {}
    function setUp() public { vault = _deploy(); rejecting = new FormalRejectingNativeReceiver(); vm.deal(address(vault), 10 ether); }

    function test_mixedFailureConsumesEveryItemAdvancesSequenceAndPaysLaterItem() public {
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, keccak256("failed"), 30001, address(rejecting));
        batch.items = new SchnorrVault.WithdrawalItem[](2);
        batch.items[0] = SchnorrVault.WithdrawalItem(keccak256("failed"), address(0), address(rejecting), 30001, 0);
        batch.items[1] = SchnorrVault.WithdrawalItem(keccak256("paid"), address(0), address(this), 40001, 0);
        uint256 beforeBalance = address(this).balance;
        bytes32 digest = keccak256(abi.encode(batch));
        SchnorrVault.Signature memory guardian = _guard(digest);
        vault.withdrawBatch(batch, _op(digest), guardian);
        assertTrue(vault.consumed(batch.items[0].requestId)); assertTrue(vault.consumed(batch.items[1].requestId));
        assertEq(address(this).balance - beforeBalance, 39996);
        assertEq(vault.claimableReward(address(0), address(this)), 9); assertEq(vault.nextBatchSeq(), 2);
        vm.expectRevert("Vault: wrong batch sequence"); vault.withdrawBatch(batch, _op(digest), guardian);
    }

    function test_handoverDualSignedReplayAndConflict() public {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        vault.catchUpAuthority(certs); vault.catchUpAuthority(certs);
        assertEq(vault.authorityNonce(), 2); assertEq(vault.nextBatchSeq(), 1);
        certs[0].frozenNextBatchSeq = 2;
        vm.expectRevert("Vault: conflicting certificate"); vault.catchUpAuthority(certs);
    }

    function test_pendingOldBatchCannotBeSkipped() public {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 2);
        vm.expectRevert("Vault: pending old batches"); vault.catchUpAuthority(certs);
        assertEq(vault.authorityNonce(), 1); assertEq(vault.nextBatchSeq(), 1);
    }

    function test_bothRolesRequiredForWithdrawAndRotation() public {
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, keccak256("single"), 2, address(this));
        bytes32 digest = keccak256(abi.encode(batch));
        SchnorrVault.Signature memory guardian = _guard(digest);
        vm.expectRevert("Vault: invalid guardian signature"); vault.withdrawBatch(batch, _op(digest), SchnorrVault.Signature(0,0,0));
        vm.expectRevert("Vault: invalid signature"); vault.withdrawBatch(batch, SchnorrVault.Signature(0,0,0), guardian);
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        certs[0].guardianS = 0;
        vm.expectRevert("Vault: invalid guardian pubupdate signature"); vault.catchUpAuthority(certs);
        assertFalse(vault.consumed(batch.items[0].requestId)); assertEq(vault.authorityNonce(), 1); assertEq(vault.nextBatchSeq(), 1);
    }

    function test_failedPaymentStillCommitsDualHandoverAndSequence() public {
        SchnorrVault.WithdrawalBatch memory batch = _batch(2, 1, keccak256("handover-failed"), 10001, address(rejecting));
        bytes32 digest = keccak256(abi.encode(batch));
        vault.withdrawBatchWithHandovers(batch, _op(digest), _guard(digest), _certificates(1, 2, 1));
        assertEq(vault.authorityNonce(), 2); assertEq(vault.nextBatchSeq(), 2); assertTrue(vault.consumed(batch.items[0].requestId));
    }
    function test_invalidNewBatchRollsBackAlreadyValidatedCertificates() public {
        SchnorrVault.WithdrawalBatch memory batch = _batch(2, 1, keccak256("invalid-new-batch"), 10001, address(this));
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        SchnorrVault.Signature memory op = _op(keccak256(abi.encode(batch)));
        vm.expectRevert("Vault: invalid guardian signature");
        vault.withdrawBatchWithHandovers(batch, op, SchnorrVault.Signature(0,0,0), certs);
        assertEq(vault.authorityNonce(), 1); assertEq(vault.nextBatchSeq(), 1);
        assertEq(vault.appliedCertificateDigest(2), bytes32(0)); assertFalse(vault.consumed(batch.items[0].requestId));
    }

    function _singleTokenBatch(address target, bytes32 id, address token, address to, uint256 gross)
        internal view returns (SchnorrVault.WithdrawalBatch memory)
    {
        SchnorrVault target_ = SchnorrVault(payable(target));
        address[] memory tokens = new address[](1);
        tokens[0] = token;
        SchnorrVault.WithdrawalItem[] memory items = new SchnorrVault.WithdrawalItem[](1);
        items[0] = SchnorrVault.WithdrawalItem(id, token, to, gross, 0);
        return SchnorrVault.WithdrawalBatch(target_.WITHDRAW_DOMAIN(), block.chainid, target,
            target_.authorityNonce(), target_.nextBatchSeq(), tokens, items);
    }

                                                                                
                                                                                    
    function test_unpayableTargetsConsumeWithoutPaymentAndDoNotBlockLaterItems() public {
        FormalPayoutToken token = new FormalPayoutToken();
        token.mint(address(vault), 1_000_000);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, keccak256("native-zero"), 20001, address(0));
        batch.rewardTokens = new address[](2);
        batch.rewardTokens[1] = address(token);
        batch.items = new SchnorrVault.WithdrawalItem[](5);
        batch.items[0] = SchnorrVault.WithdrawalItem(keccak256("native-zero"), address(0), address(0), 20001, 0);
        batch.items[1] = SchnorrVault.WithdrawalItem(keccak256("native-self"), address(0), address(vault), 30001, 0);
        batch.items[2] = SchnorrVault.WithdrawalItem(keccak256("token-zero"), address(token), address(0), 20001, 1);
        batch.items[3] = SchnorrVault.WithdrawalItem(keccak256("token-self"), address(token), address(vault), 30001, 1);
        batch.items[4] = SchnorrVault.WithdrawalItem(keccak256("native-paid"), address(0), address(this), 40001, 0);
        uint256 vaultNative = address(vault).balance;
        uint256 mine = address(this).balance;
        bytes32 digest = keccak256(abi.encode(batch));
        vm.recordLogs();
        vault.withdrawBatch(batch, _op(digest), _guard(digest));
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(vault));
        assertEq(flags.length, 5);
        for (uint256 i; i < 4; ++i) assertFalse(flags[i], "unpayable target reported as paid");
        assertTrue(flags[4]);
        for (uint256 i; i < 5; ++i) assertTrue(vault.consumed(batch.items[i].requestId));
        assertEq(vaultNative - address(vault).balance, 39996);
        assertEq(address(this).balance - mine, 39996);
        assertEq(token.balanceOf(address(vault)), 1_000_000);
        assertEq(token.balanceOf(address(0)), 0);
        assertEq(vault.nextBatchSeq(), 2);
        assertEq(vault.claimableReward(address(0), address(this)), 3 + 4 + 5);
        assertEq(vault.claimableReward(address(token), address(this)), 3 + 4);
    }

                                                                              
                                                                                   
    function testFuzz_pinnedFalseReturnPayoutRequiresExactDelivery(uint8 rawMode, uint8 rawShortfall) public {
        uint8 mode = rawMode % 6;
        uint256 shortfall = rawShortfall % 3;
        FormalPayoutToken token = new FormalPayoutToken();
        SchnorrExampleTronV3 tron = new SchnorrExampleTronV3(1, 2, GUARDIAN_X, GUARDIAN_Y, 1, 51025, address(token));
        token.mint(address(tron), 1_000_000);
        token.configure(mode, shortfall);
        address payee = address(0xBEEF);
        SchnorrVault.WithdrawalBatch memory batch = _singleTokenBatch(address(tron), keccak256("pinned"), address(token), payee, 1001);
        bytes32 digest = keccak256(abi.encode(batch));
        vm.recordLogs();
        tron.withdrawBatch(batch, _op(digest), _guard(digest));
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(tron));
        bool exact = mode <= 2 && shortfall == 0;
        assertEq(flags.length, 1);
        assertEq(flags[0], exact, "pinned payout success must equal exact delivery");
        assertEq(token.balanceOf(payee), exact ? 1000 : 0);
        assertEq(token.balanceOf(address(tron)), exact ? 1_000_000 - 1000 : 1_000_000);
        assertTrue(tron.consumed(batch.items[0].requestId));
        assertEq(tron.nextBatchSeq(), 2);
        if (exact) {
            tron.claimReward(address(token), payee);
            assertEq(token.balanceOf(payee), 1001);
            assertEq(tron.claimableReward(address(token), address(this)), 0);
        } else {
            vm.expectRevert("Vault: reward transfer failed");
            tron.claimReward(address(token), payee);
            assertEq(tron.claimableReward(address(token), address(this)), 1);
        }
    }

                                                                              
                                                                                 
    function testFuzz_unpinnedFalseReturnIsNeverPayment(uint8 rawMode, uint8 rawShortfall) public {
        uint8 mode = rawMode % 6;
        uint256 shortfall = rawShortfall % 3;
        FormalPayoutToken token = new FormalPayoutToken();
        token.mint(address(vault), 1_000_000);
        token.configure(mode, shortfall);
        address payee = address(0xBEEF);
        SchnorrVault.WithdrawalBatch memory batch = _singleTokenBatch(address(vault), keccak256("unpinned"), address(token), payee, 1001);
        bytes32 digest = keccak256(abi.encode(batch));
        vm.recordLogs();
        vault.withdrawBatch(batch, _op(digest), _guard(digest));
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(vault));
        bool accepted = mode == 0 || mode == 2;
        assertEq(flags.length, 1);
        assertEq(flags[0], accepted);
        assertEq(token.balanceOf(payee), accepted ? 1000 - shortfall : 0);
        assertEq(token.balanceOf(address(vault)), accepted ? 1_000_000 - 1000 : 1_000_000);
        assertTrue(vault.consumed(batch.items[0].requestId));
    }

    uint256 internal constant NATIVE_NORETURNCOPY_GAS_DIFF_BOUND = 2_000;
    uint256 internal constant EIP7825_BATCH_GAS_BOUND_80PCT = 13_421_772;
    uint256 internal constant CLAIM_REWARD_TIGHT_GAS_BUDGET = 110_000;

    function _absDiff(uint256 a, uint256 b) internal pure returns (uint256) {
        return a >= b ? a - b : b - a;
    }

    function _probeNativeReceiver(address target, bool expectOk, uint256 expectedRetSize) internal {
        uint256 callGas = vault.NATIVE_CALL_GAS();
        bool ok;
        uint256 retSize;
        assembly {
            ok := call(callGas, target, 1, 0, 0, 0, 0)
            retSize := returndatasize()
        }
        assertEq(ok, expectOk, "returnbomb fixture ok mismatch");
        assertEq(retSize, expectedRetSize, "returnbomb fixture returndatasize mismatch");
    }

    function _deployFundedVault() internal returns (SchnorrExampleV3 v) {
        v = _deploy();
        vm.deal(address(v), 10 ether);
    }

    function _nativeBatch64(SchnorrExampleV3 target, uint256 epoch, uint256 seq, bytes32 salt, address[] memory recipients)
        internal view returns (SchnorrVault.WithdrawalBatch memory)
    {
        address[] memory tokens = new address[](1);
        SchnorrVault.WithdrawalItem[] memory items = new SchnorrVault.WithdrawalItem[](recipients.length);
        for (uint256 i; i < recipients.length; ++i) {
            items[i] = SchnorrVault.WithdrawalItem(keccak256(abi.encode(salt, i)), address(0), recipients[i], 10_001, 0);
        }
        return SchnorrVault.WithdrawalBatch(target.WITHDRAW_DOMAIN(), block.chainid, address(target), epoch, seq, tokens, items);
    }

    function _measureSingleWithdrawGas(address recipient, bool expectSucceeded) internal returns (uint256 gasUsed) {
        SchnorrExampleV3 v = _deployFundedVault();
        SchnorrVault.WithdrawalBatch memory batch = _singleTokenBatch(address(v), keccak256("inv-noreturncopy"), address(0), recipient, 100_001);
        bytes32 digest = keccak256(abi.encode(batch));
        SchnorrVault.Signature memory op = _op(digest);
        SchnorrVault.Signature memory guard = _guard(digest);
        uint256 beforeVault = address(v).balance;
        uint256 beforeTo = recipient.balance;
        vm.recordLogs();
        uint256 g0 = gasleft();
        v.withdrawBatch(batch, op, guard);
        gasUsed = g0 - gasleft();
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(v));
        assertEq(flags.length, 1);
        assertEq(flags[0], expectSucceeded);
        assertTrue(v.consumed(batch.items[0].requestId));
        assertEq(v.nextBatchSeq(), 2);
        uint256 expectedDelta = expectSucceeded ? 99_990 : 0;
        assertEq(recipient.balance - beforeTo, expectedDelta);
        assertEq(beforeVault - address(v).balance, expectedDelta);
    }

                                                                                                                      
    function test_invNativeNoReturnCopy_withdrawBatchReturnBomb() public {
        _probeNativeReceiver(FormalNativeReturnBombFactory.deployMaxReturnBomb(), true, FormalNativeReturnBombFactory.MAX_NATIVE_RETURN_BOMB_BYTES);
        _probeNativeReceiver(address(new FormalZeroReturnGasBurner()), true, 0);
        uint256 gasBomb = _measureSingleWithdrawGas(FormalNativeReturnBombFactory.deployMaxReturnBomb(), true);
        uint256 gasZero = _measureSingleWithdrawGas(address(new FormalZeroReturnGasBurner()), true);
        assertLt(_absDiff(gasBomb, gasZero), NATIVE_NORETURNCOPY_GAS_DIFF_BOUND, "INV-NATIVE-NORETURNCOPY: withdrawBatch return bomb copied returndata");
    }

                                                                                                                      
    function test_invNativeNoReturnCopy_withdrawBatchRevertBomb() public {
        _probeNativeReceiver(FormalNativeReturnBombFactory.deployMaxRevertBomb(), false, FormalNativeReturnBombFactory.MAX_NATIVE_RETURN_BOMB_BYTES);
        _probeNativeReceiver(address(new FormalZeroRevertGasBurner()), false, 0);
        uint256 gasBomb = _measureSingleWithdrawGas(FormalNativeReturnBombFactory.deployMaxRevertBomb(), false);
        uint256 gasZero = _measureSingleWithdrawGas(address(new FormalZeroRevertGasBurner()), false);
        assertLt(_absDiff(gasBomb, gasZero), NATIVE_NORETURNCOPY_GAS_DIFF_BOUND, "INV-NATIVE-NORETURNCOPY: withdrawBatch revert bomb copied returndata");
    }

    function _vaultWithNativeReward(uint256 gross) internal returns (SchnorrExampleV3 v, uint256 reward) {
        v = _deployFundedVault();
        SchnorrVault.WithdrawalBatch memory batch = _singleTokenBatch(address(v), keccak256("seed-reward"), address(0), address(this), gross);
        bytes32 digest = keccak256(abi.encode(batch));
        v.withdrawBatch(batch, _op(digest), _guard(digest));
        reward = v.claimableReward(address(0), address(this));
        assertGt(reward, 0);
    }

                                                                                             
                                                                                                             
    function test_invClaimRewardNativeBounded_returnBomb() public {
        (SchnorrExampleV3 vRetBomb, uint256 rewardRet) = _vaultWithNativeReward(100_001);
        (SchnorrExampleV3 vRetZero, uint256 rewardRetZero) = _vaultWithNativeReward(100_001);
        assertEq(rewardRet, rewardRetZero);
        address retBomb = FormalNativeReturnBombFactory.deployMaxReturnBomb();
        address retZero = address(new FormalZeroReturnGasBurner());

        uint256 g0 = gasleft();
        vRetBomb.claimReward(address(0), retBomb);
        uint256 gasRetBomb = g0 - gasleft();
        assertEq(retBomb.balance, rewardRet);
        assertEq(vRetBomb.claimableReward(address(0), address(this)), 0);

        g0 = gasleft();
        vRetZero.claimReward(address(0), retZero);
        uint256 gasRetZero = g0 - gasleft();
        assertEq(retZero.balance, rewardRetZero);
        assertEq(vRetZero.claimableReward(address(0), address(this)), 0);
        assertLt(_absDiff(gasRetBomb, gasRetZero), NATIVE_NORETURNCOPY_GAS_DIFF_BOUND, "INV-CLAIM-REWARD-NATIVE-BOUNDED: claimReward return bomb copied returndata");
    }

                                                                                             
                                                                                                                        
                                                                                                                     
    function test_invClaimRewardNativeBounded_revertBomb() public {
        (SchnorrExampleV3 vRevBomb, uint256 rewardRev) = _vaultWithNativeReward(100_001);
        address revBomb = FormalNativeReturnBombFactory.deployMaxRevertBomb();
        bytes memory expectedErr = abi.encodeWithSignature("Error(string)", "Vault: reward transfer failed");

        uint256 gasRevBomb;
        {
            uint256 g0 = gasleft();
            (bool okBomb, bytes memory errBomb) = address(vRevBomb).call(abi.encodeCall(vRevBomb.claimReward, (address(0), revBomb)));
            gasRevBomb = g0 - gasleft();
            assertFalse(okBomb);
            assertEq(keccak256(errBomb), keccak256(expectedErr), "revert bomb did not return reward transfer failed");
            assertEq(vRevBomb.claimableReward(address(0), address(this)), rewardRev);
        }

        uint256 gasRevZero;
        {
            (SchnorrExampleV3 vRevZero, ) = _vaultWithNativeReward(100_001);
            address revZero = address(new FormalZeroRevertGasBurner());
            uint256 g0 = gasleft();
            (bool okZero, bytes memory errZero) = address(vRevZero).call(abi.encodeCall(vRevZero.claimReward, (address(0), revZero)));
            gasRevZero = g0 - gasleft();
            assertFalse(okZero);
            assertEq(keccak256(errZero), keccak256(expectedErr));
        }

                                                                                                      
        {
            (bool okTight, bytes memory errTight) = address(vRevBomb).call{gas: CLAIM_REWARD_TIGHT_GAS_BUDGET}(
                abi.encodeCall(vRevBomb.claimReward, (address(0), revBomb))
            );
            assertFalse(okTight);
            assertEq(keccak256(errTight), keccak256(expectedErr), "INV-CLAIM-REWARD-NATIVE-BOUNDED: tight gas claimReward OOG instead of clean revert");
            assertEq(vRevBomb.claimableReward(address(0), address(this)), rewardRev);
        }

        assertLt(_absDiff(gasRevBomb, gasRevZero), NATIVE_NORETURNCOPY_GAS_DIFF_BOUND, "INV-CLAIM-REWARD-NATIVE-BOUNDED: claimReward revert bomb copied returndata");

                                                                                  
        address normalPayee = address(0xCAFE);
        vRevBomb.claimReward(address(0), normalPayee);
        assertEq(normalPayee.balance, rewardRev);
        assertEq(vRevBomb.claimableReward(address(0), address(this)), 0);
    }

                                                                                                     
                                                                                                   
    function test_invNativeReturnBombIsolation_batchAndHandovers() public {
        SchnorrExampleV3 v = _deployFundedVault();
        address retBomb = FormalNativeReturnBombFactory.deployMaxReturnBomb();
        address revBomb = FormalNativeReturnBombFactory.deployMaxRevertBomb();
        FormalReentrantNativeReceiver reentRet = new FormalReentrantNativeReceiver();
        FormalReentrantNativeReceiver reentRev = new FormalReentrantNativeReceiver();
        reentRet.configure(address(v), abi.encodeCall(v.claimReward, (address(0), address(reentRet))), false);
        reentRev.configure(address(v), abi.encodeCall(v.isolatedTokenTransfer, (address(0), address(reentRev), 1)), true);
        address eoa = address(0xD00D);

        address[] memory tokens = new address[](1);
        SchnorrVault.WithdrawalItem[] memory items = new SchnorrVault.WithdrawalItem[](5);
        items[0] = SchnorrVault.WithdrawalItem(keccak256("iso-ret"), address(0), retBomb, 20_001, 0);
        items[1] = SchnorrVault.WithdrawalItem(keccak256("iso-rev"), address(0), revBomb, 30_001, 0);
        items[2] = SchnorrVault.WithdrawalItem(keccak256("iso-reent-ret"), address(0), address(reentRet), 40_001, 0);
        items[3] = SchnorrVault.WithdrawalItem(keccak256("iso-reent-rev"), address(0), address(reentRev), 50_001, 0);
        items[4] = SchnorrVault.WithdrawalItem(keccak256("iso-eoa"), address(0), eoa, 60_001, 0);
        SchnorrVault.WithdrawalBatch memory batch = SchnorrVault.WithdrawalBatch(
            v.WITHDRAW_DOMAIN(), block.chainid, address(v), 1, 1, tokens, items
        );
        bytes32 digest = keccak256(abi.encode(batch));
        uint256 vaultBefore = address(v).balance;
        vm.recordLogs();
        v.withdrawBatch(batch, _op(digest), _guard(digest));
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(v));
        assertEq(flags.length, 5);
        assertTrue(flags[0]); assertFalse(flags[1]); assertTrue(flags[2]); assertFalse(flags[3]); assertTrue(flags[4]);
        for (uint256 i; i < 5; ++i) assertTrue(v.consumed(items[i].requestId));
        assertFalse(reentRet.reenterSucceeded()); assertFalse(reentRev.reenterSucceeded());
        assertEq(retBomb.balance, 19_998); assertEq(revBomb.balance, 0);
        assertEq(address(reentRet).balance, 39_996); assertEq(address(reentRev).balance, 0);
        assertEq(eoa.balance, 59_994);
        assertEq(vaultBefore - address(v).balance, 19_998 + 39_996 + 59_994);
        assertEq(v.claimableReward(address(0), address(this)), 3 + 4 + 5 + 6 + 7);
        assertEq(v.nextBatchSeq(), 2);

                                                                                                
        for (uint256 count = 1; count <= 8; ++count) {
            SchnorrExampleV3 vh = _deployFundedVault();
            address hRet = FormalNativeReturnBombFactory.deployMaxReturnBomb();
            address hRev = FormalNativeReturnBombFactory.deployMaxRevertBomb();
            address hEoa = address(uint160(0xE000 + count));
            SchnorrVault.WithdrawalItem[] memory hItems = new SchnorrVault.WithdrawalItem[](3);
            hItems[0] = SchnorrVault.WithdrawalItem(keccak256(abi.encode("h-ret", count)), address(0), hRet, 10_001, 0);
            hItems[1] = SchnorrVault.WithdrawalItem(keccak256(abi.encode("h-rev", count)), address(0), hRev, 20_001, 0);
            hItems[2] = SchnorrVault.WithdrawalItem(keccak256(abi.encode("h-eoa", count)), address(0), hEoa, 30_001, 0);
            SchnorrVault.WithdrawalBatch memory hBatch = SchnorrVault.WithdrawalBatch(
                vh.WITHDRAW_DOMAIN(), block.chainid, address(vh), 1 + count, 1, tokens, hItems
            );
            bytes32 hDigest = keccak256(abi.encode(hBatch));
            SchnorrVaultV3.HandoverCertificate[] memory certs = _certificateChainFor(vh, 1, count, 1);
            uint256 vhBefore = address(vh).balance;
            vm.recordLogs();
            vh.withdrawBatchWithHandovers(hBatch, _op(hDigest), _guard(hDigest), certs);
            bool[] memory hFlags = formalAttemptFlags(vm.getRecordedLogs(), address(vh));
            assertEq(hFlags.length, 3);
            assertTrue(hFlags[0]); assertFalse(hFlags[1]); assertTrue(hFlags[2]);
            assertEq(vh.authorityNonce(), 1 + count);
            assertEq(vh.nextBatchSeq(), 2);
            for (uint256 e = 2; e <= 1 + count; ++e) assertTrue(vh.appliedCertificateDigest(e) != bytes32(0));
            for (uint256 i; i < 3; ++i) assertTrue(vh.consumed(hItems[i].requestId));
            assertEq(hRet.balance, 9_999); assertEq(hRev.balance, 0); assertEq(hEoa.balance, 29_997);
            assertEq(vhBefore - address(vh).balance, 9_999 + 29_997);
            assertEq(vh.claimableReward(address(0), address(this)), 2 + 3 + 4);
        }

                                                                                                                  
        SchnorrExampleV3 vLow = _deploy();
        vm.deal(address(vLow), 500);
        address lowTarget = FormalNativeReturnBombFactory.deployMaxReturnBomb();
        SchnorrVault.WithdrawalBatch memory lowBatch = _singleTokenBatch(address(vLow), keccak256("low-bal"), address(0), lowTarget, 10_001);
        bytes32 lowDigest = keccak256(abi.encode(lowBatch));
        vm.recordLogs();
        vLow.withdrawBatch(lowBatch, _op(lowDigest), _guard(lowDigest));
        bool[] memory lowFlags = formalAttemptFlags(vm.getRecordedLogs(), address(vLow));
        assertEq(lowFlags.length, 1);
        assertFalse(lowFlags[0]);
        assertEq(address(vLow).balance, 500);
        assertEq(lowTarget.balance, 0);
        assertTrue(vLow.consumed(lowBatch.items[0].requestId));
        assertEq(vLow.nextBatchSeq(), 2);
    }

    function _run64BombBatch(bool revertBomb, uint256 handoverCount) internal returns (uint256 gasUsed) {
        SchnorrExampleV3 v = _deployFundedVault();
        address[] memory recipients = new address[](64);
        for (uint256 i; i < 64; ++i) {
            recipients[i] = revertBomb
                ? FormalNativeReturnBombFactory.deployMaxRevertBomb()
                : FormalNativeReturnBombFactory.deployMaxReturnBomb();
        }
        SchnorrVault.WithdrawalBatch memory batch = _nativeBatch64(
            v, 1 + handoverCount, 1, keccak256(abi.encode("batch64", revertBomb, handoverCount)), recipients
        );
        uint256 beforeVault = address(v).balance;
        vm.recordLogs();
        {
            bytes32 digest = keccak256(abi.encode(batch));
            SchnorrVault.Signature memory op = _op(digest);
            SchnorrVault.Signature memory guard = _guard(digest);
            if (handoverCount == 0) {
                uint256 g0 = gasleft();
                v.withdrawBatch(batch, op, guard);
                gasUsed = g0 - gasleft();
            } else {
                SchnorrVaultV3.HandoverCertificate[] memory certs = _certificateChainFor(v, 1, handoverCount, 1);
                uint256 g0 = gasleft();
                v.withdrawBatchWithHandovers(batch, op, guard, certs);
                gasUsed = g0 - gasleft();
            }
        }
        bool[] memory flags = formalAttemptFlags(vm.getRecordedLogs(), address(v));
        assertEq(flags.length, 64);
        for (uint256 i; i < 64; ++i) {
            assertEq(flags[i], !revertBomb);
            assertTrue(v.consumed(batch.items[i].requestId));
            assertEq(recipients[i].balance, revertBomb ? 0 : 9_999);
        }
        assertEq(v.authorityNonce(), 1 + handoverCount);
        assertEq(v.nextBatchSeq(), 2);
        assertEq(beforeVault - address(v).balance, revertBomb ? 0 : 64 * 9_999);
        assertEq(v.claimableReward(address(0), address(this)), 64 * 2);
        for (uint256 e = 2; e <= 1 + handoverCount; ++e) assertTrue(v.appliedCertificateDigest(e) != bytes32(0));
    }

                                                                                       
    function test_invBatchGasLinearBound_withdrawBatch64ReturnBombs() public {
        assertLe(_run64BombBatch(false, 0), EIP7825_BATCH_GAS_BOUND_80PCT, "INV-BATCH-GAS-LINEAR-BOUND: 64 return bombs exceeded 80% EIP-7825 cap");
    }

                                                                                       
    function test_invBatchGasLinearBound_withdrawBatch64RevertBombs() public {
        assertLe(_run64BombBatch(true, 0), EIP7825_BATCH_GAS_BOUND_80PCT, "INV-BATCH-GAS-LINEAR-BOUND: 64 revert bombs exceeded 80% EIP-7825 cap");
    }

                                                                                                              
    function test_invBatchGasLinearBound_withdrawBatchWith8Handovers64ReturnBombs() public {
        assertLe(_run64BombBatch(false, 8), EIP7825_BATCH_GAS_BOUND_80PCT, "INV-BATCH-GAS-LINEAR-BOUND: 64 return bombs + 8 handovers exceeded 80% EIP-7825 cap");
    }

                                                                                                              
    function test_invBatchGasLinearBound_withdrawBatchWith8Handovers64RevertBombs() public {
        assertLe(_run64BombBatch(true, 8), EIP7825_BATCH_GAS_BOUND_80PCT, "INV-BATCH-GAS-LINEAR-BOUND: 64 revert bombs + 8 handovers exceeded 80% EIP-7825 cap");
    }
}
