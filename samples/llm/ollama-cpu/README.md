# Self-hosted language model on CPU (Ollama)

This sample runs a small language model inside the data plane, on plain CPU nodes, and makes it available to workloads as an OpenRiti Resource.
The `ollama-cpu` ClusterResourceType deploys [Ollama](https://ollama.com), pulls the model you choose, and serves it through Ollama's OpenAI-compatible API. Workloads consume it with the same environment variables they would use for a hosted provider such as OpenAI, so application code does not need to know where the model runs.

```
ollama-cpu/
├── type.yaml                 # the ollama-cpu ClusterResourceType
├── resource.yaml             # demo-llm: qwen2.5:0.5b, owned by the default project
└── binding-development.yaml  # deploys demo-llm to the development environment
```

## What the type creates

For each environment the Resource is bound to, the type renders:

- A **StatefulSet** with one Ollama pod. An init container downloads the model before the server starts, so the pod only turns Ready once the model is on disk. Ready means the server is up: the model itself is loaded into memory on the first request, so a model too large for `memory` only fails then.
- A **Service** on port `11434`, reachable only inside the cluster.
- A **PVC** for downloaded models, only when `persistenceEnabled` is true. Otherwise models live in an `emptyDir` and are downloaded again when the pod restarts.

CPU inference is slow compared to a GPU. Expect a few seconds per answer for a 0.5B to 1B model and longer for larger ones. Models above about 3B parameters work but are usually too slow to be useful on CPU.

### Parameters

Set on the `Resource`. The same in every environment.

| Parameter | Default | Description |
|---|---|---|
| `model` | `qwen2.5:0.5b` | Ollama model tag from the [Ollama library](https://ollama.com/library), for example `qwen2.5:0.5b`, `llama3.2:1b`, or `gemma3:1b`. |

### Environment configs

Set per environment on the `ResourceReleaseBinding` under `resourceTypeEnvironmentConfigs`.

| Field | Default | Description |
|---|---|---|
| `cpu` | `"1"` | CPU request. No CPU limit is set, because a limit only throttles inference. |
| `memory` | `2Gi` | Memory request and limit. See the sizing table below. |
| `contextLength` | `4096` | Maximum context window in tokens (prompt plus answer). Larger values use more memory. |
| `persistenceEnabled` | `false` | Keep downloaded models on a PVC across pod restarts. Set it before the first deploy: changing it later fails to apply (see [Change persistence later](#change-persistence-later)). |
| `storageSize` | `5Gi` | PVC size. Only used when `persistenceEnabled` is true. |
| `storageClassName` | `""` | PVC storage class. Empty uses the cluster default. |

Memory needed at Ollama's default 4-bit quantization:

| Model size | Example | Download | `memory` |
|---|---|---|---|
| 0.5B | `qwen2.5:0.5b` | ~400 MB | `1Gi` |
| 1B | `llama3.2:1b` | ~1.3 GB | `2Gi` |
| 3B | `llama3.2:3b` | ~2 GB | `4Gi` |

Raise `memory` if you raise `contextLength` a lot or the pod is OOMKilled.

### Outputs

| Output | Example value | Use |
|---|---|---|
| `baseURL` | `http://<name>.<dp-namespace>.svc.cluster.local:11434/v1` | Base URL for OpenAI-compatible clients |
| `model` | `qwen2.5:0.5b` | Model name to send in each request |
| `host` | `<name>.<dp-namespace>.svc.cluster.local` | Service host, for clients that build their own URL |
| `port` | `11434` | Service port |

## Prerequisites

- An OpenRiti cluster with the [getting-started](../../getting-started) resources applied (the `default` project and the `development` environment).
- About 1 GiB of free memory on a data plane node for the default model.
- Internet access from the data plane to Docker Hub (the `ollama/ollama` image) and to `ollama.com` (the model download).

## 1. Deploy

Apply the type, the Resource, and its development binding:

```bash
kubectl apply -f https://raw.githubusercontent.com/openriti-platform/openriti/main/samples/llm/ollama-cpu/type.yaml
kubectl apply -f https://raw.githubusercontent.com/openriti-platform/openriti/main/samples/llm/ollama-cpu/resource.yaml
kubectl apply -f https://raw.githubusercontent.com/openriti-platform/openriti/main/samples/llm/ollama-cpu/binding-development.yaml
```

## 2. Promote to the development environment

The binding stays pending until it is pinned to a specific `ResourceRelease`:

```bash
kubectl wait --for=jsonpath='{.status.latestRelease.name}' \
  resource/demo-llm -n default --timeout=60s
release=$(kubectl get resource demo-llm -n default -o jsonpath='{.status.latestRelease.name}')
kubectl patch resourcereleasebinding demo-llm-development -n default \
  --type=merge -p "{\"spec\":{\"resourceRelease\":\"$release\"}}"
```

Wait for it to become Ready. The first rollout downloads the Ollama image and the model, which takes a few minutes:

```bash
kubectl wait --for=condition=Ready resourcereleasebinding/demo-llm-development -n default --timeout=15m
```

Check the outputs:

```bash
kubectl get resourcereleasebinding demo-llm-development -n default \
  -o jsonpath='{range .status.outputs[*]}{.name}={.value}{"\n"}{end}'
```

## 3. Try it

When `kubectl` can reach the data plane (for example on a single-cluster k3d install), port-forward the Service and send a chat request:

```bash
host=$(kubectl get resourcereleasebinding demo-llm-development -n default \
  -o jsonpath='{.status.outputs[?(@.name=="host")].value}')
kubectl port-forward -n "$(echo "$host" | cut -d. -f2)" "svc/$(echo "$host" | cut -d. -f1)" 11434:11434
```

In another terminal:

```bash
curl -s http://localhost:11434/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model": "qwen2.5:0.5b", "messages": [{"role": "user", "content": "What is Kubernetes? Answer in one sentence."}]}' \
  | jq -r '.choices[0].message.content'
```

## 4. Use it from a workload

Bind the outputs to environment variables in the workload:

```yaml
apiVersion: openriti.dev/v1alpha1
kind: Workload
spec:
  dependencies:
    resources:
      - ref: demo-llm
        envBindings:
          baseURL: OPENAI_BASE_URL
          model: LLM_MODEL
```

## Change persistence later

Kubernetes does not allow changing the `volumeClaimTemplates` of an existing StatefulSet, so changing `persistenceEnabled` on a binding that is already deployed fails. The binding turns `Ready=False` with a `Forbidden` error from the StatefulSet update, and the old pod keeps serving. Set the value back to recover.

To switch it, delete the binding, apply it again with the new value, and promote it as in step 2. Deleting the binding deletes the StatefulSet and, when persistence was on, its PVC, so the model is downloaded again.

## Limitations

- **No authentication.** Any pod that can reach the Service can use the model. Do not expose it outside the cluster.
- **One replica.** The StatefulSet runs a single pod, so requests queue behind each other.
- **Slow on CPU.** Use a GPU-backed setup (for example vLLM) for larger models or real traffic.

## Cleanup

```bash
kubectl delete resourcereleasebinding demo-llm-development -n default
kubectl delete resource demo-llm -n default
kubectl delete clusterresourcetype ollama-cpu
```
