# Single-Cluster Setup

All-in-one OpenRiti setup with all planes running in a single k3d cluster.

> [!NOTE]
> This guide is for **contributors and developers** working from a local checkout.
> It uses local Helm charts (`install/helm/...`) and standalone setup scripts.
> If you just want to try OpenRiti, follow the [public getting-started guide](https://openriti.dev/docs/getting-started/try-it-out/on-k3d-locally/) instead, which uses published OCI chart releases.

> [!IMPORTANT]
> If you're using Colima, set `K3D_FIX_DNS=0` when creating clusters.
> See [k3d-io/k3d#1449](https://github.com/k3d-io/k3d/issues/1449).

## 1. Create Cluster

```bash
k3d cluster create --config install/k3d/single-cluster/config.yaml

docker exec k3d-openriti-server-0 sh -c \
  "cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
```

> [!TIP]
> For faster setup, consider using [Image Preloading](#image-preloading) after creating the cluster.

## 2. Install Prerequisites

### Gateway API CRDs

```bash
kubectl apply --server-side \
  -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.5.1/standard-install.yaml
```

### cert-manager

```bash
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --namespace cert-manager \
  --create-namespace \
  --version v1.19.4 \
  --set crds.enabled=true
```

```bash
kubectl wait --for=condition=Available deployment/cert-manager \
  -n cert-manager --timeout=180s
```

### External Secrets Operator

```bash
helm upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
  --namespace external-secrets \
  --create-namespace \
  --version 2.0.1 \
  --set installCRDs=true
```

```bash
kubectl wait --for=condition=Available deployment/external-secrets \
  -n external-secrets --timeout=180s
```

### kgateway

Single install, watches Gateway resources across all namespaces.

```bash
helm upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
  --create-namespace --namespace openriti-control-plane \
  --version v2.3.11

helm upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
  --namespace openriti-control-plane --create-namespace \
  --version v2.3.11
```

## 3. Setup Control Plane

### ThunderID (Identity Provider)

Bootstrap resources auto-configure the users, groups, and OAuth apps on first install.

```bash
helm upgrade --install thunder oci://ghcr.io/thunder-id/helm-charts/thunderid \
  --namespace thunder \
  --create-namespace \
  --version 1.0.1 \
  --values install/k3d/common/values-thunder.yaml \
  --values install/k3d/common/values-thunder-portal.yaml
```

The second values file registers the bundled portal's OAuth application. Drop it to
install without the portal — the base file still seeds the users, groups and the
CLI/MCP clients. To add the portal later, see
[Adding the portal later](https://openriti.dev/docs/platform-engineer-guide/backstage-configuration/#adding-the-portal-later).

### CoreDNS Rewrite

```bash
kubectl apply -f install/k3d/common/coredns-custom.yaml
```

### Backstage Secrets

Skip this section if you are installing without the portal.

```bash
kubectl create namespace openriti-control-plane --dry-run=client -o yaml | kubectl apply -f -

kubectl create secret generic backstage-secrets \
  -n openriti-control-plane \
  --from-literal=backend-secret="$(head -c 32 /dev/urandom | base64)" \
  --from-literal=client-secret="backstage-portal-secret" \
  --from-literal=jenkins-api-key="placeholder-not-in-use" \
  --from-literal=github-actions-token="placeholder-not-in-use" \
  --from-literal=github-oauth-client-secret="placeholder-not-in-use"
```

To use the GitHub Actions integration, seed the real values instead of the placeholders
(a GitHub PAT for backend ingestion, and/or the OAuth App client secret for the Actions
card). For an OpenBao-backed install, seed them into the key vault and let the
ExternalSecret sync them:

```bash
kubectl exec -n openbao openbao-0 -- sh -c '
  export BAO_ADDR=http://127.0.0.1:8200 BAO_TOKEN=root
  bao kv put secret/backstage-github-actions-token value="<your-github-pat>"
  bao kv put secret/backstage-github-oauth-client-secret value="<your-oauth-client-secret>"
'
```

### Install Control Plane

```bash
helm upgrade --install openriti-control-plane install/helm/openriti-control-plane \
  --namespace openriti-control-plane \
  --create-namespace \
  --values install/k3d/single-cluster/values-cp.yaml
```

Installing without the portal? `values-cp.yaml` enables it, so add the overrides below —
otherwise you get a Backstage deployment that waits forever for the secret the earlier
step told you to skip. The event forwarder goes too: its only default subscriber is the
portal.

```bash
helm upgrade --install openriti-control-plane install/helm/openriti-control-plane \
  --namespace openriti-control-plane \
  --create-namespace \
  --values install/k3d/single-cluster/values-cp.yaml \
  --set backstage.enabled=false \
  --set eventForwarder.enabled=false
```

```bash
kubectl wait -n openriti-control-plane \
  --for=condition=available --timeout=300s deployment --all
```

### Extract Cluster Gateway CA

Wait for cert-manager to issue the cluster-gateway CA certificate, then populate the ConfigMap that the controller-manager and cluster-agents use to verify the gateway server.

```bash
# Wait for the cert-manager secret to be ready
kubectl wait -n openriti-control-plane \
  --for=condition=Ready certificate/cluster-gateway-ca --timeout=120s

# Extract the public CA cert into the ConfigMap
kubectl get secret cluster-gateway-ca -n openriti-control-plane \
  -o jsonpath='{.data.ca\.crt}' | base64 -d | \
  kubectl create configmap cluster-gateway-ca \
    --from-file=ca.crt=/dev/stdin \
    -n openriti-control-plane \
    --dry-run=client -o yaml | kubectl apply -f -
```

## 4. Install Default Resources

```bash
# Stop this configuration block on failure without exiting the interactive shell.
(
kubectl apply -f samples/getting-started/all.yaml || { echo "ERROR: Failed to install default resources" >&2; exit 1; }
# Requires jq. Patch only the platform-owned OAuth arguments for local k3d.
for builder in dockerfile-builder ballerina-buildpack-builder gcp-buildpacks-builder paketo-buildpacks-builder; do
  wf_json=$(kubectl get clusterworkflow "$builder" -o json) || { echo "ERROR: Failed to get ClusterWorkflow $builder" >&2; exit 1; }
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
  kubectl patch clusterworkflow "$builder" --type=json -p "$patch" || { echo "ERROR: Failed to patch ClusterWorkflow $builder" >&2; exit 1; }
done
kubectl label namespace default openriti.dev/control-plane=true --overwrite
)
```

## 5. Setup Data Plane

### Namespace and Certificates

```bash
kubectl create namespace openriti-data-plane --dry-run=client -o yaml | kubectl apply -f -

# Copy cluster-gateway CA (public cert only) so the agent can verify the gateway server
CA_CRT=$(kubectl get configmap cluster-gateway-ca \
  -n openriti-control-plane -o jsonpath='{.data.ca\.crt}')

kubectl create configmap cluster-gateway-ca \
  --from-literal=ca.crt="$CA_CRT" \
  -n openriti-data-plane \
  --dry-run=client -o yaml | kubectl apply -f -
```

### OpenBao (Secret Store)

Install [OpenBao](https://openbao.org/) as the secret backend and create a `ClusterSecretStore` named `default`:

```bash
install/prerequisites/openbao/setup.sh --dev --seed-dev-secrets
```

This installs OpenBao in dev mode into the `openbao` namespace, configures Kubernetes auth for the `ClusterSecretStore`, seeds placeholder development secrets, and creates the `ClusterSecretStore`.

To use a different secret backend (Vault, AWS Secrets Manager, etc.), skip this step and create your own `ClusterSecretStore` named `default` following the [ESO provider docs](https://external-secrets.io/latest/api/clustersecretstore/).

### Install Data Plane

```bash
helm upgrade --install openriti-data-plane install/helm/openriti-data-plane \
  --dependency-update \
  --namespace openriti-data-plane \
  --create-namespace \
  --values install/k3d/single-cluster/values-dp.yaml
```

### Local Development Tunnels (`occ remote`)

Enabled by the k3d values files: the remote-connect SNI router on NodePort 30443 (`values-dp.yaml`), mapped to the host in `config.yaml`, and `remoteConnect` on the control plane (`values-cp.yaml`). Both are off in the charts by default.

No key or certificate setup is needed — the control-plane chart generates the capability signing key, and each remote-agent's TLS cert is generated on first use.

```bash
kubectl get svc openriti-remote-agent-router -n openriti-data-plane
```

Expect `NodePort` and `8443:30443/TCP`. See [samples/local-development](../../../samples/local-development/README.md).

### Register Data Plane

```bash
AGENT_CA=$(kubectl get secret cluster-agent-tls \
  -n openriti-data-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl apply -f - <<EOF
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

## 6. Setup Workflow Plane (Optional)

### Namespace and Certificates

```bash
kubectl create namespace openriti-workflow-plane --dry-run=client -o yaml | kubectl apply -f -

# Copy cluster-gateway CA (public cert only) so the agent can verify the gateway server
CA_CRT=$(kubectl get configmap cluster-gateway-ca \
  -n openriti-control-plane -o jsonpath='{.data.ca\.crt}')

kubectl create configmap cluster-gateway-ca \
  --from-literal=ca.crt="$CA_CRT" \
  -n openriti-workflow-plane \
  --dry-run=client -o yaml | kubectl apply -f -
```

### Container Registry

```bash
helm repo add twuni https://twuni.github.io/docker-registry.helm
helm repo update

helm install registry twuni/docker-registry \
  --namespace openriti-workflow-plane \
  --create-namespace \
  --values install/k3d/single-cluster/values-registry.yaml
```

### Install Workflow Plane

```bash
helm upgrade --install openriti-workflow-plane install/helm/openriti-workflow-plane \
  --dependency-update \
  --namespace openriti-workflow-plane \
  --values install/k3d/single-cluster/values-wp.yaml
```

### Workflow Templates

The build pipeline is composed of shared ClusterWorkflowTemplates that each handle one step (checkout, build, publish, generate workload). The checkout and publish templates are applied separately so you can replace them to use your own git auth or container registry.

```bash
kubectl apply -f samples/getting-started/workflow-templates/checkout-source.yaml
kubectl apply -f samples/getting-started/workflow-templates.yaml
kubectl apply -f samples/getting-started/workflow-templates/publish-image-k3d.yaml
kubectl apply -f samples/getting-started/workflow-templates/generate-workload-k3d.yaml
```

`publish-image-k3d.yaml` pushes images to the local k3d registry at `host.k3d.internal:10082`. To use a different registry, replace this with your own `publish-image` ClusterWorkflowTemplate.

### Buildpack Cache (Optional)

Pre-populates the local registry with buildpack images so Ballerina and Google Cloud Buildpacks workflows don't pull from remote registries on every build. Skip this if you only use Docker or React builds.

```bash
kubectl apply -f install/k3d/common/push-buildpack-cache-images.yaml
```

### Register Workflow Plane

```bash
AGENT_CA=$(kubectl get secret cluster-agent-tls \
  -n openriti-workflow-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl apply -f - <<EOF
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

# Patch ClusterWorkflows to inject registries-conf ConfigMap per WorkflowRun
install/k3d/registry-cache/patch-build-workflows.sh

# Patch ClusterWorkflowTemplates to mount registries-conf into build containers
install/k3d/registry-cache/patch-build-templates.sh
```

Optionally, warm the cache by pre-pulling common build images:

```bash
kubectl apply -f install/k3d/registry-cache/preload-build-images.yaml
```

See [registry-cache/README.md](../registry-cache/README.md) for details and how to revert.

## 7. Setup Observability Plane (Optional)

### Namespace and Certificates

```bash
kubectl create namespace openriti-observability-plane --dry-run=client -o yaml | kubectl apply -f -

# Copy cluster-gateway CA (public cert only) so the agent can verify the gateway server
CA_CRT=$(kubectl get configmap cluster-gateway-ca \
  -n openriti-control-plane -o jsonpath='{.data.ca\.crt}')

kubectl create configmap cluster-gateway-ca \
  --from-literal=ca.crt="$CA_CRT" \
  -n openriti-observability-plane \
  --dry-run=client -o yaml | kubectl apply -f -
```

### Observability Plane Secrets

```bash
kubectl apply -f - <<EOF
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

kubectl wait -n openriti-observability-plane \
  --for=condition=Ready externalsecret/observer-secret --timeout=60s
```

### Install Observability Plane

```bash
helm upgrade --install openriti-observability-plane install/helm/openriti-observability-plane \
  --dependency-update \
  --namespace openriti-observability-plane \
  --values install/k3d/single-cluster/values-op.yaml \
  --timeout 10m
```

#### Install Observability Modules

Install the required logs, metrics and tracing modules. Refer https://openriti.dev/ecosystem/ for more details

```bash
kubectl wait -n openriti-observability-plane \
  --for=condition=available --timeout=600s deployment --all
```

### Register Observability Plane

```bash
AGENT_CA=$(kubectl get secret cluster-agent-tls \
  -n openriti-observability-plane -o jsonpath='{.data.ca\.crt}' | base64 -d)

kubectl apply -f - <<EOF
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
kubectl patch clusterdataplane default --type merge \
  -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'

# If cluster workflow plane is installed:
kubectl patch clusterworkflowplane default -n default --type merge \
  -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
```

## Port Mappings

All ports are mapped 1:1 (host:container) unless noted.

| Port  | Plane         | Service                   |
|-------|---------------|---------------------------|
| 8080  | Control       | Gateway HTTP              |
| 8443  | Control       | Gateway HTTPS             |
| 19080 | Data          | Gateway HTTP              |
| 19443 | Data          | Gateway HTTPS             |
| 30443 | Data          | remote-connect SNI router |
| 10081 | Build         | Argo Workflows UI         |
| 10082 | Build         | Container Registry        |
| 11080 | Observability | Observer API (HTTP)       |
| 11085 | Observability | Gateway HTTPS             |
| 11081 | Observability | OpenSearch Dashboards*    |
| 11082 | Observability | OpenSearch API*           |

*OpenSearch ports are not 1:1 (11081:5601, 11082:9200) since those services don't support port overrides.

## Access Services

| Service              | URL                                           |
|----------------------|-----------------------------------------------|
| OpenRiti Console   | http://openriti.localhost:8080 (portal only) |
| OpenRiti API       | http://api.openriti.localhost:8080           |
| Thunder Admin        | http://thunder.openriti.localhost:8080       |
| Argo Workflows UI    | http://localhost:10081                         |
| Observer API         | http://observer.openriti.localhost:11080     |

## Verification

```bash
# All pods
kubectl get pods -n openriti-control-plane
kubectl get pods -n openriti-data-plane
kubectl get pods -n openriti-workflow-plane
kubectl get pods -n openriti-observability-plane

# Plane resources
kubectl get clusterdataplane,clusterworkflowplane,clusterobservabilityplane -n default

# Agent connections
kubectl logs -n openriti-data-plane -l app=cluster-agent --tail=5
kubectl logs -n openriti-workflow-plane -l app=cluster-agent --tail=5
kubectl logs -n openriti-observability-plane -l app=cluster-agent --tail=5
```

## Image Preloading

Pull images to your host first, then import into the cluster. Useful for slow networks or frequent cluster recreation.

```bash
# All planes
install/k3d/preload-images.sh \
  --cluster openriti \
  --local-charts \
  --control-plane --cp-values install/k3d/single-cluster/values-cp.yaml \
  --data-plane --dp-values install/k3d/single-cluster/values-dp.yaml \
  --workflow-plane --wp-values install/k3d/single-cluster/values-wp.yaml \
  --observability-plane --op-values install/k3d/single-cluster/values-op.yaml \
  --parallel 4
```

Run after creating the cluster but before installing anything.

## Cleanup

```bash
k3d cluster delete openriti
```
