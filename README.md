# Nira Chain

EVM proof-of-stake chain on Cosmos SDK v0.54, CometBFT v0.39 and Cosmos EVM v0.7.
Staking, committee selection, randomness, checkpoint finality and rewards run as EVM system contracts.

- Fixed bond of 100,000 NIRA, equal voting power, no delegation
- Committee of up to 100 validators, partly re-drawn each epoch
- Checkpoint finality by more than 2/3 of all active validators
- Fixed supply of 510,000,000 NIRA

One-page summary: [OVERVIEW.md](OVERVIEW.md). Explorer: [nira-explorer](https://github.com/nnlgsakib/nira-explorer).

| Network | Chain ID | EVM chain ID |
|---|---|---|
| Mainnet | `nira_9988990-1` | 9988990 |
| Testnet | `nira_9988992-1` | 9988992 |
| Devnet | `nira_9988991-1` | 9988991 |

## Build

```bash
go build -o nirad ./cmd/nirad        # Go 1.26+, cgo
docker build -t nirachain/nirad:dev .
```

## Local network

```bash
(cd contracts && FOUNDRY_PROFILE=devnet forge build)
python scripts/localnet.py --bin ./nirad --out ./localnet --nodes 10 --genesis-validators 7 --docker
cd localnet && docker compose up -d
```

## Layout

| Path | Contents |
|---|---|
| `app/` | app wiring: modules, ante, mempool, forks and upgrades, genesis defaults, export, recovery |
| `cmd/nirad/` | the `nirad` command |
| `x/sysvalset/` | native module: system contracts <-> consensus (validator set, system calls, fee sweep) |
| `duty/`, `explorer/`, `precompiles/`, `sysabi/`, `config/` | validator duties, explorer API, ed25519 precompile, system-contract ABI, network and EVM config |
| `deploy/` | Kubernetes deployment |
| `contracts/` | system contracts (Foundry) |
| `scripts/` | localnet generator, ABI sync |
| `docs/` | specs and design decisions |
| `docs-site/` | documentation site (`npm install && npm start`) |
