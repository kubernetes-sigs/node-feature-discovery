#!/usr/bin/env bash
# Step 2: install KWOK and add the fake GPU nodes.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/../lib/common.sh"

url="https://github.com/kubernetes-sigs/kwok/releases/download/$KWOK_VERSION"
kubectl apply -f "$url/kwok.yaml"
# Retry until the Stage CRD from kwok.yaml is served.
for attempt in 1 2 3 4 5; do
    kubectl apply -f "$url/stage-fast.yaml" && break
    (( attempt == 5 )) && { echo "error: could not apply $url/stage-fast.yaml" >&2; exit 1; }
    sleep 3
done
kubectl -n kube-system rollout status deploy/kwok-controller --timeout=180s

kubectl apply -f "$lab_dir/setup/kwok-nodes.yaml"
kubectl wait --for=condition=Ready node -l type=kwok --timeout=120s
kubectl get nodes
