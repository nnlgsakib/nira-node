# Glossary

| Term | Meaning in this project | Not to be confused with |
|---|---|---|
| Pool | All validators with status Active (bonded 100,000 coin, not jailed/exiting) | the reward reserve |
| Committee | The ≤ 100 validators running BFT consensus in an epoch (seated) | the whole pool |
| Seated | Currently in the committee | Active (bonded, eligible) |
| Ready | Signalled in epoch e−1 to be drawable at the end of epoch e | Active |
| Epoch | 1,800 blocks (≈ 1 h); committee changes at its last block | checkpoint interval |
| Checkpoint | Every 300th block; attested by the whole pool | epoch boundary |
| Fast finality | Block committed by the committee (2 s); RPC `latest`/`safe` | full finality |
| Full finality | Checkpoint attested by > 2/3 of the pool snapshot; RPC `finalized` | fast finality |
| Operator key | Ethereum account key (secp256k1) owning the validator: register, attest, claim, withdraw | consensus key |
| Consensus key | ed25519 key the node signs blocks with | operator key |
| SYSTEM_CALLER | Reserved address used by the native bridge for system calls; has no private key | admin wallet |
| Admin wallet | Holder of the 357 M genesis allocation; no protocol powers | an upgrade/admin key (none exists, ADR-0005) |
| Reserve | System contract holding the reward pool; receives fees and slashes | admin wallet |
| Free reserve | Reserve balance minus accrued-but-unclaimed rewards | reserve balance |
| Jail | Temporary removal from pool/committee; no bond loss unless a slash applies | tombstone |
| Tombstone | Permanent ban after provable double-sign/double-attest | jail |
