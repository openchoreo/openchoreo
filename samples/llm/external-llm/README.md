# Existing language model endpoint (OpenAI-compatible)

This sample makes a language model that already runs somewhere else, such as OpenAI, available to workloads as an OpenChoreo Resource.
The `external-llm` ClusterResourceType deploys nothing for the model. It copies the API key from the platform secret store into the data plane and publishes the base URL, model, and API key as outputs. Workloads consume them with the standard OpenAI environment variables, so application code does not change when you switch providers or move to the self-hosted [`ollama-cpu`](../ollama-cpu) sample.

```
external-llm/
├── type.yaml                 # the external-llm ClusterResourceType
├── resource.yaml             # external-llm: OpenAI gpt-5-mini, owned by the default project
└── binding-development.yaml  # deploys external-llm to the development environment
```

## What the type creates

For each environment the Resource is bound to, the type renders one **ExternalSecret**. It reads the API key from the data plane's ClusterSecretStore and writes it to a Secret named `<name>-creds` in the environment's data plane namespace. The key never passes through the control plane: the `apiKey` output only names that Secret.

The binding turns Ready once the key has synced. If the key is missing from the secret store, the binding stays not Ready with `Resource "creds" readyWhen returned false`, and the ExternalSecret in the data plane reports `SecretSyncedError`.

### Parameters

Set on the `Resource`. The same in every environment.

| Parameter | Default | Description |
|---|---|---|
| `baseURL` | `https://api.openai.com/v1` | Base URL of the OpenAI-compatible API, including the version path. |
| `model` | (required) | Model name to send in each request, for example `gpt-5-mini`. |

### Environment configs

Set per environment on the `ResourceReleaseBinding` under `resourceTypeEnvironmentConfigs`.

| Field | Default | Description |
|---|---|---|
| `apiKeySecretKey` | (required) | Key in the platform secret store that holds the API key. Use a different key per environment to keep development and production keys apart. |
| `apiKeySecretProperty` | `value` | Property of that secret that holds the API key. |

### Outputs

| Output | Example value | Use |
|---|---|---|
| `baseURL` | `https://api.openai.com/v1` | Base URL for OpenAI-compatible clients |
| `model` | `gpt-5-mini` | Model name to send in each request |
| `apiKey` | secretKeyRef to `<name>-creds`, key `apiKey` | API key, sent as `Authorization: Bearer <key>` |

## Prerequisites

- An OpenChoreo cluster with the [getting-started](../../getting-started) resources applied (the `default` project and the `development` environment).
- An OpenAI API key.
- Internet access from the data plane to `api.openai.com`.

## 1. Store the API key

Put the key in the secret store behind the data plane's ClusterSecretStore. On the k3d install, that is OpenBao:

```bash
kubectl exec -n openbao openbao-0 -- sh -c '
  export BAO_ADDR=http://127.0.0.1:8200 BAO_TOKEN=root
  bao kv put secret/openai-api-key value="<your-openai-api-key>"
'
```

## 2. Deploy

Apply the type, the Resource, and its development binding:

```bash
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/external-llm/type.yaml
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/external-llm/resource.yaml
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/external-llm/binding-development.yaml
```

## 3. Promote to the development environment

The binding stays pending until it is pinned to a specific `ResourceRelease`:

```bash
kubectl wait --for=jsonpath='{.status.latestRelease.name}' \
  resource/external-llm -n default --timeout=60s
release=$(kubectl get resource external-llm -n default -o jsonpath='{.status.latestRelease.name}')
kubectl patch resourcereleasebinding external-llm-development -n default \
  --type=merge -p "{\"spec\":{\"resourceRelease\":\"$release\"}}"
```

Wait for it to become Ready:

```bash
kubectl wait --for=condition=Ready resourcereleasebinding/external-llm-development -n default --timeout=5m
```

Check the outputs. `apiKey` is a reference to the data plane Secret, not the key itself:

```bash
kubectl get resourcereleasebinding external-llm-development -n default -o jsonpath='{.status.outputs}' | jq
```

## 4. Try it

When `kubectl` can reach the data plane (for example on a single-cluster k3d install), read the key back from the data plane Secret and send a chat request with it. The Secret is in the data plane namespace of the `default` project's `development` environment, which the project's `default-development` ProjectReleaseBinding reports in `status.namespace`:

```bash
outputs=$(kubectl get resourcereleasebinding external-llm-development -n default -o jsonpath='{.status.outputs}')
base_url=$(echo "$outputs" | jq -r '.[] | select(.name=="baseURL") | .value')
model=$(echo "$outputs" | jq -r '.[] | select(.name=="model") | .value')
secret=$(echo "$outputs" | jq -r '.[] | select(.name=="apiKey") | .secretKeyRef.name')
dp_namespace=$(kubectl get projectreleasebinding default-development -n default -o jsonpath='{.status.namespace}')
api_key=$(kubectl get secret "$secret" -n "$dp_namespace" -o jsonpath='{.data.apiKey}' | base64 -d)

curl -s "$base_url/chat/completions" \
  -H "Authorization: Bearer $api_key" \
  -H 'Content-Type: application/json' \
  -d "{\"model\": \"$model\", \"messages\": [{\"role\": \"user\", \"content\": \"What is Kubernetes? Answer in one sentence.\"}]}" \
  | jq -r '.choices[0].message.content'
```

## 5. Use it from a workload

Bind the outputs to environment variables in the workload. OpenAI SDKs read `OPENAI_BASE_URL` and `OPENAI_API_KEY` on their own:

```yaml
apiVersion: openchoreo.dev/v1alpha1
kind: Workload
spec:
  dependencies:
    resources:
      - ref: external-llm
        envBindings:
          baseURL: OPENAI_BASE_URL
          model: LLM_MODEL
          apiKey: OPENAI_API_KEY
```

The `ollama-cpu` sample publishes the same `baseURL` and `model` outputs, so the same workload can use a self-hosted model by pointing `ref` at an `ollama-cpu` Resource such as `demo-llm`. That type has no `apiKey` output, so also remove the `apiKey` line from `envBindings`: a binding to an output the Resource does not have leaves the whole dependency pending. Set `OPENAI_API_KEY` to any value as a plain container env var instead, because the OpenAI SDKs raise an error when it is missing.

## Other OpenAI-compatible servers

Any server that serves the OpenAI chat completions API works, for example a vLLM or LiteLLM server on your own network or a hosted provider with an OpenAI-compatible endpoint. Set `baseURL` to its base URL, including the version path (usually ending in `/v1`), and `model` to a model it serves. Check the provider's documentation for both. The server must accept the key as `Authorization: Bearer <key>`. If it has no authentication, store any non-empty value as the key.

## Different keys per environment

Store a second key, for example `openai-api-key-production`, and name it in that environment's binding:

```yaml
apiVersion: openchoreo.dev/v1alpha1
kind: ResourceReleaseBinding
metadata:
  name: external-llm-production
  namespace: default
spec:
  owner:
    projectName: default
    resourceName: external-llm
  environment: production
  retainPolicy: Delete
  resourceTypeEnvironmentConfigs:
    apiKeySecretKey: openai-api-key-production
```

## Rotate the key

Store the new key under the same secret store key. The ExternalSecret picks it up within an hour. Workloads read the key when their pods start, so restart them after it has synced.

## Limitations

- **Ready only means the key synced.** Nothing calls the provider, so a wrong `baseURL`, an unknown `model`, or a revoked key only shows up on the first request.
- **One key per environment.** Every workload that depends on the Resource in an environment shares the same key, along with its rate limits and cost.

## Cleanup

```bash
kubectl delete resourcereleasebinding external-llm-development -n default
kubectl delete resource external-llm -n default
kubectl delete clusterresourcetype external-llm
kubectl exec -n openbao openbao-0 -- sh -c '
  export BAO_ADDR=http://127.0.0.1:8200 BAO_TOKEN=root
  bao kv metadata delete secret/openai-api-key
'
```
