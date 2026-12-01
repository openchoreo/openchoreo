// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package endpoint

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

var _ = Describe("backend names", func() {
	It("refuses a matched backend named default, the weighted rule's name", func(ctx SpecContext) {
		canary := componentBackend("default", "greeter-v2", "http", 0)
		canary.Match = &openchoreov1alpha1.EndpointMatch{
			Headers: []openchoreov1alpha1.EndpointHeaderMatch{{Name: "x-canary", Value: "true"}},
		}
		ep := newEndpoint("default-rule", "p", clusterTypeRef("cet"), componentBackend("stable", "greeter", "http", 100), canary)
		Expect(k8sClient.Create(ctx, ep)).To(MatchError(ContainSubstring("default names the rule")))
	})

	It("accepts a plain weighted backend named default", func(ctx SpecContext) {
		ep := newEndpoint("default-plain", "p", clusterTypeRef("cet"), componentBackend("default", "greeter", "http", 100))
		Expect(k8sClient.Create(ctx, ep)).To(Succeed())
		DeferCleanup(func(ctx SpecContext) {
			ep.Finalizers = nil
			Expect(client.IgnoreNotFound(k8sClient.Update(ctx, ep))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, ep))).To(Succeed())
		})
	})
})
