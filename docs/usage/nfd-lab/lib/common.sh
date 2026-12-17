# Sourced by the setup, teardown and run scripts.

lab_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
source "$lab_dir/versions.env"
ctx="kind-$CLUSTER_NAME"
# Set by scenarios/run.sh for scripts that run inside a test.
[[ -n "${NFD_LAB_KUBECONFIG:-}" ]] && export KUBECONFIG="$NFD_LAB_KUBECONFIG"

kubectl() { command kubectl --context "$ctx" "$@"; }
helm() { command helm --kube-context "$ctx" "$@"; }

# The API server can refuse calls right after kind returns.
wait_for_api() {
    local deadline=$((SECONDS + ${1:-120}))
    until kubectl get --raw=/readyz >/dev/null 2>&1; do
        if (( SECONDS >= deadline )); then
            echo "error: the API server of context '$ctx' did not become ready" >&2
            return 1
        fi
        sleep 2
    done
}
