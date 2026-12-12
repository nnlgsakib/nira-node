---
sidebar_position: 4
title: Upgrades
---

# Upgrades

Nira has no on-chain governance and no admin key. Rule changes ship as **forks compiled into the
`nirad` binary and scheduled by block height**, the way Ethereum clients ship hard forks.

## How a fork works

Each release lists its forks in `app/upgrades.go`:

```go
var Forks = []Fork{
	{Name: "v2-staking-fix", Height: 1_250_000, Apply: func(ctx sdk.Context, app *NiraApp) error {
		return app.SetSystemCode(ctx, sysabi.Staking, stakingV2Code) // storage kept
	}},
}
```

- `Apply` runs once, in the PreBlocker of `Height`, before any transaction of that block.
- `SetSystemCode` replaces a system contract's runtime code and keeps its storage. The new code
  must keep the storage layout (append-only), or the fork migrates it in `Apply`.
- An error in `Apply` stops the node instead of letting it diverge.
- Released forks stay in the list forever: a node syncing from genesis replays them at the same
  heights. The node checks the schedule at startup (unique names, ascending heights, height ≥ 2).

## Operator procedure

1. The release is announced with its fork name and height, at least one week ahead.
2. Before the fork height, install the new binary and restart the node. The new binary runs the
   old rules until the fork height, so an early upgrade is safe.
3. A node still on the old binary at the fork height computes a different state and stops with an
   app-hash mismatch. Install the release and restart; it replays from its last block.

If more than 1/3 of the committee is still on the old binary at the fork height, the chain halts
until they upgrade.

## EVM rules

Which Ethereum fork rules the EVM runs (Shanghai, Cancun, Prague, Osaka, …) is pinned in the
binary (`config/evm.go`), not taken from library defaults, so updating a dependency never changes
EVM rules by itself. Like Ethereum, post-merge EVM forks switch by **block time**: a new EVM fork
is released with an announced time per network, and works like the forks above. Every Nira network
runs **Osaka** (P256VERIFY at `0x100`, CLZ, 16.7M gas cap per transaction) since v0.3.0. The node
logs the active one at startup: `EVM rules fork=Osaka`.

## Upgrades announced on chain

Some changes cannot be gated by height inside one binary (a new Cosmos SDK or cosmos/evm version):
every node must switch binary at the same block. For these, a release first ships a fork that
writes an **upgrade plan** (name and height) into the chain state. Every node then knows the
height, with nothing to configure:

1. Install the release that carries the plan before the fork height, as for any fork.
2. At the plan height every node stops by itself and logs
   `UPGRADE "<name>" NEEDED at height: <H>: <info>`. It also writes `data/upgrade-info.json`.
   This is the planned stop, not a crash.
3. Install the binary of the upgrade `<name>` and start. It applies the upgrade and continues.
   The chain resumes once more than 2/3 of the committee is back.

Starting the new binary *before* the plan height fails on purpose
(`BINARY UPDATED BEFORE TRIGGER`): keep the current binary until the stop.

### Automatic switch with Cosmovisor

[Cosmovisor](https://docs.cosmos.network/main/build/tooling/cosmovisor) restarts `nirad` with the
next binary as soon as the node stops for a plan, so nobody has to be awake at the plan height.

```bash
go install cosmossdk.io/tools/cosmovisor/cmd/cosmovisor@latest
export DAEMON_NAME=nirad DAEMON_HOME=$HOME/.nirad DAEMON_RESTART_AFTER_UPGRADE=true
cosmovisor init /usr/local/bin/nirad                    # current binary
cosmovisor add-upgrade <name> /path/to/new/nirad        # stage the next one when it is announced
cosmovisor run start --home $DAEMON_HOME                # instead of: nirad start
```

Cosmovisor keeps every binary under `$DAEMON_HOME/cosmovisor/` (`genesis/bin`,
`upgrades/<name>/bin`, `current` → active). Set `UNSAFE_SKIP_BACKUP=true` to skip its data backup
before switching (fast, but restore from a snapshot if the upgrade goes wrong). With
`DAEMON_ALLOW_DOWNLOAD_BINARIES=true` it downloads the binary from the plan's info, checksum
verified, when the release publishes one.

## Emergency switch at a halt height

Urgent fixes that cannot wait for a plan: every operator sets `halt-height = H` in `app.toml`
and restarts. At `H` the node logs `halt per configuration height H` and `CONSENSUS FAILURE`,
stops making blocks (block `H` is not committed) and keeps running. Stop it, install the new
binary, set `halt-height = 0`, start: the new binary executes block `H`.

A node that syncs from genesis later replays each old binary up to its switch height (Cosmovisor
does it from its `upgrades/` folder), or starts from a snapshot taken after the last switch.
