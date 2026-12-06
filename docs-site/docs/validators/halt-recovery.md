---
sidebar_position: 5
title: Halt recovery
---

# Halt recovery

Blocks stop when more than 1/3 of the committee is offline at once. Two mechanisms keep this rare
and short:

- **Eviction** (before a halt): a committee member that misses 150 blocks in a row (≈ 5 min) is
  replaced in the next block by a validator drawn from the ready pool. A chain that loses members
  one by one therefore keeps a full, online committee and does not drift toward the 1/3 limit.
- **Recovery** (after a halt): if no block is made for 30 minutes, the nodes restart the chain from
  its last state with a new committee. Nodes do this on their own by default; the manual procedure
  below does the same steps by hand.

No team key is involved. A restart needs duty-key signatures from more than 2/3 of the Active pool
and from more than 1/3 of the committee at the halt, and every node checks them before it starts.

## Automatic recovery

Settings in `app.toml`:

```toml
[nira]
recovery-auto = true            # default
recovery-halt-timeout = "30m"   # default; no block for this long ⇒ the node votes to recover
```

The node must run under a supervisor that restarts it when it exits (systemd `Restart=always`,
Docker `restart: unless-stopped`): recovery restarts the node twice. With systemd add
`RestartPreventExitStatus=3`, so a node stopped by the doppelgänger check stays down. Automatic recovery is off when
`create_empty_blocks = false`, because an idle chain would look halted.

What a node does, with H the last committed height:

1. **Detect.** No block for the timeout: it writes `<home>/recovery/state.json` and exits.
2. **Vote and lock** (before CometBFT starts again): it exports the state at H, builds the recovery
   genesis, signs the recovery digest with its duty key (local key or remote signer), and **locks
   its consensus key**: `data/priv_validator_state.json` is set to the highest possible height, so
   CometBFT refuses to sign anything on the halted chain. The real file is kept in
   `<home>/recovery/`.
3. **Collect.** It runs on the halted chain only to gossip recovery votes with its peers and count
   the votes for the same height and state hash. Votes are never put into blocks.
4. **Restart.** At the quorum it writes the signatures into the genesis and restarts: `data` is
   moved to `data.halt-H`, the old genesis is kept as `genesis.json.halt-H`, the real signing state
   is restored, and the recovered chain starts at H+2.

If the halted chain makes a block above H while a node is locked (the missing validators came
back), the node unlocks itself, deletes its recovery files and restarts normally.

A node that was offline during the vote joins when it starts again: the recovered nodes re-send
the quorum votes every 10 s for about a day. When the votes it receives for its own last height
reach the quorum, it starts its own recovery at once instead of waiting for its halt timeout,
counts those votes with its own and follows the recovered chain like the others (about 20 s on the
localnet). Until then its recovered peers drop it for its old-chain messages and it reconnects
immediately, which floods both logs with `should be lower than initial height`; that stops when it
joins.

A node whose last signature is a precommit for a block above H does **not** vote: that block may
be committed somewhere. It logs `not voting — operators must decide` and waits.

Every restart of the recovery (export, vote, recovered chain) goes through the 20 s signing pause
of the [doppelgänger check](operations#doppelgänger-check). A validator that comes back after a
halt has its halt timeout minus that pause, minus catching up, to sign the next block before it
votes for a recovery itself.

### Logs

```
halt recovery: no block for the halt timeout; restarting to vote   halt_height=…
halt recovery: voted and locked the consensus key; collecting votes   state_hash=…
halt recovery: vote   validator=… votes=… active=…
halt recovery: quorum reached; restarting into the recovered chain
halt recovery: recovered genesis installed; starting the recovered chain   initial_height=…
halt recovery: the halted chain made a block; recovery abandoned
```

### Unlock by hand

`nirad recovery unlock --home <home>` restores the signing state and deletes the recovery files.
Use it only when the operators agree that the halted chain continues and the recovery is
abandoned. The node's vote may already be with other nodes; restarting the halted chain while a
recovery can still reach its quorum risks two chains.

## Manual procedure

Let H be the last committed height (`nirad status` on any node).

1. **Stop and export.** Every operator stops the node and exports the state:
   ```bash
   nirad export --home <home> --output-document exported.json
   ```
2. **Prepare.** A coordinator (any operator) builds the recovery genesis:
   ```bash
   nirad recovery prepare exported.json --halt-height H -o recovery.json --home <home>
   ```
   Run it on the stopped node: it reads the time and hash of block H from the node's block store.
   It adds a recovery record, sets `initial_height` to H+2, sets `genesis_time` to one second after
   block H (InitChain refuses any other time) and empties the genesis validators. H+1 is skipped
   because validators may already have voted on it before the halt.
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
- It requires distinct Active signers with `3 × signers > 2 × activeCount`, and more than 1/3 of
  the committee at H among them. Otherwise the node stops with
  `recovery: N valid signatures, need more than 2/3 of M active validators` or
  `recovery: N of M committee members signed, need more than 1/3`.
- `COMMITTEE.recover` seats up to 100 validators drawn from the **whole Active pool**, with the seed
  `keccak256(mix ‖ "RECOVERY" ‖ chainId ‖ H)`. The signatures authorize the restart but do not
  decide who is seated, so nodes holding different valid sets of signatures start the same chain.
  Previous members who were not drawn are unseated without jail or slash.

### Why this is safe

The halted chain needs more than 2/3 of its committee to sign its next block. More than 1/3 of
that committee signed the recovery and locked their keys (or stopped their nodes, in the manual
procedure), so the halted chain cannot continue while the recovered one runs, unless validators
sign on both, which already breaks the BFT assumption of fewer than 1/3 faulty validators.

## After the restart

Validators that stay offline are handled by the normal rules: eviction replaces drawn members that
do not sign, the inactivity rule jails them (0 %), and a validator that had committed randomness
for the next epoch and does not reveal it in that epoch loses 1 % (missed reveal). They return with
`unjailByDuty` or `unjail` once their node is back.
