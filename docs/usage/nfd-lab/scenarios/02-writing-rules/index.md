---
title: "Scenario 02: writing rules"
layout: default
sort: 2
---

# Scenario 02: writing rules

You will see:

- one rule that makes a label for each device it matches
- how one rule uses the result of another, and why the order of rules matters
- which label prefixes nfd-master accepts

All three use `gpu-node-2`, which has an H100 GPU and a ConnectX-7 InfiniBand NIC.

## Files

| File | What it is |
|---|---|
| `gpu-node-2-nodefeature.yaml` | Says `gpu-node-2` has an H100 (`10de:2330`, class `0302`) and a ConnectX-7 (`15b3:1021`, class `0207`) |
| `labels-from-template/rule.yaml` | A `labelsTemplate` that writes one label per matched device |
| `chain-rules-with-vars/devices-rule.yaml` | Sets the vars `has-gpu` and `has-ib`. Vars are not labels, other rules read them |
| `chain-rules-with-vars/ai-node-rule.yaml` | Labels `ai-node=true` if `has-gpu` and `has-ib` are set |
| `chain-rules-with-vars/one-object-rule.yaml` | The same three rules in one object |
| `allowed-label-prefixes/rule.yaml` | One label with the prefix `example.com/`, one with `example.kubernetes.io/` |

## Walk-through

Run from `docs/usage/nfd-lab/scenarios/02-writing-rules`:

```bash
k() { kubectl --context kind-nfd-lab "$@"; }
k apply -f gpu-node-2-nodefeature.yaml
```

### 1. One label per device

```bash
$ k apply -f labels-from-template/rule.yaml
$ k get node gpu-node-2 -o json | jq .metadata.labels
...
"feature.node.kubernetes.io/pci-10de-2330.present": "true",
"feature.node.kubernetes.io/pci-15b3-1021.present": "true",
...
```

The template runs once over the matched devices, so the node gets one label
for each. A new device on the node needs no change to the rule. Clean up:

```bash
k delete -f labels-from-template/rule.yaml
```

### 2. The order of rules

`ai-node-rule.yaml` reads `has-gpu` and `has-ib` from `rule.matched`, which
holds what earlier rules produced. Apply it with `devices-rule.yaml`, which
sets them:

```bash
$ k apply -f chain-rules-with-vars/devices-rule.yaml -f chain-rules-with-vars/ai-node-rule.yaml
$ k get node gpu-node-2 -L feature.node.kubernetes.io/ai-node
NAME         STATUS   ROLES    AGE     VERSION       AI-NODE
gpu-node-2   Ready    <none>   4m35s   kwok-v0.8.0
```

No label. nfd-master runs `NodeFeatureRule` objects in the order of their
names. `nfd-lab-ai-node` comes before `nfd-lab-devices`, so the vars are not
set yet when it runs. Put the rules in one object instead, where they run in
the order they are written:

```bash
$ k delete -f chain-rules-with-vars/devices-rule.yaml -f chain-rules-with-vars/ai-node-rule.yaml
$ k apply -f chain-rules-with-vars/one-object-rule.yaml
$ k get node gpu-node-2 -L feature.node.kubernetes.io/ai-node
NAME         STATUS   ROLES    AGE     VERSION       AI-NODE
gpu-node-2   Ready    <none>   4m39s   kwok-v0.8.0   true
```

Clean up:

```bash
k delete -f chain-rules-with-vars/one-object-rule.yaml
```

### 3. Label prefixes

```bash
$ k apply -f allowed-label-prefixes/rule.yaml
$ k get node gpu-node-2 -L example.com/gpu -L example.kubernetes.io/gpu
NAME         STATUS   ROLES    AGE     VERSION       GPU    GPU
gpu-node-2   Ready    <none>   4m42s   kwok-v0.8.0   true

$ k -n node-feature-discovery logs deploy/nfd-node-feature-discovery-master | grep "ignoring label"
E1214 05:43:36.315314       1 nfd-master.go:496] "ignoring label" err="namespace \"example.kubernetes.io\" is not allowed" labelKey="example.kubernetes.io/gpu" labelValue=""
```

A vendor prefix like `example.com/` is kept as it is. `kubernetes.io` and
its subdomains are refused, except `feature.node.kubernetes.io` and
`profile.node.kubernetes.io`. nfd-master drops the refused label and keeps
the rest of the rule. Clean up:

```bash
k delete -f allowed-label-prefixes/rule.yaml -f gpu-node-2-nodefeature.yaml
```

## Run the tests

From `docs/usage/nfd-lab`:

```bash
./scenarios/run.sh scenarios/02-writing-rules
```

| Test | Steps |
|---|---|
| `labels-from-template` | 1 |
| `chain-rules-with-vars` | 2 |
| `allowed-label-prefixes` | 3 |
