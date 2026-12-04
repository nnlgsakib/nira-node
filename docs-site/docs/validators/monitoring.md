---
sidebar_position: 3
title: Monitoring and alerts
---

# Monitoring and alerts

## What healthy looks like

```text
INF nira block height=4211 epoch=2 signed=100/100 committee=100 duties=12 attested=12 committed=0 revealed=0 ready=4 finalized=3900
INF duty queued duty=attest height=4201 module=nira-duty
```

## Suggested alerts (Prometheus)

| Alert | Expression | Severity |
|---|---|---|
| Node stalled | `delta(nira_consensus_height[5m]) == 0` | page |
| Finality lag | `nira_last_opened_checkpoint - nira_last_finalized_checkpoint > 2 * <fin_interval>` | page |
| Bridge failure | `increase(nira_system_call_failures_total[10m]) > 0` | page |
| Duties failing | `increase(nira_duties_total{result="failed"}[30m]) > 5` | warn |
| Low signers | `nira_last_commit_signers < 0.67 * nira_committee_size` | warn |
| Epoch stuck | `delta(nira_epoch[2h]) == 0` (mainnet) | warn |
| Slashes | `increase(nira_slashed_nira_total[1h]) > 0` | warn |
| Evictions | `increase(nira_committee_evictions_total[1h]) > 0` | warn |

## Your own validator

```bash
curl -s localhost:1317/nira/v1/validators/<id> | jq '{status, seated, bond, signed_this_epoch, ready_for_epoch, accrued_rewards}'
```

| Field | Watch for |
|---|---|
| `status` | anything except `active` |
| `bond` | below `100000000000000000000000`: you were slashed; top up after the jail ends |
| `signed_this_epoch` | when seated, should track the blocks recorded in the epoch |
| `ready_for_epoch` | set after each attestation while unseated |

## Logs to alert on

- `WRN … event=Jailed id=<yours>`
- `WRN validator slashed … id=<yours>`
- `WRN duty key not bound to a validator` on a node that should be validating
- `ERR system call failed`
- `ERR validator duties disabled: duty key`
- `WRN halt recovery:` (any): the node is in an [automatic recovery](halt-recovery)
- `ERR halt recovery: this node precommitted a block above the halt height` — operators must decide

See [Metrics](../api/metrics) and [Logs](../api/logs) for the full lists.
