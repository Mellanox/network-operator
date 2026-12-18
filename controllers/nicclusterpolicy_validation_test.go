/*
Copyright 2026 NVIDIA CORPORATION & AFFILIATES

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controllers

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("NicClusterPolicy admission", func() {
	DescribeTable("validates configurationDaemonMaxUnavailable on create and update",
		func(value any, valid bool) {
			ctx := context.Background()
			for _, update := range []bool{false, true} {
				policy := &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": "mellanox.com/v1alpha1",
					"kind":       "NicClusterPolicy",
					"metadata": map[string]any{
						"generateName": "max-unavailable-",
					},
					"spec": map[string]any{
						"nicConfigurationOperator": map[string]any{
							"operator":            map[string]any{"image": "nic-configuration-operator"},
							"configurationDaemon": map[string]any{"image": "nic-configuration-daemon"},
						},
					},
				}}
				var patch client.Patch
				if update {
					By("creating a policy with the field omitted before updating it")
					Expect(k8sClient.Create(ctx, policy)).To(Succeed())
					patch = client.MergeFrom(policy.DeepCopy())
					DeferCleanup(func() { Expect(k8sClient.Delete(ctx, policy)).To(Succeed()) })
				}
				if value != nil {
					Expect(unstructured.SetNestedField(policy.Object, value,
						"spec", "nicConfigurationOperator", "configurationDaemonMaxUnavailable")).To(Succeed())
				}

				var err error
				if update {
					By("validating the update")
					err = k8sClient.Patch(ctx, policy, patch)
				} else {
					By("validating the create")
					err = k8sClient.Create(ctx, policy)
					if err == nil {
						DeferCleanup(func() { Expect(k8sClient.Delete(ctx, policy)).To(Succeed()) })
					}
				}
				if valid {
					Expect(err).NotTo(HaveOccurred())
				} else {
					Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an admission validation error, got %v", err)
					Expect(err.Error()).To(ContainSubstring("spec.nicConfigurationOperator.configurationDaemonMaxUnavailable"))
				}
			}
		},
		Entry("omitted", nil, true),
		Entry("one node", int64(1), true),
		Entry("multiple nodes", int64(3), true),
		Entry("more than 100 nodes", int64(101), true),
		Entry("one percent", "1%", true),
		Entry("ten percent", "10%", true),
		Entry("99 percent", "99%", true),
		Entry("100 percent", "100%", true),
		Entry("zero nodes", int64(0), false),
		Entry("negative nodes", int64(-1), false),
		Entry("quoted node count", "3", false),
		Entry("quoted zero", "0", false),
		Entry("zero percent", "0%", false),
		Entry("negative percent", "-1%", false),
		Entry("over 100 percent", "101%", false),
		Entry("fractional percent", "1.5%", false),
		Entry("leading zero percent", "01%", false),
		Entry("empty string", "", false),
		Entry("invalid string", "invalid", false),
		Entry("fractional node count", float64(1.5), false),
		Entry("boolean", true, false),
	)
})
