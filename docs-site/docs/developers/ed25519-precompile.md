---
sidebar_position: 3
title: ed25519 precompile
---

# ed25519 precompile

Address `0x0000000000000000000000000000000000000E25` verifies ed25519 signatures. STAKING uses it
for consensus-key proofs of possession, and any contract may call it.

```solidity
interface IEd25519 {
    function verify(bytes32 publicKey, bytes calldata message, bytes calldata signature)
        external view returns (bool);
}
```

| Property | Value |
|---|---|
| Algorithm | RFC 8032 (Go `crypto/ed25519`, the same rule CometBFT uses) |
| Gas | `3,000 + 12 × ceil(input bytes / 32)` |
| Max input | 4,096 bytes |
| Malformed input | returns `false` (does not revert) |
| State | stateless and deterministic |

Example: check a registration proof of possession off-chain the same way STAKING does:

```text
message = "REGISTER" ‖ uint256(chainId) ‖ address(operator)
```
