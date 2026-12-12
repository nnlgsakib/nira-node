# Chain upgrades

There is no on-chain governance and no admin key (ADR-0005, ADR-0014). Every consensus change is a
coordinated upgrade that all validators agree on off-chain. Two kinds exist.

## 1. Fork (logic change scheduled in the binary)

Use for Nira's own state-machine changes: new system-contract code, parameter migrations.

1. Add a `Fork{Name, Height, Apply}` to `Forks` in `upgrades.go`. Released forks stay listed
   forever: a node syncing from genesis replays them at the same heights.
2. Release the binary well before `Height`. Operators upgrade at any time before it: the new
   binary runs old rules until `Height`, then applies the fork in the PreBlocker.

## 2. Binary switch at a halt height (dependency change)

Use when a dependency changes consensus rules (cosmos-sdk, cosmos/evm, CometBFT): the change cannot
be gated by height inside the binary, so every validator must switch binary at the same block.

1. Pick `H` (at least 24 h ahead, ideally just after an epoch boundary) and announce it with the new
   image tag.
2. Every node operator sets `halt-height = H` in `app.toml` (or starts with `--halt-height H`) and
   restarts. At `H` the node refuses the block: the log shows `halt per configuration height H`
   and `CONSENSUS FAILURE`. That is the planned halt: block `H` is not committed (state stays at
   `H-1`), and the process keeps running without making blocks.
3. Stop the node, swap the image to the new tag, set `halt-height = 0`, start. The new binary
   executes block `H`; the chain resumes once more than 2/3 of the committee is back.
4. A node that syncs from genesis later needs the old binary up to `H` (start it with
   `--halt-height H`, then switch), or restore from a snapshot taken at or after `H`.

Validators that miss the halt keep running the old binary and fail with a wrong app hash at the
first block whose result differs; they resync once switched.

### History

| Name | Height (testnet `nira_9988992-1`) | Change |
|---|---|---|
| v0.3.0 | to be announced | cosmos/evm v0.7.5 (security release, Osaka EVM rules, P256VERIFY at `0x100`), cosmos-sdk v0.54.5, CometBFT v0.39.4 |
