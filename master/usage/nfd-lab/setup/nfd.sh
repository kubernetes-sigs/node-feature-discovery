#!/usr/bin/env bash
# Step 3: install NFD from the released Helm chart.
# Extra arguments go to helm, e.g. --set master.enableTaints=true. Run with none to restore.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/../lib/common.sh"

helm upgrade --install nfd "$NFD_CHART" --version "$NFD_VERSION" \
    --namespace node-feature-discovery --create-namespace \
    -f "$lab_dir/setup/values.nfd.yaml" "$@" \
    --wait --timeout 5m
kubectl -n node-feature-discovery get pods -o wide
