# ADR-0012: Admin allocation held by one admin address

- Status: accepted (user, 2026-12-04) — closes Q11, supersedes the assumed multisig + vesting contract
- Date: 2026-12-04

## Context
Genesis gives 70 % of the supply (357,000,000 NIRA, minus genesis validator bonds and operator gas
money) to the admin. Q11 assumed a Safe multisig plus a non-bonding vesting contract.

## Decision
The user decided: the admin allocation is held by **one admin address** (an ordinary EOA) and
distributed later by the admin. No multisig, no vesting contract. The address is a genesis input
(`localnet.py --admin`, launch genesis for testnet/mainnet). The admin has **no protocol powers**:
no contract has an admin role (ADR-0005); the address is only a large balance.

## Consequences (accepted risks)
- K9 stays: until distributed, the admin can bond more than 2/3 of the validator pool and so control
  committee draws and checkpoint finality. Mitigation: publish the distribution plan and the address;
  the explorer (`/nira/v1/validators`) shows every operator, so admin-controlled bonds are visible.
- K10 (key compromise ⇒ 357 M stolen) is accepted with operational mitigation: the key is generated
  and kept on a hardware wallet, never on a server, and is never a validator operator key.
- Devnet/localnet generate a throwaway admin key in `<out>/admin.key`; never reuse it.
