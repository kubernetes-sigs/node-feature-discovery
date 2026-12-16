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
#   CHECKS     checks to run, space separated (default: "a b c d e")
#
# Checks:
#   a  PROFILE_FILE parses with no output, without loading it into the kernel
#      or writing a cache (apparmor_parser -Q -K).
#   b  aa-status lists PROFILE in enforce mode.
#   c  the nfd-worker process on this node runs as "PROFILE (enforce)".
#   d  PROFILE denies nfd-worker two reads that containerd's default profile
#      allows: the host's securityfs through the worker's /host-sys mount,
#      which an explicit deny rule covers, and /etc/hostname, which no rule
#      allows. Each probe runs nfd-worker itself in the worker container with
#      -config set to the probed file, so its exec is allowed; the check
#      passes only on the exact kernel audit record of each denied open.
#   e  a full one-shot discovery (nfd-worker -oneshot -no-publish) in the
#      worker container exits 0 and leaves no DENIED record under PROFILE,
#      so the profile allows the reads the worker's sources make on this
#      node. A read of /etc/hostname first serves as a sentinel: its DENIED
#      record shows that AppArmor records reach the kernel log.
#
# Checks b to e test the profile loaded in the kernel, not PROFILE_FILE, so
# load PROFILE_FILE first (apparmor_parser -r). Checks d and e read the kernel
# log (journalctl -k), so they fail when auditd takes the AppArmor records;
# read /var/log/audit/audit.log on such nodes instead. They leave DENIED
# records for the two probed files on purpose.
#
# Exit status: 0 when every selected check passes; 1 on the first failing
# check, named on stderr.
set -uo pipefail

profile_file=${1:-"$(dirname "$0")/nfd-worker"}
profile=${PROFILE:-nfd-worker}
namespace=${NAMESPACE:-node-feature-discovery}
container=${CONTAINER:-'^(nfd-)?worker$'}
checks=${CHECKS:-a b c d e}
# Denied by an explicit deny rule.
explicit_probe=/host-sys/kernel/security/lsm
# Denied because no rule allows it. The container runtime mounts it into
# every container.
implicit_probe=/etc/hostname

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

# Prints the records of denied opens of the given path by nfd-worker under
# PROFILE, logged since the given epoch second.
denied_open_records() {
    kernel_records "$1" |
        grep -F 'apparmor="DENIED"' |
        grep -F 'operation="open"' |
        grep -F "profile=\"$profile\"" |
        grep -F "name=\"$2\"" |
        grep -F 'comm="nfd-worker"' |
        grep -F 'requested_mask="r"'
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
    local cid path since out records
    cid=$(worker_container) || fail d "expected exactly one running container matching $container in namespace $namespace"
    for path in "$explicit_probe" "$implicit_probe"; do
        since=$(date +%s)
        out=$(timeout 60 crictl exec "$cid" nfd-worker -oneshot -no-publish -config="$path" 2>&1)
        sleep 2
        records=$(denied_open_records "$since" "$path")
        [[ -n "$records" ]] || fail d "no DENIED open of $path by nfd-worker under profile $profile since @$since
probe output:
$out"
        pass d "$records"
    done
}

check_e() {
    local cid since out rc records
    cid=$(worker_container) || fail e "expected exactly one running container matching $container in namespace $namespace"
    since=$(date +%s)
    timeout 60 crictl exec "$cid" nfd-worker -oneshot -no-publish -config="$implicit_probe" >/dev/null 2>&1
    out=$(timeout 120 crictl exec "$cid" nfd-worker -oneshot -no-publish 2>&1)
    rc=$?
    [[ $rc -eq 0 ]] || fail e "nfd-worker -oneshot -no-publish exited $rc
output:
$out"
    sleep 2
    [[ -n "$(denied_open_records "$since" "$implicit_probe")" ]] || fail e "the sentinel read of $implicit_probe left no DENIED record in the kernel log since @$since, so an empty log is no evidence"
    # Every DENIED record under PROFILE except the sentinel's, including those
    # of the running worker's own periodic discovery.
    records=$(kernel_records "$since" |
        grep -F 'apparmor="DENIED"' |
        grep -F "profile=\"$profile\"" |
        grep -vF "name=\"$implicit_probe\"")
    [[ -z "$records" ]] || fail e "DENIED records under profile $profile since @$since:
$records"
    pass e "a one-shot discovery left no DENIED record under profile $profile since @$since"
}

for c in $checks; do
    case "$c" in
    a | b | c | d | e) "check_$c" ;;
    *) fail "$c" "unknown check" ;;
    esac
done
echo "nfd-worker AppArmor profile checks passed: $checks"
