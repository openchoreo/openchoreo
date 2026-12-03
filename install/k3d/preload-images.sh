#!/usr/bin/env bash
set -eo pipefail

# Script to preload Docker images into k3d cluster
# This improves deployment speed by pulling images on host then importing to k3d
# instead of pulling from within the cluster

# Get the absolute path of the script directory
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Determine helm directory
# In the container with DEV_MODE, helm charts are mounted at /helm
# In the repo structure, helm charts are at install/helm (relative to install/k3d)
if [[ -d "/helm" ]]; then
    HELM_DIR="/helm"
else
    HELM_DIR="${SCRIPT_DIR}/../helm"
fi

# Default values
CLUSTER_NAME=""
INCLUDE_CONTROL_PLANE=false
INCLUDE_DATA_PLANE=false
INCLUDE_WORKFLOW_PLANE=false
INCLUDE_OBSERVABILITY_PLANE=false
CP_VALUES=""
CP_SET_ARGS=()
DP_VALUES=""
WP_VALUES=""
OP_VALUES=""
OPENCHOREO_CHART_VERSION=""
PARALLEL_PULLS=4
HELM_REPO="${OPENCHOREO_HELM_REPO:-oci://cr.openchoreo.dev/openchoreo/helm-charts}"
MODULES_HELM_REPO="${OPENCHOREO_MODULES_HELM_REPO:-oci://cr.openchoreo.dev/openchoreo/helm-charts}"
USE_LOCAL_CHARTS=false
CP_CHART=""
DP_CHART=""
WP_CHART=""
OP_CHART=""
EXTRA_IMAGES=()
INCLUDE_PREREQUISITES=false
CERT_MANAGER_VERSION=""
ESO_VERSION=""
KGATEWAY_VERSION=""
OPENBAO_VERSION=""
OPENBAO_VALUES=""
THUNDER_VERSION=""
THUNDER_VALUES=""
REGISTRY_VALUES=""
LOGS_OPENSEARCH_VERSION=""
TRACES_OPENSEARCH_VERSION=""
METRICS_PROMETHEUS_VERSION=""
EVENTS_OTEL_COLLECTOR_VERSION=""
FINOPS_OPENCOST_VERSION=""

# Color codes for output
GREEN='\033[0;32m'
BLUE='\033[0;34m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
RESET='\033[0m'

# Logging functions
log_info() {
    echo -e "${BLUE}[INFO]${RESET} $*"
}

log_success() {
    echo -e "${GREEN}[SUCCESS]${RESET} $*"
}

log_warning() {
    echo -e "${YELLOW}[WARNING]${RESET} $*"
}

log_error() {
    echo -e "${RED}[ERROR]${RESET} $*"
}

# Usage function
usage() {
    cat <<EOF
Usage: $0 --cluster CLUSTER_NAME [OPTIONS]

Preload Docker images into a k3d cluster by pulling on host and importing.

Required:
  --cluster NAME              k3d cluster name

Plane Selection (at least one required):
  --control-plane             Include Control Plane images
  --data-plane                Include Data Plane images
  --workflow-plane               Include Workflow Plane images
  --observability-plane       Include Observability Plane images

Optional:
  --cp-values FILE            Helm values file for Control Plane
  --cp-set KEY=VALUE          Extra --set override for the Control Plane render, repeatable.
                              Use it for values the installer passes on the command line
                              rather than in --cp-values (e.g. backstage.enabled=false),
                              so the images collected match the ones that get installed.
  --dp-values FILE            Helm values file for Data Plane
  --wp-values FILE            Helm values file for Workflow Plane
  --op-values FILE            Helm values file for Observability Plane
  --version VERSION           Helm chart version for OCI registry (default: empty, pulls latest)
                              Only used when --local-charts is NOT specified
  --parallel N                Number of parallel docker pulls (default: 4)
  --helm-repo URL             OCI Helm repository URL (default: ${HELM_REPO}, override with OPENCHOREO_HELM_REPO)
                              Observability module charts: ${MODULES_HELM_REPO} (override with OPENCHOREO_MODULES_HELM_REPO)
  --local-charts              Use local chart paths instead of OCI registry
  --cp-chart PATH/URL         Custom Control Plane chart path or OCI URL
  --dp-chart PATH/URL         Custom Data Plane chart path or OCI URL
  --wp-chart PATH/URL         Custom Workflow Plane chart path or OCI URL
  --op-chart PATH/URL         Custom Observability Plane chart path or OCI URL
  --extra-images IMAGES       Comma-separated list of additional images to preload
  --help                      Show this help message

Prerequisite / Third-Party Dependencies:
  These are installed by the k3d/quick-start installers outside of the CP/DP/WP/OP
  charts, so they aren't picked up by the plane flags above.

  --prerequisites              Include cert-manager, ESO, kgateway, OpenBao and Thunder
                                images (installed unconditionally, regardless of planes -
                                not tied to any single plane flag)
  --cert-manager-version VER   cert-manager chart version
  --eso-version VER            External Secrets Operator chart version
  --kgateway-version VER       kgateway chart version
  --openbao-version VER        OpenBao chart version
  --openbao-values FILE        Helm values file for OpenBao
  --thunder-version VER        Thunder chart version
  --thunder-values FILE        Helm values file for Thunder

  The container registry and observability community-module images are installed
  alongside the Workflow/Observability Plane charts, so they're included
  automatically whenever --workflow-plane / --observability-plane is passed -
  no separate flag needed, just supply their versions/values below.

  --registry-values FILE       Helm values file for the container registry chart
                                (used when --workflow-plane is set)
  --logs-opensearch-version VER      Observability logs-opensearch module chart version
  --traces-opensearch-version VER    Observability tracing-opensearch module chart version
  --metrics-prometheus-version VER   Observability metrics-prometheus module chart version
  --events-otel-version VER          Observability events-otel-collector module chart version
  --finops-opencost-version VER      FinOps opencost module chart version
                                      (all five used only when --observability-plane is set)

Examples:
  # Local development with local charts
  $0 --cluster openchoreo-dev --local-charts --control-plane --data-plane

  # Using OCI registry charts with specific version
  $0 --cluster openchoreo-prod --control-plane --data-plane --version 0.1.0

  # Using OCI registry charts (pulls latest)
  $0 --cluster openchoreo-prod --control-plane --data-plane

  # Quick-start with local charts and custom values
  $0 --cluster openchoreo-quick-start --local-charts \\
    --control-plane --cp-values install/quick-start/.values-cp.yaml \\
    --data-plane --dp-values install/quick-start/.values-dp.yaml

  # Mix of OCI and custom chart paths
  $0 --cluster openchoreo \\
    --control-plane --cp-chart oci://cr.openchoreo.dev/openchoreo/helm-charts/openchoreo-control-plane \\
    --data-plane --dp-chart /path/to/custom/data-plane

  # With extra images
  $0 --cluster openchoreo-dev --local-charts --control-plane \\
    --extra-images "curlimages/curl:8.4.0,envoyproxy/envoy:distroless-v1.35.6"
EOF
}

# Parse command line arguments
while [[ $# -gt 0 ]]; do
    case $1 in
        --cluster)
            CLUSTER_NAME="$2"
            shift 2
            ;;
        --control-plane)
            INCLUDE_CONTROL_PLANE=true
            shift
            ;;
        --data-plane)
            INCLUDE_DATA_PLANE=true
            shift
            ;;
        --workflow-plane)
            INCLUDE_WORKFLOW_PLANE=true
            shift
            ;;
        --observability-plane)
            INCLUDE_OBSERVABILITY_PLANE=true
            shift
            ;;
        --cp-values)
            CP_VALUES="$2"
            shift 2
            ;;
        --cp-set)
            CP_SET_ARGS+=("--set" "$2")
            shift 2
            ;;
        --dp-values)
            DP_VALUES="$2"
            shift 2
            ;;
        --wp-values)
            WP_VALUES="$2"
            shift 2
            ;;
        --op-values)
            OP_VALUES="$2"
            shift 2
            ;;
        --version)
            OPENCHOREO_CHART_VERSION="$2"
            shift 2
            ;;
        --parallel)
            if ! [[ "$2" =~ ^[1-9][0-9]*$ ]]; then
                log_error "Invalid --parallel value: $2 (must be positive integer)"
                exit 1
            fi
            PARALLEL_PULLS="$2"
            shift 2
            ;;
        --helm-repo)
            HELM_REPO="$2"
            shift 2
            ;;
        --local-charts)
            USE_LOCAL_CHARTS=true
            shift
            ;;
        --cp-chart)
            CP_CHART="$2"
            shift 2
            ;;
        --dp-chart)
            DP_CHART="$2"
            shift 2
            ;;
        --wp-chart)
            WP_CHART="$2"
            shift 2
            ;;
        --op-chart)
            OP_CHART="$2"
            shift 2
            ;;
        --extra-images)
            # Parse comma-separated images
            IFS=',' read -ra images_array <<< "$2"
            for img in "${images_array[@]}"; do
                # Trim whitespace
                img=$(echo "$img" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
                if [[ -n "$img" ]]; then
                    EXTRA_IMAGES+=("$img")
                fi
            done
            shift 2
            ;;
        --prerequisites)
            INCLUDE_PREREQUISITES=true
            shift
            ;;
        --cert-manager-version)
            CERT_MANAGER_VERSION="$2"
            shift 2
            ;;
        --eso-version)
            ESO_VERSION="$2"
            shift 2
            ;;
        --kgateway-version)
            KGATEWAY_VERSION="$2"
            shift 2
            ;;
        --openbao-version)
            OPENBAO_VERSION="$2"
            shift 2
            ;;
        --openbao-values)
            OPENBAO_VALUES="$2"
            shift 2
            ;;
        --thunder-version)
            THUNDER_VERSION="$2"
            shift 2
            ;;
        --thunder-values)
            THUNDER_VALUES="$2"
            shift 2
            ;;
        --registry-values)
            REGISTRY_VALUES="$2"
            shift 2
            ;;
        --logs-opensearch-version)
            LOGS_OPENSEARCH_VERSION="$2"
            shift 2
            ;;
        --traces-opensearch-version)
            TRACES_OPENSEARCH_VERSION="$2"
            shift 2
            ;;
        --metrics-prometheus-version)
            METRICS_PROMETHEUS_VERSION="$2"
            shift 2
            ;;
        --events-otel-version)
            EVENTS_OTEL_COLLECTOR_VERSION="$2"
            shift 2
            ;;
        --finops-opencost-version)
            FINOPS_OPENCOST_VERSION="$2"
            shift 2
            ;;
        --help|-h)
            usage
            exit 0
            ;;
        *)
            log_error "Unknown option: $1"
            usage
            exit 1
            ;;
    esac
done

# Validate required arguments
if [[ -z "$CLUSTER_NAME" ]]; then
    log_error "Cluster name is required"
    usage
    exit 1
fi

# Check if at least one plane is selected
if [[ "$INCLUDE_CONTROL_PLANE" == "false" ]] && \
   [[ "$INCLUDE_DATA_PLANE" == "false" ]] && \
   [[ "$INCLUDE_WORKFLOW_PLANE" == "false" ]] && \
   [[ "$INCLUDE_OBSERVABILITY_PLANE" == "false" ]] && \
   [[ "$INCLUDE_PREREQUISITES" == "false" ]]; then
    log_error "At least one plane must be selected"
    usage
    exit 1
fi

# --prerequisites needs a version for every chart it templates - an empty version
# would get word-split into the wrong helm flag (e.g. "--version --set ...") and
# fail silently inside get_helm_chart_images, so fail fast here instead.
if [[ "$INCLUDE_PREREQUISITES" == "true" ]]; then
    missing_versions=()
    [[ -z "$CERT_MANAGER_VERSION" ]] && missing_versions+=("--cert-manager-version")
    [[ -z "$ESO_VERSION" ]] && missing_versions+=("--eso-version")
    [[ -z "$KGATEWAY_VERSION" ]] && missing_versions+=("--kgateway-version")
    [[ -z "$OPENBAO_VERSION" ]] && missing_versions+=("--openbao-version")
    [[ -z "$THUNDER_VERSION" ]] && missing_versions+=("--thunder-version")

    if [[ ${#missing_versions[@]} -gt 0 ]]; then
        log_error "--prerequisites requires: ${missing_versions[*]}"
        usage
        exit 1
    fi
fi

# Same failure mode as above, for the observability community-module versions.
if [[ "$INCLUDE_OBSERVABILITY_PLANE" == "true" ]]; then
    missing_versions=()
    [[ -z "$LOGS_OPENSEARCH_VERSION" ]] && missing_versions+=("--logs-opensearch-version")
    [[ -z "$TRACES_OPENSEARCH_VERSION" ]] && missing_versions+=("--traces-opensearch-version")
    [[ -z "$METRICS_PROMETHEUS_VERSION" ]] && missing_versions+=("--metrics-prometheus-version")
    [[ -z "$EVENTS_OTEL_COLLECTOR_VERSION" ]] && missing_versions+=("--events-otel-version")
    [[ -z "$FINOPS_OPENCOST_VERSION" ]] && missing_versions+=("--finops-opencost-version")

    if [[ ${#missing_versions[@]} -gt 0 ]]; then
        log_error "--observability-plane requires: ${missing_versions[*]}"
        usage
        exit 1
    fi
fi

# Check if k3d cluster exists
if ! k3d cluster list 2>/dev/null | grep -q "^${CLUSTER_NAME} "; then
    log_error "k3d cluster '${CLUSTER_NAME}' not found"
    log_info "Available clusters:"
    k3d cluster list 2>/dev/null || echo "  (none)"
    exit 1
fi

log_info "Cluster: ${CLUSTER_NAME}"

# Resolve chart location based on flags
# Returns either local path or OCI URL
resolve_chart_location() {
    local chart_name="$1"
    local custom_chart="$2"

    # If custom chart is specified, use it directly
    if [[ -n "$custom_chart" ]]; then
        echo "$custom_chart"
        return 0
    fi

    # Use local charts if flag is set
    if [[ "$USE_LOCAL_CHARTS" == "true" ]]; then
        echo "${HELM_DIR}/${chart_name}"
        return 0
    fi

    # Default to OCI registry
    # Omit --version flag if empty to let Helm pull the latest version automatically
    if [[ -z "$OPENCHOREO_CHART_VERSION" ]]; then
        echo "${HELM_REPO}/${chart_name}"
    else
        echo "${HELM_REPO}/${chart_name} --version ${OPENCHOREO_CHART_VERSION}"
    fi
}

# Extract images from Helm chart templates
# Filters out CEL template expressions like ${workload.containers["main"].image}
# Supports both local paths and OCI chart URLs
# Any further arguments are passed to helm template as-is, for overrides the
# caller applies on the command line instead of through a values file.
get_helm_chart_images() {
    local chart_ref="$1"
    local values_file="$2"
    local release_name="$3"
    shift 3
    local extra_args=("$@")

    local helm_args=("template" "$release_name")

    # Handle chart reference (may include --version flag from resolve_chart_location)
    # shellcheck disable=SC2206
    helm_args+=($chart_ref)

    # Add values file if provided
    if [[ -n "$values_file" ]]; then
        if [[ ! -f "$values_file" ]]; then
            log_warning "Values file not found: $values_file" >&2
        else
            helm_args+=("--values" "$values_file")
        fi
    fi

    helm_args+=(${extra_args[@]+"${extra_args[@]}"})

    # For local filesystem charts, verify the chart directory exists.
    # chart_ref may be a local path, an OCI/http(s) URL, or a classic "repo/chart"
    # shorthand (e.g. "twuni/docker-registry") that resolves via a registered Helm repo
    # rather than a directory on disk - only absolute/relative paths need this check.
    local chart_path="${chart_ref%% *}"  # Get first word (path without --version flag)
    if [[ "$chart_path" == /* || "$chart_path" == .* ]]; then
        if [[ ! -d "$chart_path" ]]; then
            log_warning "Chart directory not found: $chart_path" >&2
            return 0
        fi
    fi

    # Extract images from rendered templates
    # Filter out CEL template expressions using grep -vE '^\$\{'
    local output
    local exit_code=0
    output=$(helm "${helm_args[@]}" 2>&1) || exit_code=$?

    if [[ $exit_code -ne 0 ]]; then
        log_warning "helm template failed for $chart_path:" >&2
        echo "$output" | head -5 >&2
        return 0
    fi

    echo "$output" | \
        grep -E '^\s+image:' | \
        sed 's/.*image: *//' | \
        sed 's/"//g' | \
        grep -vE '^\$\{' | \
        sort -u || true
}

# Get K3s base images (hardcoded - these depend on k3d/k3s version)
# IMPORTANT: When updating k3s version in install/k3d/*/config.yaml files,
# update these image versions to match the new k3s version.
# To find the correct versions, create a test cluster with the new k3s version:
#   k3d cluster create test --image rancher/k3s:vX.XX.X-k3sX
#   kubectl get pods -A -o jsonpath='{range .items[*]}{.spec.containers[*].image}{"\n"}{end}' | sort -u
#
# Current versions are for k3s v1.37.2-k3s1 (as configured in install/k3d configs)
get_k3s_images() {
    cat <<EOF
docker.io/rancher/klipper-helm:v0.13.3-build20261021
docker.io/rancher/klipper-lb:v0.4.17
docker.io/rancher/local-path-provisioner:v0.0.37
docker.io/rancher/mirrored-coredns-coredns:1.14.7
docker.io/rancher/mirrored-library-busybox:1.37.0
docker.io/rancher/mirrored-library-traefik:3.7.15
docker.io/rancher/mirrored-metrics-server:v0.9.0
docker.io/rancher/mirrored-pause:3.10.2
EOF
}

# Ensure a classic (non-OCI) Helm repo is registered and up to date.
# Needed for charts like twuni/docker-registry that aren't published via OCI.
ensure_classic_repo() {
    local repo_name="$1"
    local repo_url="$2"

    if ! helm repo list 2>/dev/null | grep -q "^${repo_name}"; then
        helm repo add "$repo_name" "$repo_url" >/dev/null 2>&1
    fi
    helm repo update "$repo_name" >/dev/null 2>&1
}

# Collect all images based on selected planes
collect_images() {
    local all_images=()

    # Always include K3s base images
    log_info "Collecting K3s base images..." >&2
    local k3s_images=()
    while IFS= read -r line; do
        k3s_images+=("$line")
    done < <(get_k3s_images)
    all_images+=("${k3s_images[@]}")

    # Control Plane images
    if [[ "$INCLUDE_CONTROL_PLANE" == "true" ]]; then
        log_info "Collecting Control Plane images..." >&2
        local cp_chart
        cp_chart=$(resolve_chart_location "openchoreo-control-plane" "$CP_CHART")
        local cp_images=()
        while IFS= read -r line; do
            cp_images+=("$line")
        done < <(get_helm_chart_images "$cp_chart" "${CP_VALUES}" "openchoreo-cp" \
            ${CP_SET_ARGS[@]+"${CP_SET_ARGS[@]}"})
        if [[ ${#cp_images[@]} -eq 0 ]]; then
            log_warning "No images found for Control Plane (helm template may have failed)" >&2
        fi
        all_images+=("${cp_images[@]}")
    fi

    # Data Plane images
    if [[ "$INCLUDE_DATA_PLANE" == "true" ]]; then
        log_info "Collecting Data Plane images..." >&2
        local dp_chart
        dp_chart=$(resolve_chart_location "openchoreo-data-plane" "$DP_CHART")
        local dp_images=()
        while IFS= read -r line; do
            dp_images+=("$line")
        done < <(get_helm_chart_images "$dp_chart" "${DP_VALUES}" "openchoreo-dp")
        if [[ ${#dp_images[@]} -eq 0 ]]; then
            log_warning "No images found for Data Plane (helm template may have failed)" >&2
        fi
        all_images+=("${dp_images[@]}")
    fi

    # Workflow Plane images
    if [[ "$INCLUDE_WORKFLOW_PLANE" == "true" ]]; then
        log_info "Collecting Workflow Plane images..." >&2
        local wp_chart
        wp_chart=$(resolve_chart_location "openchoreo-workflow-plane" "$WP_CHART")
        local wp_images=()
        while IFS= read -r line; do
            wp_images+=("$line")
        done < <(get_helm_chart_images "$wp_chart" "${WP_VALUES}" "openchoreo-wp")
        if [[ ${#wp_images[@]} -eq 0 ]]; then
            log_warning "No images found for Workflow Plane (helm template may have failed)" >&2
        fi
        all_images+=("${wp_images[@]}")

        # Container registry (twuni/docker-registry) is installed alongside the
        # Workflow Plane, so its image is only relevant here.
        log_info "Collecting container registry image..." >&2
        ensure_classic_repo "twuni" "https://twuni.github.io/docker-registry.helm"
        local registry_images=()
        while IFS= read -r line; do
            registry_images+=("$line")
        done < <(get_helm_chart_images "twuni/docker-registry" "${REGISTRY_VALUES}" "registry")
        if [[ ${#registry_images[@]} -eq 0 ]]; then
            log_warning "No images found for container registry (helm template may have failed)" >&2
        fi
        all_images+=("${registry_images[@]}")
    fi

    # Observability Plane images
    if [[ "$INCLUDE_OBSERVABILITY_PLANE" == "true" ]]; then
        log_info "Collecting Observability Plane images..." >&2
        local op_chart
        op_chart=$(resolve_chart_location "openchoreo-observability-plane" "$OP_CHART")
        local op_images=()
        while IFS= read -r line; do
            op_images+=("$line")
        done < <(get_helm_chart_images "$op_chart" "${OP_VALUES}" "openchoreo-op")
        if [[ ${#op_images[@]} -eq 0 ]]; then
            log_warning "No images found for Observability Plane (helm template may have failed)" >&2
        fi
        all_images+=("${op_images[@]}")

        # The OpenSearch/Prometheus/OTel-collector/OpenCost community modules are
        # installed alongside the Observability Plane, so they're only relevant here.
        log_info "Collecting observability module images..." >&2
        local modules_repo="${MODULES_HELM_REPO}"
        local module_charts=(
            "${modules_repo}/observability-logs-opensearch --version ${LOGS_OPENSEARCH_VERSION} --set openSearchSetup.openSearchSecretName=opensearch-admin-credentials --set adapter.openSearchSecretName=opensearch-admin-credentials --set fluent-bit.enabled=true --set fluentBitCustomizations.clusterInstance=${CLUSTER_NAME}|observability-logs-opensearch"
            "${modules_repo}/observability-tracing-opensearch --version ${TRACES_OPENSEARCH_VERSION} --set openSearch.enabled=false --set openSearchSetup.openSearchSecretName=opensearch-admin-credentials|observability-traces-opensearch"
            "${modules_repo}/observability-metrics-prometheus --version ${METRICS_PROMETHEUS_VERSION}|observability-metrics-prometheus"
            "${modules_repo}/observability-events-otel-collector --version ${EVENTS_OTEL_COLLECTOR_VERSION}|observability-events-kubernetes"
            "${modules_repo}/finops-opencost --version ${FINOPS_OPENCOST_VERSION}|finops-opencost"
        )
        local module_images=()
        local module_entry module_chart_ref module_release
        for module_entry in "${module_charts[@]}"; do
            IFS='|' read -r module_chart_ref module_release <<< "$module_entry"
            while IFS= read -r line; do
                module_images+=("$line")
            done < <(get_helm_chart_images "$module_chart_ref" "" "$module_release")
        done
        if [[ ${#module_images[@]} -eq 0 ]]; then
            log_warning "No images found for observability modules (helm template may have failed)" >&2
        fi
        all_images+=("${module_images[@]}")
    fi

    # Prerequisite images (cert-manager, External Secrets Operator, kgateway, OpenBao, Thunder).
    # These are installed unconditionally by the k3d/quick-start installers regardless of
    # which planes are selected, so they're preloaded whenever --prerequisites is passed.
    if [[ "$INCLUDE_PREREQUISITES" == "true" ]]; then
        log_info "Collecting prerequisite images (cert-manager, ESO, kgateway, OpenBao, Thunder)..." >&2

        local prereq_charts=(
            "oci://quay.io/jetstack/charts/cert-manager --version ${CERT_MANAGER_VERSION} --set crds.enabled=true|cert-manager|"
            "oci://ghcr.io/external-secrets/charts/external-secrets --version ${ESO_VERSION} --set installCRDs=true|external-secrets|"
            "oci://cr.kgateway.dev/kgateway-dev/charts/kgateway --version ${KGATEWAY_VERSION}|kgateway|"
            "oci://ghcr.io/openbao/charts/openbao --version ${OPENBAO_VERSION}|openbao|${OPENBAO_VALUES}"
            "oci://ghcr.io/thunder-id/helm-charts/thunderid --version ${THUNDER_VERSION}|thunder|${THUNDER_VALUES}"
        )

        local prereq_images=()
        local prereq_entry prereq_chart_ref prereq_release prereq_values
        for prereq_entry in "${prereq_charts[@]}"; do
            IFS='|' read -r prereq_chart_ref prereq_release prereq_values <<< "$prereq_entry"
            while IFS= read -r line; do
                prereq_images+=("$line")
            done < <(get_helm_chart_images "$prereq_chart_ref" "$prereq_values" "$prereq_release")
        done

        if [[ ${#prereq_images[@]} -eq 0 ]]; then
            log_warning "No images found for prerequisites (helm template may have failed)" >&2
        fi
        all_images+=("${prereq_images[@]}")
    fi

    # Extra images provided by user via --extra-images flag
    if [[ ${#EXTRA_IMAGES[@]} -gt 0 ]]; then
        log_info "Adding ${#EXTRA_IMAGES[@]} extra images..." >&2
        all_images+=("${EXTRA_IMAGES[@]}")
    fi

    # Remove duplicates and output
    printf '%s\n' "${all_images[@]}" | sort -u
}

# Pull docker images with parallel execution
pull_images() {
    local images=("$@")
    local total=${#images[@]}

    log_info "Pulling ${total} Docker images ..."

    # Check if tput is available for fancy display
    local use_fancy_display=false
    if command -v tput >/dev/null 2>&1; then
        use_fancy_display=true
        export TERM=${TERM:-xterm}
    fi

    # Temporary directory for storing process info
    local temp_dir
    temp_dir=$(mktemp -d)
    trap "rm -rf $temp_dir" RETURN

    # Function to pull a single image with timeout
    pull_image() {
        local image=$1
        local index=$2
        local max_timeout=300  # 300 seconds max per image
        local start_time
        start_time=$(date +%s)

        # Pull the image silently in background
        # Use --platform to pull the correct arch and avoid buildx cache issues
        docker pull --platform "$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')" "$image" &>/dev/null &
        local pull_pid=$!

        # Wait for pull to complete or timeout
        local elapsed=0
        while kill -0 "$pull_pid" 2>/dev/null; do
            sleep 1
            local current_time
            current_time=$(date +%s)
            elapsed=$((current_time - start_time))

            if [[ $elapsed -ge $max_timeout ]]; then
                # Timeout reached, kill the pull process
                kill -9 "$pull_pid" 2>/dev/null
                wait "$pull_pid" 2>/dev/null
                echo "124|$elapsed" > "$temp_dir/$index.result"  # 124 = timeout exit code
                return
            fi
        done

        # Pull completed, get exit code
        wait "$pull_pid" 2>/dev/null
        local exit_code=$?

        local end_time
        end_time=$(date +%s)
        local duration=$((end_time - start_time))

        # Store result
        echo "$exit_code|$duration" > "$temp_dir/$index.result"
    }

    # Arrays to track jobs
    declare -A running_jobs
    declare -A image_start_times
    local next_image_index=0
    local num_active_lines=0

    # Function to clear all temporary pulling lines and reprint them
    refresh_display() {
        if [ "$use_fancy_display" = true ]; then
            # Clear all active "Pulling" lines
            for ((i=0; i<num_active_lines; i++)); do
                tput cuu1  # Move up one line
                tput el    # Clear line
            done
        fi
        
        # Reprint current pulling status
        local count=0
        for job_id in "${!running_jobs[@]}"; do
            local img_index="${running_jobs[$job_id]}"
            local img="${images[$img_index]}"
            local start_time="${image_start_times[$img_index]}"
            local current_time
            current_time=$(date +%s)
            local elapsed=$((current_time - start_time))
            
            if [ "$use_fancy_display" = true ]; then
                echo "Pulling $img (${elapsed}s)"
            fi
            count=$((count + 1))
        done
        
        num_active_lines=$count
    }

    # Start the pulling process
    while [ $next_image_index -lt $total ] || [ ${#running_jobs[@]} -gt 0 ]; do
        # Check for completed jobs first
        for job_id in "${!running_jobs[@]}"; do
            if ! kill -0 "$job_id" 2>/dev/null; then
                # Job completed
                local img_index="${running_jobs[$job_id]}"
                local img="${images[$img_index]}"
                
                # Read result
                if [ -f "$temp_dir/$img_index.result" ]; then
                    local result
                    result=$(cat "$temp_dir/$img_index.result")
                    local exit_code
                    exit_code=$(echo "$result" | cut -d'|' -f1)
                    local duration
                    duration=$(echo "$result" | cut -d'|' -f2)
                    
                    if [ "$use_fancy_display" = true ]; then
                        # Clear all temporary pulling lines
                        for ((i=0; i<num_active_lines; i++)); do
                            tput cuu1
                            tput el
                        done
                    fi
                    
                    # Print the completed line
                    if [ "$exit_code" -eq 0 ]; then
                        echo -e "${GREEN}[OK]${RESET} $img (${duration}s)"
                    elif [ "$exit_code" -eq 124 ]; then
                        echo -e "${YELLOW}[TIMEOUT]${RESET} $img (timeout after ${duration}s, skipping)"
                    else
                        echo -e "${YELLOW}[FAILED]${RESET} $img (failed after ${duration}s)"
                    fi
                    
                    # Reset counter and reprint remaining pulling lines
                    num_active_lines=0
                fi
                
                # Remove from running jobs
                unset running_jobs[$job_id]
            fi
        done
        
        # Start new jobs if we have capacity and images remaining
        while [ ${#running_jobs[@]} -lt $PARALLEL_PULLS ] && [ $next_image_index -lt $total ]; do
            local image="${images[$next_image_index]}"
            
            # Start pull job
            pull_image "$image" "$next_image_index" &
            local pid=$!
            running_jobs[$pid]=$next_image_index
            image_start_times[$next_image_index]=$(date +%s)
            
            next_image_index=$((next_image_index + 1))
        done
        
        # Refresh the display with current pulling status
        refresh_display
        
        # Sleep for 1 second before next update
        sleep 1
    done

    if [ "$use_fancy_display" = true ]; then
        # Clear any remaining pulling lines
        for ((i=0; i<num_active_lines; i++)); do
            tput cuu1
            tput el
        done
    fi
}

# Import images to k3d cluster
import_images_to_k3d() {
    local images=("$@")
    local total=${#images[@]}
    local failed=0
    local success=0

    log_info "Importing ${total} images to k3d cluster '${CLUSTER_NAME}'..."

    # Get k3d node names and platform
    # Find all server nodes for this cluster using k3d node list
    local node_names=()
    while IFS= read -r line; do
        node_names+=("$line")
    done < <(k3d node list --no-headers | awk -v cluster="${CLUSTER_NAME}" '$2 == "server" && $3 == cluster {print $1}')

    if [[ ${#node_names[@]} -eq 0 ]]; then
        log_error "No k3d server nodes found for cluster '${CLUSTER_NAME}'"
        return 1
    fi

    log_info "Found ${#node_names[@]} k3d server node(s): ${node_names[*]}"

    local platform="linux/$(docker version --format '{{.Server.Arch}}')"

    # Temporary directory for storing results
    local temp_dir
    temp_dir=$(mktemp -d)
    trap "rm -rf $temp_dir" RETURN

    # Function to import a single image to a single node
    import_single_image_to_node() {
        local image=$1
        local index=$2
        local node=$3
        local temp_tar="${temp_dir}/image-${index}.tar"

        # Copy and import with platform flag (tar is already saved)
        docker cp "$temp_tar" "$node:/tmp/image-${index}.tar" >/dev/null 2>&1
        local cp_status=$?

        if [ $cp_status -eq 0 ]; then
            docker exec "$node" ctr -n k8s.io images import --platform "$platform" "/tmp/image-${index}.tar" >/dev/null 2>&1
            local import_status=$?

            docker exec "$node" rm "/tmp/image-${index}.tar" >/dev/null 2>&1 || true

            if [ $import_status -eq 0 ]; then
                return 0
            else
                return 1
            fi
        else
            return 2
        fi
    }

    # Function to import a single image to all nodes
    import_single_image() {
        local image=$1
        local index=$2
        local temp_tar="${temp_dir}/image-${index}.tar"

        # Save image once
        docker save "$image" -o "$temp_tar" >/dev/null 2>&1
        local save_status=$?

        if [ $save_status -eq 0 ]; then
            # Import to all nodes
            local all_nodes_success=0
            for node in "${node_names[@]}"; do
                import_single_image_to_node "$image" "$index" "$node"
                local node_status=$?

                if [ $node_status -ne 0 ]; then
                    all_nodes_success=$node_status
                    break
                fi
            done

            if [ $all_nodes_success -eq 0 ]; then
                echo "0" > "${temp_dir}/${index}.result"
            elif [ $all_nodes_success -eq 1 ]; then
                echo "1" > "${temp_dir}/${index}.result"
            else
                echo "2" > "${temp_dir}/${index}.result"
            fi
        else
            echo "3" > "${temp_dir}/${index}.result"
        fi

        rm -f "$temp_tar"
    }

    # Import images in parallel batches of 20
    local batch_size=20
    local next_index=0

    while [ $next_index -lt $total ]; do
        local pids=()
        local batch_start=$next_index

        # Start a batch of parallel imports
        for ((j=0; j<batch_size && next_index<total; j++)); do
            local image="${images[$next_index]}"
            import_single_image "$image" "$next_index" &
            pids+=($!)
            next_index=$((next_index + 1))
        done

        # Wait for this batch to complete
        for pid in "${pids[@]}"; do
            wait "$pid" 2>/dev/null || true
        done

        # Check results and print status
        for ((k=batch_start; k<next_index; k++)); do
            local image="${images[$k]}"
            if [ -f "${temp_dir}/${k}.result" ]; then
                local result
                result=$(cat "${temp_dir}/${k}.result")
                if [ "$result" -eq 0 ]; then
                    success=$((success + 1))
                    log_success "$image"
                elif [ "$result" -eq 1 ]; then
                    failed=$((failed + 1))
                    log_warning "$image (ctr import failed)"
                elif [ "$result" -eq 2 ]; then
                    failed=$((failed + 1))
                    log_warning "$image (docker cp failed)"
                else
                    failed=$((failed + 1))
                    log_warning "$image (docker save failed)"
                fi
            else
                failed=$((failed + 1))
                log_warning "$image (no result file)"
            fi
        done
    done

    if [[ $failed -gt 0 ]]; then
        log_warning "Imported $success/$total images ($failed failed)"
    else
        log_success "Successfully imported all $success images to cluster"
    fi
}

# Main execution
main() {
    log_info "Starting image preload for cluster '${CLUSTER_NAME}'"

    # Collect images
    local images=()
    while IFS= read -r line; do
        images+=("$line")
    done < <(collect_images)

    if [[ ${#images[@]} -eq 0 ]]; then
        log_error "No images found to preload"
        exit 1
    fi

    log_info "Found ${#images[@]} unique images to preload"

    # Pull images
    pull_images "${images[@]}"

    # Import to k3d
    import_images_to_k3d "${images[@]}"

    log_success "Image preload complete for cluster '${CLUSTER_NAME}'"
}

# Run main function
main
