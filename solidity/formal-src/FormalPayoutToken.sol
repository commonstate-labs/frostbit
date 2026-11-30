// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;

                                                                          
                                                                                
                                                                     
                                                                    
contract FormalPayoutToken {
    mapping(address => uint256) public balanceOf;
    uint8 public mode;
    uint256 public shortfall;

    function configure(uint8 mode_, uint256 shortfall_) external {
        mode = mode_;
        shortfall = shortfall_;
    }

    function mint(address to, uint256 amount) external { balanceOf[to] += amount; }

    function transfer(address to, uint256 amount) external returns (bool) {
        uint8 selected = mode;
        if (selected == 5) revert("formal token revert");
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount > shortfall ? amount - shortfall : 0;
        if (selected == 0) return true;
        if (selected == 1) return false;
        assembly {
            switch selected
            case 2 { return(0, 0) }
            case 3 { mstore(0, 2) return(0, 32) }
            default { mstore(0, 1) mstore(32, 1) return(0, 64) }
        }
    }
}
