---
title: "Scenario 05: Topograph node groups"
layout: default
sort: 5
---

# Scenario 05: Topograph node groups

You will see:

- what a `NodeFeatureGroup` is, a rule whose result is a list of nodes
  instead of labels
- that nfd-master only fills that list when the `NodeFeatureGroupAPI`
  feature gate is on
- example objects like the ones
  [Topograph](https://github.com/dsx-ai-factory/topograph)'s `nfd` engine
  writes, and the groups NFD builds from them
- that a rule can turn the same features into node labels, with or without the gate

Topograph finds which network switch each node is under. Its `nfd` engine
writes that as one `NodeFeature` per node and one `NodeFeatureGroup` per
switch. nfd-master then lists the nodes under each switch in the group's
`status.nodes`. A scheduler can read those lists to keep a job's pods under
one switch.

## Files

| File | What it is |
|---|---|
| `groups-need-feature-gate/nodefeatures.yaml` | `gpu-node-1` under leaf switch `leaf-1`, `gpu-node-2` under `leaf-2`, both under spine switch `spine-1` |
| `groups-need-feature-gate/groups.yaml` | One group for `leaf-1`, one for `spine-1` |
| `groups-need-feature-gate/rule.yaml` | Labels each node with its leaf and spine switch. `@topograph.network.fabric-tier-0` takes the label value from that feature |

The objects are an example, in the `node-feature-discovery` namespace
Topograph uses. For the exact objects Topograph writes, see its
[nfd engine docs](https://github.com/dsx-ai-factory/topograph/blob/main/docs/engines/nfd.md).
Topograph's `nfd` engine puts nothing on the nodes. The rule is added here
to show the difference between rules and groups.

To see Topograph create these objects itself, run its demo
[`demos/test-nfd`](https://github.com/dsx-ai-factory/topograph/tree/main/demos/test-nfd).

## Walk-through

Run from `docs/usage/nfd-lab/scenarios/05-topograph-node-groups`:

```bash
k() { kubectl --context kind-nfd-lab "$@"; }
```

### 1. Labels, but no groups without the feature gate

```bash
$ k apply -f groups-need-feature-gate/nodefeatures.yaml -f groups-need-feature-gate/groups.yaml -f groups-need-feature-gate/rule.yaml
$ k get nodes -l type=kwok -L feature.node.kubernetes.io/leaf-switch -L feature.node.kubernetes.io/spine-switch
NAME         STATUS   ROLES    AGE   VERSION       LEAF-SWITCH   SPINE-SWITCH
gpu-node-1   Ready    <none>   37s   kwok-v0.8.0   leaf-1        spine-1
gpu-node-2   Ready    <none>   37s   kwok-v0.8.0   leaf-2        spine-1

$ k -n node-feature-discovery get nodefeaturegroups -o 'custom-columns=NAME:.metadata.name,NODES:.status.nodes[*].name'
NAME                              NODES
topograph-fabric-tier-0-leaf-1    <none>
topograph-fabric-tier-1-spine-1   <none>
```

nfd-master has read the `NodeFeature`s, since the rule labelled both nodes.
The groups are still empty. The `NodeFeatureGroupAPI` gate is off by default,
so nfd-master does not look at groups.

### 2. Turn the gate on

```bash
$ ../../setup/nfd.sh --set featureGates.NodeFeatureGroupAPI=true
$ k -n node-feature-discovery get nodefeaturegroups -o 'custom-columns=NAME:.metadata.name,NODES:.status.nodes[*].name'
NAME                              NODES
topograph-fabric-tier-0-leaf-1    gpu-node-1
topograph-fabric-tier-1-spine-1   gpu-node-1,gpu-node-2
```

nfd-master restarts with the gate and fills each group with the nodes that
match its rule. Clean up, and run `nfd.sh` without arguments to turn the gate
off again:

```bash
k delete -f groups-need-feature-gate/rule.yaml -f groups-need-feature-gate/groups.yaml -f groups-need-feature-gate/nodefeatures.yaml
../../setup/nfd.sh
```

## Run the tests

From `docs/usage/nfd-lab`:

```bash
./scenarios/run.sh scenarios/05-topograph-node-groups
```

| Test | Steps |
|---|---|
| `groups-need-feature-gate` | 1 and 2 |
