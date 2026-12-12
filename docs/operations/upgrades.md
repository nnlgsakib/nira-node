# Chain upgrades

There is no on-chain governance and no admin key (ADR-0005, ADR-0014). Every consensus change is a
coordinated upgrade that all validators agree on off-chain: adopting the release is the vote.
Operator-facing version: `docs-site/docs/validators/upgrades.md`.

| Change | Mechanism | Operators |
|---|---|---|
| Nira logic (system-contract code, parameters, migrations) | 1. Fork | upgrade any time before the height |
| EVM rules (next Ethereum fork) | 2. EVM fork time | upgrade any time before the time |
| Dependency change that alters consensus (cosmos-sdk, cosmos/evm, CometBFT), new module stores | 3. Plan (announced on chain) | upgrade before the plan fork; at the plan height the node stops by itself; switch binary (Cosmovisor does it) |
| Emergency, no time for a plan | 4. Halt height | set `halt-height`, switch at the halt |

## 1. Fork (logic change scheduled in the binary)

1. Add a `Fork{Name, Height, Apply}` to `Forks` in `app/upgrades.go`. Released forks stay listed
   forever: a node syncing from genesis replays them at the same heights.
2. Release the binary well before `Height`. Operators upgrade at any time before it: the new
   binary runs old rules until `Height`, then applies the fork in the PreBlocker.

## 2. EVM fork time

`config/evm.go` pins the EVM fork schedule (`EVMChainConfig`); cosmos/evm's defaults are not used.
Post-merge EVM forks switch by block time, as on Ethereum.

1. When a cosmos/evm update brings a new EVM fork, `TestEVMChainConfigPinned` fails: the library
   default moved. Do not copy it blindly.
2. Set the fork's field in `EVMChainConfig` to an announced future time per network
   (switch on `evmChainID`). If the fork changes precompiles, pick the precompile set by the
   active fork in `app/app.go` (today one fixed Osaka set). Update the test.
3. Release well before the time, like a fork. The node logs `EVM rules fork=<active>` at startup.

## 3. Plan announced on chain (binary switch)

For changes one binary cannot gate by height: every node must switch binary at the same block.

1. Release N (an ordinary fork release): add
   `Fork{Name: "plan-v0.4.0", Height: F, Apply: SchedulePlan("v0.4.0", H, info)}`.
   `info` may carry `{"binaries":{"linux/amd64":"<release tarball url>?checksum=sha256:<hex>"}}`
   so Cosmovisor can download the binary. Operators adopt N before `F`.
2. Release N+1: add `Upgrade{Name: "v0.4.0", Stores: ..., Migrate: ...}` to `Upgrades`, keep the
   plan fork listed. `Stores` adds/removes module stores at `H` (new modules). Keep every
   released Upgrade listed: x/upgrade refuses a binary without the last applied plan's handler.
3. At `F` every node writes the plan into state (`nirad q upgrade plan` shows it). At `H` every
   node on N stops by itself: `UPGRADE "v0.4.0" NEEDED at height: H` and `data/upgrade-info.json`
   (the process keeps running). Operators switch to N+1 (Cosmovisor does it automatically); N+1
   runs the handler at `H` and the chain resumes once more than 2/3 of the committee is back.
4. N+1 started before `H` stops with `BINARY UPDATED BEFORE TRIGGER`: keep N until the stop.
   `--unsafe-skip-upgrades H` skips a plan (recovery only, every node must agree).

## 4. Binary switch at a halt height (emergency)

1. Pick `H` and announce it with the new image tag.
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

| Name | Kind | Height (testnet `nira_9988992-1`) | Change |
|---|---|---|---|
| v0.3.0 | 4. halt height | 59973 (last old block 59972) | cosmos/evm v0.7.5 (security release, Osaka EVM rules, P256VERIFY at `0x100`), cosmos-sdk v0.54.5, CometBFT v0.39.4 |
