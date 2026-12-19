# Getting Started Resources

Default resources for OpenRiti. Apply these after installing the control plane to set up a working environment with projects, environments, component types, build workflows, and resource types.

## Quick Start

Apply all resources with a single command:

```bash
kubectl apply -f https://raw.githubusercontent.com/openriti-platform/openriti/main/samples/getting-started/all.yaml
```

Or if you have cloned the repository:

```bash
kubectl apply -f samples/getting-started/all.yaml
```

## Verify Installation

```bash
kubectl get project,environment,deploymentpipeline,clustercomponenttype,clusterresourcetype,clusterworkflow,clustertrait
```

Expected output:

```
NAME                                   AGE
project.openriti.dev/default         10s

NAME                                       AGE
environment.openriti.dev/development     10s
environment.openriti.dev/production      10s
environment.openriti.dev/staging         10s

NAME                                           AGE
deploymentpipeline.openriti.dev/default      10s

NAME                                                    AGE
clustercomponenttype.openriti.dev/scheduled-task      10s
clustercomponenttype.openriti.dev/service             10s
clustercomponenttype.openriti.dev/web-application     10s
clustercomponenttype.openriti.dev/worker              10s

NAME                                          AGE
clusterresourcetype.openriti.dev/nats       10s
clusterresourcetype.openriti.dev/postgres   10s
clusterresourcetype.openriti.dev/valkey     10s

NAME                                                       AGE
clusterworkflow.openriti.dev/ballerina-buildpack          10s
clusterworkflow.openriti.dev/docker                       10s
clusterworkflow.openriti.dev/google-cloud-buildpacks      10s
clusterworkflow.openriti.dev/react                        10s

NAME                                                      AGE
clustertrait.openriti.dev/observability-alert-rule      10s
```

## What Gets Created

### Project and Pipeline

- **default** project with a deployment pipeline that promotes through development -> staging -> production

### Environments

| Name | DNS Prefix | Production |
|------|------------|------------|
| development | dev | No |
| staging | staging | No |
| production | prod | Yes |

### Component Types

| Name | Workload Type | Build Workflows | Validation |
|------|---------------|-----------------|------------|
| worker | Deployment | docker, google-cloud-buildpacks | No endpoints |
| service | Deployment | docker, google-cloud-buildpacks, ballerina-buildpack | At least 1 endpoint |
| web-application | Deployment | react, docker | HTTP endpoint required |
| scheduled-task | CronJob | docker, google-cloud-buildpacks | - |

### Cluster Resource Types

| Name | Description |
|------|-------------|
| postgres | PostgreSQL database backed by a StatefulSet |
| valkey | Redis-protocol-compatible cache backed by a StatefulSet |
| nats | NATS Core pub/sub server backed by a Deployment |

### Workflows

| Name | Description |
|------|-------------|
| docker | Build using Dockerfile |
| react | Build React web applications |
| ballerina-buildpack | Build Ballerina applications |
| google-cloud-buildpacks | Build using Google Cloud Buildpacks |

### Traits

| Name | Description |
|------|-------------|
| observability-alert-rule | Define alert rules for log and metric monitoring |

## Individual Files

For applying resources selectively:

```
getting-started/
├── all.yaml                    # Combined manifest
├── project.yaml                # Default project
├── environments.yaml           # Development, staging, production
├── deployment-pipeline.yaml    # Promotion pipeline
├── component-types/
│   ├── worker.yaml
│   ├── service.yaml
│   ├── webapp.yaml
│   └── scheduled-task.yaml
├── cluster-resource-types/
│   ├── postgres.yaml
│   ├── valkey.yaml
│   └── nats.yaml
├── ci-workflows/
│   ├── dockerfile-builder.yaml
│   ├── paketo-buildpacks-builder.yaml
│   ├── ballerina-buildpack-builder.yaml
│   └── gcp-buildpacks-builder.yaml
└── component-traits/
    └── alert-rule-trait.yaml
```

## Customization

These are default configurations. You can:

1. Modify the YAML files before applying
2. Apply individual files instead of `all.yaml`
3. Create your own resources using these as templates

See the [Platform Configuration](../platform-config/) samples for more customization examples.

### Workload publisher identity provider

Platform engineers configure `oauth-token-url` and `oauth-host-header` in each
build ClusterWorkflow's `spec.runTemplate.spec.arguments.parameters`. The four
sources are in `ci-workflows/`; regenerate `all.yaml` with `make samples-gen`
after editing them. Custom builders, including the linter sample, need the same
arguments and `generate-workload-cr` step handoff.

The workflow arguments are passed to the generate-workload template inputs and
then to the container's `OAUTH_URL` and `OAUTH_HOST` environment variables.
Keep these values out of the developer-facing `spec.parameters` schema and do
not reference developer parameters when setting them: redirecting this privileged
client's token request could disclose its client secret.

| Installation | Token URL | OAuth Host header |
| --- | --- | --- |
| Standard ThunderID | `https://thunder.<control-plane-base-domain>/oauth2/token` | `""` |
| Local k3d | `http://host.k3d.internal:8080/oauth2/token` | `thunder.openriti.localhost` |
| External IdP | Provider's HTTPS token endpoint | `""`, unless gateway routing needs an override |

The standard sample retains `https://host.k3d.internal:8080/oauth2/token` as its
placeholder; set the reachable HTTPS address for your installation. The k3d
installer sets the local values above. The manual k3d installation guides include
the equivalent configuration. An empty Host header sends no override, so curl
uses the token URL's host. Token requests verify TLS certificates.

For standard and k3d upgrades, pause all submission sources and drain all
nonterminal WorkflowRuns and Argo Workflows before changing these resources.
Keep submissions paused until live OAuth arguments, token endpoint reachability,
Host routing and TLS trust have been verified.

Apply updated ClusterWorkflows before updating the generate-workload template:
the token URL no longer has a template default. Existing custom workflows must
pass it explicitly. Preserve your platform settings when reapplying samples.
Endpoint configuration does not change client-secret handling; secret-store
integration is tracked separately in [#5782](https://github.com/openriti-platform/openriti/pull/5782).
The existing development secret is not a production credential. See
[Workload Publishing Credentials](https://openchoreo.dev/docs/platform-engineer-guide/workflows/workflow-workload-configuration/)
for client provisioning and authorization.
