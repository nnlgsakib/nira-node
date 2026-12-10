"""Generate a Nira network: node homes, one genesis, operator keys, and (with --docker) a
docker-compose.yml running every node and Prometheus. Validator duties run inside each node
(ADR-0013); each node's duty key is config/duty_key.json.

  python scripts/localnet.py --bin <nirad> --out <dir> [--nodes 10] [--genesis-validators 7]
                             [--profile devnet|mainnet] [--chain-id nira_9988991-1] [--docker]

Genesis (INV-TOKEN-1, fixed 510,000,000 NIRA):
  RESERVE 153 M · STAKING k × 100,000 (genesis bonds) · each operator gas money, and the bond for
  operators that register after genesis · admin = the rest (single admin address, ADR-0012).
System contracts are predeployed from contracts/out (mainnet/testnet) or contracts/out-devnet.
Genesis validators are nodes 0..k-1. Nodes k..n-1 join at runtime: their operator sends the
transaction in <node>/register-tx.json (made by `nirad duty register-tx`), e.g. with
`cast send <to> <data> --value 100000ether --private-key $(cat <node>/operator.key)`.
"""
import argparse, json, os, shutil, subprocess, sys

COIN = 10**18
BOND, RESERVE, SUPPLY = 100_000 * COIN, 153_000_000 * COIN, 510_000_000 * COIN
GAS_MONEY = 1_000 * COIN
DENOM = "anira"
SYS = {  # must match contracts/src/System.sol and sysabi
    "SystemStaking": "0x0000000000000000000000000000000000001000",
    "SystemCommittee": "0x0000000000000000000000000000000000001001",
    "SystemRandom": "0x0000000000000000000000000000000000001002",
    "SystemFinality": "0x0000000000000000000000000000000000001003",
    "SystemReserve": "0x0000000000000000000000000000000000001004",
}
# x/sysvalset params; must equal the contract constants of the profile (src/params/<profile>)
PROFILES = {
    "devnet": {"epoch_length": 60, "fin_interval": 30, "max_size": 7, "max_change": 2, "out": "out-devnet", "timeout_commit": "1s"},
    "mainnet": {"epoch_length": 1800, "fin_interval": 300, "max_size": 100, "max_change": 33, "out": "out", "timeout_commit": "2s"},
}
HERE = os.path.dirname(os.path.abspath(__file__))

ap = argparse.ArgumentParser()
ap.add_argument("--bin", required=True)
ap.add_argument("--out", required=True)
ap.add_argument("--nodes", type=int, default=1)
ap.add_argument("--genesis-validators", type=int, default=0, help="default: min(nodes, committee size)")
ap.add_argument("--profile", choices=PROFILES, default="devnet")
ap.add_argument("--chain-id", default="nira_9988991-1")
ap.add_argument("--admin", help="admin address (default: new key in <out>/admin.key)")
ap.add_argument("--docker", action="store_true")
ap.add_argument("--image", default="nirachain/nirad:dev")
ap.add_argument("--explorer", action="store_true",
                help="docker: Blockscout (API :4000, UI :3000) on node0, which keeps all history and serves debug_trace* to it")
ap.add_argument("--explorer-images", default="nira-blockscout:dev,nira-blockscout-frontend:dev",
                help="backend,frontend images; the Nira fork (scripts/blockscout.sh) adds the Validators and Consensus pages")
a = ap.parse_args()
a.bin = os.path.abspath(a.bin) if os.path.exists(a.bin) else a.bin  # relative paths: Windows CreateProcess
P = PROFILES[a.profile]
K = a.genesis_validators or min(a.nodes, P["max_size"])
assert 1 <= K <= a.nodes and K <= P["max_size"], "need 1 <= genesis validators <= min(nodes, committee size)"
assert not (a.profile == "devnet" and not a.chain_id.startswith("nira_9988991-")), "devnet contracts only on the devnet chain id"


def nirad(*args, home=None):
    cmd = [a.bin, *args] + (["--home", home] if home else [])
    return subprocess.run(cmd, check=True, capture_output=True, text=True).stdout.strip()


def bech(hexaddr):
    out = nirad("debug", "addr", hexaddr)
    return [l.split()[-1] for l in out.splitlines() if l.startswith("Bech32 Acc")][0]


def keygen(path):
    """Throwaway operator/admin key (test fixture) via Foundry's cast; returns the address."""
    w = json.loads(subprocess.run(["cast", "wallet", "new", "--json"], check=True, capture_output=True, text=True).stdout)[0]
    open(path, "w", newline="\n").write(w["private_key"][2:] + "\n")
    return w["address"]


def edit(path, pairs):
    s = open(path, encoding="utf-8").read()
    for old, new in pairs:
        assert old in s, f"{path}: {old!r} not found"
        s = s.replace(old, new, 1)
    open(path, "w", encoding="utf-8", newline="\n").write(s)


if os.path.exists(a.out):
    shutil.rmtree(a.out)
os.makedirs(a.out)
homes = [os.path.join(a.out, f"node{i}") for i in range(a.nodes)]
ops, ids, cons, duties = [], [], [], []
for i, h in enumerate(homes):
    nirad("init", f"node{i}", "--chain-id", a.chain_id, home=h)
    ops.append(keygen(os.path.join(h, "operator.key")))
    duties.append(nirad("duty", "address", home=h))
    ids.append(nirad("comet", "show-node-id", home=h))
    cons.append(json.load(open(os.path.join(h, "config", "priv_validator_key.json"), encoding="utf-8"))["pub_key"]["value"])
admin = a.admin or keygen(os.path.join(a.out, "admin.key"))

g = json.load(open(os.path.join(homes[0], "config", "genesis.json"), encoding="utf-8"))
app = g["app_state"]
app["bank"]["denom_metadata"] = [{
    "description": "Nira Chain native coin", "base": DENOM, "display": "nira", "name": "Nira", "symbol": "NIRA",
    "denom_units": [{"denom": DENOM, "exponent": 0, "aliases": ["attonira"]}, {"denom": "nira", "exponent": 18, "aliases": []}],
    "uri": "", "uri_hash": "",
}]
app["evm"]["params"]["evm_denom"] = DENOM
assert any(p["address"].lower() == "0x0000f90827f1c53a10cb7a02335b175320002935" for p in app["evm"]["preinstalls"]), "EIP-2935 preinstall missing"
assert app["evm"]["params"]["active_static_precompiles"] == ["0x0000000000000000000000000000000000000E25"], "ed25519 precompile not active"

app["evm"]["accounts"] = []
for name, addr in SYS.items():
    art = json.load(open(os.path.join(HERE, "..", "contracts", P["out"], name + ".sol", name + ".json"), encoding="utf-8"))
    assert not art["deployedBytecode"].get("immutableReferences"), name + " has immutables"
    app["evm"]["accounts"].append({"address": addr, "code": art["deployedBytecode"]["object"].removeprefix("0x"), "storage": []})

balances = {SYS["SystemReserve"]: RESERVE, SYS["SystemStaking"]: K * BOND}
for i, op in enumerate(ops):
    balances[op] = GAS_MONEY + (BOND if i >= K else 0)
balances[admin] = SUPPLY - sum(balances.values())
assert balances[admin] > 0 and sum(balances.values()) == SUPPLY
chainspec = {"config": {"chainId": int(a.chain_id.split("_")[1].split("-")[0])}, "alloc": {
    acc["address"]: {"code": "0x" + acc["code"], "balance": hex(balances.get(acc["address"], 0))} for acc in app["evm"]["accounts"]}}
for addr, bal in balances.items():
    chainspec["alloc"].setdefault(addr, {"balance": hex(bal)})
accounts = list(dict.fromkeys([admin, *ops, *SYS.values()]))
app["auth"]["accounts"] = [
    {"@type": "/cosmos.auth.v1beta1.BaseAccount", "address": bech(x), "pub_key": None, "account_number": str(i), "sequence": "0"}
    for i, x in enumerate(accounts)
]
app["bank"]["balances"] = [{"address": bech(x), "coins": [{"denom": DENOM, "amount": str(n)}]} for x, n in balances.items()]
app["sysvalset"] = {
    "params": {
        "system_caller": "0xfffffffffffffffffffffffffffffffffffffffe",
        "committee_contract": SYS["SystemCommittee"], "signers_contract": SYS["SystemStaking"],
        "reserve_contract": SYS["SystemReserve"], "finality_contract": SYS["SystemFinality"],
        "fin_interval": P["fin_interval"], "epoch_length": P["epoch_length"], "block_gas": 3_000_000, "epoch_gas": 30_000_000,
        "max_size": P["max_size"], "max_change": P["max_change"],
    },
    "validators": [{"pub_key": cons[i], "operator": ops[i], "duty": duties[i]} for i in range(K)],
}
g["consensus"]["params"]["block"]["max_gas"] = "30000000"
for h in homes:
    json.dump(g, open(os.path.join(h, "config", "genesis.json"), "w", encoding="utf-8", newline="\n"), indent=1)

for i, h in enumerate(homes):
    host = (lambda j: f"node{j}") if a.docker else (lambda j: "127.0.0.1")
    peers = ",".join(f"{ids[j]}@{host(j)}:26656" for j in range(a.nodes) if j != i)
    cfg = [('timeout_commit = "5s"', f'timeout_commit = "{P["timeout_commit"]}"'),
           ('persistent_peers = ""', f'persistent_peers = "{peers}"')]
    if a.docker:
        cfg += [('laddr = "tcp://127.0.0.1:26657"', 'laddr = "tcp://0.0.0.0:26657"'),
                ("addr_book_strict = true", "addr_book_strict = false"),
                ("allow_duplicate_ip = false", "allow_duplicate_ip = true")]
    edit(os.path.join(h, "config", "config.toml"), cfg)
    edit(os.path.join(h, "config", "client.toml"), [('chain-id = ""', f'chain-id = "{a.chain_id}"')])
    if a.docker:  # homes made by a Windows binary carry `config\x.json` paths; containers need `/`
        for f in ("config.toml", "app.toml", "client.toml"):
            fp = os.path.join(h, "config", f)
            s = open(fp, encoding="utf-8").read().replace("\\\\", "/")
            open(fp, "w", encoding="utf-8", newline=chr(10)).write(s)
    appcfg = [('minimum-gas-prices = "0anira"', 'minimum-gas-prices = "0anira"')]
    if a.docker:
        appcfg += [('address = "tcp://localhost:1317"', 'address = "tcp://0.0.0.0:1317"'),
                   ('address = "127.0.0.1:8545"', 'address = "0.0.0.0:8545"'),
                   ('ws-address = "127.0.0.1:8546"', 'ws-address = "0.0.0.0:8546"')]
    if a.explorer and i == 0:  # explorer node: full history, tracing (private: only Blockscout reaches it)
        appcfg += [('pruning = "default"', 'pruning = "nothing"'),
                   ('api = "eth,net,web3,txpool,nira,nirasys"', 'api = "eth,net,web3,txpool,nira,nirasys,debug,nirasysdebug"')]
    edit(os.path.join(h, "config", "app.toml"), appcfg)

print(nirad("genesis", "validate-genesis", home=homes[0]), file=sys.stderr)
for i in range(K, a.nodes):
    open(os.path.join(homes[i], "register-tx.json"), "w", newline="\n").write(
        nirad("duty", "register-tx", "--operator", ops[i], home=homes[i]) + "\n")

def blockscout(a):
    """Blockscout backend + frontend + Postgres against node0 (docs-site: Explorer)."""
    evm_id = a.chain_id.split("_")[1].split("-")[0]
    backend, frontend = a.explorer_images.split(",")
    return f"""  blockscout-db:
    image: postgres:17
    environment: {{POSTGRES_USER: blockscout, POSTGRES_PASSWORD: blockscout, POSTGRES_DB: blockscout}}
    volumes: ["blockscout-db:/var/lib/postgresql/data"]
    command: postgres -c max_connections=200
  blockscout:
    image: {backend}
    depends_on: [blockscout-db, node0, sc-verifier]
    restart: unless-stopped
    volumes: ["./chainspec.json:/app/chainspec.json:ro"]
    command: sh -c 'bin/blockscout eval "Elixir.Explorer.ReleaseTasks.create_and_migrate()" && bin/blockscout start'
    environment:
      DATABASE_URL: postgresql://blockscout:blockscout@blockscout-db:5432/blockscout
      ETHEREUM_JSONRPC_VARIANT: geth
      ETHEREUM_JSONRPC_HTTP_URL: http://node0:8545
      ETHEREUM_JSONRPC_TRACE_URL: http://node0:8545
      ETHEREUM_JSONRPC_WS_URL: ws://node0:8546
      CHAIN_TYPE: default
      FIRST_BLOCK: "1"  # CometBFT has no block 0
      INDEXER_DISABLE_EMPTY_BLOCKS_SANITIZER: "true"  # re-fetches old blocks; crashes on those a recovered node no longer serves
      CHAIN_ID: "{evm_id}"
      COIN: NIRA
      COIN_NAME: NIRA
      SECRET_KEY_BASE: localnet-only-56f0c1d2e3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2
      PORT: "4000"
      ECTO_USE_SSL: "false"
      DISABLE_MARKET: "true"
      ACCOUNT_ENABLED: "false"
      MICROSERVICE_SC_VERIFIER_ENABLED: "true"
      MICROSERVICE_SC_VERIFIER_URL: http://sc-verifier:8050/
      MICROSERVICE_SC_VERIFIER_TYPE: sc_verifier
      CHAIN_SPEC_PATH: /app/chainspec.json
      MICROSERVICE_VISUALIZE_SOL2UML_ENABLED: "false"
      MICROSERVICE_SIG_PROVIDER_ENABLED: "false"
      NIRA_REST_URL: http://node0:1317/nira/v1  # Nira fork: served as /api/v2/nira/*
    ports: ["4000:4000", "3000:3000"]  # 3000: the frontend, which shares this network namespace
  sc-verifier:
    image: ghcr.io/blockscout/smart-contract-verifier:latest
    environment:
      SMART_CONTRACT_VERIFIER__SERVER__HTTP__ADDR: 0.0.0.0:8050
      SMART_CONTRACT_VERIFIER__COMPILERS__EXECUTION__TYPE: native  # localnet only; a public explorer must use docker (sandboxed)
  blockscout-frontend:
    image: {frontend}
    depends_on: [blockscout]
    network_mode: service:blockscout  # localhost:4000 is the API for the browser and the server side alike
    environment:
      NEXT_PUBLIC_API_HOST: 127.0.0.1  # IPv4: the backend does not listen on ::1
      NEXT_PUBLIC_API_PORT: "4000"
      NEXT_PUBLIC_API_PROTOCOL: http
      NEXT_PUBLIC_API_WEBSOCKET_PROTOCOL: ws
      NEXT_PUBLIC_APP_HOST: localhost
      NEXT_PUBLIC_APP_PORT: "3000"
      NEXT_PUBLIC_APP_PROTOCOL: http  # default is https
      NEXT_PUBLIC_AD_BANNER_PROVIDER: none
      NEXT_PUBLIC_AD_TEXT_PROVIDER: none
      NEXT_PUBLIC_NETWORK_NAME: Nira localnet
      NEXT_PUBLIC_NETWORK_SHORT_NAME: Nira
      NEXT_PUBLIC_NETWORK_ID: "{evm_id}"
      NEXT_PUBLIC_NETWORK_RPC_URL: http://localhost:8545
      NEXT_PUBLIC_NETWORK_CURRENCY_NAME: NIRA
      NEXT_PUBLIC_NETWORK_CURRENCY_SYMBOL: NIRA
      NEXT_PUBLIC_NETWORK_CURRENCY_DECIMALS: "18"
      NEXT_PUBLIC_IS_TESTNET: "true"
""" + ("      NEXT_PUBLIC_VALIDATORS_CHAIN_TYPE: nira\n      NEXT_PUBLIC_COLOR_THEME_DEFAULT: dark\n"
       "      NEXT_PUBLIC_FONT_FAMILY_HEADING: '" + NIRA_HEADING_FONT + "'\n" if "nira" in frontend else "")  # upstream images reject the chain type

# the Nira wallet's typeface, for headings and figures
NIRA_HEADING_FONT = '{"name":"Manrope","url":"https://fonts.googleapis.com/css2?family=Manrope:wght@400;500;600;700&display=swap"}'


if a.docker and a.explorer:
    json.dump(chainspec, open(os.path.join(a.out, "chainspec.json"), "w", encoding="utf-8", newline="\n"), indent=1)

if a.docker:
    svc = []
    for i in range(a.nodes):
        ports = '\n    ports: ["26657:26657", "8545:8545", "8546:8546", "1317:1317", "26660:26660"]' if i == 0 else ""
        # Node data lives in a named volume (Linux fs): CometBFT's WAL/state files fail on Windows
        # bind mounts. The generated dir is mounted read-only at /nira/init and copied in once.
        svc.append(f"""  node{i}:
    image: {a.image}
    entrypoint: ["sh", "-c", "[ -f /nira/home/config/genesis.json ] || cp -r /nira/init/. /nira/home/ && exec nirad start --home /nira/home --log_no_color"]
    volumes: ["./node{i}:/nira/init:ro", "node{i}:/nira/home"]
    restart: unless-stopped{ports}
    healthcheck:
      test: ["CMD", "curl", "-sf", "http://127.0.0.1:26657/status"]
      interval: 5s
      retries: 30
""")

    targets = ", ".join(f'"node{i}:26660"' for i in range(a.nodes))
    open(os.path.join(a.out, "prometheus.yml"), "w", newline="\n").write(
        f"global: {{scrape_interval: 5s}}\nscrape_configs:\n  - job_name: nira\n    static_configs:\n      - targets: [{targets}]\n")
    open(os.path.join(a.out, "docker-compose.yml"), "w", newline="\n").write(
        f"# Generated by scripts/localnet.py: {a.nodes} nodes, {K} genesis validators, chain {a.chain_id}\nname: nira-localnet\nservices:\n"
        + "".join(svc)
        + "  prometheus:\n    image: prom/prometheus:v3.5.0\n    volumes: [\"./prometheus.yml:/etc/prometheus/prometheus.yml:ro\"]\n    ports: [\"9090:9090\"]\n"
        + (blockscout(a) if a.explorer else "")
        + "volumes:\n" + "".join(f"  node{i}:\n" for i in range(a.nodes)) + ("  blockscout-db:\n" if a.explorer else ""))
    # The homes are seeds that each node container (uid 10001) copies into its volume: readable by
    # all, also when this script ran as root in the nira-gen image. Throwaway test keys only.
    for d, _, fs in os.walk(a.out):
        for p in [d] + [os.path.join(d, f) for f in fs]:
            os.chmod(p, os.stat(p).st_mode | 0o444 | (0o111 if os.path.isdir(p) else 0))

print(json.dumps({"chain_id": a.chain_id, "profile": a.profile, "nodes": a.nodes, "genesis_validators": K, "admin": admin,
                  "operators": ops, "duties": duties}, indent=1))
