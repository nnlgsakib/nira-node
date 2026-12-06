# Nira official nodes on Kubernetes (internal)

Our own validators and full nodes on our VPSes: one k3s cluster over all of them, managed from a
web dashboard. One StatefulSet per node, pinned to its VPS; keys in Secrets; data on that VPS.
Not for outside operators (they use systemd: docs-site, Run a node).

```
chart/          Helm chart (values.yaml lists the nodes)
chart/files/run.sh   in-pod supervisor: restarts nirad, keeps it down after a doppelgänger stop
load-keys.sh    node homes -> Secrets
gen.Dockerfile  network generator (scripts/localnet.py) in a container
test/compose.yml  3-VPS k3s cluster in Docker, to rehearse all of this
```

## 1. Cluster

On the first VPS (control plane):

```bash
curl -sfL https://get.k3s.io | sh -s - server --secrets-encryption \
  --flannel-backend=wireguard-native --node-name vps1 --tls-san <vps1 public ip>
cat /var/lib/rancher/k3s/server/node-token
```

On each other VPS:

```bash
curl -sfL https://get.k3s.io | K3S_URL=https://<vps1 ip>:6443 K3S_TOKEN=<token> \
  sh -s - --node-name vps2
```

Firewall, between our VPSes only: 6443/tcp (API), 10250/tcp (kubelet), 51820/udp (WireGuard).
Public: only the hostPorts of values.yaml (26656 p2p; RPC/EVM only on RPC nodes).
`--secrets-encryption` keeps the validator keys encrypted in the cluster database.

kubectl from a PC, in a container: copy `/etc/rancher/k3s/k3s.yaml` from vps1, replace
`127.0.0.1` with vps1's IP, then

```bash
docker run --rm -it -v "$PWD/k3s.yaml:/k" -e KUBECONFIG=/k -v "$PWD:/w" -w /w alpine/k8s:1.37.3 sh
```

## 2. Dashboard

Headlamp (light; logs, shell, Helm releases):

```bash
helm repo add headlamp https://kubernetes-sigs.github.io/headlamp/
helm install headlamp headlamp/headlamp -n kube-system
kubectl -n kube-system create serviceaccount dash-admin
kubectl create clusterrolebinding dash-admin --clusterrole=cluster-admin --serviceaccount=kube-system:dash-admin
kubectl -n kube-system create token dash-admin --duration=24h     # login token
kubectl -n kube-system port-forward --address 0.0.0.0 svc/headlamp 8080:80   # then http://localhost:8080
```

(`-p 8080:8080` on the kubectl container.) Keep the dashboard off the public internet: reach it
by port-forward or over a VPN. Rancher is the heavier alternative (users, monitoring app; ~4 GB
RAM on its VPS).

## 3. Network and keys

Generate the node homes (once per network, on a trusted machine):

```bash
docker build -t nira-gen - < deploy/k8s/gen.Dockerfile
docker run --rm -v "$PWD:/src:ro" -v "$PWD/../nira-testnet:/out" nira-gen \
  --out /out/net --nodes 6 --genesis-validators 4 --docker \
  --profile mainnet --chain-id <testnet chain id> --admin <admin address>
```

`--docker` makes each node's peers `nodeN:26656`, which are the chart's Services. Keep `net/`
(keys, operator.key) off git and backed up offline. Then:

```bash
sh deploy/k8s/load-keys.sh ../nira-testnet/net      # Secret nira-nodeN per node; never overwrites
```

## 4. Deploy

values file (ours, not in git), e.g. `nira-testnet/values.yaml`:

```yaml
image: ghcr.io/<org>/nirad:v0.1.0
imagePullSecrets: [{name: ghcr}]
nodes:
  - {name: node0, host: vps1, hostPorts: [26656], args: [--p2p.external-address, <vps1 ip>:26656]}
  - {name: node1, host: vps2, hostPorts: [26656], args: [--p2p.external-address, <vps2 ip>:26656]}
  - {name: node4, host: vps3, hostPorts: [26656, 26657, 8545, 8546], storage: 200Gi}   # public RPC
```

```bash
kubectl -n nira create secret docker-registry ghcr --docker-server=ghcr.io \
  --docker-username=<user> --docker-password=<read:packages token>
helm upgrade --install nira deploy/k8s/chart -n nira -f values.yaml
```

Two nodes with hostPort 26656 cannot share a VPS. Never give two entries the same Secret.

## 5. Operations

- **Logs, shell, status:** dashboard, or `kubectl -n nira logs -f node0-0`.
- **Restarts:** nirad restarts inside the pod (halt recovery relies on it); the pod restart count
  stays 0. There is no liveness probe on purpose.
- **Doppelgänger stop:** the pod stays Running but not Ready and logs
  `DOPPELGANGER stop`. Find and stop the other copy of that key, then
  `kubectl -n nira exec node1-0 -- rm /nira/home/hold`.
- **Maintenance with nirad stopped** (`nirad recovery unlock`, edits to config):
  ```bash
  kubectl -n nira exec node1-0 -- sh -c 'touch /nira/home/hold; kill $(cat /tmp/nirad.pid)'
  kubectl -n nira exec node1-0 -- nirad recovery unlock --home /nira/home
  kubectl -n nira exec node1-0 -- rm /nira/home/hold
  ```
- **Upgrade the binary:** set `image:` on one node, `helm upgrade`, check it, then the next.
  Every validator restart costs ~20 s of votes (the doppelgänger pause): never all at once,
  unless a chain upgrade height requires it.
- **Moving a node to another VPS:** the volume stays on the old VPS. Stop it (hold), copy
  `/var/lib/rancher/k3s/storage/<pvc dir>` over, then change `host:`. Never run both.

## Test (on a PC, all in Docker)

```bash
docker compose -f deploy/k8s/test/compose.yml up -d        # vps1..vps3
for v in vps1 vps2 vps3; do docker save nirachain/nirad:dev | docker exec -i nira-k3s-$v-1 ctr -n k8s.io images import -; done
```

kubectl from `alpine/k8s` on network `nira-k3s_default`, kubeconfig from volume
`nira-k3s_kube` (`kubeconfig.yaml`; replace `127.0.0.1` with `vps1`). Dashboard: install
Headlamp with `--set service.type=NodePort --set service.nodePort=30080`, open http://localhost:30080. Rehearsed 2026-12-06: 4 validators + 1 full
node over 3 VPSes; restart in place; hold; a copy of node1's key started next to it: both
copies stopped and stayed down, the chain went on with the other three.
