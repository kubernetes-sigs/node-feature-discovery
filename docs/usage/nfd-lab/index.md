---
title: "NFD lab"
layout: default
sort: 13
---

# NFD lab

A small kind cluster where you learn Node Feature Discovery (NFD) by running
it. No special hardware is needed. Each scenario is a set of tests you can
run, read and change.

The lab installs NFD v0.20.1, and the sample output on these pages comes
from that version.

## How NFD works

NFD consists of four components, described in the
[introduction](../../get-started/introduction.md). This lab uses three of them:

- **nfd-worker** runs on every node. It looks at the machine (CPU, kernel,
  PCI devices, ...) and writes what it finds into a `NodeFeature` object.
- **nfd-master** reads every `NodeFeature`, whoever wrote it, and turns the
  features into **labels on the Node**. A `NodeFeatureRule` tells it which
  custom labels to add.
- **nfd-gc** deletes `NodeFeature` objects that do not belong to any node.

```plaintext
nfd-worker ──────► NodeFeature ──► nfd-master ──► node labels
any other tool ──►      ▲               ▲
                        │          NodeFeatureRule
```

Pods then select nodes by those labels, for example with a `nodeSelector`.

## The lab cluster

Four nodes: the smallest cluster that runs NFD, plus two fake GPU nodes.

| Node | Real or fake | What runs there | Why it is in the lab |
|---|---|---|---|
| `nfd-lab-control-plane` | real | Kubernetes, nfd-master | Every cluster needs a control plane. nfd-master runs here. |
| `nfd-lab-worker` | real | nfd-worker, nfd-gc | Shows what nfd-worker discovers on its own. |
| `gpu-node-1` | fake | nothing | A node with an NVIDIA GPU, as far as NFD is told. |
| `gpu-node-2` | fake | nothing | A second GPU node, used for the cases that go wrong. |

**Why fake GPU nodes.** The scenarios need nodes that differ, some with a GPU
and some without. All kind nodes run on one machine, so they all report the
same features. The fake nodes come from [KWOK](https://kwok.sigs.k8s.io/):
they are real Node objects that show as `Ready`, and pods scheduled to them
show as `Running`, but no container runs. nfd-worker cannot run there, so NFD
knows nothing about them until you apply a `NodeFeature` that describes them.
That is the same way other tools feed NFD in a real cluster.

**Why the fake nodes have a taint.** `kwok.x-k8s.io/node=fake:NoSchedule`
keeps every pod off them unless the pod tolerates it. NFD's own pods do not,
so they run only on the real nodes. The scenario pods that should land on a
GPU node tolerate it.

## Run it

You need `kind`, `kubectl`, `helm`, `curl` and Docker (or Podman with its
Docker shim).

```bash
cd docs/usage/nfd-lab
./setup/setup.sh
```

This creates the cluster `kind-nfd-lab`, adds the fake nodes, installs NFD
from its released Helm chart, and puts the Chainsaw test runner in `.bin/`.
It takes about 2 minutes the first time. All versions are in
[`versions.env`](versions.env).

When it is done, you should see:

```bash
$ kubectl --context kind-nfd-lab get nodes
NAME                    STATUS   ROLES           AGE   VERSION
gpu-node-1              Ready    <none>          19h   kwok-v0.8.0
gpu-node-2              Ready    <none>          19h   kwok-v0.8.0
nfd-lab-control-plane   Ready    control-plane   19h   v1.37.0
nfd-lab-worker          Ready    <none>          19h   v1.37.0

$ kubectl --context kind-nfd-lab -n node-feature-discovery get pods \
    -o custom-columns=NAME:.metadata.name,NODE:.spec.nodeName,STATUS:.status.phase
NAME                                                 NODE                    STATUS
nfd-node-feature-discovery-gc-7c4bbff696-k7bl8       nfd-lab-worker          Running
nfd-node-feature-discovery-master-76f74755d7-fmjw9   nfd-lab-control-plane   Running
nfd-node-feature-discovery-worker-4db5m              nfd-lab-worker          Running
```

## Scenarios

| Scenario | What you learn |
|---|---|
| [01 Features to labels](scenarios/01-features-to-labels/index.md) | What nfd-worker finds on its own, how a `NodeFeature` tells NFD about a GPU it cannot see, and how a `NodeFeatureRule` turns that into a label a pod can select on. |
| [02 Writing rules](scenarios/02-writing-rules/index.md) | One label per device from a template, rules that build on other rules (and why their order matters), and which label prefixes are allowed. |
| [03 Annotations, resources and taints](scenarios/03-annotations-resources-taints/index.md) | Annotations, extended resources a pod can request, and taints, including the flag they need. |
| [04 Feature files](scenarios/04-feature-files/index.md) | How another pod feeds nfd-worker through a file on the node, features that are not labels, and features that expire. |
| [05 Topograph node groups](scenarios/05-topograph-node-groups/index.md) | `NodeFeatureGroup`, the feature gate it needs, and the groups NFD builds from what Topograph writes. |

Scenarios 03 and 05 change NFD's settings with `setup/nfd.sh` while they
run, and set them back at the end.

Each scenario's page explains it and has commands to try it by hand. To
run its tests:

```bash
./scenarios/run.sh scenarios/01-features-to-labels  # one scenario
./scenarios/run.sh                                  # all of them
```

Each test creates what it needs, checks the result and deletes what it
created, so you can run them in any order, as often as you like. Run one at
a time: they share the cluster.

## Clean up

```bash
./teardown/teardown.sh
```
