---
sidebar_position: 6
title: Remote duty signer
---

# Remote duty signer

By default the duty key is `config/duty_key.json` on the node. `nirad duty signer` moves it to a
separate host, as tmkms does for consensus keys. The node and the signer talk over CometBFT's
SecretConnection (X25519 key exchange, ChaCha20-Poly1305). Each side checks the other's p2p ID.

## Double-attestation guard

The signer, or the node when the key is local, keeps `data/duty_sign_state.json`. It records the
checkpoint hash it signed for each height and refuses to sign a different hash for the same
height (signing both is a 100 % slash). The record is written to disk before the signature is
released. Copy this file whenever you move the duty key.

Several nodes may share one signer for failover: the single guard keeps them from
double-attesting. Never give two signers copies of the same key.

## Set up

On the signer host:

```bash
nirad duty address --home /signer          # creates the duty key; register with this address
nirad duty signer-id --home /signer        # the signer's p2p ID
nirad duty signer --home /signer --evm-chain-id 9988990 \
  --allow <node-id>[,<node-id>…] --listen tcp://0.0.0.0:26659
```

On each node (`nirad comet show-node-id` gives the ID to allow), in `app.toml`:

```toml
[nira]
duty-signer = "tcp://<signer-host>:26659"
duty-signer-id = "<signer p2p id>"
```

Register with the remote key: on the signer host run `nirad duty address` and `nirad duty pop --operator <addr> --evm-chain-id <id>`, then on the node `nirad duty register-tx --operator <addr> --duty <duty address> --duty-pop <proof>`,
or replace an existing duty address with `setDuty(duty, proof)`.

If the signer is unreachable, the node keeps producing blocks and retries after every block.
Duties pause until the signer is back, so keep the outage short to avoid downtime and inactivity
jails.
