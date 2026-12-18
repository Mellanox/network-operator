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
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	dmsv1alpha1 "github.com/Mellanox/network-operator/api/dms/v1alpha1"
)

var _ = Describe("DMSPlanParams controller", func() {
	const (
		poolLabel      = "dms-plan-params-test/pool"
		zoneLabel      = "dms-plan-params-test/zone"
		otherNamespace = "dms-plan-params-test"
	)
	var created []client.Object

	create := func(object client.Object) {
		Expect(k8sClient.Create(ctx, object)).To(Succeed())
		created = append(created, object)
	}
	newNode := func(name string, nodeLabels map[string]string) *corev1.Node {
		return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: nodeLabels}}
	}
	newPlan := func(namespace, name string, selector map[string]string) *dmsv1alpha1.DMSPlanParams {
		return &dmsv1alpha1.DMSPlanParams{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
			Spec:       dmsv1alpha1.DMSPlanSpec{NodeSelector: selector, BlueprintRef: "blueprint"},
		}
	}
	// exclusive waits until the plan's condition has the given status and returns it.
	exclusive := func(plan *dmsv1alpha1.DMSPlanParams, status metav1.ConditionStatus) *metav1.Condition {
		var condition *metav1.Condition
		Eventually(func(g Gomega) {
			latest := &dmsv1alpha1.DMSPlanParams{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), latest)).To(Succeed())
			condition = meta.FindStatusCondition(latest.Status.Conditions, DMSPlanParamsNodeSelectorExclusiveCondition)
			g.Expect(condition).NotTo(BeNil())
			g.Expect(condition.Status).To(Equal(status))
			g.Expect(condition.ObservedGeneration).To(Equal(latest.Generation))
		}, timeout, interval).Should(Succeed())
		return condition
	}
	setNodeLabels := func(node *corev1.Node, nodeLabels map[string]string) {
		Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(node), node)).To(Succeed())
			node.Labels = nodeLabels
			return k8sClient.Update(ctx, node)
		})).To(Succeed())
	}

	BeforeEach(func() {
		created = nil
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: otherNamespace}}
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, namespace))).To(Succeed())
	})

	AfterEach(func() {
		for i := len(created) - 1; i >= 0; i-- {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, created[i]))).To(Succeed())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(created[i]), created[i]))
			}, timeout, interval).Should(BeTrue())
		}
	})

	It("reports an overlap on every DMSPlanParams involved, across namespaces, until node labels resolve it", func() {
		shared := newNode("dms-overlap-shared", map[string]string{poolLabel: "a", zoneLabel: "x"})
		separate := newNode("dms-overlap-separate", map[string]string{poolLabel: "b"})
		create(shared)
		create(separate)
		planA := newPlan("default", "plan-a", map[string]string{poolLabel: "a"})
		planB := newPlan(otherNamespace, "plan-b", map[string]string{zoneLabel: "x"})
		planC := newPlan("default", "plan-c", map[string]string{poolLabel: "b"})
		create(planA)
		create(planB)
		create(planC)

		conditionA := exclusive(planA, metav1.ConditionFalse)
		Expect(conditionA.Reason).To(Equal(DMSPlanParamsNodeSelectorOverlapReason))
		Expect(conditionA.Message).To(Equal(
			"node selector overlaps with DMSPlanParams dms-plan-params-test/plan-b on 1 node(s): dms-overlap-shared"))
		conditionB := exclusive(planB, metav1.ConditionFalse)
		Expect(conditionB.Message).To(Equal(
			"node selector overlaps with DMSPlanParams default/plan-a on 1 node(s): dms-overlap-shared"))
		Expect(exclusive(planC, metav1.ConditionTrue).Reason).To(Equal(DMSPlanParamsNoNodeSelectorOverlapReason))

		Eventually(func(g Gomega) {
			events := &eventsv1.EventList{}
			g.Expect(k8sClient.List(ctx, events, client.InNamespace("default"))).To(Succeed())
			g.Expect(events.Items).To(ContainElement(And(
				HaveField("Regarding.Name", "plan-a"),
				HaveField("Type", corev1.EventTypeWarning),
				HaveField("Reason", DMSPlanParamsNodeSelectorOverlapReason))))
		}, timeout, interval).Should(Succeed())

		By("removing the shared label")
		setNodeLabels(shared, map[string]string{poolLabel: "a"})
		exclusive(planA, metav1.ConditionTrue)
		exclusive(planB, metav1.ConditionTrue)
		exclusive(planC, metav1.ConditionTrue)
	})

	It("clears the overlap when a selector changes or the other DMSPlanParams is deleted", func() {
		create(newNode("dms-overlap-node", map[string]string{poolLabel: "a"}))
		planA := newPlan("default", "plan-a", map[string]string{poolLabel: "a"})
		planB := newPlan("default", "plan-b", map[string]string{poolLabel: "a"})
		create(planA)
		create(planB)
		exclusive(planA, metav1.ConditionFalse)
		exclusive(planB, metav1.ConditionFalse)

		By("moving one selector to a disjoint pool")
		Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(planB), planB)).To(Succeed())
			planB.Spec.NodeSelector = map[string]string{poolLabel: "b"}
			return k8sClient.Update(ctx, planB)
		})).To(Succeed())
		exclusive(planA, metav1.ConditionTrue)
		exclusive(planB, metav1.ConditionTrue)

		By("adding a third DMSPlanParams on the same pool and deleting it again")
		planC := newPlan("default", "plan-c", map[string]string{poolLabel: "a"})
		create(planC)
		exclusive(planA, metav1.ConditionFalse)
		Expect(k8sClient.Delete(ctx, planC)).To(Succeed())
		exclusive(planA, metav1.ConditionTrue)
	})

	DescribeTable("clears overlap when deletion starts, even while a finalizer blocks removal",
		func(deletingNode bool) {
			node := newNode("dms-overlap-terminating", map[string]string{poolLabel: "a"})
			planA := newPlan("default", "terminating-a", map[string]string{poolLabel: "a"})
			planB := newPlan("default", "terminating-b", map[string]string{poolLabel: "a"})
			var held client.Object = planB
			if deletingNode {
				held = node
			}
			held.SetFinalizers([]string{"dms.nvidia.com/test-hold"})
			defer func() {
				Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
					if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(held), held); err != nil {
						return client.IgnoreNotFound(err)
					}
					held.SetFinalizers(nil)
					return k8sClient.Update(ctx, held)
				})).To(Succeed())
			}()
			create(node)
			create(planA)
			create(planB)
			exclusive(planA, metav1.ConditionFalse)
			exclusive(planB, metav1.ConditionFalse)

			Expect(k8sClient.Delete(ctx, held)).To(Succeed())
			exclusive(planA, metav1.ConditionTrue)
			if deletingNode {
				exclusive(planB, metav1.ConditionTrue)
			}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(held), held)).To(Succeed())
			Expect(held.GetDeletionTimestamp()).NotTo(BeNil())
		},
		Entry("on the only shared node", true),
		Entry("on the other plan", false),
	)

	It("treats an empty selector as selecting every node and an unmatched selector as exclusive", func() {
		create(newNode("dms-overlap-any", map[string]string{poolLabel: "a"}))
		everyNode := newPlan("default", "every-node", map[string]string{})
		poolA := newPlan("default", "pool-a", map[string]string{poolLabel: "a"})
		noNode := newPlan("default", "no-node", map[string]string{poolLabel: "missing"})
		create(everyNode)
		create(poolA)
		create(noNode)

		Expect(exclusive(everyNode, metav1.ConditionFalse).Message).To(ContainSubstring("default/pool-a"))
		Expect(exclusive(poolA, metav1.ConditionFalse).Message).To(Equal(
			"node selector overlaps with DMSPlanParams default/every-node on 1 node(s): dms-overlap-any"))
		exclusive(noNode, metav1.ConditionTrue)
	})

	It("restores its condition after another status writer removes it", func() {
		create(newNode("dms-overlap-restore", map[string]string{poolLabel: "a"}))
		plan := newPlan("default", "restore-a", map[string]string{poolLabel: "a"})
		create(plan)
		create(newPlan("default", "restore-b", map[string]string{poolLabel: "a"}))
		exclusive(plan, metav1.ConditionFalse)

		Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), plan)).To(Succeed())
			meta.RemoveStatusCondition(&plan.Status.Conditions, DMSPlanParamsNodeSelectorExclusiveCondition)
			return k8sClient.Status().Update(ctx, plan)
		})).To(Succeed())
		Expect(exclusive(plan, metav1.ConditionFalse).Message).To(ContainSubstring("default/restore-b"))
	})

	It("rejects a stale result if the plan changed after listing", func() {
		plan := newPlan("default", "changed-selector", map[string]string{poolLabel: "a"})
		create(plan)
		exclusive(plan, metav1.ConditionTrue)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), plan)).To(Succeed())
		listed := plan.DeepCopy()
		plan.Spec.NodeSelector[poolLabel] = "b"
		Expect(k8sClient.Update(ctx, plan)).To(Succeed())

		// Force a write of the old result even though both selectors are exclusive.
		meta.RemoveStatusCondition(&listed.Status.Conditions, DMSPlanParamsNodeSelectorExclusiveCondition)
		r := &DMSPlanParamsReconciler{Client: k8sClient}
		Expect(apierrors.IsConflict(r.setNodeSelectorCondition(ctx, listed, nil))).To(BeTrue())
		exclusive(plan, metav1.ConditionTrue)
	})

	It("preserves status written by plan consumers", func() {
		create(newNode("dms-overlap-consumer", map[string]string{poolLabel: "a"}))
		plan := newPlan("default", "consumer-owned", map[string]string{poolLabel: "a"})
		create(plan)
		exclusive(plan, metav1.ConditionTrue)

		By("writing consumer status with a literal null renderer value")
		Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), plan)).To(Succeed())
			plan.Status.ObservedGeneration = plan.Generation
			plan.Status.BlueprintDigest = "sha256:consumer"
			plan.Status.TargetMapByHost = map[string]dmsv1alpha1.HostTargetMap{"dms-overlap-consumer": {
				TargetMap: dmsv1alpha1.TargetMap{
					SchemaVersion: 1,
					Defaults:      map[string]apiextensionsv1.JSON{"null_value": {Raw: []byte("null")}},
				},
				NodeUID: "consumer-node-uid",
			}}
			meta.SetStatusCondition(&plan.Status.Conditions, metav1.Condition{
				Type: "Resolved", Status: metav1.ConditionTrue, Reason: "Resolved", Message: "consumer"})
			return k8sClient.Status().Update(ctx, plan)
		})).To(Succeed())
		consumerStatus := func() map[string]any {
			object := &unstructured.Unstructured{}
			object.SetGroupVersionKind(dmsv1alpha1.GroupVersion.WithKind("DMSPlanParams"))
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), object)).To(Succeed())
			status, _, err := unstructured.NestedMap(object.Object, "status")
			Expect(err).NotTo(HaveOccurred())
			delete(status, "conditions")
			return status
		}
		before := consumerStatus()
		Expect(fmt.Sprint(before["targetMapByHost"])).To(ContainSubstring("null_value:<nil>"))

		By("creating an overlapping DMSPlanParams")
		create(newPlan("default", "consumer-overlap", map[string]string{poolLabel: "a"}))
		exclusive(plan, metav1.ConditionFalse)

		Expect(consumerStatus()).To(Equal(before))
		latest := &dmsv1alpha1.DMSPlanParams{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plan), latest)).To(Succeed())
		resolved := meta.FindStatusCondition(latest.Status.Conditions, "Resolved")
		Expect(resolved).NotTo(BeNil())
		Expect(resolved.Message).To(Equal("consumer"))
	})
})

var _ = Describe("findDMSPlanParamsOverlaps", func() {
	plan := func(name string, selector map[string]string) dmsv1alpha1.DMSPlanParams {
		return dmsv1alpha1.DMSPlanParams{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Spec: dmsv1alpha1.DMSPlanSpec{NodeSelector: selector}}
	}
	node := func(name string, nodeLabels map[string]string) corev1.Node {
		return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: nodeLabels}}
	}

	It("ignores terminating DMSPlanParams and nodes", func() {
		now := metav1.Now()
		terminatingPlan := plan("terminating", map[string]string{"pool": "a"})
		terminatingPlan.DeletionTimestamp = &now
		terminatingNode := node("terminating", map[string]string{"pool": "b"})
		terminatingNode.DeletionTimestamp = &now
		plans := []dmsv1alpha1.DMSPlanParams{
			plan("a", map[string]string{"pool": "a"}), terminatingPlan,
			plan("b1", map[string]string{"pool": "b"}), plan("b2", map[string]string{"pool": "b"}),
		}
		nodes := []corev1.Node{node("a", map[string]string{"pool": "a"}), terminatingNode}
		Expect(findDMSPlanParamsOverlaps(plans, nodes)).To(BeEmpty())
	})

	It("bounds the names listed in the condition message", func() {
		nodes := make([]corev1.Node, 0, 12)
		for i := range 12 {
			nodes = append(nodes, node(fmt.Sprintf("node-%02d", i), nil))
		}
		plans := []dmsv1alpha1.DMSPlanParams{plan("all", map[string]string{}), plan("also-all", nil)}
		overlaps := findDMSPlanParamsOverlaps(plans, nodes)
		Expect(overlaps).To(HaveLen(2))
		condition := nodeSelectorCondition(overlaps[client.ObjectKeyFromObject(&plans[0])])
		Expect(condition.Message).To(Equal("node selector overlaps with DMSPlanParams ns/also-all on 12 node(s): " +
			"node-00, node-01, node-02, node-03, node-04, node-05, node-06, node-07, node-08, node-09 and 2 more"))
	})

	It("fits long condition messages into the event note limit", func() {
		Expect(eventNote("short")).To(Equal("short"))
		long := strings.Repeat("n", dmsPlanParamsEventNoteLimit+1)
		Expect(eventNote(long)).To(HaveLen(dmsPlanParamsEventNoteLimit))
		Expect(eventNote(long)).To(HaveSuffix("..."))
		Expect(eventNote(long[:dmsPlanParamsEventNoteLimit])).To(Equal(long[:dmsPlanParamsEventNoteLimit]))
	})
})
