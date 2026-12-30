/*
2024 NVIDIA CORPORATION & AFFILIATES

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

package state_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/log"

	mellanoxv1alpha1 "github.com/Mellanox/network-operator/api/v1alpha1"
	"github.com/Mellanox/network-operator/pkg/config"
	"github.com/Mellanox/network-operator/pkg/state"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var _ = Describe("DOCATelemetryService Controller", func() {
	ctx := context.Background()

	imageSpec := addContainerResources(getTestImageSpec(), "doca-telemetry-service", "1", "9")
	cr := getTestClusterPolicyWithBaseFields()
	cr.Spec.DOCATelemetryService = &mellanoxv1alpha1.DOCATelemetryServiceSpec{ImageSpec: *imageSpec}
	_, s, err := state.NewStateDOCATelemetryService(fake.NewClientBuilder().Build(),
		"../../manifests/state-doca-telemetry-service")
	Expect(err).ToNot(HaveOccurred())

	It("should test the configmap is rendered with the default name", func() {
		defaultConfigMapName := "doca-telemetry-service"
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		expectedKinds := []string{"ServiceAccount", "DaemonSet", "ConfigMap", "ClusterRole", "ClusterRoleBinding"}
		assertUnstructuredListHasExactKinds(got, expectedKinds...)

		for _, obj := range got {
			// The configMap should be rendered with the default name.
			if obj.GetKind() == "ConfigMap" {
				Expect(obj.GetName()).To(Equal("doca-telemetry-service"))
			}
			// The configMap volume should point to the default value in the NICClusterPolicy.
			if obj.GetKind() == "DaemonSet" {
				ds := &appsv1.DaemonSet{}
				Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())
				for _, v := range ds.Spec.Template.Spec.Volumes {
					if v.Name == "doca-telemetry-service-configmap" {
						Expect(v.ConfigMap).To(Not(BeNil()))
						Expect(v.ConfigMap.Name).To(Equal(defaultConfigMapName))
					}
				}
			}

		}
	})
	It("should test configmap not rendered if nicClusterPolicy `config.fromConfigMap` is set", func() {
		customConfigMapName := "custom-cm-name"
		withConfig := cr.DeepCopy()
		withConfig.Spec.DOCATelemetryService.Config = &mellanoxv1alpha1.DOCATelemetryServiceConfig{
			FromConfigMap: customConfigMapName,
		}
		got, err := s.GetManifestObjects(ctx, withConfig, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		expectedKinds := []string{"ServiceAccount", "DaemonSet", "ClusterRole", "ClusterRoleBinding"}
		assertUnstructuredListHasExactKinds(got, expectedKinds...)

		for _, obj := range got {
			// The configMap should not be rendered.
			if obj.GetKind() == "ConfigMap" {
				Fail("configMap should not be rendered if `config.fromConfigMap` is set")
			}
			// The configMap volume should point to the custom value in the NICClusterPolicy.
			if obj.GetKind() == "DaemonSet" {
				ds := &appsv1.DaemonSet{}
				Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())
				for _, v := range ds.Spec.Template.Spec.Volumes {
					if v.Name == "doca-telemetry-service-configmap" {
						Expect(v.ConfigMap).To(Not(BeNil()))
						Expect(v.ConfigMap.Name).To(Equal(customConfigMapName))
					}
				}
			}
		}
	})
	It("should confine the IPC shared memory to the telemetry directory by default", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		Expect(getIPCSharedMemoryHostPath(got)).To(Equal("/dev/shm/telemetry"))
	})
	It("should share the host shared memory when `shareHostSharedMemory` is set", func() {
		withHostShm := cr.DeepCopy()
		withHostShm.Spec.DOCATelemetryService.ShareHostSharedMemory = true
		got, err := s.GetManifestObjects(ctx, withHostShm, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		Expect(getIPCSharedMemoryHostPath(got)).To(Equal("/dev/shm"))
	})
	It("should mount the host fwctl device directory", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		assertHostDeviceDirectoryMounted(got, "fwctl-devices", "/dev/fwctl")
	})
	It("should mount the host MST device directory", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		assertHostDeviceDirectoryMounted(got, "mst-devices", "/dev/mst")
	})
	It("should mount the host journal sockets so syslog output reaches the node journal", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())

		foundDaemonSet := false
		for _, obj := range got {
			if obj.GetKind() != "DaemonSet" {
				continue
			}
			foundDaemonSet = true
			ds := &appsv1.DaemonSet{}
			Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())

			socketType := corev1.HostPathSocket
			dirType := corev1.HostPathDirectory
			Expect(ds.Spec.Template.Spec.Containers[0].VolumeMounts).To(ContainElements(
				And(HaveField("Name", "host-journal-dev-log"), HaveField("MountPath", "/dev/log")),
				And(HaveField("Name", "host-journal"), HaveField("MountPath", "/run/systemd/journal")),
			))
			Expect(ds.Spec.Template.Spec.Volumes).To(ContainElements(
				And(
					HaveField("Name", "host-journal-dev-log"),
					HaveField("HostPath.Path", "/run/systemd/journal/dev-log"),
					HaveField("HostPath.Type", &socketType),
				),
				And(
					HaveField("Name", "host-journal"),
					HaveField("HostPath.Path", "/run/systemd/journal"),
					HaveField("HostPath.Type", &dirType),
				),
			))
		}
		Expect(foundDaemonSet).To(BeTrue())
	})
	It("should reach the host lldpd socket without requiring lldpd to run", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())

		foundDaemonSet := false
		for _, obj := range got {
			if obj.GetKind() != "DaemonSet" {
				continue
			}
			foundDaemonSet = true
			ds := &appsv1.DaemonSet{}
			Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())

			container := ds.Spec.Template.Spec.Containers[0]
			Expect(container.VolumeMounts).To(ContainElement(And(
				HaveField("Name", "host-run"),
				HaveField("MountPath", "/host/run"),
				HaveField("ReadOnly", true),
			)))
			dirType := corev1.HostPathDirectory
			Expect(ds.Spec.Template.Spec.Volumes).To(ContainElement(And(
				HaveField("Name", "host-run"),
				HaveField("HostPath.Path", "/run"),
				HaveField("HostPath.Type", &dirType),
			)))
			Expect(container.Command).To(ContainElement(
				ContainSubstring("ln -sfn /host/run/lldpd.socket /run/lldpd.socket")))
		}
		Expect(foundDaemonSet).To(BeTrue())
	})
	It("should allow DTS to read the node it runs on", func() {
		got, err := s.GetManifestObjects(ctx, cr, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())

		found := map[string]bool{}
		for _, obj := range got {
			switch obj.GetKind() {
			case "ClusterRole":
				role := &rbacv1.ClusterRole{}
				Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), role)).To(Succeed())
				Expect(role.Rules).To(ConsistOf(rbacv1.PolicyRule{
					APIGroups: []string{""},
					Resources: []string{"nodes"},
					Verbs:     []string{"get"},
				}))
			case "ClusterRoleBinding":
				binding := &rbacv1.ClusterRoleBinding{}
				Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), binding)).To(Succeed())
				Expect(binding.RoleRef.Name).To(Equal("doca-telemetry-service"))
				Expect(binding.Subjects).To(ConsistOf(rbacv1.Subject{
					Kind:      "ServiceAccount",
					Name:      "doca-telemetry-service",
					Namespace: config.FromEnv().State.NetworkOperatorResourceNamespace,
				}))
			default:
				continue
			}
			found[obj.GetKind()] = true
		}
		Expect(found).To(HaveLen(2))
	})
	It("should test OpenShift specific role and rolebinding rendered when the cluster is OpenShift", func() {
		withConfig := cr.DeepCopy()
		got, err := s.GetManifestObjects(ctx, withConfig, getTestCatalogForOpenshift(true), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		expectedKinds := []string{"ServiceAccount", "DaemonSet", "ConfigMap", "ClusterRole", "ClusterRoleBinding",
			"Role", "RoleBinding"}
		assertUnstructuredListHasExactKinds(got, expectedKinds...)
	})
	It("should use SHA256 format", func() {
		withSha256 := cr.DeepCopy()
		withSha256.Spec.DOCATelemetryService.Version = defaultTestVersionSha256
		got, err := s.GetManifestObjects(ctx, withSha256, getTestCatalog(), log.FromContext(ctx))
		Expect(err).ToNot(HaveOccurred())
		expectedKinds := []string{"ServiceAccount", "DaemonSet", "ConfigMap", "ClusterRole", "ClusterRoleBinding"}
		assertUnstructuredListHasExactKinds(got, expectedKinds...)

		for _, obj := range got {
			// The image should be in SHA256 format
			if obj.GetKind() == "DaemonSet" {
				ds := &appsv1.DaemonSet{}
				Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())
				Expect(ds.Spec.Template.Spec.Containers[0].Image).To(Equal(getImagePathWithSha256()))
			}

		}
	})
})

// assertHostDeviceDirectoryMounted asserts that the rendered DTS container mounts the named host
// device directory writably at the given path, and that the volume behind it is a host path of the
// same name which is created when the node does not have it.
func assertHostDeviceDirectoryMounted(objects []*unstructured.Unstructured, volumeName, path string) {
	foundDaemonSet := false
	for _, obj := range objects {
		if obj.GetKind() != "DaemonSet" {
			continue
		}
		foundDaemonSet = true
		ds := &appsv1.DaemonSet{}
		Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())

		Expect(ds.Spec.Template.Spec.Containers[0].VolumeMounts).To(ContainElement(And(
			HaveField("Name", volumeName),
			HaveField("MountPath", path),
			HaveField("ReadOnly", false),
		)))

		pathType := corev1.HostPathDirectoryOrCreate
		Expect(ds.Spec.Template.Spec.Volumes).To(ContainElement(And(
			HaveField("Name", volumeName),
			HaveField("HostPath.Path", path),
			HaveField("HostPath.Type", &pathType),
		)))
	}
	Expect(foundDaemonSet).To(BeTrue())
}

// getIPCSharedMemoryHostPath returns the host path backing the /dev/shm mount of the DTS container,
// failing if the mount and the volume it refers to do not line up.
func getIPCSharedMemoryHostPath(objects []*unstructured.Unstructured) string {
	for _, obj := range objects {
		if obj.GetKind() != "DaemonSet" {
			continue
		}
		ds := &appsv1.DaemonSet{}
		Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.UnstructuredContent(), ds)).To(Succeed())
		podSpec := ds.Spec.Template.Spec

		var volumeName string
		for _, m := range podSpec.Containers[0].VolumeMounts {
			if m.MountPath == "/dev/shm" {
				volumeName = m.Name
			}
		}
		Expect(volumeName).ToNot(BeEmpty(), "no volume is mounted at /dev/shm")

		for i := range podSpec.Volumes {
			if podSpec.Volumes[i].Name == volumeName {
				Expect(podSpec.Volumes[i].HostPath).ToNot(BeNil())
				return podSpec.Volumes[i].HostPath.Path
			}
		}
		Fail("the volume mounted at /dev/shm is not declared")
	}
	Fail("no DaemonSet was rendered")
	return ""
}

var _ = Describe("DOCATelemetryService state sync tests", func() {
	var ts testScope

	BeforeEach(func() {
		ts = ts.New(state.NewStateDOCATelemetryService, "../../manifests/state-doca-telemetry-service")
		Expect(ts).NotTo(BeNil())
	})

	Context("Verify metadata and GetWatchSources", func() {
		It("should return expected Name, Description, and GetWatchSources", func() {
			Expect(ts.state.Name()).To(Equal("state-doca-telemetry-service"))
			Expect(ts.state.Description()).To(Equal("DOCA Telemetry Service deployed in the cluster"))

			ws := ts.state.GetWatchSources()
			Expect(ws).To(HaveLen(1))
			Expect(ws).To(HaveKey("DaemonSet"))
			Expect(ws["DaemonSet"]).To(BeAssignableToTypeOf(&appsv1.DaemonSet{}))
		})
	})

	Context("Verify Sync lifecycle and error paths", func() {
		It("should fail NewStateDOCATelemetryService when manifestDir does not exist", func() {
			_, _, err := state.NewStateDOCATelemetryService(ts.client, "/non-existent-manifest-dir")
			Expect(err).To(HaveOccurred())
		})

		It("should create objects and transition from NotReady to Ready", func() {
			cr := getMinimalNicClusterPolicyWithDTS()

			assertSyncCreatesDaemonSetAndTransitionsToReady(&ts, cr, "doca-telemetry-service")

			sa := &corev1.ServiceAccount{}
			Expect(ts.client.Get(context.Background(),
				types.NamespacedName{Namespace: ts.namespace, Name: "doca-telemetry-service"}, sa)).NotTo(HaveOccurred())

			cm := &corev1.ConfigMap{}
			Expect(ts.client.Get(context.Background(),
				types.NamespacedName{Namespace: ts.namespace, Name: "doca-telemetry-service"}, cm)).NotTo(HaveOccurred())
		})

		It("should delete objects when DOCATelemetryService spec is set to nil", func() {
			assertSyncDeletesObjectsWhenSpecNil(&ts, getMinimalNicClusterPolicyWithDTS(),
				func(cr *mellanoxv1alpha1.NicClusterPolicy) { cr.Spec.DOCATelemetryService = nil },
				"doca-telemetry-service")
		})

		It("should delete stale objects labeled with state-doca-telemetry-service", func() {
			assertSyncDeletesStaleObject(&ts, getMinimalNicClusterPolicyWithDTS(), "stale-dts-cm", nil)
		})

		It("should return SyncStateNotReady and error when ClusterTypeProvider is missing", func() {
			assertSyncFailsWithCatalog(&ts, getMinimalNicClusterPolicyWithDTS(),
				state.NewInfoCatalog(), state.SyncStateNotReady)
		})

		It("should return SyncStateNotReady and error when ImageSpec is invalid", func() {
			cr := getMinimalNicClusterPolicyWithDTS()
			cr.Spec.DOCATelemetryService.Repository = ""
			assertSyncFailsWithCatalog(&ts, cr, ts.catalog, state.SyncStateNotReady)
		})

		It("should return error from GetManifestObjects when spec is nil", func() {
			assertGetManifestObjectsErrorsOnNilSpec(&ts)
		})
	})
})

func getMinimalNicClusterPolicyWithDTS() *mellanoxv1alpha1.NicClusterPolicy {
	cr := &mellanoxv1alpha1.NicClusterPolicy{}
	cr.Name = "nic-cluster-policy"
	cr.Spec.DOCATelemetryService = &mellanoxv1alpha1.DOCATelemetryServiceSpec{
		ImageSpec: *getTestImageSpec(),
	}
	return cr
}
