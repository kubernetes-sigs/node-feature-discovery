---
title: "AppArmor"
layout: default
sort: 8
---

# Confined worker on AppArmor hosts

This opt-in deployment runs nfd-worker under a dedicated AppArmor profile,
`nfd-worker`, instead of the container runtime's default profile. The default
deployment is unchanged. Loading the profile is a node-administration step and
must be done on every node the worker runs on before the worker uses it.

On Ubuntu 24.04 and 26.04 with containerd, the worker already does full
discovery under containerd's default profile (`cri-containerd.apparmor.d`):
no AppArmor denials, `kernel.enabledmodule` and `features.d` labels present.
The default profile allows every file read, though, and its `/sys` rules only
cover the container's own `/sys`. Through the worker's `/host-sys` mount the
worker can still read, for example, the host's securityfs. The `nfd-worker`
profile limits the worker's reads to its own files and its read-only host
mounts.

The deployment only adds `appArmorProfile` to the worker container. The rest
of its security context is the default deployment's: non-root, all
capabilities dropped, `allowPrivilegeEscalation: false`, a read-only root
filesystem and read-only host mounts. nfd-master, nfd-gc and
nfd-topology-updater are not changed.

## Requirements

- Kubernetes v1.30 or later, for the `appArmorProfile` security context field.
  The Kustomize overlay
  [needs v1.32 or later](kustomize.md#older-kubernetes-versions).
- AppArmor 4.0 or later userspace on every node the worker runs on (Ubuntu
  24.04 or later). The profile declares `abi <abi/4.0>`, which older
  `apparmor_parser` versions refuse to load.
- AppArmor enabled and the profile loaded on every node the worker runs on.
  On any other node the worker does not run at all; read
  [Nodes without AppArmor or without the profile](#nodes-without-apparmor-or-without-the-profile)
  before deploying to a cluster that mixes node types.

## What the profile allows

[`deployment/apparmor/nfd-worker`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/apparmor/nfd-worker)
allows:

- reading the worker's configuration and `features.d`
  (`/etc/kubernetes/node-feature-discovery/`), its service account
  credentials, `/etc/hosts`, `/etc/resolv.conf` and `/etc/nsswitch.conf`;
- reading the kernel config in `/host-boot` (`/host-boot/config-*`) and the
  read-only host mounts `/host-etc/os-release`, `/host-lib`,
  `/host-proc/swaps`, `/host-sys`, `/host-usr/lib`, and `/host-usr/src` when
  the Helm value `worker.mountUsrSrc` mounts it;
- reading `/proc/modules`, the kernel release, `/proc/config.gz`,
  `/proc/sysinfo` (hypervisor detection on s390x), the listen backlog limit,
  the worker's own `/proc` entries and the cgroup CPU limit;
- TCP and UDP over IPv4 and IPv6, to reach the API server and DNS;
- signals from the container runtime, so the worker stops cleanly.

Everything else is denied. The profile grants no writes beyond the
`abstractions/base` defaults, no mount, no capabilities and no module loading,
and the worker cannot trace other processes. Reads of the host's securityfs
under `/host-sys/kernel/security` are denied and logged, and so are reads of
the other files in `/host-boot`, such as initrd images. A kernel config file
set with `sources.kernel.kconfigFile` must match one of the paths above, for
example `/host-boot/config-<release>`, or the worker cannot read it.

The profile allows all of `/host-sys`, because the feature sources read sysfs
trees that differ by architecture and hardware. That includes files the
worker does not need, such as cgroup files and EFI variables, which
containerd's default profile allows as well.

## Install the profile on each node

Run on every node the worker will run on, from a checkout of this repository:

```bash
sudo install -m 0644 deployment/apparmor/nfd-worker /etc/apparmor.d/nfd-worker
sudo apparmor_parser -r /etc/apparmor.d/nfd-worker
sudo grep '^nfd-worker ' /sys/kernel/security/apparmor/profiles
```

`apparmor_parser` prints nothing on success, and the last command prints
`nfd-worker (enforce)`. Because the profile is in `/etc/apparmor.d/`,
`apparmor.service` loads it again at boot.

## Deploy the confined worker

With Kustomize, apply the overlay:

```bash
kubectl apply -k deployment/overlays/apparmor
kubectl -n node-feature-discovery rollout status daemonset/nfd-worker
```

The overlay is `deployment/overlays/default` plus the
`deployment/components/apparmor` component. To use the component in your own
overlay, add it under `components:` after `components/common`, which creates
the worker's security context. It only adds `appArmorProfile` to the worker
container's security context, so it composes with components that set other
fields. It patches the `nfd-worker` DaemonSet only, so the one-shot worker Job
of `deployment/overlays/default-job` is not confined.

With Helm, add the values file to the install or upgrade:

```bash
helm upgrade --install nfd deployment/helm/node-feature-discovery \
  -n node-feature-discovery --create-namespace \
  -f deployment/apparmor/worker-values.yaml
```

The values file only sets `worker.securityContext.appArmorProfile`. Helm merges
it into the chart's `worker.securityContext`, so the chart's hardening defaults
and any security context fields from your other values files are kept.

Deployments managed by the [NFD operator](operator.md) opt in through the
NodeFeatureDiscovery object instead: set `spec.operand.workerSecurityContext`
as described in
[Worker AppArmor profile and SELinux options](operator.md#worker-apparmor-profile-and-selinux-options).

## Verify

Readiness does not prove discovery. Check the process, the kernel log and the
discovered features on each node:

```bash
sudo cat /proc/$(pgrep -x nfd-worker)/attr/current
sudo journalctl -k | grep 'apparmor="DENIED"' | grep 'profile="nfd-worker"'
```

Expected: `nfd-worker (enforce)` and no denial records. When auditd is
running, the kernel sends AppArmor records to the audit log instead of the
kernel log, so search there:

```bash
sudo grep 'apparmor="DENIED"' /var/log/audit/audit.log | grep 'profile="nfd-worker"'
```

Then compare the kernel module counts in the node's NodeFeature object with
the node's own. A worker that cannot read `modules.builtin` still publishes
`kernel.enabledmodule`, with the loaded modules only. On the node, count the
loaded modules, then the loaded and built-in modules together:

```bash
awk '{print $1}' /proc/modules | sort -u | wc -l
{ awk '{print $1}' /proc/modules
  awk -F/ '/\.ko$/ {sub(/\.ko$/, "", $NF); print $NF}' \
    /lib/modules/"$(uname -r)"/modules.builtin
} | sort -u | wc -l
```

The NodeFeature object must report the same two numbers, as the element
counts of `kernel.loadedmodule` and `kernel.enabledmodule`:

```bash
kubectl -n node-feature-discovery get nodefeature <node> \
  -o go-template='{{len (index .spec.features.flags "kernel.loadedmodule").elements}} {{len (index .spec.features.flags "kernel.enabledmodule").elements}}{{"\n"}}'
```

When the two numbers in the NodeFeature object are equal and
`modules.builtin` lists modules, the worker could not read `modules.builtin`.
The worker discovers again every 60 seconds by default, so a module loaded or
unloaded within the last minute can make the counts differ.

Then check that `kernel.config` is in the NodeFeature object (a missing kernel
config also shows up as a `failed to read kconfig` error in the worker log)
and that a `features.d` input shows up as a label within a few seconds:

```bash
kubectl -n node-feature-discovery get nodefeature <node> \
  -o go-template='{{len (index .spec.features.attributes "kernel.config").elements}}{{"\n"}}'
echo nfd.apparmor.check=true | \
  sudo tee /etc/kubernetes/node-feature-discovery/features.d/apparmor-check
kubectl get node <node> -L feature.node.kubernetes.io/nfd.apparmor.check
sudo rm /etc/kubernetes/node-feature-discovery/features.d/apparmor-check
```

`deployment/apparmor/test-profile.sh` runs the profile checks on a node, as
root, with `crictl` and `journalctl` available:

```bash
sudo deployment/apparmor/test-profile.sh deployment/apparmor/nfd-worker
```

It checks that the profile file parses without warnings, that the
`nfd-worker` profile is loaded in enforce mode and that the running worker is
confined by it. It then checks that the profile denies the worker two reads
that containerd's default profile allows: `/host-sys/kernel/security/lsm`,
which an explicit deny rule covers, and `/etc/hostname`, which no rule
allows. Last, it runs a full one-shot discovery in the worker container and
fails on any AppArmor denial under the profile, so it also catches a read on
this node that the profile denies but the worker needs.

All checks after the parse test the profile loaded in the kernel, not the
file given on the command line, so load the file first, as in
[Install the profile on each node](#install-the-profile-on-each-node). The
denial checks leave denial records for `/host-sys/kernel/security/lsm` and
`/etc/hostname` on purpose. The script reads the kernel log, so it fails when
auditd takes the AppArmor records. Set `NAMESPACE` if the worker does not run
in `node-feature-discovery`.

Explicit `deny` rules in AppArmor profiles, including containerd's default
profile, do not produce audit records unless the kernel's AppArmor audit mode
is `noquiet`. When many records arrive at once, the kernel may also drop some
("callbacks suppressed" in the kernel log). Keep both in mind when an empty
kernel log is used as evidence.

## Nodes without AppArmor or without the profile

The component applies to every node the worker DaemonSet reaches. Measured
with Kubernetes v1.36 and v1.37 and containerd 2.3:

- On a node without AppArmor (for example a RHEL-family node), the kubelet
  rejects the pod: phase `Failed`, reason `AppArmor`,
  "Cannot enforce AppArmor: AppArmor is not enabled on the host". The
  DaemonSet controller deletes and recreates it continuously.
- On a node with AppArmor but without the `nfd-worker` profile loaded, the
  pod is admitted but the container is never created: `CreateContainerError`,
  "failed to generate apparmor spec opts: apparmor profile not found
  nfd-worker".

In both cases the worker does not run, so the node gets no new or updated
labels. Use the AppArmor deployment only when every node the worker runs on
has the profile loaded, or restrict the worker to those nodes. For example,
label the nodes after installing the profile and select them:

```bash
kubectl label node <node> example.com/nfd-worker-apparmor=loaded
helm upgrade --install nfd deployment/helm/node-feature-discovery \
  -n node-feature-discovery -f deployment/apparmor/worker-values.yaml \
  --set-string 'worker.nodeSelector.example\.com/nfd-worker-apparmor=loaded'
```

With Kustomize, add the same `nodeSelector` to the `nfd-worker` DaemonSet in
your overlay. Nodes outside the selector run no worker, so discovery stops on
them and their NFD labels are no longer updated.

## Rollback

Restore the default worker and wait for the rollout before unloading the
profile. With Kustomize:

```bash
kubectl apply -k deployment/overlays/default
kubectl -n node-feature-discovery rollout status daemonset/nfd-worker
```

With Helm, upgrade the release with `--reset-values` and your other values
files, without `deployment/apparmor/worker-values.yaml`:

```bash
helm upgrade nfd deployment/helm/node-feature-discovery \
  -n node-feature-discovery --reset-values
kubectl -n node-feature-discovery rollout status \
  daemonset/nfd-node-feature-discovery-worker
```

Without `--reset-values`, an upgrade that is given no values reuses the
previous release's values, `appArmorProfile` included. `--reuse-values` keeps
them too.

Then check that no DaemonSet in the namespace still sets an AppArmor profile.
The command must print an empty line:

```bash
kubectl -n node-feature-discovery get daemonset \
  -o jsonpath='{..appArmorProfile}{"\n"}'
```

Unload and remove the profile on each node only after that:

```bash
sudo apparmor_parser -R /etc/apparmor.d/nfd-worker
sudo rm /etc/apparmor.d/nfd-worker
```
