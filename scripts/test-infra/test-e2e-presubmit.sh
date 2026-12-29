#!/bin/bash -e
set -o pipefail

# Configure environment
export KIND_VERSION="v0.23.0"
export HELM_VERSION="v3.17.3"
export KIND_NODE_IMAGE="kindest/node:v1.30.2"
export CLUSTER_NAME="nfd-e2e"
export KUBECONFIG="/tmp/kubeconfig_$CLUSTER_NAME"
export IMAGE_REPO="registry.local/node-feature-discovery"
export IMAGE_TAG_NAME=$(git describe --tags --dirty --always --match "v*")

mode=${1:-operand}
case "$mode" in
    operand) ;;
    operator)
        set -e
        KUBECONFIG=$(mktemp "$KUBECONFIG.XXXXXX")
        trap 'rm -f -- "$KUBECONFIG"' EXIT
        ;;
    *) echo "Usage: $0 [operand|operator]" >&2; exit 2 ;;
esac

# Install kind
go install sigs.k8s.io/kind@$KIND_VERSION

# Install helm (required for helm e2e tests)
curl -sfL https://raw.githubusercontent.com/helm/helm/master/scripts/get-helm-3 | bash -s -- --version $HELM_VERSION

# create a cluster with the local registry enabled in containerd
cat <<EOF | kind create cluster --kubeconfig $KUBECONFIG --image $KIND_NODE_IMAGE --config=-
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
name: $CLUSTER_NAME
nodes:
- role: control-plane
- role: worker
- role: worker
EOF

if [[ "$mode" == operator ]]; then
    trap '
        kind delete cluster --name "$CLUSTER_NAME" --kubeconfig "$KUBECONFIG" || true
        rm -f -- "$KUBECONFIG"
    ' EXIT
fi

# build the local image
make image IMAGE_REPO=$IMAGE_REPO IMAGE_TAG_NAME=$IMAGE_TAG_NAME

# push the image to the local registry
kind load docker-image $IMAGE_REPO:$IMAGE_TAG_NAME --name $CLUSTER_NAME

if [[ "$mode" == operator ]]; then
    export E2E_OPERATOR_IMAGE_REPO="registry.local/node-feature-discovery-operator"
    export E2E_OPERATOR_IMAGE_TAG="$IMAGE_TAG_NAME"
    export E2E_GINKGO_LABEL_FILTER=operator
    operator_image="$E2E_OPERATOR_IMAGE_REPO:$E2E_OPERATOR_IMAGE_TAG"
    make image-operator OPERATOR_IMAGE_REPO="$E2E_OPERATOR_IMAGE_REPO" OPERATOR_IMAGE_TAG="$operator_image"
    kind load docker-image "$operator_image" --name "$CLUSTER_NAME"
fi

# run the tests
make e2e-test IMAGE_REPO=$IMAGE_REPO IMAGE_TAG_NAME=$IMAGE_TAG_NAME E2E_PULL_IF_NOT_PRESENT=true
