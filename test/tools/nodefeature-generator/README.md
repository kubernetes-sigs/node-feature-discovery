# Synthetic NodeFeature Generator

A standalone utility for generating synthetic NFD NodeFeature
objects for integration testing and scalability experiments.

## Usage

Run from the repository root.

Generate homogeneous nodes:

    go run ./test/tools/nodefeature-generator --nodes=1000 --profile=homogeneous

Generate heterogeneous nodes:

    go run ./test/tools/nodefeature-generator --nodes=1000 --profile=heterogeneous

## Options

| Flag | Default | Description |
| --- | --- | --- |
| --nodes | 1000 | Number of nodes (1-10000) |
| --profile | homogeneous | Hardware profile |
| --node-prefix | synthetic-node | Node name prefix |
| --namespace | node-feature-discovery | NodeFeature namespace |

## Hardware profiles

- Homogeneous: synthetic GPU-equipped nodes.
- Heterogeneous: alternating GPU-equipped and CPU-only nodes.

Generated features are deterministic and do not represent
physical hardware discovery.

## Kubernetes integration

The generator outputs a NodeFeatureList in JSON format.
It does not create Kubernetes Nodes or modify a cluster.

For KWOK integration, use a node prefix matching the
simulated Kubernetes Node names.

Validate generated objects using a disposable test cluster with
the NFD CRDs installed and an existing test namespace.

Replace the context and namespace below with those of your test environment:

    TEST_CONTEXT=kind-nfd-test
    TEST_NAMESPACE=nfd-test

    go run ./test/tools/nodefeature-generator --nodes=4 --profile=heterogeneous --node-prefix=kwok-node --namespace="$TEST_NAMESPACE" |
      kubectl --context "$TEST_CONTEXT" apply --dry-run=server -f -

This validates API admission without creating resources.

## Testing

    go test ./test/tools/nodefeature-generator
    go test -race ./test/tools/nodefeature-generator
    go test -cover ./test/tools/nodefeature-generator

## Benchmarks

    go test ./test/tools/nodefeature-generator -run '^$' -bench . -benchmem -cpu=1

Benchmarks measure generation and serialization overhead,
not Kubernetes scheduler performance.
