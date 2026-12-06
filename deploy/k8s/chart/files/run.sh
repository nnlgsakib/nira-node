#!/bin/sh
# nirad supervisor for Kubernetes. Like the systemd unit: nirad is started again after it stops
# (halt recovery stops it on purpose), except after a doppelgänger stop (exit 3): then the file
# $H/hold is written and nirad stays down until an operator deletes it. The hold file also keeps
# nirad stopped for maintenance (`nirad recovery unlock`, key changes); see deploy/k8s/README.md.
H=/nira/home
[ -f $H/config/genesis.json ] || tar xzf /nira/init/home.tgz -C $H || exit 1
stop=
trap 'stop=1; kill -TERM $p 2>/dev/null' TERM INT
while [ -z "$stop" ]; do
  if [ -f $H/hold ]; then
    echo "hold: $H/hold exists, nirad not started"
    sleep 10 & p=$!; wait $p; continue
  fi
  nirad start --home $H --log_no_color "$@" & p=$!
  echo $p > /tmp/nirad.pid
  while kill -0 $p 2>/dev/null; do wait $p; c=$?; done
  [ -n "$stop" ] && exit $c
  if [ "$c" = 3 ]; then
    echo "DOPPELGANGER stop: another node runs this consensus key. Stop it, then delete $H/hold."
    touch $H/hold
  fi
  sleep 5
done
