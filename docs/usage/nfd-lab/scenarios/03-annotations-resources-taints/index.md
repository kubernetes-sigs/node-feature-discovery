---
title: "Scenario 03: annotations, resources and taints"
layout: default
sort: 3
---

# Scenario 03: annotations, resources and taints

You will see:

- a rule that adds an annotation and an extended resource a pod can request
- a rule that taints nodes, and why it does nothing until nfd-master is
  started with taints enabled

## Files

| File | What it is |
|---|---|
| `../shared/gpu-node-1-nodefeature.yaml` | Says `gpu-node-1` has an H100, as in scenario 01 |
| `annotation-and-extended-resource/rule.yaml` | Annotates H100 nodes with the GPU model. Gives every node that runs nfd-worker 4 `dongle` |
| `annotation-and-extended-resource/pod.yaml` | Needs 1 `dongle` |
| `taints-need-enable-flag/rule.yaml` | Taints NVIDIA GPU nodes `example.com/gpu=true:NoSchedule` |

## Walk-through

Run from `docs/usage/nfd-lab/scenarios/03-annotations-resources-taints`:

```bash
k() { kubectl --context kind-nfd-lab "$@"; }
k apply -f ../shared/gpu-node-1-nodefeature.yaml
```

### 1. An annotation and an extended resource

```bash
$ k apply -f annotation-and-extended-resource/rule.yaml
$ k get node gpu-node-1 -o 'jsonpath={.metadata.annotations.feature\.node\.kubernetes\.io/gpu-model}'
H100 SXM5 80GB

$ k get nodes -o 'custom-columns=NAME:.metadata.name,CAPACITY:.status.capacity.feature\.node\.kubernetes\.io/dongle,ALLOCATABLE:.status.allocatable.feature\.node\.kubernetes\.io/dongle'
NAME                    CAPACITY   ALLOCATABLE
gpu-node-1              <none>     <none>
gpu-node-2              <none>     <none>
nfd-lab-control-plane   <none>     <none>
nfd-lab-worker          4          4

$ k apply -f annotation-and-extended-resource/pod.yaml
$ k get pod needs-dongle -o wide
NAME           READY   STATUS    RESTARTS   AGE   IP            NODE
needs-dongle   1/1     Running   0          6s    10.244.1.20   nfd-lab-worker
```

nfd-master adds the `feature.node.kubernetes.io/` prefix to both. It writes
the resource into the node's `capacity`, and kubelet copies it to
`allocatable`, which is what the scheduler counts. The resource is on the
real worker because KWOK nodes have no kubelet to do that copy. Clean up:

```bash
k delete -f annotation-and-extended-resource/pod.yaml -f annotation-and-extended-resource/rule.yaml
```

### 2. Taints need a flag

```bash
$ k apply -f taints-need-enable-flag/rule.yaml
$ k get node gpu-node-1 -o jsonpath={.spec.taints}
[{"effect":"NoSchedule","key":"kwok.x-k8s.io/node","value":"fake"}]
```

Only the KWOK taint. nfd-master ignores `taints` in rules unless it runs with
`--enable-taints`. Turn it on with the chart value `master.enableTaints`:

```bash
$ ../../setup/nfd.sh --set master.enableTaints=true
$ k get node gpu-node-1 -o jsonpath={.spec.taints}
[{"effect":"NoSchedule","key":"kwok.x-k8s.io/node","value":"fake"},{"effect":"NoSchedule","key":"example.com/gpu","value":"true"}]

$ k delete -f taints-need-enable-flag/rule.yaml
$ k get node gpu-node-1 -o jsonpath={.spec.taints}
[{"effect":"NoSchedule","key":"kwok.x-k8s.io/node","value":"fake"}]
```

Deleting the rule removes the taint. nfd-master only removes taints it
added, so the KWOK taint stays. Clean up, and run `nfd.sh` without
arguments to turn taints off again:

```bash
k delete -f ../shared/gpu-node-1-nodefeature.yaml
../../setup/nfd.sh
```

## Run the tests

From `docs/usage/nfd-lab`:

```bash
./scenarios/run.sh scenarios/03-annotations-resources-taints
```

| Test | Steps |
|---|---|
| `annotation-and-extended-resource` | 1 |
| `taints-need-enable-flag` | 2 |
