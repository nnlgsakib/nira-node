---
sidebar_position: 2
title: Day-to-day operations
---

# Day-to-day operations

All operator actions are ordinary EVM transactions from the operator wallet to STAKING
(`0x…1000`) or RESERVE (`0x…1004`). The examples use `cast`; any wallet works.

```bash
export STAKING=0x0000000000000000000000000000000000001000
export RESERVE=0x0000000000000000000000000000000000001004
export RPC=https://<rpc>
```

## Claim rewards

In the explorer: **Consensus → My validator**, connect the operator wallet, **Claim rewards**. The same
page changes the duty address, unjails, exits and withdraws. From the command line:

```bash
cast send $RESERVE 'claim(uint64)' <id> --ledger --rpc-url $RPC
```

Only the operator can claim; the rewards go to the operator address.

## Unjail after a slash

When the node logs `jail period over but bond was slashed`, top the bond back up to 100,000:

```bash
cast send $STAKING 'unjail()' --value <100000 - bond>ether --ledger --rpc-url $RPC
```

After a downtime-only jail the bond is still full, and the node unjails itself.

## Replace the duty key

Do this when a node is lost, moved or compromised. On the new node:

```bash
nirad duty address --home ~/.nira        # new address
nirad duty pop --operator <operator> --evm-chain-id <id> --home ~/.nira   # proof
cast send $STAKING 'setDuty(address,bytes)' <newDutyAddress> <proof> --ledger --rpc-url $RPC
```

The old address stops working at once. It remains liable for double attestations at heights
before the change.

## Rotate the consensus key

Allowed while Pending or Active and **not seated**, at most once every `KEY_ROTATION_COOLDOWN`
epochs. You need a proof of possession by the new key over `"ROTATE" ‖ chainId ‖ operator`.
Generate the new `priv_validator_key.json` on the node, produce the signature with your tooling,
then:

```bash
cast send $STAKING 'rotateKey(bytes32,bytes)' <newKey> <pop> --ledger --rpc-url $RPC
```

Old keys are never reusable, and evidence signed by the old key still slashes.

## Exit and withdraw

```bash
cast send $STAKING 'requestExit()' --ledger --rpc-url $RPC
# after the next epoch end (and removal from the committee): Unbonding for UNBONDING_BLOCKS
cast send $STAKING 'withdraw()' --ledger --rpc-url $RPC
```

Keep the node running until the validator has left the committee. Leaving earlier counts as
downtime.

## Doppelgänger check

Two nodes with the same consensus key double-sign, and that loses the whole bond. This happens
when keys are copied to a second machine, or a backup or VM snapshot is started while the
original still runs (the copy does not know what the original signed). `nirad start` stops a
node before that can happen:

- **Presence.** Every validator node gossips a small message signed with its consensus key every
  3 s, with a random ID made at start. A node that sees its own key with another ID stops
  signing at once, keeps announcing for 20 s so the other copy stops too, then exits.
- **Pause.** After a start the node signs no vote or proposal for 20 s from the moment it has
  caught up, so two copies started together find each other before either signs.
- **Signatures.** A recent block carrying this key's signature at a height the node did not
  sign means a copy runs elsewhere: the node stops.

A stopped node logs `DOPPELGANGER: stopping so this node cannot double-sign` and exits with
status **3**. With `RestartPreventExitStatus=3` in the systemd unit (see
[Configure and run](../run-a-node/configure-and-run#systemd)) it stays down. Shut the other machine
down (or delete its keys) before you start this one again. A supervisor that restarts it anyway
(Docker restart policies cannot exclude an exit status) is safe but noisy: every start pauses,
sees the other copy and stops again, and the validator is jailed for downtime (no stake lost).

```toml
# app.toml
[nira]
doppelganger-check = true   # default
```

Limits:

- A restart costs about 20 s of votes (the pause).
- Copies must reach each other over the network. A copy cut off from the other one is caught by
  the signature check only after a block with its signature arrives, which can be after the
  first double sign.
- Off when `priv_validator_laddr` is set: an external signer (tmkms, Horcrux) keeps its own
  protection. It is the strongest setup: one signer, one record of what was signed.

## Upgrades

Parameter and contract changes ship only as **chain upgrades** (forks scheduled by height in the
binary). See [Upgrades](upgrades).
