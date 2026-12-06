---
sidebar_position: 3
title: Configure and run
---

# Configure and run

## Peers

`config/config.toml`:

```toml
[p2p]
persistent_peers = "<node-id>@<host>:26656,<node-id>@<host>:26656"
```

## RPC and API (RPC nodes)

`config/app.toml`:

```toml
[api]
enable = true
address = "tcp://0.0.0.0:1317"

[json-rpc]
enable = true
address = "0.0.0.0:8545"
ws-address = "0.0.0.0:8546"
api = "eth,net,web3,txpool,nira"
enable-indexer = true

[evm]
evm-chain-id = 9988992   # must match the chain id; the node refuses to start otherwise
```

## Start

```bash
nirad start --home ~/.nira
```

### systemd

```ini
# /etc/systemd/system/nirad.service
[Unit]
Description=Nira Chain node
After=network-online.target

[Service]
User=nira
ExecStart=/usr/local/bin/nirad start --home /var/lib/nira --log_no_color
Restart=on-failure
RestartSec=5
RestartPreventExitStatus=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
```

A validator node pauses signing for 20 s after it catches up, to check that no other machine
runs its consensus key ([doppelgänger check](../validators/operations#doppelgänger-check)). When
it finds one it exits with status 3; `RestartPreventExitStatus=3` keeps it down until you have
dealt with the other copy. Other stops exit with status 1 and are restarted (halt recovery needs
that).

```bash
sudo systemctl enable --now nirad
journalctl -u nirad -f | grep module=nira
```

## Check it

```bash
curl -s localhost:26657/status | jq '.result.sync_info'
curl -s localhost:1317/nira/v1/chain | jq '{chain_id, network, height}'
```

## Logs

Filter consensus logs with `--log_level "nira:info,nira-duty:info,*:warn"`. Every block prints a
`nira block` summary; see [Logs](../api/logs).

## Docker Compose

```yaml
services:
  nirad:
    image: nirachain/nirad:dev
    command: ["start", "--home", "/nira/home", "--log_no_color"]
    volumes: ["nira:/nira/home"]
    ports: ["26656:26656", "8545:8545", "1317:1317"]
    restart: unless-stopped
volumes:
  nira: {}
```

Use a **named volume** (or a Linux bind mount) for the home. Never use a Windows bind mount.
