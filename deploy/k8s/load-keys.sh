#!/bin/sh
# Load node homes made by scripts/localnet.py --docker into the cluster: one Secret nira-<node>
# per home (config/ and data/; not operator.key, which the node does not use). An existing Secret
# is never replaced: a running validator's key must not change under it.
#   usage: load-keys.sh <dir with node0, node1, ...> [namespace, default nira]
set -e
ns=${2:-nira}
kubectl get ns "$ns" >/dev/null 2>&1 || kubectl create ns "$ns"
for h in "$1"/node*/; do
  n=$(basename "$h")
  if kubectl -n "$ns" get secret "nira-$n" >/dev/null 2>&1; then echo "nira-$n exists, kept"; continue; fi
  tar czf - -C "$h" config data | kubectl -n "$ns" create secret generic "nira-$n" --from-file=home.tgz=/dev/stdin
done
