---
sidebar_position: 1
title: Become a validator
---

# Become a validator

You need:

- a synced node running on Linux ([Run a node](../run-a-node/build-and-install));
- an **operator wallet** holding **100,000 NIRA** plus a little gas. A hardware wallet is
  recommended; it never touches the server.

## 1. Get the node's duty address

```bash
nirad duty address --home ~/.nira
# 0x99fb90884A3c8e4e0faEf5D39Ad7E4fb27228795
```

This creates `config/duty_key.json` (mode 0600) if it does not exist. Back it up together with
`priv_validator_key.json`.

## 2. Build the registration transaction

```bash
nirad duty register-tx --operator 0xYourOperatorAddress --home ~/.nira
```

```json
{
  "chain_id": "nira_9988992-1",
  "cons_pub_key": "0xe675…023c",
  "data": "0xa58b2d2b…",
  "duty_address": "0xB1245f…",
  "from": "0xYourOperatorAddress",
  "to": "0x0000000000000000000000000000000000001000",
  "value": "100000000000000000000000"
}
```

`data` encodes `STAKING.register(consPubKey, proofOfPossession, dutyAddress, dutyProof)`. The proof of
possession is an ed25519 signature by the node's consensus key over
`"REGISTER" ‖ chainId ‖ operator`, and the duty proof is the node's duty key signing the operator address, so nobody can register your keys under another address.

## 3. Send it from the operator wallet

In the explorer: **Consensus → Become a validator**, connect the operator wallet, paste the JSON
and send. The page checks the operator, bond and chain before the wallet opens.

With Foundry and a hardware wallet:

```bash
cast send 0x0000000000000000000000000000000000001000 <data> \
  --value 100000ether --ledger --rpc-url https://<rpc>
```

Any wallet that can send raw calldata also works, for example MetaMask's "hex data" field. The
value must be **exactly** 100,000 NIRA.

## 4. What happens next

| When | Status | What your node does |
|---|---|---|
| immediately | **Pending** | `duty key not bound…` warning stops; it logs `validator duties enabled` |
| next epoch end | **Active** | attests every checkpoint (zero fee) and so joins the next draw list |
| a later epoch end | **Seated** (if drawn) | signs blocks, commits and reveals randomness |

Check progress:

```bash
curl -s localhost:1317/nira/v1/validators/0xYourOperatorAddress | jq
```

The node submits attestations and randomness itself as [validator messages](../how-it-works/validator-messages). No other process or funded node account is required.
