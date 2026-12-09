# EndpointTypes for progressive delivery

These ClusterEndpointTypes render an Endpoint's weights, matches and mirrors from `${rules}`. A type refuses what its gateway or mesh can't render with `spec.validations`, so an unsupported feature is refused instead of dropped: the binding reports `Synced=False` with reason `RenderingFailed` and the type's message, and keeps its previous route.

`${rules}` lists the match rules most specific first, as Gateway API ranks them: an exact path, then the longer path, then more headers and cookies, then the order of `backendRefs`. Rendered in that order, an `HTTPRoute` (which ranks by specificity) and a `VirtualService` or Envoy route (which take the first match) send a request to the same backend, so a type doesn't need to check the order itself, provided the gateway or mesh supports every feature the type renders.

The `HTTPRoute` samples use features Gateway API marks as extended, so the gateway must support them:

- regular expression header matches, for a header match of type `RegularExpression` and for every cookie match, which is rendered as a regular expression on the `Cookie` header;
- `URLRewrite` filters, which rewrite the path to each backend's base path;
- `RequestMirror` filters with `percent`, for mirrors.

A type refuses with `validations` whatever its implementation doesn't support. `gamma-httproute` refuses regular expression headers, cookies and mirrors, which are optional in GAMMA:

```yaml
- rule: ${rules.all(r, r.matches.all(m, m.conditions.all(c, c.type != "RegularExpression")))}
  message: gamma-httproute matches headers by exact value only; a regular expression or a cookie needs another type
- rule: ${rules.all(r, size(r.mirrors) == 0)}
  message: gamma-httproute doesn't copy requests to a mirror
```

Every sample routes to each backend component's own Service, so it refuses a backend whose ComponentType renders none, and a type that renders an `HTTPRoute` refuses more than 16 rules, the most Gateway API allows in one route.

| Type | Renders | Callers | Refuses |
|---|---|---|---|
| `http-progressive` | Gateway API `HTTPRoute` on the environment's gateway | external and internal | - |
| `istio-virtualservice` | An Istio `VirtualService` for each backend Service | in-cluster, with Istio sidecars | - |
| `gamma-httproute` | Gateway API `HTTPRoute` with the backends' Services as parents | in-cluster, with any GAMMA mesh | regular expression headers, cookies, mirrors |
| `istio-http` | `HTTPRoute` on the external gateway, and an Istio `VirtualService` for each backend Service | external, and in-cluster (namespace, internal) with Istio sidecars | - |
| `cilium-http` | `HTTPRoute` on the external gateway, and a `CiliumEnvoyConfig` | external, and in-cluster (namespace, internal) with Cilium's Envoy | - |

`istio-http` and `cilium-http` serve one Endpoint to both directions with the same split: external callers through the gateway, and in-cluster callers through the mesh, at the addresses they already call. They expect the gateway outside the mesh, as the default data plane runs it, so each request is split once. `cilium-http` needs Cilium with `kubeProxyReplacement` and `envoyConfig.enabled`.

```sh
kubectl apply -f samples/progressive-delivery/endpoint-types/
```

Leaving a feature out of a type's template doesn't refuse it; only `validations` do. A type that doesn't read `${rules}`, such as one that maps `${backends}` straight to `backendRefs`, renders the weighted split alone, so when a backend has a match or a mirror in an environment, that environment's binding reports `Synced=False` with reason `RulesNotRendered` and keeps its previous route.
