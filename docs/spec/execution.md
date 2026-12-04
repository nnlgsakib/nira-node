# Execution spec

- Spec ID: EXEC
- Version: 0.1 — 2026-12-04
- Status: specified
- Mechanism skill: protocol-state-execution
- Requirements covered: R-C2, R-F8, R-N5, R-N6
- Decisions: ADR-0002, ADR-0007

## 1. Purpose and scope
EVM execution, native coin as EVM balance, fee market, system contracts at fixed addresses, JSON-RPC (incl. `finalized` tag), user-tx surface.

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| User | EVM txs, contract deploys | secp256k1 Ethereum tx signature |
| SYSTEM_CALLER | system calls (BRIDGE) | in-process only |

## 3. State
| Name | Type | Notes |
|---|---|---|
| Accounts | Ethereum account model (nonce, balance, code, storage) | native coin = EVM balance, 18 decimals |
| System contracts | STAKING, COMMITTEE, RANDOM, FINALITY, RESERVE at fixed predeployed addresses in genesis | code changes only by chain upgrade (ADR-0005); no proxy admin |

## 4. Operations
Standard Ethereum transactions (legacy, EIP-2930, EIP-1559; blob txs not supported).

## 5. Hooks
```
hook FeeRouting(block)
  all base fees and priority fees → RESERVE (TOKEN.CreditFees). Nothing burned.
```

## 6. Queries
Ethereum JSON-RPC. Block tags: `latest` = last committed (committee-final), `safe` = `latest`, `finalized` = FIN.lastFinalized.

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-EXEC-evm_fork | Enum | named at stack selection (Q12) | — | — | — | chain upgrade | — |
| P-EXEC-chain_id | uint64 | TBD (Q1) | — | — | — | none | — |
| P-EXEC-min_base_fee | Amount | 1 gwei (proposed, Q13) | 0.01 gwei | 1,000 gwei | wei/gas | chain upgrade | next block |
| P-EXEC-base_fee_change_denominator | uint | 8 (EIP-1559) | 8 | 50 | — | chain upgrade | next block |
| P-EXEC-max_tx_gas | uint64 | 16,777,216 (2^24, EIP-7825) | 1,000,000 | P-CONS-max_block_gas | gas | chain upgrade | next block |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-EXEC-1 | same block on every node ⇒ same state root (determinism rules in design-spec notation) | multi-node replay test |
| INV-EXEC-2 | no base fee is burned; Σ fees of block == RESERVE fee credit of block | test |
| INV-EXEC-3 | no user tx can have SYSTEM_CALLER as sender, and no user tx can call system-only entry points successfully | test |
| INV-EXEC-4 | no native (non-EVM) message type can move coin or change validator state (only EVM txs and BRIDGE) | test (Q8) |

## 9. Lifecycles
n/a.

## 10. Events and errors
Standard EVM logs/receipts.

## 11. Interactions
| Other component | Data | Failure handling |
|---|---|---|
| TOKEN | fees → RESERVE | consensus rule |
| FIN | finalized tag | — |
| STAKE | ed25519 verify precompile for PoP (Q14) | precompile is consensus code: deterministic, gas-metered, audited |

## 12. Failure and adversarial cases
| Case | Response |
|---|---|
| Spam | EIP-1559 base fee + min base fee |
| State growth | standard EVM SSTORE gas (no rent) — revisit when state > 200 GB |
| Contract compiled for newer fork | publish P-EXEC-evm_fork; docs tell devs to set `evm_version` |

## 13. Upgrade and migration notes
EVM fork upgrades follow Ethereum forks through coordinated upgrades.

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | MetaMask + Hardhat/Foundry | deploy ERC-20, transfer | works unchanged |
| A2 | block with fees | | reserve credited, supply constant |
| A3 | `eth_getBlockByNumber("finalized")` | | returns FIN.lastFinalized block |
| A4 | benchmark | 200 transfers/s + 50 ERC-20/s sustained | no backlog growth (R-N5) |

## 15. Open questions
- Q8 disable native Cosmos user messages (proposed: yes, INV-EXEC-4).
- Q12 EVM fork name; Q13 min base fee; Q14 ed25519 precompile.

## Changelog
- 0.1 — initial
