---
title: "Scenario 04: feature files"
layout: default
sort: 4
---

# Scenario 04: feature files

You will see:

- how another pod on a node feeds nfd-worker by writing a file
- `+no-label`, a feature that rules can use but that is not a label
- `+expiry-time`, features that stop counting after a date

nfd-worker reads every file in `/etc/kubernetes/node-feature-discovery/features.d/`
on its node. Each line is `name=value`. Each feature becomes a label too,
unless the file says otherwise. A driver installer or a health check can
write such a file, without any Kubernetes API access.

## Files

| File | What it is |
|---|---|
| `writer-pod.yaml` | Copies the ConfigMap's file into `features.d` and removes it when the pod stops. It has no tolerations, so it runs on `nfd-lab-worker`, where nfd-worker runs |
| `file-becomes-label/feature-file.yaml` | `driver-ready=true` |
| `feature-without-label/feature-file.yaml` | `driver-version=580.65` under `# +no-label` |
| `feature-without-label/rule.yaml` | Labels `driver-installed=true` if the feature `driver-version` is there |
| `expired-features/feature-file.yaml` | `fresh=true`, then `stale=true` under an expiry time in 2020 |

The pod writes to a hidden file and renames it, so nfd-worker never reads a
half-written file. It waits 2s before the rename because nfd-worker ignores
further file events for up to 1s after it reports one, and would otherwise
only see the file on its next full scan, up to 60s later.

## Walk-through

Run from `docs/usage/nfd-lab/scenarios/04-feature-files`:

```bash
k() { kubectl --context kind-nfd-lab "$@"; }
```

### 1. A file becomes a label

```bash
$ k apply -f file-becomes-label/feature-file.yaml -f writer-pod.yaml
$ k get pod feature-writer -o wide
NAME             READY   STATUS    RESTARTS   AGE   IP            NODE
feature-writer   1/1     Running   0          8s    10.244.1.24   nfd-lab-worker

$ k get node nfd-lab-worker -L feature.node.kubernetes.io/driver-ready
NAME             STATUS   ROLES    AGE     VERSION   DRIVER-READY
nfd-lab-worker   Ready    <none>   3h42m   v1.37.0   true
```

The label has the `feature.node.kubernetes.io/` prefix, like the ones
nfd-worker finds itself. Delete the pod and it removes the file:

```bash
$ k delete -f writer-pod.yaml
$ k get node nfd-lab-worker -L feature.node.kubernetes.io/driver-ready
NAME             STATUS   ROLES    AGE     VERSION   DRIVER-READY
nfd-lab-worker   Ready    <none>   3h42m   v1.37.0
```

The label goes with it, so it is only there while the pod runs. Clean up:

```bash
k delete -f file-becomes-label/feature-file.yaml
```

### 2. A feature that is not a label

```bash
$ k apply -f feature-without-label/feature-file.yaml -f writer-pod.yaml -f feature-without-label/rule.yaml
$ k get node nfd-lab-worker -L feature.node.kubernetes.io/driver-version -L feature.node.kubernetes.io/driver-installed
NAME             STATUS   ROLES    AGE     VERSION   DRIVER-VERSION   DRIVER-INSTALLED
nfd-lab-worker   Ready    <none>   3h42m   v1.37.0                    true

$ k -n node-feature-discovery get nodefeature nfd-lab-worker -o json | jq -c '.spec.features.attributes."local.feature"'
{"elements":{"driver-version":"580.65"}}
```

`driver-version` is in the `NodeFeature` as the feature `local.feature`, so
the rule matches it, but it is not a label. `+no-label` applies to the next
line only. Clean up:

```bash
k delete -f writer-pod.yaml -f feature-without-label/feature-file.yaml -f feature-without-label/rule.yaml
```

### 3. Features that expire

```bash
$ k apply -f expired-features/feature-file.yaml -f writer-pod.yaml
$ k get node nfd-lab-worker -L feature.node.kubernetes.io/fresh -L feature.node.kubernetes.io/stale
NAME             STATUS   ROLES    AGE     VERSION   FRESH   STALE
nfd-lab-worker   Ready    <none>   3h42m   v1.37.0   true
```

`+expiry-time` applies to every line after it. The time is in the past, so
nfd-worker skips `stale`. A writer that may stop without cleaning up can set
an expiry time, so its features do not stay forever. Clean up:

```bash
k delete -f writer-pod.yaml -f expired-features/feature-file.yaml
```

## Run the tests

From `docs/usage/nfd-lab`:

```bash
./scenarios/run.sh scenarios/04-feature-files
```

| Test | Steps |
|---|---|
| `file-becomes-label` | 1 |
| `feature-without-label` | 2 |
| `expired-features` | 3 |
