# Nira Chain at a glance

## What it is

- An EVM proof-of-stake blockchain: Ethereum tools, wallets and contracts work unchanged
  (MetaMask, Foundry, Hardhat, ethers, viem)
- Built on Cosmos SDK v0.54, CometBFT v0.39 and Cosmos EVM v0.7, with Ethereum's Prague rules
- Blocks every ≈ 2 s; a block is final in two steps: at once by the committee, then by more than
  2/3 of all validators at the next checkpoint (every ≈ 10 min)
- The core rules (staking, committee, randomness, finality, rewards) are **five system contracts**
  in EVM state, open for anyone to read and verify; nobody can change them at runtime, only by a
  coordinated chain upgrade
- No admin keys or team multisig with protocol powers

| Network | Chain ID | EVM chain ID |
|---|---|---|
| Mainnet | `nira_9988990-1` | 9988990 |
| Testnet | `nira_9988992-1` | 9988992 |
| Devnet | `nira_9988991-1` | 9988991 |

## Token: NIRA

- Fixed supply of **510,000,000 NIRA**; no minting after genesis, no burning
- Genesis: 153,000,000 (30 %) in the reward reserve, 357,000,000 (70 %) to the admin wallet,
  including the first validators' bonds
- All transaction fees go to the reserve (EIP-1559 fee market, base fee not burned)
- Slashed stake also goes to the reserve

## Validators

- Anyone can become a validator by locking a **fixed bond of 100,000 NIRA**
- Every validator has **equal weight**: no delegation, no stake races, no whales running the set
- Two keys keep funds safe:
  - **Operator wallet** (cold or hardware) owns the bond and the rewards and never touches a server
  - **Duty key** on the node signs checkpoint votes and randomness, and cannot move funds
- Joining: the node builds a signed registration, the operator wallet sends it with the bond;
  active from the next epoch (≈ 1 h)
- Leaving: request exit, then the bond unbonds for 21 days and is withdrawn to the operator wallet
- A node can run its duty key on a separate remote signer for failover

## Committee and consensus

- Blocks are produced by a **committee of up to 100 validators**, drawn from all active ones
- The committee changes every epoch (1,800 blocks, ≈ 1 h): the 25 longest-seated leave, at most
  33 % of seats change at once
- Seats are drawn with an **on-chain random beacon** (commit-reveal by the committee), and only
  validators that proved they are online before the seed was known can be drawn
- A seated validator that stops signing for ≈ 5 min is replaced in the next block
- **Checkpoint finality**: every 300 blocks all validators, not just the committee, vote on a
  checkpoint; at more than 2/3 it is final. Even a captured committee cannot finalize a
  conflicting history
- **Halt recovery**: if no block is made for 30 min, the nodes restart the chain on their own
  with a new committee, using signatures from more than 2/3 of validators; no team key involved

## Rewards

- Each epoch the reserve releases a fixed share of its free balance: ≈ 10 % a year,
  ≈ 15.3 million NIRA in year one, and it never runs dry
- 70 % goes to the committee, by blocks signed; 30 % to validators that vote on checkpoints
- Rewards build up on-chain and the operator claims them whenever they like; they never expire
- Validator voting messages carry no fees, so running a validator needs no funded hot wallet

## Penalties

| Fault | Penalty |
|---|---|
| Double signing a block or double voting a checkpoint | 100 % of the bond, removed for good |
| Committing randomness and not revealing it | 1 %, jailed |
| Signing under half of an epoch's blocks while seated | jailed, no loss |
| Not voting on checkpoints for 2 epochs | jailed, no loss |

- Jailed validators sit out 24 epochs (≈ 1 day); the node unjails itself if no stake was lost,
  otherwise the operator tops the bond back up

## Explorer and tools

- **Nira Explorer** ([nira-explorer](https://github.com/nnlgsakib/nira-explorer)), based on Blockscout:
  - live epoch, committee, finality and checkpoint views
  - validator list and pages
  - **My validator**: operators connect their wallet to see status, claim rewards, change the duty
    address, unjail, exit and withdraw
  - **Become a validator**: register a node with the bond from the browser
- Standard Ethereum JSON-RPC, plus a REST API for consensus data (`/nira/v1`)
- Protocol actions (rewards, slashes, epoch changes) appear as transactions in the explorer
- Prometheus metrics and alerts for node operators; documentation site in `docs-site/`
