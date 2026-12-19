// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package authzrolebinding

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	openritidevv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
)

var _ = Describe("AuthzRoleBinding Webhook", func() {
	var (
		obj       *openritidevv1alpha1.AuthzRoleBinding
		oldObj    *openritidevv1alpha1.AuthzRoleBinding
		validator AuthzRoleBindingValidator
	)

	BeforeEach(func() {
		obj = &openritidevv1alpha1.AuthzRoleBinding{}
		oldObj = &openritidevv1alpha1.AuthzRoleBinding{}
		validator = AuthzRoleBindingValidator{}
	})

	bindingWithRoleMappings := func(mappings []openritidevv1alpha1.RoleMapping) *openritidevv1alpha1.AuthzRoleBinding {
		rb := &openritidevv1alpha1.AuthzRoleBinding{}
		rb.Spec.RoleMappings = mappings
		return rb
	}

	validCondition := openritidevv1alpha1.AuthzCondition{
		Actions:    []string{authzcore.ActionCreateReleaseBinding},
		Expression: `resource.environment == "prod"`,
	}
	invalidCondition := openritidevv1alpha1.AuthzCondition{
		Actions:    []string{},
		Expression: `resource.environment == "prod"`,
	}

	Context("ValidateCreate", func() {
		It("should admit a binding with role mappings that have no conditions", func() {
			obj = bindingWithRoleMappings([]openritidevv1alpha1.RoleMapping{{Conditions: nil}})
			_, err := validator.ValidateCreate(ctx, obj)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should admit a binding with valid conditions", func() {
			obj = bindingWithRoleMappings([]openritidevv1alpha1.RoleMapping{
				{Conditions: []openritidevv1alpha1.AuthzCondition{validCondition}},
			})
			_, err := validator.ValidateCreate(ctx, obj)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should reject a binding with an invalid condition and report the index", func() {
			obj = bindingWithRoleMappings([]openritidevv1alpha1.RoleMapping{
				{Conditions: []openritidevv1alpha1.AuthzCondition{validCondition}},
				{Conditions: []openritidevv1alpha1.AuthzCondition{invalidCondition, validCondition}},
			})
			_, err := validator.ValidateCreate(ctx, obj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("roleMappings[1].conditions[0]"))
		})

		It("should return an error when given a non-AuthzRoleBinding object", func() {
			wrongObj := &openritidevv1alpha1.Project{}
			_, err := validator.ValidateCreate(ctx, wrongObj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("expected AuthzRoleBinding"))
		})
	})

	Context("ValidateUpdate", func() {
		It("should admit an update with valid conditions in the new object", func() {
			newObj := bindingWithRoleMappings([]openritidevv1alpha1.RoleMapping{
				{Conditions: []openritidevv1alpha1.AuthzCondition{validCondition}},
			})
			_, err := validator.ValidateUpdate(ctx, oldObj, newObj)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should reject an update introducing an invalid condition", func() {
			newObj := bindingWithRoleMappings([]openritidevv1alpha1.RoleMapping{
				{Conditions: []openritidevv1alpha1.AuthzCondition{invalidCondition}},
			})
			_, err := validator.ValidateUpdate(ctx, oldObj, newObj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("roleMappings[0].conditions[0]"))
		})

		It("should return an error when newObj is not an AuthzRoleBinding", func() {
			wrongObj := &openritidevv1alpha1.Project{}
			_, err := validator.ValidateUpdate(ctx, oldObj, wrongObj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("expected AuthzRoleBinding"))
		})
	})

	Context("ValidateDelete", func() {
		It("should admit deletion of a valid AuthzRoleBinding", func() {
			_, err := validator.ValidateDelete(ctx, obj)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should return an error when given a non-AuthzRoleBinding object", func() {
			wrongObj := &openritidevv1alpha1.Project{}
			_, err := validator.ValidateDelete(ctx, wrongObj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("expected AuthzRoleBinding"))
		})
	})
})
