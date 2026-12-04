---
sidebar_position: 1
title: EVM and JSON-RPC
---

# EVM and JSON-RPC

Nira runs **Cosmos EVM** with the **Prague** rule set. Standard Ethereum tooling works unchanged.

## Compatibility

| | |
|---|---|
| Namespaces | `eth`, `net`, `web3`, `txpool`, plus `nira` (chain data) |
| Transaction types | legacy, EIP-2930, EIP-1559, EIP-7702 (as supported by Cosmos EVM) |
| Block hash | the CometBFT block hash, which is also `BLOCKHASH` and EIP-2935 history |
| Finality | blocks are final once committed (BFT); also see [checkpoint finality](../how-it-works/checkpoint-finality) |
| Only EVM txs | native Cosmos transactions are rejected |
| Fees | EIP-1559 fee market; all fees go to the reward reserve, none are burned |

:::note Block hashes
Use the `hash` field returned by `eth_getBlockByNumber`. Recomputing an Ethereum header hash
(go-ethereum's `Header.Hash()`) gives a different value on Cosmos EVM chains.
:::

## Foundry

```bash
forge create src/Counter.sol:Counter --rpc-url http://localhost:8545 --private-key $PK --broadcast
cast call <addr> 'number()(uint256)' --rpc-url http://localhost:8545
```

## Hardhat

```js
// hardhat.config.js
module.exports = {
  solidity: "0.8.30",
  networks: {
    niraLocal: { url: "http://localhost:8545", chainId: 9988991, accounts: [process.env.PK] },
    niraTestnet: { url: "https://<rpc>", chainId: 9988992, accounts: [process.env.PK] },
  },
};
```

## viem

```js
import { defineChain, createPublicClient, http } from 'viem';

export const nira = defineChain({
  id: 9988990,
  name: 'Nira Chain',
  nativeCurrency: { name: 'Nira', symbol: 'NIRA', decimals: 18 },
  rpcUrls: { default: { http: ['https://<rpc>'] } },
});
const client = createPublicClient({ chain: nira, transport: http() });
```

## Duty transactions are invisible to the EVM

Validator duty txs are not EVM transactions. They do not show up in `eth_getBlockByNumber`
transaction lists, and they do not consume block gas. Their effects show up as events from the
system contracts.

## Randomness

Do **not** use the committee seed or `block.prevrandao` as a source of randomness for
applications.
