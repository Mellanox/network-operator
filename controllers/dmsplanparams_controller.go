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
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dmsv1alpha1 "github.com/Mellanox/network-operator/api/dms/v1alpha1"
)

const (
	// DMSPlanParamsNodeSelectorExclusiveCondition is True when no node selected by a
	// DMSPlanParams is also selected by another DMSPlanParams.
	DMSPlanParamsNodeSelectorExclusiveCondition = "NodeSelectorExclusive"
	// DMSPlanParamsNodeSelectorOverlapReason marks DMSPlanParams that share nodes.
	DMSPlanParamsNodeSelectorOverlapReason = "NodeSelectorOverlap"
	// DMSPlanParamsNoNodeSelectorOverlapReason marks DMSPlanParams that share no nodes.
	DMSPlanParamsNoNodeSelectorOverlapReason = "NoNodeSelectorOverlap"

	// Overlap is a property of the whole set of DMSPlanParams, so every event
	// enqueues the same request and each reconcile evaluates all of them.
	dmsPlanParamsSyncRequestName = "dms-plan-params-sync"
	// Bounds the names listed in a condition message; the CRD limits it to 32768 bytes.
	dmsPlanParamsMessageListLimit = 10
	// The API server rejects events whose note exceeds 1024 characters.
	dmsPlanParamsEventNoteLimit = 1024
)

// DMSPlanParamsReconciler reports DMSPlanParams whose node selectors select a common node.
// A node can be bound to only one plan, so every DMSPlanParams that shares a node with
// another one gets a False NodeSelectorExclusive condition until the overlap is resolved.
// It writes no other status: plan consumers own target map resolution and their conditions.
type DMSPlanParamsReconciler struct {
	client.Client
	Recorder events.EventRecorder
}

// dmsPlanParamsOverlap lists the nodes a DMSPlanParams shares and the DMSPlanParams it shares them with.
type dmsPlanParamsOverlap struct {
	nodes  sets.Set[string]
	others sets.Set[string]
}

// +kubebuilder:rbac:groups=dms.nvidia.com,resources=dmsplanparams,verbs=get;list;watch
// +kubebuilder:rbac:groups=dms.nvidia.com,resources=dmsplanparams/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile evaluates node selector overlap across all DMSPlanParams and records it in each one's status.
func (r *DMSPlanParamsReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	plans := &dmsv1alpha1.DMSPlanParamsList{}
	if err := r.List(ctx, plans); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to list DMSPlanParams: %w", err)
	}
	nodes := &corev1.NodeList{}
	if err := r.List(ctx, nodes); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to list nodes: %w", err)
	}

	overlaps := findDMSPlanParamsOverlaps(plans.Items, nodes.Items)
	var errs []error
	for i := range plans.Items {
		plan := &plans.Items[i]
		if !plan.DeletionTimestamp.IsZero() {
			continue
		}
		key := client.ObjectKeyFromObject(plan)
		if err := r.setNodeSelectorCondition(ctx, plan, overlaps[key]); err != nil {
			errs = append(errs, fmt.Errorf("failed to update status of DMSPlanParams %s: %w", key, err))
		}
	}
	return ctrl.Result{}, errors.Join(errs...)
}

// findDMSPlanParamsOverlaps returns the overlap of each DMSPlanParams that shares a node with another one.
// Selectors match node labels exactly; an empty selector selects every node. Nodes are cluster-scoped,
// so DMSPlanParams in different namespaces overlap as well. Terminating objects are ignored.
func findDMSPlanParamsOverlaps(plans []dmsv1alpha1.DMSPlanParams,
	nodes []corev1.Node) map[types.NamespacedName]*dmsPlanParamsOverlap {
	selectors := make(map[types.NamespacedName]labels.Selector, len(plans))
	for i := range plans {
		if plans[i].DeletionTimestamp.IsZero() {
			selectors[client.ObjectKeyFromObject(&plans[i])] = labels.SelectorFromSet(plans[i].Spec.NodeSelector)
		}
	}

	overlaps := map[types.NamespacedName]*dmsPlanParamsOverlap{}
	for i := range nodes {
		node := &nodes[i]
		if !node.DeletionTimestamp.IsZero() {
			continue
		}
		var selectedBy []types.NamespacedName
		for key, selector := range selectors {
			if selector.Matches(labels.Set(node.Labels)) {
				selectedBy = append(selectedBy, key)
			}
		}
		if len(selectedBy) <= 1 {
			continue
		}
		for _, key := range selectedBy {
			overlap, ok := overlaps[key]
			if !ok {
				overlap = &dmsPlanParamsOverlap{nodes: sets.New[string](), others: sets.New[string]()}
				overlaps[key] = overlap
			}
			overlap.nodes.Insert(node.Name)
			for _, other := range selectedBy {
				if other != key {
					overlap.others.Insert(other.String())
				}
			}
		}
	}
	return overlaps
}

// nodeSelectorCondition describes an overlap, or its absence when overlap is nil.
func nodeSelectorCondition(overlap *dmsPlanParamsOverlap) metav1.Condition {
	if overlap == nil {
		return metav1.Condition{
			Type:    DMSPlanParamsNodeSelectorExclusiveCondition,
			Status:  metav1.ConditionTrue,
			Reason:  DMSPlanParamsNoNodeSelectorOverlapReason,
			Message: "no node is selected by another DMSPlanParams",
		}
	}
	return metav1.Condition{
		Type:   DMSPlanParamsNodeSelectorExclusiveCondition,
		Status: metav1.ConditionFalse,
		Reason: DMSPlanParamsNodeSelectorOverlapReason,
		Message: fmt.Sprintf("node selector overlaps with DMSPlanParams %s on %d node(s): %s",
			limitedList(sets.List(overlap.others)), overlap.nodes.Len(), limitedList(sets.List(overlap.nodes))),
	}
}

func limitedList(items []string) string {
	if len(items) <= dmsPlanParamsMessageListLimit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:dmsPlanParamsMessageListLimit], ", "),
		len(items)-dmsPlanParamsMessageListLimit)
}

// Update the same version whose selector we evaluated. A conflict requeues
// the whole calculation, so an old result cannot be stamped on a new plan.
// A full status update preserves consumer conditions and literal null values.
func (r *DMSPlanParamsReconciler) setNodeSelectorCondition(ctx context.Context, plan *dmsv1alpha1.DMSPlanParams,
	overlap *dmsPlanParamsOverlap) error {
	condition := nodeSelectorCondition(overlap)
	condition.ObservedGeneration = plan.Generation
	if !meta.SetStatusCondition(&plan.Status.Conditions, condition) {
		return nil
	}
	if err := r.Status().Update(ctx, plan); err != nil {
		return client.IgnoreNotFound(err)
	}
	log.FromContext(ctx).Info("Updated DMSPlanParams node selector condition",
		"DMSPlanParams", client.ObjectKeyFromObject(plan), "status", condition.Status, "message", condition.Message)
	if condition.Status == metav1.ConditionFalse {
		r.Recorder.Eventf(plan, nil, corev1.EventTypeWarning, condition.Reason, "ValidateNodeSelector",
			"%s", eventNote(condition.Message))
	}
	return nil
}

// eventNote fits a condition message into an event note; the condition keeps the full message.
func eventNote(message string) string {
	if len(message) <= dmsPlanParamsEventNoteLimit {
		return message
	}
	const ellipsis = "..."
	return message[:dmsPlanParamsEventNoteLimit-len(ellipsis)] + ellipsis
}

// nodeSelectorConditionChanged passes DMSPlanParams updates that change this controller's condition.
// The controller compares against cached objects, so a write it skipped because its cache lagged
// behind its own previous write is corrected once that update arrives. It also restores the
// condition after another status writer removes it.
func nodeSelectorConditionChanged(e event.UpdateEvent) bool {
	oldPlan, oldOK := e.ObjectOld.(*dmsv1alpha1.DMSPlanParams)
	newPlan, newOK := e.ObjectNew.(*dmsv1alpha1.DMSPlanParams)
	if !oldOK || !newOK {
		return false
	}
	return !equality.Semantic.DeepEqual(
		meta.FindStatusCondition(oldPlan.Status.Conditions, DMSPlanParamsNodeSelectorExclusiveCondition),
		meta.FindStatusCondition(newPlan.Status.Conditions, DMSPlanParamsNodeSelectorExclusiveCondition))
}

// SetupWithManager sets up the controller with the Manager.
func (r *DMSPlanParamsReconciler) SetupWithManager(mgr ctrl.Manager) error {
	syncAll := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: dmsPlanParamsSyncRequestName}}}
	})
	// A finalizer can keep a terminating object in the cache long after its
	// selector stops participating in overlap checks.
	deletionStarted := predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetDeletionTimestamp().IsZero() && !e.ObjectNew.GetDeletionTimestamp().IsZero()
	}}
	return ctrl.NewControllerManagedBy(mgr).
		Named("dmsplanparams").
		// Other status updates do not change the selected nodes.
		Watches(&dmsv1alpha1.DMSPlanParams{}, syncAll, builder.WithPredicates(predicate.Or[client.Object](
			predicate.GenerationChangedPredicate{}, deletionStarted,
			predicate.Funcs{UpdateFunc: nodeSelectorConditionChanged}))).
		Watches(&corev1.Node{}, syncAll, builder.WithPredicates(predicate.Or(NodeLabelChangePredicate{}, deletionStarted))).
		Complete(r)
}
