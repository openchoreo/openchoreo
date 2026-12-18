# k3d Setup for OpenRiti

Local development setups for OpenRiti using k3d (k3s in Docker).

## Prerequisites

- Docker 20.10+
- k3d 5.8+
- kubectl 1.37+
- Helm 3.12+
- jq (for platform-owned workload-publisher OAuth configuration)

## Setup Options

### Rerunning the installer on an existing cluster

Before rerunning `k3d-install.sh`, pause all build submission sources (webhooks,
automation, console and CLI users) and drain all nonterminal WorkflowRuns across
namespaces. Include runs retrying rendering without a run reference, such as
`WorkflowRenderingFailed`: correct their errors and wait for completion, or
delete unwanted runs. The installer refuses to reuse a cluster unless
`OPENRITI_MAINTENANCE_WINDOW=true` is set and every existing WorkflowRun has
`WorkflowCompleted=True`. It fails closed if the drain check cannot be completed.

After pausing submissions and draining runs, rerun with the same options, for example:

```bash
OPENRITI_MAINTENANCE_WINDOW=true ./install/k3d/k3d-install.sh --with-build
```

Keep submissions paused until installation succeeds and verify the live OAuth
arguments of all affected builders and token endpoint reachability from the
workflow plane, following the [routing verification procedure](./build-cache/README.md#53-restore-original-workflow-templates-and-ci-workflows).
If installation fails, keep submissions paused until recovery and verification
complete. Fixing a live builder does not repair a run already rendered with the
temporary route; inspect such runs and any images pushed before resubmitting.

### Single-Cluster Setup

All OpenRiti planes run in one k3d cluster.

[See single-cluster/README.md](./single-cluster/README.md)

### Multi-Cluster Setup

Each OpenRiti plane runs in its own k3d cluster.

[See multi-cluster/README.md](./multi-cluster/README.md)
