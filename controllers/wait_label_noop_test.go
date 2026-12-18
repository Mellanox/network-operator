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
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/Mellanox/network-operator/pkg/consts"
	"github.com/Mellanox/network-operator/pkg/nodeinfo"
)

// patchCountingClient returns a fake client holding objs and a pointer to the
// number of Node patches it has received.
func patchCountingClient(t *testing.T, objs ...client.Object) (client.Client, *int) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	patches := 0
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object,
				patch client.Patch, opts ...client.PatchOption) error {
				if _, ok := obj.(*corev1.Node); ok {
					patches++
				}
				return cl.Patch(ctx, obj, patch, opts...)
			},
		}).Build()
	return c, &patches
}

func labeledNode(name string, labels map[string]string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{
			{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
		}},
	}
}

// mofedWaitLabel returns the node's mofed.wait label and whether it is set.
func mofedWaitLabel(t *testing.T, c client.Client, name string) (string, bool) {
	t.Helper()
	n := &corev1.Node{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: name}, n); err != nil {
		t.Fatal(err)
	}
	v, ok := n.Labels[nodeinfo.NodeLabelWaitOFED]
	return v, ok
}

func TestWaitLabelsNoConfigSkipsUnchangedNodes(t *testing.T) {
	ctx := context.Background()
	mlnx := nodeinfo.NodeLabelMlnxNIC
	wait := nodeinfo.NodeLabelWaitOFED
	c, patches := patchCountingClient(t,
		labeledNode("already-false", map[string]string{mlnx: "true", wait: "false"}),
		labeledNode("needs-false", map[string]string{mlnx: "true"}),
		labeledNode("no-nic", nil),
		labeledNode("stale-label", map[string]string{wait: "false"}),
	)
	r := &NicClusterPolicyReconciler{Client: c}

	if _, err := r.handleWaitLabelsNoConfig(ctx, consts.OfedDriverLabel, wait, nil); err != nil {
		t.Fatal(err)
	}
	if *patches != 2 {
		t.Fatalf("first pass: got %d node patches, want 2 (needs-false, stale-label)", *patches)
	}
	if v, _ := mofedWaitLabel(t, c, "needs-false"); v != "false" {
		t.Fatalf("needs-false: got %s=%q, want false", wait, v)
	}
	if _, ok := mofedWaitLabel(t, c, "stale-label"); ok {
		t.Fatalf("stale-label: %s still present, want removed", wait)
	}

	// A requeued reconcile with nothing changed must not write to the API server.
	if _, err := r.handleWaitLabelsNoConfig(ctx, consts.OfedDriverLabel, wait, nil); err != nil {
		t.Fatal(err)
	}
	if *patches != 2 {
		t.Fatalf("second pass: got %d node patches in total, want no new ones", *patches)
	}
}

func TestWaitLabelsNoConfigRequeuesWhenTruePatchIsSkipped(t *testing.T) {
	ctx := context.Background()
	mlnx := nodeinfo.NodeLabelMlnxNIC
	wait := nodeinfo.NodeLabelWaitOFED
	leftover := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "leftover-ofed", Namespace: "nvidia-network-operator",
		Labels: map[string]string{consts.OfedDriverLabel: ""},
	}, Spec: corev1.PodSpec{NodeName: "draining"}}
	c, patches := patchCountingClient(t,
		labeledNode("draining", map[string]string{mlnx: "true", wait: "true"}),
		labeledNode("skipped", map[string]string{mlnx: "true", wait: "wrong"}),
		leftover,
	)
	r := &NicClusterPolicyReconciler{Client: c}

	requeue, err := r.handleWaitLabelsNoConfig(ctx, consts.OfedDriverLabel, wait, map[string]bool{"skipped": true})
	if err != nil {
		t.Fatal(err)
	}
	if !requeue {
		t.Fatal("got requeue=false with a leftover OFED pod, want true even though no patch was needed")
	}
	if *patches != 0 {
		t.Fatalf("got %d node patches, want 0 (draining already true, skipped excluded)", *patches)
	}
	if v, _ := mofedWaitLabel(t, c, "skipped"); v != "wrong" {
		t.Fatalf("skipped: got %s=%q, want it left alone", wait, v)
	}
}

func TestProcessOFEDPodsSkipsUnchangedNodes(t *testing.T) {
	ctx := context.Background()
	wait := nodeinfo.NodeLabelWaitOFED
	readyPod := func(name, node string) corev1.Pod {
		return corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "nvidia-network-operator"},
			Spec:       corev1.PodSpec{NodeName: node},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				{Name: "mofed-container", Ready: true},
			}},
		}
	}
	c, patches := patchCountingClient(t,
		labeledNode("settled", map[string]string{wait: "false"}),
		labeledNode("recovering", map[string]string{wait: "true"}),
	)
	pods := &corev1.PodList{Items: []corev1.Pod{readyPod("a", "settled"), readyPod("b", "recovering")}}

	waiting, err := processOFEDPodsForWaitLabels(ctx, c, pods)
	if err != nil {
		t.Fatal(err)
	}
	if waiting {
		t.Fatal("got waiting=true with both drivers and nodes ready")
	}
	if *patches != 1 {
		t.Fatalf("got %d node patches, want 1 (recovering only)", *patches)
	}
	if v, _ := mofedWaitLabel(t, c, "recovering"); v != "false" {
		t.Fatalf("recovering: got %s=%q, want false", wait, v)
	}

	// A driver that is not ready on a node already marked to wait: no patch, but still waiting.
	notReady := readyPod("c", "settled")
	notReady.Status.ContainerStatuses[0].Ready = false
	c, patches = patchCountingClient(t, labeledNode("settled", map[string]string{wait: "true"}))
	waiting, err = processOFEDPodsForWaitLabels(ctx, c, &corev1.PodList{Items: []corev1.Pod{notReady}})
	if err != nil {
		t.Fatal(err)
	}
	if !waiting {
		t.Fatal("got waiting=false with the driver not ready, want true even though no patch was needed")
	}
	if *patches != 0 {
		t.Fatalf("got %d node patches, want 0 (label already true)", *patches)
	}
}
