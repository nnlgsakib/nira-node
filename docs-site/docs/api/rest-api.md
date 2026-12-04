---
sidebar_position: 1
title: REST API (/nira/v1)
---

# REST API: `/nira/v1`

Served on port **1317** by every node. Data is read in-process from the system contracts at the
latest committed height and **cached per block**, so repeated calls within a block are free.
Amounts are decimal strings in `anira` (1 NIRA = 10¹⁸ anira). Responses carry
`Cache-Control: public, max-age=1`.

| Status | When |
|---|---|
| 200 | OK |
| 400 | bad query parameter |
| 404 | unknown validator, or no checkpoint at that height (the message says why) |
| 500 | internal error |

## `GET /chain`

Network identity and parameters.

```json
{
  "name": "Nira Chain", "network": "devnet", "chain_id": "nira_9988991-1", "evm_chain_id": 9988991,
  "symbol": "NIRA", "denom": "anira", "decimals": 18,
  "height": 501, "block_time": "2026-12-04T07:07:58Z",
  "epoch_length": 60, "fin_interval": 30, "committee_max_size": 7, "committee_max_change": 2,
  "validator_bond": "100000000000000000000000",
  "contracts": {
    "staking": "0x…1000", "committee": "0x…1001", "random": "0x…1002",
    "finality": "0x…1003", "reserve": "0x…1004", "ed25519_precompile": "0x…0E25"
  }
}
```

## `GET /consensus`

The live consensus state in one call. Includes:
- epoch, committee and pool counts, and the activation and exit queues;
- validators ready for the next draw and the last draw;
- randomness progress;
- finality: the last finalized checkpoint, the lag, and the current checkpoint;
- bridge health.

```json
{
  "height": 106, "epoch": 1, "epoch_start_height": 60, "next_epoch_height": 120,
  "blocks_recorded_in_epoch": 46, "committee_size": 7, "committee_max_size": 7,
  "active_validators": 10, "total_registered": 10, "pending_activations": 0, "pending_exits": 0,
  "ready_for_next_draw": 3,
  "last_draw": {"epoch": 0, "seed": "0x2fac…", "added": []},
  "randomness": {"mix": "0x2279…", "commits_for_next_epoch": 7, "commits_this_epoch": 7, "reveals_this_epoch": 7},
  "last_finalized_height": 90, "last_finalized_hash": "0xfb1b…",
  "…": "current checkpoint, bridge stats"
}
```

## `GET /committee`

```json
{
  "epoch": 8, "blocks_recorded_in_epoch": 21,
  "members": [
    {"id": 10, "operator": "0x9B3D…", "duty_address": "0xEe11…", "status": "active", "seated": true,
     "tombstoned": false, "cons_pub_key": "0xcf8d…", "cons_address": "0x394D…",
     "bond": "100000000000000000000000", "activation_epoch": 1, "active_since_height": 60,
     "signed_this_epoch": 21}
  ]
}
```

## `GET /validators?from=1&limit=200&status=active`

A page of validators by id. `limit` is at most 200, and `status` is one of `pending`, `active`,
`jailed`, `exiting`, `unbonding`, `withdrawn` or `tombstoned`. The response has
`{validators, total_registered, next_from}`; pass `next_from` to get the next page.

## `GET /validators/{key}`

`key` is a validator id, an operator address, or a consensus address. The response is one
validator as above, plus `accrued_rewards` and, if set, `jailed_until_epoch`,
`unbond_end_height` and `ready_for_epoch`.

## `GET /checkpoints?limit=50` and `GET /checkpoints/{height}`

```json
{
  "height": 480, "hash": "0x2dc0…", "eligible": 10, "attestations": 10, "quorum_needed": 7,
  "final": true, "attester_budget": "275998316610781566830", "window_end_height": 510
}
```

Checkpoints exist only at multiples of `fin_interval`. Older ones are pruned on chain: the last
2 plus the last finalized are kept.

## `GET /rewards`

```json
{
  "free_reserve": "152986610733511139181886389", "reserve_balance": "153001000000332272688078274",
  "unclaimed_accrued": "14389266821133506191885",
  "attester_budget_per_checkpoint": "275998316610781566830", "attester_pot_remaining": "275998316610781566831",
  "release_rate_ppb_per_epoch": "12027"
}
```

## `GET /supply`

```json
{
  "denom": "anira", "total": "510000000000000000000000000",
  "reserve": "153001000000332272688078274", "bonded": "1000000000000000000000000",
  "circulating": "355998999999667727311921726"
}
```

`total` is always 510,000,000 NIRA. `circulating` = total − reserve − bonded.

The standard Cosmos REST routes (bank, auth, CometBFT service) are also served on port 1317.
