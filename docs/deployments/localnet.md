# Deployment record — 10-node Docker localnet (devnet)

- Network: `nira_9988991-1`, EVM chain id 9988991 (devnet, ADR-0011), contracts profile `devnet`
  (committee 7, rotation 2, max change 2, epoch 60 blocks, checkpoint every 30, jail 2 epochs)
- Date: 2026-12-04 · Docker Desktop 29.5.2 on Windows 11 · image `nirachain/nirad:dev` (go 1.25, cgo, debian bookworm-slim, non-root uid 10001)
- Topology: 10 nodes (`node0`–`node9`, full mesh; each node's home in a named Docker volume, seeded read-only from the generated dir), 10 agents (`nirad agent`), Prometheus (`:9090`); node0 exposes 26657, 8545/8546, 1317, 26660
- Genesis: 7 genesis validators (nodes 0–6). Nodes 7–9 join at runtime with `nirad agent --register`. Fixed supply 510,000,000 NIRA (asserted by the generator); admin = throwaway key `localnet/admin.key`

## Run it
```bash
cd chain/contracts && FOUNDRY_PROFILE=devnet forge build && cd ..     # devnet contracts -> out-devnet
go build -o nirad ./cmd/nirad                                          # host binary, used only to generate homes
docker build -t nirachain/nirad:dev .
python scripts/localnet.py --bin ./nirad --out ../localnet --nodes 10 --genesis-validators 7 --docker
cd ../localnet && docker compose up -d
curl -s localhost:1317/nira/v1/consensus | jq          # explorer; Prometheus on http://localhost:9090
docker compose logs -f node0 | grep 'module=nira'       # consensus log
docker compose down                                     # stop (add -v and delete ../localnet to reset)
```

## Results (all pass)
| Check | Result |
|---|---|
| Network up | 10 nodes, 9 peers each; CometBFT set = contract committee (7 keys, compared by pubkey) |
| Runtime registration (Q14) | nodes 7–9 `register` with a real ed25519 proof of possession at height 5 → pending → active at epoch 1 |
| Ready + draw + rotation | epoch 2 draw added ids 9, 10 and rotated out 1, 2 (`CommitteeChanged` logged, CometBFT updates applied) |
| Randomness | 7/7 seated validators commit and reveal every epoch; mix advances |
| Checkpoint finality | every 30 blocks; 10/10 attestations, finalized within the window (e.g. 180, 210, …, 360) |
| Downtime chaos | stopped seated validator 6 (node5) at height 220 → missed its reveal (1 % no-reveal slash, bond 99,000) → jailed until epoch 6 at the epoch-5 boundary, removed, replaced by ids 1, 2; committee stayed 7; finality continued with 9/10 |
| Recovery | node5 restarted, operator funded 5,000 NIRA by admin; agent `unjail` (top-up to 100,000) at epoch 6 and `signalReady` for epoch 7 → active, drawable |
| Bridge | `failed_epoch_transitions` 0, `failed_block_calls` 0 over the run |
| Supply | `nira_supply.total` = 510,000,000 × 10¹⁸ exactly |
| Epoch transition | 0.46 M gas, 1.4 ms |
| Explorer load | 2,000 mixed REST requests, 64 concurrent: 1,850 req/s, p50 33 ms, p99 52 ms, 0 errors (through the Docker Desktop port proxy); cold `/consensus` 24 ms |

## Run 2 — soak to height 708 (11 epochs), named volumes
Run 1 used bind mounts: at height ~371 two validators (nodes 1, 6) halted with
`open /nira/home/data/cs.wal/wal: permission denied` (CometBFT WAL on a Windows bind mount), were
jailed for downtime, and the committee ran with 6 for one epoch. Fix: node data in named volumes.
Run 2 with the fix:

| Check | Result |
|---|---|
| Liveness | all 10 nodes at 706–708 when sampled; 0 `permission denied` / `CONSENSUS FAILURE` lines in any log |
| Rotation | committee changed every epoch from 2 on (e.g. +8,10 −1,2; +9 −3; +1,2 −6,4 …); always 7 seats |
| Chaos | node5 stopped at 226 → validator 6 jailed at 300 (no-reveal slash 1 %, bond 99,000) → restarted at 315, funded, agent unjailed at 497, redrawn at 600 |
| End state | epoch 11, committee 7, all 10 validators active with 100,000 bond, finalized 690 (lag 18), bridge failures 0, supply exactly 510,000,000 NIRA |

## Notes
- The ready list is locked one epoch ahead (K4): `signalReady` in epoch E makes a validator drawable at the end of epoch E+1, so after simultaneous failures the committee can run underfilled for one epoch.
- Block interval ~4–5 s with `timeout_commit = 1s`: Docker Desktop on Windows (10 nodes in one VM); not representative of Linux hosts.
- `nira_checkpoints` returns only the last 2 checkpoints: the contract prunes checkpoints older than 2 intervals (except the last final one), by design.
- An operator needs NIRA beyond gas to unjail after a slash (top-up = 100,000 − bond); the agent logs and retries until funded.

## Run 3: in-node zero-fee duties (ADR-0013), no agents, soak to height 716
Same topology without agent containers. Nodes 7–9 were registered from operator wallets with
`nirad duty register-tx` + `cast send`.

| Check | Result |
|---|---|
| Duties | `nira_duties_total` on node0: attest 222 ok, commit 83 ok, reveal 75 ok, **0 failed**; all zero-fee |
| Readiness from attestations | ids 8, 9 drawn at epoch 2 with no `signalReady` transaction |
| Rotation | committee changed every epoch from 2 on; always 7 seats |
| Chaos | node5 stopped at 223 → id 6 missed its reveal: 1 % slash, jailed at 300 → restarted at 317 → operator `unjail()` with a 1,000 NIRA top-up at 368 → redrawn at 480 |
| End state | all 10 nodes at 714–716; epoch 11; 10 active, all bonds 100,000; supply exactly 510,000,000 NIRA |
| Logs | per-block `nira block` line; 63 ERR lines, all p2p dial/lookup noise at startup and around the node5 restart; no consensus or duty errors |
