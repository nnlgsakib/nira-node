# Deployment record — 10-node Docker localnet (devnet)

- Network: `nira_9988991-1`, EVM chain id 9988991 (devnet, ADR-0011), contracts profile `devnet`
  (committee 7, rotation 2, max change 2, epoch 60 blocks, checkpoint every 30, jail 2 epochs)
- Date: 2026-12-04 · Docker Desktop 29.5.2 on Windows 11 · image `nirachain/nirad:dev` (go 1.25, cgo, debian bookworm-slim, non-root uid 10001)
- Topology: 10 nodes (`node0`–`node9`, full mesh; each node's home in a named Docker volume, seeded read-only from the generated dir), 10 agents (`nirad agent`), Prometheus (`:9090`); node0 exposes 26657, 8545/8546, 1317, 26660
- Genesis: 7 genesis validators (nodes 0–6). Nodes 7–9 join at runtime with `nirad agent --register`. Fixed supply 510,000,000 NIRA (asserted by the generator); admin = throwaway key `localnet/admin.key`

## Run it
```bash
cd contracts && FOUNDRY_PROFILE=devnet forge build && cd ..     # devnet contracts -> out-devnet
go build -o nirad ./cmd/nirad                                          # host binary, used only to generate homes
docker build -t nirachain/nirad:dev .
python scripts/localnet.py --bin ./nirad --out ./localnet --nodes 10 --genesis-validators 7 --docker
cd ./localnet && docker compose up -d
curl -s localhost:1317/nira/v1/consensus | jq          # explorer; Prometheus on http://localhost:9090
docker compose logs -f node0 | grep 'module=nira'       # consensus log
docker compose down                                     # stop (add -v and delete ./localnet to reset)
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

### Run 3, extended soak: height 6,746 (2 h 16 min)
Same network left running, no further intervention after the node5 chaos at heights 223–368.

| Check | Result |
|---|---|
| Uptime | all 10 nodes and Prometheus up 2 h 16 min, healthy; 06:57 → 09:13 UTC |
| Blocks | 6,746 blocks, mean 1.21 s (devnet `timeout_commit` 1 s); `nira_last_commit_signers` 7/7 |
| Epochs | 112 epoch transitions, 0 failed (`failed_epoch_transitions` 0, `failed_block_calls` 0); transition gas 364,530 (cap 30 M) |
| Rotation | 165 members added and 165 removed over 112 epochs; committee always 7 |
| Duties (node0) | attest 2,232 / commit 790 / reveal 782, **0 failed** |
| Finality | latest checkpoints 6,720 and 6,750 final with 10/10 attestations; lag 26 blocks |
| Slashes | only the induced one: 1,000 NIRA `no_reveal` (id 6); no downtime or double-sign |
| End state | 10/10 active, every bond 100,000; supply exactly 510,000,000 NIRA; 205,903 NIRA accrued, unclaimed |
| Logs | 4–6 ERR lines per node, all p2p dial/peer errors from startup and the node5 restart; no panics |

## Gap-closing run (2026-12-04)

Docker localnet, devnet profile, 9 nodes (7 genesis validators, 2 registered at runtime), image built
from the working tree. Fee floor 1 gwei: registrations paid 1 gwei + 1 wei.

| Check | Result |
|---|---|
| Load (`go run ./scripts/loadtest`, one RPC node) | 150 tx/s offered: 9,000/9,000 included; 500 tx/s offered: 30,000/30,000 included, 0 rejected, 441 tx/s over the run incl. drain, 9.3 Mgas/s, inclusion p50 3.2 s / p99 3.6 s |
| Inactivity | node8 (id 9, unseated) stopped at h≈40; jailed kind `inactivity`, 0 NIRA, bond intact; restarted, unjailed by duty at h≈360 |
| Halt | 3 of 7 seated nodes stopped ⇒ height frozen at 375 |
| Recovery | export at 375, `prepare` (initial height 377, no genesis validators), 7 of 9 Active signed; chain resumed at 377, committee = the 7 signers [1,2,3,4,5,8,9], supply exactly 510 M |
| Recovery refused | 6 of 9 signatures: `recovery: 6 valid signatures, need more than 2/3 of 9 active validators`; one balance moved by 1 anira with all 7 signatures: `0 valid signatures` |
| Restart from export | export at 431, all nodes reset, resumed at 432 with the same committee; checkpoints 450 and 480 final |
| Offline through the halt | ids 6, 7 (never restarted) jailed after the restart with the 1 % missed-reveal slash (2,000 NIRA total), as specified |

## Chaos run (2026-12-04)

Docker localnet, devnet profile, 9 nodes, 7 genesis validators (all seated).

| Fault injected | Result |
|---|---|
| Partition: 2 of 7 validators disconnected (`docker network disconnect`) for 30 s | majority kept committing (31 → 42); minority stalled at 31; after reconnecting, all nodes had identical block and app hashes at h=53 |
| Partition: 3 of 7 disconnected (4/7 left, below 2/3) | both sides stopped at 62 (no fork); after reconnecting, blocks resumed by themselves (85 within 40 s), identical hashes |
| Double sign: validator 2's consensus key copied to a second node | CometBFT `DuplicateVoteEvidence` at h=120; validator 2 tombstoned, 100,000 NIRA to RESERVE, removed from the committee and the CometBFT set (6) at the next epoch |
| Double attest: validator 4's duty key signed two hashes for checkpoint 180, reported by an unrelated account through `reportDoubleAttest` | validator 4 tombstoned, 100,000 NIRA to RESERVE; the same signatures reported for another id revert |
| After all four | committee of 5 kept finalizing checkpoints (210, 240: 5/5); supply exactly 510,000,000; no panic, consensus failure or app-hash mismatch in any node log |

## Halt tolerance run (2026-12-05)

Docker localnet, devnet profile (committee 7, epoch 60, `EVICT_AFTER` 15), 11 nodes, 7 genesis validators;
`[nira] recovery-halt-timeout = "60s"`; Docker restart policy as the supervisor.

| Step | Result |
|---|---|
| Eviction: validator 3 stopped | replaced by validator 8 at block 202 (15 blocks after its last signature), not jailed; a second eviction in the same epoch used the rest of the budget and the epoch-end draw at 240 changed nothing (max_change 2); finality kept going, 7/7 attesting |
| Lock: node1 isolated from the network | after 60 s it exported, voted and locked (`priv_validator_state` height 2⁶³−1); CometBFT refused to sign (`height regression. Got 215, last height 9223372036854775807`); on reconnect it saw a block above H, restored the real state (height 181), deleted the recovery files, restarted and signed again (7/7) |
| Halt: 4 of 7 seated validators stopped at H = 214 | every running node exported the same state hash (`0x1d722a8d292f…`); 7 of 11 Active voted: no quorum (needs > 2/3), all stayed locked and waiting |
| Quorum: node1 started | 8 votes; every voting node wrote the recovered genesis and restarted into it at H+2 = 216; seated [1, 2, 3, 8, 9, 10, 11] drawn from the whole Active pool |
| Late nodes: the 3 nodes down for the whole vote started | each caught up to H, timed out, voted, received the quorum from the relayed votes and joined the recovered chain; all 11 nodes identical block and app hash at 852 |
| After | supply exactly 510,000,000; checkpoint 840 final, 7/7 signing; offline validators 4, 5, 6 jailed (missed reveal for the commits made before the halt) |

Found and fixed during the run:
- the first build drew the recovered committee from the signers, so a node that counted its own late vote got
  a different validator set (`validator address mismatch`) and could not sync; `recover` now draws from the whole
  Active pool, so any valid signature set gives the same chain (INV-COMM-9);
- after a restart without a new block the SDK query context has no height; recovery views read at H explicitly
  (`Explorer.ViewAt`);
- validator 7 voted but reached the quorum 4 minutes after the others (it missed the last votes) and arrived after
  the epoch's reveal window: 1 % missed-reveal slash. A node now gossips every vote once more and waits 5 s before
  it restarts on the quorum. Not re-run since; listed as a residual risk.

ERC-20 load (`--erc20`, mainnet profile, during the soak below): 24,000/24,000 transfers applied at 80/s
on top of 100 native tx/s, 179 tx/s mixed, inclusion p50 3.1 s / p95 6.3 s (2 s blocks).

## Halt recovery with an explorer attached (2026-12-05)

`localnet.py --nodes 11 --genesis-validators 7 --docker --explorer` (Blockscout v9.0.2 on node0),
nodes 7–10 registered, `recovery-halt-timeout = "60s"`, 3 of 7 seated validators stopped at once.

First run (before the fix), halt at 373, automatic recovery into 375:
- block 375 carried the chain's launch time (01:59:38, 8 minutes before block 373): the recovery
  genesis kept the original `genesis_time`, so `block.timestamp` went back;
- its parentHash was 0 and 374 did not exist: Blockscout's realtime fetcher failed on 375
  (`one_consensus_child_per_parent`), 375 stayed unindexed, and the catch-up fetcher retried 374 (and
  block 0) in a loop with no backoff, about 90 requests/s until the host ran out of sockets
  (`eaddrnotavail`).

Fixes: the recovery record carries the halt block's time and hash, `genesis_time` = halt time + 1 s
(checked at InitChain); JSON-RPC serves an empty gap block at H+1 linking H to H+2, with
`eth_getBalance` there read from the recovery genesis; Blockscout gets `FIRST_BLOCK=1`.

Third run (fixed), halt at 127, recovered about 90 s later:

| Block | RPC = Blockscout hash | Parent | Time |
|---|---|---|---|
| 126 | 0x5194… | 0x5ade… | 02:39:25 |
| 127 (H) | 0x425a… | 0x5194… | 02:39:26 |
| 128 (gap) | 0x28e4… | 0x425a… | 02:39:27 |
| 129 (first recovered) | 0xebfa… | 0x28e4… | 02:39:27 |
| 130 | 0x0f64… | 0xebfa… | 02:41:36 |

Blockscout: blocks 1–196 contiguous, 0 missing ranges, 0 non-consensus blocks, 0 errors or warnings
in its log, the pages for 127/128/129 served. STAKING balance at 128 (genesis) = at 129. Supply
exactly 510M. A manual `recovery prepare` on stopped node1 produced the same state hash
(0x0fb4…254d) and `genesis_time` as node0's automatic recovery. (The second run, before the
balance fix, logged a balance fetch at the gap block failing 40 times a minute; it stopped after the
fix.)

## Repeated recoveries and late join (2026-12-05)

Same 11-node network, three more halts (3 of 7 seated stopped each time), Blockscout attached.

| Halt | Running nodes' restart spread | Late nodes (stopped through the vote) | Result |
|---|---|---|---|
| 127 (above) | 8.2 s | joined after their 60 s timeout | all 11 identical; ids 2–4 lost 1 % (offline) |
| 1674 | 0.25 s | joined after their 60 s timeout (≈ 100 s) | all 11 identical; ids 5–7 lost 1 % (offline); no running validator slashed over 2 epochs |
| 2507 | — | timeout 30 min; joined after **50 s** (early join, before the saved votes) | all 11 identical; late nodes not slashed |
| 2662 | 0.47 s | timeout 30 min; joined after **19 s** (early join, saved votes, 10 s re-gossip) | all 11 identical; supply exact |

Found and fixed:
- **Reconnect storm.** A late node still on the halted chain sends consensus messages for H+1; every
  recovered node drops it (`should be lower than initial height`) and CometBFT redials persistent
  peers at once: ≈ 500 reconnects/s per recovered node, 76,000 log lines on node0 for two late
  joins. With the default 30 min halt timeout this would last 30 min. A late node now starts its
  recovery as soon as the relayed votes for its height reach the quorum: storm 4,368 lines (19 s),
  none after it joined.
- **Blockscout empty-blocks sanitizer** crashed every 10 s on blocks the recovered explorer node no
  longer serves: disabled (`INDEXER_DISABLE_EMPTY_BLOCKS_SANITIZER`).
- **Blockscout catch-up loop on a block lost before the recovery** (1640, lost when every container
  was stopped mid-import): ≈ 340 retries/s until `BLOCK_RANGES=2663..latest`; afterwards no loop and
  the blocks missed during the Blockscout restart were filled.

Also seen: stopping every node at once and starting them again resumed the chain at the same height
with no recovery vote; with only 5 of 11 votes the running nodes stayed locked and waited (30 min)
until the missing voters timed out and voted.

## Mainnet-profile soak (2026-12-04 22:03 – 2026-12-05 01:07)

Docker Desktop (one Windows host), mainnet profile (committee 100, epoch 1,800, checkpoint interval 300), 9 nodes,
7 genesis validators + 2 registered during the run. 9 rounds × 20 min of `scripts/loadtest` at 100 native tx/s
(40 senders), one random node restarted between rounds (node7 ×3, node3 ×2, node6 ×2, node4, node8).

| Result | Value |
|---|---|
| Transactions | 1,080,000 sent, 0 rejected, all included (plus 24,000 ERC-20 transfers in round 1) |
| Throughput / latency per round | 99.3–99.5 tx/s, 2.09 Mgas/s; inclusion p50 3.12–3.16 s, p95 3.18–3.26 s, p99 6.34–6.39 s |
| Block time | 4,711 blocks in 3 h 4 min: 2.34 s average (`timeout_commit` 2 s plus execution of ~200 tx per block on a shared host) |
| Finality | every checkpoint final; last 4,500 with 9/9 attestations (quorum 7) |
| Supply | exactly 510,000,000 NIRA at the end (reserve grew by the fees of 1.1 M transactions) |
| Logs | no panic, consensus failure or app-hash mismatch on any node; ERR lines are peer disconnects and shutdowns of the restarted nodes |

Found: a stopped node printed the full CLI usage after `Error: context canceled`; fixed (`SilenceUsage` once the
arguments are parsed).

## Doppelgänger run (2026-12-06)

Docker localnet, devnet profile, 11 nodes, `[nira] doppelganger-check = true` (default),
`recovery-halt-timeout = "60s"`.

| Step | Result |
|---|---|
| All 11 nodes restarted at once | every validator paused signing 20 s after catching up, then signed; blocks resumed, no false stop |
| Copy of node9 (validator 10) started together with node9, both peered with the network | both logged `DOPPELGANGER` and stopped during the pause; the copy signed nothing; 0 slashes |
| Same, copy peered only with node0 (no direct link to node9), twice | both stopped each time: node0 relayed both copies' messages; 0 slashes |
| Copy started while node9 was running and signing (restored backup) | the copy stopped during its pause; node9 kept validating; 0 slashes |
| Halt: 3 of 7 seated killed at H = 21673, back after 90 s | the late nodes timed out, voted, quorum 11 of 11 nodes; every node installed the recovered genesis (initial height 21675) through the signing pause; identical block and app hash at 21710 on all 11; 0 slashes |

Found and fixed during the run:
- a node refused votes while paused; CometBFT never asks again for a refused vote, so a network
  restarted all at once (or a halt recovery) made no block. The in-process signer now holds the
  request until the pause ends;
- the first presence relay kept one message per key: two copies sending in the same second could
  each have only their own message relayed and never hear each other. Relays now keep one message
  per key and instance (at most 8 instances per key);
- a stopping node went quiet, so its copy could pass the pause and sign; it now keeps announcing
  until it exits;
- every graceful stop exits with status 1, so `Restart=on-failure` restarted a stopped copy in a
  loop; a doppelgänger stop now exits with status 3 (`RestartPreventExitStatus=3` in the systemd
  unit);
- unknown keys cost an EVM view per message; the validators' keys are now cached (reloaded at most
  every 30 s) and checked before the signature.

An earlier attempt (one node skips one checkpoint vote and stops if that vote appears anyway) was
dropped: the copy was drawn into the committee before the check ended and validator 7 was
tombstoned. Validator 9 was tombstoned by the run before it, without any check.

Not caused by the check, seen during the halt runs:
- three volumes still had `recovery-halt-timeout = "30m"` from an older config (the init copy only
  runs on an empty volume); set to 60 s by hand;
- killing seated validators mid-block left them with a precommit above H, so they refused to vote
  (`operators must decide`, as specified); resolved with `nirad recovery unlock` on every node
  (block H+1 had no commit anywhere), then the halted chain resumed.
