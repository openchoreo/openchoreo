#!/usr/bin/env bash

# Helper functions for OpenRiti installation
# These functions provide idempotent operations for setting up OpenRiti

set -euo pipefail

# Source shared configuration
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/.config.sh"

# Guard: abort early if running as root
if [[ "$(id -u)" -eq 0 ]]; then
    echo -e "\033[0;31m[ERROR]\033[0m This script should not be run as root." >&2
    echo "" >&2
    echo "  You appear to be running as root (uid=0). This usually happens when" >&2
    echo "  entering the container via 'docker exec' without specifying the user." >&2
    echo "" >&2
    echo "  Please switch to the openriti user:" >&2
    echo "    su - openriti" >&2
    echo "" >&2
    echo "  Or re-enter the container correctly:" >&2
    echo "    docker exec -it -u openriti <container> bash -l" >&2
    echo "" >&2
    exit 1
fi

# Color codes for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
BLUE='\033[0;34m'
RESET='\033[0m'

# Version configuration
# OPENRITI_VERSION is used for image tags (default: latest)
# OPENRITI_CHART_VERSION is derived from OPENRITI_VERSION
OPENRITI_VERSION="${OPENRITI_VERSION:-latest}"

# Dev mode configuration
DEV_MODE="${DEV_MODE:-false}"
DEV_HELM_CHARTS_DIR="/helm"

# Control-plane values the portal-less path turns off. install_control_plane
# passes these to helm, and preload_images renders the chart with the same
# values so a --without-portal run does not pull images for a portal it will
# never install. Kept in one place so the two cannot drift.
PORTAL_DISABLED_VALUES=(
    "backstage.enabled=false"
    "eventForwarder.enabled=false"
)

# Logging functions
log_info() {
    echo -e "${BLUE}[INFO]${RESET} $1"
}

log_success() {
    echo -e "${GREEN}[SUCCESS]${RESET} $1"
}

log_warning() {
    echo -e "${YELLOW}[WARNING]${RESET} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${RESET} $1"
}

# Check if a command exists
command_exists() {
    command -v "$1" >/dev/null 2>&1
}

# Execute command with optional debug logging
# When DEBUG=true, logs the command before executing
run_command() {
    if [[ "${DEBUG:-false}" == "true" ]]; then
        log_info "Executing: $*"
    fi
    "$@"
}

# Function to derive chart version from image version
# This must be called AFTER OPENRITI_VERSION is set by the caller
# Sets:
#   OPENRITI_CHART_VERSION - the helm chart version to install
#   BACKSTAGE_VERSION - the backstage image tag (latest-dev for commit SHAs since backstage is in a separate repo)
derive_chart_version() {
    if [[ "$OPENRITI_VERSION" == "latest" ]]; then
        # Production latest: don't specify chart version (helm pulls latest)
        OPENRITI_CHART_VERSION=""
        BACKSTAGE_VERSION="$OPENRITI_VERSION"
    elif [[ "$OPENRITI_VERSION" == "latest-dev" ]]; then
        # Development builds: use special dev chart version
        OPENRITI_CHART_VERSION="0.0.0-latest-dev"
        BACKSTAGE_VERSION="$OPENRITI_VERSION"
    elif [[ "$OPENRITI_VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+ ]]; then
        # Release version with 'v' prefix: strip 'v' for chart version
        OPENRITI_CHART_VERSION="${OPENRITI_VERSION#v}"
        BACKSTAGE_VERSION="$OPENRITI_VERSION"
    elif [[ "$OPENRITI_VERSION" =~ ^[0-9a-f]{8}$ ]]; then
        # Commit SHA (8 hex chars): prefix with 0.0.0-
        OPENRITI_CHART_VERSION="0.0.0-${OPENRITI_VERSION}"
        # Backstage is in a separate repo with different commits, use latest-dev
        BACKSTAGE_VERSION="latest-dev"
    else
        # Assume it's already a valid chart version (e.g., "1.2.3")
        OPENRITI_CHART_VERSION="$OPENRITI_VERSION"
        BACKSTAGE_VERSION="$OPENRITI_VERSION"
    fi
}

# Check if k3d cluster exists
cluster_exists() {
    k3d cluster list 2>/dev/null | grep -q "^${CLUSTER_NAME} "
}

# Check if namespace exists
namespace_exists() {
    local namespace="$1"
    kubectl get namespace "$namespace" >/dev/null 2>&1
}

# Check if helm release exists
helm_release_exists() {
    local release="$1"
    local namespace="$2"
    helm list -n "$namespace" --short | grep -q "^${release}$"
}

# Existing clusters must be quiescent before any installer mutation.
require_drained_quick_start_cluster() {
    [[ "${OPENRITI_MAINTENANCE_WINDOW:-}" == "true" ]] || {
        log_error "existing cluster: pause all build submission sources, drain WorkflowRuns, then rerun with OPENRITI_MAINTENANCE_WINDOW=true; keep submissions paused until OAuth routing is verified (install/k3d/README.md)"
        return 1
    }
    local crd runs
    crd=$(kubectl get crd workflowruns.openriti.dev --ignore-not-found -o name) || {
        log_error "cannot check WorkflowRun CRD"; return 1;
    }
    if [[ -n "$crd" ]]; then
        runs=$(kubectl get workflowruns -A -o json) || {
            log_error "cannot list WorkflowRuns"; return 1;
        }
        printf '%s' "$runs" | jq -e '
          type == "object" and (.items | type) == "array" and
          all(.items[]; type == "object" and
            any(.status.conditions[]?; .type == "WorkflowCompleted" and .status == "True"))
        ' >/dev/null || {
            log_error "drain all nonterminal WorkflowRuns, including render-retrying runs, before rerunning the installer"
            return 1
        }
    fi
}

# Pin all kubectl and Helm operations without changing the user's current context.
select_quick_start_context() {
    # Use a private kubeconfig for both checks and every subsequent mutation.
    local target_config
    target_config=$(mktemp) || return 1
    if ! k3d kubeconfig get "$CLUSTER_NAME" > "$target_config"; then
        rm -f "$target_config"
        log_error "cannot determine target Kubernetes context"
        return 1
    fi
    QUICK_START_KUBECONFIG="$target_config"
    export KUBECONFIG="$target_config"
    local context
    context=$(kubectl config current-context) || return 1
    [[ "$context" == "k3d-${CLUSTER_NAME}" ]] || { log_error "unexpected target Kubernetes context"; return 1; }
}

# Create k3d cluster with specific configuration
create_k3d_cluster() {
    local clusters
    clusters=$(k3d cluster list -o json) || { log_error "cannot discover k3d clusters"; return 1; }
    local exists
    exists=$(printf '%s' "$clusters" | jq -er --arg name "$CLUSTER_NAME" '
      if type != "array" or any(.[]; type != "object" or (.name | type) != "string")
      then error("invalid cluster discovery response")
      else any(.[]; .name == $name) | tostring end') || return 1
    if [[ "$exists" == "true" ]]; then
        select_quick_start_context || return 1
        require_drained_quick_start_cluster || return 1
        log_warning "k3d cluster '$CLUSTER_NAME' already exists, skipping creation"
        return 0
    fi

    log_info "Creating k3d cluster '$CLUSTER_NAME'..."

    local k3d_config="${SCRIPT_DIR}/.k3d-config.yaml"

    if [[ ! -f "$k3d_config" ]]; then
        log_error "k3d config file not found at $k3d_config"
        log_error "Expected alongside install.sh in: $SCRIPT_DIR"
        return 1
    fi

    # With a registry override, also mirror cr.openriti.dev to it so images the
    # override does not reach (community modules, workflow templates) follow it
    if [[ -n "${OPENRITI_IMAGE_REGISTRY:-}" && "$OPENRITI_IMAGE_REGISTRY" != */* ]]; then
        local mirrored_config
        mirrored_config="$(mktemp)"
        awk -v reg="$OPENRITI_IMAGE_REGISTRY" '
            { print }
            /^    mirrors:$/ {
                print "      \"cr.openriti.dev\":"
                print "        endpoint:"
                print "          - https://" reg
            }
        ' "$k3d_config" > "$mirrored_config"
        k3d_config="$mirrored_config"
        log_info "Mirroring cr.openriti.dev to $OPENRITI_IMAGE_REGISTRY"
    fi

    # Detect if running in Colima and disable k3d's DNS fix if needed
    # The DNS fix replaces Docker's embedded DNS (127.0.0.11) with the gateway IP,
    # which causes DNS timeouts in Colima due to firewall/network isolation.
    # k3d v5.9.0+ auto-detects Colima, but we handle it explicitly for older versions.
    # See https://github.com/k3d-io/k3d/issues/1449
    local use_dns_fix=false
    if docker info --format '{{.Name}}' 2>/dev/null | grep -i "colima" >/dev/null; then
        log_info "Detected Colima runtime - disabling k3d DNS fix for compatibility"
        use_dns_fix=true
    fi

    local create_ok=false
    if [[ "$use_dns_fix" == "true" ]]; then
        K3D_FIX_DNS=0 run_command k3d cluster create "$CLUSTER_NAME" --config "$k3d_config" --wait && create_ok=true
    else
        run_command k3d cluster create "$CLUSTER_NAME" --config "$k3d_config" --wait && create_ok=true
    fi

    if [[ "$create_ok" == "true" ]]; then
        select_quick_start_context || return 1
        log_success "k3d cluster '$CLUSTER_NAME' created successfully"
    else
        log_error "Failed to create k3d cluster '$CLUSTER_NAME'"
        return 1
    fi
}

# Clear N lines from the terminal (used for updating status display)
_clear_terminal_lines() {
    local count="$1"
    local use_tput="$2"
    if [[ "$use_tput" == "true" && "$count" -gt 0 ]]; then
        local i
        for ((i = 0; i < count; i++)); do
            tput cuu1 2>/dev/null || true
            tput el 2>/dev/null || true
        done
    fi
}

# Monitor pod status in a namespace while helm is running
# Supports interactive mode where users can press 'v' to see detailed pod list
# Shows container readiness and detects blocking resources (LoadBalancers, Jobs, etc.)
monitor_pod_status_with_helm() {
    local namespace="$1"
    local helm_pid="$2"
    local start_time
    start_time=$(date +%s)

    # Check if tput is available for fancy display
    local use_fancy_display="false"
    if command -v tput >/dev/null 2>&1; then
        use_fancy_display="true"
        export TERM="${TERM:-xterm}"
    fi

    # Check if running in interactive terminal (both stdin and stdout must be terminals)
    local is_interactive="false"
    if [[ -t 0 && -t 1 ]]; then
        is_interactive="true"
    fi

    local show_details=0
    local lines_printed=0

    while true; do
        local current_time
        current_time=$(date +%s)
        local elapsed=$((current_time - start_time))

        # Get pod info with READY column (format: NAME READY STATUS RESTARTS AGE)
        local pod_info
        pod_info=$(kubectl get pods -n "$namespace" --no-headers 2>/dev/null) || pod_info=""

        # Clear previous output
        _clear_terminal_lines "$lines_printed" "$use_fancy_display"
        lines_printed=0

        if [[ -z "$pod_info" ]]; then
            # No pods yet
            if [[ "$is_interactive" == "true" ]]; then
                echo "Waiting for pods to be created... (${elapsed}s)"
            else
                echo "Waiting for pods to be created... (${elapsed}s)"
            fi
            lines_printed=1
        else
            local total=0
            local ready=0
            local pending=0

            # Count pods by analyzing READY column (e.g., "1/1", "0/1", "2/3")
            while IFS= read -r line; do
                total=$((total + 1))
                local ready_col status_col
                ready_col=$(echo "$line" | awk '{print $2}')
                status_col=$(echo "$line" | awk '{print $3}')

                # Check if all containers are ready (e.g., "1/1", "2/2")
                local ready_count total_count
                ready_count=$(echo "$ready_col" | cut -d'/' -f1)
                total_count=$(echo "$ready_col" | cut -d'/' -f2)

                if [[ "$ready_count" == "$total_count" && "$status_col" == "Running" ]]; then
                    ready=$((ready + 1))
                else
                    pending=$((pending + 1))
                fi
            done <<< "$pod_info"

            # Check for blocking resources when all pods are ready but helm is still waiting
            local blocking_info=""
            if [[ $pending -eq 0 && $ready -gt 0 ]]; then
                blocking_info=$(get_blocking_resources "$namespace") || blocking_info=""
            fi

            if [[ $show_details -eq 1 ]]; then
                # Detailed view with container readiness
                echo "Pods: $ready/$total Ready (${elapsed}s)"
                echo ""
                printf "  %-45s %-12s %-15s\n" "NAME" "READY" "STATUS"
                printf "  %-45s %-12s %-15s\n" "---------------------------------------------" "------------" "---------------"
                lines_printed=4

                while IFS= read -r line; do
                    local pod_name ready_col status_col
                    pod_name=$(echo "$line" | awk '{print $1}')
                    ready_col=$(echo "$line" | awk '{print $2}')
                    status_col=$(echo "$line" | awk '{print $3}')
                    printf "  %-45s %-12s %-15s\n" "$pod_name" "$ready_col" "$status_col"
                    lines_printed=$((lines_printed + 1))
                done <<< "$pod_info"

                # Show blocking resources if any
                if [[ -n "$blocking_info" ]]; then
                    echo ""
                    echo "Waiting on:"
                    lines_printed=$((lines_printed + 2))
                    while IFS= read -r block_line; do
                        if [[ -n "$block_line" ]]; then
                            echo "  $block_line"
                            lines_printed=$((lines_printed + 1))
                        fi
                    done <<< "$blocking_info"
                fi

                echo ""
                echo "Press 'x' to hide details."
                lines_printed=$((lines_printed + 2))
            else
                # Summary view
                local summary_msg="Pods: $ready/$total Ready (${elapsed}s)"
                local suffix=""

                if [[ -n "$blocking_info" ]]; then
                    suffix=" waiting on other resources..."
                fi

                if [[ "$is_interactive" == "true" ]]; then
                    echo "$summary_msg$suffix [Press 'v' for details]"
                else
                    echo "$summary_msg$suffix"
                fi
                lines_printed=1
            fi
        fi

        # Check if helm is still running - if not, stop monitoring
        if ! kill -0 "$helm_pid" 2>/dev/null; then
            # Helm has finished, clear the output and exit
            _clear_terminal_lines "$lines_printed" "$use_fancy_display"
            return 0
        fi

        # Handle input: interactive mode reads keys, non-interactive just sleeps
        if [[ "$is_interactive" == "true" ]]; then
            local key=""
            # Read single key with 1 second timeout
            if read -rsn1 -t 1 key 2>/dev/null; then
                case "$key" in
                    v|V)
                        show_details=1
                        ;;
                    x|X|q|Q)
                        show_details=0
                        ;;
                esac
            fi
        else
            # Non-interactive: just wait
            sleep 2
        fi
    done
}

# Get resources that might be blocking helm --wait completion
# Called when all pods are ready but helm is still waiting
get_blocking_resources() {
    local namespace="$1"
    local blocking=""

    # Check for pending Jobs
    local jobs
    jobs=$(kubectl get jobs -n "$namespace" --no-headers 2>/dev/null || echo "")
    if [[ -n "$jobs" ]]; then
        while IFS= read -r line; do
            local job_name completions
            job_name=$(echo "$line" | awk '{print $1}')
            completions=$(echo "$line" | awk '{print $2}')
            local complete_count total_count
            complete_count=$(echo "$completions" | cut -d'/' -f1)
            total_count=$(echo "$completions" | cut -d'/' -f2)
            if [[ "$complete_count" != "$total_count" ]]; then
                blocking+="Job: $job_name ($completions)"$'\n'
            fi
        done <<< "$jobs"
    fi

    # Check for LoadBalancer services without external IP
    local services
    services=$(kubectl get svc -n "$namespace" --no-headers 2>/dev/null | grep LoadBalancer || echo "")
    if [[ -n "$services" ]]; then
        while IFS= read -r line; do
            local svc_name external_ip
            svc_name=$(echo "$line" | awk '{print $1}')
            external_ip=$(echo "$line" | awk '{print $4}')
            if [[ "$external_ip" == "<pending>" || "$external_ip" == "<none>" ]]; then
                blocking+="Service (LoadBalancer): $svc_name (pending external IP)"$'\n'
            fi
        done <<< "$services"
    fi

    # Check for PVCs that are not bound
    local pvcs
    pvcs=$(kubectl get pvc -n "$namespace" --no-headers 2>/dev/null || echo "")
    if [[ -n "$pvcs" ]]; then
        while IFS= read -r line; do
            local pvc_name pvc_status
            pvc_name=$(echo "$line" | awk '{print $1}')
            pvc_status=$(echo "$line" | awk '{print $2}')
            if [[ "$pvc_status" != "Bound" ]]; then
                blocking+="PVC: $pvc_name ($pvc_status)"$'\n'
            fi
        done <<< "$pvcs"
    fi

    # Check for Deployments not fully available
    local deployments
    deployments=$(kubectl get deployments -n "$namespace" --no-headers 2>/dev/null || echo "")
    if [[ -n "$deployments" ]]; then
        while IFS= read -r line; do
            local dep_name ready_replicas
            dep_name=$(echo "$line" | awk '{print $1}')
            ready_replicas=$(echo "$line" | awk '{print $2}')
            local ready_count desired_count
            ready_count=$(echo "$ready_replicas" | cut -d'/' -f1)
            desired_count=$(echo "$ready_replicas" | cut -d'/' -f2)
            if [[ "$ready_count" != "$desired_count" ]]; then
                blocking+="Deployment: $dep_name ($ready_replicas ready)"$'\n'
            fi
        done <<< "$deployments"
    fi

    # Check for StatefulSets not fully ready
    local statefulsets
    statefulsets=$(kubectl get statefulsets -n "$namespace" --no-headers 2>/dev/null || echo "")
    if [[ -n "$statefulsets" ]]; then
        while IFS= read -r line; do
            local sts_name ready_replicas
            sts_name=$(echo "$line" | awk '{print $1}')
            ready_replicas=$(echo "$line" | awk '{print $2}')
            local ready_count desired_count
            ready_count=$(echo "$ready_replicas" | cut -d'/' -f1)
            desired_count=$(echo "$ready_replicas" | cut -d'/' -f2)
            if [[ "$ready_count" != "$desired_count" ]]; then
                blocking+="StatefulSet: $sts_name ($ready_replicas ready)"$'\n'
            fi
        done <<< "$statefulsets"
    fi

    # Remove trailing newline
    echo "${blocking%$'\n'}"
}

# Install or upgrade a helm chart with idempotency
# Uses 'helm upgrade --install' which is the standard way to achieve idempotent installs
install_helm_chart() {
    local release_name="$1"
    local chart_name="$2"
    local namespace="$3"
    local create_namespace="${4:-true}"
    local wait_flag="${5:-false}"
    local monitor_flag="${6:-false}"
    local timeout="${7:-1800}"
    shift 7
    local additional_args=("$@")

    # Determine chart reference based on dev mode and chart type
    # Third-party charts (containing "/") are used as-is (e.g., "twuni/docker-registry")
    # OpenRiti charts are prefixed with HELM_REPO (e.g., "openriti-control-plane")
    local chart_ref
    local is_third_party=false
    if [[ "$chart_name" == *"/"* ]]; then
        chart_ref="$chart_name"
        is_third_party=true
    elif [[ "$DEV_MODE" == "true" && -d "$DEV_HELM_CHARTS_DIR/$chart_name" ]]; then
        chart_ref="$DEV_HELM_CHARTS_DIR/$chart_name"
    else
        chart_ref="${HELM_REPO}/${chart_name}"
    fi

    log_info "Installing '$release_name' in namespace '$namespace'..."

    # Build helm upgrade --install command
    local helm_args=(
        "upgrade" "--install" "$release_name" "$chart_ref"
        "--namespace" "$namespace"
        "--timeout" "${timeout}s"
    )

    if [[ "$create_namespace" == "true" ]]; then
        helm_args+=("--create-namespace")
    fi

    # Add --wait flag when wait_flag is true so helm waits for resources
    # This allows us to monitor pod status while helm is waiting
    if [[ "$wait_flag" == "true" ]]; then
        helm_args+=("--wait")
    fi

    # Only add version for OpenRiti charts, not third-party charts
    if [[ -n "$OPENRITI_CHART_VERSION" && "$DEV_MODE" != "true" && "$is_third_party" != "true" ]]; then
        helm_args+=("--version" "$OPENRITI_CHART_VERSION")
    fi

    # Optional registry override for first-party images (e.g. ghcr.io)
    if [[ -n "${OPENRITI_IMAGE_REGISTRY:-}" && "$is_third_party" != "true" ]]; then
        helm_args+=("--set-string" "global.imageRegistry=$OPENRITI_IMAGE_REGISTRY")
    fi

    helm_args+=("${additional_args[@]}")

    # If monitor flag is requested, run helm in background and monitor pods in real-time
    if [[ "$monitor_flag" == "true" ]]; then
        # Create a temp file for helm output
        local temp_dir
        temp_dir=$(mktemp -d)
        local helm_output_file="$temp_dir/helm_output.txt"
        local helm_pid_file="$temp_dir/helm.pid"

        # Start helm in background
        if [[ "${DEBUG:-false}" == "true" ]]; then
            helm "${helm_args[@]}" > "$helm_output_file" 2>&1 &
        else
            helm "${helm_args[@]}" > "$helm_output_file" 2>&1 &
        fi
        local helm_pid=$!
        echo "$helm_pid" > "$helm_pid_file"

        # Monitor pods while helm is running
        monitor_pod_status_with_helm "$namespace" "$helm_pid"

        # Wait for helm to finish (should already be done since monitor stopped)
        wait "$helm_pid" 2>/dev/null
        local helm_exit_code=$?

        if [[ $helm_exit_code -eq 0 ]]; then
            log_success "Helm release '$release_name' installed/upgraded successfully"
        else
            log_error "Failed to install/upgrade Helm release '$release_name'"
            if [[ -f "$helm_output_file" ]]; then
                cat "$helm_output_file"
            fi
            log_warning "Please use 'kubectl get pods -n $namespace' to list pods, then use 'kubectl describe pod <pod-name> -n $namespace' on failing pods to investigate issues."
        fi

        # Clean up temp files after reading output
        rm -rf "$temp_dir"

        if [[ $helm_exit_code -ne 0 ]]; then
            return 1
        fi
    else
        # No monitor flag: run helm normally without monitoring
        local helm_output
        local helm_exit_code=0
        if [[ "${DEBUG:-false}" == "true" ]]; then
            helm "${helm_args[@]}"
            helm_exit_code=$?
        else
            helm_output=$(helm "${helm_args[@]}" 2>&1)
            helm_exit_code=$?
            if [[ $helm_exit_code -ne 0 ]]; then
                echo "$helm_output"
            fi
        fi

        if [[ $helm_exit_code -eq 0 ]]; then
            log_success "Helm release '$release_name' installed/upgraded successfully"
        else
            log_error "Failed to install/upgrade Helm release '$release_name'"
            return 1
        fi
    fi
}

# Install cert-manager (prerequisite for TLS certificate management)
install_cert_manager() {
    log_info "Installing cert-manager..."

    install_helm_chart "cert-manager" "$CERT_MANAGER_REPO/cert-manager" "cert-manager" "true" "true" "true" "300" \
        "--version" "$CERT_MANAGER_VERSION" \
        "--set" "crds.enabled=true"

    # Wait for cert-manager webhook to be ready
    log_info "Waiting for cert-manager webhook to be ready..."
    if kubectl wait --for=condition=available deployment/cert-manager-webhook \
        -n "cert-manager" --timeout=120s >/dev/null 2>&1; then
        log_success "cert-manager webhook is ready"
    else
        log_warning "cert-manager webhook readiness check timed out, but continuing..."
    fi
}

# Install External Secrets Operator (prerequisite for secret management)
install_eso() {
    log_info "Installing External Secrets Operator..."

    install_helm_chart "external-secrets" "$ESO_REPO/external-secrets" "external-secrets" "true" "true" "true" "300" \
        "--version" "${ESO_VERSION#v}" \
        "--set" "installCRDs=true"
}

install_gateway_crds() {
    log_info "Installing Gateway API CRDs..."
    kubectl apply --server-side \
        -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.5.1/standard-install.yaml >/dev/null
    log_success "Gateway API CRDs installed"
}

# Install kgateway CRDs and controller in both CP and DP namespaces
install_kgateway() {
    log_info "Installing kgateway ($KGATEWAY_VERSION)..."

    local chart_ref="oci://cr.kgateway.dev/kgateway-dev/charts"

    install_helm_chart "kgateway-crds" "$chart_ref/kgateway-crds" "$CONTROL_PLANE_NS" "true" "false" "false" "300" \
        "--version" "$KGATEWAY_VERSION"

    install_helm_chart "kgateway" "$chart_ref/kgateway" "$CONTROL_PLANE_NS" "true" "false" "false" "300" \
        "--version" "$KGATEWAY_VERSION"

    log_success "kgateway installed"
}

# Install ThunderID identity provider
install_thunder() {
    log_info "Installing ThunderID ($THUNDER_VERSION)..."

    local thunder_dir="$SCRIPT_DIR/../k3d/common"
    if [[ ! -f "$thunder_dir/values-thunder.yaml" ]]; then
        # Inside container
        thunder_dir="/home/openriti/install/k3d/common"
    fi

    # The portal's ThunderID application is a separate values file, layered only
    # when the portal is installed: the base seeds the shared users, groups and
    # the CLI/MCP clients, which a portal-less install still needs.
    local thunder_values=("--values" "$thunder_dir/values-thunder.yaml")
    if [[ "${ENABLE_PORTAL:-true}" == "true" ]]; then
        thunder_values+=("--values" "$thunder_dir/values-thunder-portal.yaml")
    fi

    install_helm_chart "thunder" "oci://ghcr.io/thunder-id/helm-charts/thunderid" "$THUNDER_NS" "true" "false" "true" "600" \
        "--version" "$THUNDER_VERSION" \
        "${thunder_values[@]}"

    log_success "ThunderID installed"
}

# Apply CoreDNS custom config for *.openriti.localhost resolution
apply_coredns_config() {
    log_info "Applying CoreDNS custom config..."

    local coredns_config="$SCRIPT_DIR/../k3d/common/coredns-custom.yaml"
    if [[ ! -f "$coredns_config" ]]; then
        coredns_config="/home/openriti/install/k3d/common/coredns-custom.yaml"
    fi

    kubectl apply -f "$coredns_config" >/dev/null
    log_success "CoreDNS config applied"
}

# Read CA cert from the cluster-gateway-ca ConfigMap in the control plane.
# Sets caller-scoped variable: ca_crt
read_cluster_gateway_ca() {
    if ! kubectl get configmap cluster-gateway-ca -n "$CONTROL_PLANE_NS" >/dev/null 2>&1; then
        log_error "ConfigMap 'cluster-gateway-ca' not found in namespace '$CONTROL_PLANE_NS'"
        return 1
    fi
    ca_crt=$(kubectl get configmap cluster-gateway-ca -n "$CONTROL_PLANE_NS" -o jsonpath='{.data.ca\.crt}')
    if [[ -z "$ca_crt" ]]; then
        log_error "ca.crt field is empty in ConfigMap 'cluster-gateway-ca'"
        return 1
    fi
}

# Copy cluster-gateway CA (public cert only) from control plane to data plane namespace
setup_data_plane_ca() {
    log_info "Setting up Data Plane CA..."

    if ! namespace_exists "$DATA_PLANE_NS"; then
        kubectl create namespace "$DATA_PLANE_NS" >/dev/null
    fi

    local ca_crt
    read_cluster_gateway_ca

    # Copy CA ConfigMap (public cert only, so the agent can verify the gateway server)
    kubectl create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$DATA_PLANE_NS" -o yaml --dry-run=client | kubectl apply --server-side -f - >/dev/null 2>&1 || {
        log_error "Failed to create cluster-gateway-ca ConfigMap in $DATA_PLANE_NS"
        return 1
    }

    log_success "Data Plane CA configured"
}

# Copy cluster-gateway CA (public cert only) from control plane to workflow plane namespace
setup_workflow_plane_ca() {
    log_info "Setting up Workflow Plane CA..."

    if ! namespace_exists "$WORKFLOW_PLANE_NS"; then
        kubectl create namespace "$WORKFLOW_PLANE_NS" >/dev/null
    fi

    local ca_crt
    read_cluster_gateway_ca

    # Copy CA ConfigMap (public cert only, so the agent can verify the gateway server)
    kubectl create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$WORKFLOW_PLANE_NS" -o yaml --dry-run=client | kubectl apply --server-side -f - >/dev/null 2>&1 || {
        log_error "Failed to create cluster-gateway-ca ConfigMap in $WORKFLOW_PLANE_NS"
        return 1
    }

    log_success "Workflow Plane CA configured"
}

# Install OpenBao and create ClusterSecretStore backed by Vault provider
install_openbao() {
    local openbao_ns="openbao"

    log_info "Installing OpenBao..."

    # values-openbao.yaml runs OpenBao in dev mode and, via its postStart hook,
    # configures Kubernetes auth for the ClusterSecretStore and seeds the platform
    # secrets that the ExternalSecrets sync into each plane. Shared with the k3d
    # installer (install/k3d/k3d-install.sh).
    local openbao_values="$SCRIPT_DIR/../k3d/common/values-openbao.yaml"
    if [[ ! -f "$openbao_values" ]]; then
        openbao_values="/home/openriti/install/k3d/common/values-openbao.yaml"
    fi

    install_helm_chart "openbao" "oci://ghcr.io/openbao/charts/openbao" "$openbao_ns" "true" "true" "true" "600" \
        "--version" "0.25.6" \
        "--values" "$openbao_values"

    log_info "Waiting for OpenBao to be ready..."
    if ! kubectl wait --namespace "$openbao_ns" \
        --for=condition=Ready pods \
        -l app.kubernetes.io/name=openbao,component=server \
        --timeout=300s >/dev/null 2>&1; then
        log_error "OpenBao pod failed to become ready"
        return 1
    fi

    # ServiceAccount for ESO
    kubectl apply --server-side -f - >/dev/null 2>&1 <<SAEOF
apiVersion: v1
kind: ServiceAccount
metadata:
  name: external-secrets-openbao
  namespace: ${openbao_ns}
SAEOF

    # ClusterSecretStore backed by OpenBao
    kubectl apply --server-side -f - >/dev/null 2>&1 <<CSSEOF
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata:
  name: default
spec:
  provider:
    vault:
      server: "http://openbao.${openbao_ns}.svc:8200"
      path: "secret"
      version: "v2"
      auth:
        kubernetes:
          mountPath: "kubernetes"
          role: "openriti-secret-writer-role"
          serviceAccountRef:
            name: "external-secrets-openbao"
            namespace: "${openbao_ns}"
CSSEOF

    log_success "OpenBao installed and ClusterSecretStore created"
}

# Extract cluster-agent CA and create ClusterDataPlane CR
create_dataplane_resource() {
    log_info "Creating ClusterDataPlane resource..."

    # Wait for cluster-agent-tls secret
    local max_attempts=60
    local attempt=0
    while ! kubectl get secret cluster-agent-tls -n "$DATA_PLANE_NS" >/dev/null 2>&1; do
        attempt=$((attempt + 1))
        if [[ $attempt -ge $max_attempts ]]; then
            log_warning "Timed out waiting for cluster-agent-tls secret"
            return 1
        fi
        sleep 2
    done

    local agent_ca
    agent_ca=$(kubectl get secret cluster-agent-tls -n "$DATA_PLANE_NS" -o jsonpath='{.data.ca\.crt}' | base64 -d)

    kubectl apply -f - >/dev/null <<DPEOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterDataPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$agent_ca" | sed 's/^/        /')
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
DPEOF

    log_success "ClusterDataPlane resource created"
}

# Extract cluster-agent CA and create ClusterWorkflowPlane CR
create_workflowplane_resource() {
    log_info "Creating Cluster Workflow Plane resource..."

    # Wait for cluster-agent-tls secret
    local max_attempts=60
    local attempt=0
    while ! kubectl get secret cluster-agent-tls -n "$WORKFLOW_PLANE_NS" >/dev/null 2>&1; do
        attempt=$((attempt + 1))
        if [[ $attempt -ge $max_attempts ]]; then
            log_warning "Timed out waiting for cluster-agent-tls secret in $WORKFLOW_PLANE_NS"
            return 1
        fi
        sleep 2
    done

    local agent_ca
    agent_ca=$(kubectl get secret cluster-agent-tls -n "$WORKFLOW_PLANE_NS" -o jsonpath='{.data.ca\.crt}' | base64 -d)

    kubectl apply -f - >/dev/null <<BPEOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterWorkflowPlane
metadata:
  name: default
  namespace: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$agent_ca" | sed 's/^/        /')
  secretStoreRef:
    name: default
BPEOF

    log_success "Cluster Workflow Plane resource created"
}

# Extract cluster-agent CA and create ClusterObservabilityPlane CR
create_observabilityplane_resource() {
    log_info "Creating ClusterObservabilityPlane resource..."

    # Wait for cluster-agent-tls secret
    local max_attempts=60
    local attempt=0
    while ! kubectl get secret cluster-agent-tls -n "$OBSERVABILITY_NS" >/dev/null 2>&1; do
        attempt=$((attempt + 1))
        if [[ $attempt -ge $max_attempts ]]; then
            log_warning "Timed out waiting for cluster-agent-tls secret in $OBSERVABILITY_NS"
            return 1
        fi
        sleep 2
    done

    local agent_ca
    agent_ca=$(kubectl get secret cluster-agent-tls -n "$OBSERVABILITY_NS" -o jsonpath='{.data.ca\.crt}' | base64 -d)

    kubectl apply -f - >/dev/null <<OPEOF
apiVersion: openriti.dev/v1alpha1
kind: ClusterObservabilityPlane
metadata:
  name: default
spec:
  planeID: default
  clusterAgent:
    clientCA:
      value: |
$(echo "$agent_ca" | sed 's/^/        /')
  observerURL: http://observer.openriti.localhost:11080
  secretStoreRef:
    name: default
OPEOF

    log_success "ClusterObservabilityPlane resource created"
}

# Create backstage ExternalSecret pulling credentials from the ClusterSecretStore
create_backstage_external_secret() {
    local namespace="$1"
    log_info "Creating backstage ExternalSecret..."

    kubectl apply --server-side -f - >/dev/null 2>&1 <<ESEOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: backstage-secrets
  namespace: ${namespace}
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: default
  target:
    name: backstage-secrets
  data:
    - secretKey: backend-secret
      remoteRef:
        key: backstage-backend-secret
        property: value
    - secretKey: client-secret
      remoteRef:
        key: backstage-client-secret
        property: value
    - secretKey: jenkins-api-key
      remoteRef:
        key: backstage-jenkins-api-key
        property: value
    - secretKey: github-actions-token
      remoteRef:
        key: backstage-github-actions-token
        property: value
    - secretKey: github-oauth-client-secret
      remoteRef:
        key: backstage-github-oauth-client-secret
        property: value
ESEOF

    if ! kubectl wait -n "$namespace" \
        --for=condition=Ready externalsecret/backstage-secrets --timeout=120s >/dev/null 2>&1; then
        log_error "backstage-secrets ExternalSecret did not sync in $namespace"
        return 1
    fi

    log_success "Backstage ExternalSecret created and synced"
}

# Install OpenRiti Control Plane
install_control_plane() {
    log_info "Installing OpenRiti Control Plane..."
    local audit_args=()
    if [[ "$ENABLE_OBSERVABILITY" == "true" ]]; then
        audit_args=(
            "--set" "openritiApi.config.audit.enabled=true"
            "--set" "openritiApi.config.audit.observabilityPlaneRef.kind=ClusterObservabilityPlane"
            "--set" "openritiApi.config.audit.observabilityPlaneRef.name=default"
        )
    fi
    local portal_args=()
    if [[ "${ENABLE_PORTAL:-true}" == "true" ]]; then
        portal_args=("--set-string" "backstage.image.tag=$BACKSTAGE_VERSION")
    else
        # The chart drops the portal's webhook endpoint already; skip the pod too.
        local cp_portal_value
        for cp_portal_value in "${PORTAL_DISABLED_VALUES[@]}"; do
            portal_args+=("--set" "$cp_portal_value")
        done
    fi
    # Disable --wait for control plane to avoid deadlock with webhook cert hooks
    # But keep monitoring enabled to track pod status
    install_helm_chart "openriti-control-plane" "openriti-control-plane" "$CONTROL_PLANE_NS" "true" "false" "true" "1800" \
        "--values" "$SCRIPT_DIR/.values-cp.yaml" \
        "--set-string" "controllerManager.image.tag=$OPENRITI_VERSION" \
        "--set-string" "openritiApi.image.tag=$OPENRITI_VERSION" \
        ${portal_args[@]+"${portal_args[@]}"} \
        ${audit_args[@]+"${audit_args[@]}"}

    # Wait for cluster-gateway to be ready (required for agent connections)
    log_info "Waiting for cluster-gateway to be ready..."
    if kubectl wait --for=condition=available deployment/cluster-gateway \
        -n "$CONTROL_PLANE_NS" --timeout=120s >/dev/null 2>&1; then
        log_success "Cluster gateway is ready"
    else
        log_warning "Cluster gateway readiness check timed out, but continuing..."
    fi
}

# Extract the cluster-gateway CA certificate from the cert-manager Secret
# and populate the ConfigMap that controller-manager and cluster-agents use
# to verify the gateway server.
extract_cluster_gateway_ca() {
    log_info "Extracting cluster-gateway CA certificate..."

    # Wait for cert-manager to issue the cluster-gateway CA certificate
    if kubectl wait -n "$CONTROL_PLANE_NS" \
        --for=condition=Ready certificate/cluster-gateway-ca --timeout=120s >/dev/null 2>&1; then
        log_success "cluster-gateway-ca certificate is ready"
    else
        log_error "Timed out waiting for cluster-gateway-ca certificate"
        return 1
    fi

    # Extract the public CA cert into the ConfigMap
    local ca_crt_b64
    ca_crt_b64=$(kubectl get secret cluster-gateway-ca -n "$CONTROL_PLANE_NS" \
        -o jsonpath='{.data.ca\.crt}')
    if [[ -z "$ca_crt_b64" ]]; then
        log_error "ca.crt field is empty in secret 'cluster-gateway-ca'"
        return 1
    fi

    local ca_crt
    ca_crt=$(echo "$ca_crt_b64" | base64 -d) || {
        log_error "Failed to decode cluster-gateway CA certificate"
        return 1
    }

    kubectl create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$CONTROL_PLANE_NS" \
        --dry-run=client -o yaml | kubectl apply -f - >/dev/null 2>&1 || {
        log_error "Failed to create cluster-gateway-ca ConfigMap"
        return 1
    }

    log_success "cluster-gateway-ca ConfigMap populated"
}

# Install OpenRiti Data Plane
install_data_plane() {
    log_info "Installing OpenRiti Data Plane..."
    install_helm_chart "openriti-data-plane" "openriti-data-plane" "$DATA_PLANE_NS" "true" "true" "true" "1800" \
        "--values" "$SCRIPT_DIR/.values-dp.yaml"
}

# Configure the dataplane and workflowplane with observabilityplane reference
configure_observabilityplane_reference() {
    log_info "Configuring OpenRiti Data Plane with observabilityplane reference..."
    kubectl patch clusterdataplane default --type merge -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}' >/dev/null
    if [[ "$ENABLE_WORKFLOW_PLANE" == "true" ]]; then
        log_info "Configuring OpenRiti Cluster Workflow Plane with observabilityplane reference..."
        kubectl patch clusterworkflowplane default --type merge -p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}' >/dev/null
    fi
}

# Install Container Registry (required for Workflow Plane)
install_registry() {
    log_info "Installing Container Registry..."

    # Add twuni helm repo if not present
    if ! helm repo list 2>/dev/null | grep -q "twuni"; then
        helm repo add twuni https://twuni.github.io/docker-registry.helm
    fi
    helm repo update twuni

    install_helm_chart "registry" "twuni/docker-registry" "$WORKFLOW_PLANE_NS" "true" "true" "true" "300" \
        "--values" "$SCRIPT_DIR/.values-registry.yaml"
}

# Install OpenRiti Cluster Workflow Plane (optional)
install_workflow_plane() {
    log_info "Installing OpenRiti Cluster Workflow Plane..."
    install_helm_chart "openriti-workflow-plane" "openriti-workflow-plane" "$WORKFLOW_PLANE_NS" "true" "true" "true" "1800" \
        "--values" "$SCRIPT_DIR/.values-wp.yaml"
}

# Copy cluster-gateway CA (public cert only) from control plane to observability plane namespace
setup_observability_plane_ca() {
    log_info "Setting up Observability Plane CA..."

    if ! namespace_exists "$OBSERVABILITY_NS"; then
        kubectl create namespace "$OBSERVABILITY_NS" >/dev/null
    fi

    local ca_crt
    read_cluster_gateway_ca

    # Copy CA ConfigMap (public cert only, so the agent can verify the gateway server)
    kubectl create configmap cluster-gateway-ca \
        --from-literal=ca.crt="$ca_crt" \
        -n "$OBSERVABILITY_NS" -o yaml --dry-run=client | kubectl apply --server-side -f - >/dev/null 2>&1 || {
        log_error "Failed to create cluster-gateway-ca ConfigMap in $OBSERVABILITY_NS"
        return 1
    }

    log_success "Observability Plane CA configured"
}

# Create observability-plane ExternalSecrets pulling credentials from the ClusterSecretStore
create_observability_external_secrets() {
    local namespace="$1"
    log_info "Creating observability plane ExternalSecrets..."

    kubectl apply --server-side -f - >/dev/null 2>&1 <<ESEOF
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-admin-credentials
  namespace: ${namespace}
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
# Users of the OpenSearch tracing module, apart from the admin credentials: the read-only user raw trace queries run as
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: opensearch-traces-users
  namespace: ${namespace}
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
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: observer-secret
  namespace: ${namespace}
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
ESEOF

    if ! kubectl wait -n "$namespace" \
        --for=condition=Ready externalsecret/opensearch-admin-credentials \
        externalsecret/opensearch-traces-users externalsecret/observer-secret --timeout=120s >/dev/null 2>&1; then
        log_error "observability ExternalSecrets did not sync in $namespace"
        return 1
    fi

    log_success "Observability plane ExternalSecrets created and synced"
}

# Install OpenRiti Observability Plane (optional)
install_observability_plane() {
    log_info "Installing OpenRiti Observability Plane..."

    # Generate machine-id for fluent-bit
    log_info "Generating machine-id for observability..."
    docker exec "k3d-${CLUSTER_NAME}-server-0" sh -c "cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"

    install_helm_chart "openriti-observability-plane" "openriti-observability-plane" "$OBSERVABILITY_NS" "true" "true" "true" "1800" \
        "--values" "$SCRIPT_DIR/.values-op.yaml" \
        "--set-string" "observer.image.tag=$OPENRITI_VERSION" \
        "--set" "observer.audit.enabled=true"

    # Install logs and metrics observability modules
    # See https://github.com/openriti-platform/community-modules for more details
    local modules_repo="$MODULES_HELM_REPO"

    log_info "Installing observability modules..."

    install_helm_chart "observability-logs-opensearch" "$modules_repo/observability-logs-opensearch" "$OBSERVABILITY_NS" "true" "true" "true" "600" \
        "--version" "$LOGS_OPENSEARCH_VERSION" \
        "--set" "openSearchSetup.openSearchSecretName=opensearch-admin-credentials" \
        "--set" "adapter.openSearchSecretName=opensearch-admin-credentials" \
        "--set" "auditLogs.enabled=true" \
        "--set" "fluentBitCustomizations.clusterInstance=$CLUSTER_NAME"

    install_helm_chart "observability-traces-opensearch" "$modules_repo/observability-tracing-opensearch" "$OBSERVABILITY_NS" "true" "true" "true" "600" \
        "--version" "$TRACES_OPENSEARCH_VERSION" \
        "--set" "openSearch.enabled=false" \
        "--set" "openSearchSetup.openSearchSecretName=opensearch-admin-credentials"

    install_helm_chart "observability-metrics-prometheus" "$modules_repo/observability-metrics-prometheus" "$OBSERVABILITY_NS" "true" "true" "true" "600" \
        "--version" "$METRICS_PROMETHEUS_VERSION"

    install_helm_chart "finops-opencost" "$modules_repo/finops-opencost" "$OBSERVABILITY_NS" "true" "true" "true" "600" \
        "--version" "$FINOPS_OPENCOST_VERSION"

    # The prometheus-operator, not Helm, creates the metrics module's StatefulSets,
    # pods and PVCs from the custom resources the chart applies, so install_helm_chart's
    # --wait returns successfully long before those workloads exist. The module
    # persists Prometheus and Alertmanager data on PVCs, so a volume that never binds
    # (no default StorageClass, or an exhausted one) would otherwise pass as a clean
    # install and only surface later as missing metrics.
    local sts i
    for sts in prometheus-openriti-observability alertmanager-openriti-observability; do
        for i in $(seq 1 30); do
            kubectl get statefulset "$sts" -n "$OBSERVABILITY_NS" >/dev/null 2>&1 && break
            if [ "$i" -eq 30 ]; then
                log_error "StatefulSet $sts was not created in $OBSERVABILITY_NS within 60s"
                return 1
            fi
            sleep 2
        done
        if ! kubectl rollout status "statefulset/$sts" -n "$OBSERVABILITY_NS" --timeout=5m; then
            log_error "StatefulSet $sts did not become ready. Check for unbound PersistentVolumeClaims: kubectl get pvc -n $OBSERVABILITY_NS"
            return 1
        fi
    done

    # Enable Kubernetes events collection
    log_info "Enabling Kubernetes events collection..."
    local events_values_file
    events_values_file=$(mktemp)
    cat > "$events_values_file" <<'EOF'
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
    install_helm_chart "observability-events-kubernetes" "$modules_repo/observability-events-otel-collector" "$OBSERVABILITY_NS" "true" "true" "true" "600" \
        "--version" "$EVENTS_OTEL_COLLECTOR_VERSION" \
        "-f" "$events_values_file"
    rm -f "$events_values_file"
}

# Apply ClusterWorkflowTemplates required by the workflow plane
install_workflow_templates() {
    log_info "Installing ClusterWorkflowTemplates..."

    local templates_dir="${SCRIPT_DIR}/../samples/getting-started"
    if [[ ! -d "$templates_dir" ]]; then
        templates_dir="/home/openriti/samples/getting-started"
    fi

    if [[ ! -d "$templates_dir" ]]; then
        log_error "Workflow templates directory not found at $templates_dir"
        return 1
    fi

    local checkout_yaml="$templates_dir/workflow-templates/checkout-source.yaml"
    local bulk_yaml="$templates_dir/workflow-templates.yaml"
    local publish_yaml="$templates_dir/workflow-templates/publish-image-k3d.yaml"
    local generate_workload_yaml="$templates_dir/workflow-templates/generate-workload-k3d.yaml"
    for f in "$checkout_yaml" "$bulk_yaml" "$publish_yaml" "$generate_workload_yaml"; do
        if [[ ! -f "$f" ]]; then
            log_error "Required workflow template not found: $f"
            return 1
        fi
    done

    # checkout-source and publish-image are applied separately so users can
    # replace them with their own git auth or container registry setup.
    kubectl apply -f "$checkout_yaml" >/dev/null
    kubectl apply -f "$bulk_yaml" >/dev/null
    kubectl apply -f "$publish_yaml" >/dev/null
    kubectl apply -f "$generate_workload_yaml" >/dev/null

    log_success "ClusterWorkflowTemplates installed"
}

# Install default OpenRiti resources (Project, Environments, ComponentTypes, etc.)
install_default_resources() {
    log_info "Installing default OpenRiti resources..."

    local resources_file="${SCRIPT_DIR}/../samples/getting-started/all.yaml"

    if [[ ! -f "$resources_file" ]]; then
        # Try alternative path inside container
        resources_file="/home/openriti/samples/getting-started/all.yaml"
    fi

    if [[ ! -f "$resources_file" ]]; then
        log_error "Default resources file not found"
        return 1
    fi

    # Wait for CRDs to be available
    log_info "Waiting for OpenRiti CRDs to be ready..."
    local max_attempts=30
    local attempt=0
    while ! kubectl get crd projects.openriti.dev >/dev/null 2>&1; do
        attempt=$((attempt + 1))
        if [[ $attempt -ge $max_attempts ]]; then
            log_error "Timed out waiting for CRDs"
            return 1
        fi
        sleep 2
    done

    local apply_attempts=3
    local apply_attempt=0
    while [[ $apply_attempt -lt $apply_attempts ]]; do
        apply_attempt=$((apply_attempt + 1))
        local apply_output
        if apply_output=$(kubectl apply -f "$resources_file" 2>&1); then
            local builder wf_json patch
            for builder in dockerfile-builder ballerina-buildpack-builder gcp-buildpacks-builder paketo-buildpacks-builder; do
                if ! wf_json=$(kubectl get clusterworkflow "$builder" -o json); then
                    log_error "Failed to fetch ClusterWorkflow $builder for OAuth configuration"
                    return 1
                fi
                if ! patch=$(printf '%s' "$wf_json" | jq -ces \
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
                '); then
                    log_error "Failed to build workload-publisher OAuth JSON Patch for $builder"
                    return 1
                fi
                if ! kubectl patch clusterworkflow "$builder" --type=json -p "$patch"; then
                    log_error "Failed to patch workload-publisher OAuth routing for $builder"
                    return 1
                fi
            done
            log_success "Default resources installed"
            return 0
        fi
        if [[ $apply_attempt -lt $apply_attempts ]]; then
            log_info "Retrying resource apply (attempt $((apply_attempt + 1))/$apply_attempts)..."
            sleep 5
        fi
    done

    log_warning "Failed to install default resources after $apply_attempts attempts:"
    echo "$apply_output"
    log_error "Fix the underlying failure and rerun the complete installer with the same options and OPENRITI_MAINTENANCE_WINDOW=true. Keep all submission sources paused through recovery. Verify OAuth URL and Host values in all four default builders, endpoint reachability, Host routing and TLS trust before resuming submissions."
    return 1
}

# Label the default namespace as a control plane namespace
label_default_namespace() {
    log_info "Labeling default namespace..."

    if kubectl label namespace default openriti.dev/control-plane=true --overwrite >/dev/null 2>&1; then
        log_success "Default namespace labeled successfully"
    else
        log_warning "Failed to label default namespace"
        return 1
    fi
}

# Print installation configuration
print_installation_config() {
    log_info "Configuration:"
    log_info "  Cluster Name: $CLUSTER_NAME"
    if [[ "$DEV_MODE" == "true" ]]; then
        log_info "  Mode: DEV (using local images and helm charts)"
    else
        log_info "  Image version: $OPENRITI_VERSION"
        log_info "  Chart version: ${OPENRITI_CHART_VERSION:-<latest from registry>}"
    fi
    log_info "  Enable Workflow Plane: ${ENABLE_WORKFLOW_PLANE:-false}"
    log_info "  Enable Observability: ${ENABLE_OBSERVABILITY:-false}"
    if [[ "${SKIP_RESOURCE_CHECK:-false}" == "true" ]]; then
        log_warning "  Resource Check: DISABLED (--skip-resource-check flag provided)"
    fi
}

# Check system resources (CPU, Memory, Disk)
# Calculates requirements based on enabled planes and validates system has sufficient resources
check_system_resources() {
    # Skip resource check if explicitly disabled
    if [[ "${SKIP_RESOURCE_CHECK:-false}" == "true" ]]; then
        log_warning "System resource validation skipped (--skip-resource-check flag provided)"
        return 0
    fi

    log_info "Checking system resources..."

    # Get system resource information
    local cpus
    local memory_gb
    local disk_gb

    # Detect OS and get CPU count (only needed for Linux containers)
    case "$(uname -s)" in
        Linux)
            # Linux: use /proc/cpuinfo and /proc/meminfo
            cpus=$(grep -c ^processor /proc/cpuinfo 2>/dev/null || echo "0")
            memory_gb=$(grep MemTotal /proc/meminfo 2>/dev/null | awk '{print int($2/1024/1024)}' || echo "0")
            ;;
        *)
            log_warning "System resource check is only supported on Linux containers"
            return 0
            ;;
    esac

    local disk_available_kb
    disk_available_kb=$(df "$SCRIPT_DIR" 2>/dev/null | tail -1 | awk '{print $4}' || echo "0")
    disk_gb=$((disk_available_kb / 1024 / 1024))

    # Calculate required resources based on actual measured usage:
    # - k3s kubernetes control plane: ~1.5GB baseline
    # - Control Plane pods: ~350MB (controller, api, ui, thunder)
    # - Data Plane pods: ~200MB (envoy-gateway, gateway)
    # - Workflow Plane pods: ~70MB steady + ~500MB during builds (argo, registry)
    # - Observability pods: ~1GB (OpenSearch is memory intensive)
    #
    # Base requirements (Control + Data Planes)
    local required_cpus_min=1
    local required_cpus_rec=2
    local required_memory_min=2
    local required_memory_rec=3
    local required_disk=10

    # Add workflow plane requirements
    # Build plane adds ~70MB steady state but needs headroom for concurrent builds
    if [[ "$ENABLE_WORKFLOW_PLANE" == "true" ]]; then
        required_cpus_min=$((required_cpus_min + 1))
        required_cpus_rec=$((required_cpus_rec + 1))
        required_memory_min=$((required_memory_min + 1))
        required_memory_rec=$((required_memory_rec + 1))
        required_disk=$((required_disk + 5))
    fi

    # Add observability plane requirements
    # OpenSearch requires significant memory for indexing and queries
    if [[ "$ENABLE_OBSERVABILITY" == "true" ]]; then
        required_cpus_min=$((required_cpus_min + 1))
        required_cpus_rec=$((required_cpus_rec + 1))
        required_memory_min=$((required_memory_min + 1))
        required_memory_rec=$((required_memory_rec + 2))
        required_disk=$((required_disk + 10))
    fi

    # Display current system resources
    log_info "System Resources:"
    echo "  CPU Cores: $cpus"
    echo "  Memory: ${memory_gb}GB"
    echo "  Available Disk Space (home): ${disk_gb}GB"

    # Display required resources
    log_info "Required Resources:"
    local config_desc="Base (Control + Data Planes)"
    if [[ "$ENABLE_OBSERVABILITY" == "true" && "$ENABLE_WORKFLOW_PLANE" == "true" ]]; then
        config_desc="Base + Observability + Workflow Planes"
    elif [[ "$ENABLE_OBSERVABILITY" == "true" ]]; then
        config_desc="Base + Observability Plane"
    elif [[ "$ENABLE_WORKFLOW_PLANE" == "true" ]]; then
        config_desc="Base + Workflow Plane"
    fi
    echo "  Configuration: $config_desc"
    echo "  Minimum: ${required_cpus_min} vCPUs, ${required_memory_min}GB RAM, ${required_disk}GB Disk"
    echo "  Recommended: ${required_cpus_rec} vCPUs, ${required_memory_rec}GB RAM, ${required_disk}GB Disk"

    local has_errors=false
    local has_warnings=false

    # Check CPU
    if [[ $cpus -lt $required_cpus_min ]]; then
        log_error "Insufficient CPU: have $cpus vCPUs, minimum required is $required_cpus_min vCPUs"
        has_errors=true
    elif [[ $cpus -lt $required_cpus_rec ]]; then
        log_warning "CPU below recommended: have $cpus vCPUs, recommended is $required_cpus_rec vCPUs"
        has_warnings=true
    fi

    # Check Memory
    if [[ $memory_gb -lt $required_memory_min ]]; then
        log_error "Insufficient Memory: you have ${memory_gb}GB allocated to the container runtime; the minimum required is ${required_memory_min}GB"
        has_errors=true
    elif [[ $memory_gb -lt $required_memory_rec ]]; then
        log_warning "Memory below recommended: you have ${memory_gb}GB allocated to the container runtime; the recommended is ${required_memory_rec}GB"
        has_warnings=true
    fi

    # Check Disk Space
    if [[ $disk_gb -lt $required_disk ]]; then
        log_error "Insufficient Disk Space: have ${disk_gb}GB available, minimum required is ${required_disk}GB"
        has_errors=true
    fi

    if [[ "$has_errors" == "true" ]]; then
        log_error "System resources do not meet minimum requirements"
        log_error "Please increase the resource allocations in your container runtime (Docker Desktop, Colima, Rancher Desktop, etc.) and re-run this command."
        return 1
    fi

    if [[ "$has_warnings" == "true" ]]; then
        log_warning "System resources are below recommended levels - installation may be slow or experience issues"
    else
        log_success "System resources meet requirements"
    fi

    return 0
}

# Verify prerequisites
verify_prerequisites() {
    log_info "Verifying prerequisites..."

    local missing_tools=()

    if ! command_exists k3d; then
        missing_tools+=("k3d")
    fi

    if ! command_exists kubectl; then
        missing_tools+=("kubectl")
    fi

    if ! command_exists jq; then
        missing_tools+=("jq")
    fi

    if ! command_exists helm; then
        missing_tools+=("helm")
    fi

    if ! command_exists docker; then
        missing_tools+=("docker")
    fi

    if [[ ${#missing_tools[@]} -gt 0 ]]; then
        log_error "Missing required tools: ${missing_tools[*]}"
        return 1
    fi

    if ! docker info >/dev/null 2>&1; then
        log_error "Docker daemon is not reachable"
        log_error "Make sure Docker is running and /var/run/docker.sock is mounted into this container"
        return 1
    fi

    log_success "All prerequisites verified"

    # Check system resources
    if ! check_system_resources; then
        return 1
    fi
}


# =================================================================
# Docker image preloading function
# =================================================================

# Preload images to k3d using the .preload-images.sh script
preload_images() {
    local preload_script="${SCRIPT_DIR}/.preload-images.sh"

    if [[ ! -f "$preload_script" ]]; then
        log_warning "Image preload script not found at $preload_script"
        log_warning "Skipping image preloading - deployments may be slower"
        return 0
    fi

    log_info "Preloading Docker images for faster deployments..."

    # Resolve values files for prerequisites installed outside the CP/DP/WP/OP charts
    # (mirrors the fallback paths used by install_thunder/install_openbao)
    local thunder_values="$SCRIPT_DIR/../k3d/common/values-thunder.yaml"
    if [[ ! -f "$thunder_values" ]]; then
        thunder_values="/home/openriti/install/k3d/common/values-thunder.yaml"
    fi
    local openbao_values="$SCRIPT_DIR/../k3d/common/values-openbao.yaml"
    if [[ ! -f "$openbao_values" ]]; then
        openbao_values="/home/openriti/install/k3d/common/values-openbao.yaml"
    fi

    # Build arguments for preload script
    local preload_args=(
        "--cluster" "$CLUSTER_NAME"
        "--control-plane"
        "--cp-values" "${SCRIPT_DIR}/.values-cp.yaml"
        "--data-plane"
        "--dp-values" "${SCRIPT_DIR}/.values-dp.yaml"
        # Prerequisites (cert-manager, ESO, kgateway, OpenBao, Thunder) are installed
        # unconditionally in install.sh, so they're preloaded on every run too.
        "--prerequisites"
        "--cert-manager-version" "$CERT_MANAGER_VERSION"
        "--eso-version" "${ESO_VERSION#v}"
        "--kgateway-version" "$KGATEWAY_VERSION"
        # OpenBao's version is hardcoded inline in install_openbao (no shared variable yet)
        "--openbao-version" "0.25.6"
        "--openbao-values" "$openbao_values"
        "--thunder-version" "$THUNDER_VERSION"
        "--thunder-values" "$thunder_values"
    )

    # Render the control plane the way install_control_plane will install it, so
    # the portal's images are not pulled on a --without-portal run.
    if [[ "${ENABLE_PORTAL:-true}" != "true" ]]; then
        local preload_portal_value
        for preload_portal_value in "${PORTAL_DISABLED_VALUES[@]}"; do
            preload_args+=("--cp-set" "$preload_portal_value")
        done
    fi

    # Use local charts when in dev mode
    if [[ "$DEV_MODE" == "true" ]]; then
        preload_args+=("--local-charts")
        log_info "Using local Helm charts (DEV_MODE enabled)"
    fi

    # Add --version flag only if OPENRITI_CHART_VERSION is not empty
    # Skip version in dev mode since we're using local charts
    if [[ -n "$OPENRITI_CHART_VERSION" && "$DEV_MODE" != "true" ]]; then
        preload_args+=("--version" "$OPENRITI_CHART_VERSION")
    fi

    # Add workflow plane if enabled
    if [[ "$ENABLE_WORKFLOW_PLANE" == "true" ]]; then
        preload_args+=(
            "--workflow-plane"
            "--wp-values" "${SCRIPT_DIR}/.values-wp.yaml"
            # preload-images.sh includes the registry image automatically whenever
            # --workflow-plane is passed (install_registry only runs alongside it)
            "--registry-values" "${SCRIPT_DIR}/.values-registry.yaml"
        )
    fi

    # Add observability plane if enabled
    if [[ "$ENABLE_OBSERVABILITY" == "true" ]]; then
        preload_args+=(
            "--observability-plane"
            "--op-values" "${SCRIPT_DIR}/.values-op.yaml"
            # preload-images.sh includes the community-module images automatically
            # whenever --observability-plane is passed (they only run alongside it)
            "--logs-opensearch-version" "$LOGS_OPENSEARCH_VERSION"
            "--traces-opensearch-version" "$TRACES_OPENSEARCH_VERSION"
            "--metrics-prometheus-version" "$METRICS_PROMETHEUS_VERSION"
            "--events-otel-version" "$EVENTS_OTEL_COLLECTOR_VERSION"
            "--finops-opencost-version" "$FINOPS_OPENCOST_VERSION"
        )
    fi

    # Run the preload script
    if run_command bash "$preload_script" "${preload_args[@]}"; then
        log_success "Image preloading complete"
    else
        log_warning "Image preloading failed - continuing with installation"
        log_warning "Deployments may be slower due to image pulls"
    fi
}
