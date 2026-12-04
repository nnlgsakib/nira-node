// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

/// Minimal ERC-20 for scripts/loadtest --erc20 (bytecode embedded in scripts/loadtest/token.go).
contract LoadToken {
    mapping(address => uint256) public balanceOf;

    event Transfer(address indexed from, address indexed to, uint256 value);

    constructor() {
        balanceOf[msg.sender] = type(uint128).max;
    }

    function transfer(address to, uint256 v) external returns (bool) {
        balanceOf[msg.sender] -= v;
        balanceOf[to] += v;
        emit Transfer(msg.sender, to, v);
        return true;
    }
}
