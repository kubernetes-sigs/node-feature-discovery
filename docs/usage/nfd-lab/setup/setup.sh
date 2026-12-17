#!/usr/bin/env bash
set -euo pipefail
d="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

"$d/cluster.sh"
"$d/kwok.sh"
"$d/nfd.sh"
"$d/chainsaw.sh"
