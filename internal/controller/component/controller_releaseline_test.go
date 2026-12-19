// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"testing"

	"github.com/stretchr/testify/assert"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

func TestFilterWorkloadsByLine(t *testing.T) {
	wl := func(line string) openritiv1alpha1.Workload {
		return openritiv1alpha1.Workload{Spec: openritiv1alpha1.WorkloadSpec{Owner: openritiv1alpha1.WorkloadOwner{ReleaseLine: line}}}
	}
	items := []openritiv1alpha1.Workload{wl(""), wl("main"), wl("v2")}
	assert.Len(t, filterWorkloadsByLine(items, ""), 1)
	assert.Len(t, filterWorkloadsByLine(items, "main"), 1, "stored line names are matched as they are")
	assert.Len(t, items, 3, "input is not modified")
}
