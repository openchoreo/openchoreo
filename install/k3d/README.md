# k3d Setup for OpenRiti

Local development setups for OpenRiti using k3d (k3s in Docker).

## Prerequisites

- Docker 20.10+
- k3d 5.8+
- kubectl 1.37+
- Helm 3.12+
- jq (for platform-owned workload-publisher OAuth configuration)

## Setup Options

### Single-Cluster Setup

All OpenRiti planes run in one k3d cluster.

[See single-cluster/README.md](./single-cluster/README.md)

### Multi-Cluster Setup

Each OpenRiti plane runs in its own k3d cluster.

[See multi-cluster/README.md](./multi-cluster/README.md)
