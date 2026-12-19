// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	// +kubebuilder:scaffold:imports
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	ctrl "sigs.k8s.io/controller-runtime"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	gatewayClient "github.com/openriti-platform/openriti/internal/clients/gateway"
	kubernetesClient "github.com/openriti-platform/openriti/internal/clients/kubernetes"
	"github.com/openriti-platform/openriti/internal/controller"
	"github.com/openriti-platform/openriti/internal/controller/clustercomponenttype"
	"github.com/openriti-platform/openriti/internal/controller/clusterdataplane"
	"github.com/openriti-platform/openriti/internal/controller/clusterendpointtype"
	"github.com/openriti-platform/openriti/internal/controller/clusterobservabilityplane"
	"github.com/openriti-platform/openriti/internal/controller/clusterprojecttype"
	"github.com/openriti-platform/openriti/internal/controller/clusterresourcetype"
	"github.com/openriti-platform/openriti/internal/controller/clustertrait"
	"github.com/openriti-platform/openriti/internal/controller/clusterworkflow"
	"github.com/openriti-platform/openriti/internal/controller/clusterworkflowplane"
	"github.com/openriti-platform/openriti/internal/controller/component"
	"github.com/openriti-platform/openriti/internal/controller/componentrelease"
	"github.com/openriti-platform/openriti/internal/controller/componenttype"
	"github.com/openriti-platform/openriti/internal/controller/dataplane"
	"github.com/openriti-platform/openriti/internal/controller/deploymentpipeline"
	"github.com/openriti-platform/openriti/internal/controller/endpoint"
	"github.com/openriti-platform/openriti/internal/controller/endpointrelease"
	"github.com/openriti-platform/openriti/internal/controller/endpointreleasebinding"
	"github.com/openriti-platform/openriti/internal/controller/endpointtype"
	"github.com/openriti-platform/openriti/internal/controller/environment"
	"github.com/openriti-platform/openriti/internal/controller/observabilityalertrule"
	"github.com/openriti-platform/openriti/internal/controller/observabilityalertsnotificationchannel"
	"github.com/openriti-platform/openriti/internal/controller/observabilityplane"
	"github.com/openriti-platform/openriti/internal/controller/project"
	"github.com/openriti-platform/openriti/internal/controller/projectrelease"
	"github.com/openriti-platform/openriti/internal/controller/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/controller/projecttype"
	"github.com/openriti-platform/openriti/internal/controller/releasebinding"
	"github.com/openriti-platform/openriti/internal/controller/releaseline"
	"github.com/openriti-platform/openriti/internal/controller/renderedrelease"
	"github.com/openriti-platform/openriti/internal/controller/resource"
	"github.com/openriti-platform/openriti/internal/controller/resourcerelease"
	"github.com/openriti-platform/openriti/internal/controller/resourcereleasebinding"
	"github.com/openriti-platform/openriti/internal/controller/resourcetype"
	"github.com/openriti-platform/openriti/internal/controller/secretreference"
	"github.com/openriti-platform/openriti/internal/controller/trait"
	"github.com/openriti-platform/openriti/internal/controller/workflow"
	"github.com/openriti-platform/openriti/internal/controller/workflowplane"
	"github.com/openriti-platform/openriti/internal/controller/workflowrun"
	"github.com/openriti-platform/openriti/internal/controller/workload"
	argo "github.com/openriti-platform/openriti/internal/dataplane/kubernetes/types/argoproj.io/workflow/v1alpha1"
	ciliumv2 "github.com/openriti-platform/openriti/internal/dataplane/kubernetes/types/cilium.io/v2"
	esv1 "github.com/openriti-platform/openriti/internal/dataplane/kubernetes/types/externalsecrets/v1"
	csisecretv1 "github.com/openriti-platform/openriti/internal/dataplane/kubernetes/types/secretstorecsi/v1"
	"github.com/openriti-platform/openriti/internal/revision"
	"github.com/openriti-platform/openriti/internal/version"
	authzrolebindingwebhook "github.com/openriti-platform/openriti/internal/webhook/authzrolebinding"
	bindingrevisionwebhook "github.com/openriti-platform/openriti/internal/webhook/bindingrevision"
	clusterauthzrolebindingwebhook "github.com/openriti-platform/openriti/internal/webhook/clusterauthzrolebinding"
	clustercomponenttypewebhook "github.com/openriti-platform/openriti/internal/webhook/clustercomponenttype"
	clusterendpointtypewebhook "github.com/openriti-platform/openriti/internal/webhook/clusterendpointtype"
	clusterresourcetypewebhook "github.com/openriti-platform/openriti/internal/webhook/clusterresourcetype"
	clustertraitwebhook "github.com/openriti-platform/openriti/internal/webhook/clustertrait"
	clusterworkflowwebhook "github.com/openriti-platform/openriti/internal/webhook/clusterworkflow"
	componentwebhook "github.com/openriti-platform/openriti/internal/webhook/component"
	componentreleasewebhook "github.com/openriti-platform/openriti/internal/webhook/componentrelease"
	componenttypewebhook "github.com/openriti-platform/openriti/internal/webhook/componenttype"
	endpointreleasewebhook "github.com/openriti-platform/openriti/internal/webhook/endpointrelease"
	endpointtypewebhook "github.com/openriti-platform/openriti/internal/webhook/endpointtype"
	projectwebhook "github.com/openriti-platform/openriti/internal/webhook/project"
	releasebindingwebhook "github.com/openriti-platform/openriti/internal/webhook/releasebinding"
	resourcereleasewebhook "github.com/openriti-platform/openriti/internal/webhook/resourcerelease"
	resourcetypewebhook "github.com/openriti-platform/openriti/internal/webhook/resourcetype"
	traitwebhook "github.com/openriti-platform/openriti/internal/webhook/trait"
	workflowwebhook "github.com/openriti-platform/openriti/internal/webhook/workflow"
	workloadwebhook "github.com/openriti-platform/openriti/internal/webhook/workload"
)

const (
	deploymentPlaneControlPlane       = "controlplane"
	deploymentPlaneObservabilityPlane = "observabilityplane"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(ciliumv2.AddToScheme(scheme))
	utilruntime.Must(openritiv1alpha1.AddToScheme(scheme))
	utilruntime.Must(argo.AddToScheme(scheme))
	utilruntime.Must(csisecretv1.Install(scheme))
	utilruntime.Must(esv1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// controllerSetup is satisfied by any reconciler that wires itself to a manager.
// Lets setup* helpers register controllers from a slice with one error path.
type controllerSetup interface {
	SetupWithManager(mgr ctrl.Manager) error
}

// setupControlPlaneControllers sets up all control plane controllers with the manager
func setupControlPlaneControllers(
	mgr ctrl.Manager,
	k8sClientMgr *kubernetesClient.KubeMultiClientManager,
	clusterGatewayURL string,
	gwTLS gatewayClient.TLSConfig,
	celCostLimit uint64,
	renderTimeout time.Duration,
	secretRemoteKeys observabilityalertsnotificationchannel.RemoteKeyFormat,
	referencedConfigRollout bool,
	rrIntervals renderedReleaseIntervals,
	revisions revisionSettings,
) error {
	// Create gateway client for plane lifecycle notifications
	var gwClient *gatewayClient.Client
	if clusterGatewayURL != "" {
		var err error
		gwClient, err = gatewayClient.NewClientWithConfig(&gatewayClient.Config{
			BaseURL: clusterGatewayURL,
			TLS:     gwTLS,
		})
		if err != nil {
			return fmt.Errorf("failed to create cluster gateway client: %w", err)
		}
		setupLog.Info("gateway client initialized",
			"url", clusterGatewayURL,
			"caCert", gwTLS.CAFile != "",
			"clientCert", gwTLS.ClientCertFile != "",
			"insecure", gwTLS.InsecureSkipVerify,
		)
	}

	// Create plane client provider for controllers that need to talk to remote planes.
	// This wraps KubeMultiClientManager + gatewayURL behind an interface, keeping
	// infrastructure concerns out of controller code.
	planeClientProvider := kubernetesClient.NewPlaneClientProvider(k8sClientMgr, clusterGatewayURL)

	// Setup shared field indexes before controllers are initialized.
	if err := controller.SetupSharedIndexes(context.Background(), mgr); err != nil {
		return fmt.Errorf("failed to setup shared indexes: %w", err)
	}

	c, s := mgr.GetClient(), mgr.GetScheme()

	reconcilers := []controllerSetup{
		&deploymentpipeline.Reconciler{Client: c, Scheme: s},
		&workload.Reconciler{Client: c, Scheme: s},
		&environment.Reconciler{Client: c, PlaneClientProvider: planeClientProvider, Scheme: s},
		&dataplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&clusterdataplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&clusterworkflowplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&project.Reconciler{Client: c, Scheme: s},
		&clusterprojecttype.Reconciler{Client: c, Scheme: s},
		&projecttype.Reconciler{Client: c, Scheme: s},
		&projectrelease.Reconciler{Client: c, Scheme: s},
		&projectreleasebinding.Reconciler{
			Client:                  c,
			Scheme:                  s,
			CELCostLimit:            celCostLimit,
			RenderTimeout:           renderTimeout,
			RevisionKnownGoodWindow: revisions.knownGoodWindow,
			RevisionHistoryLimit:    revisions.projectHistoryLimit,
		},
		&component.Reconciler{Client: c, Scheme: s},
		&releaseline.Reconciler{Client: c, Scheme: s},
		&componenttype.Reconciler{Client: c, Scheme: s},
		&clustercomponenttype.Reconciler{Client: c, Scheme: s},
		&trait.Reconciler{Client: c, Scheme: s},
		&clustertrait.Reconciler{Client: c, Scheme: s},
		&componentrelease.Reconciler{Client: c, Scheme: s},
		// Resource family — templates (cluster-scoped before namespaced),
		// then consumer, immutable release snapshot, per-env binding.
		&clusterresourcetype.Reconciler{Client: c, Scheme: s},
		&resourcetype.Reconciler{Client: c, Scheme: s},
		&resource.Reconciler{Client: c, Scheme: s},
		&resourcerelease.Reconciler{Client: c, Scheme: s},
		&resourcereleasebinding.Reconciler{
			Client:                  c,
			Scheme:                  s,
			CELCostLimit:            celCostLimit,
			RenderTimeout:           renderTimeout,
			RevisionKnownGoodWindow: revisions.knownGoodWindow,
			RevisionHistoryLimit:    revisions.resourceHistoryLimit,
		},
		// Endpoint family — templates (cluster-scoped before namespaced),
		// then instance, immutable release snapshot, per-env binding.
		&clusterendpointtype.Reconciler{Client: c, Scheme: s},
		&endpointtype.Reconciler{Client: c, Scheme: s},
		&endpoint.Reconciler{Client: c, Scheme: s},
		&endpointrelease.Reconciler{Client: c, Scheme: s},
		&endpointreleasebinding.Reconciler{
			Client:        c,
			Scheme:        s,
			CELCostLimit:  celCostLimit,
			RenderTimeout: renderTimeout,
		},
		&releasebinding.Reconciler{
			Client:                  c,
			Scheme:                  s,
			PlaneClientProvider:     planeClientProvider,
			CELCostLimit:            celCostLimit,
			RenderTimeout:           renderTimeout,
			ReferencedConfigRollout: referencedConfigRollout,
			RevisionKnownGoodWindow: revisions.knownGoodWindow,
			RevisionHistoryLimit:    revisions.componentHistoryLimit,
		},
		&renderedrelease.Reconciler{
			Client:              c,
			PlaneClientProvider: planeClientProvider,
			Scheme:              s,
			StableInterval:      rrIntervals.stable,
			ProgressingInterval: rrIntervals.progressing,
		},
		&workflow.Reconciler{Client: c, Scheme: s},
		&clusterworkflow.Reconciler{Client: c, Scheme: s},
		&workflowrun.Reconciler{
			Client:              c,
			Scheme:              s,
			PlaneClientProvider: planeClientProvider,
			CELCostLimit:        celCostLimit,
			RenderTimeout:       renderTimeout,
		},
		&workflowplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&secretreference.Reconciler{Client: c, Scheme: s},
		&observabilityplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&clusterobservabilityplane.Reconciler{
			Client:              c,
			Scheme:              s,
			ClientMgr:           k8sClientMgr,
			GatewayClient:       gwClient,
			CacheVersion:        "v2",
			PlaneClientProvider: planeClientProvider,
			APIReader:           mgr.GetAPIReader(),
		},
		&observabilityalertsnotificationchannel.Reconciler{
			Client:              c,
			PlaneClientProvider: planeClientProvider,
			Scheme:              s,
			RemoteKeys:          secretRemoteKeys,
		},
	}

	for _, r := range reconcilers {
		if err := r.SetupWithManager(mgr); err != nil {
			return err
		}
	}

	return nil
}

// setupObservabilityPlaneControllers sets up all observability plane controllers with the manager
func setupObservabilityPlaneControllers(mgr ctrl.Manager) error {
	c, s := mgr.GetClient(), mgr.GetScheme()

	reconcilers := []controllerSetup{
		&observabilityalertrule.Reconciler{Client: c, Scheme: s},
	}

	for _, r := range reconcilers {
		if err := r.SetupWithManager(mgr); err != nil {
			return err
		}
	}

	return nil
}

// nolint:gocyclo
func main() {
	if len(os.Args) == 3 && os.Args[1] == "sleep" {
		d, err := strconv.Atoi(os.Args[2])
		if err != nil || d < 0 {
			fmt.Fprintf(os.Stderr, "usage: manager sleep <seconds>\n")
			os.Exit(1)
		}
		time.Sleep(time.Duration(d) * time.Second)
		os.Exit(0)
	}

	var metricsAddr string
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var clusterGatewayURL string
	var clusterGatewayCACert string
	var clusterGatewayClientCert string
	var clusterGatewayClientKey string
	var clusterGatewayInsecure bool
	var deploymentPlane string
	var maxConcurrentReconciles int
	var celCostLimit uint64
	var renderTimeout time.Duration
	var secretRemoteKeyPrefix string
	var secretRemoteKeySeparator string
	var referencedConfigRollout bool
	var rrIntervals renderedReleaseIntervals
	var revisions revisionSettings
	var tlsOpts []func(*tls.Config)
	// Environment defaults are resolved before the flags are declared, so a malformed value
	// is reported after flag.Parse rather than silently replaced by the built-in default.
	// A bad environment value fails startup even when the matching flag is also passed: the
	// operator's intent is ambiguous, and guessing is what this rejects.
	celCostLimitDefault, celCostLimitEnvErr := getEnvUint("CEL_COST_LIMIT", 0)
	renderTimeoutDefault, renderTimeoutEnvErr := getEnvDuration("RENDER_TIMEOUT", 0)
	referencedConfigRolloutDefault, referencedConfigRolloutEnvErr := getEnvBoolStrict("REFERENCED_CONFIG_ROLLOUT", false)
	rrStableIntervalDefault, rrStableIntervalEnvErr := getEnvDuration(
		"RENDEREDRELEASE_STABLE_INTERVAL", renderedrelease.DefaultStableInterval)
	rrProgressingIntervalDefault, rrProgressingIntervalEnvErr := getEnvDuration(
		"RENDEREDRELEASE_PROGRESSING_INTERVAL", renderedrelease.DefaultProgressingInterval)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.StringVar(&clusterGatewayURL, "cluster-gateway-url",
		getEnv("CLUSTER_GATEWAY_URL", "https://cluster-gateway.openriti-control-plane.svc.cluster.local:8444"),
		"The URL of the cluster gateway for HTTP proxy communication with data planes. "+
			"Required for agent mode. Example: https://localhost:8444")
	flag.StringVar(&clusterGatewayCACert, "cluster-gateway-ca-cert", getEnv("CLUSTER_GATEWAY_CA_CERT", ""),
		"Path to CA certificate for verifying the cluster gateway's TLS certificate. "+
			"If --cluster-gateway-ca-cert is omitted, system root CAs are used and self-signed certificates will fail; "+
			"use --cluster-gateway-insecure to allow insecure verification for self-signed setups.")
	flag.StringVar(&clusterGatewayClientCert, "cluster-gateway-client-cert", getEnv("CLUSTER_GATEWAY_CLIENT_CERT", ""),
		"Path to client certificate for mTLS authentication with the cluster gateway.")
	flag.StringVar(&clusterGatewayClientKey, "cluster-gateway-client-key", getEnv("CLUSTER_GATEWAY_CLIENT_KEY", ""),
		"Path to client private key for mTLS authentication with the cluster gateway.")
	flag.BoolVar(&clusterGatewayInsecure, "cluster-gateway-insecure",
		getEnvBool("CLUSTER_GATEWAY_INSECURE", false),
		"Skip TLS verification when calling the cluster gateway. "+
			"For local development only. Do not enable in production.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.StringVar(&deploymentPlane, "deployment-plane", deploymentPlaneControlPlane,
		"The deployment plane this manager should serve. Supported values: controlplane, observabilityplane")
	flag.IntVar(&maxConcurrentReconciles, "max-concurrent-reconciles", 1,
		"Max concurrent reconciles per controller (manager-wide).")
	flag.Uint64Var(&celCostLimit, "cel-cost-limit", celCostLimitDefault,
		"Maximum accumulated cost for a single CEL template expression. 0 uses the built-in safe default. "+
			"Defaults to the CEL_COST_LIMIT environment variable when set.")
	flag.DurationVar(&renderTimeout, "render-timeout", renderTimeoutDefault,
		"Deadline for each rendering step of a reconcile, applied to every step separately. "+
			"A reconcile that renders more than once (manifests, outputs, each readyWhen) may spend it at each. "+
			"0 disables the deadline. Defaults to the RENDER_TIMEOUT environment variable when set.")
	flag.StringVar(&secretRemoteKeyPrefix, "secret-remote-key-prefix", getEnv("SECRET_REMOTE_KEY_PREFIX", "secret"),
		"First segment of the keys the secret API writes to external secret stores. "+
			"Must match the openriti-api remote_key_prefix setting.")
	flag.StringVar(&secretRemoteKeySeparator, "secret-remote-key-separator", getEnv("SECRET_REMOTE_KEY_SEPARATOR", "/"),
		"Separator that joins the segments of the keys the secret API writes to external secret stores. "+
			"Must match the openriti-api remote_key_separator setting.")
	flag.BoolVar(&referencedConfigRollout, "referenced-config-rollout", referencedConfigRolloutDefault,
		"Limit the configuration changes that restart a component's pods to the ConfigMaps, Secrets and "+
			"ExternalSecrets their pod template references, instead of any change to the component's rendered "+
			"resources. Also enables the openriti.dev/restart-on-change annotation. Defaults to the "+
			"REFERENCED_CONFIG_ROLLOUT environment variable when set.")
	flag.DurationVar(&rrIntervals.stable, "renderedrelease-stable-interval", rrStableIntervalDefault,
		"How long a RenderedRelease whose resources are all stable waits before its next check, unless the "+
			"release sets spec.interval. 20% jitter is added. Every stable release costs one reconcile per "+
			"interval, so a shorter interval needs more workers. Must be greater than 0. Defaults to the "+
			"RENDEREDRELEASE_STABLE_INTERVAL environment variable when set.")
	flag.DurationVar(&rrIntervals.progressing, "renderedrelease-progressing-interval", rrProgressingIntervalDefault,
		"How long a RenderedRelease with transitioning resources waits before its next check, unless the "+
			"release sets spec.progressingInterval. 20% jitter is added. Must be greater than 0. Defaults to "+
			"the RENDEREDRELEASE_PROGRESSING_INTERVAL environment variable when set.")
	flag.DurationVar(&revisions.knownGoodWindow, "revision-known-good-window", revision.DefaultKnownGoodWindow,
		"How long a binding revision must stay Healthy, while active, before it is marked known-good. "+
			"0 marks it on its first Healthy observation. A revision that undeploys is never marked known-good.")
	flag.IntVar(&revisions.componentHistoryLimit, "component-revision-history-limit", revision.DefaultHistoryLimit,
		"Number of old revisions kept per ReleaseBinding to allow rollback; "+
			"the oldest are deleted first. The active revision is always kept and does not count. 0 keeps no old "+
			"revision, so nothing can be rolled back. An Environment's spec.componentRevisionHistoryLimit "+
			"overrides it for that environment, and a binding's spec.revisionHistoryLimit overrides both. "+
			"Must not be negative.")
	flag.IntVar(&revisions.resourceHistoryLimit, "resource-revision-history-limit", revision.DefaultHistoryLimit,
		"Number of old revisions kept per ResourceReleaseBinding to allow rollback; "+
			"the oldest are deleted first. The active revision is always kept and does not count. 0 keeps no old "+
			"revision, so nothing can be rolled back. An Environment's spec.resourceRevisionHistoryLimit "+
			"overrides it for that environment, and a binding's spec.revisionHistoryLimit overrides both. "+
			"Must not be negative.")
	flag.IntVar(&revisions.projectHistoryLimit, "project-revision-history-limit", revision.DefaultHistoryLimit,
		"Number of old revisions kept per ProjectReleaseBinding to allow rollback; "+
			"the oldest are deleted first. The active revision is always kept and does not count. 0 keeps no old "+
			"revision, so nothing can be rolled back. An Environment's spec.projectRevisionHistoryLimit "+
			"overrides it for that environment, and a binding's spec.revisionHistoryLimit overrides both. "+
			"Must not be negative.")
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	if deploymentPlane != deploymentPlaneControlPlane && deploymentPlane != deploymentPlaneObservabilityPlane {
		setupLog.Error(nil, "invalid deployment plane", "deploymentPlane", deploymentPlane)
		os.Exit(1)
	}

	if celCostLimitEnvErr != nil {
		setupLog.Error(celCostLimitEnvErr, "invalid CEL_COST_LIMIT")
		os.Exit(1)
	}
	if renderTimeoutEnvErr != nil {
		setupLog.Error(renderTimeoutEnvErr, "invalid RENDER_TIMEOUT")
		os.Exit(1)
	}
	if referencedConfigRolloutEnvErr != nil {
		setupLog.Error(referencedConfigRolloutEnvErr, "invalid REFERENCED_CONFIG_ROLLOUT")
		os.Exit(1)
	}
	if rrStableIntervalEnvErr != nil {
		setupLog.Error(rrStableIntervalEnvErr, "invalid RENDEREDRELEASE_STABLE_INTERVAL")
		os.Exit(1)
	}
	if rrProgressingIntervalEnvErr != nil {
		setupLog.Error(rrProgressingIntervalEnvErr, "invalid RENDEREDRELEASE_PROGRESSING_INTERVAL")
		os.Exit(1)
	}
	if secretRemoteKeySeparator == "" {
		setupLog.Error(nil, "invalid secret remote key separator: must not be empty")
		os.Exit(1)
	}
	if err := validateRenderTimeout(renderTimeout); err != nil {
		setupLog.Error(err, "invalid render timeout")
		os.Exit(1)
	}
	if err := validateRequeueInterval(rrIntervals.stable); err != nil {
		setupLog.Error(err, "invalid --renderedrelease-stable-interval")
		os.Exit(1)
	}
	if err := validateRequeueInterval(rrIntervals.progressing); err != nil {
		setupLog.Error(err, "invalid --renderedrelease-progressing-interval")
		os.Exit(1)
	}
	if err := revisions.validate(); err != nil {
		setupLog.Error(err, "invalid revision settings")
		os.Exit(1)
	}

	setupLog.Info("starting controller manager", append(version.GetLogKeyValues(), "deploymentPlane", deploymentPlane)...)

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("disabling http/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	webhookServer := webhook.NewServer(webhook.Options{
		TLSOpts: tlsOpts,
	})

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.19.1/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.19.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization

		// TODO(user): If CertDir, CertName, and KeyName are not specified, controller-runtime will automatically
		// generate self-signed certificates for the metrics server. While convenient for development and testing,
		// this setup is not recommended for production.
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "43500532.openriti.dev",
		// Applied to every controller; 0 uses controller-runtime's default (1).
		Controller: crconfig.Controller{MaxConcurrentReconciles: maxConcurrentReconciles},
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// -----------------------------------------------------------------------------
	// Setup Kubernetes multi-client manager
	// -----------------------------------------------------------------------------
	// The k8sClientMgr manages cached Kubernetes clients for accessing data planes and workflow planes.
	// It supports both direct access mode and agent mode (via HTTP proxy through cluster gateway).
	k8sClientMgr := kubernetesClient.NewManagerWithProxyTLS(&kubernetesClient.ProxyTLSConfig{
		CACertPath:     clusterGatewayCACert,
		ClientCertPath: clusterGatewayClientCert,
		ClientKeyPath:  clusterGatewayClientKey,
		Insecure:       clusterGatewayInsecure,
	})
	setupLog.Info("Kubernetes client manager created with proxy TLS configuration",
		"caCert", clusterGatewayCACert != "",
		"clientCert", clusterGatewayClientCert != "",
		"clientKey", clusterGatewayClientKey != "",
		"insecure", clusterGatewayInsecure)
	if clusterGatewayURL != "" && clusterGatewayInsecure {
		setupLog.Info("WARNING: Cluster gateway TLS verification is disabled (--cluster-gateway-insecure). " +
			"Do not use this setting in production.")
	}

	// -----------------------------------------------------------------------------
	// Setup controllers with the controller manager
	// -----------------------------------------------------------------------------

	switch deploymentPlane {
	// Control plane controllers
	case deploymentPlaneControlPlane:
		err = setupControlPlaneControllers(mgr, k8sClientMgr, clusterGatewayURL, gatewayClient.TLSConfig{
			CAFile:             clusterGatewayCACert,
			ClientCertFile:     clusterGatewayClientCert,
			ClientKeyFile:      clusterGatewayClientKey,
			InsecureSkipVerify: clusterGatewayInsecure,
		}, celCostLimit, renderTimeout, observabilityalertsnotificationchannel.RemoteKeyFormat{
			Prefix:    secretRemoteKeyPrefix,
			Separator: secretRemoteKeySeparator,
		}, referencedConfigRollout, rrIntervals, revisions)
		if err != nil {
			setupLog.Error(err, "unable to setup control plane controllers")
			os.Exit(1)
		}

	// Observability plane controllers
	case deploymentPlaneObservabilityPlane:
		if err = setupObservabilityPlaneControllers(mgr); err != nil {
			setupLog.Error(err, "unable to setup observability plane controllers")
			os.Exit(1)
		}
	default:
		setupLog.Error(nil, "invalid deployment plane", "deploymentPlane", deploymentPlane)
		os.Exit(1)
	}

	// +kubebuilder:scaffold:builder

	// -----------------------------------------------------------------------------
	// Setup webhooks with the controller manager
	// -----------------------------------------------------------------------------

	if os.Getenv("ENABLE_WEBHOOKS") != "false" {
		webhookSetups := []struct {
			name  string
			setup func(ctrl.Manager) error
		}{
			{"Project", projectwebhook.SetupProjectWebhookWithManager},
			{"ComponentType", componenttypewebhook.SetupComponentTypeWebhookWithManager},
			{"ClusterComponentType", clustercomponenttypewebhook.SetupClusterComponentTypeWebhookWithManager},
			{"Component", componentwebhook.SetupComponentWebhookWithManager},
			{"Workload", workloadwebhook.SetupWorkloadWebhookWithManager},
			{"Trait", traitwebhook.SetupTraitWebhookWithManager},
			{"ClusterTrait", clustertraitwebhook.SetupClusterTraitWebhookWithManager},
			{"ComponentRelease", componentreleasewebhook.SetupComponentReleaseWebhookWithManager},
			{"ReleaseBinding", releasebindingwebhook.SetupReleaseBindingWebhookWithManager},
			{"ReleaseBindingRevision", bindingrevisionwebhook.SetupReleaseBindingRevisionWebhookWithManager},
			{"ResourceReleaseBindingRevision", bindingrevisionwebhook.SetupResourceReleaseBindingRevisionWebhookWithManager},
			{"ProjectReleaseBindingRevision", bindingrevisionwebhook.SetupProjectReleaseBindingRevisionWebhookWithManager},
			{"ResourceType", resourcetypewebhook.SetupResourceTypeWebhookWithManager},
			{"ClusterResourceType", clusterresourcetypewebhook.SetupClusterResourceTypeWebhookWithManager},
			{"ResourceRelease", resourcereleasewebhook.SetupResourceReleaseWebhookWithManager},
			{"EndpointType", endpointtypewebhook.SetupEndpointTypeWebhookWithManager},
			{"ClusterEndpointType", clusterendpointtypewebhook.SetupClusterEndpointTypeWebhookWithManager},
			{"EndpointRelease", endpointreleasewebhook.SetupEndpointReleaseWebhookWithManager},
			{"Workflow", workflowwebhook.SetupWorkflowWebhookWithManager},
			{"ClusterWorkflow", clusterworkflowwebhook.SetupClusterWorkflowWebhookWithManager},
			{"AuthzRoleBinding", authzrolebindingwebhook.SetupAuthzRoleBindingWebhookWithManager},
			{"ClusterAuthzRoleBinding", clusterauthzrolebindingwebhook.SetupClusterAuthzRoleBindingWebhookWithManager},
		}
		for _, w := range webhookSetups {
			if err := w.setup(mgr); err != nil {
				setupLog.Error(err, "unable to create webhook", "webhook", w.name)
				os.Exit(1)
			}
		}
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

// getEnv retrieves an environment variable value, returning a default if not set
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvBool retrieves a boolean environment variable, returning a default if
// unset or unparseable.
func getEnvBool(key string, defaultValue bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return defaultValue
	}
	return parsed
}

// getEnvBoolStrict retrieves a boolean environment variable, returning a default if unset and
// an error if malformed, for the same reason as getEnvUint.
func getEnvBoolStrict(key string, defaultValue bool) (bool, error) {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("parse %s=%q: %w", key, value, err)
	}
	return parsed, nil
}

// getEnvUint retrieves an unsigned integer environment variable, returning a default if
// unset and an error if malformed. A malformed value is rejected rather than ignored: an
// operator who set a cost limit and got the default instead would be running with a bound
// they never chose and no way to notice.
func getEnvUint(key string, defaultValue uint64) (uint64, error) {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s=%q: %w", key, value, err)
	}
	return parsed, nil
}

// getEnvDuration retrieves a Go duration environment variable (for example
// "30s"), returning a default if unset and an error if malformed.
func getEnvDuration(key string, defaultValue time.Duration) (time.Duration, error) {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s=%q: %w", key, value, err)
	}
	return parsed, nil
}

// revisionSettings configures how the binding controllers keep revision history.
type revisionSettings struct {
	// knownGoodWindow is how long a revision must stay Healthy to become known-good.
	knownGoodWindow time.Duration
	// componentHistoryLimit is the number of old revisions kept per
	// ReleaseBinding; 0 keeps none.
	componentHistoryLimit int
	// resourceHistoryLimit is the number of old revisions kept per
	// ResourceReleaseBinding; 0 keeps none.
	resourceHistoryLimit int
	// projectHistoryLimit is the number of old revisions kept per
	// ProjectReleaseBinding; 0 keeps none.
	projectHistoryLimit int
}

// validate rejects negative settings, which have no meaning.
func (s revisionSettings) validate() error {
	if s.knownGoodWindow < 0 {
		return fmt.Errorf("revision known-good window must not be negative: %s", s.knownGoodWindow)
	}
	if s.componentHistoryLimit < 0 {
		return fmt.Errorf("component revision history limit must not be negative: %d", s.componentHistoryLimit)
	}
	if s.resourceHistoryLimit < 0 {
		return fmt.Errorf("resource revision history limit must not be negative: %d", s.resourceHistoryLimit)
	}
	if s.projectHistoryLimit < 0 {
		return fmt.Errorf("project revision history limit must not be negative: %d", s.projectHistoryLimit)
	}
	return nil
}

func validateRenderTimeout(timeout time.Duration) error {
	if timeout < 0 {
		return fmt.Errorf("render timeout must not be negative: %s", timeout)
	}
	return nil
}

// renderedReleaseIntervals are the RenderedRelease controller's requeue intervals for
// releases that do not set their own.
type renderedReleaseIntervals struct {
	stable      time.Duration
	progressing time.Duration
}

// validateRequeueInterval rejects a controller-wide requeue interval of zero or less. A
// release can set its own interval to 0 to turn its requeue off; a zero default would turn
// it off for every release that does not set one, so it is refused.
func validateRequeueInterval(interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("requeue interval must be greater than zero: %s", interval)
	}
	return nil
}
