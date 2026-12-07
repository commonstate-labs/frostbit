// SPDX-License-Identifier: MIT
pragma solidity >=0.8.18 <0.9.0;

                                                                                            
                                                                                                        
library SchnorrSecp256k1EVM {
    uint256 internal constant SECP256K1_N =
        0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141;
    uint256 internal constant SECP256K1_GX =
        0x79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798;

                                                                                                                                                     
    function validPubkey(uint256 px) internal pure returns (bool) {
        if (px == 0 || px >= SECP256K1_N || px == SECP256K1_GX) return false;
        return ecrecover(bytes32(uint256(1)), 27, bytes32(px), bytes32(uint256(1))) != address(0);
    }

                                                                                                                               
    function verify(uint256 px, uint256 e, uint256 s, bytes32 digest) internal pure returns (bool) {
        if (px == 0 || px >= SECP256K1_N || px == SECP256K1_GX) return false;
        if (e == 0 || e >= SECP256K1_N) return false;
        if (s == 0 || s >= SECP256K1_N) return false;
        uint256 ep = mulmod(e, px, SECP256K1_N);
        uint256 sp = mulmod(s, px, SECP256K1_N);
        uint256 h = SECP256K1_N - sp;
        address recovered = ecrecover(bytes32(h), 28, bytes32(px), bytes32(ep));
        if (recovered == address(0)) return false;
        return (uint256(keccak256(abi.encodePacked(recovered, px, digest))) % SECP256K1_N) == e;
    }
}

                                                                                                                                               
abstract contract SchnorrVaultV4 {
    uint256 public constant AUTHORITY_PROTOCOL = 4;
    uint256 public constant MAX_WITHDRAWALS_PER_BATCH = 64;
    uint256 public constant MAX_HANDOVERS_PER_CALL = 8;
    uint256 public constant TOKEN_CALL_GAS = 100_000;
    uint256 public constant NATIVE_CALL_GAS = 50_000;
    uint256 public constant TOKEN_ATTEMPT_GAS = 125_000;

    bytes32 public constant WITHDRAW_DOMAIN = keccak256("DEX_VAULT_MIXED_WITHDRAW_BATCH_V4");
    bytes32 public constant HANDOVER_DOMAIN = keccak256("DEX_VAULT_AUTHORITY_HANDOVER_V4");

    bytes4 private constant TRANSFER_SELECTOR = bytes4(keccak256("transfer(address,uint256)"));
    bytes4 private constant LEGACY_WITHDRAW_SELECTOR = bytes4(
        keccak256(
            "withdrawBatch((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256,uint256),(uint256,uint256,uint256))"
        )
    );
    bytes4 private constant LEGACY_WITHDRAW_WITH_HANDOVERS_SELECTOR = bytes4(
        keccak256(
            "withdrawBatchWithHandovers((bytes32,uint256,address,uint256,uint256,address[],(bytes32,address,address,uint256,uint256)[]),(uint256,uint256,uint256),(uint256,uint256,uint256),(uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256,uint256)[])"
        )
    );
    bytes4 private constant LEGACY_CLAIM_REWARD_SELECTOR = bytes4(keccak256("claimReward(address,address)"));

    uint256 public immutable dexChainId;
    uint256 public P;
                                                                                  
    uint256 public immutable G;
    address public immutable legacyVault;
    uint256 public authorityNonce;
    uint256 public nextBatchSeq = 1;
                                                                           
    mapping(bytes32 => bool) public consumed;
    mapping(address => mapping(address => uint256)) public claimableReward;
    mapping(uint256 => bytes32) public appliedCertificateDigest;
    uint256 private entered;

    struct WithdrawalItem {
        bytes32 requestId;
        address token;
        address to;
        uint256 grossAmount;
        uint256 rewardIndex;
    }

    struct WithdrawalBatch {
        bytes32 domain;
        uint256 chainId;
        address vault;
        uint256 epoch;
        uint256 batchSeq;
        address[] rewardTokens;
        WithdrawalItem[] items;
    }

    struct Signature {
        uint256 e;
        uint256 s;
    }

    struct HandoverCertificate {
        uint256 fromEpoch;
        uint256 toEpoch;
        uint256 newPx;
        uint256 frozenNextBatchSeq;
        uint256 e;
        uint256 s;
        uint256 guardianE;
        uint256 guardianS;
    }

    event PubChanged(uint256 oldPx, uint256 newPx);
    event WithdrawalAttempted(
        bytes32 indexed requestId,
        address indexed to,
        address indexed token,
        uint256 grossAmount,
        uint256 fee,
        uint256 netAmount,
        bool attemptSucceeded
    );
    event WithdrawalBatchExecuted(
        bytes32 indexed digest,
        uint256 indexed epoch,
        uint256 indexed batchSeq,
        address broadcaster,
        uint256 itemCount,
        uint256 rewardTokenCount
    );
    event RewardClaimed(address indexed broadcaster, address indexed token, address indexed to, uint256 amount);
    event Deposited(
        uint256 indexed dexChainId,
        address indexed vault,
        address indexed token,
        string receiver,
        uint256 amount
    );
    event LegacySweepReceived(
        address indexed legacyVault,
        address indexed token,
        uint256 grossAmount,
        uint256 netAmount,
        uint256 rewardAmount
    );

    constructor(uint256 px, uint256 gx, uint256 initialEpoch, uint256 dexChainId_, address legacyVault_) {
        require(dexChainId_ != 0 && dexChainId_ <= type(uint64).max, "Vault: invalid DEX chain");
        require(initialEpoch != 0 && initialEpoch <= type(uint64).max, "Vault: invalid epoch");
        require(SchnorrSecp256k1EVM.validPubkey(px), "Vault: invalid public key");
        require(SchnorrSecp256k1EVM.validPubkey(gx), "Vault: invalid guardian key");
        require(px != gx, "Vault: operator equals guardian");
        require(legacyVault_ != address(this), "Vault: invalid legacy vault");
        dexChainId = dexChainId_;
        P = px;
        G = gx;
        legacyVault = legacyVault_;
        authorityNonce = initialEpoch;
    }

    modifier nonReentrant() {
        _enter();
        _;
        entered = 0;
    }

    function _enter() private {
        require(entered == 0, "Vault: reentrant call");
        entered = 1;
    }

    function verifySignature(uint256 px, uint256 e, uint256 s, bytes32 digest) public pure returns (bool) {
        return SchnorrSecp256k1EVM.verify(px, e, s, digest);
    }

    function handoverDigest(HandoverCertificate calldata c) public view returns (bytes32) {
        return keccak256(
            abi.encode(
                HANDOVER_DOMAIN,
                dexChainId,
                block.chainid,
                address(this),
                c.fromEpoch,
                c.toEpoch,
                c.newPx,
                c.frozenNextBatchSeq
            )
        );
    }

                                                                                
    function depositNative(string calldata receiver) external payable nonReentrant {
        _validateDeposit(msg.value, receiver);
        emit Deposited(dexChainId, address(this), address(0), receiver, msg.value);
    }

                                                                                                                     
    function depositToken(address token, uint256 amount, string calldata receiver) external nonReentrant {
        _validateDeposit(amount, receiver);
        require(token.code.length != 0, "Vault: token has no code");
        uint256 beforeBalance = _balanceOf(token, address(this));
        (bool ok, bytes memory result) = token.call(
            abi.encodeWithSelector(
                bytes4(keccak256("transferFrom(address,address,uint256)")), msg.sender, address(this), amount
            )
        );
        require(ok, "Vault: token call failed");
        require(result.length == 0 || result.length == 32, "Vault: invalid token return");
        if (result.length != 0) {
            bool transferred = abi.decode(result, (bool));
            require(transferred || _acceptFalseDepositReturn(token), "Vault: token transfer failed");
        }
        uint256 afterBalance = _balanceOf(token, address(this));
        require(afterBalance >= beforeBalance && afterBalance - beforeBalance == amount, "Vault: inexact token receipt");
        emit Deposited(dexChainId, address(this), token, receiver, amount);
    }

                                                                                                       
    function withdrawBatch(
        WithdrawalBatch calldata batch,
        Signature calldata signature,
        Signature calldata guardianSignature
    ) external nonReentrant {
        _verifyAndExecuteBatch(batch, signature, guardianSignature);
    }

                                                                                                    
    function withdrawBatchWithHandovers(
        WithdrawalBatch calldata batch,
        Signature calldata signature,
        Signature calldata guardianSignature,
        HandoverCertificate[] calldata certificates
    ) external nonReentrant {
        _applyCertificates(certificates);
        _verifyAndExecuteBatch(batch, signature, guardianSignature);
    }

                                                                            
    function catchUpAuthority(HandoverCertificate[] calldata certificates) external nonReentrant {
        require(certificates.length != 0, "Vault: empty handovers");
        _applyCertificates(certificates);
    }

                                                                                              
    function claimReward(address token, address to) external nonReentrant {
        require(to != address(0) && to != address(this), "Vault: invalid reward recipient");
        uint256 amount = claimableReward[token][msg.sender];
        require(amount != 0, "Vault: no reward");
        claimableReward[token][msg.sender] = 0;

        bool paid;
        if (token == address(0)) {
            paid = _transferNative(to, amount);
        } else if (token.code.length != 0) {
            paid = _tokenTransferAccepted(token, to, amount);
        }
        require(paid, "Vault: reward transfer failed");
        emit RewardClaimed(msg.sender, token, to, amount);
    }

                                                                                                                                                                     
    function receiveSweepFromLegacyVault(bytes calldata legacyWithdrawCalldata, address[] calldata rewardTokens)
        external
        nonReentrant
    {
        require(legacyVault != address(0) && legacyVault.code.length != 0, "Vault: no legacy vault");
        require(legacyWithdrawCalldata.length >= 4, "Vault: invalid legacy calldata");
        bytes4 selector = bytes4(legacyWithdrawCalldata[:4]);
        require(
            selector == LEGACY_WITHDRAW_SELECTOR || selector == LEGACY_WITHDRAW_WITH_HANDOVERS_SELECTOR,
            "Vault: disallowed legacy selector"
        );
        uint256 tokenCount = _validateSortedTokens(rewardTokens, MAX_WITHDRAWALS_PER_BATCH);

        uint256[] memory beforeBal = new uint256[](tokenCount);
        for (uint256 i; i < tokenCount; ++i) beforeBal[i] = _assetBalance(rewardTokens[i]);

        (bool withdrawOk, bytes memory withdrawRet) = legacyVault.call(legacyWithdrawCalldata);
        if (!withdrawOk) _revertWithData(withdrawRet, "Vault: legacy withdraw failed");

        uint256[] memory afterWithdrawBal = new uint256[](tokenCount);
        for (uint256 i; i < tokenCount; ++i) afterWithdrawBal[i] = _assetBalance(rewardTokens[i]);

        for (uint256 i; i < tokenCount; ++i) {
            address tok = rewardTokens[i];
            (bool claimOk, bytes memory claimRet) =
                legacyVault.call(abi.encodeWithSelector(LEGACY_CLAIM_REWARD_SELECTOR, tok, address(this)));
            if (!claimOk) _revertWithData(claimRet, "Vault: legacy claim failed");
            uint256 afterClaim = _assetBalance(tok);
            uint256 before = beforeBal[i];
            uint256 afterWithdraw = afterWithdrawBal[i];
            require(
                afterWithdraw >= before && afterClaim >= afterWithdraw && afterClaim > before,
                "Vault: no sweep received"
            );
            emit LegacySweepReceived(
                legacyVault, tok, afterClaim - before, afterWithdraw - before, afterClaim - afterWithdraw
            );
        }
    }

    function _verifyAndExecuteBatch(
        WithdrawalBatch calldata batch,
        Signature calldata signature,
        Signature calldata guardianSignature
    ) private {
        (bytes32 digest, uint256[] memory rewards) = _validateBatch(batch);
        require(batch.epoch == authorityNonce, "Vault: wrong epoch");
        require(verifySignature(P, signature.e, signature.s, digest), "Vault: invalid signature");
        require(
            verifySignature(G, guardianSignature.e, guardianSignature.s, digest), "Vault: invalid guardian signature"
        );
        _consumeAccrueAndExecute(batch, digest, rewards);
    }

    function _applyCertificates(HandoverCertificate[] calldata certificates) private {
        require(certificates.length <= MAX_HANDOVERS_PER_CALL, "Vault: too many handovers");
        for (uint256 i; i < certificates.length; ++i) {
            HandoverCertificate calldata c = certificates[i];
            require(
                c.fromEpoch != 0 && c.fromEpoch < type(uint64).max && c.toEpoch == c.fromEpoch + 1,
                "Vault: nonconsecutive handover"
            );
            if (i != 0) require(certificates[i - 1].toEpoch == c.fromEpoch, "Vault: broken handover chain");
            require(c.frozenNextBatchSeq != 0, "Vault: invalid cutoff");
            require(SchnorrSecp256k1EVM.validPubkey(c.newPx), "Vault: invalid public key");
            bytes32 digest = handoverDigest(c);
            if (c.toEpoch <= authorityNonce) {
                                                                                                         
                require(appliedCertificateDigest[c.toEpoch] == digest, "Vault: conflicting certificate");
                continue;
            }
            require(c.fromEpoch == authorityNonce, "Vault: missing prior handover");
            require(nextBatchSeq == c.frozenNextBatchSeq, "Vault: pending old batches");
            require(verifySignature(P, c.e, c.s, digest), "Vault: invalid pubupdate signature");
            require(
                verifySignature(G, c.guardianE, c.guardianS, digest), "Vault: invalid guardian pubupdate signature"
            );
            appliedCertificateDigest[c.toEpoch] = digest;
            _setAuthority(c.newPx, c.toEpoch);
        }
    }

    function _setAuthority(uint256 nextPx, uint256 nextNonce) internal {
        require(nextPx != G, "Vault: operator equals guardian");
        uint256 oldPx = P;
        P = nextPx;
        authorityNonce = nextNonce;
        emit PubChanged(oldPx, nextPx);
    }

    function _validateSortedTokens(address[] calldata tokens, uint256 maxLen)
        private
        pure
        returns (uint256 tokenCount)
    {
        tokenCount = tokens.length;
        require(tokenCount != 0 && tokenCount <= maxLen, "Vault: invalid reward tokens");
        for (uint256 i = 1; i < tokenCount; ++i) {
            require(uint160(tokens[i - 1]) < uint160(tokens[i]), "Vault: reward tokens not sorted");
        }
    }

    function _validateDeposit(uint256 amount, string calldata receiver) private pure {
        require(amount != 0, "Vault: empty amount");
        require(bytes(receiver).length != 0 && bytes(receiver).length <= 90, "Vault: invalid receiver length");
    }

    function _acceptFalseDepositReturn(address) internal view virtual returns (bool) {
        return false;
    }

    function _acceptFalseWithdrawalReturn(address) internal view virtual returns (bool) {
        return false;
    }

    function _assetBalance(address token) private view returns (uint256) {
        return token == address(0) ? address(this).balance : _balanceOf(token, address(this));
    }

    function _balanceOf(address token, address owner) internal view returns (uint256) {
        (bool ok, bytes memory result) =
            token.staticcall(abi.encodeWithSelector(bytes4(keccak256("balanceOf(address)")), owner));
        require(ok && result.length == 32, "Vault: balance query failed");
        return abi.decode(result, (uint256));
    }

    function _validateBatch(WithdrawalBatch calldata batch)
        internal
        view
        returns (bytes32 digest, uint256[] memory rewards)
    {
        require(batch.domain == WITHDRAW_DOMAIN, "Vault: wrong domain");
        require(batch.chainId == block.chainid && batch.vault == address(this), "Vault: wrong target");
        require(nextBatchSeq != type(uint256).max, "Vault: batch sequence exhausted");
        require(batch.batchSeq == nextBatchSeq, "Vault: wrong batch sequence");
        uint256 length = batch.items.length;
        require(length != 0 && length <= MAX_WITHDRAWALS_PER_BATCH, "Vault: invalid batch size");
        uint256 tokenCount = _validateSortedTokens(batch.rewardTokens, length);
        rewards = new uint256[](tokenCount);
        for (uint256 i; i < length; ++i) {
            WithdrawalItem calldata item = batch.items[i];
            require(item.requestId != bytes32(0), "Vault: empty request id");
            require(item.rewardIndex < tokenCount, "Vault: reward index out of range");
            require(item.token == batch.rewardTokens[item.rewardIndex], "Vault: invalid payment");
            uint256 fee = _withdrawalFee(item.grossAmount);
            require(item.grossAmount > fee, "Vault: invalid payment");
            require(!consumed[item.requestId], "Vault: already consumed");
            rewards[item.rewardIndex] += fee;
        }
        for (uint256 i; i < tokenCount; ++i) {
            require(rewards[i] != 0, "Vault: unreferenced reward token");
        }
        digest = keccak256(abi.encode(batch));
    }

                                                                                                   
    function _withdrawalFee(uint256 grossAmount) private pure returns (uint256) {
        return grossAmount / 10_000 + (grossAmount % 10_000 != 0 ? 1 : 0);
    }

    function _consumeAccrueAndExecute(WithdrawalBatch calldata batch, bytes32 digest, uint256[] memory rewards)
        internal
    {
        uint256 length = batch.items.length;
                                                                                                            
        for (uint256 i; i < length; ++i) {
            bytes32 requestId = batch.items[i].requestId;
            require(!consumed[requestId], "Vault: duplicate request");
            consumed[requestId] = true;
        }
        nextBatchSeq = batch.batchSeq + 1;
        uint256 tokenCount = batch.rewardTokens.length;
        for (uint256 i; i < tokenCount; ++i) {
            claimableReward[batch.rewardTokens[i]][msg.sender] += rewards[i];
        }

        for (uint256 i; i < length; ++i) {
            WithdrawalItem calldata item = batch.items[i];
            uint256 fee = _withdrawalFee(item.grossAmount);
            uint256 netAmount = item.grossAmount - fee;
            bool attemptSucceeded;
            if (item.to != address(0) && item.to != address(this)) {
                if (item.token == address(0)) {
                    attemptSucceeded = _transferNative(item.to, netAmount);
                } else {
                    attemptSucceeded = _attemptTokenTransfer(item.token, item.to, netAmount);
                }
            }
            emit WithdrawalAttempted(
                item.requestId, item.to, item.token, item.grossAmount, fee, netAmount, attemptSucceeded
            );
        }
        emit WithdrawalBatchExecuted(digest, batch.epoch, batch.batchSeq, msg.sender, length, tokenCount);
    }

                                                                                              
    function _transferNative(address to, uint256 amount) private returns (bool ok) {
        assembly { ok := call(NATIVE_CALL_GAS, to, amount, 0, 0, 0, 0) }
    }

    function _attemptTokenTransfer(address token, address to, uint256 amount) private returns (bool ok) {
        if (token.code.length == 0) return false;
        bytes memory data = abi.encodeCall(this.isolatedTokenTransfer, (token, to, amount));
        assembly {
            ok := call(TOKEN_ATTEMPT_GAS, address(), 0, add(data, 0x20), mload(data), 0, 0)
        }
    }

                                                                                                                             
    function isolatedTokenTransfer(address token, address to, uint256 amount) external {
        require(msg.sender == address(this), "Vault: only self");
        require(_tokenTransferAccepted(token, to, amount), "Vault: token transfer failed");
    }

    function _tokenTransferAccepted(address token, address to, uint256 amount) private returns (bool) {
        bool pinned = _acceptFalseWithdrawalReturn(token);
        uint256 beforeBalance = pinned ? _balanceOf(token, to) : 0;
        (bool callSucceeded, uint256 returnSize, uint256 returnWord) = _tokenTransferCall(token, to, amount);
        if (!callSucceeded || (returnSize != 0 && returnSize != 32)) return false;
        if (!pinned) return returnSize == 0 || returnWord == 1;
        uint256 afterBalance = _balanceOf(token, to);
        return returnWord <= 1 && afterBalance >= beforeBalance && afterBalance - beforeBalance == amount;
    }

    function _tokenTransferCall(address token, address to, uint256 amount)
        private
        returns (bool callSucceeded, uint256 returnSize, uint256 returnWord)
    {
        uint256 selector = uint32(TRANSFER_SELECTOR);
        assembly {
            let ptr := mload(0x40)
            mstore(ptr, shl(224, selector))
            mstore(add(ptr, 0x04), to)
            mstore(add(ptr, 0x24), amount)
            callSucceeded := call(TOKEN_CALL_GAS, token, 0, ptr, 0x44, 0, 0)
            returnSize := returndatasize()
            if and(callSucceeded, eq(returnSize, 0x20)) {
                returndatacopy(ptr, 0, 0x20)
                returnWord := mload(ptr)
            }
        }
    }

    function _revertWithData(bytes memory ret, string memory fallbackMsg) private pure {
        if (ret.length == 0) revert(fallbackMsg);
        assembly { revert(add(ret, 0x20), mload(ret)) }
    }

                                                                        
    receive() external payable {}
    fallback() external payable {
        revert("Vault: unknown selector");
    }
}

contract SchnorrExampleV4 is SchnorrVaultV4 {
    constructor(uint256 px, uint256 gx, uint256 epoch, uint256 dexChainId_, address legacyVault_)
        SchnorrVaultV4(px, gx, epoch, dexChainId_, legacyVault_)
    {}
}

contract SchnorrExampleTronV4 is SchnorrVaultV4 {
    address public immutable nonstandardToken;

    constructor(
        uint256 px,
        uint256 gx,
        uint256 epoch,
        uint256 dexChainId_,
        address legacyVault_,
        address token
    ) SchnorrVaultV4(px, gx, epoch, dexChainId_, legacyVault_) {
        require(token == address(0) || token.code.length != 0, "Vault: token has no code");
        nonstandardToken = token;
    }

    function _acceptFalseDepositReturn(address token) internal view override returns (bool) {
        return token == nonstandardToken;
    }

    function _acceptFalseWithdrawalReturn(address token) internal view override returns (bool) {
        return token == nonstandardToken;
    }
}
