// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchScopeUnmarshalResource(t *testing.T) {
	var scope SearchScope
	require.NoError(t, json.Unmarshal(
		[]byte(`{"namespace":"acme","project":"orders","resource":"orders-db","environment":"development"}`), &scope))

	assert.Nil(t, scope.Component, "project and environment must not make it a component scope")
	assert.Nil(t, scope.Workflow)
	assert.Equal(t, &ResourceSearchScope{
		Namespace: "acme", Project: "orders", Resource: "orders-db", Environment: "development",
	}, scope.Resource)

	out, err := json.Marshal(&scope)
	require.NoError(t, err)
	assert.JSONEq(t, `{"namespace":"acme","project":"orders","resource":"orders-db","environment":"development"}`, string(out))
}

func TestSearchScopeUnmarshalRejectsMixedResourceScope(t *testing.T) {
	for _, field := range []string{
		`"component":"api"`,
		`"releaseLine":"v2"`,
		`"workflowRunName":"run-1"`,
	} {
		t.Run(field, func(t *testing.T) {
			var scope SearchScope
			err := json.Unmarshal([]byte(`{"namespace":"acme","resource":"orders-db",`+field+`}`), &scope)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "cannot mix resource")
		})
	}
}

func TestSearchScopeUnmarshalComponentUnchanged(t *testing.T) {
	var scope SearchScope
	require.NoError(t, json.Unmarshal([]byte(`{"namespace":"acme","project":"orders","environment":"development"}`), &scope))
	assert.Nil(t, scope.Resource)
	require.NotNil(t, scope.Component)
	assert.Equal(t, "orders", scope.Component.Project)
}

func TestSearchScopeMarshalRequiresOneScope(t *testing.T) {
	_, err := json.Marshal(&SearchScope{})
	require.Error(t, err)

	_, err = json.Marshal(&SearchScope{
		Component: &ComponentSearchScope{Namespace: "acme"},
		Resource:  &ResourceSearchScope{Namespace: "acme"},
	})
	require.Error(t, err)
}

func TestMetricsQueryRequestResourceScope(t *testing.T) {
	const body = `{"metric":"resource","startTime":"2026-11-16T10:00:00Z","endTime":"2026-11-16T11:00:00Z","step":"5m",` +
		`"searchScope":{"namespace":"acme","project":"orders","resource":"orders-db","environment":"development"}}`

	var req MetricsQueryRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))

	assert.Equal(t, MetricTypeResource, req.Metric)
	assert.Equal(t, "2026-11-16T10:00:00Z", req.StartTime)
	require.NotNil(t, req.Step)
	assert.Equal(t, "5m", *req.Step)
	assert.Equal(t, &ResourceSearchScope{
		Namespace: "acme", Project: "orders", Resource: "orders-db", Environment: "development",
	}, req.ResourceScope)
	assert.Equal(t, ComponentSearchScope{}, req.SearchScope, "a resource scope must not fill the component scope")

	out, err := json.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, body, string(out))
}

func TestMetricsQueryRequestComponentScope(t *testing.T) {
	const body = `{"metric":"http","startTime":"2026-11-16T10:00:00Z","endTime":"2026-11-16T11:00:00Z",` +
		`"searchScope":{"namespace":"acme","project":"orders","component":"api","allReleaseLines":true}}`

	var req MetricsQueryRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))

	assert.Nil(t, req.ResourceScope)
	assert.Equal(t, ComponentSearchScope{
		Namespace: "acme", Project: "orders", Component: "api", AllReleaseLines: true,
	}, req.SearchScope)

	out, err := json.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, body, string(out))
}

func TestMetricsQueryRequestRejectsMixedResourceScope(t *testing.T) {
	var req MetricsQueryRequest
	err := json.Unmarshal([]byte(`{"metric":"resource","searchScope":{"namespace":"acme","resource":"orders-db","component":"api"}}`), &req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot mix resource with component")
}

func TestSearchScopeDecodingRejectsMalformedJSON(t *testing.T) {
	t.Run("search scope with a resource of the wrong type", func(t *testing.T) {
		var scope SearchScope
		err := json.Unmarshal([]byte(`{"namespace":"acme","resource":5}`), &scope)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ResourceSearchScope")
	})

	for name, body := range map[string]string{
		"metrics request of the wrong type":     `{"metric":5}`,
		"metrics searchScope that isn't object": `{"metric":"resource","searchScope":"acme"}`,
		"metrics resource of the wrong type":    `{"metric":"resource","searchScope":{"namespace":"acme","resource":5}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var req MetricsQueryRequest
			require.Error(t, json.Unmarshal([]byte(body), &req))
		})
	}
}

func TestMetricsQueryRequestWithoutSearchScope(t *testing.T) {
	var req MetricsQueryRequest
	require.NoError(t, json.Unmarshal([]byte(`{"metric":"resource","searchScope":null}`), &req))
	assert.Nil(t, req.ResourceScope)
	assert.Equal(t, ComponentSearchScope{}, req.SearchScope)
}
