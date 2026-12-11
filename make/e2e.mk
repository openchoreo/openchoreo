# This makefile contains all the make targets related to e2e testing.

# Cluster
E2E_CLUSTER_NAME       ?= openchoreo-e2e
E2E_KUBECONTEXT        := k3d-$(E2E_CLUSTER_NAME)

# "local" uses chart dirs from install/helm/, "oci" pulls published charts from HELM_OCI_REGISTRY
E2E_HELM_SOURCE        ?= local
# Set to "true" to include workflow plane and observability plane in the e2e setup
E2E_WITH_BUILD         ?= false
E2E_WITH_OBSERVABILITY ?= false
# Set to "true" to enable Backstage in the control plane and run the Tier 5 UI suite
# (see test/ui/). Off by default so the existing e2e workflow keeps the lighter
# Backstage-disabled install.
E2E_WITH_UI            ?= false
# Optional Backstage (openchoreo-ui) image tag for the UI install. The
# openchoreo-ui image is built by the separate backstage-plugins repo and tagged
# with that repo's commit short SHA, so the chart's AppVersion default (the
# openchoreo commit SHA) has no matching image during the release e2e gate. The
# release orchestrator resolves the backstage-plugins release-branch tip and
# passes its short SHA here. Empty keeps the chart's AppVersion default.
E2E_BACKSTAGE_IMAGE_TAG ?=
# Set to "true" to replace Thunder with Dex as the OIDC provider and run the
# external-IdP Playwright suite (test/ui/specs/external-idp/).
E2E_WITH_EXT_IDP       ?= false
# Go duration for the test suite (go test -timeout)
E2E_TEST_TIMEOUT       ?= 20m
# Go duration for each individual helm install and kubectl wait (not the overall setup timeout)
E2E_SETUP_TIMEOUT      ?= 5m
# Settle gate between CPU-heavy multi-cluster OP installs (see e2e_mc_op_settle):
# poll the OP API server up to ATTEMPTS times, INTERVAL seconds apart, with a
# PROBE_TIMEOUT per probe, requiring STABLE_HITS consecutive successes.
E2E_SETTLE_ATTEMPTS      ?= 60
E2E_SETTLE_INTERVAL      ?= 4
E2E_SETTLE_PROBE_TIMEOUT ?= 5s
E2E_SETTLE_STABLE_HITS   ?= 3
# Retries for prerequisite helm installs, see e2e_helm_retry.
E2E_HELM_RETRY_ATTEMPTS  ?= 3
# Probes for the API-server gate after cluster create, see e2e_wait_nodes_ready.
E2E_NODE_READY_ATTEMPTS  ?= 30
# Seconds to wait for the CoreDNS rewrite to answer, see e2e_wait_coredns_rewrite.
E2E_COREDNS_REWRITE_TIMEOUT ?= 240
# Lines of pod log kept per container by the diagnostics targets. A UI leg runs
# for ~an hour, so a small tail captures only the last few seconds of it.
E2E_DIAGNOSTICS_LOG_TAIL ?= 20000
# Ginkgo label-filter expression to select which specs run. Empty = run everything.
# Suites are labeled `tier1`, `tier2`, … on their top-level Describe; see proposal #3509.
# Examples: `tier1`, `tier1 || tier2`, `tier1 && !tier2`.
E2E_LABEL_FILTER       ?=
# Optional job-local fixture set to run after e2e.setup and before the Go
# suite package fan-out. Current supported value: tier3.
E2E_JOB_FIXTURE_SET    ?=

# Conditionally render the Ginkgo label-filter flag so the unfiltered command line stays clean.
# Single-quote the value so shell metacharacters in the expression (e.g. `||`, `&&`) are not
# interpreted by the shell when Make substitutes the variable into the recipe.
ifneq ($(strip $(E2E_LABEL_FILTER)),)
  E2E_GINKGO_LABEL_FLAG := --ginkgo.label-filter='$(E2E_LABEL_FILTER)'
else
  E2E_GINKGO_LABEL_FLAG :=
endif

# Directories
E2E_DIR                := $(PROJECT_DIR)/test/e2e
E2E_K3D_DIR            := $(E2E_DIR)/k3d
E2E_DIAGNOSTICS_DIR    ?= $(E2E_DIR)/_diagnostics
UI_DIR                 := $(PROJECT_DIR)/test/ui
UI_K3D_DIR             := $(UI_DIR)/k3d

# When the UI suite is enabled, layer the cp-ui overlay on top of the default
# control-plane values so Backstage gets switched on. External-IdP mode layers
# a second overlay on top that swaps Thunder for Dex as the OIDC provider (the
# ext-idp overlay overrides security.oidc.* and adds the groups scope) — it
# requires E2E_WITH_UI=true too, since Backstage is what the ext-idp suite
# drives. When a Backstage image tag is supplied, pin it so the install does
# not fall back to the chart AppVersion (the openchoreo SHA), which has no
# matching openchoreo-ui image.
ifeq ($(E2E_WITH_UI),true)
  E2E_CP_EXTRA_VALUES := --values $(UI_K3D_DIR)/values-cp-ui.yaml
  ifeq ($(E2E_WITH_EXT_IDP),true)
    E2E_CP_EXTRA_VALUES += --values $(UI_K3D_DIR)/values-cp-ext-idp.yaml
  endif
  ifneq ($(strip $(E2E_BACKSTAGE_IMAGE_TAG)),)
    E2E_CP_EXTRA_VALUES += --set-string backstage.image.tag=$(E2E_BACKSTAGE_IMAGE_TAG)
  endif
else
  E2E_CP_EXTRA_VALUES :=
endif

# Audit records are routed and stored by the observability plane, so the control
# plane only emits them when that plane is part of the setup.
ifeq ($(E2E_WITH_OBSERVABILITY),true)
  E2E_CP_EXTRA_VALUES += --set openchoreoApi.config.audit.enabled=true \
    --set openchoreoApi.config.audit.observabilityPlaneRef.kind=ClusterObservabilityPlane \
    --set openchoreoApi.config.audit.observabilityPlaneRef.name=default
endif

# Namespaces
E2E_CP_NS              := openchoreo-control-plane
E2E_DP_NS              := openchoreo-data-plane
E2E_WP_NS              := openchoreo-workflow-plane
E2E_OP_NS              := openchoreo-observability-plane

# Dependency versions (keep in sync with install/k3d/single-cluster/README.md)
GATEWAY_API_VERSION    ?= v1.5.1
CERT_MANAGER_VERSION   ?= v1.19.4
ESO_VERSION            ?= 2.0.1
KGATEWAY_VERSION       ?= v2.3.11
OPENBAO_CHART_VERSION  ?= 0.25.6
THUNDER_VERSION        ?= 1.0.1
DEX_VERSION            ?= 0.24.1

# Observability community modules: 0.0.0-latest-dev on main, pinned on release
# branches by hack/pin-observability-modules.sh
OBSERVABILITY_LOGS_OPENSEARCH_VERSION     ?= 0.0.0-latest-dev
OBSERVABILITY_TRACES_OPENSEARCH_VERSION   ?= 0.0.0-latest-dev
OBSERVABILITY_METRICS_PROMETHEUS_VERSION  ?= 0.0.0-latest-dev
# Tier3 multi-cluster e2e only (see _e2e.mc.install-op / _e2e.mc.install-fluent-bit):
# logs use the OpenObserve community module there instead of OpenSearch.
OBSERVABILITY_LOGS_OPENOBSERVE_VERSION    ?= 0.0.0-latest-dev

OCI_REGISTRY_HOST ?= ghcr.io
E2E_IMAGE_REGISTRY ?= $(OCI_REGISTRY_HOST)
E2E_IMAGE_REGISTRY_VALUES := --set-string global.imageRegistry=$(E2E_IMAGE_REGISTRY)

OCI_REGISTRY_USERNAME ?=
OCI_REGISTRY_PASSWORD ?=
export OCI_REGISTRY_USERNAME
export OCI_REGISTRY_PASSWORD
E2E_PULL_SECRET_VALUES :=
ifneq ($(strip $(OCI_REGISTRY_USERNAME)),)
E2E_PULL_SECRET_VALUES := --set-string global.imagePullSecrets[0].name=oci-registry-pull-secret
endif

# Helm chart references: local chart dirs or OCI registry
ifeq ($(E2E_HELM_SOURCE),oci)
  E2E_HELM_DEP_UPDATE :=
  E2E_CP_CHART := $(HELM_OCI_REGISTRY)/openchoreo-control-plane --version $(HELM_CHART_VERSION)
  E2E_DP_CHART := $(HELM_OCI_REGISTRY)/openchoreo-data-plane --version $(HELM_CHART_VERSION)
  E2E_WP_CHART := $(HELM_OCI_REGISTRY)/openchoreo-workflow-plane --version $(HELM_CHART_VERSION)
  E2E_OP_CHART := $(HELM_OCI_REGISTRY)/openchoreo-observability-plane --version $(HELM_CHART_VERSION)
else
  E2E_HELM_DEP_UPDATE := --dependency-update
  E2E_CP_CHART := $(HELM_CHARTS_DIR)/openchoreo-control-plane
  E2E_DP_CHART := $(HELM_CHARTS_DIR)/openchoreo-data-plane
  E2E_WP_CHART := $(HELM_CHARTS_DIR)/openchoreo-workflow-plane
  E2E_OP_CHART := $(HELM_CHARTS_DIR)/openchoreo-observability-plane
endif

# Shorthand for kubectl/helm with e2e context
E2E_KUBECTL := kubectl --context $(E2E_KUBECONTEXT)
E2E_HELM    := helm --kube-context $(E2E_KUBECONTEXT)

# ---------------------------------------------------------------------------
# Multi-cluster e2e — one k3d cluster per plane
# ---------------------------------------------------------------------------
E2E_MC_CP_CLUSTER_NAME ?= openchoreo-e2e-mc-cp
E2E_MC_DP_CLUSTER_NAME ?= openchoreo-e2e-mc-dp
E2E_MC_WP_CLUSTER_NAME ?= openchoreo-e2e-mc-wp
E2E_MC_OP_CLUSTER_NAME ?= openchoreo-e2e-mc-op

E2E_MC_CP_KUBECONTEXT  := k3d-$(E2E_MC_CP_CLUSTER_NAME)
E2E_MC_DP_KUBECONTEXT  := k3d-$(E2E_MC_DP_CLUSTER_NAME)
E2E_MC_WP_KUBECONTEXT  := k3d-$(E2E_MC_WP_CLUSTER_NAME)
E2E_MC_OP_KUBECONTEXT  := k3d-$(E2E_MC_OP_CLUSTER_NAME)

E2E_MC_CP_KUBECTL      := kubectl --context $(E2E_MC_CP_KUBECONTEXT)
E2E_MC_DP_KUBECTL      := kubectl --context $(E2E_MC_DP_KUBECONTEXT)
E2E_MC_WP_KUBECTL      := kubectl --context $(E2E_MC_WP_KUBECONTEXT)
E2E_MC_OP_KUBECTL      := kubectl --context $(E2E_MC_OP_KUBECONTEXT)

E2E_MC_CP_HELM         := helm --kube-context $(E2E_MC_CP_KUBECONTEXT)
E2E_MC_DP_HELM         := helm --kube-context $(E2E_MC_DP_KUBECONTEXT)
E2E_MC_WP_HELM         := helm --kube-context $(E2E_MC_WP_KUBECONTEXT)
E2E_MC_OP_HELM         := helm --kube-context $(E2E_MC_OP_KUBECONTEXT)

E2E_MC_K3D_DIR         := $(E2E_DIR)/k3d/multi-cluster
E2E_MC_DIAGNOSTICS_DIR ?= $(E2E_DIAGNOSTICS_DIR)/multi-cluster

# ---------------------------------------------------------------------------
# Helper: copy cluster-gateway server CA from CP namespace to a target namespace.
# The agent needs the server CA to verify the gateway's TLS certificate.
# The CA is extracted from the cert-manager-issued secret during _e2e.install-cp
# and stored in the cluster-gateway-ca ConfigMap.
# Usage: $(call e2e_copy_gateway_certs,<target-namespace>)
# ---------------------------------------------------------------------------
define e2e_copy_gateway_certs
	@$(call log_info, Copying cluster-gateway CA to $(1))
	@$(E2E_KUBECTL) create namespace $(1) --dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	@CA_CRT=$$($(E2E_KUBECTL) get configmap cluster-gateway-ca \
		-n $(E2E_CP_NS) -o jsonpath='{.data.ca\.crt}') && \
	$(E2E_KUBECTL) create configmap cluster-gateway-ca \
		--from-literal=ca.crt="$$CA_CRT" \
		-n $(1) --dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
endef

# ---------------------------------------------------------------------------
# Helper: patch gateway-default deployment with /tmp volume (kgateway#9800).
# Usage: $(call e2e_patch_gateway,<namespace>)
# ---------------------------------------------------------------------------
define e2e_patch_gateway
	@$(call log_info, Waiting for gateway-default deployment in $(1))
	@for i in $$(seq 1 30); do \
		$(E2E_KUBECTL) get deployment gateway-default -n $(1) >/dev/null 2>&1 && break; \
		if [ $$i -eq 30 ]; then echo "gateway-default not found in $(1), skipping patch"; exit 0; fi; \
		sleep 2; \
	done
	@$(call log_info, Patching gateway-default in $(1) with /tmp volume)
	@$(E2E_KUBECTL) patch deployment gateway-default -n $(1) \
		--type='json' \
		-p='[{"op":"add","path":"/spec/template/spec/volumes/-","value":{"name":"tmp","emptyDir":{}}},{"op":"add","path":"/spec/template/spec/containers/0/volumeMounts/-","value":{"name":"tmp","mountPath":"/tmp"}}]'
endef

# ---------------------------------------------------------------------------
# Helper: provision the oci-registry-pull-secret Secret used by
# E2E_PULL_SECRET_VALUES. No-op when OCI_REGISTRY_USERNAME/PASSWORD are unset.
# Usage: $(call e2e_pull_secret,<kubectl-cmd>,<namespace>)
# ---------------------------------------------------------------------------
define e2e_pull_secret
	@if [ -n "$(E2E_PULL_SECRET_VALUES)" ]; then \
		$(1) create namespace $(2) --dry-run=client -o yaml | $(1) apply -f - ; \
		$(1) create secret docker-registry oci-registry-pull-secret \
			--namespace $(2) \
			--docker-server="$(E2E_IMAGE_REGISTRY)" \
			--docker-username="$$OCI_REGISTRY_USERNAME" \
			--docker-password="$$OCI_REGISTRY_PASSWORD" \
			--dry-run=client -o yaml | $(1) apply -f - ; \
	fi
endef

# ---------------------------------------------------------------------------
# Helper: register a plane CR by injecting the cluster-agent CA cert via yq.
# Waits for the agent TLS secret, extracts CA, substitutes into template YAML.
# Usage: $(call e2e_register_plane,<namespace>,<template-yaml>)
# ---------------------------------------------------------------------------
define e2e_register_plane
	@$(call log_info, Waiting for cluster-agent TLS cert in $(1))
	@for i in $$(seq 1 60); do \
		$(E2E_KUBECTL) get secret cluster-agent-tls -n $(1) >/dev/null 2>&1 && break; \
		if [ $$i -eq 60 ]; then echo "Timed out waiting for cluster-agent-tls in $(1)"; exit 1; fi; \
		sleep 2; \
	done
	@export AGENT_CA=$$($(E2E_KUBECTL) get secret cluster-agent-tls \
		-n $(1) -o jsonpath='{.data.ca\.crt}' | base64 -d) && \
	yq '.spec.clusterAgent.clientCA.value = strenv(AGENT_CA)' $(2) | \
	$(E2E_KUBECTL) apply -f -
endef

# ---------------------------------------------------------------------------
# Helper (multi-cluster): patch gateway-default in a specific cluster context.
# Usage: $(call e2e_mc_patch_gateway,<kubecontext>,<namespace>)
# ---------------------------------------------------------------------------
define e2e_mc_patch_gateway
	@$(call log_info, Waiting for gateway-default deployment in $(2))
	@for i in $$(seq 1 30); do \
		kubectl --context $(1) get deployment gateway-default -n $(2) >/dev/null 2>&1 && break; \
		if [ $$i -eq 30 ]; then echo "gateway-default not found in $(2), skipping patch"; exit 0; fi; \
		sleep 2; \
	done
	@$(call log_info, Patching gateway-default in $(2) with /tmp volume)
	@kubectl --context $(1) patch deployment gateway-default -n $(2) \
		--type='json' \
		-p='[{"op":"add","path":"/spec/template/spec/volumes/-","value":{"name":"tmp","emptyDir":{}}},{"op":"add","path":"/spec/template/spec/containers/0/volumeMounts/-","value":{"name":"tmp","mountPath":"/tmp"}}]'
endef

# ---------------------------------------------------------------------------
# Helper (multi-cluster): copy cluster-gateway CA from the CP cluster into a
# plane cluster's namespace. The CA lives in the CP cluster and each plane's
# cluster-agent needs it to verify the cluster-gateway TLS certificate.
# Usage: $(call e2e_copy_gateway_certs_cross_cluster,<cp-context>,<plane-context>,<plane-namespace>)
# ---------------------------------------------------------------------------
define e2e_copy_gateway_certs_cross_cluster
	@$(call log_info, Copying cluster-gateway CA from CP to $(3))
	@kubectl --context $(2) create namespace $(3) --dry-run=client -o yaml | \
		kubectl --context $(2) apply -f -
	@CA_CRT=$$(kubectl --context $(1) get configmap cluster-gateway-ca \
		-n $(E2E_CP_NS) -o jsonpath='{.data.ca\.crt}') && \
	kubectl --context $(2) create configmap cluster-gateway-ca \
		--from-literal=ca.crt="$$CA_CRT" \
		-n $(3) --dry-run=client -o yaml | kubectl --context $(2) apply -f -
endef

# ---------------------------------------------------------------------------
# Helper (multi-cluster): register a plane CR by reading the cluster-agent TLS
# cert from the plane cluster and applying the plane CR to the CP cluster.
# Usage: $(call e2e_register_plane_cross_cluster,<plane-context>,<plane-namespace>,<cp-context>,<template-yaml>)
# ---------------------------------------------------------------------------
define e2e_register_plane_cross_cluster
	@$(call log_info, Waiting for cluster-agent TLS cert in $(2))
	@for i in $$(seq 1 60); do \
		kubectl --context $(1) get secret cluster-agent-tls -n $(2) >/dev/null 2>&1 && break; \
		if [ $$i -eq 60 ]; then echo "Timed out waiting for cluster-agent-tls in $(2)"; exit 1; fi; \
		sleep 2; \
	done
	@export AGENT_CA=$$(kubectl --context $(1) get secret cluster-agent-tls \
		-n $(2) -o jsonpath='{.data.ca\.crt}' | base64 -d) && \
	yq '.spec.clusterAgent.clientCA.value = strenv(AGENT_CA)' $(4) | \
	kubectl --context $(3) apply -f -
endef

# ---------------------------------------------------------------------------
# Helper (multi-cluster): let the OP cluster settle between CPU-heavy installs.
# The OP cluster packs OpenSearch (JVM), the OpenSearch/Prometheus operators,
# and Prometheus onto a single k3d node that shares the runner's 4 vCPUs.
# `helm --wait` returns at first pod-Ready, but OpenSearch keeps churning CPU
# (JVM warmup, shard init) well past Ready, so stacking the next heavy install
# starves the k3s API server — observed in CI as `net/http: TLS handshake
# timeout` mid-install. This gate waits for the OP API server to answer /readyz
# promptly a few times in a row before the next install proceeds, flattening the
# CPU burst. Bounded, so a genuinely overcommitted node fails fast with a clear
# message instead of a cryptic helm timeout.
# Usage: $(call e2e_mc_op_settle,<next-phase-description>)
# ---------------------------------------------------------------------------
define e2e_mc_op_settle
	@$(call log_info, Waiting for OP cluster to settle before $(1))
	@ok=0; \
	for i in $$(seq 1 $(E2E_SETTLE_ATTEMPTS)); do \
		if $(E2E_MC_OP_KUBECTL) get --raw='/readyz' --request-timeout=$(E2E_SETTLE_PROBE_TIMEOUT) >/dev/null 2>&1; then \
			ok=$$((ok + 1)); \
			[ $$ok -ge $(E2E_SETTLE_STABLE_HITS) ] && break; \
		else \
			ok=0; \
		fi; \
		if [ $$i -eq $(E2E_SETTLE_ATTEMPTS) ]; then echo "OP API server did not stabilize before $(1) (likely CPU/memory overcommit on the runner)"; exit 1; fi; \
		sleep $(E2E_SETTLE_INTERVAL); \
	done
endef

# ---------------------------------------------------------------------------
# The Prometheus and Alertmanager StatefulSets, their pods and their PVCs are
# created by the prometheus-operator from the Prometheus/Alertmanager
# custom resources, not by Helm, so helm returns as soon as the CRs are applied.
# Since the module persists both on PVCs, a volume that never binds
# (no default StorageClass, or an exhausted one) would pass through installation
# and only surface much later as "no metrics". This helper waits for the operator
# to create each StatefulSet before asking for rollout status,
# since `rollout status` errors out on a not-yet-created object.
# Usage: $(call e2e_wait_metrics_prometheus,<kubectl-cmd>,<namespace>,<statefulsets>)
# ---------------------------------------------------------------------------
define e2e_wait_metrics_prometheus
	@$(call log_info, Waiting for metrics module StatefulSets to roll out: $(3))
	@for sts in $(3); do \
		for i in $$(seq 1 30); do \
			$(1) -n $(2) get statefulset $$sts >/dev/null 2>&1 && break; \
			if [ $$i -eq 30 ]; then echo "prometheus-operator did not create StatefulSet $$sts within 60s"; exit 1; fi; \
			sleep 2; \
		done; \
		$(1) -n $(2) rollout status statefulset/$$sts --timeout=$(E2E_SETUP_TIMEOUT) || exit 1; \
	done
endef

# Gates on the API server answering, then on node readiness. The probe loop is
# needed because a just-created k3s API server returns ServiceUnavailable and
# kubectl won't retry that itself. Probing /readyz rather than re-running the
# node wait keeps the worst case bounded to ATTEMPTS x (PROBE_TIMEOUT +
# INTERVAL) plus one node wait, instead of ATTEMPTS full node waits.
# Usage: $(call e2e_wait_nodes_ready,<kubectl-context-flags>,<cluster-label>)
define e2e_wait_nodes_ready
	@for i in $$(seq 1 $(E2E_NODE_READY_ATTEMPTS)); do \
		if kubectl $(1) get --raw='/readyz' --request-timeout=$(E2E_SETTLE_PROBE_TIMEOUT) >/dev/null 2>&1; then break; fi; \
		if [ $$i -eq $(E2E_NODE_READY_ATTEMPTS) ]; then echo "$(2) API server did not become ready in time"; exit 1; fi; \
		$(call log_info, $(2) API server not ready yet); \
		sleep $(E2E_SETTLE_INTERVAL); \
	done
	kubectl $(1) wait --for=condition=Ready nodes --all --timeout=120s
endef

# Waits until CoreDNS resolves the rewritten name to host.k3d.internal's address
# (the coredns-custom rewrite can take ~100s to load). Prints the CoreDNS state and
# fails on timeout.
# Usage: $(call e2e_wait_coredns_rewrite,<kubectl command>,<k3d server node>,<rewritten name>)
define e2e_wait_coredns_rewrite
	$(1) -n kube-system wait --for=create deployment/coredns service/kube-dns --timeout=120s
	$(1) -n kube-system rollout restart deployment/coredns
	$(1) -n kube-system rollout status deployment/coredns --timeout=120s
	@dns=$$($(1) -n kube-system get svc kube-dns -o jsonpath='{.spec.clusterIP}'); \
	lookup() { docker exec $(2) nslookup -timeout=2 "$$1" "$$dns" 2>/dev/null \
		| awk '/^Name:/ {found=1} found && /^Address/ {print $$NF; exit}' || true; }; \
	deadline=$$((SECONDS + $(E2E_COREDNS_REWRITE_TIMEOUT))); \
	while :; do \
		host_ip=$$(lookup host.k3d.internal); got=$$(lookup $(3)); \
		if [ -n "$$host_ip" ] && [ "$$got" = "$$host_ip" ]; then \
			echo "CoreDNS resolves $(3) to host.k3d.internal ($$host_ip)"; exit 0; \
		fi; \
		[ $$SECONDS -lt $$deadline ] || break; \
		sleep 3; \
	done; \
	echo "CoreDNS does not resolve $(3) to host.k3d.internal after $(E2E_COREDNS_REWRITE_TIMEOUT)s (host.k3d.internal='$$host_ip', $(3)='$$got')"; \
	echo "--- coredns ConfigMap"; $(1) -n kube-system get configmap coredns -o yaml || true; \
	echo "--- coredns-custom ConfigMap"; $(1) -n kube-system get configmap coredns-custom -o yaml || true; \
	echo "--- coredns logs"; $(1) -n kube-system logs deployment/coredns --tail=50 || true; \
	exit 1
endef

# Retries a full helm command up to E2E_HELM_RETRY_ATTEMPTS times, since a
# just-created k3s API server can transiently drop connections.
# Usage: $(call e2e_helm_retry,<full helm command>)
define e2e_helm_retry
	@for i in $$(seq 1 $(E2E_HELM_RETRY_ATTEMPTS)); do \
		if $(1); then exit 0; fi; \
		if [ $$i -eq $(E2E_HELM_RETRY_ATTEMPTS) ]; then echo "helm command failed after $(E2E_HELM_RETRY_ATTEMPTS) attempts"; exit 1; fi; \
		$(call log_info, helm command failed (attempt $$i/$(E2E_HELM_RETRY_ATTEMPTS)) - retrying); \
		sleep $(E2E_SETTLE_INTERVAL); \
	done
endef

# Waits for the OpenBao pod to be Ready. helm --wait skips the chart's StatefulSet
# (updateStrategy OnDelete) and returns before OpenBao is up, so a ClusterSecretStore
# applied right after fails validation and ESO backs off for minutes. The pod turns
# Ready only after its postStart hook has configured auth and seeded the secrets.
# Usage: $(call e2e_wait_openbao,<kubectl command>)
define e2e_wait_openbao
	$(1) -n openbao wait --for=create pod/openbao-0 --timeout=$(E2E_SETUP_TIMEOUT)
	$(1) -n openbao wait --for=condition=Ready pod/openbao-0 --timeout=$(E2E_SETUP_TIMEOUT)
endef

##@ E2E Testing

# ---------------------------------------------------------------------------
# Lifecycle target
# ---------------------------------------------------------------------------

.PHONY: e2e
e2e: ## Full e2e lifecycle: setup → test → down (collects diagnostics on failure)
	@setup_ok=0; \
	$(MAKE) e2e.setup && setup_ok=1; \
	test_exit=0; \
	if [ $$setup_ok -eq 1 ]; then \
		$(MAKE) e2e.setup-tier-fixtures || test_exit=$$?; \
		if [ $$test_exit -eq 0 ]; then $(MAKE) e2e.test || test_exit=$$?; fi; \
		if [ $$test_exit -ne 0 ]; then $(MAKE) e2e.diagnostics || true; fi; \
	else \
		test_exit=1; \
		$(MAKE) e2e.diagnostics || true; \
	fi; \
	$(MAKE) e2e.down || true; \
	exit $$test_exit

# ---------------------------------------------------------------------------
# Setup targets
# ---------------------------------------------------------------------------

.PHONY: e2e.setup
e2e.setup: ## All setup: cluster + prerequisites + install + configure (+ UI when E2E_WITH_UI=true)
	@$(MAKE) e2e.setup-cluster
	@$(MAKE) e2e.setup-prerequisites
	@$(MAKE) e2e.setup-install
	@$(MAKE) e2e.setup-configure
	@if [ "$(E2E_WITH_UI)" = "true" ] || [ "$(E2E_WITH_EXT_IDP)" = "true" ]; then $(MAKE) e2e.setup-ui; fi
	@$(call log_success, E2E setup complete)

.PHONY: e2e.setup-tier-fixtures
e2e.setup-tier-fixtures: ## Run optional job-local shared fixture setup before tests
	@if [ -z "$(strip $(E2E_JOB_FIXTURE_SET))" ]; then exit 0; fi; \
	case "$(E2E_JOB_FIXTURE_SET)" in \
		tier3) $(MAKE) _e2e.setup-tier3-fixtures ;; \
		*) echo "Unsupported E2E_JOB_FIXTURE_SET='$(E2E_JOB_FIXTURE_SET)'"; exit 1 ;; \
	esac

.PHONY: _e2e.setup-tier3-fixtures
_e2e.setup-tier3-fixtures:
	@$(call log_info, Setting up Tier 3 shared e2e fixtures)
	go run $(E2E_DIR)/cmd/tier3-fixtures --e2e.kubecontext=$(E2E_KUBECONTEXT)

.PHONY: e2e.setup-ui
e2e.setup-ui: ## Enable Backstage on the control plane and wait for it to become Ready (idempotent)
	@# When run standalone against a cluster installed without E2E_WITH_UI=true,
	@# Backstage is not deployed yet — re-run the CP install with the UI overlay
	@# (which also provisions backstage-secrets). When invoked from e2e.setup
	@# the deployment already exists, so this branch is a no-op.
	@if ! $(E2E_KUBECTL) -n $(E2E_CP_NS) get deploy backstage >/dev/null 2>&1; then \
		$(MAKE) _e2e.install-cp E2E_WITH_UI=true; \
	fi
	@$(call log_info, Waiting for Backstage deployment to become Ready)
	$(E2E_KUBECTL) wait -n $(E2E_CP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deploy/backstage
	@$(call log_success, UI setup complete (Backstage Ready))

.PHONY: _e2e.prepare-backstage-secret
_e2e.prepare-backstage-secret:
	@# The cp-ui overlay sets backstage.secretName=backstage-secrets. The
	@# Helm chart references it via envFrom, so it must exist before install.
	@$(call log_info, Provisioning backstage-secrets in $(E2E_CP_NS))
	$(E2E_KUBECTL) create namespace $(E2E_CP_NS) --dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	@if ! $(E2E_KUBECTL) -n $(E2E_CP_NS) get secret backstage-secrets >/dev/null 2>&1; then \
		BACKEND_SECRET=$$(head -c 32 /dev/urandom | base64 | tr -d '\n'); \
		$(E2E_KUBECTL) -n $(E2E_CP_NS) create secret generic backstage-secrets \
			--from-literal=backend-secret="$$BACKEND_SECRET" \
			--from-literal=client-secret="backstage-portal-secret" \
			--from-literal=jenkins-api-key="placeholder-not-in-use"; \
	else \
		echo "backstage-secrets already exists, leaving in place"; \
	fi

.PHONY: e2e.setup-cluster
e2e.setup-cluster: ## Create k3d cluster
	@$(call log_info, Creating k3d cluster '$(E2E_CLUSTER_NAME)')
	k3d cluster create --config $(E2E_K3D_DIR)/config.yaml
	@# Gate on node readiness before the first apply: k3d returns once the
	@# cluster is "created", but the API server may still be bringing up its
	@# OpenAPI/aggregation layer, which a client-side `apply` needs ("failed
	@# to download openapi: the server is currently unable to handle the
	@# request"). Mirrors the multi-cluster setup.
	$(call e2e_wait_nodes_ready,--context $(E2E_KUBECONTEXT),cluster)
	@$(call log_info, Applying CoreDNS rewrite for e2e domains)
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/coredns-custom.yaml
	$(call e2e_wait_coredns_rewrite,$(E2E_KUBECTL),k3d-$(E2E_CLUSTER_NAME)-server-0,thunder.e2e-cp.local)
	@$(call log_success, k3d cluster '$(E2E_CLUSTER_NAME)' created)

.PHONY: e2e.setup-prerequisites
e2e.setup-prerequisites: ## Install Gateway API, cert-manager, ESO, kgateway
	@$(call log_info, Installing Gateway API CRDs $(GATEWAY_API_VERSION))
	$(E2E_KUBECTL) apply --server-side \
		-f https://github.com/kubernetes-sigs/gateway-api/releases/download/$(GATEWAY_API_VERSION)/standard-install.yaml
	@$(call log_info, Installing cert-manager $(CERT_MANAGER_VERSION))
	$(call e2e_helm_retry,$(E2E_HELM) upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
		--namespace cert-manager --create-namespace \
		--version $(CERT_MANAGER_VERSION) --set crds.enabled=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	@$(call log_info, Installing External Secrets Operator $(ESO_VERSION))
	$(call e2e_helm_retry,$(E2E_HELM) upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
		--namespace external-secrets --create-namespace \
		--version $(ESO_VERSION) --set installCRDs=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	@$(call log_info, Installing kgateway $(KGATEWAY_VERSION))
	$(call e2e_helm_retry,$(E2E_HELM) upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
		--version $(KGATEWAY_VERSION))
	$(call e2e_helm_retry,$(E2E_HELM) upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
		--namespace $(E2E_CP_NS) --create-namespace \
		--version $(KGATEWAY_VERSION) \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	@$(call log_info, Creating ClusterSecretStore)
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/secretstore.yaml
	@$(call log_success, Prerequisites installed)

.PHONY: e2e.setup-install
e2e.setup-install: ## Install all planes via Helm
	@if [ "$(E2E_WITH_EXT_IDP)" = "true" ]; then \
		$(MAKE) _e2e.install-dex; \
	else \
		$(MAKE) _e2e.install-thunder; \
	fi
	@$(MAKE) _e2e.install-cp
	@$(MAKE) _e2e.install-dp
	@if [ "$(E2E_WITH_BUILD)" = "true" ]; then $(MAKE) _e2e.install-openbao; fi
	@if [ "$(E2E_WITH_BUILD)" = "true" ]; then $(MAKE) _e2e.install-wp; fi
	@if [ "$(E2E_WITH_OBSERVABILITY)" = "true" ]; then $(MAKE) _e2e.install-op; fi
	@$(call log_success, All planes installed)

.PHONY: e2e.setup-configure
e2e.setup-configure: ## Apply default resources, register planes, and link observability
	@$(call log_info, Applying default resources)
	$(E2E_KUBECTL) label namespace default openchoreo.dev/control-plane=true --overwrite
	yq '(select(.kind == "ClusterWorkflow").spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-token-url").value) = "http://host.k3d.internal:28080/oauth2/token" | \
	    (select(.kind == "ClusterWorkflow").spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-host-header").value) = "thunder.e2e-cp.local"' \
	    $(PROJECT_DIR)/samples/getting-started/all.yaml | $(E2E_KUBECTL) apply -f -
	@$(MAKE) _e2e.configure-dp
	@if [ "$(E2E_WITH_BUILD)" = "true" ]; then $(MAKE) _e2e.configure-wp; fi
	@if [ "$(E2E_WITH_OBSERVABILITY)" = "true" ]; then $(MAKE) _e2e.configure-op; fi
	@if [ "$(E2E_WITH_OBSERVABILITY)" = "true" ]; then $(MAKE) _e2e.link-observability; fi
	@$(call log_success, E2E configuration complete)

# ---------------------------------------------------------------------------
# Internal install targets
# ---------------------------------------------------------------------------

.PHONY: _e2e.install-thunder
_e2e.install-thunder:
	@# ThunderID requires a valid /etc/machine-id on the node
	docker exec k3d-$(E2E_CLUSTER_NAME)-server-0 sh -c \
		"cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
	@$(call log_info, Installing ThunderID $(THUNDER_VERSION))
	@# values-thunder-portal.yaml is layered in unconditionally: e2e installs the
	@# control plane with backstage.enabled=false, but e2e.setup-ui switches the
	@# portal on later against an already-bootstrapped ThunderID, whose bootstrap
	@# hook runs on first install only. The e2e values file follows it so this
	@# cluster's own origins still win.
	$(E2E_HELM) upgrade --install thunder oci://ghcr.io/thunder-id/helm-charts/thunderid \
		--namespace thunder --create-namespace \
		--version $(THUNDER_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-thunder.yaml \
		--values $(PROJECT_DIR)/install/k3d/common/values-thunder-portal.yaml \
		--values $(E2E_K3D_DIR)/values-thunder.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)

.PHONY: _e2e.install-dex
_e2e.install-dex:
	@$(call log_info, Installing Dex $(DEX_VERSION))
	$(E2E_HELM) repo add dex https://charts.dexidp.io 2>/dev/null || true
	$(E2E_HELM) repo update dex
	$(E2E_HELM) upgrade --install dex dex/dex \
		--namespace dex --create-namespace \
		--version $(DEX_VERSION) \
		--values $(E2E_K3D_DIR)/values-dex.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	@$(call log_info, Applying Dex HTTPRoute)
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/dex-httproute.yaml

.PHONY: _e2e.install-cp
_e2e.install-cp:
	@$(call log_info, Installing Control Plane)
	@if [ "$(E2E_WITH_UI)" = "true" ] || [ "$(E2E_WITH_EXT_IDP)" = "true" ]; then $(MAKE) _e2e.prepare-backstage-secret; fi
	$(call e2e_pull_secret,$(E2E_KUBECTL),$(E2E_CP_NS))
	$(E2E_HELM) upgrade --install openchoreo-control-plane $(E2E_CP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_CP_NS) --create-namespace \
		--values $(E2E_K3D_DIR)/values-cp.yaml \
		$(E2E_CP_EXTRA_VALUES) \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_patch_gateway,$(E2E_CP_NS))
	$(E2E_KUBECTL) wait -n $(E2E_CP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all
	@# Wait for cert-manager to issue the cluster-gateway CA certificate, then
	@# extract the public CA cert into the ConfigMap that cluster-agents use.
	@$(call log_info, Waiting for cluster-gateway CA)
	$(E2E_KUBECTL) wait -n $(E2E_CP_NS) \
		--for=condition=Ready certificate/cluster-gateway-ca --timeout=$(E2E_SETUP_TIMEOUT)
	@$(E2E_KUBECTL) get secret cluster-gateway-ca -n $(E2E_CP_NS) \
		-o jsonpath='{.data.ca\.crt}' | base64 -d | \
	$(E2E_KUBECTL) create configmap cluster-gateway-ca \
		--from-file=ca.crt=/dev/stdin \
		-n $(E2E_CP_NS) \
		--dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -

.PHONY: _e2e.install-dp
_e2e.install-dp:
	$(call e2e_copy_gateway_certs,$(E2E_DP_NS))
	$(call e2e_pull_secret,$(E2E_KUBECTL),$(E2E_DP_NS))
	@$(call log_info, Installing Data Plane)
	$(E2E_HELM) upgrade --install openchoreo-data-plane $(E2E_DP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_DP_NS) --create-namespace \
		--values $(E2E_K3D_DIR)/values-dp.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_patch_gateway,$(E2E_DP_NS))
	$(E2E_KUBECTL) wait -n $(E2E_DP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

.PHONY: _e2e.install-openbao
_e2e.install-openbao:
	@$(call log_info, Installing OpenBao $(OPENBAO_CHART_VERSION))
	$(E2E_HELM) upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
		--namespace openbao --create-namespace \
		--version $(OPENBAO_CHART_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-openbao.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_openbao,$(E2E_KUBECTL))
	@$(call log_info, Replacing fake ClusterSecretStore with openbao-backed default)
	$(E2E_KUBECTL) delete clustersecretstore default --ignore-not-found
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/openbao-secretstore.yaml

.PHONY: _e2e.install-wp
_e2e.install-wp:
	$(call e2e_copy_gateway_certs,$(E2E_WP_NS))
	@$(call log_info, Installing container registry)
	helm repo add twuni https://twuni.github.io/docker-registry.helm 2>/dev/null || true
	helm repo update twuni
	$(E2E_HELM) upgrade --install registry twuni/docker-registry \
		--namespace $(E2E_WP_NS) --create-namespace \
		--values $(PROJECT_DIR)/install/k3d/single-cluster/values-registry.yaml
	$(call e2e_pull_secret,$(E2E_KUBECTL),$(E2E_WP_NS))
	@$(call log_info, Installing Workflow Plane)
	$(E2E_HELM) upgrade --install openchoreo-workflow-plane $(E2E_WP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_WP_NS) --create-namespace \
		--values $(E2E_K3D_DIR)/values-wp.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(E2E_KUBECTL) wait -n $(E2E_WP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

.PHONY: _e2e.install-op
_e2e.install-op:
	$(call e2e_copy_gateway_certs,$(E2E_OP_NS))
	@$(call log_info, Creating OpenSearch credentials)
	@$(E2E_KUBECTL) create namespace $(E2E_OP_NS) --dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	@# observer-opensearch-credentials provides the basic-auth pair the
	@# observer uses to talk to OpenSearch. The chart's
	@# observer-opensearch-secret.yaml failsafe requires it before install
	@# when observer.openSearchSecretName is unset (default chart value).
	@$(E2E_KUBECTL) create secret generic observer-opensearch-credentials \
		-n $(E2E_OP_NS) \
		--from-literal=username="admin" \
		--from-literal=password="ThisIsTheOpenSearchPassword1" \
		--dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	@# observer-secret is consumed via envFrom by the observer deployment.
	@# The chart's failsafe (templates/observer/observer-deployment.yaml:1-3)
	@# rejects install when observer.secretName is unset, so it must exist
	@# before the helm upgrade. OPENSEARCH_USERNAME/PASSWORD pair with the
	@# admin credentials seeded above; UID_RESOLVER_OAUTH_CLIENT_SECRET
	@# pairs with the `openchoreo-observer-resource-reader-client`
	@# provisioned by thunder bootstrap
	@# (install/k3d/common/values-thunder.yaml).
	@$(E2E_KUBECTL) create secret generic observer-secret \
		-n $(E2E_OP_NS) \
		--from-literal=OPENSEARCH_USERNAME="admin" \
		--from-literal=OPENSEARCH_PASSWORD="ThisIsTheOpenSearchPassword1" \
		--from-literal=UID_RESOLVER_OAUTH_CLIENT_SECRET="openchoreo-observer-resource-reader-client-secret" \
		--dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	$(call e2e_pull_secret,$(E2E_KUBECTL),$(E2E_OP_NS))
	@$(call log_info, Installing Observability Plane)
	$(E2E_HELM) upgrade --install openchoreo-observability-plane $(E2E_OP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_OP_NS) --create-namespace \
		--values $(E2E_K3D_DIR)/values-op.yaml \
		--set observer.audit.enabled=true \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_patch_gateway,$(E2E_OP_NS))
	@$(call log_info, Installing observability modules)
	@$(E2E_KUBECTL) create secret generic opensearch-admin-credentials \
		-n $(E2E_OP_NS) \
		--from-literal=username="admin" \
		--from-literal=password="ThisIsTheOpenSearchPassword1" \
		--dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	@$(E2E_KUBECTL) create secret generic opensearch-traces-users \
		-n $(E2E_OP_NS) \
		--from-literal=rawQueryUsername="openchoreo-traces-reader" \
		--from-literal=rawQueryPassword="ThisIsTheTracesReaderPassword1" \
		--dry-run=client -o yaml | $(E2E_KUBECTL) apply -f -
	$(E2E_HELM) upgrade --install observability-logs-opensearch \
		$(HELM_OCI_REGISTRY)/observability-logs-opensearch \
		--version $(OBSERVABILITY_LOGS_OPENSEARCH_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
		--set adapter.openSearchSecretName="opensearch-admin-credentials" \
		--set fluentBitCustomizations.clusterInstance=$(E2E_CLUSTER_NAME) \
		--set auditLogs.enabled=true \
		--wait --wait-for-jobs --timeout $(E2E_SETUP_TIMEOUT)
	$(E2E_HELM) upgrade --install observability-traces-opensearch \
		$(HELM_OCI_REGISTRY)/observability-tracing-opensearch \
		--version $(OBSERVABILITY_TRACES_OPENSEARCH_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set openSearch.enabled=false \
		--set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
		--wait --wait-for-jobs --timeout $(E2E_SETUP_TIMEOUT)
	$(E2E_HELM) upgrade --install observability-metrics-prometheus \
		$(HELM_OCI_REGISTRY)/observability-metrics-prometheus \
		--version $(OBSERVABILITY_METRICS_PROMETHEUS_VERSION) \
		--namespace $(E2E_OP_NS) \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_metrics_prometheus,$(E2E_KUBECTL),$(E2E_OP_NS),prometheus-openchoreo-observability alertmanager-openchoreo-observability)
	$(E2E_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

# ---------------------------------------------------------------------------
# Internal configure targets
# ---------------------------------------------------------------------------

.PHONY: _e2e.configure-dp
_e2e.configure-dp:
	@$(call log_info, Registering DataPlane)
	$(call e2e_register_plane,$(E2E_DP_NS),$(E2E_K3D_DIR)/dataplane.yaml)
	@$(call log_info, Registering ClusterDataPlane)
	$(call e2e_register_plane,$(E2E_DP_NS),$(E2E_K3D_DIR)/clusterdataplane.yaml)
	@$(call log_info, Creating internal gateway)
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/internal-gateway.yaml

.PHONY: _e2e.configure-wp
_e2e.configure-wp:
	@$(call log_info, Registering WorkflowPlane)
	$(call e2e_register_plane,$(E2E_WP_NS),$(E2E_K3D_DIR)/workflowplane.yaml)
	@$(call log_info, Registering ClusterWorkflowPlane)
	$(call e2e_register_plane,$(E2E_WP_NS),$(E2E_K3D_DIR)/clusterworkflowplane.yaml)
	@$(call log_info, Applying ClusterWorkflowTemplates used by the builder workflows)
	$(E2E_KUBECTL) apply -f $(PROJECT_DIR)/samples/getting-started/workflow-templates/checkout-source.yaml
	$(E2E_KUBECTL) apply -f $(PROJECT_DIR)/samples/getting-started/workflow-templates.yaml
	@# Apply the e2e-specific publish-image template instead of the
	@# shared sample (samples/.../publish-image-k3d.yaml hardcodes
	@# host.k3d.internal:10082, which collides with a parallel
	@# single-cluster install; e2e uses port 20082 — see config.yaml).
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/workflow-templates/publish-image-e2e.yaml
	@# Same reason as publish-image-e2e — the sample template hardcodes
	@# host.k3d.internal:8080 for the CP gateway (OAuth + API). e2e uses 28080.
	$(E2E_KUBECTL) apply -f $(E2E_K3D_DIR)/workflow-templates/generate-workload-e2e.yaml

.PHONY: _e2e.configure-op
_e2e.configure-op:
	@$(call log_info, Registering ObservabilityPlane)
	$(call e2e_register_plane,$(E2E_OP_NS),$(E2E_K3D_DIR)/observabilityplane.yaml)
	@$(call log_info, Registering ClusterObservabilityPlane)
	$(call e2e_register_plane,$(E2E_OP_NS),$(E2E_K3D_DIR)/clusterobservabilityplane.yaml)

.PHONY: _e2e.link-observability
_e2e.link-observability:
	@$(call log_info, Linking ObservabilityPlane to other planes)
	@# The e2e setup uses two ClusterDataPlane CRs (`default` and
	@# `e2e-shared` — the latter is what the per-suite Environment
	@# fixtures point at). Patch both so the observability-alert-rule
	@# trait's `${has(dataplane.observabilityPlaneRef)}` CEL guard
	@# resolves true in either path.
	$(E2E_KUBECTL) patch clusterdataplane default --type merge \
		-p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
	$(E2E_KUBECTL) patch clusterdataplane e2e-shared --type merge \
		-p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
	@if [ "$(E2E_WITH_BUILD)" = "true" ]; then \
		$(E2E_KUBECTL) patch workflowplane default -n default --type merge \
			-p '{"spec":{"observabilityPlaneRef":{"kind":"ObservabilityPlane","name":"default"}}}'; \
	fi

# ---------------------------------------------------------------------------
# Test target
# ---------------------------------------------------------------------------

.PHONY: e2e.test
e2e.test: ## Run e2e test suite (set E2E_LABEL_FILTER to scope by tier)
	@$(call log_info, Running e2e tests$(if $(E2E_GINKGO_LABEL_FLAG), with label filter '$(E2E_LABEL_FILTER)'))
	go test $(E2E_DIR)/ -v -ginkgo.v -timeout $(E2E_TEST_TIMEOUT) \
		--e2e.kubecontext=$(E2E_KUBECONTEXT) $(E2E_GINKGO_LABEL_FLAG)
	go test $(E2E_DIR)/suites/... -v -ginkgo.v -timeout $(E2E_TEST_TIMEOUT) \
		--e2e.kubecontext=$(E2E_KUBECONTEXT) $(E2E_GINKGO_LABEL_FLAG)

# ---------------------------------------------------------------------------
# Utility targets
# ---------------------------------------------------------------------------

.PHONY: e2e.status
e2e.status: ## Check status of all planes and agent connections
	@echo "=== Pods ==="
	@$(E2E_KUBECTL) get pods -A
	@echo ""
	@echo "=== Plane Resources ==="
	@$(E2E_KUBECTL) get clusterdataplane,workflowplane,observabilityplane -n default 2>/dev/null || true
	@echo ""
	@echo "=== Agent Connections ==="
	@for ns in $(E2E_DP_NS) $(E2E_WP_NS) $(E2E_OP_NS); do \
		echo "--- $$ns ---"; \
		$(E2E_KUBECTL) logs -n $$ns -l app=cluster-agent --tail=3 2>/dev/null || echo "(no agent)"; \
	done

.PHONY: e2e.diagnostics
e2e.diagnostics: ## Collect logs, events, and resource dumps from all namespaces
	@$(call log_info, Collecting diagnostics to $(E2E_DIAGNOSTICS_DIR))
	@mkdir -p $(E2E_DIAGNOSTICS_DIR)
	@for ns in $(E2E_CP_NS) $(E2E_DP_NS) $(E2E_WP_NS) $(E2E_OP_NS) default; do \
		$(E2E_KUBECTL) get pods -n $$ns -o wide > $(E2E_DIAGNOSTICS_DIR)/pods-$$ns.txt 2>&1 || true; \
		$(E2E_KUBECTL) get events -n $$ns --sort-by=.lastTimestamp > $(E2E_DIAGNOSTICS_DIR)/events-$$ns.txt 2>&1 || true; \
		for pod in $$($(E2E_KUBECTL) get pods -n $$ns -o jsonpath='{.items[*].metadata.name}' 2>/dev/null); do \
			$(E2E_KUBECTL) logs $$pod -n $$ns --all-containers --tail=$(E2E_DIAGNOSTICS_LOG_TAIL) > $(E2E_DIAGNOSTICS_DIR)/logs-$$ns-$$pod.txt 2>&1 || true; \
		done; \
	done
	@$(E2E_KUBECTL) get pods -n kube-system -o wide > $(E2E_DIAGNOSTICS_DIR)/pods-kube-system.txt 2>&1 || true
	@$(E2E_KUBECTL) get events -n kube-system --sort-by=.lastTimestamp > $(E2E_DIAGNOSTICS_DIR)/events-kube-system.txt 2>&1 || true
	@$(E2E_KUBECTL) logs -n kube-system deployment/coredns --tail=$(E2E_DIAGNOSTICS_LOG_TAIL) > $(E2E_DIAGNOSTICS_DIR)/logs-kube-system-coredns.txt 2>&1 || true
	@$(E2E_KUBECTL) get configmap coredns coredns-custom -n kube-system -o yaml > $(E2E_DIAGNOSTICS_DIR)/coredns-configmaps.yaml 2>&1 || true
	@$(E2E_KUBECTL) get clusterdataplane,workflowplane,observabilityplane -n default -o yaml > $(E2E_DIAGNOSTICS_DIR)/plane-resources.yaml 2>&1 || true
	@$(E2E_KUBECTL) get component,componentrelease,releasebinding,renderedrelease -A -o yaml > $(E2E_DIAGNOSTICS_DIR)/release-chain.yaml 2>&1 || true
	@$(call log_success, Diagnostics collected to $(E2E_DIAGNOSTICS_DIR))

.PHONY: e2e.down
e2e.down: ## Delete k3d cluster
	@$(call log_info, Deleting k3d cluster '$(E2E_CLUSTER_NAME)')
	k3d cluster delete $(E2E_CLUSTER_NAME)
	@$(call log_success, k3d cluster '$(E2E_CLUSTER_NAME)' deleted)

##@ E2E Multi-cluster Testing

# ---------------------------------------------------------------------------
# Lifecycle target
# ---------------------------------------------------------------------------

.PHONY: e2e.multi
e2e.multi: ## Full multi-cluster e2e lifecycle: setup → test → down (collects diagnostics on failure)
	@setup_ok=0; \
	$(MAKE) e2e.multi.setup && setup_ok=1; \
	test_exit=0; \
	if [ $$setup_ok -eq 1 ]; then \
		$(MAKE) e2e.multi.test || test_exit=$$?; \
		if [ $$test_exit -ne 0 ]; then $(MAKE) e2e.multi.diagnostics || true; fi; \
	else \
		test_exit=1; \
		$(MAKE) e2e.multi.diagnostics || true; \
	fi; \
	$(MAKE) e2e.multi.down || true; \
	exit $$test_exit

# ---------------------------------------------------------------------------
# Setup targets
# ---------------------------------------------------------------------------

.PHONY: e2e.multi.setup
e2e.multi.setup: ## All setup: clusters + prerequisites + install + configure
	@$(MAKE) e2e.multi.setup-clusters
	@$(MAKE) e2e.multi.setup-prerequisites
	@$(MAKE) e2e.multi.setup-install
	@$(MAKE) e2e.multi.setup-configure
	@$(call log_success, Multi-cluster e2e setup complete)

.PHONY: e2e.multi.setup-clusters
e2e.multi.setup-clusters: ## Create all four k3d clusters (CP, DP, WP, OP)
	@$(call log_info, Creating CP cluster '$(E2E_MC_CP_CLUSTER_NAME)')
	k3d cluster create --config $(E2E_MC_K3D_DIR)/config-cp.yaml
	$(call e2e_wait_nodes_ready,--context $(E2E_MC_CP_KUBECONTEXT),CP)
	@$(call log_info, Creating DP cluster '$(E2E_MC_DP_CLUSTER_NAME)')
	k3d cluster create --config $(E2E_MC_K3D_DIR)/config-dp.yaml
	$(call e2e_wait_nodes_ready,--context $(E2E_MC_DP_KUBECONTEXT),DP)
	@$(call log_info, Creating WP cluster '$(E2E_MC_WP_CLUSTER_NAME)')
	k3d cluster create --config $(E2E_MC_K3D_DIR)/config-wp.yaml
	$(call e2e_wait_nodes_ready,--context $(E2E_MC_WP_KUBECONTEXT),WP)
	@$(call log_info, Creating OP cluster '$(E2E_MC_OP_CLUSTER_NAME)')
	k3d cluster create --config $(E2E_MC_K3D_DIR)/config-op.yaml
	$(call e2e_wait_nodes_ready,--context $(E2E_MC_OP_KUBECONTEXT),OP)
	@$(call log_info, Applying CoreDNS rewrites)
	$(E2E_MC_CP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/coredns-custom-cp.yaml
	$(E2E_MC_DP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/coredns-custom-dp.yaml
	$(E2E_MC_OP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/coredns-custom-op.yaml
	@# Restart CoreDNS in each cluster that received a custom rewrite so the
	@# new ConfigMap keys are loaded immediately rather than waiting for the
	@# volume-sync propagation delay (up to 120s).
	$(E2E_MC_CP_KUBECTL) -n kube-system rollout restart deployment/coredns
	$(E2E_MC_DP_KUBECTL) -n kube-system rollout restart deployment/coredns
	$(E2E_MC_OP_KUBECTL) -n kube-system rollout restart deployment/coredns
	$(E2E_MC_CP_KUBECTL) -n kube-system rollout status deployment/coredns --timeout=60s
	$(E2E_MC_DP_KUBECTL) -n kube-system rollout status deployment/coredns --timeout=60s
	$(E2E_MC_OP_KUBECTL) -n kube-system rollout status deployment/coredns --timeout=60s
	@$(call log_success, All four k3d clusters created)

.PHONY: e2e.multi.setup-prerequisites
e2e.multi.setup-prerequisites: ## Install prerequisites into each cluster
	@$(call log_info, === CP cluster prerequisites ===)
	$(E2E_MC_CP_KUBECTL) apply --server-side \
		-f https://github.com/kubernetes-sigs/gateway-api/releases/download/$(GATEWAY_API_VERSION)/standard-install.yaml
	$(call e2e_helm_retry,$(E2E_MC_CP_HELM) upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
		--namespace cert-manager --create-namespace \
		--version $(CERT_MANAGER_VERSION) --set crds.enabled=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_CP_HELM) upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
		--namespace external-secrets --create-namespace \
		--version $(ESO_VERSION) --set installCRDs=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_CP_HELM) upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
		--version $(KGATEWAY_VERSION))
	$(call e2e_helm_retry,$(E2E_MC_CP_HELM) upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
		--namespace $(E2E_CP_NS) --create-namespace \
		--version $(KGATEWAY_VERSION) \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(E2E_MC_CP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/secretstore.yaml
	@$(call log_info, === DP cluster prerequisites ===)
	$(E2E_MC_DP_KUBECTL) apply --server-side \
		-f https://github.com/kubernetes-sigs/gateway-api/releases/download/$(GATEWAY_API_VERSION)/standard-install.yaml
	$(call e2e_helm_retry,$(E2E_MC_DP_HELM) upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
		--namespace cert-manager --create-namespace \
		--version $(CERT_MANAGER_VERSION) --set crds.enabled=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_DP_HELM) upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
		--namespace external-secrets --create-namespace \
		--version $(ESO_VERSION) --set installCRDs=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_DP_HELM) upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
		--version $(KGATEWAY_VERSION))
	$(call e2e_helm_retry,$(E2E_MC_DP_HELM) upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
		--namespace $(E2E_DP_NS) --create-namespace \
		--version $(KGATEWAY_VERSION) \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(E2E_MC_DP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/secretstore.yaml
	@$(call log_info, === WP cluster prerequisites ===)
	$(call e2e_helm_retry,$(E2E_MC_WP_HELM) upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
		--namespace cert-manager --create-namespace \
		--version $(CERT_MANAGER_VERSION) --set crds.enabled=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	@# ESO CRDs are required in WP cluster so the WorkflowRun controller can create
	@# ExternalSecret resources in the workflows-<cpNs> namespace before build jobs run.
	$(call e2e_helm_retry,$(E2E_MC_WP_HELM) upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
		--namespace external-secrets --create-namespace \
		--version $(ESO_VERSION) --set installCRDs=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(E2E_MC_WP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/secretstore.yaml
	@$(call log_info, === OP cluster prerequisites ===)
	$(E2E_MC_OP_KUBECTL) apply --server-side \
		-f https://github.com/kubernetes-sigs/gateway-api/releases/download/$(GATEWAY_API_VERSION)/standard-install.yaml
	$(call e2e_helm_retry,$(E2E_MC_OP_HELM) upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
		--namespace cert-manager --create-namespace \
		--version $(CERT_MANAGER_VERSION) --set crds.enabled=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_OP_HELM) upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
		--version $(KGATEWAY_VERSION))
	$(call e2e_helm_retry,$(E2E_MC_OP_HELM) upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
		--namespace $(E2E_OP_NS) --create-namespace \
		--version $(KGATEWAY_VERSION) \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	$(call e2e_helm_retry,$(E2E_MC_OP_HELM) upgrade --install external-secrets oci://ghcr.io/external-secrets/charts/external-secrets \
		--namespace external-secrets --create-namespace \
		--version $(ESO_VERSION) --set installCRDs=true \
		--wait --timeout $(E2E_SETUP_TIMEOUT))
	@$(call log_success, Prerequisites installed in all clusters)

.PHONY: e2e.multi.setup-install
e2e.multi.setup-install: ## Install all planes into their respective clusters via Helm
	@$(MAKE) _e2e.mc.install-thunder
	@$(MAKE) _e2e.mc.install-cp
	@$(MAKE) _e2e.mc.install-dp
	@$(MAKE) _e2e.mc.install-openbao
	@$(MAKE) _e2e.mc.install-wp
	@$(MAKE) _e2e.mc.install-op
	@$(MAKE) _e2e.mc.install-fluent-bit
	@$(call log_success, All planes installed)

.PHONY: e2e.multi.setup-configure
e2e.multi.setup-configure: ## Apply default resources, register planes, link observability
	@$(call log_info, Applying default resources)
	$(E2E_MC_CP_KUBECTL) label namespace default openchoreo.dev/control-plane=true --overwrite
	yq '(select(.kind == "ClusterWorkflow").spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-token-url").value) = "http://host.k3d.internal:38080/oauth2/token" | \
	    (select(.kind == "ClusterWorkflow").spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-host-header").value) = "thunder.e2e-mc-cp.local"' \
	    $(PROJECT_DIR)/samples/getting-started/all.yaml | $(E2E_MC_CP_KUBECTL) apply -f -
	@$(MAKE) _e2e.mc.configure-dp
	@$(MAKE) _e2e.mc.configure-wp
	@$(MAKE) _e2e.mc.configure-op
	@$(MAKE) _e2e.mc.link-observability
	@$(call log_info, Waiting for CP controller-manager webhook to be ready)
	@until $(E2E_MC_CP_KUBECTL) get endpoints controller-manager-webhook-service \
		-n $(E2E_CP_NS) -o jsonpath='{.subsets[0].addresses[0].ip}' 2>/dev/null | grep -q .; \
		do sleep 3; done
	@$(call log_success, Multi-cluster e2e configuration complete)

# ---------------------------------------------------------------------------
# Internal install targets
# ---------------------------------------------------------------------------

.PHONY: _e2e.mc.install-thunder
_e2e.mc.install-thunder:
	@# ThunderID requires a valid /etc/machine-id on the node
	docker exec k3d-$(E2E_MC_CP_CLUSTER_NAME)-server-0 sh -c \
		"cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
	@$(call log_info, Installing ThunderID $(THUNDER_VERSION))
	@# values-thunder-portal.yaml is layered in unconditionally: e2e installs the
	@# control plane with backstage.enabled=false, but e2e.setup-ui switches the
	@# portal on later against an already-bootstrapped ThunderID, whose bootstrap
	@# hook runs on first install only. The e2e values file follows it so this
	@# cluster's own origins still win.
	$(E2E_MC_CP_HELM) upgrade --install thunder oci://ghcr.io/thunder-id/helm-charts/thunderid \
		--namespace thunder --create-namespace \
		--version $(THUNDER_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-thunder.yaml \
		--values $(PROJECT_DIR)/install/k3d/common/values-thunder-portal.yaml \
		--values $(E2E_MC_K3D_DIR)/values-thunder.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)

.PHONY: _e2e.mc.install-cp
_e2e.mc.install-cp:
	$(call e2e_pull_secret,$(E2E_MC_CP_KUBECTL),$(E2E_CP_NS))
	@$(call log_info, Installing Control Plane)
	$(E2E_MC_CP_HELM) upgrade --install openchoreo-control-plane $(E2E_CP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_CP_NS) --create-namespace \
		--values $(E2E_MC_K3D_DIR)/values-cp.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_mc_patch_gateway,$(E2E_MC_CP_KUBECONTEXT),$(E2E_CP_NS))
	$(E2E_MC_CP_KUBECTL) wait -n $(E2E_CP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all
	@$(call log_info, Waiting for cluster-gateway CA)
	$(E2E_MC_CP_KUBECTL) wait -n $(E2E_CP_NS) \
		--for=condition=Ready certificate/cluster-gateway-ca --timeout=$(E2E_SETUP_TIMEOUT)
	@$(E2E_MC_CP_KUBECTL) get secret cluster-gateway-ca -n $(E2E_CP_NS) \
		-o jsonpath='{.data.ca\.crt}' | base64 -d | \
	$(E2E_MC_CP_KUBECTL) create configmap cluster-gateway-ca \
		--from-file=ca.crt=/dev/stdin \
		-n $(E2E_CP_NS) \
		--dry-run=client -o yaml | $(E2E_MC_CP_KUBECTL) apply -f -

.PHONY: _e2e.mc.install-dp
_e2e.mc.install-dp:
	$(call e2e_copy_gateway_certs_cross_cluster,$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_DP_KUBECONTEXT),$(E2E_DP_NS))
	@# Fluent Bit (installed later in the DP cluster) mounts /etc/machine-id as
	@# a hostPath volume — seed it on the node so the init container doesn't block.
	docker exec k3d-$(E2E_MC_DP_CLUSTER_NAME)-server-0 sh -c \
		"[ -f /etc/machine-id ] || cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
	$(call e2e_pull_secret,$(E2E_MC_DP_KUBECTL),$(E2E_DP_NS))
	@$(call log_info, Installing Data Plane)
	$(E2E_MC_DP_HELM) upgrade --install openchoreo-data-plane $(E2E_DP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_DP_NS) --create-namespace \
		--values $(E2E_MC_K3D_DIR)/values-dp.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_mc_patch_gateway,$(E2E_MC_DP_KUBECONTEXT),$(E2E_DP_NS))
	$(E2E_MC_DP_KUBECTL) wait -n $(E2E_DP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

.PHONY: _e2e.mc.install-openbao
_e2e.mc.install-openbao:
	@# Install OpenBao in CP, DP, WP, and OP clusters (per install/k3d/multi-cluster/README.md).
	@# WP needs OpenBao so the Secret API's PushSecret can write git build
	@# credentials into the workflow plane's ClusterSecretStore (the private-repo
	@# build resolves repository.secretRef from there).
	@$(call log_info, Installing OpenBao in CP cluster)
	$(E2E_MC_CP_HELM) upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
		--namespace openbao --create-namespace \
		--version $(OPENBAO_CHART_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-openbao.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_openbao,$(E2E_MC_CP_KUBECTL))
	@$(call log_info, Replacing fake ClusterSecretStore with openbao-backed default in CP)
	$(E2E_MC_CP_KUBECTL) delete clustersecretstore default --ignore-not-found
	$(E2E_MC_CP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openbao-secretstore.yaml
	@$(call log_info, Installing OpenBao in DP cluster \(required for ClusterSecretStore\))
	$(E2E_MC_DP_HELM) upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
		--namespace openbao --create-namespace \
		--version $(OPENBAO_CHART_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-openbao.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_openbao,$(E2E_MC_DP_KUBECTL))
	@$(call log_info, Replacing fake ClusterSecretStore with openbao-backed default in DP)
	$(E2E_MC_DP_KUBECTL) delete clustersecretstore default --ignore-not-found
	$(E2E_MC_DP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openbao-secretstore.yaml
	@$(call log_info, Installing OpenBao in WP cluster \(backs the workflow-plane ClusterSecretStore\))
	$(E2E_MC_WP_HELM) upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
		--namespace openbao --create-namespace \
		--version $(OPENBAO_CHART_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-openbao.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_openbao,$(E2E_MC_WP_KUBECTL))
	@$(call log_info, Replacing fake ClusterSecretStore with openbao-backed default in WP)
	$(E2E_MC_WP_KUBECTL) delete clustersecretstore default --ignore-not-found
	$(E2E_MC_WP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openbao-secretstore.yaml

.PHONY: _e2e.mc.install-wp
_e2e.mc.install-wp:
	$(call e2e_copy_gateway_certs_cross_cluster,$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_WP_KUBECONTEXT),$(E2E_WP_NS))
	@# Seed /etc/machine-id on the WP node for Fluent Bit (installed later).
	docker exec k3d-$(E2E_MC_WP_CLUSTER_NAME)-server-0 sh -c \
		"[ -f /etc/machine-id ] || cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
	@$(call log_info, Installing container registry)
	helm repo add twuni https://twuni.github.io/docker-registry.helm 2>/dev/null || true
	helm repo update twuni
	$(E2E_MC_WP_HELM) upgrade --install registry twuni/docker-registry \
		--namespace $(E2E_WP_NS) --create-namespace \
		--values $(PROJECT_DIR)/install/k3d/single-cluster/values-registry.yaml
	$(call e2e_pull_secret,$(E2E_MC_WP_KUBECTL),$(E2E_WP_NS))
	@$(call log_info, Installing Workflow Plane)
	$(E2E_MC_WP_HELM) upgrade --install openchoreo-workflow-plane $(E2E_WP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_WP_NS) --create-namespace \
		--values $(E2E_MC_K3D_DIR)/values-wp.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(E2E_MC_WP_KUBECTL) wait -n $(E2E_WP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

.PHONY: _e2e.mc.install-op
_e2e.mc.install-op:
	$(call e2e_copy_gateway_certs_cross_cluster,$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_OP_KUBECONTEXT),$(E2E_OP_NS))
	@# Fluent Bit mounts /etc/machine-id as a hostPath volume to tag log entries.
	@# k3d node containers don't have this file — seed it before the observability
	@# modules install so the Fluent Bit DaemonSet init container doesn't block.
	docker exec k3d-$(E2E_MC_OP_CLUSTER_NAME)-server-0 sh -c \
		"[ -f /etc/machine-id ] || cat /proc/sys/kernel/random/uuid | tr -d '-' > /etc/machine-id"
	@$(call log_info, Creating OP cluster namespace and base secrets)
	@$(E2E_MC_OP_KUBECTL) create namespace $(E2E_OP_NS) --dry-run=client -o yaml | $(E2E_MC_OP_KUBECTL) apply -f -
	@$(E2E_MC_OP_KUBECTL) create secret generic observer-secret \
		-n $(E2E_OP_NS) \
		--from-literal=UID_RESOLVER_OAUTH_CLIENT_SECRET="openchoreo-observer-resource-reader-client-secret" \
		--dry-run=client -o yaml | $(E2E_MC_OP_KUBECTL) apply -f -
	@$(call log_info, Installing OpenBao in OP cluster \(required for ExternalSecret → opensearch/openobserve-admin-credentials\))
	$(E2E_MC_OP_HELM) upgrade --install openbao oci://ghcr.io/openbao/charts/openbao \
		--namespace openbao --create-namespace \
		--version $(OPENBAO_CHART_VERSION) \
		--values $(PROJECT_DIR)/install/k3d/common/values-openbao.yaml \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_openbao,$(E2E_MC_OP_KUBECTL))
	@$(call log_info, Creating ClusterSecretStore and ExternalSecrets for opensearch/openobserve-admin-credentials)
	$(E2E_MC_OP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openbao-secretstore.yaml
	$(E2E_MC_OP_KUBECTL) wait --for=condition=Ready clustersecretstore/default --timeout=$(E2E_SETUP_TIMEOUT)
	$(E2E_MC_OP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/opensearch-admin-externalsecret.yaml
	$(E2E_MC_OP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/opensearch-traces-users-externalsecret.yaml
	$(E2E_MC_OP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openobserve-admin-externalsecret.yaml
	@$(call log_info, Waiting for opensearch/openobserve-admin-credentials secrets to be ready)
	$(E2E_MC_OP_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=Ready externalsecret/opensearch-admin-credentials --timeout=60s
	$(E2E_MC_OP_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=Ready externalsecret/opensearch-traces-users --timeout=60s
	$(E2E_MC_OP_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=Ready externalsecret/openobserve-admin-credentials --timeout=60s
	$(call e2e_pull_secret,$(E2E_MC_OP_KUBECTL),$(E2E_OP_NS))
	@$(call log_info, Installing Observability Plane)
	$(E2E_MC_OP_HELM) upgrade --install openchoreo-observability-plane $(E2E_OP_CHART) \
		$(E2E_HELM_DEP_UPDATE) \
		$(E2E_IMAGE_REGISTRY_VALUES) \
		$(E2E_PULL_SECRET_VALUES) \
		--namespace $(E2E_OP_NS) --create-namespace \
		--values $(E2E_MC_K3D_DIR)/values-op.yaml \
		--timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_mc_patch_gateway,$(E2E_MC_OP_KUBECONTEXT),$(E2E_OP_NS))
	@# Logs module — https://github.com/openchoreo/community-modules/blob/main/observability-logs-openobserve/README.md
	@# common.openObserveStream must match the chart's HTTPRoute
	@# (/api/default/container-logs/_json), which is what lets the DP/WP Fluent Bit
	@# legs (_e2e.mc.install-fluent-bit) reach OpenObserve through the shared
	@# kgateway HTTP listener (host.k3d.internal:31080) instead of a dedicated
	@# TLS-passthrough port like the OpenSearch module needed.
	@$(call log_info, Installing logs module \(OpenObserve\))
	$(E2E_MC_OP_HELM) upgrade --install observability-logs-openobserve \
		$(HELM_OCI_REGISTRY)/observability-logs-openobserve \
		--version $(OBSERVABILITY_LOGS_OPENOBSERVE_VERSION) \
		--namespace $(E2E_OP_NS) \
		--values $(E2E_MC_K3D_DIR)/values-op-modules.yaml \
		--set common.openObserveStream=container-logs \
		--set-json 'common.httpRouteHostnames=["host.k3d.internal"]' \
		--set fluent-bit.enabled=true \
		--set fluentBitCustomizations.clusterInstance=$(E2E_MC_OP_CLUSTER_NAME) \
		--wait --wait-for-jobs --timeout $(E2E_SETUP_TIMEOUT)
	@# OpenObserve stores the stream as "container_logs" (hyphen -> underscore),
	@# so the adapter must query that name even though ingest/HTTPRoute use the
	@# hyphenated one above. This env override takes precedence over envFrom.
	$(E2E_MC_OP_KUBECTL) set env deployment/logs-adapter-openobserve -n $(E2E_OP_NS) \
		OPENOBSERVE_STREAM=container_logs
	$(E2E_MC_OP_KUBECTL) rollout status deployment/logs-adapter-openobserve -n $(E2E_OP_NS) --timeout=60s
	$(call e2e_mc_op_settle,tracing module install)
	@# Tracing module stays on OpenSearch (the OpenObserve tracing module has no
	@# multi-cluster receiver/exporter mode yet — its OTel Collector always exports
	@# to a same-cluster OpenObserve with no endpoint override). Use the chart's
	@# bundled standalone (non-HA, single-node) OpenSearch — the defaults
	@# (openSearch.enabled=true / openSearchCluster.enabled=false) — now that the
	@# logs module no longer stands up a shared operator-managed cluster for it to
	@# attach to; this also drops the opensearch-operator install entirely.
	@# Multi-cluster receiver mode — per observability-tracing-opensearch README
	$(E2E_MC_OP_HELM) upgrade --install observability-traces-opensearch \
		$(HELM_OCI_REGISTRY)/observability-tracing-opensearch \
		--version $(OBSERVABILITY_TRACES_OPENSEARCH_VERSION) \
		--namespace $(E2E_OP_NS) \
		--values $(E2E_MC_K3D_DIR)/values-op-modules.yaml \
		--set global.installationMode="multiClusterReceiver" \
		--set openSearchSetup.openSearchSecretName="opensearch-admin-credentials" \
		--set-json 'opentelemetryCollectorCustomizations.http.hostnames=["host.k3d.internal"]' \
		--wait --wait-for-jobs --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_mc_op_settle,metrics module install)
	@# Multi-cluster receiver mode — per observability-metrics-prometheus README
	$(E2E_MC_OP_HELM) upgrade --install observability-metrics-prometheus \
		$(HELM_OCI_REGISTRY)/observability-metrics-prometheus \
		--version $(OBSERVABILITY_METRICS_PROMETHEUS_VERSION) \
		--namespace $(E2E_OP_NS) \
		--values $(E2E_MC_K3D_DIR)/values-op-modules.yaml \
		--set global.installationMode="multiClusterReceiver" \
		--set-json 'prometheusCustomizations.http.hostnames=["host.k3d.internal"]' \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_metrics_prometheus,$(E2E_MC_OP_KUBECTL),$(E2E_OP_NS),prometheus-openchoreo-observability alertmanager-openchoreo-observability)
	$(E2E_MC_OP_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=available --timeout=$(E2E_SETUP_TIMEOUT) deployment --all

.PHONY: _e2e.mc.install-fluent-bit
_e2e.mc.install-fluent-bit:
	@# Install Fluent Bit in the DP and WP clusters so workload and build logs are
	@# shipped to OpenObserve in the OP cluster. Each cluster only enables Fluent Bit;
	@# the OpenObserve stack (setup, adapter) runs only in OP.
	@$(call log_info, Preparing observability namespaces and credentials in DP/WP clusters)
	$(E2E_MC_DP_KUBECTL) create namespace $(E2E_OP_NS) --dry-run=client -o yaml | $(E2E_MC_DP_KUBECTL) apply -f -
	$(E2E_MC_WP_KUBECTL) create namespace $(E2E_OP_NS) --dry-run=client -o yaml | $(E2E_MC_WP_KUBECTL) apply -f -
	@# DP cluster has OpenBao — create openobserve-admin-credentials via ExternalSecret
	$(E2E_MC_DP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/openobserve-admin-externalsecret.yaml
	$(E2E_MC_DP_KUBECTL) wait -n $(E2E_OP_NS) \
		--for=condition=Ready externalsecret/openobserve-admin-credentials --timeout=60s
	@# WP cluster has no ClusterSecretStore — create secret directly
	@$(E2E_MC_WP_KUBECTL) create secret generic openobserve-admin-credentials \
		-n $(E2E_OP_NS) \
		--from-literal=ZO_ROOT_USER_EMAIL="admin@openchoreo.localhost" \
		--from-literal=ZO_ROOT_USER_PASSWORD="ThisIsTheOpenObservePassword1!" \
		--dry-run=client -o yaml | $(E2E_MC_WP_KUBECTL) apply -f -
	@# Fluent Bit routes logs through the OP cluster's shared kgateway HTTP listener
	@# (port 31080 → 11080), matched by the logs module's own HTTPRoute for the
	@# container-logs stream (see the comment in _e2e.mc.install-op). No TLS
	@# passthrough is needed since OpenObserve talks plain HTTP.
	@$(call log_info, Installing Fluent Bit in DP cluster)
	$(E2E_MC_DP_HELM) upgrade --install observability-logs-openobserve \
		$(HELM_OCI_REGISTRY)/observability-logs-openobserve \
		--version $(OBSERVABILITY_LOGS_OPENOBSERVE_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set openobserve-standalone.enabled=false \
		--set openObserveSetup.enabled=false \
		--set adapter.enabled=false \
		--set fluent-bit.enabled=true \
		--set fluentBitCustomizations.clusterInstance=$(E2E_MC_DP_CLUSTER_NAME) \
		--set common.openObserveStream=container-logs \
		--set common.openObserveHost=host.k3d.internal \
		--set common.openObservePort=31080 \
		--set common.openObserveTlsEnabled=false \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	@$(call log_info, Installing Fluent Bit in WP cluster)
	$(E2E_MC_WP_HELM) upgrade --install observability-logs-openobserve \
		$(HELM_OCI_REGISTRY)/observability-logs-openobserve \
		--version $(OBSERVABILITY_LOGS_OPENOBSERVE_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set openobserve-standalone.enabled=false \
		--set openObserveSetup.enabled=false \
		--set adapter.enabled=false \
		--set fluent-bit.enabled=true \
		--set fluentBitCustomizations.clusterInstance=$(E2E_MC_WP_CLUSTER_NAME) \
		--set common.openObserveStream=container-logs \
		--set common.openObserveHost=host.k3d.internal \
		--set common.openObservePort=31080 \
		--set common.openObserveTlsEnabled=false \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	@# Install metrics exporter in DP and WP clusters — per observability-metrics-prometheus README.
	@# Deploys PrometheusAgent to scrape local metrics and forward to OP cluster's receiver
	@# via remote write on host.k3d.internal:31080 (OP kgateway HTTP port).
	@$(call log_info, Installing metrics exporter in DP cluster)
	$(E2E_MC_DP_HELM) upgrade --install observability-metrics-prometheus \
		$(HELM_OCI_REGISTRY)/observability-metrics-prometheus \
		--version $(OBSERVABILITY_METRICS_PROMETHEUS_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set global.installationMode="multiClusterExporter" \
		--set prometheusCustomizations.http.observabilityPlaneUrl="http://host.k3d.internal:31080/api/v1/write" \
		--set kube-prometheus-stack.prometheus.enabled=false \
		--set kube-prometheus-stack.alertmanager.enabled=false \
		--set-json 'kube-prometheus-stack.kubelet.serviceMonitor.authorization=null' \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_metrics_prometheus,$(E2E_MC_DP_KUBECTL),$(E2E_OP_NS),prom-agent-openchoreo-prometheus-agent)
	@$(call log_info, Installing metrics exporter in WP cluster)
	$(E2E_MC_WP_HELM) upgrade --install observability-metrics-prometheus \
		$(HELM_OCI_REGISTRY)/observability-metrics-prometheus \
		--version $(OBSERVABILITY_METRICS_PROMETHEUS_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set global.installationMode="multiClusterExporter" \
		--set prometheusCustomizations.http.observabilityPlaneUrl="http://host.k3d.internal:31080/api/v1/write" \
		--set kube-prometheus-stack.prometheus.enabled=false \
		--set kube-prometheus-stack.alertmanager.enabled=false \
		--set-json 'kube-prometheus-stack.kubelet.serviceMonitor.authorization=null' \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	$(call e2e_wait_metrics_prometheus,$(E2E_MC_WP_KUBECTL),$(E2E_OP_NS),prom-agent-openchoreo-prometheus-agent)
	@# Install tracing exporter in DP and WP clusters — per observability-tracing-opensearch README.
	@# Deploys OTel collector in exporter mode forwarding traces to OP cluster's receiver
	@# via host.k3d.internal:31080 (OP kgateway HTTP port in e2e).
	@$(call log_info, Installing tracing exporter in DP cluster)
	$(E2E_MC_DP_HELM) upgrade --install observability-traces-opensearch \
		$(HELM_OCI_REGISTRY)/observability-tracing-opensearch \
		--version $(OBSERVABILITY_TRACES_OPENSEARCH_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set global.installationMode="multiClusterExporter" \
		--set openSearch.enabled=false \
		--set openSearchCluster.enabled=false \
		--set openSearchSetup.enabled=false \
		--set adapter.enabled=false \
		--set-json 'opentelemetry-collector.extraEnvs=[]' \
		--set opentelemetryCollectorCustomizations.http.observabilityPlaneUrl="http://host.k3d.internal:31080" \
		--set opentelemetryCollectorCustomizations.http.observabilityPlaneVirtualHost="opentelemetry.observability.openchoreo.localhost" \
		--wait --timeout $(E2E_SETUP_TIMEOUT)
	@$(call log_info, Installing tracing exporter in WP cluster)
	$(E2E_MC_WP_HELM) upgrade --install observability-traces-opensearch \
		$(HELM_OCI_REGISTRY)/observability-tracing-opensearch \
		--version $(OBSERVABILITY_TRACES_OPENSEARCH_VERSION) \
		--namespace $(E2E_OP_NS) \
		--set global.installationMode="multiClusterExporter" \
		--set openSearch.enabled=false \
		--set openSearchCluster.enabled=false \
		--set openSearchSetup.enabled=false \
		--set adapter.enabled=false \
		--set-json 'opentelemetry-collector.extraEnvs=[]' \
		--set opentelemetryCollectorCustomizations.http.observabilityPlaneUrl="http://host.k3d.internal:31080" \
		--set opentelemetryCollectorCustomizations.http.observabilityPlaneVirtualHost="opentelemetry.observability.openchoreo.localhost" \
		--wait --timeout $(E2E_SETUP_TIMEOUT)

# ---------------------------------------------------------------------------
# Internal configure targets
# ---------------------------------------------------------------------------

.PHONY: _e2e.mc.configure-dp
_e2e.mc.configure-dp:
	@$(call log_info, Registering DataPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_DP_KUBECONTEXT),$(E2E_DP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/dataplane.yaml)
	@$(call log_info, Registering ClusterDataPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_DP_KUBECONTEXT),$(E2E_DP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/clusterdataplane.yaml)
	@$(call log_info, Creating internal gateway)
	$(E2E_MC_DP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/internal-gateway.yaml

.PHONY: _e2e.mc.configure-wp
_e2e.mc.configure-wp:
	@$(call log_info, Registering WorkflowPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_WP_KUBECONTEXT),$(E2E_WP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/workflowplane.yaml)
	@$(call log_info, Registering ClusterWorkflowPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_WP_KUBECONTEXT),$(E2E_WP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/clusterworkflowplane.yaml)
	@$(call log_info, Applying ClusterWorkflowTemplates used by the builder workflows)
	@# ClusterWorkflowTemplates are Argo Workflows resources — apply to the WP cluster
	@# where the Argo Workflows controller and its CRDs actually live.
	$(E2E_MC_WP_KUBECTL) apply -f $(PROJECT_DIR)/samples/getting-started/workflow-templates/checkout-source.yaml
	$(E2E_MC_WP_KUBECTL) apply -f $(PROJECT_DIR)/samples/getting-started/workflow-templates.yaml
	@# e2e-mc-specific templates override the shared samples: registry port 30082 (WP cluster)
	@# and CP gateway port 38080 instead of the single-cluster e2e ports.
	$(E2E_MC_WP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/workflow-templates/publish-image-e2e-mc.yaml
	$(E2E_MC_WP_KUBECTL) apply -f $(E2E_MC_K3D_DIR)/workflow-templates/generate-workload-e2e-mc.yaml

.PHONY: _e2e.mc.configure-op
_e2e.mc.configure-op:
	@$(call log_info, Registering ObservabilityPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_OP_KUBECONTEXT),$(E2E_OP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/observabilityplane.yaml)
	@$(call log_info, Registering ClusterObservabilityPlane)
	$(call e2e_register_plane_cross_cluster,$(E2E_MC_OP_KUBECONTEXT),$(E2E_OP_NS),$(E2E_MC_CP_KUBECONTEXT),$(E2E_MC_K3D_DIR)/clusterobservabilityplane.yaml)

.PHONY: _e2e.mc.link-observability
_e2e.mc.link-observability:
	@$(call log_info, Linking ObservabilityPlane to other planes)
	$(E2E_MC_CP_KUBECTL) patch clusterdataplane default --type merge \
		-p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
	$(E2E_MC_CP_KUBECTL) patch clusterdataplane e2e-shared --type merge \
		-p '{"spec":{"observabilityPlaneRef":{"kind":"ClusterObservabilityPlane","name":"default"}}}'
	$(E2E_MC_CP_KUBECTL) patch workflowplane default -n default --type merge \
		-p '{"spec":{"observabilityPlaneRef":{"kind":"ObservabilityPlane","name":"default"}}}'

# ---------------------------------------------------------------------------
# Test target
# ---------------------------------------------------------------------------

# Tier-4 suites that accept the multi-cluster kubecontext flags.
# Scoped explicitly rather than using suites/... to avoid passing unknown flags
# to tier1/tier2 suite binaries that don't define --e2e.{dp,wp,op}-kubecontext.
E2E_MC_SUITES := \
	$(E2E_DIR)/suites/observability \
	$(E2E_DIR)/suites/alerts \
	$(E2E_DIR)/suites/build \
	$(E2E_DIR)/suites/gitops

.PHONY: e2e.multi.test
e2e.multi.test: ## Run tier3 multi-cluster e2e suites (set E2E_LABEL_FILTER to scope further)
	@$(call log_info, Running multi-cluster e2e tests$(if $(E2E_GINKGO_LABEL_FLAG), with label filter '$(E2E_LABEL_FILTER)'))
	@# -p 1: serialize suites to avoid overcommitting the 4-vCPU runner.
	go test -p 1 $(E2E_MC_SUITES) -v -ginkgo.v -timeout $(E2E_TEST_TIMEOUT) \
		--e2e.kubecontext=$(E2E_MC_CP_KUBECONTEXT) \
		--e2e.dp-kubecontext=$(E2E_MC_DP_KUBECONTEXT) \
		--e2e.wp-kubecontext=$(E2E_MC_WP_KUBECONTEXT) \
		--e2e.op-kubecontext=$(E2E_MC_OP_KUBECONTEXT) \
		$(E2E_GINKGO_LABEL_FLAG)

# ---------------------------------------------------------------------------
# Utility targets
# ---------------------------------------------------------------------------

.PHONY: e2e.multi.status
e2e.multi.status: ## Check status of all planes and agent connections across all clusters
	@for ctx in $(E2E_MC_CP_KUBECONTEXT) $(E2E_MC_DP_KUBECONTEXT) $(E2E_MC_WP_KUBECONTEXT) $(E2E_MC_OP_KUBECONTEXT); do \
		echo ""; \
		echo "=== Pods in $$ctx ==="; \
		kubectl --context $$ctx get pods -A; \
	done
	@echo ""
	@echo "=== Plane Resources (CP cluster) ==="
	$(E2E_MC_CP_KUBECTL) get clusterdataplane,clusterworkflowplane,clusterobservabilityplane 2>/dev/null || true
	@echo ""
	@echo "=== Agent Connections ==="
	@echo "--- DP ---"; \
	$(E2E_MC_DP_KUBECTL) logs -n $(E2E_DP_NS) -l app=cluster-agent --tail=3 2>/dev/null || echo "(no agent)"
	@echo "--- WP ---"; \
	$(E2E_MC_WP_KUBECTL) logs -n $(E2E_WP_NS) -l app=cluster-agent --tail=3 2>/dev/null || echo "(no agent)"
	@echo "--- OP ---"; \
	$(E2E_MC_OP_KUBECTL) logs -n $(E2E_OP_NS) -l app=cluster-agent --tail=3 2>/dev/null || echo "(no agent)"

.PHONY: e2e.multi.diagnostics
e2e.multi.diagnostics: ## Collect logs, events, and resource dumps from all four clusters
	@$(call log_info, Collecting multi-cluster diagnostics to $(E2E_MC_DIAGNOSTICS_DIR))
	@mkdir -p $(E2E_MC_DIAGNOSTICS_DIR)
	@for ns in $(E2E_CP_NS) default; do \
		$(E2E_MC_CP_KUBECTL) get pods -n $$ns -o wide > $(E2E_MC_DIAGNOSTICS_DIR)/cp-pods-$$ns.txt 2>&1 || true; \
		$(E2E_MC_CP_KUBECTL) get events -n $$ns --sort-by=.lastTimestamp > $(E2E_MC_DIAGNOSTICS_DIR)/cp-events-$$ns.txt 2>&1 || true; \
		for pod in $$($(E2E_MC_CP_KUBECTL) get pods -n $$ns -o jsonpath='{.items[*].metadata.name}' 2>/dev/null); do \
			$(E2E_MC_CP_KUBECTL) logs $$pod -n $$ns --all-containers --tail=$(E2E_DIAGNOSTICS_LOG_TAIL) > $(E2E_MC_DIAGNOSTICS_DIR)/cp-logs-$$ns-$$pod.txt 2>&1 || true; \
		done; \
	done
	@for plane_ctx in $(E2E_MC_DP_KUBECONTEXT):dp:$(E2E_DP_NS) \
	                  $(E2E_MC_WP_KUBECONTEXT):wp:$(E2E_WP_NS) \
	                  $(E2E_MC_OP_KUBECONTEXT):op:$(E2E_OP_NS); do \
		ctx=$$(echo $$plane_ctx | cut -d: -f1); \
		prefix=$$(echo $$plane_ctx | cut -d: -f2); \
		ns=$$(echo $$plane_ctx | cut -d: -f3); \
		kubectl --context $$ctx get pods -n $$ns -o wide > $(E2E_MC_DIAGNOSTICS_DIR)/$$prefix-pods.txt 2>&1 || true; \
		kubectl --context $$ctx get events -n $$ns --sort-by=.lastTimestamp > $(E2E_MC_DIAGNOSTICS_DIR)/$$prefix-events.txt 2>&1 || true; \
		kubectl --context $$ctx describe nodes > $(E2E_MC_DIAGNOSTICS_DIR)/$$prefix-nodes.txt 2>&1 || true; \
		kubectl --context $$ctx top nodes > $(E2E_MC_DIAGNOSTICS_DIR)/$$prefix-top-nodes.txt 2>&1 || true; \
		for pod in $$(kubectl --context $$ctx get pods -n $$ns -o jsonpath='{.items[*].metadata.name}' 2>/dev/null); do \
			kubectl --context $$ctx logs $$pod -n $$ns --all-containers --tail=$(E2E_DIAGNOSTICS_LOG_TAIL) > $(E2E_MC_DIAGNOSTICS_DIR)/$$prefix-logs-$$pod.txt 2>&1 || true; \
		done; \
	done
	@$(E2E_MC_CP_KUBECTL) get clusterdataplane,clusterworkflowplane,clusterobservabilityplane -o yaml > $(E2E_MC_DIAGNOSTICS_DIR)/plane-resources.yaml 2>&1 || true
	@$(E2E_MC_CP_KUBECTL) get component,componentrelease,releasebinding,renderedrelease -A -o yaml > $(E2E_MC_DIAGNOSTICS_DIR)/release-chain.yaml 2>&1 || true
	@# Build/workflow state: WorkflowRuns (per-test CP namespaces) and the Argo
	@# Workflows + build pods (per-test WP "workflows-*" namespaces) — not covered
	@# by the fixed plane namespaces above, but the usual tier3 failure point.
	@$(E2E_MC_CP_KUBECTL) get workflowrun -A -o yaml > $(E2E_MC_DIAGNOSTICS_DIR)/cp-workflowruns.yaml 2>&1 || true
	@kubectl --context $(E2E_MC_WP_KUBECONTEXT) get workflows.argoproj.io -A -o yaml > $(E2E_MC_DIAGNOSTICS_DIR)/wp-argo-workflows.yaml 2>&1 || true
	@for ns in $$(kubectl --context $(E2E_MC_WP_KUBECONTEXT) get ns -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null | grep '^workflows-'); do \
		kubectl --context $(E2E_MC_WP_KUBECONTEXT) get pods -n $$ns -o wide > $(E2E_MC_DIAGNOSTICS_DIR)/wp-$$ns-pods.txt 2>&1 || true; \
		kubectl --context $(E2E_MC_WP_KUBECONTEXT) get events -n $$ns --sort-by=.lastTimestamp > $(E2E_MC_DIAGNOSTICS_DIR)/wp-$$ns-events.txt 2>&1 || true; \
		kubectl --context $(E2E_MC_WP_KUBECONTEXT) describe pods -n $$ns > $(E2E_MC_DIAGNOSTICS_DIR)/wp-$$ns-describe.txt 2>&1 || true; \
		for pod in $$(kubectl --context $(E2E_MC_WP_KUBECONTEXT) get pods -n $$ns -o jsonpath='{.items[*].metadata.name}' 2>/dev/null); do \
			kubectl --context $(E2E_MC_WP_KUBECONTEXT) logs $$pod -n $$ns --all-containers --tail=$(E2E_DIAGNOSTICS_LOG_TAIL) > $(E2E_MC_DIAGNOSTICS_DIR)/wp-$$ns-logs-$$pod.txt 2>&1 || true; \
		done; \
	done
	@# Host-level resource usage of the k3d node containers. Captured from the
	@# runner (not via kubectl) so it works even when a cluster's API server is
	@# unresponsive — the CPU/memory-overcommit failure mode we most need to see.
	@docker stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.MemPerc}}' > $(E2E_MC_DIAGNOSTICS_DIR)/host-docker-stats.txt 2>&1 || true
	@{ free -m; echo; uptime; } > $(E2E_MC_DIAGNOSTICS_DIR)/host-memory.txt 2>&1 || true
	@$(call log_success, Diagnostics collected to $(E2E_MC_DIAGNOSTICS_DIR))

.PHONY: e2e.multi.down
e2e.multi.down: ## Delete all four k3d clusters
	@$(call log_info, Deleting all multi-cluster e2e k3d clusters)
	k3d cluster delete $(E2E_MC_CP_CLUSTER_NAME) || true
	k3d cluster delete $(E2E_MC_DP_CLUSTER_NAME) || true
	k3d cluster delete $(E2E_MC_WP_CLUSTER_NAME) || true
	k3d cluster delete $(E2E_MC_OP_CLUSTER_NAME) || true
	@$(call log_success, All multi-cluster e2e clusters deleted)
