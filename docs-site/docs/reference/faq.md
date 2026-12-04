---
sidebar_position: 4
title: FAQ
---

# FAQ

### Do I need to run anything besides `nirad start` to validate?
No. Attestations, randomness and unjailing after downtime run inside the node. The operator wallet
is only needed for register, exit, withdraw, claim, key changes and top-ups.

### Does my node need NIRA for gas?
No. Duty transactions are zero-fee. The duty address holds nothing.

### Can I stake more than 100,000 NIRA or delegate?
No. The bond is fixed and there is no delegation. Running more validators needs more operators,
more bonds and more nodes.

### I registered. Why am I not in the committee?
1. You become **Active** only at the next epoch end.
2. Your node must then **attest** a checkpoint to join the next draw list.
3. Seats are drawn at random among ready validators, and only `ROTATION` and `MAX_CHANGE` seats
   change per epoch.

Check `ready_for_epoch` on `/nira/v1/validators/<id>`.

### My validator was jailed. What do I do?
- If the bond is still 100,000: restart or fix the node. It unjails itself when the jail ends.
- If it was slashed: after the jail ends, send `unjail()` from the operator wallet with value
  100,000 − bond. The node log tells you the exact amount.

### Why does `/checkpoints/1` return 404?
Checkpoints exist only at multiples of `fin_interval` (300 on mainnet, 30 on devnet), and old ones
are pruned. Use `/checkpoints` to see what is stored.

### Why do duty transactions not show in my block explorer?
They are not EVM transactions. Their effects are contract events (`Attested`, `Committed`,
`Revealed`, `Ready`, `Unjailed`) and the `nira_duties_total` metric.

### Who can change the parameters or contracts?
Nobody, except through a chain upgrade adopted by the validators. There are no admin keys, owners
or proxies.

### Is the committee seed safe to use in my dApp?
No. It is public at epoch end, and the last revealer can bias it by one bit.

### Can I run a validator on Windows?
Use Linux. CometBFT's WAL and state files fail on Windows file systems.
