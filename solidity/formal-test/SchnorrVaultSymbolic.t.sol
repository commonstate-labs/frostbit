// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import {Test} from "forge-std/Test.sol";
import {SchnorrVault} from "../contracts/SchnorrVault.sol";
import {SchnorrExampleTronV3, SchnorrVaultV3} from "../contracts/SchnorrVaultV3.sol";
import {FormalDualCustodyFixture} from "../formal-src/DualCustodyFixture.sol";
import {FormalPayoutToken} from "../formal-src/FormalPayoutToken.sol";
import {FormalSymbolicNativeReceiver, FormalVaultNativeHarness} from "../formal-src/FormalNativeReturnBomb.sol";

                                                                           
                                                                               
                                                                                 
contract SchnorrVaultBatchSymbolicTest is Test, FormalDualCustodyFixture {
    FormalPayoutToken internal payoutToken;
    SchnorrExampleTronV3 internal tron;
    FormalVaultNativeHarness internal nativeHarness;
    FormalSymbolicNativeReceiver internal symReceiver;

    function setUp() public {
        vault = _deploy(); vm.deal(address(vault), 10 ether);
        payoutToken = new FormalPayoutToken();
        tron = new SchnorrExampleTronV3(1, 2, GUARDIAN_X, GUARDIAN_Y, 1, 51025, address(payoutToken));
        payoutToken.mint(address(vault), type(uint128).max);
        payoutToken.mint(address(tron), type(uint128).max);
        nativeHarness = new FormalVaultNativeHarness(1, 2, GUARDIAN_X, GUARDIAN_Y, 1, 51025);
        vm.deal(address(nativeHarness), 10 ether);
        symReceiver = new FormalSymbolicNativeReceiver();
    }
    receive() external payable {}

    function check_wrongSequenceDoesNotConsumeOrChangeAuthority(bytes32 id, uint96 gross, address recipient, uint64 delta) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 2 + uint256(delta), id, gross, recipient);
        _reject(batch);
    }
    function check_wrongDomainDoesNotConsume(bytes32 id, uint96 gross, address recipient) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, gross, recipient);
        batch.domain = bytes32(0); _reject(batch);
    }
    function check_wrongChainDoesNotConsume(bytes32 id, uint96 gross, address recipient) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, gross, recipient);
        batch.chainId = block.chainid + 1; _reject(batch);
    }
    function check_invalidGrossDoesNotConsume(bytes32 id, uint8 gross, address recipient) public {
        vm.assume(id != bytes32(0)); vm.assume(gross <= 1);
        _reject(_batch(1, 1, id, gross, recipient));
    }
    function check_duplicateRequestRollsBackWholeBatch(bytes32 id, uint96 gross, address recipient) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, gross, recipient);
        batch.items = new SchnorrVault.WithdrawalItem[](2);
        batch.items[0] = SchnorrVault.WithdrawalItem(id, address(0), recipient, gross, 0);
        batch.items[1] = SchnorrVault.WithdrawalItem(id, address(0), recipient, gross, 0);
        _reject(batch);
    }
    function check_unreferencedRewardBucketCannotAdvance(bytes32 id, uint96 gross, address recipient) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, gross, recipient);
        batch.rewardTokens = new address[](2); batch.rewardTokens[1] = address(1); _reject(batch);
    }
    function check_missingGuardianRollsBackHandover() public {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        certs[0].guardianS = 0;
        (bool ok,) = address(vault).call(abi.encodeWithSelector(vault.catchUpAuthority.selector, certs));
        assert(!ok); assert(vault.authorityNonce() == 1); assert(vault.nextBatchSeq() == 1);
    }
    function check_missingOperatorRollsBackHandover() public {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        certs[0].s = 0;
        (bool ok,) = address(vault).call(abi.encodeWithSelector(vault.catchUpAuthority.selector, certs));
        assert(!ok); assert(vault.authorityNonce() == 1); assert(vault.nextBatchSeq() == 1);
    }
    function check_pendingOldBatchCannotBeSkipped(uint64 extra) public {
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 2 + uint256(extra));
        (bool ok,) = address(vault).call(abi.encodeWithSelector(vault.catchUpAuthority.selector, certs));
        assert(!ok); assert(vault.authorityNonce() == 1); assert(vault.nextBatchSeq() == 1);
    }
    function check_invalidNewAuthorityBatchRollsBackHandover(bytes32 id, uint96 gross, address recipient) public {
        _assume(id, gross, recipient);
        SchnorrVault.WithdrawalBatch memory batch = _batch(2, 1, id, gross, recipient);
        SchnorrVaultV3.HandoverCertificate[] memory certs = _certificates(1, 2, 1);
        (bool ok,) = address(vault).call(abi.encodeWithSelector(vault.withdrawBatchWithHandovers.selector, batch,
            SchnorrVault.Signature(0,0,0), SchnorrVault.Signature(0,0,0), certs));
        assert(!ok); assert(vault.authorityNonce() == 1); assert(vault.nextBatchSeq() == 1);
        assert(vault.appliedCertificateDigest(2) == bytes32(0)); assert(!vault.consumed(id));
    }
                                                                         
                                                                                  
    function check_unpayableTargetPassesBatchValidation(bytes32 id, uint96 gross, bool selfTarget) public {
        vm.assume(id != bytes32(0)); vm.assume(gross > 1);
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, gross, selfTarget ? address(vault) : address(0));
        (bool ok, bytes memory reason) = address(vault).call(abi.encodeWithSelector(vault.withdrawBatch.selector, batch,
            SchnorrVault.Signature(0,0,0), SchnorrVault.Signature(0,0,0)));
        assert(!ok);
        assert(keccak256(reason) == keccak256(abi.encodeWithSignature("Error(string)", "Vault: invalid signature")));
        assert(!vault.consumed(id)); assert(vault.nextBatchSeq() == 1);
    }
                                                                                
                                                                         
    function check_pinnedPayoutAcceptedOnlyOnExactDelivery(uint8 mode, uint96 amount, uint96 shortfall, address to) public {
        vm.assume(to != address(tron));
        payoutToken.configure(mode, shortfall);
        uint256 beforeTo = payoutToken.balanceOf(to);
        uint256 beforeVault = payoutToken.balanceOf(address(tron));
        vm.prank(address(tron));
        (bool ok,) = address(tron).call(abi.encodeCall(tron.isolatedTokenTransfer, (address(payoutToken), to, amount)));
        uint256 delivered = amount > shortfall ? amount - shortfall : 0;
        assert(ok == (mode <= 2 && delivered == amount));
        if (ok) {
            assert(payoutToken.balanceOf(to) == beforeTo + amount);
        } else {
            assert(payoutToken.balanceOf(to) == beforeTo); assert(payoutToken.balanceOf(address(tron)) == beforeVault);
        }
    }
                                                                            
                                                                             
    function check_unpinnedFalseReturnNeverAccepted(uint8 mode, uint96 amount, uint96 shortfall, address to) public {
        vm.assume(to != address(vault));
        payoutToken.configure(mode, shortfall);
        uint256 beforeTo = payoutToken.balanceOf(to);
        uint256 beforeVault = payoutToken.balanceOf(address(vault));
        vm.prank(address(vault));
        (bool ok,) = address(vault).call(abi.encodeCall(vault.isolatedTokenTransfer, (address(payoutToken), to, amount)));
        assert(ok == (mode == 0 || mode == 2));
        if (!ok) {
            assert(payoutToken.balanceOf(to) == beforeTo); assert(payoutToken.balanceOf(address(vault)) == beforeVault);
        }
    }

    function _symFee(uint256 gross) internal pure returns (uint256) {
        return gross / 10_000 + (gross % 10_000 == 0 ? 0 : 1);
    }

                                                                                                                      
                                                                                                                  
    function check_nativeReturnBombSemanticsAndConservation(
        bytes32 id1, bytes32 id2, uint96 gross1, uint96 gross2, uint8 mode
    ) public {
        vm.assume(id1 != bytes32(0) && id2 != bytes32(0) && id1 != id2);
        vm.assume(gross1 > 1 && gross2 > 1);
        vm.assume(uint256(gross1) + uint256(gross2) <= 10 ether);
        vm.assume(mode < 6);
        symReceiver.configure(mode, address(nativeHarness));
        address eoa = address(0xBEEF);

        uint256 vaultBefore = address(nativeHarness).balance;
        uint256 recvBefore = address(symReceiver).balance;
        uint256 eoaBefore = eoa.balance;
        {
            address[] memory tokens = new address[](1);
            SchnorrVault.WithdrawalItem[] memory items = new SchnorrVault.WithdrawalItem[](2);
            items[0] = SchnorrVault.WithdrawalItem(id1, address(0), address(symReceiver), gross1, 0);
            items[1] = SchnorrVault.WithdrawalItem(id2, address(0), eoa, gross2, 0);
            nativeHarness.executeValidatedUncheckedSig(
                SchnorrVault.WithdrawalBatch(nativeHarness.WITHDRAW_DOMAIN(), block.chainid, address(nativeHarness), 1, 1, tokens, items)
            );
        }

        uint256 fee1 = _symFee(gross1);
        uint256 fee2 = _symFee(gross2);
        uint256 paid1 = (mode == 0 || mode == 1 || mode == 4) ? uint256(gross1) - fee1 : 0;
        uint256 net2 = uint256(gross2) - fee2;

        assert(nativeHarness.consumed(id1));
        assert(nativeHarness.consumed(id2));
        assert(nativeHarness.nextBatchSeq() == 2);
        assert(nativeHarness.claimableReward(address(0), address(this)) == fee1 + fee2);
        assert(!symReceiver.reenterSucceeded());
        assert(address(symReceiver).balance == recvBefore + paid1);
        assert(eoa.balance == eoaBefore + net2);
        assert(address(nativeHarness).balance == vaultBefore - paid1 - net2);
    }

                                                                                                       
    function check_nativeClaimRewardSemanticsAndConservation(uint96 amount, uint8 mode) public {
        vm.assume(amount > 0 && amount <= 10 ether);
        vm.assume(mode < 6);
        symReceiver.configure(mode, address(nativeHarness));
        nativeHarness.seedNativeReward(address(this), amount);

        uint256 vaultBefore = address(nativeHarness).balance;
        uint256 recvBefore = address(symReceiver).balance;
        (bool ok, bytes memory err) = address(nativeHarness).call(
            abi.encodeCall(nativeHarness.claimReward, (address(0), address(symReceiver)))
        );

        bool expectPaid = (mode == 0 || mode == 1 || mode == 4);
        assert(ok == expectPaid);
        assert(!symReceiver.reenterSucceeded());
        if (expectPaid) {
            assert(nativeHarness.claimableReward(address(0), address(this)) == 0);
            assert(address(symReceiver).balance == recvBefore + amount);
            assert(address(nativeHarness).balance == vaultBefore - amount);
        } else {
            assert(keccak256(err) == keccak256(abi.encodeWithSignature("Error(string)", "Vault: reward transfer failed")));
            assert(nativeHarness.claimableReward(address(0), address(this)) == amount);
            assert(address(symReceiver).balance == recvBefore);
            assert(address(nativeHarness).balance == vaultBefore);
        }
    }

                                                                                                               
    function check_nativeInsufficientBalanceFailsClosed(bytes32 id, uint96 gross) public {
        vm.assume(id != bytes32(0));
        uint256 vaultBal = address(nativeHarness).balance;
        vm.assume(uint256(gross) > vaultBal);
        uint256 net = uint256(gross) - _symFee(gross);
        vm.assume(net > vaultBal);

        symReceiver.configure(0, address(nativeHarness));
        address[] memory tokens = new address[](1);
        SchnorrVault.WithdrawalItem[] memory items = new SchnorrVault.WithdrawalItem[](1);
        items[0] = SchnorrVault.WithdrawalItem(id, address(0), address(symReceiver), gross, 0);
        SchnorrVault.WithdrawalBatch memory batch = SchnorrVault.WithdrawalBatch(
            nativeHarness.WITHDRAW_DOMAIN(), block.chainid, address(nativeHarness), 1, 1, tokens, items
        );

        uint256 recvBefore = address(symReceiver).balance;
        nativeHarness.executeValidatedUncheckedSig(batch);
        assert(nativeHarness.consumed(id));
        assert(nativeHarness.nextBatchSeq() == 2);
        assert(address(nativeHarness).balance == vaultBal);
        assert(address(symReceiver).balance == recvBefore);
        assert(symReceiver.calls() == 0);
    }

                                                                                              
    function check_nativeClaimRewardInsufficientBalanceRevertsCleanly(uint96 reward) public {
        uint256 vaultBal = address(nativeHarness).balance;
        vm.assume(uint256(reward) > vaultBal);
        symReceiver.configure(0, address(nativeHarness));
        nativeHarness.seedNativeReward(address(this), reward);

        (bool ok, bytes memory err) = address(nativeHarness).call(
            abi.encodeCall(nativeHarness.claimReward, (address(0), address(symReceiver)))
        );
        assert(!ok);
        assert(keccak256(err) == keccak256(abi.encodeWithSignature("Error(string)", "Vault: reward transfer failed")));
        assert(nativeHarness.claimableReward(address(0), address(this)) == reward);
        assert(address(nativeHarness).balance == vaultBal);
        assert(symReceiver.calls() == 0);
    }

                                                                                                     
    function check_nativeEndToEndBatchWithSymbolicReceiver(uint8 mode) public {
        vm.assume(mode < 6);
        symReceiver.configure(mode, address(vault));
        bytes32 id = keccak256("sym-batch");
        SchnorrVault.WithdrawalBatch memory batch = _batch(1, 1, id, 10_001, address(symReceiver));
        bytes32 digest = keccak256(abi.encode(batch));
        uint256 vaultBefore = address(vault).balance;
        uint256 recvBefore = address(symReceiver).balance;

        vault.withdrawBatch(batch, _op(digest), _guard(digest));

        uint256 paid = (mode == 0 || mode == 1 || mode == 4) ? 9_999 : 0;
        assert(vault.consumed(id));
        assert(vault.authorityNonce() == 1);
        assert(vault.nextBatchSeq() == 2);
        assert(vault.claimableReward(address(0), address(this)) == 2);
        assert(!symReceiver.reenterSucceeded());
        assert(address(symReceiver).balance == recvBefore + paid);
        assert(address(vault).balance == vaultBefore - paid);
    }

                                                                                                                  
    function check_nativeEndToEndHandoverWithSymbolicReceiver(uint8 mode) public {
        vm.assume(mode < 6);
        symReceiver.configure(mode, address(vault));
        bytes32 id = keccak256("sym-handover");
        SchnorrVault.WithdrawalBatch memory batch = _batch(2, 1, id, 10_001, address(symReceiver));
        bytes32 digest = keccak256(abi.encode(batch));
        uint256 vaultBefore = address(vault).balance;
        uint256 recvBefore = address(symReceiver).balance;

        vault.withdrawBatchWithHandovers(batch, _op(digest), _guard(digest), _certificates(1, 2, 1));

        uint256 paid = (mode == 0 || mode == 1 || mode == 4) ? 9_999 : 0;
        assert(vault.consumed(id));
        assert(vault.authorityNonce() == 2);
        assert(vault.appliedCertificateDigest(2) != bytes32(0));
        assert(vault.nextBatchSeq() == 2);
        assert(vault.claimableReward(address(0), address(this)) == 2);
        assert(!symReceiver.reenterSucceeded());
        assert(address(symReceiver).balance == recvBefore + paid);
        assert(address(vault).balance == vaultBefore - paid);
    }
    function _assume(bytes32 id, uint96 gross, address) internal pure {
        vm.assume(id != bytes32(0)); vm.assume(gross > 1);
    }
    function _reject(SchnorrVault.WithdrawalBatch memory batch) internal {
        (bool ok,) = address(vault).call(abi.encodeWithSelector(vault.withdrawBatch.selector, batch,
            SchnorrVault.Signature(0,0,0), SchnorrVault.Signature(0,0,0)));
        assert(!ok); assert(!vault.consumed(batch.items[0].requestId));
        assert(vault.authorityNonce() == 1); assert(vault.nextBatchSeq() == 1);
    }
}
