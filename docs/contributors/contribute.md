# Contributing to OpenChoreo Development

## Prerequisites

- Go version v1.27.0+
- Docker version 23.0+
- Make version 3.8+
- Kubernetes cluster with version v1.31.0+
- Kubectl version v1.31.0+
- Helm version v3.16.0+
- uv version 0.8.0+
- k3d version 5.8+ (for the k3d development setup below)
- Kind version v0.27.0 (checked by `check-tools.sh`)
- Kubebuilder version v4.3.0 to v4.4.0 (checked by `check-tools.sh`)


To verify the tool versions, run the following command:
   ```sh
   ./check-tools.sh
   ```

## Getting Started

The OpenChoreo project is built using the [Kubebuilder](https://book.kubebuilder.io/) framework and uses Make for build automation.
After cloning the repository following the [github_workflow.md](github_workflow.md), run the following command to see all the available make targets:

```sh
make help
```

### Setting Up the k3d Kubernetes Cluster

For testing and development, we recommend using k3d (Kubernetes in Docker). The single-cluster setup creates one k3d cluster named `openchoreo` (kube context `k3d-openchoreo`) that runs all the planes. A multi-cluster setup, with one cluster per plane, is also available. See [install/k3d/README.md](../../install/k3d/README.md).

#### Step-by-Step Setup

1. Create the cluster and install OpenChoreo by following the
   [single-cluster setup guide](../../install/k3d/single-cluster/README.md). It creates the k3d cluster,
   installs the prerequisites, and installs and registers each plane from your local checkout.

2. Build the components from your local checkout, load the images into the cluster, and restart the deployments:

   ```sh
   make k3d.update
   ```

> [!NOTE]
> `make k3d.build` and `make k3d.load` only build and import the images. They do not restart pods that are already running, so use `make k3d.update` once OpenChoreo is installed.

3. Verify the deployment:

   ```sh
   make k3d.status
   ```

   `make k3d.status` only lists pods, and `make k3d.update` does not fail if a rollout restart fails. To confirm that a component is running the new image, check its rollout, for example:
   ```sh
   kubectl --context k3d-openchoreo -n openchoreo-control-plane rollout status deployment/controller-manager
   ```

   Or check individual plane pods:
   ```sh
   kubectl --context k3d-openchoreo get pods -n openchoreo-control-plane
   kubectl --context k3d-openchoreo get pods -n openchoreo-data-plane
   ```

4. Run controller manager locally (for development):

   To run the controller manager locally during development:

   - First, scale down the existing controller deployment:
   ```sh
   kubectl --context k3d-openchoreo -n openchoreo-control-plane scale deployment controller-manager --replicas=0
   ```

   - Then, run the manager with webhooks disabled:
   ```sh
   make go.run.manager ENABLE_WEBHOOKS=false
   ```

> [!WARNING]
> The admission webhooks (`failurePolicy: Fail`) are served by the in-cluster `controller-manager`, and the local manager runs with webhooks disabled. While the deployment is scaled down, creating or updating resources covered by these webhooks (for example `Project`, `Component`, `Workload`) is rejected by the API server. Stop the local manager first (for example with `Ctrl+C`), then scale the deployment back up. Do not run both at the same time, because the in-cluster manager uses leader election and the local one does not, so both would reconcile the same resources:
> ```sh
> kubectl --context k3d-openchoreo -n openchoreo-control-plane scale deployment controller-manager --replicas=1
> ```

> [!TIP]
> The main controller runs as a deployment in the cluster. For rapid development iteration, you can run it locally while keeping other components in the cluster.

### Component-Specific Operations

- Build specific component: `make k3d.build.<component>` (controller, openchoreo-api, observer, cluster-gateway, cluster-agent, remote-agent, remote-agent-router)
- Load specific component: `make k3d.load.<component>` (same components as above)
- Update specific component: `make k3d.update.<component>` (rebuild, load, and restart). For `remote-agent` it only rebuilds and loads the image, since agents are provisioned on demand and pick up the new image the next time they are provisioned
- Update all components: `make k3d.update` (rebuild, load, and restart)
- Uninstall a plane: `make k3d.uninstall.<plane>` (control-plane, data-plane, workflow-plane, observability-plane), or `make k3d.uninstall` for all planes
- View logs: `make k3d.logs.<component>` (controller, openchoreo-api, observer)

### Cleanup

To delete the k3d cluster:

```sh
k3d cluster delete openchoreo
```

### Port Access

Once the cluster is running, you can access services via localhost:

- **Control Plane UI**: http://openchoreo.localhost:8080 (when the portal is installed)
- **Control Plane API**: http://api.openchoreo.localhost:8080
- **Data Plane Workloads**: http://localhost:19080 (kgateway)
- **Workflow Plane**: Argo Workflows at http://localhost:10081, Registry at http://localhost:10082
- **Observability**: Observer API at http://observer.openchoreo.localhost:11080, OpenSearch API at http://localhost:11082

See the [port mappings](../../install/k3d/single-cluster/README.md#port-mappings) for the full list.

### Building and Running the Binaries

This project comprises multiple binaries, mainly the `manager` binary and the `occ` CLI tool.
To build all the binaries, run:

```sh
make go.build
```

This will produce the binaries in the `bin/dist` directory based on your OS and architecture.
You can directly run the `manager` or `occ` binary this location to try out.

### Incremental Development

Rather than using build and run the binaries every time, you can use the go run make targets to run the binaries directly.

- Running the `manager` binary:
  ```sh
  make go.run.manager ENABLE_WEBHOOKS=false
  ```

- Running the `occ` CLI tool:
  ```sh
  make go.run.occ GO_RUN_ARGS="version"
  ```
  
### Testing

To run the tests, you can use the following command:

```sh
make test
```
This runs both the Go tests and the Python agent tests (`agents/*`). To run
them separately, use `make go.test` or `make python.test`. Running the Python
tests requires [uv](https://docs.astral.sh/uv/).

### Code Quality and Generation

Before submitting your changes, please ensure that your code is properly linted and any generated code is up-to-date.

#### Linting

Run the following command to check for linting issues:

```bash
make lint
```

To automatically fix common linting issues, use:

```bash
make lint-fix
```

#### Code Generation
After linting, verify that all generated code is up-to-date by running:

```bash
make code.gen-check
```

If there are discrepancies or missing generated files, fix them by running:

```bash
make code.gen
```

### Submitting Changes

Once all changes are made and tested, you can submit a pull request by following the [GitHub workflow](github_workflow.md).

## Additional Resources

- [Add New CRD Guide](adding-new-crd.md) - A guide to add new CRDs to the project.
- [Adding New MCP Tools](adding-new-mcp-tools.md) - A guide to add new tools to the OpenChoreo MCP server.
