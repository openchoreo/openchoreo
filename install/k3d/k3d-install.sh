#!/usr/bin/env bash
set -euo pipefail

# Installs OpenRiti on a local k3d cluster end to end: cluster, prerequisites,
# control plane, data plane, and optionally the workflow and observability planes.
# Run from a checkout and it reads assets (values files, samples, templates) from
# disk; run via curl | bash and it fetches them for the requested --version.

# -- versions (keep in sync with install/k3d/single-cluster/README.md) --
GATEWAY_API_VERSION="v1.5.1"
CERT_MANAGER_VERSION="v1.19.4"
ESO_VERSION="2.0.1"
KGATEWAY_VERSION="v2.3.11"
OPENBAO_CHART_VERSION="0.25.6"
THUNDER_VERSION="1.0.1"

# -- observability modules (0.0.0-latest-dev on main; pinned on release branches
#    by hack/pin-observability-modules.sh) --
FINOPS_OPENCOST_VERSION="0.0.0-latest-dev"
LOGS_OPENSEARCH_VERSION="0.0.0-latest-dev"
TRACES_OPENSEARCH_VERSION="0.0.0-latest-dev"
METRICS_PROMETHEUS_VERSION="0.0.0-latest-dev"
EVENTS_OTEL_COLLECTOR_VERSION="0.0.0-latest-dev"

# -- config --
CLUSTER_NAME="${CLUSTER_NAME:-openriti}"
HELM_REPO="${OPENRITI_HELM_REPO:-oci://cr.openriti.dev/openriti-platform/helm-charts}"
MODULES_HELM_REPO="${OPENRITI_MODULES_HELM_REPO:-oci://cr.openriti.dev/openriti-platform/helm-charts}"
CONTROL_PLANE_NS="openriti-control-plane"
DATA_PLANE_NS="openriti-data-plane"
WORKFLOW_PLANE_NS="openriti-workflow-plane"
OBSERVABILITY_NS="openriti-observability-plane"
THUNDER_NS="thunder"
OPENBAO_NS="openbao"

# User-facing version (e.g. 1.1.1, latest-dev). Drives the chart version and,
# when fetching remotely, the git ref that assets are pulled from.
OPENRITI_VERSION="${OPENRITI_VERSION:-}"

WITH_BUILD=false
WITH_OBSERVABILITY=false
WITH_PORTAL=true

usage() {
    cat <<EOF
Usage: k3d-install.sh [OPTIONS]

Options:
  --with-build             Also install the workflow plane (Argo Workflows + registry)
  --with-observability     Also install the observability plane (OpenSearch logs/traces + metrics)
                           and enable audit logs
  --without-portal         Exclude the bundled Backstage developer portal. The platform is
                           then driven through the occ CLI, the API, or your own portal.
                           Needs OpenRiti 1.4.0 or later.
  --with-portal            Include the bundled Backstage portal (default)
  --version VER            OpenRiti version to install, e.g. 1.1.1 or latest-dev
                           (required when not running from a checkout)
  --cluster-name NAME     k3d cluster name (default: openriti)
  -h, --help              Show this help

Environment:
  OPENRITI_MAINTENANCE_WINDOW Set to true only after pausing all build submission
                                sources when rerunning on an existing cluster.
                                Keep them paused until routing is verified.
  OPENRITI_HELM_REPO          OpenRiti chart repository or local chart directory
                                (default: oci://cr.openriti.dev/openriti-platform/helm-charts)
  OPENRITI_MODULES_HELM_REPO  Observability module chart repository
                                (default: oci://cr.openriti.dev/openriti-platform/helm-charts)
EOF
}

need_arg() { [[ $# -ge 2 ]] || { echo "ERROR: $1 requires an argument" >&2; exit 1; }; }

while [[ $# -gt 0 ]]; do
    case $1 in
        --with-build) WITH_BUILD=true; shift ;;
        --with-observability) WITH_OBSERVABILITY=true; shift ;;
        --with-portal) WITH_PORTAL=true; shift ;;
        --without-portal) WITH_PORTAL=false; shift ;;
        --version) need_arg "$@"; OPENRITI_VERSION="$2"; shift 2 ;;
        --cluster-name) need_arg "$@"; CLUSTER_NAME="$2"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
    esac
done

KUBECTL="kubectl --context k3d-${CLUSTER_NAME}"
HELM="helm --kube-context k3d-${CLUSTER_NAME}"

# Assets come from a local checkout when the script is a real file sitting in one,
# otherwise they're fetched. Anchor on the script's own path (not the cwd) so a
# `curl | bash` run from inside a checkout still resolves as remote.
LOCAL_ROOT=""
_script="${BASH_SOURCE[0]:-}"
if [[ -f "$_script" ]]; then
    _root="$(cd "$(dirname "$_script")/../.." 2>/dev/null && pwd || true)"
    [[ -n "$_root" && -f "$_root/install/k3d/single-cluster/config.yaml" ]] && LOCAL_ROOT="$_root"
fi

if [[ -n "$LOCAL_ROOT" ]]; then
    SOURCE_MODE=local
else
    SOURCE_MODE=remote
fi

# Derive the chart version and (for remote mode) the git ref from --version:
#   1.1.1      -> chart 1.1.1              ref v1.1.1
#   latest-dev -> chart 0.0.0-latest-dev  ref main
#   <sha>      -> chart 0.0.0-<sha>        ref <sha>
OPENRITI_CHART_VERSION=""
_ver="${OPENRITI_VERSION#v}"
_ref=""
case "$_ver" in
    "")                             _ref="main" ;;
    latest)                         _ref="main" ;;
    latest-dev|0.0.0-latest-dev)    OPENRITI_CHART_VERSION="0.0.0-latest-dev"; _ref="main" ;;
    0.0.0-*)                        OPENRITI_CHART_VERSION="$_ver"; _ref="${_ver#0.0.0-}" ;;
    [0-9]*.[0-9]*.[0-9]*)           OPENRITI_CHART_VERSION="$_ver"; _ref="v$_ver" ;;
    *)                              OPENRITI_CHART_VERSION="$_ver"; _ref="$_ver" ;;
esac

RAW_BASE=""
if [[ "$SOURCE_MODE" == "remote" ]]; then
    if [[ -z "$OPENRITI_VERSION" ]]; then
        echo "ERROR: no local checkout found. Pass --version <ver> (e.g. latest-dev or 1.1.1) so assets can be fetched." >&2
        exit 1
    fi
    RAW_BASE="https://raw.githubusercontent.com/openriti-platform/openriti/${_ref}"
fi

# asset <repo-relative-path> -> local path or raw URL; both accepted by kubectl -f / helm --values
asset() {
    if [[ "$SOURCE_MODE" == "remote" ]]; then
        echo "${RAW_BASE}/$1"
    else
        echo "${LOCAL_ROOT}/$1"
    fi
}

# Releases before 1.4.0 seed the portal's ThunderID application from
# values-thunder.yaml and do not ship values-thunder-portal.yaml. True when this
# install reads its assets from such a release.
assets_predate_portal_split() {
    [[ "$SOURCE_MODE" == "remote" && "$_ref" =~ ^v([0-9]+)\.([0-9]+)\. ]] || return 1
    (( BASH_REMATCH[1] < 1 || (BASH_REMATCH[1] == 1 && BASH_REMATCH[2] < 4) ))
}

chart_version_args() {
    if [[ -n "$OPENRITI_CHART_VERSION" ]]; then
        echo "--version $OPENRITI_CHART_VERSION"
    fi
}

step() { echo ""; echo "==> $1"; }
info() { echo "    $1"; }
fail() { echo "ERROR: $1" >&2; exit 1; }

require_tools() {
    local missing=()
    for t in k3d kubectl helm docker jq; do
        command -v "$t" >/dev/null 2>&1 || missing+=("$t")
    done
    if [[ "$SOURCE_MODE" == "remote" ]]; then
        command -v curl >/dev/null 2>&1 || missing+=("curl")
    fi
    [[ ${#missing[@]} -eq 0 ]] || fail "missing required tools: ${missing[*]}"
    docker info >/dev/null 2>&1 || fail "docker daemon is not reachable"
}

require_drained_cluster() {
    [[ "${OPENRITI_MAINTENANCE_WINDOW:-}" == "true" ]] || fail "existing cluster: pause all build submission sources, drain WorkflowRuns, then rerun with OPENRITI_MAINTENANCE_WINDOW=true; keep submissions paused until OAuth routing is verified (install/k3d/README.md)"
    local crd runs
    crd=$($KUBECTL get crd workflowruns.openriti.dev --ignore-not-found -o name) || fail "cannot check WorkflowRun CRD"
    if [[ -n "$crd" ]]; then
        runs=$($KUBECTL get workflowruns -A -o json) || fail "cannot list WorkflowRuns"
        printf '%s' "$runs" | jq -e '
          (.items | type) == "array" and
          all(.items[]; any(.status.conditions[]?; .type == "WorkflowCompleted" and .status == "True"))
        ' >/dev/null || fail "drain all nonterminal WorkflowRuns, including render-retrying runs, before rerunning the installer"
    fi
}

create_cluster() {
    if k3d cluster list 2>/dev/null | grep -q "^${CLUSTER_NAME} "; then
        require_drained_cluster
        info "cluster '${CLUSTER_NAME}' already exists, skipping creation"
    else
        step "Creating k3d cluster '${CLUSTER_NAME}'"
        # Colima's embedded DNS breaks k3d's default DNS fix; disable it there.
        if docker info --format '{{.Name}}' 2>/dev/null | grep -qi colima; then
            info "Colima detected — disabling k3d DNS fix (K3D_FIX_DNS=0)"
            export K3D_FIX_DNS=0
        fi
        # Pass the name positionally so it overrides metadata.name in the config file.
        if [[ "$SOURCE_MODE" == "local" ]]; then
            k3d cluster create "$CLUSTER_NAME" --config "$(asset install/k3d/single-cluster/config.yaml)"
        else
            curl -fsSL "$(asset install/k3d/single-cluster/config.yaml)" | k3d cluster create "$CLUSTER_NAME" --config=-
        fi
    fi
}

install_prerequisites() {
    step "Installing Gateway API CRDs (${GATEWAY_API_VERSION})"
    $KUBECTL apply --server-side \
        -f "https://github.com/kubernetes-sigs/gateway-api/releases/download/${GATEWAY_API_VERSION}/standard-install.yaml"

    step "Installing cert-manager (${CERT_MANAGER_VERSION})"
    $HELM upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
        --namespace cert-manager --create-namespace \
        --version "$CERT_MANAGER_VERSION" \
        --set crds.enabled=true --wait --timeout 180s

    step "Installing External Secrets Operator (${ESO_VERSION})"
    $HELM upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
        --namespace external-secrets --create-namespace \
        --version "$ESO_VERSION" \
        --set installCRDs=true --wait --timeout 180s

    step "Installing kgateway (${KGATEWAY_VERSION})"
    $HELM upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
        --create-namespace --namespace "$CONTROL_PLANE_NS" --version "$KGATEWAY_VERSION"
    $HELM upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
        --namespace "$CONTROL_PLANE_NS" --create-namespace --version "$KGATEWAY_VERSION"

    step "Installing OpenBao (${OPENBAO_CHART_VERSION})"
    # values-openbao.yaml seeds the platform secrets and configures auth/policies via its postStart hook.
    $HELM upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
        --namespace "$OPENBAO_NS" --create-namespace \
        --version "$OPENBAO_CHART_VERSION" \
        --values "$(asset install/k3d/common/values-openbao.yaml)" \
        --wait --timeout 300s

    step "Creating ClusterSecretStore"
    $KUBECTL apply -f - <<EOF
apiVersion: v1
kind: ServiceAccount
metadata:
  name: external-secrets-openbao
  namespace: ${OPENBAO_NS}
---
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata:
  name: default
spec:
  provider:
    vault:
      server: "http://openbao.${OPENBAO_NS}.svc:8200"
      path: "secret"
      version: "v2"
      auth:
        kubernetes:
          mountPath: "kubernetes"
          role: "openriti-secret-writer-role"
          serviceAccountRef:
            name: "external-secrets-openbao"
            namespace: "${OPENBAO_NS}"
EOF

    step "Configuring CoreDNS rewrite"
    $KUBECTL apply -f "$(asset install/k3d/common/coredns-custom.yaml)"
}

install_control_plane() {
    step "Installing ThunderID (identity provider)"
    local thunder_values=(--values "$(asset install/k3d/common/values-thunder.yaml)")
    if [[ "$WITH_PORTAL" == "true" ]] && ! assets_predate_portal_split; then
        thunder_values+=(--values "$(asset install/k3d/common/values-thunder-portal.yaml)")
    fi
    $HELM upgrade --install thunder oci://ghcr.io/thunder-id/helm-charts/thunderid \
        --namespace "$THUNDER_NS" --create-namespace \
        --version "$THUNDER_VERSION" \
        "${thunder_values[@]}"
    $KUBECTL wait -n "$THUNDER_NS" \
        --for=condition=available --timeout=300s deployment -l app.kubernetes.io/name=thunderid

    if [[ "$WITH_PORTAL" == "true" ]]; then
        step "Creating backstage ExternalSecret"
        $KUBECTL apply -f - <<EOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: backstage-secrets
  namespace: ${CONTROL_PLANE_NS}
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: backstage-secrets
  data:
    - secretKey: backend-secret
      remoteRef: { key: backstage-backend-secret, property: value }
    - secretKey: client-secret
      remoteRef: { key: backstage-client-secret, property: value }
    - secretKey: jenkins-api-key
      remoteRef: { key: backstage-jenkins-api-key, property: value }
    - secretKey: github-actions-token
      remoteRef: { key: backstage-github-actions-token, property: value }
    - secretKey: github-oauth-client-secret
      remoteRef: { key: backstage-github-oauth-client-secret, property: value }
EOF
        $KUBECTL wait -n "$CONTROL_PLANE_NS" \
            --for=condition=Ready externalsecret/backstage-secrets --timeout=120s
    fi

    step "Installing the control plane"
    local audit_args=()
    if [[ "$WITH_OBSERVABILITY" == "true" ]]; then
        audit_args=(
            --set openritiApi.config.audit.enabled=true
            --set openritiApi.config.audit.observabilityPlaneRef.kind=ClusterObservabilityPlane
            --set openritiApi.config.audit.observabilityPlaneRef.name=default
        )
    fi
    # The chart already drops the portal's webhook endpoint when the portal is
    # off; nothing else in a k3d install subscribes, so skip the idle pod too.
    local portal_args=()
    if [[ "$WITH_PORTAL" != "true" ]]; then
        portal_args=(
            --set backstage.enabled=false
            --set eventForwarder.enabled=false
        )
    fi
    # shellcheck disable=SC2046
    $HELM upgrade --install openriti-control-plane "$HELM_REPO/openriti-control-plane" \
        $(chart_version_args) \
        --namespace "$CONTROL_PLANE_NS" --create-namespace \
        --values "$(asset install/k3d/single-cluster/values-cp.yaml)" \
        ${audit_args[@]+"${audit_args[@]}"} \
        ${portal_args[@]+"${portal_args[@]}"}
    $KUBECTL wait -n "$CONTROL_PLANE_NS" \
        --for=condition=available --timeout=300s deployment --all

    # Populate the cluster-gateway CA ConfigMap the planes' agents verify against.
    step "Extracting cluster-gateway CA"
    $KUBECTL wait -n "$CONTROL_PLANE_NS" \
        --for=condition=Ready certificate/cluster-gateway-ca --timeout=120s
    local ca_crt
    ca_crt=$($KUBECTL get secret cluster-gateway-ca -n "$CONTROL_PLANE_NS" \
        -o jsonpath='{.data.ca\.crt}' | base64 -d)
    $KUBECTL create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$CONTROL_PLANE_NS" --dry-run=client -o yaml | $KUBECTL apply -f -
}

install_default_resources() {
    step "Installing default resources"
    $KUBECTL label namespace default openriti.dev/control-plane=true --overwrite
    $KUBECTL apply -f "$(asset samples/getting-started/all.yaml)"
    # The authentication destination belongs to the platform-controlled runTemplate.
    # Use a targeted JSON Patch with name assertions so server-managed metadata never
    # enters last-applied-configuration and subsequent manifest reapplies remain clean.
    local builder wf_json patch
    for builder in dockerfile-builder ballerina-buildpack-builder gcp-buildpacks-builder paketo-buildpacks-builder; do
        wf_json=$($KUBECTL get clusterworkflow "$builder" -o json)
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
              if ($u | length) == 0 and ($h | length) == 0 then
                [] # Older release workflows do not support the OAuth overlay.
              elif ($u | length) != 1 or ($h | length) != 1 then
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
        ')
        if [[ "$patch" == "[]" ]]; then
            echo "Skipping OAuth overlay for $builder: selected release workflow has no OAuth arguments"
            continue
        fi
        $KUBECTL patch clusterworkflow "$builder" --type=json -p "$patch"
    done
}

# copy_gateway_ca <namespace> — give a plane's agent the cluster-gateway CA
copy_gateway_ca() {
    local ns="$1"
    $KUBECTL create namespace "$ns" --dry-run=client -o yaml | $KUBECTL apply -f -
    local ca_crt
    ca_crt=$($KUBECTL get configmap cluster-gateway-ca -n "$CONTROL_PLANE_NS" -o jsonpath='{.data.ca\.crt}')
    $KUBECTL create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$ns" --dry-run=client -o yaml | $KUBECTL apply -f -
}

# agent_ca <namespace> <certificate> — wait for the agent cert to be issued, then echo its CA.
agent_ca() {
    local ns="$1" cert="$2"
    $KUBECTL wait -n "$ns" --for=condition=Ready "certificate/$cert" --timeout=120s >&2
    $KUBECTL get secret cluster-agent-tls -n "$ns" -o jsonpath='{.data.ca\.crt}' | base64 -d
}

install_data_plane() {
    step "Installing the data plane"
    copy_gateway_ca "$DATA_PLANE_NS"
    # shellcheck disable=SC2046
    $HELM upgrade --install openriti-data-plane "$HELM_REPO/openriti-data-plane" \
        $(chart_version_args) \
        --namespace "$DATA_PLANE_NS" --create-namespace \
        --values "$(asset install/k3d/single-cluster/values-dp.yaml)"

    step "Registering the data plane"
    local ca; ca=$(agent_ca "$DATA_PLANE_NS" cluster-agent-dataplane-tls)
    $KUBECTL apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterDataPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$ca" | sed 's/^/        /')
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
}

install_workflow_plane() {
    step "Installing the workflow plane"
    copy_gateway_ca "$WORKFLOW_PLANE_NS"

    helm repo add twuni https://twuni.github.io/docker-registry.helm >/dev/null 2>&1 || true
    helm repo update twuni >/dev/null
    $HELM upgrade --install registry twuni/docker-registry \
        --namespace "$WORKFLOW_PLANE_NS" --create-namespace \
        --values "$(asset install/k3d/single-cluster/values-registry.yaml)"

    # shellcheck disable=SC2046
    $HELM upgrade --install openriti-workflow-plane "$HELM_REPO/openriti-workflow-plane" \
        $(chart_version_args) \
        --namespace "$WORKFLOW_PLANE_NS" \
        --values "$(asset install/k3d/single-cluster/values-wp.yaml)"

    step "Installing workflow templates"
    $KUBECTL apply \
        -f "$(asset samples/getting-started/workflow-templates/checkout-source.yaml)" \
        -f "$(asset samples/getting-started/workflow-templates.yaml)" \
        -f "$(asset samples/getting-started/workflow-templates/publish-image-k3d.yaml)" \
        -f "$(asset samples/getting-started/workflow-templates/generate-workload-k3d.yaml)"

    step "Registering the workflow plane"
    local ca; ca=$(agent_ca "$WORKFLOW_PLANE_NS" cluster-agent-workflowplane-tls)
    $KUBECTL apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterWorkflowPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$ca" | sed 's/^/        /')
  secretStoreRef:
    name: default
EOF
}

install_observability_plane() {
    step "Installing the observability plane"
    copy_gateway_ca "$OBSERVABILITY_NS"

    step "Creating observability ExternalSecrets"
    $KUBECTL apply -f - <<EOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-admin-credentials
  namespace: ${OBSERVABILITY_NS}
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: opensearch-admin-credentials
  data:
    - secretKey: username
      remoteRef: { key: opensearch-username, property: value }
    - secretKey: password
      remoteRef: { key: opensearch-password, property: value }
---
# Users of the OpenSearch tracing module, apart from the admin credentials: the read-only user raw trace queries run as
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-traces-users
  namespace: ${OBSERVABILITY_NS}
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: opensearch-traces-users
  data:
    - secretKey: rawQueryUsername
      remoteRef: { key: opensearch-raw-query-username, property: value }
    - secretKey: rawQueryPassword
      remoteRef: { key: opensearch-raw-query-password, property: value }
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: observer-secret
  namespace: ${OBSERVABILITY_NS}
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: observer-secret
  data:
    - secretKey: UID_RESOLVER_OAUTH_CLIENT_SECRET
      remoteRef: { key: observer-oauth-client-secret, property: value }
EOF
    $KUBECTL wait -n "$OBSERVABILITY_NS" \
        --for=condition=Ready externalsecret/opensearch-admin-credentials \
        externalsecret/opensearch-traces-users externalsecret/observer-secret --timeout=120s

    # Fluent Bit needs /etc/machine-id; k3d nodes don't have one by default.
    docker exec "k3d-${CLUSTER_NAME}-server-0" sh -c \
        "[ -s /etc/machine-id ] || cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"

    # shellcheck disable=SC2046
    $HELM upgrade --install openriti-observability-plane "$HELM_REPO/openriti-observability-plane" \
        $(chart_version_args) \
        --namespace "$OBSERVABILITY_NS" \
        --values "$(asset install/k3d/single-cluster/values-op.yaml)" \
        --set observer.audit.enabled=true \
        --timeout 25m

    step "Installing observability modules"
    $HELM upgrade --install observability-logs-opensearch \
        "$MODULES_HELM_REPO/observability-logs-opensearch" \
        --namespace "$OBSERVABILITY_NS" --version "$LOGS_OPENSEARCH_VERSION" \
        --set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
        --set adapter.openSearchSecretName="opensearch-admin-credentials" \
        --set auditLogs.enabled=true \
        --set fluentBitCustomizations.clusterInstance="$CLUSTER_NAME"
    $HELM upgrade --install observability-traces-opensearch \
        "$MODULES_HELM_REPO/observability-tracing-opensearch" \
        --namespace "$OBSERVABILITY_NS" --version "$TRACES_OPENSEARCH_VERSION" \
        --set openSearch.enabled=false \
        --set openSearchSetup.openSearchSecretName="opensearch-admin-credentials"
    $HELM upgrade --install observability-metrics-prometheus \
        "$MODULES_HELM_REPO/observability-metrics-prometheus" \
        --namespace "$OBSERVABILITY_NS" --version "$METRICS_PROMETHEUS_VERSION"
    $HELM upgrade --install finops-opencost \
        "$MODULES_HELM_REPO/finops-opencost" \
        --namespace "$OBSERVABILITY_NS" --version "$FINOPS_OPENCOST_VERSION"

    # The prometheus-operator, not Helm, creates the metrics module's StatefulSets,
    # pods and PVCs from the custom resources the chart applies — so helm returns
    # successfully long before those workloads exist. The module persists Prometheus
    # and Alertmanager data on PVCs, so a volume that never binds (no default
    # StorageClass, or an exhausted one) would otherwise pass as a clean install and
    # only surface later as missing metrics. Wait for the operator to create each
    # StatefulSet, then for it to actually roll out.
    local sts i
    for sts in prometheus-openriti-observability alertmanager-openriti-observability; do
        for i in $(seq 1 30); do
            $KUBECTL get statefulset "$sts" -n "$OBSERVABILITY_NS" >/dev/null 2>&1 && break
            [ "$i" -eq 30 ] && fail "prometheus-operator did not create StatefulSet $sts within 60s"
            sleep 2
        done
        $KUBECTL rollout status "statefulset/$sts" -n "$OBSERVABILITY_NS" --timeout=5m
    done

    # Collect Kubernetes events into the k8s-events OpenSearch index.
    $HELM upgrade --install observability-events-otel-collector \
        "$MODULES_HELM_REPO/observability-events-otel-collector" \
        --namespace "$OBSERVABILITY_NS" --version "$EVENTS_OTEL_COLLECTOR_VERSION" \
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
      endpoint: "https://opensearch:9200"
      tls:
        insecure_skip_verify: true
      auth:
        authenticator: basicauth/opensearch
pipelineExporters:
  - opensearch
EOF

    step "Registering the observability plane"
    local ca; ca=$(agent_ca "$OBSERVABILITY_NS" cluster-agent-observabilityplane-tls)
    $KUBECTL apply -f - <<EOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterObservabilityPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$ca" | sed 's/^/        /')
  observerURL: http://observer.openriti.localhost:11080
  secretStoreRef:
    name: default
EOF

    # Link whichever planes exist to the observability plane (not gated on --with-build,
    # so a workflow plane from an earlier run still gets linked on an observability-only re-run).
    if $KUBECTL get clusterdataplane default >/dev/null 2>&1; then
        $KUBECTL patch clusterdataplane default --type merge \
            -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
    fi
    if $KUBECTL get clusterworkflowplane default >/dev/null 2>&1; then
        $KUBECTL patch clusterworkflowplane default --type merge \
            -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
    fi
}

# Module versions are 0.0.0-latest-dev on main; a release install should use the
# script from its release branch, where they are pinned.
warn_unpinned_modules() {
    case "$OPENRITI_CHART_VERSION" in
        ""|0.0.0-*) return 0 ;;
    esac
    case "$LOGS_OPENSEARCH_VERSION $TRACES_OPENSEARCH_VERSION $METRICS_PROMETHEUS_VERSION $EVENTS_OTEL_COLLECTOR_VERSION $FINOPS_OPENCOST_VERSION" in
        *0.0.0-*) ;;
        *) return 0 ;;
    esac
    local branch="its release branch"
    if [[ "$OPENRITI_CHART_VERSION" =~ ^([0-9]+)\.([0-9]+)\.[0-9]+$ ]]; then
        branch="release-v${BASH_REMATCH[1]}.${BASH_REMATCH[2]}"
    fi
    echo "WARNING: this copy of k3d-install.sh installs unpinned (0.0.0-latest-dev) observability" >&2
    echo "         modules with OpenRiti ${OPENRITI_CHART_VERSION}. Fetch the script from ${branch}" >&2
    echo "         to get the module versions that release was tested with." >&2
}

print_summary() {
    step "OpenRiti installation complete"
    # The default users are seeded by ThunderID whether or not the portal is
    # installed: they also back `occ login` and the MCP clients.
    if [[ "$WITH_PORTAL" == "true" ]]; then
        info "Console:  http://openriti.localhost:8080"
    else
        info "Console:  not installed (to add it later: https://openriti.dev/docs/platform-engineer-guide/backstage-configuration/#adding-the-portal-later)"
    fi
    info "API:      http://api.openriti.localhost:8080"
    info "Login:    admin@openriti.dev / Admin@123"
    info "Planes:   control, data$([[ "$WITH_BUILD" == "true" ]] && echo ", workflow")$([[ "$WITH_OBSERVABILITY" == "true" ]] && echo ", observability")"
    info "Delete:   k3d cluster delete ${CLUSTER_NAME}"
}

main() {
    require_tools
    if [[ "$WITH_PORTAL" == "false" ]] && assets_predate_portal_split; then
        fail "--without-portal needs OpenRiti 1.4.0 or later; ${OPENRITI_VERSION} registers the portal's OAuth client whether or not the portal is installed."
    fi
    [[ "$WITH_OBSERVABILITY" == "true" ]] && warn_unpinned_modules
    create_cluster
    install_prerequisites
    install_control_plane
    install_default_resources
    install_data_plane
    [[ "$WITH_BUILD" == "true" ]] && install_workflow_plane
    [[ "$WITH_OBSERVABILITY" == "true" ]] && install_observability_plane
    print_summary
}

main
