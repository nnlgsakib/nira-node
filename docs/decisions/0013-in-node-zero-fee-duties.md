# ADR-0013: Validator duties run inside the node as zero-fee system transactions

- Status: accepted (user, 2026-12-04: "go … how bnb, ronin, celo does it")
- Date: 2026-12-04
- Supersedes: the `nirad agent` sidecar and `STAKING.signalReady` (built earlier on 2026-12-04)
- Amends: ADR-0006 (who signs attestations), ADR-0008 (who sends commit/reveal)

## Context
Four validator duties need a fresh signature from one validator, so the state machine cannot do
them alone:
- attesting each checkpoint (whole pool, ADR-0006);
- commit/reveal (seated members, ADR-0008);
- readiness for the draw;
- unjailing.

Until now a separate `nirad agent` process sent them as normal EVM transactions. That meant a hot,
funded operator key on the server, gas costs for consensus work, and a second process to run and
monitor. The user asked for protocol-level duties that cost no fees, like BNB Chain, Ronin and
Celo, without giving up security, performance or operator experience.

Facts that shaped the design:
- Data that already reaches consensus needs no transaction at all: block signatures, evidence,
  epoch work. This already ran through the `sysvalset` bridge system calls.
- Non-committee validators do not vote in CometBFT, so vote extensions cannot carry their
  attestations. Their signatures must be gossiped.
- The cosmos/evm EVM tx pool forces a price limit of at least 1 wei (legacypool sanitizes it), so a
  zero-fee duty cannot be an ordinary EVM tx.

## Decision
Use **system transactions created by the node**, the pattern of BSC/Ronin/Celo system txs and of
Ethereum attestation gossip:

1. **Duty key.** Each node creates `config/duty_key.json` (secp256k1) on first start, like
   `node_key.json`. It holds no funds. Its address is bound to the validator at `register` and can
   be replaced by the operator (`setDuty`). The funded operator key never touches the server.
   Binding needs the duty key's signature over `keccak256("nira-duty-key-v1" ‖ chainId ‖ operator)`
   (2026-12-10, docs/security/contracts-review.md F1), so nobody binds a key they do not hold.
   `_bindDuty` refuses the operator's own address, an address already used as a duty, and an
   address already used as an operator.
2. **Duty tx.** The wire format is `Magic | validUntil | to | sig | calldata`. The signature
   covers chain id, expiry, target and calldata. Only four functions are allowed:
   - `FINALITY.attest`
   - `RANDOM.commit`
   - `RANDOM.reveal`
   - `STAKING.unjailByDuty`

   None of them is privileged for `SYSTEM_CALLER`: the call runs **from the duty address**.
3. **Mempool.** A separate node-local duty pool sits in front of the cosmos/evm app mempool:
   - CheckTx/InsertTx route duty txs to it.
   - ReapTxs gossips them.
   - Admission requires a valid signature and a signer that is a current duty address. The call
     must also succeed on the latest state, so peers cannot spam duties that would do nothing.
   - Duties are deduplicated by (signer, target, calldata) and dropped on inclusion or expiry.
4. **Block.**
   - PrepareProposal puts duties first: at most 256, using at most 1/4 of block bytes.
   - ProcessProposal rejects malformed, expired or duplicate duties. This check is stateless and
     deterministic.
   - PreBlocker hands them to `x/sysvalset`. BeginBlock runs each one as an EVM call from the duty
     address with no fee, no nonce and a 500k gas cap, outside the block gas limit. A failure is a
     no-op.
   - The tx results of duty txs are replaced with a fixed "validator duty" result.
5. **Readiness** comes from attesting. An accepted attestation by an Active, unseated validator
   puts it on the next draw list (`markReady`). `signalReady` is removed: being online for the
   finality duty is the proof of liveness.
6. **Unjail.**
   - After a slash-free jail (bond still 100,000), the node unjails itself (`unjailByDuty`).
   - After a slash, the operator must top up with `unjail()` from the operator wallet.
7. **Operator actions stay operator transactions**, signed by a cold or hardware wallet:
   - register (`nirad duty register-tx` prints the transaction)
   - setDuty, rotateKey, requestExit, withdraw, claim, unjail with top-up
8. **Randomness secret** = keccak(duty key ‖ "nira-rand" ‖ chain id ‖ epoch). It can be derived
   again after a restart and is unknown to anyone else.

## Security
- **Replay.** The signature binds chain id and expiry (TTL ≤ 30 blocks). The contracts make every
  duty idempotent: one attestation per checkpoint, one commit and one reveal per epoch, and unjail
  only when due.
- **Spam.** Admission runs the call (a cost close to normal tx ante checks), the pool is bounded
  (8,192), and only bonded validators' duty addresses pass.
- **Malicious proposer.** It can include at most 256 duties per block, each with valid format and
  signature. Junk-key duties revert at the first check (cheap), and no accounts are created for
  them: the account is created only for known duty addresses, inside the call's cache.
- **Double attestation** stays slashable after a duty-key change: `dutyOf(signer, height)` keeps a
  retired key attributable for heights before its retirement. Leaking an old duty key therefore
  carries the same risk as leaking an old consensus key within `EVIDENCE_MAX_AGE`.
- **What a node attests.** It attests the checkpoint hash in its own state, which its own
  execution of verified blocks produced (BLOCKHASH via EIP-2935).
- **Duty key compromise** lets an attacker double-attest (tombstone) or skip duties: the same
  exposure as the consensus key, stored next to it with the same file mode (0600).
  Remote-signer (KMS) support for the duty key is a follow-up (Q16).

## Consequences
- No separate process. Validators run `nirad start`, and the duties cost no fees.
- Duty txs do not appear as EVM transactions. Their effects are visible as contract events and in
  the `nira_duties_total{call,result}` metric. Logs use module `nira-duty`.
- Contract interface changes:
  - `register(key, pop, duty)`
  - `initGenesis(ops, keys, duties)`
  - commit/reveal from the duty address
  - attest verifies the duty key
  - new: `markReady`, `unjailByDuty`, `setDuty`, `idOfDuty`, `dutyOf`
  - removed: `signalReady`
- Genesis validators need a `duty` address in `sysvalset.validators`.
