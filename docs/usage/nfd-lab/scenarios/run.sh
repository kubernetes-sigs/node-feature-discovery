#!/usr/bin/env bash
# Usage: scenarios/run.sh [scenario dir] [chainsaw flags]. With no dir, runs every scenario.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/../lib/common.sh"

export PATH="$lab_dir/.bin:$PATH"
# Tests that change NFD settings call setup/nfd.sh on this cluster.
# Chainsaw gives scripts its own kubeconfig, so pass on this one.
export CLUSTER_NAME NFD_LAB_KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"
command -v chainsaw >/dev/null || { echo "chainsaw is not installed, run setup/chainsaw.sh" >&2; exit 1; }

# Pass a scenario dir on as an absolute path. Other arguments go to chainsaw unchanged.
args=()
has_dir=false
for arg in "$@"; do
    dir=""
    for candidate in "$arg" "$lab_dir/$arg"; do
        [[ -d "$candidate" ]] && dir="$(cd -- "$candidate" && pwd)" && break
    done
    if [[ "$dir" == "$lab_dir/scenarios" || "$dir" == "$lab_dir/scenarios/"* ]]; then
        args+=("$dir"); has_dir=true
    else
        args+=("$arg")
    fi
done
$has_dir || args+=("$lab_dir/scenarios")
exec chainsaw test --config "$lab_dir/scenarios/chainsaw-config.yaml" --kube-context "$ctx" "${args[@]}"
