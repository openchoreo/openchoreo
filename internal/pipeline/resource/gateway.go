// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcepipeline

import "github.com/openriti-platform/openriti/api/v1alpha1"

// BuildDataPlaneContext extracts the dataplane CEL surface from a
// v1alpha1.DataPlane CR. Pure function, no controller-runtime imports.
// Returns a zero-valued context when dataPlane is nil so callers don't have to
// guard.
func BuildDataPlaneContext(dataPlane *v1alpha1.DataPlane) DataPlaneContext {
	if dataPlane == nil {
		return DataPlaneContext{}
	}
	dpCtx := DataPlaneContext{}
	if dataPlane.Spec.SecretStoreRef != nil {
		dpCtx.SecretStore = dataPlane.Spec.SecretStoreRef.Name
	}
	if dataPlane.Spec.ObservabilityPlaneRef != nil {
		dpCtx.ObservabilityPlaneRef = &ObservabilityPlaneRefContext{
			Kind: string(dataPlane.Spec.ObservabilityPlaneRef.Kind),
			Name: dataPlane.Spec.ObservabilityPlaneRef.Name,
		}
	}
	dpCtx.Gateway = toGatewayData(&dataPlane.Spec.Gateway)
	return dpCtx
}

// BuildEnvironmentContext extracts the per-environment CEL surface. The
// gateway is the effective one (see v1alpha1.EffectiveGateway): the
// environment's gateway as a whole when it sets one, otherwise the
// dataplane's. The two are never merged. Returns a zero-valued context (no
// gateway) when both inputs are nil.
func BuildEnvironmentContext(env *v1alpha1.Environment, dataPlane *v1alpha1.DataPlane) EnvironmentContext {
	var envGW, dpGW *v1alpha1.GatewaySpec
	if env != nil {
		envGW = &env.Spec.Gateway
	}
	if dataPlane != nil {
		dpGW = &dataPlane.Spec.Gateway
	}
	return EnvironmentContext{
		Gateway: toGatewayData(v1alpha1.EffectiveGateway(envGW, dpGW)),
	}
}

// toGatewayData converts a v1alpha1.GatewaySpec into the GatewayData shape used
// in CEL templates. Returns nil when neither ingress nor egress is set so
// templates can use has(...) guards.
func toGatewayData(gw *v1alpha1.GatewaySpec) *GatewayData {
	if gw == nil {
		return nil
	}
	data := &GatewayData{}
	if gw.Ingress != nil {
		data.Ingress = toGatewayNetworkData(gw.Ingress)
	}
	if gw.Egress != nil {
		data.Egress = toGatewayNetworkData(gw.Egress)
	}
	if data.Ingress == nil && data.Egress == nil {
		return nil
	}
	return data
}

func toGatewayNetworkData(t *v1alpha1.GatewayNetworkSpec) *GatewayNetworkData {
	if t == nil {
		return nil
	}
	data := &GatewayNetworkData{}
	if t.External != nil {
		data.External = toGatewayEndpointData(t.External)
	}
	if t.Internal != nil {
		data.Internal = toGatewayEndpointData(t.Internal)
	}
	if data.External == nil && data.Internal == nil {
		return nil
	}
	return data
}

func toGatewayEndpointData(e *v1alpha1.GatewayEndpointSpec) *GatewayEndpointData {
	if e == nil {
		return nil
	}
	data := &GatewayEndpointData{
		Name:      e.Name,
		Namespace: e.Namespace,
	}
	if e.HTTP != nil {
		data.HTTP = toGatewayListenerData(e.HTTP)
	}
	if e.HTTPS != nil {
		data.HTTPS = toGatewayListenerData(e.HTTPS)
	}
	if e.TLS != nil {
		data.TLS = toGatewayListenerData(e.TLS)
	}
	return data
}

func toGatewayListenerData(l *v1alpha1.GatewayListenerSpec) *GatewayListenerData {
	if l == nil {
		return nil
	}
	return &GatewayListenerData{
		ListenerName: l.ListenerName,
		Port:         l.Port,
		Host:         l.Host,
	}
}
