# Self-hosted language model on CPU (Ollama)

This sample runs a small language model inside the data plane, on plain CPU nodes, and makes it available to workloads as an OpenChoreo Resource. No GPU is needed, so it also runs on a laptop k3d cluster.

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
| `apiKey` | `ollama` | Placeholder. Ollama does not check API keys, but OpenAI SDKs require one to be set |
| `host` | `<name>.<dp-namespace>.svc.cluster.local` | Service host, for clients that build their own URL |
| `port` | `11434` | Service port |

## Prerequisites

- An OpenChoreo cluster with the [getting-started](../../getting-started) resources applied (the `default` project and the `development` environment).
- About 1 GiB of free memory on a data plane node for the default model.
- Internet access from the data plane to Docker Hub (the `ollama/ollama` image) and to `ollama.com` (the model download).

## 1. Deploy

Apply the type, the Resource, and its development binding:

```bash
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/ollama-cpu/type.yaml
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/ollama-cpu/resource.yaml
kubectl apply -f https://raw.githubusercontent.com/openchoreo/openchoreo/main/samples/llm/ollama-cpu/binding-development.yaml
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

Bind the outputs to the environment variables that OpenAI SDKs read by default:

```yaml
apiVersion: openchoreo.dev/v1alpha1
kind: Workload
spec:
  dependencies:
    resources:
      - ref: demo-llm
        envBindings:
          baseURL: OPENAI_BASE_URL
          apiKey: OPENAI_API_KEY
          model: LLM_MODEL
```

The application then needs no Ollama-specific code. For example, in Python:

```python
import os
from openai import OpenAI

client = OpenAI()  # reads OPENAI_BASE_URL and OPENAI_API_KEY
reply = client.chat.completions.create(
    model=os.environ["LLM_MODEL"],
    messages=[{"role": "user", "content": "Hello"}],
)
print(reply.choices[0].message.content)
```

A resource type for a hosted provider that publishes the same three output names can replace `demo-llm` without changing the workload.

## Change the model

Changing `spec.parameters.model` on the Resource creates a new `ResourceRelease`, which you then promote. Pick the model and the memory it needs from the [sizing table](#environment-configs), note the Resource's latest release, then change the model:

```bash
model=qwen2.5:1.5b
memory=2Gi
before=$(kubectl get resource demo-llm -n default -o jsonpath='{.status.latestRelease.name}')
kubectl patch resource demo-llm -n default --type=merge -p "{\"spec\":{\"parameters\":{\"model\":\"$model\"}}}"
```

Right after the edit, `status.latestRelease.name` still names that release until the controller creates the new one. Wait for a different release that contains the new model, then promote it. The same patch sets `memory` for the new model. If no such release appears within a minute, nothing is promoted:

```bash
release=""
for i in $(seq 1 30); do
  latest=$(kubectl get resource demo-llm -n default -o jsonpath='{.status.latestRelease.name}')
  if [ -n "$latest" ] && [ "$latest" != "$before" ] &&
    [ "$(kubectl get resourcerelease "$latest" -n default -o jsonpath='{.spec.parameters.model}')" = "$model" ]; then
    release=$latest; break
  fi
  sleep 2
done
if [ -n "$release" ]; then
  echo "promoting $release"
  kubectl patch resourcereleasebinding demo-llm-development -n default --type=merge \
    -p "{\"spec\":{\"resourceRelease\":\"$release\",\"resourceTypeEnvironmentConfigs\":{\"memory\":\"$memory\"}}}"
else
  echo "no release with $model after 60s, not promoting"
fi
```

The pod restarts and downloads the new model before it turns Ready. For a few seconds after the patch the binding can still report Ready from the old pod, so give it up to 30 seconds to turn not Ready, then wait for Ready. If you run this after the rollout has already finished, the first command times out and the second returns right away:

```bash
kubectl wait --for=condition=Ready=false resourcereleasebinding/demo-llm-development -n default --timeout=30s || true
kubectl wait --for=condition=Ready resourcereleasebinding/demo-llm-development -n default --timeout=15m
```

When `kubectl` can reach the data plane, you can check the rollout itself instead. This waits until the StatefulSet has the new model, then until its rollout is complete:

```bash
host=$(kubectl get resourcereleasebinding demo-llm-development -n default \
  -o jsonpath='{.status.outputs[?(@.name=="host")].value}')
ns=$(echo "$host" | cut -d. -f2); sts=$(echo "$host" | cut -d. -f1)
kubectl wait --for=jsonpath='{.spec.template.spec.initContainers[0].env[?(@.name=="MODEL")].value}'="$model" \
  statefulset/"$sts" -n "$ns" --timeout=2m &&
  kubectl rollout status statefulset/"$sts" -n "$ns" --timeout=15m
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
