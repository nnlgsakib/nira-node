---
sidebar_position: 5
title: Halt recovery
---

# Halt recovery

Blocks stop when more than 1/3 of the committee is offline. If those validators do not come back,
the pool restarts the chain from its last state with a new committee. No team key is involved:
the restart needs duty-key signatures from more than 2/3 of the Active pool, and every node
checks them before it starts.

## Procedure

Let H be the last committed height (`nirad status` on any node).

1. **Stop and export.** Every operator stops the node and exports the state:
   ```bash
   nirad export --home <home> --output-document exported.json
   ```
2. **Prepare.** A coordinator (any operator) builds the recovery genesis:
   ```bash
   nirad recovery prepare exported.json --halt-height H -o recovery.json
   ```
   This adds a recovery record, sets `initial_height` to H+2 and empties the genesis validators.
   H+1 is skipped because validators may already have voted on it before the halt.
3. **Compare.** Every operator runs `prepare` on their own export and compares the printed
   `state_hash` with the coordinator's file (`nirad recovery hash recovery.json`). Sign only if
   they match.
4. **Sign.** Every operator whose node will run signs with its duty key:
   ```bash
   nirad recovery sign recovery.json --home <home>
   ```
5. **Collect.** The coordinator adds the signatures and publishes the file:
   ```bash
   nirad recovery add-signatures recovery.json 0x… 0x… …
   ```
6. **Restart.** Every operator resets the node data, installs the file as genesis and starts:
   ```bash
   nirad comet unsafe-reset-all --home <home>
   cp recovery.json <home>/config/genesis.json
   nirad start --home <home>
   ```

## What the chain does at start

- It recovers each signature over
  `keccak256("nira-recovery-v1" ‖ chainId ‖ H ‖ sha256(state without signatures))` and maps it to
  a validator through its duty address. Signatures over a different state do not count.
- It requires distinct Active signers with `3 × signers > 2 × activeCount`. Otherwise the node
  stops with `recovery: N valid signatures, need more than 2/3 of M active validators`.
- `COMMITTEE.recover` seats up to 100 validators drawn **only from the signers**, with the seed
  `keccak256(mix ‖ "RECOVERY" ‖ chainId ‖ H)`. Previous members who were not drawn are unseated
  without jail or slash.

## After the restart

Validators that stay offline are handled by the normal rules: the inactivity rule jails them
(0 %), and a validator that had committed randomness for the next epoch and never reveals it loses
1 % (missed reveal). They return with `unjailByDuty` or `unjail` once their node is back.
