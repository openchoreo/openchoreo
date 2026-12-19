# Linter Custom Step — Spectral

This sample demonstrates how to add an API linting step to an OpenRiti CI workflow using [Spectral](https://stoplight.io/open-source/spectral), an open-source linter for OpenAPI and AsyncAPI specifications.

## Files

| File | Description |
|------|-------------|
| `spectral-lint.yaml` | `ClusterWorkflowTemplate` that runs Spectral against an API spec file |
| `dockerfile-builder-linter.yaml` | `ClusterWorkflow` that extends `dockerfile-builder` with a Spectral lint step |
| `.spectral.yaml` | Sample ruleset that augments Spectral's built-in OAS rules with the OWASP API Security Top 10 ruleset |

## Pipeline

The `dockerfile-builder-linter` workflow runs these steps in order:

```text
checkout-source → spectral-lint → build-image → publish-image → generate-workload-cr
```

If `spectral-lint` fails, the pipeline stops and the build is not triggered.

## Parameters

The `dockerfile-builder-linter` workflow accepts all the same parameters as `dockerfile-builder`, plus a `spectral` block:

| Parameter | Default | Description |
|-----------|---------|-------------|
| `spectral.apiSpecPath` | `./openapi.yaml` | Path to the OpenAPI or AsyncAPI spec file of the component, relative to the repository root |
| `spectral.rulesetPath` | `""` | Path to a custom Spectral ruleset file, relative to the repository root. |

## Applying the Samples

For multi-cluster k3d, add `--context k3d-openriti-wp` to the
`spectral-lint` apply and verification commands in Step 1. Add
`--context k3d-openriti-cp` to every command in Steps 2 and 3: the linter
ClusterWorkflow apply, OAuth get/patch, verification and allowed-workflow update.
Single-cluster installations use their intended cluster context throughout.

### Step 1 — Apply the ClusterWorkflowTemplate

The `ClusterWorkflowTemplate` defines the reusable lint step and must be applied before the `ClusterWorkflow` that references it:

```bash
kubectl apply -f spectral-lint.yaml
```

Verify it was created:

```bash
kubectl get clusterworkflowtemplate spectral-lint
```

### Step 2 — Apply the ClusterWorkflow

`dockerfile-builder-linter` is a separate `ClusterWorkflow` and does **not** inherit OAuth settings from `dockerfile-builder` or the other default builders. Its shipped `oauth-token-url` (`https://host.k3d.internal:8080/oauth2/token`) is only a placeholder.

Before triggering builds, platform engineers must configure both `oauth-token-url` and `oauth-host-header` under `spec.runTemplate.spec.arguments.parameters` (never in the developer-facing `spec.parameters` schema), either by editing `dockerfile-builder-linter.yaml` before applying it or by patching the live resource with `jq` and `kubectl patch --type=json` afterwards:

| Installation | `oauth-token-url` | `oauth-host-header` |
| --- | --- | --- |
| Standard ThunderID | `https://thunder.<control-plane-base-domain>/oauth2/token` | `""` |
| Local k3d | `http://host.k3d.internal:8080/oauth2/token` | `thunder.openriti.localhost` |
| External IdP | Provider's HTTPS token endpoint (for example, `https://idp.example.com/realms/openriti/protocol/openid-connect/token`) | `""`, unless a platform-managed gateway requires a different `Host` header |

An empty `oauth-host-header` omits the `Host` override so the token request uses the host from `oauth-token-url`. Set a non-empty `oauth-host-header` only when a local k3d gateway or platform-managed reverse proxy requires virtual-host routing.

Apply the `ClusterWorkflow`:

```bash
kubectl apply -f dockerfile-builder-linter.yaml
```

Then patch `oauth-token-url` and `oauth-host-header` on the control plane (requires `jq`; in a multi-cluster k3d setup add `--context k3d-openriti-cp` to both `kubectl` commands). Replace `TOKEN_URL` and `OAUTH_HOST_HEADER` with the values for your environment from the table above (local k3d shown):

```bash
# Stop this configuration block on failure without exiting the interactive shell.
(
TOKEN_URL="http://host.k3d.internal:8080/oauth2/token"
OAUTH_HOST_HEADER="thunder.openriti.localhost"
# Standard ThunderID example:
#   TOKEN_URL="https://thunder.<control-plane-base-domain>/oauth2/token"
#   OAUTH_HOST_HEADER=""
# External IdP example:
#   TOKEN_URL="https://idp.example.com/realms/openriti/protocol/openid-connect/token"
#   OAUTH_HOST_HEADER=""

wf_json=$(kubectl get clusterworkflow dockerfile-builder-linter -o json) || { echo "ERROR: Failed to get ClusterWorkflow dockerfile-builder-linter" >&2; exit 1; }
patch=$(printf '%s' "$wf_json" | jq -ces \
  --arg url "$TOKEN_URL" \
  --arg host "$OAUTH_HOST_HEADER" '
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
') || { echo "ERROR: Failed to construct OAuth patch for dockerfile-builder-linter" >&2; exit 1; }
kubectl patch clusterworkflow dockerfile-builder-linter --type=json -p "$patch" || { echo "ERROR: Failed to patch ClusterWorkflow dockerfile-builder-linter" >&2; exit 1; }
)
```

Verify it was created:

```bash
kubectl get clusterworkflow dockerfile-builder-linter
```

### Step 3 — Add the Workflow to the Allowed List for your Component Type

`ClusterComponentType` resources have an explicit `allowedWorkflows` list. The new workflow will not appear in the UI dropdown or be selectable when creating a component until it is added to the relevant component type.

Check which component type you are using (e.g. `service`, `web-application`, `worker`) and patch it:

```bash
kubectl patch clustercomponenttype service --type=json -p='[
  {
    "op": "add",
    "path": "/spec/allowedWorkflows/-",
    "value": {"kind": "ClusterWorkflow", "name": "dockerfile-builder-linter"}
  }
]'
```

Verify it was added:

```bash
kubectl get clustercomponenttype service -o jsonpath='{.spec.allowedWorkflows[*].name}'
```

Repeat for any other component types (`web-application`, `worker`, etc.) that should also use this workflow.

### Step 4 — Create or Update your Component

#### Option A — New component via the UI

1. In the Backstage portal, navigate to your project and click **Create Component**
2. Select your component type (e.g. `service`)
3. In the **CI Workflow** dropdown, select `dockerfile-builder-linter` — this appears once Step 3 is complete
4. Fill in the repository details and the `spectral` parameters (`apiSpecPath`, `rulesetPath`)
5. Submit — the component is created
6. Trigger a build.

#### Option B — Updating an existing component via YAML

In your `Component` manifest, change `workflow.name` from `dockerfile-builder` to `dockerfile-builder-linter` and add the `spectral` parameters block:

```yaml
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: my-service
  namespace: default
spec:
  owner:
    projectName: default
  componentType:
    kind: ClusterComponentType
    name: deployment/service
  autoDeploy: true
  workflow:
    kind: ClusterWorkflow
    name: dockerfile-builder-linter
    parameters:
      repository:
        url: "https://github.com/my-org/my-repo"
        revision:
          branch: "main"
      docker:
        context: "."
        filePath: "./Dockerfile"
      spectral:
        apiSpecPath: ./openapi.yaml
        rulesetPath: ./.spectral.yaml   # omit to use Spectral defaults
```

Apply it:

```bash
kubectl apply -f my-service.yaml
```

### Step 5 — Trigger a WorkflowRun

Create a `WorkflowRun` to test the pipeline:

```yaml
apiVersion: openriti.dev/v1alpha1
kind: WorkflowRun
metadata:
  name: my-service-build-01
  labels:
    openriti.dev/project: "default"
    openriti.dev/component: "my-service"
spec:
  workflow:
    kind: ClusterWorkflow
    name: dockerfile-builder-linter
    parameters:
      repository:
        url: "https://github.com/my-org/my-repo"
        revision:
          branch: "main"
      docker:
        context: "."
        filePath: "./Dockerfile"
      spectral:
        apiSpecPath: ./openapi.yaml
        rulesetPath: ./.spectral.yaml
```

Apply it:

```bash
kubectl apply -f workflowrun.yaml
```

Watch the steps progress in the Argo Workflows UI or via kubectl:

```bash
kubectl get workflowrun my-service-build-01 -w
```

If the `spectral-lint` step fails, check the logs to see which rules were violated:

```bash
kubectl logs -l workflows.argoproj.io/workflow=my-service-build-01 -c main
```

## Using a Custom Ruleset

Spectral supports custom rulesets defined in `.spectral.yaml` (or `.json`, `.js`). To use one from your repository, set `spectral.rulesetPath` to its path relative to the repo root:

```yaml
spectral:
  apiSpecPath: ./api/openapi.yaml
  rulesetPath: ./.spectral.yaml
```

### Augmenting with the OWASP API Security Top 10

The sample `.spectral.yaml` in this directory extends both the built-in OAS ruleset and the [OWASP API Security Top 10 ruleset](https://github.com/stoplightio/spectral-owasp-ruleset), so all rules from both are applied:

```yaml
extends:
  - "spectral:oas"
  - "@stoplight/spectral-owasp-ruleset"
```

Copy this file into your repository root and set `spectral.rulesetPath` to `./.spectral.yaml`. The lint step installs `@stoplight/spectral-owasp-ruleset` automatically before running, so no additional setup is needed.

You can also selectively turn off individual rules:

```yaml
extends:
  - "spectral:oas"
  - "@stoplight/spectral-owasp-ruleset"
rules:
  info-contact: off
```
