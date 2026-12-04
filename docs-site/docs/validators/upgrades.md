---
sidebar_position: 4
title: Upgrades
---

# Upgrades

Nira has no on-chain governance and no admin key. Rule changes ship as **forks compiled into the
`nirad` binary and scheduled by block height**, the way Ethereum clients ship hard forks.

## How a fork works

Each release lists its forks in `upgrades.go`:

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

## Planned restarts

For changes that cannot be applied in place (a new store layout, a Cosmos SDK major version),
stop all nodes at an agreed height with `halt-height` in `app.toml`, `nirad export`, and restart
from the exported genesis. A restart from export keeps the exported validator set.
