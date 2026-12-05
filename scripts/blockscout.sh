#!/usr/bin/env bash
# Build the Nira explorer images (nira-blockscout:dev, nira-blockscout-frontend:dev) from
# github.com/nnlgsakib/nira-explorer: Blockscout's last GPL-3.0 releases with the Nira pages.
set -euo pipefail
cd "$(dirname "$0")/.."
D=${EXPLORER_DIR:-$PWD/nira-explorer}
[ -d "$D" ] || git clone -q -c core.autocrlf=false https://github.com/nnlgsakib/nira-explorer.git "$D"
"$D/scripts/build.sh"
