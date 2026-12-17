---
title: "Scenario 01: features to labels"
layout: default
sort: 1
---

# Scenario 01: features to labels

You will see:

- what nfd-worker discovers on a real node
- how a `NodeFeature` tells NFD that a node has a GPU
- how a `NodeFeatureRule` turns that into a label a pod can select on

## Files

| File | What it is |
|---|---|
| `nvidia-gpu-rule.yaml` | Labels a node `feature.node.kubernetes.io/nvidia-gpu=true` if it has an NVIDIA (`10de`) 3D controller (`0302`) |
| `../shared/gpu-node-1-nodefeature.yaml` | Says `gpu-node-1` has an H100 (vendor `10de`, device `2330`, class `0302`) |
| `rule-labels-gpu-node/pod.yaml` | Needs `nvidia-gpu=true`. Tolerates the KWOK taint so it can land on a fake node |
| `nodefeature-without-node-name/nodefeature.yaml` | The same GPU, without the label that names the node |

## Walk-through

Run from `docs/usage/nfd-lab/scenarios/01-features-to-labels`:

```bash
k() { kubectl --context kind-nfd-lab "$@"; }
```

### 1. What nfd-worker discovers

Setup installed nfd-worker on the node `nfd-lab-worker`. It looks at the
machine and writes a `NodeFeature` with the same name as the node:

```bash
$ k -n node-feature-discovery get nodefeatures
NAME             AGE
nfd-lab-worker   19h

$ k -n node-feature-discovery get nodefeature nfd-lab-worker -o json | jq -c '.spec | keys'
["features","labels"]
```

- `features`: everything it found (CPU flags, kernel version, PCI devices, ...).
  Rules match against these.
- `labels`: the labels it asks for, about 50 here.

nfd-master copies those labels onto the node:

```bash
$ k get node nfd-lab-worker -o json | jq '.metadata.labels'
...
"feature.node.kubernetes.io/kernel-version.full": "7.2.11-300.fc45.aarch64",
"feature.node.kubernetes.io/kernel-version.major": "7",
"feature.node.kubernetes.io/system-os_release.ID": "debian",
...
```

`gpu-node-1` and `gpu-node-2` have no `feature.node.kubernetes.io/*` labels.
No nfd-worker runs on them, so there is no `NodeFeature` for them.

### 2. Tell NFD that gpu-node-1 has a GPU

```bash
$ k apply -f ../shared/gpu-node-1-nodefeature.yaml
$ k apply -f rule-labels-gpu-node/pod.yaml
$ k get pod needs-gpu -o wide
NAME        READY   STATUS    RESTARTS   AGE   IP       NODE
needs-gpu   0/1     Pending   0          5s    <none>   <none>
```

The pod is `Pending`. NFD has the feature but no rule turns it into a label.

### 3. Apply the rule

```bash
$ k apply -f nvidia-gpu-rule.yaml
$ k get node gpu-node-1 -L feature.node.kubernetes.io/nvidia-gpu
NAME         STATUS   ROLES    AGE   VERSION       NVIDIA-GPU
gpu-node-1   Ready    <none>   19h   kwok-v0.8.0   true

$ k get pod needs-gpu -o wide
NAME        READY   STATUS    RESTARTS   AGE   IP           NODE
needs-gpu   1/1     Running   0          14s   10.244.2.1   gpu-node-1
```

The node has the label and the pod runs there. The rule says `nvidia-gpu`,
nfd-master adds the `feature.node.kubernetes.io/` prefix.

### 4. Delete the rule

```bash
$ k delete -f nvidia-gpu-rule.yaml
$ k get node gpu-node-1 -L feature.node.kubernetes.io/nvidia-gpu
NAME         STATUS   ROLES    AGE   VERSION       NVIDIA-GPU
gpu-node-1   Ready    <none>   19h   kwok-v0.8.0
```

nfd-master removes the label it created. Clean up:

```bash
k delete -f rule-labels-gpu-node/pod.yaml -f ../shared/gpu-node-1-nodefeature.yaml
```

### 5. A NodeFeature that names no node

```bash
$ k apply -f nvidia-gpu-rule.yaml -f nodefeature-without-node-name/nodefeature.yaml
$ k -n node-feature-discovery logs deploy/nfd-node-feature-discovery-gc
"node name label missing from NodeFeature object" nodefeature="default/gpu-node-2-gpu-agent"
"NodeFeature object has been deleted" nodefeature="default/gpu-node-2-gpu-agent"

$ k get node gpu-node-2 -L feature.node.kubernetes.io/nvidia-gpu
NAME         STATUS   ROLES    AGE   VERSION       NVIDIA-GPU
gpu-node-2   Ready    <none>   19h   kwok-v0.8.0
```

Without `nfd.node.kubernetes.io/node-name`, nfd-gc deletes the `NodeFeature`
and `gpu-node-2` gets no label. Clean up:

```bash
k delete -f nvidia-gpu-rule.yaml
```

## Run the tests

From `docs/usage/nfd-lab`:

```bash
./scenarios/run.sh scenarios/01-features-to-labels
```

| Test | Steps |
|---|---|
| `worker-discovers-features` | 1 |
| `rule-labels-gpu-node` | 2 to 4 |
| `nodefeature-without-node-name` | 5 |
