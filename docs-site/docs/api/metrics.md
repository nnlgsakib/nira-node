---
sidebar_position: 3
title: Prometheus metrics
---

# Prometheus metrics

Served on `:26660/metrics` (CometBFT instrumentation, namespace `nira`). It is enabled by
`nirad init`.

## Nira consensus metrics

| Metric | Type | Meaning |
|---|---|---|
| `nira_epoch` | gauge | contract epoch after the last transition |
| `nira_committee_size` | gauge | CometBFT validators (seated committee) |
| `nira_committee_evictions_total` | counter | committee members replaced mid-epoch after missing 150 blocks in a row |
| `nira_last_commit_signers` | gauge | validators that signed the previous block |
| `nira_last_opened_checkpoint` | gauge | newest opened checkpoint height |
| `nira_last_finalized_checkpoint` | gauge | newest finalized checkpoint height |
| `nira_epoch_transition_gas` | gauge | gas used by the last `onEpochEnd` (cap 30 M) |
| `nira_epoch_transition_seconds` | gauge | wall time of the last epoch transition |
| `nira_record_signers_gas` | gauge | gas used by the last `recordSigners` (cap 3 M) |
| `nira_system_call_failures_total{call}` | counter | failed bridge system calls: any increase is a bug or an attack |
| `nira_duties_total{call,result}` | counter | duty txs run in blocks (`attest`, `commit`, `reveal`, `unjailByDuty` × `ok`/`failed`) |
| `nira_contract_events_total{contract,event}` | counter | system-contract events |
| `nira_slashed_nira_total{kind}` | counter | NIRA slashed (`double_sign`, `double_attest`, `downtime`, `no_reveal`, `inactivity`) |
| `nira_validator_updates_total{change}` | counter | CometBFT validator set changes (`added`, `removed`) |

## CometBFT metrics (same namespace)

`nira_consensus_height`, `nira_consensus_rounds`, `nira_consensus_missing_validators`,
`nira_consensus_block_interval_seconds`, `nira_p2p_peers`, `nira_mempool_*`, and others.

## Scrape config

```yaml
scrape_configs:
  - job_name: nira
    scrape_interval: 5s
    static_configs:
      - targets: ["node0:26660", "node1:26660"]
```

See [Monitoring and alerts](../validators/monitoring) for alert rules.
