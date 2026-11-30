// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

import {SchnorrExampleV3} from "../contracts/SchnorrVaultV3.sol";

                                                                                          
                                                                                 
                                                                                                        
library FormalNativeReturnBombFactory {
    uint256 internal constant MAX_NATIVE_RETURN_BOMB_BYTES = 142_816;
                                                                                  
    bytes internal constant RETURN_BOMB_INITCODE = hex"6662022de06000f360005260076019f3";
    bytes internal constant REVERT_BOMB_INITCODE = hex"6662022de06000fd60005260076019f3";

    function deployMaxReturnBomb() internal returns (address bomb) {
        bytes memory code = RETURN_BOMB_INITCODE;
        assembly { bomb := create(0, add(code, 0x20), mload(code)) }
        require(bomb != address(0), "deploy return bomb failed");
    }

    function deployMaxRevertBomb() internal returns (address bomb) {
        bytes memory code = REVERT_BOMB_INITCODE;
        assembly { bomb := create(0, add(code, 0x20), mload(code)) }
        require(bomb != address(0), "deploy revert bomb failed");
    }
}

                                                                                                         
contract FormalZeroReturnGasBurner {
    fallback() external payable {
        assembly {
            for {} gt(gas(), 120) {} {}
            return(0, 0)
        }
    }
}

                                                                                                              
contract FormalZeroRevertGasBurner {
    fallback() external payable {
        assembly {
            for {} gt(gas(), 120) {} {}
            revert(0, 0)
        }
    }
}

                                                                                     
contract FormalReentrantNativeReceiver {
    address public target;
    bytes public callbackData;
    bool public revertAfter;
    bool public reenterSucceeded;

    function configure(address target_, bytes calldata callbackData_, bool revertAfter_) external {
        target = target_;
        callbackData = callbackData_;
        revertAfter = revertAfter_;
    }

    receive() external payable {
        (bool ok, ) = target.call(callbackData);
        reenterSucceeded = ok;
        bool shouldRevert = revertAfter;
        assembly {
            if shouldRevert { revert(0, 1024) }
            return(0, 1024)
        }
    }
}

                                                                 
                                                                     
                                                                                       
contract FormalSymbolicNativeReceiver {
    uint8 public mode;
    address public vaultTarget;
    bool public reenterSucceeded;
    uint256 public calls;

    function configure(uint8 mode_, address vaultTarget_) external {
        mode = mode_;
        vaultTarget = vaultTarget_;
        reenterSucceeded = false;
    }

    receive() external payable {
        calls += 1;
        uint8 m = mode;
        if (m == 4) {
            (bool ok, ) = vaultTarget.call(abi.encodeWithSignature("claimReward(address,address)", address(0), address(this)));
            reenterSucceeded = ok;
        } else if (m == 5) {
            (bool ok, ) = vaultTarget.call(
                abi.encodeWithSignature("isolatedTokenTransfer(address,address,uint256)", address(0), address(this), 1)
            );
            reenterSucceeded = ok;
        }
        assembly {
            switch m
            case 0 { return(0, 0) }
            case 1 { return(0, 256) }
            case 2 { revert(0, 0) }
            case 3 { revert(0, 256) }
            case 4 { return(0, 256) }
            default { revert(0, 256) }
        }
    }
}

                                                                               
                                                                          
contract FormalVaultNativeHarness is SchnorrExampleV3 {
    constructor(uint256 px, uint256 py, uint256 gx, uint256 gy, uint256 epoch, uint256 dexChainId_)
        SchnorrExampleV3(px, py, gx, gy, epoch, dexChainId_) {}

    function executeValidatedUncheckedSig(WithdrawalBatch calldata batch) external nonReentrant {
        (bytes32 digest, uint256[] memory rewards) = _validateBatch(batch);
        require(batch.epoch == authorityNonce, "Vault: wrong epoch");
        _consumeAccrueAndExecute(batch, digest, rewards);
    }

    function seedNativeReward(address broadcaster, uint256 amount) external {
        claimableReward[address(0)][broadcaster] = amount;
    }
}
