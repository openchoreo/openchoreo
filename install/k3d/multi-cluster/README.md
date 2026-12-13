# Multi-Cluster Setup

Production-like setup with each OpenRiti plane running in its own k3d cluster.

> [!NOTE]
> This guide is for **contributors and developers** working from a local checkout.
> It uses local Helm charts (`install/helm/...`) and standalone setup scripts.
> If you just want to try OpenRiti, follow the [public getting-started guide](https://openriti.dev/docs/getting-started/try-it-out/on-your-environment/) instead.

Planes communicate via **cluster agents** over WebSocket. Data/Build/Observability
plane agents connect to the Control Plane's cluster-gateway. Secured with mTLS,
no need to expose Kubernetes APIs externally.

> [!IMPORTANT]
> Running all 4 clusters requires raising the inotify limit. Without this, k3s nodes
> fail with "too many open files" errors.
>
> ```bash
> # On Linux (persists until reboot)
> sudo sysctl -w fs.inotify.max_user_instances=1024
> sudo sysctl -w fs.inotify.max_user_watches=524288
>
> # On macOS with Colima/Docker Desktop, run inside the VM:
> docker run --rm --privileged alpine sysctl -w fs.inotify.max_user_instances=1024
> docker run --rm --privileged alpine sysctl -w fs.inotify.max_user_watches=524288
> ```

> [!IMPORTANT]
> If you're using Colima, set `K3D_FIX_DNS=0` when creating clusters.
> See [k3d-io/k3d#1449](https://github.com/k3d-io/k3d/issues/1449).

> [!TIP]
> For faster setup, consider using [Image Preloading](#image-preloading) after creating clusters.

## Versions

Export the versions used by the commands in this guide. Run this in every shell you use to follow the steps below.

```bash
export GATEWAY_API_VERSION=v1.5.1
export CERT_MANAGER_VERSION=v1.19.4
export ESO_VERSION=2.0.1
export KGATEWAY_VERSION=v2.3.11
export THUNDER_VERSION=1.0.1
export OPENSEARCH_OPERATOR_VERSION=2.8.0

# Observability community modules: 0.0.0-latest-dev (the latest build of
# community-modules main) on main, pinned to released versions on release branches.
export LOGS_OPENSEARCH_VERSION=0.0.0-latest-dev
export TRACES_OPENSEARCH_VERSION=0.0.0-latest-dev
export METRICS_PROMETHEUS_VERSION=0.0.0-latest-dev
export EVENTS_OTEL_COLLECTOR_VERSION=0.0.0-latest-dev
export FINOPS_OPENCOST_VERSION=0.0.0-latest-dev
```

## 1. Control Plane

```bash
k3d cluster create --config install/k3d/multi-cluster/config-cp.yaml
```

### Prerequisites

```bash
# Gateway API CRDs
kubectl apply --context k3d-openriti-cp --server-side \
  -f https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml

# cert-manager
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --kube-context k3d-openriti-cp \
  --namespace cert-manager \
  --create-namespace \
  --version "$CERT_MANAGER_VERSION" \
  --set crds.enabled=true

kubectl --context k3d-openriti-cp wait --for=condition=Available deployment/cert-manager \
  -n cert-manager --timeout=180s

# kgateway
helm upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
  --create-namespace --namespace openriti-control-plane --kube-context k3d-openriti-cp \
  --version "$KGATEWAY_VERSION"

helm upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
  --namespace openriti-control-plane --create-namespace --kube-context k3d-openriti-cp \
  --version "$KGATEWAY_VERSION"
```

### ThunderID (Identity Provider)

```bash
helm upgrade --install thunder oci://ghcr.io/thunder-id/helm-charts/thunderid \
  --kube-context k3d-openriti-cp \
  --namespace thunder \
  --create-namespace \
  --version "$THUNDER_VERSION" \
  --values install/k3d/common/values-thunder.yaml \
  --values install/k3d/common/values-thunder-portal.yaml
```

The second values file registers the bundled portal's OAuth application; drop it, and
the Backstage secret below, to install without the portal.

### CoreDNS Rewrite

```bash
kubectl apply --context k3d-openriti-cp -f install/k3d/common/coredns-custom.yaml
```

### Backstage Secrets

```bash
kubectl --context k3d-openriti-cp create namespace openriti-control-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-cp apply -f -

kubectl --context k3d-openriti-cp create secret generic backstage-secrets \
  -n openriti-control-plane \
  --from-literal=backend-secret="$(head -c 32 /dev/urandom | base64)" \
  --from-literal=client-secret="backstage-portal-secret" \
  --from-literal=jenkins-api-key="placeholder-not-in-use" \
  --from-literal=github-actions-token="placeholder-not-in-use" \
  --from-literal=github-oauth-client-secret="placeholder-not-in-use"
```

### Install Control Plane

```bash
helm upgrade --install openriti-control-plane install/helm/openriti-control-plane \
  --kube-context k3d-openriti-cp \
  --namespace openriti-control-plane \
  --create-namespace \
  --values install/k3d/multi-cluster/values-cp.yaml
```

Installing without the portal? `values-cp.yaml` enables it, so add
`--set backstage.enabled=false --set eventForwarder.enabled=false` to the command above.
Without them you get a Backstage deployment that waits forever for the secret the earlier
step told you to skip, and an event forwarder whose only default subscriber is gone.

```bash
kubectl --context k3d-openriti-cp wait -n openriti-control-plane \
  --for=condition=available --timeout=300s deployment --all
```

## 2. Install Default Resources

```bash
# Stop this configuration block on failure without exiting the interactive shell.
(
kubectl --context k3d-openriti-cp apply -f samples/getting-started/all.yaml || { echo "ERROR: Failed to install default resources" >&2; exit 1; }
# Requires jq. Patch only the platform-owned OAuth arguments for local k3d.
for builder in dockerfile-builder ballerina-buildpack-builder gcp-buildpacks-builder paketo-buildpacks-builder; do
  wf_json=$(kubectl --context k3d-openriti-cp get clusterworkflow "$builder" -o json) || { echo "ERROR: Failed to get ClusterWorkflow $builder" >&2; exit 1; }
  patch=$(printf '%s' "$wf_json" | jq -ces \
    --arg url "http://host.k3d.internal:8080/oauth2/token" \
    --arg host "thunder.openriti.localhost" '
    if length != 1 or (.[0] | type) != "object" then
      error("expected a single ClusterWorkflow JSON object")
    else
      .[0].spec.runTemplate.spec.arguments.parameters as $args |
      if ($args | type) != "array" or any($args[]; type != "object") then
        error("expected spec.runTemplate.spec.arguments.parameters to be an array of objects")
      else
        [range($args | length) | select($args[.].name == "oauth-token-url")] as $u |
        [range($args | length) | select($args[.].name == "oauth-host-header")] as $h |
        if ($u | length) != 1 or ($h | length) != 1 then
          error("expected exactly one oauth-token-url and oauth-host-header parameter")
        else
          [
            {"op":"test","path":"/spec/runTemplate/spec/arguments/parameters/\($u[0])/name","value":"oauth-token-url"},
            {"op":(if ($args[$u[0]] | has("value")) then "replace" else "add" end),"path":"/spec/runTemplate/spec/arguments/parameters/\($u[0])/value","value":$url},
            {"op":"test","path":"/spec/runTemplate/spec/arguments/parameters/\($h[0])/name","value":"oauth-host-header"},
            {"op":(if ($args[$h[0]] | has("value")) then "replace" else "add" end),"path":"/spec/runTemplate/spec/arguments/parameters/\($h[0])/value","value":$host}
          ]
        end
      end
    end
  ') || { echo "ERROR: Failed to construct OAuth patch for $builder" >&2; exit 1; }
  kubectl --context k3d-openriti-cp patch clusterworkflow "$builder" --type=json -p "$patch" || { echo "ERROR: Failed to patch ClusterWorkflow $builder" >&2; exit 1; }
done
kubectl --context k3d-openriti-cp label namespace default openriti.dev/control-plane=true
)
```

## 3. Data Plane

```bash
k3d cluster create --config install/k3d/multi-cluster/config-dp.yaml

docker exec k3d-openriti-dp-server-0 sh -c \
  "cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
```

### Prerequisites

```bash
# Gateway API CRDs
kubectl apply --context k3d-openriti-dp --server-side \
  -f https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml

# cert-manager
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --kube-context k3d-openriti-dp \
  --namespace cert-manager \
  --create-namespace \
  --version "$CERT_MANAGER_VERSION" \
  --set crds.enabled=true

kubectl --context k3d-openriti-dp wait --for=condition=Available deployment/cert-manager \
  -n cert-manager --timeout=180s

# External Secrets Operator
helm upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
  --kube-context k3d-openriti-dp \
  --namespace external-secrets \
  --create-namespace \
  --version "$ESO_VERSION" \
  --set installCRDs=true

kubectl --context k3d-openriti-dp wait --for=condition=Available deployment/external-secrets \
  -n external-secrets --timeout=180s

# kgateway
helm upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
  --create-namespace --namespace openriti-data-plane --kube-context k3d-openriti-dp \
  --version "$KGATEWAY_VERSION"

helm upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
  --namespace openriti-data-plane --create-namespace --kube-context k3d-openriti-dp \
  --version "$KGATEWAY_VERSION"
```

### CoreDNS Rewrite and Certificates

```bash
kubectl apply --context k3d-openriti-dp -f install/k3d/common/coredns-custom.yaml

kubectl --context k3d-openriti-dp create namespace openriti-data-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-dp apply -f -

# Copy cluster-gateway CA from control plane
kubectl --context k3d-openriti-cp get secret cluster-gateway-ca \
  -n openriti-control-plane \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/server-ca.crt

kubectl --context k3d-openriti-dp create configmap cluster-gateway-ca \
  --from-file=ca.crt=/tmp/server-ca.crt \
  -n openriti-data-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-dp apply -f -
```

### OpenBao (Secret Store)

Install [OpenBao](https://openbao.org/) as the secret backend on the data plane cluster:

```bash
install/prerequisites/openbao/setup.sh --dev --seed-dev-secrets --kube-context k3d-openriti-dp
```

This installs OpenBao in dev mode into the `openbao` namespace, configures Kubernetes auth, seeds placeholder development secrets, and creates a `ClusterSecretStore` named `default`.

To use a different secret backend, skip this and create your own `ClusterSecretStore` named `default` following the [ESO provider docs](https://external-secrets.io/latest/api/clustersecretstore/).

### Install Data Plane

```bash
helm upgrade --install openriti-data-plane install/helm/openriti-data-plane \
  --dependency-update \
  --kube-context k3d-openriti-dp \
  --namespace openriti-data-plane \
  --create-namespace \
  --values install/k3d/multi-cluster/values-dp.yaml
```

```bash
kubectl --context k3d-openriti-dp wait -n openriti-data-plane \
  --for=condition=available --timeout=300s deployment --all
```

Local development tunnels (`occ remote`) need no extra steps — the k3d values files already enable the remote-connect SNI router on NodePort 30443 (`values-dp.yaml`, mapped to the host in `config-dp.yaml`) and `remoteConnect` on the control plane (`values-cp.yaml`, with `authorizeUrl` pointed at `api.openriti.localhost` so the remote-agent can reach the control plane from this cluster). See [samples/local-development](../../../samples/local-development/README.md).

### Register Data Plane

```bash
AGENT_CA=$(kubectl --context k3d-openriti-dp get secret cluster-agent-tls \
  -n openriti-data-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl --context k3d-openriti-cp apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterDataPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$AGENT_CA" | sed 's/^/        /')
  secretStoreRef:
    name: default
  gateway:
    ingress:
      external:
        http:
          host: openritiapis.localhost
          listenerName: http
          port: 19080
        name: gateway-default
        namespace: openriti-data-plane
EOF
```

## 4. Workflow Plane (Optional)

```bash
k3d cluster create --config install/k3d/multi-cluster/config-wp.yaml

docker exec k3d-openriti-wp-server-0 sh -c \
  "cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
```

### Prerequisites

```bash
# cert-manager
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --kube-context k3d-openriti-wp \
  --namespace cert-manager \
  --create-namespace \
  --version "$CERT_MANAGER_VERSION" \
  --set crds.enabled=true

kubectl --context k3d-openriti-wp wait --for=condition=Available deployment/cert-manager \
  -n cert-manager --timeout=180s

# External Secrets Operator
helm upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
  --kube-context k3d-openriti-wp \
  --namespace external-secrets \
  --create-namespace \
  --version "$ESO_VERSION" \
  --set installCRDs=true

kubectl --context k3d-openriti-wp wait --for=condition=Available deployment/external-secrets \
  -n external-secrets --timeout=180s
```

### CoreDNS Rewrite and Certificates

```bash
kubectl apply --context k3d-openriti-wp -f install/k3d/common/coredns-custom.yaml

kubectl --context k3d-openriti-wp create namespace openriti-workflow-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-wp apply -f -

# Copy cluster-gateway CA from control plane
kubectl --context k3d-openriti-cp get secret cluster-gateway-ca \
  -n openriti-control-plane \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/server-ca.crt

kubectl --context k3d-openriti-wp create configmap cluster-gateway-ca \
  --from-file=ca.crt=/tmp/server-ca.crt \
  -n openriti-workflow-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-wp apply -f -
```

### Container Registry

```bash
helm repo add twuni https://twuni.github.io/docker-registry.helm
helm repo update

helm install registry twuni/docker-registry \
  --kube-context k3d-openriti-wp \
  --namespace openriti-workflow-plane \
  --create-namespace \
  --values install/k3d/multi-cluster/values-registry.yaml
```

### Install Workflow Plane

```bash
helm upgrade --install openriti-workflow-plane install/helm/openriti-workflow-plane \
  --dependency-update \
  --kube-context k3d-openriti-wp \
  --namespace openriti-workflow-plane \
  --values install/k3d/multi-cluster/values-wp.yaml
```

### Workflow Templates

The build pipeline is composed of shared ClusterWorkflowTemplates that each handle one step (checkout, build, publish, generate workload). The checkout and publish templates are applied separately so you can replace them to use your own git auth or container registry.

```bash
kubectl --context k3d-openriti-wp apply -f samples/getting-started/workflow-templates/checkout-source.yaml
kubectl --context k3d-openriti-wp apply -f samples/getting-started/workflow-templates.yaml
kubectl --context k3d-openriti-wp apply -f samples/getting-started/workflow-templates/publish-image-k3d.yaml
kubectl --context k3d-openriti-wp apply -f samples/getting-started/workflow-templates/generate-workload-k3d.yaml
```

`publish-image-k3d.yaml` pushes images to the local k3d registry at `host.k3d.internal:10082`. To use a different registry, replace this with your own `publish-image` ClusterWorkflowTemplate.

### Buildpack Cache (Optional)

Pre-populates the local registry with buildpack images so Ballerina and Google Cloud Buildpacks workflows don't pull from remote registries on every build. Skip this if you only use Docker or React builds.

```bash
kubectl --context k3d-openriti-wp apply -f install/k3d/common/push-buildpack-cache-images.yaml
```

### Register Workflow Plane

```bash
AGENT_CA=$(kubectl --context k3d-openriti-wp get secret cluster-agent-tls \
  -n openriti-workflow-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl --context k3d-openriti-cp apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterWorkflowPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$AGENT_CA" | sed 's/^/        /')
  secretStoreRef:
    name: default
EOF
```

### Route Build Pulls Through Registry Cache (Optional)

Speed up build-time image pulls (buildpacks, base images, tools) by routing them through a
local registry cache. Start the cache, then patch the build pipeline:

```bash
# Start the registry cache (if not already running)
docker compose -f install/k3d/registry-cache/compose.yaml up -d

# Patch ClusterWorkflows on the control plane cluster
install/k3d/registry-cache/patch-build-workflows.sh --context k3d-openriti-cp

# Patch ClusterWorkflowTemplates on the workflow plane cluster
install/k3d/registry-cache/patch-build-templates.sh --context k3d-openriti-wp
```

Optionally, warm the cache by pre-pulling common build images:

```bash
kubectl --context k3d-openriti-wp apply -f install/k3d/registry-cache/preload-build-images.yaml
```

See [registry-cache/README.md](../registry-cache/README.md) for details and how to revert.

## 5. Observability Plane (Optional)

```bash
k3d cluster create --config install/k3d/multi-cluster/config-op.yaml

docker exec k3d-openriti-op-server-0 sh -c \
  "cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
```

### Prerequisites

```bash
# Gateway API CRDs
kubectl apply --context k3d-openriti-op --server-side \
  -f https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml

# kgateway
helm upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
  --create-namespace --namespace openriti-observability-plane --kube-context k3d-openriti-op \
  --version "$KGATEWAY_VERSION"

helm upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
  --namespace openriti-observability-plane --create-namespace --kube-context k3d-openriti-op \
  --version "$KGATEWAY_VERSION"

# cert-manager
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --kube-context k3d-openriti-op \
  --namespace cert-manager \
  --create-namespace \
  --version "$CERT_MANAGER_VERSION" \
  --set crds.enabled=true

kubectl --context k3d-openriti-op wait --for=condition=Available deployment/cert-manager \
  -n cert-manager --timeout=180s

# External Secrets Operator
helm upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
  --kube-context k3d-openriti-op \
  --namespace external-secrets \
  --create-namespace \
  --version "$ESO_VERSION" \
  --set installCRDs=true

kubectl --context k3d-openriti-op wait --for=condition=Available deployment/external-secrets \
  -n external-secrets --timeout=180s

```

### CoreDNS Rewrite and Certificates

```bash
kubectl apply --context k3d-openriti-op -f install/k3d/common/coredns-custom.yaml

kubectl --context k3d-openriti-op create namespace openriti-observability-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-op apply -f -

# Copy cluster-gateway CA from control plane
kubectl --context k3d-openriti-cp get secret cluster-gateway-ca \
  -n openriti-control-plane \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/server-ca.crt

kubectl --context k3d-openriti-op create configmap cluster-gateway-ca \
  --from-file=ca.crt=/tmp/server-ca.crt \
  -n openriti-observability-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-op apply -f -
```

### OpenBao (Secret Store)

Install [OpenBao](https://openbao.org/) as the secret backend on the observability plane cluster:

```bash
install/prerequisites/openbao/setup.sh --dev --seed-dev-secrets --kube-context k3d-openriti-op
```

This installs OpenBao in dev mode into the `openbao` namespace, configures Kubernetes auth, seeds placeholder development secrets, and creates a `ClusterSecretStore` named `default`.

To use a different secret backend, skip this and create your own `ClusterSecretStore` named `default` following the [ESO provider docs](https://external-secrets.io/latest/api/clustersecretstore/).

### Observability Plane Secrets

```bash
kubectl --context k3d-openriti-op apply -f - <<EOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: observer-secret
  namespace: openriti-observability-plane
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: observer-secret
  data:
  - secretKey: UID_RESOLVER_OAUTH_CLIENT_SECRET
    remoteRef:
      key: observer-oauth-client-secret
      property: value
EOF

kubectl --context k3d-openriti-op wait -n openriti-observability-plane \
  --for=condition=Ready externalsecret/observer-secret --timeout=60s
```

### Install Observability Plane

```bash
helm upgrade --install openriti-observability-plane install/helm/openriti-observability-plane \
  --dependency-update \
  --kube-context k3d-openriti-op \
  --namespace openriti-observability-plane \
  --create-namespace \
  --values install/k3d/multi-cluster/values-op.yaml
```

```bash
kubectl --context k3d-openriti-op wait -n openriti-observability-plane \
  --for=condition=available --timeout=600s deployment --all
```

#### Install Observability Modules

Install the logs, metrics, and tracing community modules. The steps below use OpenSearch for logs/tracing and Prometheus for metrics. To use alternative modules visit https://openriti.dev/ecosystem/.

##### Pre-requisites

Create the `opensearch-admin-credentials` secret needed by the logs and tracing modules, and the
`opensearch-traces-users` secret with the read-only user that raw trace queries run as:

```bash
kubectl --context k3d-openriti-op apply -f - <<EOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-admin-credentials
  namespace: openriti-observability-plane
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: opensearch-admin-credentials
  data:
  - secretKey: username
    remoteRef:
      key: opensearch-username
      property: value
  - secretKey: password
    remoteRef:
      key: opensearch-password
      property: value
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-traces-users
  namespace: openriti-observability-plane
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: opensearch-traces-users
  data:
  - secretKey: rawQueryUsername
    remoteRef:
      key: opensearch-raw-query-username
      property: value
  - secretKey: rawQueryPassword
    remoteRef:
      key: opensearch-raw-query-password
      property: value
EOF
```

Create the `openriti-observability-plane` namespace and `opensearch-admin-credentials` secret in the data plane cluster:

```bash
kubectl --context k3d-openriti-dp create namespace openriti-observability-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-dp apply -f -

kubectl --context k3d-openriti-dp apply -f - <<EOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-admin-credentials
  namespace: openriti-observability-plane
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: opensearch-admin-credentials
  data:
  - secretKey: username
    remoteRef:
      key: opensearch-username
      property: value
  - secretKey: password
    remoteRef:
      key: opensearch-password
      property: value
EOF
```

If the workflow plane is installed, create the namespace and secret there too:

> **Note:** The workflow plane does not have a `ClusterSecretStore`, so the secret is created directly.

```bash
kubectl --context k3d-openriti-wp create namespace openriti-observability-plane \
  --dry-run=client -o yaml | kubectl --context k3d-openriti-wp apply -f -

kubectl --context k3d-openriti-wp create secret generic opensearch-admin-credentials \
  -n openriti-observability-plane \
  --from-literal=username=admin \
  --from-literal=password=ThisIsTheOpenSearchPassword1
```

##### Logs (observability-logs-opensearch)

Install the OpenSearch operator:

```bash
helm repo add opensearch-operator https://opensearch-project.github.io/opensearch-k8s-operator/
helm repo update
helm upgrade --install opensearch-operator opensearch-operator/opensearch-operator \
  --kube-context k3d-openriti-op \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$OPENSEARCH_OPERATOR_VERSION" \
  --set kubeRbacProxy.image.repository=quay.io/brancz/kube-rbac-proxy \
  --set kubeRbacProxy.image.tag=v0.15.0
```

Install the OpenSearch logs module

```bash
helm upgrade --install observability-logs-opensearch \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-logs-opensearch \
  --kube-context k3d-openriti-op \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$LOGS_OPENSEARCH_VERSION" \
  --set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
  --set openSearchCluster.credentialsSecretName="opensearch-admin-credentials" \
  --set adapter.openSearchSecretName="opensearch-admin-credentials" \
  --set openSearch.enabled=false \
  --set openSearchCluster.enabled=true
```

Enable Fluent Bit in the data plane cluster:

```bash
helm upgrade --install observability-logs-opensearch \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-logs-opensearch \
  --kube-context k3d-openriti-dp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$LOGS_OPENSEARCH_VERSION" \
  --set openSearch.enabled=false \
  --set openSearchCluster.enabled=false \
  --set openSearchSetup.enabled=false \
  --set adapter.enabled=false \
  --set fluent-bit.enabled=true \
  --set fluentBitCustomizations.clusterInstance=openriti-dp \
  --set fluent-bit.openSearchHost=host.k3d.internal \
  --set fluent-bit.openSearchPort=11085 \
  --set fluent-bit.openSearchVHost=opensearch.observability.openriti.localhost
```

If the workflow plane is installed, enable Fluent Bit there too:

```bash
helm upgrade --install observability-logs-opensearch \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-logs-opensearch \
  --kube-context k3d-openriti-wp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$LOGS_OPENSEARCH_VERSION" \
  --set openSearch.enabled=false \
  --set openSearchCluster.enabled=false \
  --set openSearchSetup.enabled=false \
  --set adapter.enabled=false \
  --set fluent-bit.enabled=true \
  --set fluentBitCustomizations.clusterInstance=openriti-wp \
  --set fluent-bit.openSearchHost=host.k3d.internal \
  --set fluent-bit.openSearchPort=11085 \
  --set fluent-bit.openSearchVHost=opensearch.observability.openriti.localhost
```

Enable Kubernetes events collector in the data plane cluster:

```bash
helm upgrade --install observability-events-otel-collector \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-events-otel-collector \
  --kube-context k3d-openriti-dp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$EVENTS_OTEL_COLLECTOR_VERSION" \
  -f - <<'EOF'
collector:
  extraEnv:
    - name: OPENSEARCH_USERNAME
      valueFrom:
        secretKeyRef:
          name: opensearch-admin-credentials
          key: username
    - name: OPENSEARCH_PASSWORD
      valueFrom:
        secretKeyRef:
          name: opensearch-admin-credentials
          key: password
extraExtensions:
  basicauth/opensearch:
    client_auth:
      username: ${env:OPENSEARCH_USERNAME}
      password: ${env:OPENSEARCH_PASSWORD}
exporters:
  opensearch:
    logs_index: "k8s-events"
    logs_index_time_format: "yyyy-MM-dd"
    http:
      endpoint: "https://host.k3d.internal:11085"
      tls:
        insecure_skip_verify: true
        server_name_override: "opensearch.observability.openriti.localhost"
      headers:
        Host: "opensearch.observability.openriti.localhost"
      auth:
        authenticator: basicauth/opensearch
pipelineExporters:
  - opensearch
EOF
```

If the workflow plane is installed, enable events collector there too:

```bash
helm upgrade --install observability-events-otel-collector \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-events-otel-collector \
  --kube-context k3d-openriti-wp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$EVENTS_OTEL_COLLECTOR_VERSION" \
  -f - <<'EOF'
collector:
  extraEnv:
    - name: OPENSEARCH_USERNAME
      valueFrom:
        secretKeyRef:
          name: opensearch-admin-credentials
          key: username
    - name: OPENSEARCH_PASSWORD
      valueFrom:
        secretKeyRef:
          name: opensearch-admin-credentials
          key: password
extraExtensions:
  basicauth/opensearch:
    client_auth:
      username: ${env:OPENSEARCH_USERNAME}
      password: ${env:OPENSEARCH_PASSWORD}
exporters:
  opensearch:
    logs_index: "k8s-events"
    logs_index_time_format: "yyyy-MM-dd"
    http:
      endpoint: "https://host.k3d.internal:11085"
      tls:
        insecure_skip_verify: true
        server_name_override: "opensearch.observability.openriti.localhost"
      headers:
        Host: "opensearch.observability.openriti.localhost"
      auth:
        authenticator: basicauth/opensearch
pipelineExporters:
  - opensearch
EOF
```

##### Tracing (observability-tracing-opensearch)

Install the tracing receiver in the observability plane cluster. Since the logs module already installed OpenSearch, disable it here:

```bash
helm upgrade --install observability-traces-opensearch \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-tracing-opensearch \
  --kube-context k3d-openriti-op \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$TRACES_OPENSEARCH_VERSION" \
  --set global.installationMode="multiClusterReceiver" \
  --set openSearch.enabled=false \
  --set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
  --set-json opentelemetryCollectorCustomizations.http.hostnames='["opentelemetry.observability.openriti.localhost", "host.k3d.internal"]'
```

Install the tracing exporter in the data plane cluster:

```bash
helm upgrade --install observability-tracing-opensearch \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-tracing-opensearch \
  --kube-context k3d-openriti-dp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$TRACES_OPENSEARCH_VERSION" \
  --set global.installationMode="multiClusterExporter" \
  --set openSearch.enabled=false \
  --set openSearchCluster.enabled=false \
  --set openSearchSetup.enabled=false \
  --set adapter.enabled=false \
  --set-json opentelemetry-collector.extraEnvs='[]' \
  --set opentelemetryCollectorCustomizations.http.observabilityPlaneUrl="http://host.k3d.internal:11080" \
  --set opentelemetryCollectorCustomizations.http.observabilityPlaneVirtualHost="opentelemetry.observability.openriti.localhost"
```

##### Metrics (observability-metrics-prometheus)

Install the metrics receiver in the observability plane cluster:

```bash
helm upgrade --install observability-metrics-prometheus \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-metrics-prometheus \
  --kube-context k3d-openriti-op \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$METRICS_PROMETHEUS_VERSION" \
  --set global.installationMode="multiClusterReceiver" \
  --set-json 'prometheusCustomizations.http.hostnames=["prometheus.observability.openriti.localhost", "host.k3d.internal"]'
```

Install the metrics exporter in the data plane cluster:

```bash
helm upgrade --install observability-metrics-prometheus \
  oci://cr.openriti.dev/openriti-platform/helm-charts/observability-metrics-prometheus \
  --kube-context k3d-openriti-dp \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$METRICS_PROMETHEUS_VERSION" \
  --set global.installationMode="multiClusterExporter" \
  --set prometheusCustomizations.http.observabilityPlaneUrl=http://host.k3d.internal:11080/api/v1/write \
  --set kube-prometheus-stack.prometheus.enabled=false \
  --set kube-prometheus-stack.alertmanager.enabled=false \
  --set-json 'kube-prometheus-stack.kubelet.serviceMonitor.authorization=null'
```

##### Cost (finops-opencost)

Run the following command to install OpenCost and its adapter in the observability plane cluster 

```bash
helm upgrade --install finops-opencost \
  oci://ghcr.io/openriti-platform/helm-charts/finops-opencost \
  --kube-context k3d-openriti-op \
  --create-namespace \
  --namespace openriti-observability-plane \
  --version "$FINOPS_OPENCOST_VERSION"
```

### Register Observability Plane

```bash
AGENT_CA=$(kubectl --context k3d-openriti-op get secret cluster-agent-tls \
  -n openriti-observability-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl --context k3d-openriti-cp apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterObservabilityPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$AGENT_CA" | sed 's/^/        /')
  observerURL: http://observer.openriti.localhost:11080
  secretStoreRef:
    name: default
EOF
```

### Link Other Planes

```bash
kubectl --context k3d-openriti-cp patch clusterdataplane default --type merge \
  -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'

# If cluster workflow plane is installed:
kubectl --context k3d-openriti-cp patch clusterworkflowplane default -n default --type merge \
  -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
```

## Port Mappings

| Plane               | Cluster           | Kube API | Port Range |
| ------------------- | ----------------- | -------- | ---------- |
| Control Plane       | k3d-openriti-cp | 6550     | 8xxx       |
| Data Plane          | k3d-openriti-dp | 6551     | 19xxx      |
| Workflow Plane      | k3d-openriti-wp | 6552     | 10xxx      |
| Observability Plane | k3d-openriti-op | 6553     | 11xxx      |

All ports are mapped 1:1 (host:container) unless noted.

| Port  | Plane         | Service                   |
| ----- | ------------- | ------------------------- |
| 8080  | Control       | Gateway HTTP              |
| 8443  | Control       | Gateway HTTPS             |
| 19080 | Data          | Gateway HTTP              |
| 19443 | Data          | Gateway HTTPS             |
| 30443 | Data          | remote-connect SNI router |
| 10081 | Build         | Argo Workflows UI         |
| 10082 | Build         | Container Registry        |
| 11080 | Observability | Observer API (HTTP)       |
| 11081 | Observability | OpenSearch Dashboards\*   |
| 11082 | Observability | OpenSearch API\*          |
| 11084 | Observability | Prometheus\*              |
| 11086 | Observability | OpenTelemetry\*           |

\*Not 1:1 mappings (11081:5601, 11082:9200, 11084:9091, 11086:4317).

## Access Services

| Service            | URL                                        |
| ------------------ | ------------------------------------------ |
| OpenRiti Console | http://openriti.localhost:8080           |
| OpenRiti API     | http://api.openriti.localhost:8080       |
| Thunder Admin      | http://thunder.openriti.localhost:8080   |
| Argo Workflows UI  | http://localhost:10081                     |
| Observer API       | http://observer.openriti.localhost:11080 |

## Verification

```bash
# All pods
kubectl --context k3d-openriti-cp get pods -n openriti-control-plane
kubectl --context k3d-openriti-dp get pods -n openriti-data-plane
kubectl --context k3d-openriti-wp get pods -n openriti-workflow-plane
kubectl --context k3d-openriti-op get pods -n openriti-observability-plane

# Plane resources
kubectl --context k3d-openriti-cp get clusterdataplane,clusterworkflowplane,clusterobservabilityplane

# Agent connections
kubectl --context k3d-openriti-dp logs -n openriti-data-plane -l app.kubernetes.io/component=cluster-agent --tail=5
kubectl --context k3d-openriti-wp logs -n openriti-workflow-plane -l app.kubernetes.io/component=cluster-agent --tail=5
kubectl --context k3d-openriti-op logs -n openriti-observability-plane -l app.kubernetes.io/component=cluster-agent --tail=5
```

## Troubleshooting

### Observer returns no logs

If Fluent Bit is shipping and `container-logs-*` is filling but Observer returns empty results, the index was likely created before `openSearchSetup` applied its template — so it has dynamic mappings that don't match what the adapter queries. Delete the index and let Fluent Bit recreate it:

```bash
kubectl --context k3d-openriti-op exec -n openriti-observability-plane opensearch-master-0 \
  -- curl -ksu admin:ThisIsTheOpenSearchPassword1 \
  -X DELETE 'https://localhost:9200/container-logs-*'
```

Only logs written after the deletion will appear (Fluent Bit's tail cursor persists at `/var/lib/fluent-bit/db/tail-container-logs.db`). Generate fresh traffic, or remove that DB and restart the DaemonSet to backfill.

## Image Preloading

Pull images to your host first, then import into each cluster.

```bash
# Control Plane
install/k3d/preload-images.sh \
  --cluster openriti-cp \
  --local-charts \
  --control-plane --cp-values install/k3d/multi-cluster/values-cp.yaml \
  --parallel 4

# Data Plane
install/k3d/preload-images.sh \
  --cluster openriti-dp \
  --local-charts \
  --data-plane --dp-values install/k3d/multi-cluster/values-dp.yaml \
  --parallel 4

# Workflow Plane
install/k3d/preload-images.sh \
  --cluster openriti-wp \
  --local-charts \
  --workflow-plane --wp-values install/k3d/multi-cluster/values-wp.yaml \
  --parallel 4

# Observability Plane
install/k3d/preload-images.sh \
  --cluster openriti-op \
  --local-charts \
  --observability-plane --op-values install/k3d/multi-cluster/values-op.yaml \
  --logs-opensearch-version "$LOGS_OPENSEARCH_VERSION" \
  --traces-opensearch-version "$TRACES_OPENSEARCH_VERSION" \
  --metrics-prometheus-version "$METRICS_PROMETHEUS_VERSION" \
  --events-otel-version "$EVENTS_OTEL_COLLECTOR_VERSION" \
  --finops-opencost-version "$FINOPS_OPENCOST_VERSION" \
  --parallel 4
```

Run after creating clusters but before installing anything.

## Cleanup

```bash
k3d cluster delete openriti-cp openriti-dp openriti-wp openriti-op
```
