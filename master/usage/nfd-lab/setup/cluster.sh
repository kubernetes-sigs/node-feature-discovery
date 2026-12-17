#!/usr/bin/env bash
# Step 1: create the kind cluster, or reuse it.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/../lib/common.sh"

installed_kind="$(kind version | awk '{print $2}')"
if [[ "$installed_kind" != "$KIND_VERSION" ]]; then
    echo "warning: kind $installed_kind is installed, the lab was tested with $KIND_VERSION" >&2
fi

if kind get clusters 2>/dev/null | grep -Fxq "$CLUSTER_NAME"; then
    echo "Reusing kind cluster $CLUSTER_NAME"
else
    kind create cluster --name "$CLUSTER_NAME" --config "$lab_dir/setup/kind-config.yaml" --image "$KIND_NODE_IMAGE"
fi
wait_for_api
kubectl wait --for=condition=Ready node --all --timeout=180s
kubectl get nodes
