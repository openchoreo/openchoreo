# Changelog

All notable changes to OpenChoreo are documented in this file.

## v1.3.5

Changes since [v1.3.4](https://github.com/openchoreo/openchoreo/releases/tag/v1.3.4).

### Bug Fixes

- **(API)** Creating a ComponentRelease, ProjectRelease, or ResourceRelease through the OpenChoreo API, including with `occ apply`, fails with a 422 error when its type or trait snapshot does not match what the owning component, project, or resource currently references, or when that owner does not exist. The API did not compare the snapshot with the live type, so a caller with only the create permission could store a release whose type or trait spec differed from the live one. After upgrading, a release manifest generated before its type or traits changed needs to be generated again, and the owner has to be applied before its release. A ProjectRelease or ResourceRelease snapshot also has to include the defaults the API server sets on the type, such as `retainPolicy: Delete` on a resource type, so copy it from the live type. Releases applied directly to the cluster, such as with `kubectl`, are not compared with the live type. ([#5840](https://github.com/openchoreo/openchoreo/pull/5840))
- **(Controller)** Deleting a RenderedRelease also removes objects of the kinds in its `spec.resources` that were applied by a reconcile that failed partway or was still running when the release was deleted. Objects of kinds such as CustomResourceDefinitions, custom resources, ExternalSecrets, and DaemonSets could stay on the plane with no release that owned them. An object can still be left behind if its kind was dropped from the release after a failed reconcile and before one succeeded. Deletion also no longer gets stuck when the release contains a custom resource whose CustomResourceDefinition is already gone. Objects left behind by releases deleted before the upgrade need to be removed by hand. They have the label `openchoreo.dev/managed-by: renderedrelease-controller` and an `openchoreo.dev/rendered-release-uid` label that matches no existing RenderedRelease. ([#5747](https://github.com/openchoreo/openchoreo/pull/5747))

## v1.3.4

Changes since [v1.3.3](https://github.com/openchoreo/openchoreo/releases/tag/v1.3.3).

### Enhancements

- **(Backstage UI)** The home page's default layout is configurable through `openchoreo.home.defaultLayout` in the portal's app config, as a list of widgets with a `width` out of 12 columns. An Overview widget replaces My Projects and shows project, component, active deployment, environment, API, and resource counts as linked tiles. The home widget is now `OpenChoreoOverview` (was `OpenChoreoMyProjects`), so saved or configured layouts that name the old widget need updating. ([#950](https://github.com/openchoreo/backstage-plugins/pull/950))
- **(Backstage UI)** On Delivery Insights, the environment filter sits between namespace and project instead of at the end of the filter bar. ([#873](https://github.com/openchoreo/backstage-plugins/pull/873))

### Bug Fixes

- **(Authz)** Environment conditions on `releasebinding:view` and `releasebinding:update` apply to a release binding's Kubernetes resource endpoints: the resource tree, events, pod logs, and the manual CronJob trigger. The authorization request did not carry the binding's environment, so a condition such as `resource.environment != "default/production"` hid the production release binding but still allowed reading its resource tree, events, and pod logs. ([#5649](https://github.com/openchoreo/openchoreo/pull/5649))
- **(Authz)** Reading a release binding's pod logs and events through the OpenChoreo API requires `logs:view` and `events:view` in addition to `releasebinding:view`. Both are checked on the owning component with the binding's environment, the same way the Observer checks them, so environment conditions on `logs:view` and `events:view` apply to these endpoints too. The default roles with `releasebinding:view` already grant both actions, while a custom role that grants only `releasebinding:view` can no longer read pod logs or events. ([#5660](https://github.com/openchoreo/openchoreo/pull/5660))
- **(Authz)** Reading workflow run logs and events through the OpenChoreo API requires `logs:view` and `events:view` in addition to `workflowrun:view`, checked on the component for a component build and on the namespace for any other run. Among the default roles, only `workload-publisher` has `workflowrun:view` without them, and it does not read workflow run logs or events. ([#5684](https://github.com/openchoreo/openchoreo/pull/5684), [#5686](https://github.com/openchoreo/openchoreo/pull/5686))
- **(Backstage UI)** Editing a component's build configuration no longer saves empty schema defaults. When only the branch was changed, the confirmation dialog also listed `repository.revision.commit` and `repository.secretRef` as new with empty values, and saving wrote them into the Component's `spec.workflow.parameters`. ([#905](https://github.com/openchoreo/backstage-plugins/pull/905))
- **(Install)** The quick-start install sets `observer.cors.allowedOrigins` to the portal's origin (`http://openchoreo.localhost:8080`), so the Backstage UI no longer gets CORS errors when it calls the Observer. The chart default disables CORS, and the quick-start values did not override it. ([#5380](https://github.com/openchoreo/openchoreo/pull/5380))
- **(Observer)** Alert notifications are sent only to public addresses by default. The Observer checks the address of every webhook and SMTP connection after name resolution. It always refuses loopback, link-local (including cloud metadata), and other special-purpose addresses, along with the adapters, agents, and services it uses itself, and it refuses private addresses unless they are listed in the new Helm value `observer.alertNotification.privateDestinations` as host names, IP addresses, or CIDRs. Webhook redirects are no longer followed, webhook error bodies and response headers are limited to 64 KiB, and SMTP sends are bounded by the 30 second notification deadline. After upgrading, a channel that sends to a private receiver, such as an in-cluster webhook receiver or an internal SMTP relay, fails until the receiver is listed in `privateDestinations`, and a channel whose webhook receiver answers with a redirect must point at the final URL. ([#5706](https://github.com/openchoreo/openchoreo/pull/5706))
- **(Observer)** Alert notifications resolve a channel's ConfigMap and Secret in the alert's own namespace, so an alert can no longer go to a same-named channel in another namespace or pair one channel's ConfigMap with another channel's Secret. Alerts without a namespace no longer resolve a channel. ([#5295](https://github.com/openchoreo/openchoreo/pull/5295))
- **(Security)** The bundled OpenBao setup in the k3d, quick-start, and prerequisites scripts no longer creates the unused `openchoreo-secret-reader-role` and its policy, which let the `default` service account of any `dp*` namespace read every secret under `secret/`. Existing installs keep the role and policy until they are removed with `bao delete auth/kubernetes/role/openchoreo-secret-reader-role` and `bao policy delete openchoreo-secret-reader-policy`. ([#5333](https://github.com/openchoreo/openchoreo/pull/5333))
- **(Security)** The Backstage UI moves to Backstage 1.56.6, the newest release that runs on Node 22, together with the Jenkins, GitHub Actions, and GitLab plugins built for it, Express 4.22, React Router 6.30.6, and refreshed transitive dependencies. The portal image no longer ships `vm2` or `tar` 6. Hosts that install the OpenChoreo plugins into their own Backstage app need to move it to Backstage 1.56.6 as well. ([#935](https://github.com/openchoreo/backstage-plugins/pull/935))
- **(Workflows)** The build and workload workflow templates resolve the Dockerfile path, build context, and application path inside the checked-out repository before `podman build`, `pack build`, or `occ workload create` runs. A path with `..` segments or a symlink that points outside the repository fails the step with an error, and so does a `workload.yaml` descriptor that is a symlink out of the checkout. Existing clusters pick this up when the templates are re-applied from `samples/getting-started/` (`workflow-templates.yaml` and the `generate-workload` template), since ClusterWorkflowTemplates live in the cluster. ([#5671](https://github.com/openchoreo/openchoreo/pull/5671))

## v1.3.3

Changes since [v1.3.2](https://github.com/openchoreo/openchoreo/releases/tag/v1.3.2).

### Enhancements

- **(AI Agents)** The finops-agent, sre-agent, and portal-assistant can call Azure OpenAI and Azure AI Foundry with a Microsoft Entra ID token instead of an API key. Set `rca.llm.auth`, `finOpsAgent.llmAuth`, or `portalAssistant.llm.auth` to `azure` and the agent gets tokens from `DefaultAzureCredential`, such as AKS workload identity, so no LLM API key is stored. The token scope can be overridden with `rca.llm.tokenScope`, `finOpsAgent.llmTokenScope`, or `portalAssistant.llm.tokenScope`, and the portal-assistant chart adds service account annotations and pod labels for workload identity. ([#5213](https://github.com/openchoreo/openchoreo/pull/5213))
- **(Authentication)** The Observer, RCA agent, and FinOps agent can authenticate to the OpenChoreo API with an RFC 7523 client assertion instead of a stored OAuth2 client secret. Point `observer.oauthClientAssertionFile`, `rca.oauth.clientAssertionFile`, or `finOpsAgent.oauth.clientAssertionFile` at a projected workload identity token (Azure Workload Identity, EKS IRSA); the file is re-read on every token request, and environment variable references such as `${AZURE_FEDERATED_TOKEN_FILE}` are expanded. The charts add service account annotations and pod labels for workload identity. With Entra ID LLM auth, a client assertion, and the default SQLite report backend, the RCA and FinOps agents need no Secret. ([#5211](https://github.com/openchoreo/openchoreo/pull/5211))
- **(Install)** The quick-start and k3d installs default to observability modules `observability-logs-opensearch` 0.7.0, `observability-tracing-opensearch` 0.8.0, and `observability-metrics-prometheus` 0.8.0. `observability-logs-opensearch` 0.7.0 enables Fluent Bit by default, so the k3d install sets `fluentBitCustomizations.clusterInstance` when it installs the chart. ([#5163](https://github.com/openchoreo/openchoreo/pull/5163), [#5199](https://github.com/openchoreo/openchoreo/pull/5199))

### Bug Fixes

- **(Controller)** With the `cilium` network policy provider, components without endpoints, such as workers, get an ingress default-deny policy. Their CiliumNetworkPolicy had `ingress: []`, which Cilium rejects as invalid, so these components ran with no ingress enforcement. ([#5193](https://github.com/openchoreo/openchoreo/pull/5193))
- **(Observer)** The `query_dora_metrics` MCP tool description explains lead time `coverage`, the share of successful deployments with a recorded commit-to-ready time, so assistants report lead time together with its coverage. ([#5210](https://github.com/openchoreo/openchoreo/pull/5210))

## v1.3.2

Changes since [v1.3.1](https://github.com/openchoreo/openchoreo/releases/tag/v1.3.1).

### Bug Fixes

- **(AI Agents)** The finops-agent, sre-agent, and portal-assistant work with newer OpenAI models. They use the Responses API when calling `api.openai.com` directly, and `langchain-openai` is now 1.7.2 or later so gpt-6 models have context-window profiles. ([#5084](https://github.com/openchoreo/openchoreo/pull/5084))
- **(MCP)** MCP clients on protocol 2026-07-28, such as Kiro, no longer time out on `subscriptions/listen`. The acknowledgement is now flushed through the auth wrapper on both the API server and Observer `/mcp` endpoints. ([#4922](https://github.com/openchoreo/openchoreo/pull/4922))
- **(Secret Management)** Secrets are pushed to the external store as one entry instead of one entry per key. This fixes Azure Key Vault writing every secret in a namespace to a single secret, and AWS Secrets Manager and Azure deleting the whole secret when a key is removed. The new `features.secretManagement.remoteKeySeparator` Helm value (default `/`, use `-` for Azure Key Vault) sets the separator in remote keys. Existing PushSecrets are replaced on their next update. ([#5076](https://github.com/openchoreo/openchoreo/pull/5076))
- **(Security)** Images no longer trust the compromised eMudhra emSign ECC Root CA - G3, or the Comodo AAA Services root removed with it. The control plane, CLI, quick-start, AI agent, and Backstage UI images move to base images with the updated CA bundle; the sre-agent runtime moves from Debian 12 to Debian 13 (`distroless/cc`), since Debian 12 distroless images are no longer rebuilt; the AI agents use certifi 2026.10.19; and the Backstage UI runs on Node 22.23.4. ([#5093](https://github.com/openchoreo/openchoreo/pull/5093), [#5096](https://github.com/openchoreo/openchoreo/pull/5096), [#5097](https://github.com/openchoreo/openchoreo/pull/5097), [#5098](https://github.com/openchoreo/openchoreo/pull/5098), [#5099](https://github.com/openchoreo/openchoreo/pull/5099), [#5100](https://github.com/openchoreo/openchoreo/pull/5100), [#5101](https://github.com/openchoreo/openchoreo/pull/5101), [#5102](https://github.com/openchoreo/openchoreo/pull/5102), [#5094](https://github.com/openchoreo/openchoreo/pull/5094), [#5095](https://github.com/openchoreo/openchoreo/pull/5095), [#5106](https://github.com/openchoreo/openchoreo/pull/5106), [#5103](https://github.com/openchoreo/openchoreo/pull/5103), [#5104](https://github.com/openchoreo/openchoreo/pull/5104), [#5105](https://github.com/openchoreo/openchoreo/pull/5105), [#5092](https://github.com/openchoreo/openchoreo/pull/5092), [#5107](https://github.com/openchoreo/openchoreo/pull/5107), [#863](https://github.com/openchoreo/backstage-plugins/pull/863))
- **(Security)** Binaries are built with Go 1.26.10, whose `crypto/x509` rejects certificate chains that contain the compromised eMudhra intermediate certificates ([GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809)). ([#5108](https://github.com/openchoreo/openchoreo/pull/5108))

## v1.3.1

Changes since [v1.3.0](https://github.com/openchoreo/openchoreo/releases/tag/v1.3.0).

### Bug Fixes

- **(Audit Logs)** Service account audit events recorded `actor.id: "unknown"` because the configured claim named a person's identity, not a service account's; each auth mechanism now names its own readable-ID claim, so a service account is identified by `client_id` and a person by `username`. Existing service-account records change from `"unknown"` to a real identity with no config change, so any filter matching `"unknown"` stops matching. ([#4828](https://github.com/openchoreo/openchoreo/pull/4828))
- **(CLI)** `occ auditlogs` no longer picks up namespace, project, component, or resource from the current context as hidden filters, and ascending paging steps by a nanosecond so finer-grained stores don't skip records. ([#4834](https://github.com/openchoreo/openchoreo/pull/4834))
- **(Observer)** Observer MCP tools return the same caller-safe error messages as the REST API, with full error details logged on the Observer. ([#4854](https://github.com/openchoreo/openchoreo/pull/4854))

## v1.3.0

Changes since [v1.2.0](https://github.com/openchoreo/openchoreo/releases/tag/v1.2.0).

### Features

- **(Audit Logs)** A policy-driven audit trail across the platform: every state-modifying REST and MCP operation is audited and the coverage is enforced in CI, the event schema is frozen as v1, and the trail is readable through the Observer API, the `occ auditlogs` command, an Observability MCP tool, and a new Audit Logs page in the portal. ([#4462](https://github.com/openchoreo/openchoreo/pull/4462), [#4571](https://github.com/openchoreo/openchoreo/pull/4571), [#4643](https://github.com/openchoreo/openchoreo/pull/4643), [#4675](https://github.com/openchoreo/openchoreo/pull/4675), [#4717](https://github.com/openchoreo/openchoreo/pull/4717), [#4732](https://github.com/openchoreo/openchoreo/pull/4732), [#4754](https://github.com/openchoreo/openchoreo/pull/4754), [#4742](https://github.com/openchoreo/openchoreo/pull/4742), [#4763](https://github.com/openchoreo/openchoreo/pull/4763), [#791](https://github.com/openchoreo/backstage-plugins/pull/791), [#792](https://github.com/openchoreo/backstage-plugins/pull/792))
- **(Delivery Insights)** DORA delivery and stability metrics: the ReleaseBinding controller emits delivery lifecycle events, the logs adapters serve reason-filtered unscoped event queries, and a Delivery Insights store and DORA aggregator back a new portal page shipped behind a feature flag. ([#4248](https://github.com/openchoreo/openchoreo/pull/4248), [#4660](https://github.com/openchoreo/openchoreo/pull/4660), [#4710](https://github.com/openchoreo/openchoreo/pull/4710), [#4614](https://github.com/openchoreo/openchoreo/pull/4614), [#4674](https://github.com/openchoreo/openchoreo/pull/4674), [#4597](https://github.com/openchoreo/openchoreo/pull/4597), [#729](https://github.com/openchoreo/backstage-plugins/pull/729), [#802](https://github.com/openchoreo/backstage-plugins/pull/802), [#384](https://github.com/openchoreo/community-modules/pull/384))
- **(FinOps)** Cost usage and analytics: the Observer gains cost insight and recommendation APIs and matching MCP tools, and the portal gains a Cost Insights view with summary cards, graphs, and a flow for applying recommendations to a ReleaseBinding. ([#4244](https://github.com/openchoreo/openchoreo/pull/4244), [#4467](https://github.com/openchoreo/openchoreo/pull/4467), [#723](https://github.com/openchoreo/backstage-plugins/pull/723), [#744](https://github.com/openchoreo/backstage-plugins/pull/744), [#751](https://github.com/openchoreo/backstage-plugins/pull/751), [#752](https://github.com/openchoreo/backstage-plugins/pull/752), [#786](https://github.com/openchoreo/backstage-plugins/pull/786), [#796](https://github.com/openchoreo/backstage-plugins/pull/796))
- **(Platform Observability)** Logs for OpenChoreo's own system components alongside user component and workflow runs: a platform logs query endpoint and filter-value API in the Observer, an `occ` command and MCP tool to query them, platform identity labels stamped on system pods, and a centralized Platform Logs dashboard in the portal. ([#4658](https://github.com/openchoreo/openchoreo/pull/4658), [#4719](https://github.com/openchoreo/openchoreo/pull/4719), [#4725](https://github.com/openchoreo/openchoreo/pull/4725), [#4741](https://github.com/openchoreo/openchoreo/pull/4741), [#4636](https://github.com/openchoreo/openchoreo/pull/4636), [#784](https://github.com/openchoreo/backstage-plugins/pull/784), [#787](https://github.com/openchoreo/backstage-plugins/pull/787))
- **(Local Development)** A faster inner loop with `occ`: endpoint dependencies tunnelled to the local machine with `occ local`, remote resource dependency resolution, directory-based workload file discovery, capability token renewal, session rate limits, and a kiac installer for local OpenChoreo. ([#4505](https://github.com/openchoreo/openchoreo/pull/4505), [#4639](https://github.com/openchoreo/openchoreo/pull/4639), [#4692](https://github.com/openchoreo/openchoreo/pull/4692), [#4723](https://github.com/openchoreo/openchoreo/pull/4723), [#4744](https://github.com/openchoreo/openchoreo/pull/4744), [#4260](https://github.com/openchoreo/openchoreo/pull/4260))
- **(Identity)** The bundled identity provider moves from Thunder 0.28.0 to ThunderID 1.0.1, with a configurable `actor.id` claim. ([#4751](https://github.com/openchoreo/openchoreo/pull/4751), [#4759](https://github.com/openchoreo/openchoreo/pull/4759))
- **(Backstage UI)** Entity pages and the app shell migrated to Backstage's New Frontend System, with scaffolder fields distributed across plugins and the OpenChoreo token decorator and query provider moved into the core plugin. ([#754](https://github.com/openchoreo/backstage-plugins/pull/754), [#777](https://github.com/openchoreo/backstage-plugins/pull/777), [#793](https://github.com/openchoreo/backstage-plugins/pull/793))
- **(Backstage UI)** Namespace-level cell diagrams, trait forms rendered from `x-openchoreo-backstage-portal` UI hints, and row-level delete in the catalog and namespace listings. ([#788](https://github.com/openchoreo/backstage-plugins/pull/788), [#783](https://github.com/openchoreo/backstage-plugins/pull/783), [#675](https://github.com/openchoreo/backstage-plugins/pull/675))
- **(Release)** The release resource tree discovers generated child resources through traversal rules. ([#4512](https://github.com/openchoreo/openchoreo/pull/4512))
- **(Traits)** Cluster trait samples for HPA, VPA, PVC, and health probes, allowed in the component type samples. ([#4705](https://github.com/openchoreo/openchoreo/pull/4705), [#4745](https://github.com/openchoreo/openchoreo/pull/4745), [#4712](https://github.com/openchoreo/openchoreo/pull/4712), [#4735](https://github.com/openchoreo/openchoreo/pull/4735))

### Enhancements

- **(Controller)** Reconcile concurrency is configurable. ([#4332](https://github.com/openchoreo/openchoreo/pull/4332))
- **(SRE Agent)** Broader tooling, and native MCP tools in place of the previous wrappers. ([#4743](https://github.com/openchoreo/openchoreo/pull/4743), [#4655](https://github.com/openchoreo/openchoreo/pull/4655))
- **(Observer)** The Observer API is served from its generated OpenAPI server. ([#4623](https://github.com/openchoreo/openchoreo/pull/4623))
- **(API)** Argument overrides supported on cronjob manual triggers. ([#4572](https://github.com/openchoreo/openchoreo/pull/4572))
- **(Helm)** A `logLevel` value for controller-manager, and the SRE role granted `resourcereleasebinding:update`. ([#4498](https://github.com/openchoreo/openchoreo/pull/4498), [#4685](https://github.com/openchoreo/openchoreo/pull/4685))
- **(Backstage UI)** Text can be selected and copied from expanded log and event rows, and the redundant end-time column was removed from the traces table. ([#746](https://github.com/openchoreo/backstage-plugins/pull/746), [#785](https://github.com/openchoreo/backstage-plugins/pull/785))
- **(Agents)** A shared common package extracted for the Python agents. ([#4372](https://github.com/openchoreo/openchoreo/pull/4372))
- **(Workflows)** Git basic auth handling simplified in the checkout template. ([#4490](https://github.com/openchoreo/openchoreo/pull/4490))

### Bug Fixes

- **(Security)** Dangerous auth flags are enabled only in guest mode, and backend inter-plugin calls are authenticated under the auth policy. ([#709](https://github.com/openchoreo/backstage-plugins/pull/709), [#725](https://github.com/openchoreo/backstage-plugins/pull/725))
- **(Authz)** Exec authorization includes the component and is pinned to the component's owning project; WorkflowRun updates authorize against stored ownership; single-object report routes authorize against the report's own project; plane CRs created after an agent connects are authorized. ([#4506](https://github.com/openchoreo/openchoreo/pull/4506), [#4251](https://github.com/openchoreo/openchoreo/pull/4251), [#4596](https://github.com/openchoreo/openchoreo/pull/4596), [#4680](https://github.com/openchoreo/openchoreo/pull/4680), [#4417](https://github.com/openchoreo/openchoreo/pull/4417))
- **(Controller)** Observability Releases requeue on transient ObservabilityPlane lookups, already-terminating children are not re-deleted in finalizers, orphaned ProjectRelease snapshots are cleaned up on Project deletion, and RenderedRelease health is reported only for the generation it describes. ([#4315](https://github.com/openchoreo/openchoreo/pull/4315), [#4334](https://github.com/openchoreo/openchoreo/pull/4334), [#4406](https://github.com/openchoreo/openchoreo/pull/4406), [#4715](https://github.com/openchoreo/openchoreo/pull/4715))
- **(CEL)** Per-expression and per-reconcile cost limits are enforced, and Valkey admin gateway references are guarded behind `environment.gateway`. ([#4567](https://github.com/openchoreo/openchoreo/pull/4567), [#4458](https://github.com/openchoreo/openchoreo/pull/4458))
- **(Observability)** Observability service ingress is restricted, `clientCA.secretKeyRef` is honoured for agent-mode observability planes, and OpenObserve uses a policy-compliant admin password and can reach webhook destinations on private IPs. ([#4661](https://github.com/openchoreo/openchoreo/pull/4661), [#4579](https://github.com/openchoreo/openchoreo/pull/4579), [#4771](https://github.com/openchoreo/openchoreo/pull/4771), [#383](https://github.com/openchoreo/community-modules/pull/383))
- **(API)** The external store remote key prefix is configurable, notification channel email addresses are format-validated, and MCP moves to stateless HTTP on go-sdk v1.7.0. ([#4565](https://github.com/openchoreo/openchoreo/pull/4565), [#4457](https://github.com/openchoreo/openchoreo/pull/4457), [#4721](https://github.com/openchoreo/openchoreo/pull/4721))
- **(CLI)** `occ` Windows release archives carry the `.exe` extension. ([#4654](https://github.com/openchoreo/openchoreo/pull/4654))
- **(Workflows)** Argo workflow controller CPU and memory limits raised to stop workflows getting stuck. ([#4748](https://github.com/openchoreo/openchoreo/pull/4748))
- **(Helm)** Corrected `nindent` for Backstage `extraVolumes` and `extraVolumeMounts`. ([#4515](https://github.com/openchoreo/openchoreo/pull/4515))
- **(Backstage UI)** Deploy view no longer shows Failed for a ProjectReleaseBinding during namespace provisioning, more ReleaseBinding Ready reasons are treated as progressing, the Jenkins frontend plugin is registered, API client tokens are allowed over plain HTTP, and build-failure and deploy investigate prompts are restored after the New Frontend System migration. ([#749](https://github.com/openchoreo/backstage-plugins/pull/749), [#743](https://github.com/openchoreo/backstage-plugins/pull/743), [#734](https://github.com/openchoreo/backstage-plugins/pull/734), [#790](https://github.com/openchoreo/backstage-plugins/pull/790), [#795](https://github.com/openchoreo/backstage-plugins/pull/795))
- **(Cost Insights)** Sub-cent costs render correctly, scatter-plot hover is fixed, filter ambiguity and page loading are improved, and recommendation costs are derived by scaling the actual cost with client-side accumulation. ([#800](https://github.com/openchoreo/backstage-plugins/pull/800), [#803](https://github.com/openchoreo/backstage-plugins/pull/803), [#446](https://github.com/openchoreo/community-modules/pull/446), [#471](https://github.com/openchoreo/community-modules/pull/471))

## v1.2.0

Changes since [v1.1.0](https://github.com/openchoreo/openchoreo/releases/tag/v1.1.0).

### Features

- **(Project Lifecycle)** Release lifecycle extended to projects: new `ProjectType`, `ClusterProjectType`, `ProjectRelease`, and `ProjectReleaseBinding` CRDs with controller, API, CLI, and MCP support, plus a Backstage UI creation wizard, catalog pages, and Deploy tab for project-level releases. ([#3762](https://github.com/openchoreo/openchoreo/pull/3762), [#3874](https://github.com/openchoreo/openchoreo/pull/3874), [#3918](https://github.com/openchoreo/openchoreo/pull/3918), [#4167](https://github.com/openchoreo/openchoreo/pull/4167), [#4172](https://github.com/openchoreo/openchoreo/pull/4172), [#645](https://github.com/openchoreo/backstage-plugins/pull/645), [#653](https://github.com/openchoreo/backstage-plugins/pull/653), [#658](https://github.com/openchoreo/backstage-plugins/pull/658))
- **(Exec)** Interactive terminal access to running components via UI, API, and CLI, with environment-conditionable access and optional pod targeting. ([#3887](https://github.com/openchoreo/openchoreo/pull/3887), [#3974](https://github.com/openchoreo/openchoreo/pull/3974), [#634](https://github.com/openchoreo/backstage-plugins/pull/634))
- **(Backstage UI)** Component deploy view redesigned around a Release → Deploy model: release browser dialog with compare/diff mode and reworked auto-deploy setup card. ([#575](https://github.com/openchoreo/backstage-plugins/pull/575), [#580](https://github.com/openchoreo/backstage-plugins/pull/580), [#591](https://github.com/openchoreo/backstage-plugins/pull/591))
- **(Observability)** Kubernetes events collection added to the observability plane, with querying support in the Observer API and across logging modules. ([#3781](https://github.com/openchoreo/openchoreo/pull/3781), [#3738](https://github.com/openchoreo/openchoreo/pull/3738), [#134](https://github.com/openchoreo/community-modules/pull/134), [#136](https://github.com/openchoreo/community-modules/pull/136), [#211](https://github.com/openchoreo/community-modules/pull/211), [#282](https://github.com/openchoreo/community-modules/pull/282))
- **(Observability)** Wirelogs (Cilium Hubble network flow logs) can be streamed via the API and visualized in the Backstage UI. ([#3571](https://github.com/openchoreo/openchoreo/pull/3571), [#3620](https://github.com/openchoreo/openchoreo/pull/3620), [#3800](https://github.com/openchoreo/openchoreo/pull/3800), [#604](https://github.com/openchoreo/backstage-plugins/pull/604))
- **(Authz)** New ABAC conditions: `resource.resourceType`, `resource.componentType`, and `resource.workflow`. ([#3591](https://github.com/openchoreo/openchoreo/pull/3591), [#3612](https://github.com/openchoreo/openchoreo/pull/3612), [#3618](https://github.com/openchoreo/openchoreo/pull/3618))
- **(CRD)** Pre/post-render CEL validations added for ComponentTypes and Traits. ([#4088](https://github.com/openchoreo/openchoreo/pull/4088), [#4052](https://github.com/openchoreo/openchoreo/pull/4052))
- **(Backstage UI)** Portal brought to WCAG 2.2 AA / BITV 2.0 accessibility conformance. ([#579](https://github.com/openchoreo/backstage-plugins/pull/579), [#583](https://github.com/openchoreo/backstage-plugins/pull/583), [#584](https://github.com/openchoreo/backstage-plugins/pull/584))
- **(Backstage UI)** Customizable and bundled component-creation wizard templates via a `template-url`/`skip-template` annotation contract, with bundled wizards for agent component types (Claude, Codex, Gemini, OpenClaw). ([#664](https://github.com/openchoreo/backstage-plugins/pull/664), [#287](https://github.com/openchoreo/community-modules/pull/287), [#292](https://github.com/openchoreo/community-modules/pull/292))
- **(Backstage UI)** API Try Out console for testing OpenAPI and GraphQL APIs. ([#670](https://github.com/openchoreo/backstage-plugins/pull/670))
- **(Gateway)** Kubernetes Gateway API bumped to v1.5 on the standard channel, with expanded gateway module support (NGINX Gateway Fabric). ([#3819](https://github.com/openchoreo/openchoreo/pull/3819), [#3883](https://github.com/openchoreo/openchoreo/pull/3883), [#3888](https://github.com/openchoreo/openchoreo/pull/3888), [#240](https://github.com/openchoreo/community-modules/pull/240))
- **(Controller)** Cluster gateway service divided into internal and external services for tighter network boundaries. ([#4185](https://github.com/openchoreo/openchoreo/pull/4185), [#4122](https://github.com/openchoreo/openchoreo/pull/4122))
- **(Resources)** Resource MCP toolset enabled by default. ([#4092](https://github.com/openchoreo/openchoreo/pull/4092), [#4097](https://github.com/openchoreo/openchoreo/pull/4097))
- **(Build)** Build cache support added to speed up component builds. ([#3675](https://github.com/openchoreo/openchoreo/pull/3675))
- **(Portal Assistant)** Deployment status debug flow and automated build/runtime fix-prompt suggestions added. ([#3763](https://github.com/openchoreo/openchoreo/pull/3763), [#3867](https://github.com/openchoreo/openchoreo/pull/3867), [#3923](https://github.com/openchoreo/openchoreo/pull/3923))
- **(Modules)** KEDA-based autoscaling module for scale-to-zero support. ([#209](https://github.com/openchoreo/community-modules/pull/209))
- **(CRD)** `removes` section added to the Trait API for deleting rendered resources. ([#3573](https://github.com/openchoreo/openchoreo/pull/3573))
- **(Install)** Single-command k3d install script, with console login shown in the install summary. ([#4096](https://github.com/openchoreo/openchoreo/pull/4096), [#4183](https://github.com/openchoreo/openchoreo/pull/4183))
- **(Helm)** Global image registry and pull secret overrides, in support of air-gapped installs. ([#4182](https://github.com/openchoreo/openchoreo/pull/4182))
- **(CI)** GitHub Actions external CI integration. ([#3641](https://github.com/openchoreo/openchoreo/pull/3641))
- **(Autoscaling)** Scaled-to-zero workloads polled more frequently to detect scale-up sooner. ([#4308](https://github.com/openchoreo/openchoreo/pull/4308))
- **(Controller)** mTLS added to internal cluster gateway communication. ([#4256](https://github.com/openchoreo/openchoreo/pull/4256))
- **(API)** Manual trigger support added for cronjob release bindings. ([#4254](https://github.com/openchoreo/openchoreo/pull/4254))
- **(Helm)** Affinity and topology spread constraint support added. ([#4232](https://github.com/openchoreo/openchoreo/pull/4232))
- **(Observability)** Span status message added to span API responses. ([#4233](https://github.com/openchoreo/openchoreo/pull/4233))

### Enhancements

- **(Backstage UI)** Portal performance and UX polish: frontend response caching, a unified token-driven loading skeleton/spinner system, and virtualized log/event/trace/wirelog views. ([#676](https://github.com/openchoreo/backstage-plugins/pull/676), [#682](https://github.com/openchoreo/backstage-plugins/pull/682), [#633](https://github.com/openchoreo/backstage-plugins/pull/633))
- **(Observability)** Notification channel management views added to the Backstage portal. ([#4050](https://github.com/openchoreo/openchoreo/pull/4050), [#663](https://github.com/openchoreo/backstage-plugins/pull/663))
- **(Helm)** WebSocket upgrades enabled by default on KGateway for component exec. ([#4080](https://github.com/openchoreo/openchoreo/pull/4080), [#4066](https://github.com/openchoreo/openchoreo/pull/4066))
- **(API)** Endpoint URL resolution added for GRPCRoute and TLSRoute. ([#3592](https://github.com/openchoreo/openchoreo/pull/3592))
- **(Dependencies)** Kubernetes dependency updated to 1.36. ([#3596](https://github.com/openchoreo/openchoreo/pull/3596), [#3624](https://github.com/openchoreo/openchoreo/pull/3624))
- **(Controller)** Data plane annotations exposed to the render context. ([#3754](https://github.com/openchoreo/openchoreo/pull/3754))

### Bug Fixes

- **(Security)** Shell parameter injection in workflow templates fixed; root access removed from workflow templates. ([#4193](https://github.com/openchoreo/openchoreo/pull/4193), [#3600](https://github.com/openchoreo/openchoreo/pull/3600))
- **(Controller)** Webhook downtime during controller-manager rolling upgrades prevented. ([#3743](https://github.com/openchoreo/openchoreo/pull/3743))
- **(Controller)** Resource deletions now cascade correctly with precise finalize statuses. ([#3917](https://github.com/openchoreo/openchoreo/pull/3917))
- **(Controller)** Project finalization now allowed with an empty deployment pipeline. ([#4181](https://github.com/openchoreo/openchoreo/pull/4181))
- **(Helm)** Webhook race condition on first install resolved. ([#3606](https://github.com/openchoreo/openchoreo/pull/3606))
- **(CRD)** `oneOf`/`anyOf`/`allOf` values now preserved in component and trait rendering. ([#3816](https://github.com/openchoreo/openchoreo/pull/3816))
- **(API)** OAuth scopes now advertised in `WWW-Authenticate` and protected-resource metadata. ([#3223](https://github.com/openchoreo/openchoreo/pull/3223))
- **(Portal Assistant)** Fixed to pick up the latest logs when identifying and verifying fixes. ([#4177](https://github.com/openchoreo/openchoreo/pull/4177), [#4190](https://github.com/openchoreo/openchoreo/pull/4190))
- **(Security)** Workflow executor role scoped to least privilege. ([#4311](https://github.com/openchoreo/openchoreo/pull/4311))
- **(Controller)** Missing default plane errors now reported as `IsNotFound`. ([#4196](https://github.com/openchoreo/openchoreo/pull/4196))
- **(API)** Endpoint schema type now derived from protocol on workload create. ([#4266](https://github.com/openchoreo/openchoreo/pull/4266))
- **(API)** Logs now returned from all containers of a multi-container pod. ([#4236](https://github.com/openchoreo/openchoreo/pull/4236))

## v1.1.0

Changes since [v1.1.0-alpha-1](https://github.com/openchoreo/openchoreo/releases/tag/v1.1.0-alpha-1).

### Features

- **(Resources)** Introducing resource abstractions for openchoreo. ([#3392](https://github.com/openchoreo/openchoreo/pull/3392))
- **(FinOps Agent)** Introduce FinOps agent to openchoreo. ([#3358](https://github.com/openchoreo/openchoreo/pull/3358))
- **(Agent Sandboxing)** Introduce agent sandboxing in openchoreo. ([#3433](https://github.com/openchoreo/openchoreo/pull/3433))
- **(Portal Assistant)** Portal Assistant introduced as the AI assistant experience for OpenChoreo. ([#3455](https://github.com/openchoreo/openchoreo/pull/3455))
- **(Modules)** Introduce advance network observerbility features. ([#3270](https://github.com/openchoreo/openchoreo/pull/3270))
- **(Modules)** Agentgateway as an AI Gateway Module for OpenChoreo. ([#81](https://github.com/openchoreo/community-modules/pull/81))
- **(Secret Management)** Add support for managing secrets in external secret stores. ([#3261](https://github.com/openchoreo/openchoreo/pull/3261))
- **(API)** Secret API expanded with new CRUD operations. ([#3457](https://github.com/openchoreo/openchoreo/pull/3457))
- **(Observability)** Support AWS observability stack in openchoreo (cloudwatch, x-ray). ([#88](https://github.com/openchoreo/community-modules/pull/88), [#93](https://github.com/openchoreo/community-modules/pull/93), [#99](https://github.com/openchoreo/community-modules/pull/99))
- **(Authz)** Add CEL-based ABAC conditions.([#3243](https://github.com/openchoreo/openchoreo/pull/3243))
- **(Backstage UI)** Support event-driven catalog sync. ([#514](https://github.com/openchoreo/backstage-plugins/pull/514))
- **(Backstage UI)** Support installing openchoreo plugins into an existing backstage portal. ([#637](https://github.com/openchoreo/openchoreo.github.io/pull/637))

### Enhancements

- **(MCP)** Combine namespace and cluster resource MCP tools. ([#3431](https://github.com/openchoreo/openchoreo/pull/3431))
- **(Backstage UI)** Redesign environments page as split-view DAG canvas. ([#513](https://github.com/openchoreo/backstage-plugins/pull/513))
- **(Backstage UI)** Provide rollout restart capability for components. ([#513](https://github.com/openchoreo/backstage-plugins/pull/513))
- **(MCP)** Secret reference writes moved to the platform engineer toolset. ([#3504](https://github.com/openchoreo/openchoreo/pull/3504))
- **(CLI)** `--namespace` flag added to `componentrelease generate`. ([#3535](https://github.com/openchoreo/openchoreo/pull/3535))

### Bug Fixes

- **(API)** Empty string values are now allowed for environment variables and config files. ([#3534](https://github.com/openchoreo/openchoreo/pull/3534))
- **(API)** Webhook validation errors now return HTTP 422 with field paths. ([#3426](https://github.com/openchoreo/openchoreo/pull/3426))
- **(Controller)** GVK handling improved for data and observability planes. ([#3369](https://github.com/openchoreo/openchoreo/pull/3369))
- **(Controller)** Embedded trait `envConfigs` CEL bindings guarded against missing keys. ([#3520](https://github.com/openchoreo/openchoreo/pull/3520))
- **(CRD)** CEL expression validation now handles `oneOf`, `anyOf`, and `allOf` schemas. ([#3496](https://github.com/openchoreo/openchoreo/pull/3496))
- **(Observer)** Credentials support added to Observer CORS middleware. ([#3538](https://github.com/openchoreo/openchoreo/pull/3538))

### Deprecation Notice

- Git secret management APIs are deprecated and removed in v1.2
- Deprecated cluster-prefixed mcp tools. Hidden in v1.2 and removed in v1.3 (https://openchoreo.dev/docs/v1.1.x/reference/mcp-servers/#deprecated-cluster-prefixed-tools)

## v1.1.0-alpha-1

Changes since [v1.0.0](https://github.com/openchoreo/openchoreo/releases/tag/v1.0.0).

### Features

- **(CRD)** Resource abstraction CRDs and controllers for platform resource
  management. ([#3392](https://github.com/openchoreo/openchoreo/pull/3392))
- **(CRD)** Budget alert type added to ObservabilityAlertRule for cost
  monitoring. ([#3381](https://github.com/openchoreo/openchoreo/pull/3381))
- **(Authz)** CEL-based ABAC conditions support in role bindings with admission validation
  webhooks. ([#3243](https://github.com/openchoreo/openchoreo/pull/3243),
  [#3285](https://github.com/openchoreo/openchoreo/pull/3285))
- **(Controller)** Rolling restart support via `openchoreo.dev/restartedAt` annotation on
  ReleaseBinding. ([#3301](https://github.com/openchoreo/openchoreo/pull/3301))
- **(Controller)** Event-forwarder for event-driven Backstage catalog
  sync. ([#3382](https://github.com/openchoreo/openchoreo/pull/3382))
- **(API)** Secret creation API across all plane types (workflow, data,
  observability). ([#3261](https://github.com/openchoreo/openchoreo/pull/3261))
- **(API)** WorkflowRun deletion endpoint. ([#3062](https://github.com/openchoreo/openchoreo/pull/3062))
- **(MCP)** Expanded tool surface with workflow run status, logs, and events
  tools. ([#3269](https://github.com/openchoreo/openchoreo/pull/3269),
  [#3389](https://github.com/openchoreo/openchoreo/pull/3389))
- **(MCP)** Permission-based tool filtering with toolset and authz query
  parameters. ([#3201](https://github.com/openchoreo/openchoreo/pull/3201),
  [#3384](https://github.com/openchoreo/openchoreo/pull/3384))
- **(MCP)** FinOps agent for cost management and MCP server added to SRE
  agent. ([#3358](https://github.com/openchoreo/openchoreo/pull/3358),
  [#3351](https://github.com/openchoreo/openchoreo/pull/3351))
- **(Observability)** Budget alert CRUD operations and webhook
  actions. ([#3386](https://github.com/openchoreo/openchoreo/pull/3386))
- **(Observability)** Metrics adapter support and logs/tracing forwarded to external adapter by
  default. ([#3240](https://github.com/openchoreo/openchoreo/pull/3240),
  [#3307](https://github.com/openchoreo/openchoreo/pull/3307))
- **(Observability)** Alert suppression to deduplicate webhook
  notifications. ([#3132](https://github.com/openchoreo/openchoreo/pull/3132))
- **(Helm)** `extraVolumes`, `extraVolumeMounts`, `extraArgs`, and `appConfig` added to Backstage
  values. ([#3219](https://github.com/openchoreo/openchoreo/pull/3219))
- **(Backstage UI)** Dark theme support including cell-diagram
  styling. ([#499](https://github.com/openchoreo/backstage-plugins/pull/499))
- **(Backstage UI)** Environments page redesigned as split-view DAG canvas with detail
  panel. ([#513](https://github.com/openchoreo/backstage-plugins/pull/513))
- **(Backstage UI)** Rolling restart ("Rollout") support via
  UI. ([#516](https://github.com/openchoreo/backstage-plugins/pull/516))
- **(Backstage UI)** Secrets settings tab for managing
  secrets. ([#505](https://github.com/openchoreo/backstage-plugins/pull/505))
- **(Backstage UI)** Trace error status and span status added to traces
  view. ([#497](https://github.com/openchoreo/backstage-plugins/pull/497))

### Enhancements

- **(Helm)** `kube-prometheus-stack` dependency removed from
  data-plane. ([#3160](https://github.com/openchoreo/openchoreo/pull/3160))
- **(Samples)** Linter as custom CI workflow step
  sample. ([#3297](https://github.com/openchoreo/openchoreo/pull/3297))

### Bug Fixes

- **(Controller)** Trait-created secrets cleaned up on
  deletion. ([#3321](https://github.com/openchoreo/openchoreo/pull/3321))
- **(Controller)** File-mount volumes sorted to prevent rollout
  loops. ([#3303](https://github.com/openchoreo/openchoreo/pull/3303))
- **(Controller)** Traits validated to prevent workload resource
  creation. ([#2922](https://github.com/openchoreo/openchoreo/pull/2922))
- **(API)** Rendering fails when SecretKeyRef key missing from
  SecretReference. ([#3215](https://github.com/openchoreo/openchoreo/pull/3215))
- **(CRD)** `toServicePorts()` CEL function deduplicates service
  ports. ([#3157](https://github.com/openchoreo/openchoreo/pull/3157))
- **(CRD)** Timezone support added to `scheduled-task` component
  type. ([#3081](https://github.com/openchoreo/openchoreo/pull/3081))
- **(CLI)** Spec hash used to select release in binding
  generate. ([#3006](https://github.com/openchoreo/openchoreo/pull/3006))
- **(Install)** Quick-start scripts hardened against common
  misconfigurations. ([#3406](https://github.com/openchoreo/openchoreo/pull/3406))
- **(Backstage UI)** Environment dropdown scoped to project's deployment
  pipeline. ([#512](https://github.com/openchoreo/backstage-plugins/pull/512))
- **(Backstage UI)** Traces fetching logic handles multiple
  components. ([#492](https://github.com/openchoreo/backstage-plugins/pull/492))
- **(Backstage UI)** Intermediate login page re-introduced for in-browser redirect
  logins. ([#484](https://github.com/openchoreo/backstage-plugins/pull/484))

## v1.0.0

Changes since [v1.0.0-rc.2](https://github.com/openchoreo/openchoreo/releases/tag/v1.0.0-rc.2).

### Features

- **(Backstage UI)** Namespace definition editing with CRUD support via Definition tab for Domain
  entities. ([#479](https://github.com/openchoreo/backstage-plugins/pull/479))

### Enhancements

- **(Backstage UI)** Customized About cards with permission-gated edit links and renamed labels
  (Domain→Namespace, System→Project). ([#479](https://github.com/openchoreo/backstage-plugins/pull/479))
- **(Backstage UI)** Responsive layout for environment cards on wider
  screens. ([#471](https://github.com/openchoreo/backstage-plugins/pull/471))
- **(Backstage UI)** Required field validation in environment variable and file mount
  editors. ([#477](https://github.com/openchoreo/backstage-plugins/pull/477))
- **(Backstage UI)** Pagination for environment cards in deploy
  page. ([#476](https://github.com/openchoreo/backstage-plugins/pull/476))

### Bug Fixes

- **(Controller)** Repeated forbidden errors in controller logs from renderedrelease controller
  Secret listing fixed. ([#2935](https://github.com/openchoreo/openchoreo/pull/2935))
- **(API)** Component release generation missing `spec.workload.dependencies`
  fixed. ([#2934](https://github.com/openchoreo/openchoreo/pull/2934))
- **(MCP)** `create_component` tool parameter description for workflow parameters
  fixed. ([#2925](https://github.com/openchoreo/openchoreo/pull/2925))
- **(CLI)** `occ componentrelease generate` failing for ClusterComponentType and ClusterTrait
  fixed. ([#2928](https://github.com/openchoreo/openchoreo/pull/2928))
- **(Backstage UI)** Promotion path editor allowing same environment as source and target
  fixed. ([#478](https://github.com/openchoreo/backstage-plugins/pull/478))
- **(Backstage UI)** Missing namespace relationship for DeploymentPipeline entities in catalog
  fixed. ([#469](https://github.com/openchoreo/backstage-plugins/pull/469))

## v1.0.0-rc.2

Changes since [v1.0.0-rc.1](https://github.com/openchoreo/openchoreo/releases/tag/v1.0.0-rc.1).

### Breaking Changes

- **(CRD)** `REST` endpoint type removed from Workload. Use `HTTP` instead. ([#2785](https://github.com/openchoreo/openchoreo/pull/2785))
- **(Controller)** NetworkPolicy now allows ingress only from pods with the `openchoreo.dev/system-component` label, tightening data plane project boundary. ([#2876](https://github.com/openchoreo/openchoreo/pull/2876))
- **(Controller)** `connections` renamed to `dependencies` in CEL template context.
  `${connections.*}` becomes `${dependencies.*}` and `toContainerEnv()` becomes
  `toContainerEnvs()`. ([#2912](https://github.com/openchoreo/openchoreo/pull/2912))
- **(CLI)** `occ component scaffold` flags restructured: `--type` renamed to `--componenttype`,
  `--traits` and `--workflow` now resolve namespace-scoped resources only. Use
  `--clustercomponenttype`, `--clustertraits`, and `--clusterworkflow` for cluster-scoped
  resources. ([#2759](https://github.com/openchoreo/openchoreo/pull/2759))

### Features

- **(Controller)** `${workflowplane.secretStore}` context variable in Workflow and ClusterWorkflow
  CEL templates. ([#2902](https://github.com/openchoreo/openchoreo/pull/2902))
- **(MCP)** `query_alerts` and `query_incidents` tools for querying fired alerts and incidents. ([#2751](https://github.com/openchoreo/openchoreo/pull/2751))
- **(MCP)** `create_release_binding` tool for deploying a component release to an environment. ([#2794](https://github.com/openchoreo/openchoreo/pull/2794))
- **(Backstage UI)** Resource definition tab for Component and Project entities. ([#423](https://github.com/openchoreo/backstage-plugins/pull/423), [#453](https://github.com/openchoreo/backstage-plugins/pull/453))
- **(Backstage UI)** Template quick-create from search with type-specific icons. ([#454](https://github.com/openchoreo/backstage-plugins/pull/454))

### Enhancements

- **(CRD)** Admission webhook validation for Workflow and ClusterWorkflow resources. ([#2847](https://github.com/openchoreo/openchoreo/pull/2847))
- **(CRD)** OpenAPI v3 JSON Schema validation for ComponentType, ClusterComponentType, Trait, and ClusterTrait schema fields. ([#2852](https://github.com/openchoreo/openchoreo/pull/2852))
- **(CRD)** Validation rejects resource templates with hardcoded `metadata.namespace`; only `${metadata.namespace}` allowed. ([#2832](https://github.com/openchoreo/openchoreo/pull/2832))
- **(CRD)** Typed return types for CEL helper functions, enabling validation of field access errors in `forEach` loops. ([#2850](https://github.com/openchoreo/openchoreo/pull/2850))
- **(CRD)** Improved workload generation workflow template. ([#2819](https://github.com/openchoreo/openchoreo/pull/2819))
- **(API)** `deletionTimestamp` and `deletionGracePeriodSeconds` fields added to ObjectMeta schema. ([#2853](https://github.com/openchoreo/openchoreo/pull/2853))
- **(MCP)** Component dependencies exposed in `get_component_release` and `get_release_binding` tools. ([#2835](https://github.com/openchoreo/openchoreo/pull/2835))
- **(MCP)** Platform engineer toolset enabled by default. ([#2747](https://github.com/openchoreo/openchoreo/pull/2747))
- **(CLI)** Mixed-scope resources in `occ component scaffold` with `--clustercomponenttype`, `--clustertraits`, and `--clusterworkflow` flags. ([#2759](https://github.com/openchoreo/openchoreo/pull/2759))
- **(CLI)** Short flags `-n` (namespace), `-p` (project), `-c` (component) for common options. ([#2833](https://github.com/openchoreo/openchoreo/pull/2833))
- **(Helm)** Backstage authentication `redirectFlow` toggle for login mode. ([#2834](https://github.com/openchoreo/openchoreo/pull/2834))
- **(Helm)** Removed OpenTelemetry Collector, Fluent Bit, and unused observability plane sub-chart dependencies from Helm charts. ([#2878](https://github.com/openchoreo/openchoreo/pull/2878), [#2809](https://github.com/openchoreo/openchoreo/pull/2809), [#2737](https://github.com/openchoreo/openchoreo/pull/2737))
- **(Helm)** Thunder bumped to v0.28.0 with improved user attribute handling. ([#2776](https://github.com/openchoreo/openchoreo/pull/2776))
- **(Backstage UI)** Deployment pipeline selector in project creation and project overview page. ([#419](https://github.com/openchoreo/backstage-plugins/pull/419), [#420](https://github.com/openchoreo/backstage-plugins/pull/420))
- **(Backstage UI)** Endpoint editor improvements: schema type auto-derived from endpoint type, schema-aware placeholders, and API entities created only for endpoints with schemas. ([#428](https://github.com/openchoreo/backstage-plugins/pull/428))
- **(Backstage UI)** Entity ownership resolution from `backstage.io/owner` CR annotations. ([#434](https://github.com/openchoreo/backstage-plugins/pull/434))
- **(Backstage UI)** Workload details (container images, repository, revision) in workflow run details view. ([#436](https://github.com/openchoreo/backstage-plugins/pull/436))
- **(Backstage UI)** Deletion-marked visual indicators on catalog graph nodes. ([#437](https://github.com/openchoreo/backstage-plugins/pull/437))
- **(Backstage UI)** Workflow run retention time (TTL) display. ([#445](https://github.com/openchoreo/backstage-plugins/pull/445))
- **(Backstage UI)** Edit functionality in role binding detail dialog. ([#447](https://github.com/openchoreo/backstage-plugins/pull/447))
- **(Backstage UI)** Overhauled search with Cmd+K/Ctrl+K shortcut, kind icons, and custom filters. ([#448](https://github.com/openchoreo/backstage-plugins/pull/448))
- **(Backstage UI)** Custom recently visited card with kind-aware colors and icons. ([#449](https://github.com/openchoreo/backstage-plugins/pull/449))
- **(Backstage UI)** "Cluster" role type chip in namespace role binding views. ([#421](https://github.com/openchoreo/backstage-plugins/pull/421))
- **(Backstage UI)** Improved array field display and description styling in scaffolder forms. ([#418](https://github.com/openchoreo/backstage-plugins/pull/418))
- **(Backstage UI)** Scaffolder review step rewritten with template-aware structured sections. ([#426](https://github.com/openchoreo/backstage-plugins/pull/426))
- **(Backstage UI)** Default role templates updated with platformEngineer and SRE roles. ([#425](https://github.com/openchoreo/backstage-plugins/pull/425))
- **(Backstage UI)** Default log sort order changed to ascending (oldest first). ([#442](https://github.com/openchoreo/backstage-plugins/pull/442))
- **(Backstage UI)** Log entry copy button always visible instead of hover-only. ([#446](https://github.com/openchoreo/backstage-plugins/pull/446))
- **(Backstage UI)** Sign-in flow switched from popup to redirect-based OAuth by default. ([#440](https://github.com/openchoreo/backstage-plugins/pull/440))
- **(Backstage UI)** Separate view permissions for alerts and incidents. ([#462](https://github.com/openchoreo/backstage-plugins/pull/462))
- **(Backstage UI)** Git secrets management UI improved with search, redesigned toolbar, and improved dialog layouts. ([#465](https://github.com/openchoreo/backstage-plugins/pull/465))
- **(Backstage UI)** "Invoke URLs" renamed to "Endpoint URLs" with clickable links. ([#467](https://github.com/openchoreo/backstage-plugins/pull/467))
- **(Backstage UI)** Default or first namespace pre-selected during resource creation. ([#457](https://github.com/openchoreo/backstage-plugins/pull/457))
- **(Backstage UI)** Helper texts for environment variables and file mounts in Workload Editor. ([#455](https://github.com/openchoreo/backstage-plugins/pull/455))
- **(Backstage UI)** Keyboard shortcut hint shown in search modal with improved auto-focus. ([#451](https://github.com/openchoreo/backstage-plugins/pull/451))
- **(Backstage UI)** "promotesTo/promotedBy" relationship labels renamed to "deploysTo/deployedBy". ([#456](https://github.com/openchoreo/backstage-plugins/pull/456))
- **(Backstage UI)** "OpenChoreo Catalog" page title renamed to "Catalog". ([#459](https://github.com/openchoreo/backstage-plugins/pull/459))
- **(Backstage UI)** Deletion badge and disabled navigation for entities marked for deletion. ([#463](https://github.com/openchoreo/backstage-plugins/pull/463))

### Bug Fixes

- **(Controller)** Environment finalizer stuck in infinite retry when deleting namespace with ClusterDataPlane reference fixed. ([#2769](https://github.com/openchoreo/openchoreo/pull/2769))
- **(Controller)** ReleaseBindings not deleted during environment deletion fixed. ([#2881](https://github.com/openchoreo/openchoreo/pull/2881))
- **(Controller)** DataPlane and ClusterDataPlane status not persisted when cluster-gateway unreachable fixed. ([#2778](https://github.com/openchoreo/openchoreo/pull/2778))
- **(Controller)** Trait schema cache collisions when Trait and ClusterTrait share the same name fixed. ([#2842](https://github.com/openchoreo/openchoreo/pull/2842))
- **(Controller)** Workflow run deletion failing for ClusterWorkflow references fixed. ([#2875](https://github.com/openchoreo/openchoreo/pull/2875))
- **(Controller)** Intermittent agent disconnects when HA (multiple replicas) enabled fixed. ([#2828](https://github.com/openchoreo/openchoreo/pull/2828))
- **(Controller)** Default component type descriptions corrected. ([#2732](https://github.com/openchoreo/openchoreo/pull/2732))
- **(CLI)** Server error messages now shown instead of bare HTTP status codes. ([#2738](https://github.com/openchoreo/openchoreo/pull/2738))
- **(CLI)** Descriptive error shown for missing positional arguments instead of generic message. ([#2780](https://github.com/openchoreo/openchoreo/pull/2780))
- **(Helm)** Missing default role permissions for component CRUD, secret references, and observability management fixed. ([#2761](https://github.com/openchoreo/openchoreo/pull/2761))
- **(Helm)** Missing Helm values for quick-start observability MCP server fixed. ([#2745](https://github.com/openchoreo/openchoreo/pull/2745))
- **(Helm)** Missing `workload:view` permission in workload-publisher role fixed. ([#2904](https://github.com/openchoreo/openchoreo/pull/2904))
- **(Observability)** Observer API `total` field in logs, traces, and spans responses returning item count instead of total result count fixed. ([#2911](https://github.com/openchoreo/openchoreo/pull/2911))
- **(Install)** `check-status.sh` script updated to use correct component labels and namespaces. ([#2820](https://github.com/openchoreo/openchoreo/pull/2820))
- **(Backstage UI)** Deny policies ignored in permission evaluation and catalog visibility fixed. ([#439](https://github.com/openchoreo/backstage-plugins/pull/439))
- **(Backstage UI)** Role deletion with active bindings now prevented with clear error. ([#424](https://github.com/openchoreo/backstage-plugins/pull/424))
- **(Backstage UI)** Display names not appearing consistently in breadcrumb navigation fixed. ([#438](https://github.com/openchoreo/backstage-plugins/pull/438))
- **(Backstage UI)** Endpoints tab incorrectly showing for CronJob/Job types fixed. ([#443](https://github.com/openchoreo/backstage-plugins/pull/443))
- **(Backstage UI)** Environment overrides using latest workload instead of component release snapshot fixed. ([#430](https://github.com/openchoreo/backstage-plugins/pull/430))
- **(Backstage UI)** Traces waterfall view span color fixed. ([#468](https://github.com/openchoreo/backstage-plugins/pull/468))
- **(Backstage UI)** Cluster workflow creation failing with template fixed. ([#460](https://github.com/openchoreo/backstage-plugins/pull/460))
- **(Backstage UI)** Microsoft Entra JWT claims for profile extraction during sign-in fixed. ([#458](https://github.com/openchoreo/backstage-plugins/pull/458))
- **(Backstage UI)** Row height overflow and horizontal scroll in project components card fixed. ([#452](https://github.com/openchoreo/backstage-plugins/pull/452))

## v1.0.0-rc.1

Changes since [v0.17.0](https://github.com/openchoreo/openchoreo/releases/tag/v0.17.0).

### Breaking Changes

- **(CRD)** BuildPlane renamed to WorkflowPlane. `BuildPlane` → `WorkflowPlane`,
  `ClusterBuildPlane` → `ClusterWorkflowPlane`. ([#2574](https://github.com/openchoreo/openchoreo/pull/2574))
- **(CRD)** Schema definition changed to openAPIV3Schema. ComponentTypes, Traits, and Workflows now
  use standard OpenAPI v3 schema format. The old inline schema syntax is no longer
  supported. ([#2547](https://github.com/openchoreo/openchoreo/pull/2547), [#2539](https://github.com/openchoreo/openchoreo/pull/2539), [#2679](https://github.com/openchoreo/openchoreo/pull/2679))
  ```yaml
  # Before
  schema:
    parameters:
      replicas: "integer | default=1"

  # After
  parameters:
    openAPIV3Schema:
      type: object
      properties:
        replicas:
          type: integer
          default: 1
  ```
- **(CRD)** Connections renamed to Dependencies in Workload. The `connections` field is now
  `dependencies` with a restructured spec. ([#2510](https://github.com/openchoreo/openchoreo/pull/2510), [#2531](https://github.com/openchoreo/openchoreo/pull/2531))
- **(CRD)** `AuthzClusterRole` renamed to `ClusterAuthzRole`. CRD names follow Kubernetes naming
  conventions with `Cluster` prefix. ([#2606](https://github.com/openchoreo/openchoreo/pull/2606))
  ```yaml
  # Before
  kind: AuthzClusterRole
  # After
  kind: ClusterAuthzRole
  ```
- **(CRD)** `AuthzClusterRoleBinding` renamed to `ClusterAuthzRoleBinding`. ([#2606](https://github.com/openchoreo/openchoreo/pull/2606))
  ```yaml
  # Before
  kind: AuthzClusterRoleBinding
  # After
  kind: ClusterAuthzRoleBinding
  ```
- **(CRD)** `secretRef` renamed to `secretKeyRef` across CRDs. Affects DataPlane, ClusterDataPlane,
  and Workload resources. ([#2642](https://github.com/openchoreo/openchoreo/pull/2642))
- **(CRD)** `traitOverrides` renamed to `traitEnvironmentConfigs` in ReleaseBinding. Also
  `componentTypeEnvOverrides` → `componentTypeEnvironmentConfigs`. ([#2607](https://github.com/openchoreo/openchoreo/pull/2607))
- **(CRD)** `targetPath` renamed to `scope` in AuthzRoleBinding. ([#2580](https://github.com/openchoreo/openchoreo/pull/2580))
- **(CRD)** Role binding specs support multiple role mappings. Single `roleRef` + `targetPath`
  replaced with `roleMappings` array in both `AuthzRoleBinding` and
  `ClusterAuthzRoleBinding`. ([#2568](https://github.com/openchoreo/openchoreo/pull/2568))
  ```yaml
  # Before
  spec:
    roleRef:
      kind: AuthzRole
      name: developer
    targetPath:
      project: my-project

  # After
  spec:
    roleMappings:
      - roleRef:
          kind: AuthzRole
          name: developer
        scope:
          project: my-project
  ```
- **(CRD)** Removed approval fields from DeploymentPipeline. `requiresApproval` and
  `isManualApprovalRequired` removed from `spec.promotionPaths[].targetEnvironmentRefs[]`.
  `sourceEnvironmentRef` changed from string to object with `kind` and `name`
  fields. ([#2651](https://github.com/openchoreo/openchoreo/pull/2651))
- **(CRD)** DeploymentPipelineRef changed from string to object. Now requires `kind` and `name`
  fields. ([#2461](https://github.com/openchoreo/openchoreo/pull/2461))
  ```yaml
  # Before
  deploymentPipelineRef: my-pipeline

  # After
  deploymentPipelineRef:
    kind: DeploymentPipeline
    name: my-pipeline
  ```
- **(CRD)** DeploymentPipeline environment references changed to objects. `kind` field added to
  `spec.promotionPaths[].targetEnvironmentRefs[]`. `spec.promotionPaths[].sourceEnvironmentRef`
  changed from string to object with `kind` and `name`
  fields. ([#2544](https://github.com/openchoreo/openchoreo/pull/2544), [#2594](https://github.com/openchoreo/openchoreo/pull/2594))
- **(CRD)** ComponentRelease traits changed from map to array. Traits now include `kind`, `name`,
  and `spec` fields. ComponentType reference also includes `kind` and `name`. ([#2694](https://github.com/openchoreo/openchoreo/pull/2694), [#2687](https://github.com/openchoreo/openchoreo/pull/2687))
- **(CRD)** Default workflow ref kind changed to ClusterWorkflow. Component and WorkflowRun workflow
  references now default to `ClusterWorkflow` kind instead of `Workflow`. ([#2667](https://github.com/openchoreo/openchoreo/pull/2667))
- **(CRD)** ObservabilityAlertRule restructured. Removed `enableAiRootCauseAnalysis` and
  `notificationChannel` fields. Replaced with `actions` struct containing `notifications` and
  optional `incident` configuration. ([#2470](https://github.com/openchoreo/openchoreo/pull/2470))
- **(CRD)** `imagePullSecretRefs` removed from DataPlane and ClusterDataPlane. ([#2297](https://github.com/openchoreo/openchoreo/pull/2297))
- **(CRD)** `openchoreo.dev/controlplane-namespace` label renamed to
  `openchoreo.dev/control-plane`. ([#2576](https://github.com/openchoreo/openchoreo/pull/2576), [#2668](https://github.com/openchoreo/openchoreo/pull/2668), [#2681](https://github.com/openchoreo/openchoreo/pull/2681))
- **(CRD)** Workflow authz role renamed to `workload-publisher`. ([#2497](https://github.com/openchoreo/openchoreo/pull/2497))
- **(CRD)** Deprecated CRDs removed: ConfigurationGroup, Build, GitCommitRequest,
  DeploymentTrack. ([#2297](https://github.com/openchoreo/openchoreo/pull/2297))
- **(CRD)** Release CRD renamed to RenderedRelease. All references to `Release` resources must be
  updated to `RenderedRelease`. ([#2484](https://github.com/openchoreo/openchoreo/pull/2484))
- **(CRD)** `suspend` state removed from ReleaseBinding. ([#2706](https://github.com/openchoreo/openchoreo/pull/2706))
- **(CRD)** Workflow ref is now immutable in WorkflowRun. Workflow kind and name cannot be changed
  after creation. ([#2657](https://github.com/openchoreo/openchoreo/pull/2657))
- **(CRD)** `api-configuration` trait removed from default resources. ([#2684](https://github.com/openchoreo/openchoreo/pull/2684))
- **(API)** Legacy API routes removed. The `/legacy` prefix fallback and migration router have been
  removed. All clients must use the current API routes. ([#2588](https://github.com/openchoreo/openchoreo/pull/2588))
- **(API)** Deploy and promote endpoints removed. Use ReleaseBinding CRUD operations
  instead. ([#2569](https://github.com/openchoreo/openchoreo/pull/2569))
- **(API)** Legacy release resource endpoints removed. ([#2551](https://github.com/openchoreo/openchoreo/pull/2551))
- **(API)** ListActions API returns `ActionInfo` objects. Previously returned plain string arrays,
  now returns objects with `name` and `lowestScope` fields. ([#2602](https://github.com/openchoreo/openchoreo/pull/2602))
- **(API)** `releases` renamed to `renderedReleases` in resource tree API response. ([#2500](https://github.com/openchoreo/openchoreo/pull/2500))
- **(API)** Observer URL and RCA agent URL endpoints removed. ([#2466](https://github.com/openchoreo/openchoreo/pull/2466))
- **(API)** User types endpoint path updated to include authentication prefix. ([#2524](https://github.com/openchoreo/openchoreo/pull/2524))
- **(API)** `user_types` renamed to `subject_types` in observer auth config. ([#2534](https://github.com/openchoreo/openchoreo/pull/2534))
- **(API)** Legacy auto-build HTTP handler removed. ([#2518](https://github.com/openchoreo/openchoreo/pull/2518))
- **(API)** `component:deploy` permission action removed from action registry. ([#2597](https://github.com/openchoreo/openchoreo/pull/2597))
- **(CLI)** `--set` flag uses Helm-style paths. Override paths now follow Helm
  conventions. ([#2537](https://github.com/openchoreo/openchoreo/pull/2537))
- **(Helm)** Build plane chart renamed to `openchoreo-workflow-plane`. The `openchoreo-build-plane`
  chart no longer exists. ([#2574](https://github.com/openchoreo/openchoreo/pull/2574))
- **(Helm)** WSO2 API platform chart removed from data plane Helm chart. Now available as a
  community module. ([#2646](https://github.com/openchoreo/openchoreo/pull/2646))
- **(Helm)** Default observability module charts removed from observability-plane Helm chart. Now
  available as community modules. ([#2675](https://github.com/openchoreo/openchoreo/pull/2675))
- **(Helm)** Observer role renamed to `observer-resource-reader`. ([#2661](https://github.com/openchoreo/openchoreo/pull/2661))
- **(Backstage UI)** Build plane renamed to workflow plane throughout the UI. ([#375](https://github.com/openchoreo/backstage-plugins/pull/375))

### Features

- **(CRD)** ClusterWorkflow resource added. Cluster-scoped version of Workflow for shared workflow definitions. ([#2465](https://github.com/openchoreo/openchoreo/pull/2465))
- **(CRD)** Cluster-scoped resources (ClusterComponentType, ClusterTrait, ClusterWorkflow) used as default platform resources. ([#2532](https://github.com/openchoreo/openchoreo/pull/2532))
- **(CRD)** Cluster trait validation support. ([#2486](https://github.com/openchoreo/openchoreo/pull/2486))
- **(CRD)** Scope field in ClusterAuthzRoleBinding for scoped access control. ([#2591](https://github.com/openchoreo/openchoreo/pull/2591))
- **(CRD)** Component workflow validation in WorkflowRun. ([#2667](https://github.com/openchoreo/openchoreo/pull/2667))
- **(API)** ComponentRelease create and delete endpoints. ([#2620](https://github.com/openchoreo/openchoreo/pull/2620))
- **(API)** `labelSelector` query parameter for all list APIs. ([#2560](https://github.com/openchoreo/openchoreo/pull/2560))
- **(API)** `apiVersion` and `kind` fields in all CRD API responses. ([#2456](https://github.com/openchoreo/openchoreo/pull/2456))
- **(API)** Alerts, incidents querying and incident update endpoints. ([#2527](https://github.com/openchoreo/openchoreo/pull/2527), [#2550](https://github.com/openchoreo/openchoreo/pull/2550))
- **(API)** Alert and incident entry storage for observability plane. ([#2509](https://github.com/openchoreo/openchoreo/pull/2509))
- **(API)** CRUD endpoints for cluster workflows. ([#2489](https://github.com/openchoreo/openchoreo/pull/2489))
- **(API)** Git secret creation with cluster workflow plane support. ([#2700](https://github.com/openchoreo/openchoreo/pull/2700))
- **(CLI)** ClusterWorkflow commands: apply, list, get, delete, run, logs. ([#2494](https://github.com/openchoreo/openchoreo/pull/2494), [#2653](https://github.com/openchoreo/openchoreo/pull/2653), [#2674](https://github.com/openchoreo/openchoreo/pull/2674))
- **(CLI)** ClusterWorkflowPlane list, get, and delete commands. ([#2691](https://github.com/openchoreo/openchoreo/pull/2691))
- **(CLI)** ClusterDataPlane and ClusterObservabilityPlane commands. ([#2680](https://github.com/openchoreo/openchoreo/pull/2680))
- **(CLI)** Workflow delete command. ([#2601](https://github.com/openchoreo/openchoreo/pull/2601))
- **(CLI)** `--tail` flag for `component logs` command. ([#2533](https://github.com/openchoreo/openchoreo/pull/2533))
- **(Helm)** Default authorization roles (admin, developer, sre, platform-engineer) shipped in Helm values. ([#2268](https://github.com/openchoreo/openchoreo/pull/2268))
- **(MCP)** Manage cluster workflows. ([#2489](https://github.com/openchoreo/openchoreo/pull/2489))
- **(MCP)** Platform engineering tools for managing ComponentTypes, Traits, ComponentReleases, DeploymentPipelines, and cluster plane resources. ([#2599](https://github.com/openchoreo/openchoreo/pull/2599))
- **(Observability)** Configurable JWT auth for RCA agent and refined remediation model. ([#2614](https://github.com/openchoreo/openchoreo/pull/2614))
- **(Samples)** AWS RDS PostgreSQL create/delete generic workflow sample. ([#2577](https://github.com/openchoreo/openchoreo/pull/2577))
- **(Backstage UI)** Alerts and incidents support in observability plugin with incident indicators on environment cards. ([#361](https://github.com/openchoreo/backstage-plugins/pull/361), [#344](https://github.com/openchoreo/backstage-plugins/pull/344), [#371](https://github.com/openchoreo/backstage-plugins/pull/371))
- **(Backstage UI)** Cluster-scoped resource support: ClusterWorkflow page, ClusterDataPlane entities, and dynamic kind filtering. ([#364](https://github.com/openchoreo/backstage-plugins/pull/364), [#382](https://github.com/openchoreo/backstage-plugins/pull/382), [#370](https://github.com/openchoreo/backstage-plugins/pull/370), [#345](https://github.com/openchoreo/backstage-plugins/pull/345))
- **(Backstage UI)** Permission-based access control: proactive permission checks, permission filtering, 403 error handling, and permission gates for traces and RCA. ([#359](https://github.com/openchoreo/backstage-plugins/pull/359), [#358](https://github.com/openchoreo/backstage-plugins/pull/358), [#351](https://github.com/openchoreo/backstage-plugins/pull/351), [#356](https://github.com/openchoreo/backstage-plugins/pull/356), [#363](https://github.com/openchoreo/backstage-plugins/pull/363), [#366](https://github.com/openchoreo/backstage-plugins/pull/366), [#386](https://github.com/openchoreo/backstage-plugins/pull/386))
- **(Backstage UI)** Access control views updated with cluster role and mapping permissions support. ([#380](https://github.com/openchoreo/backstage-plugins/pull/380), [#378](https://github.com/openchoreo/backstage-plugins/pull/378), [#385](https://github.com/openchoreo/backstage-plugins/pull/385))
- **(Backstage UI)** Delete support for all OpenChoreo resource types. ([#377](https://github.com/openchoreo/backstage-plugins/pull/377))
- **(Backstage UI)** DeploymentPipeline scaffolder template with permission checks. ([#383](https://github.com/openchoreo/backstage-plugins/pull/383))
- **(Backstage UI)** Component trait configs moved to deploy page with revamped configure and deploy wizard. ([#362](https://github.com/openchoreo/backstage-plugins/pull/362))
- **(Backstage UI)** Hierarchy-aware navigation breadcrumbs. ([#367](https://github.com/openchoreo/backstage-plugins/pull/367))
- **(Backstage UI)** Context-aware create button on catalog page. ([#393](https://github.com/openchoreo/backstage-plugins/pull/393))
- **(Backstage UI)** Form/YAML toggle for workflow trigger with custom build parameters support. ([#350](https://github.com/openchoreo/backstage-plugins/pull/350), [#399](https://github.com/openchoreo/backstage-plugins/pull/399))
- **(Backstage UI)** `displayName` field added to YAML editors and templates in scaffolder. ([#400](https://github.com/openchoreo/backstage-plugins/pull/400))
- **(Backstage UI)** Skeleton loaders added to create page during template loading. ([#405](https://github.com/openchoreo/backstage-plugins/pull/405))
- **(Backstage UI)** DeploymentStatusCard replacing ProductionOverviewCard. ([#395](https://github.com/openchoreo/backstage-plugins/pull/395))
- **(Backstage UI)** Deselect-all toggle for kind and project filters. ([#372](https://github.com/openchoreo/backstage-plugins/pull/372))
- **(Backstage UI)** Catalog listing external icon opens in new tab. ([#391](https://github.com/openchoreo/backstage-plugins/pull/391))
- **(Backstage UI)** Workflow plane linked to workflow with project mapping removed. ([#389](https://github.com/openchoreo/backstage-plugins/pull/389))
- **(Backstage UI)** ObservabilityProjectRuntimeLogs component. ([#335](https://github.com/openchoreo/backstage-plugins/pull/335))
- **(Backstage UI)** EntityRelationWarning made collapsible with platform kinds filtered. ([#360](https://github.com/openchoreo/backstage-plugins/pull/360))
- **(Backstage UI)** Auth providers section removed from settings. ([#342](https://github.com/openchoreo/backstage-plugins/pull/342))
- **(Backstage UI)** WorkflowRun management support for cluster-scoped workflows, including view, trigger, and logs. ([#392](https://github.com/openchoreo/backstage-plugins/pull/392), [#376](https://github.com/openchoreo/backstage-plugins/pull/376))

### Enhancements

- **(CRD)** Workflow annotations replaced with labels and schema extensions. ([#2616](https://github.com/openchoreo/openchoreo/pull/2616))
- **(CRD)** Paketo buildpack builder introduced for build workflows. ([#2557](https://github.com/openchoreo/openchoreo/pull/2557))
- **(CLI)** Command aliases improved for consistency. ([#2565](https://github.com/openchoreo/openchoreo/pull/2565))
- **(CLI)** `--set` value typing and escaped-dot handling hardened. ([#2541](https://github.com/openchoreo/openchoreo/pull/2541))
- **(CLI)** Command descriptions updated for cluster authz role and binding commands. ([#2615](https://github.com/openchoreo/openchoreo/pull/2615))
- **(Helm)** External secret references used in observability plane. ([#2554](https://github.com/openchoreo/openchoreo/pull/2554))
- **(Helm)** Thunder v0.24.0 → v0.26.0 ([#2593](https://github.com/openchoreo/openchoreo/pull/2593))
- **(Observability)** RCA agent report backend switched from OpenSearch to SQLite (default) with PostgreSQL support. ([#2468](https://github.com/openchoreo/openchoreo/pull/2468))
- **(Backstage UI)** RCA quick fixes refactored to singular change field and file card UI. ([#374](https://github.com/openchoreo/backstage-plugins/pull/374))
- **(Backstage UI)** Environment overview cards (hosted environments, linked planes, pipelines, deployed components) made clickable with consistent styling. ([#390](https://github.com/openchoreo/backstage-plugins/pull/390))
- **(Backstage UI)** Cell diagram and platform graph panning, zoom, and positioning improved. ([#336](https://github.com/openchoreo/backstage-plugins/pull/336), [#337](https://github.com/openchoreo/backstage-plugins/pull/337))
- **(Backstage UI)** Scaffolder review step shows full path for selected scope. ([#334](https://github.com/openchoreo/backstage-plugins/pull/334))
- **(Backstage UI)** API page cards reordered with duplicate namespace filter removed. ([#388](https://github.com/openchoreo/backstage-plugins/pull/388))
- **(Backstage UI)** Component creation steps reordered. ([#410](https://github.com/openchoreo/backstage-plugins/pull/410))
- **(Backstage UI)** More resource YAML fields (uid, creationTimestamp, generation, status) shown in Definition Tab editor. ([#408](https://github.com/openchoreo/backstage-plugins/pull/408))
- **(Backstage UI)** Git secret creation scoped to workflow plane with improved secret filtering. ([#406](https://github.com/openchoreo/backstage-plugins/pull/406))

### Bug Fixes

- **(CRD)** Missing types in workflow schemas fixed. ([#2521](https://github.com/openchoreo/openchoreo/pull/2521))
- **(API)** Component validation removed from update path. ([#2631](https://github.com/openchoreo/openchoreo/pull/2631))
- **(API)** Generate release endpoint fixed to handle embedded traits. ([#2579](https://github.com/openchoreo/openchoreo/pull/2579))
- **(API)** Alerting endpoints in observer fixed. ([#2508](https://github.com/openchoreo/openchoreo/pull/2508))
- **(API)** Release generation action check fixed. ([#2688](https://github.com/openchoreo/openchoreo/pull/2688))
- **(API)** Metadata object no longer sent in workflow logs response. ([#2455](https://github.com/openchoreo/openchoreo/pull/2455))
- **(API)** Component schema updated in OpenAPI spec. ([#2649](https://github.com/openchoreo/openchoreo/pull/2649))
- **(API)** Missing workflow kind ref in WorkflowRun OpenAPI spec fixed. ([#2641](https://github.com/openchoreo/openchoreo/pull/2641))
- **(API)** Builds skipped for non-matching branches on webhook events. ([#2519](https://github.com/openchoreo/openchoreo/pull/2519))
- **(Controller)** Workflow kind passed correctly when starting component workflow run. ([#2669](https://github.com/openchoreo/openchoreo/pull/2669))
- **(Controller)** ReleaseBinding Ready condition always set and CrashLoopBackOff detected. ([#2698](https://github.com/openchoreo/openchoreo/pull/2698))
- **(Controller)** Cluster-agent 401 errors after ~1 hour on clusters with bound ServiceAccount tokens (e.g., AKS) fixed. ([#2722](https://github.com/openchoreo/openchoreo/pull/2722))
- **(CLI)** WorkflowRun list no longer always shows Pending status. ([#2654](https://github.com/openchoreo/openchoreo/pull/2654))
- **(CLI)** WorkflowRun creation fixed. ([#2634](https://github.com/openchoreo/openchoreo/pull/2634))
- **(CLI)** Scaffold command fixed to use cluster-scoped resources. ([#2696](https://github.com/openchoreo/openchoreo/pull/2696))
- **(CLI)** Existing release binding handled in deploy flow. ([#2678](https://github.com/openchoreo/openchoreo/pull/2678))
- **(Helm)** Missing property field in external secrets fixed. ([#2452](https://github.com/openchoreo/openchoreo/pull/2452))
- **(Helm)** Missing ClusterWorkflow view permission in backstage catalog reader role fixed. ([#2570](https://github.com/openchoreo/openchoreo/pull/2570))
- **(Helm)** Missing ClusterWorkflow permission in cluster role fixed. ([#2566](https://github.com/openchoreo/openchoreo/pull/2566))
- **(Helm)** Missing ClusterRoles RBAC and ClusterTrait kind in embedded traits sample fixed. ([#2714](https://github.com/openchoreo/openchoreo/pull/2714))
- **(Observability)** Observer and tracing adapter integration fixed. ([#2467](https://github.com/openchoreo/openchoreo/pull/2467))
- **(Observability)** Alert rule GET response fixed to return full alert rule instead of only rule IDs. ([#2552](https://github.com/openchoreo/openchoreo/pull/2552))
- **(Install)** Multiple quick-start and installation fixes. ([#2664](https://github.com/openchoreo/openchoreo/pull/2664), [#2672](https://github.com/openchoreo/openchoreo/pull/2672), [#2685](https://github.com/openchoreo/openchoreo/pull/2685), [#2689](https://github.com/openchoreo/openchoreo/pull/2689), [#2690](https://github.com/openchoreo/openchoreo/pull/2690), [#2692](https://github.com/openchoreo/openchoreo/pull/2692), [#2693](https://github.com/openchoreo/openchoreo/pull/2693))
- **(Backstage UI)** Workflow parameters and type extraction fixed. ([#394](https://github.com/openchoreo/backstage-plugins/pull/394))
- **(Backstage UI)** Workflow kind propagated correctly through build trigger flow. ([#381](https://github.com/openchoreo/backstage-plugins/pull/381))
- **(Backstage UI)** Workflow status handling and UI components fixed. ([#387](https://github.com/openchoreo/backstage-plugins/pull/387))
- **(Backstage UI)** Project dropdown conditionally shown only when namespace is selected. ([#398](https://github.com/openchoreo/backstage-plugins/pull/398))
- **(Backstage UI)** In-app navigation triggered for links in CompactEntityHeader. ([#396](https://github.com/openchoreo/backstage-plugins/pull/396))
- **(Backstage UI)** Release binding status handling and conditions display improved. ([#349](https://github.com/openchoreo/backstage-plugins/pull/349))
- **(Backstage UI)** Glitch effect in traits configuration during component creation wizard fixed. ([#339](https://github.com/openchoreo/backstage-plugins/pull/339))
- **(Backstage UI)** Permission check no longer restricted to default namespace, fixing resource
  visibility in other namespaces. ([#343](https://github.com/openchoreo/backstage-plugins/pull/343))
- **(Backstage UI)** Project-specific deployment pipeline fetched instead of first in namespace. ([#365](https://github.com/openchoreo/backstage-plugins/pull/365))
- **(Backstage UI)** Cluster-scoped kinds restored when cluster scope toggled back on in platform overview. ([#404](https://github.com/openchoreo/backstage-plugins/pull/404))
- **(Backstage UI)** Project-level deny policy now correctly disables UI actions over namespace-level allow. ([#409](https://github.com/openchoreo/backstage-plugins/pull/409))
- **(Backstage UI)** Deployment status uses Ready condition as single source of truth, fixing
  incorrect status display. ([#407](https://github.com/openchoreo/backstage-plugins/pull/407))
- **(Backstage UI)** Cluster workflows not showing in component types fixed. ([#414](https://github.com/openchoreo/backstage-plugins/pull/414))
- **(Backstage UI)** Catalog table column misalignment between header and data rows fixed. ([#413](https://github.com/openchoreo/backstage-plugins/pull/413))
- **(Backstage UI)** Platform Overview scope defaults to first available namespace. ([#412](https://github.com/openchoreo/backstage-plugins/pull/412))
- **(Backstage UI)** Missing deploymentpipeline template in production config fixed. ([#411](https://github.com/openchoreo/backstage-plugins/pull/411))
- **(Backstage UI)** Observability configuration in BuildEvents component fixed. ([#415](https://github.com/openchoreo/backstage-plugins/pull/415))

---

For changes in earlier versions, see [GitHub Releases](https://github.com/openchoreo/openchoreo/releases).
