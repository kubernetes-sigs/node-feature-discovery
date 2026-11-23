#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Check the nfd-worker AppArmor profile on a node where nfd-worker runs with
# appArmorProfile {type: Localhost, localhostProfile: nfd-worker}.
# Run as root on that node. Needs apparmor_parser, aa-status, crictl and
# journalctl.
#
# Usage: test-profile.sh [PROFILE_FILE]
#   PROFILE_FILE  profile source to parse (default: nfd-worker next to this
#                 script)
# Environment:
#   PROFILE    name of the loaded profile to check (default: nfd-worker)
#   NAMESPACE  namespace of the nfd-worker pod (default: node-feature-discovery)
#   CONTAINER  regular expression for the worker container name (default:
#              '^(nfd-)?worker$': nfd-worker with Kustomize, worker with Helm)
#   CHECKS     checks to run, space separated (default: "a b c d")
#
# Checks:
#   a  PROFILE_FILE parses with no output, without loading it into the kernel
#      or writing a cache (apparmor_parser -Q -K).
#   b  aa-status lists PROFILE in enforce mode.
#   c  the nfd-worker process on this node runs as "PROFILE (enforce)".
#   d  PROFILE denies nfd-worker a read that containerd's default profile
#      allows: the host's securityfs through the worker's /host-sys mount.
#      The probe runs nfd-worker itself in the worker container, so its exec
#      is allowed; the check passes only on the exact kernel audit record of
#      the denied open. It reads the kernel log (journalctl -k), so it fails
#      when auditd takes the AppArmor records; read
#      /var/log/audit/audit.log on such nodes instead.
#
# Exit status: 0 when every selected check passes; 1 on the first failing
# check, named on stderr.
set -uo pipefail

profile_file=${1:-"$(dirname "$0")/nfd-worker"}
profile=${PROFILE:-nfd-worker}
namespace=${NAMESPACE:-node-feature-discovery}
container=${CONTAINER:-'^(nfd-)?worker$'}
checks=${CHECKS:-a b c d}
probe_path=/host-sys/kernel/security/lsm

fail() {
    echo "FAIL ($1): $2" >&2
    exit 1
}

pass() {
    echo "PASS ($1): $2"
}

# Prints the container ID of the running nfd-worker container on this node.
worker_container() {
    local ids
    ids=$(crictl ps --state Running --name "$container" \
        --label "io.kubernetes.pod.namespace=$namespace" -q) || return 1
    [[ $(wc -w <<<"$ids") -eq 1 ]] || return 1
    echo "$ids"
}

# Prints kernel audit records logged since the given epoch second.
kernel_records() {
    journalctl -k --since "@$1" --no-pager -o cat
}

check_a() {
    local err rc
    [[ -r "$profile_file" ]] || fail a "cannot read $profile_file"
    err=$(apparmor_parser -Q -K "$profile_file" 2>&1 >/dev/null)
    rc=$?
    [[ $rc -eq 0 ]] || fail a "apparmor_parser -Q -K $profile_file exited $rc: $err"
    [[ -z "$err" ]] || fail a "apparmor_parser -Q -K $profile_file printed: $err"
    pass a "$profile_file parses with no output"
}

check_b() {
    local mode
    mode=$(aa-status | awk -v p="$profile" '
        / profiles are in enforce mode\./ { m = "enforce"; next }
        / profiles are in [a-z]+ mode\./  { m = $5; next }
        / processes (are|have) /          { m = ""; next }
        m != "" && $1 == p                { print m; exit }')
    [[ "$mode" == enforce ]] || fail b "aa-status: profile $profile mode is '${mode:-not loaded}', want enforce"
    pass b "aa-status lists $profile in enforce mode"
}

check_c() {
    local cid pid label
    cid=$(worker_container) || fail c "expected exactly one running container matching $container in namespace $namespace"
    pid=$(crictl inspect --output go-template --template '{{.info.pid}}' "$cid") || fail c "crictl inspect $cid failed"
    label=$(tr -d '\0\n' <"/proc/$pid/attr/current") || fail c "cannot read /proc/$pid/attr/current"
    [[ "$label" == "$profile (enforce)" ]] || fail c "nfd-worker pid $pid runs as '$label', want '$profile (enforce)'"
    pass c "nfd-worker pid $pid runs as '$label'"
}

check_d() {
    local cid since out records
    cid=$(worker_container) || fail d "expected exactly one running container matching $container in namespace $namespace"
    since=$(date +%s)
    out=$(timeout 60 crictl exec "$cid" nfd-worker -oneshot -no-publish -config="$probe_path" 2>&1)
    sleep 2
    records=$(kernel_records "$since" |
        grep -F 'apparmor="DENIED"' |
        grep -F 'operation="open"' |
        grep -F "profile=\"$profile\"" |
        grep -F "name=\"$probe_path\"" |
        grep -F 'comm="nfd-worker"' |
        grep -F 'requested_mask="r"')
    [[ -n "$records" ]] || fail d "no DENIED open of $probe_path by nfd-worker under profile $profile since @$since
probe output:
$out"
    pass d "$records"
}

for c in $checks; do
    case "$c" in
    a | b | c | d) "check_$c" ;;
    *) fail "$c" "unknown check" ;;
    esac
done
echo "nfd-worker AppArmor profile checks passed: $checks"
