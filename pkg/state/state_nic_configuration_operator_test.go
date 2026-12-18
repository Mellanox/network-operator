/*
2025 NVIDIA CORPORATION & AFFILIATES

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
	v1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/log"

	mellanoxv1alpha1 "github.com/Mellanox/network-operator/api/v1alpha1"
	"github.com/Mellanox/network-operator/pkg/config"
	"github.com/Mellanox/network-operator/pkg/consts"
	"github.com/Mellanox/network-operator/pkg/state"
	"github.com/Mellanox/network-operator/pkg/staticconfig"
	staticconfig_mocks "github.com/Mellanox/network-operator/pkg/staticconfig/mocks"
)

var _ = Describe("NIC Configuration Operator Controller", func() {
	var (
		nicConfigurationOperatorState state.State
		catalog                       state.InfoCatalog
		client                        client.Client
		namespace                     string
		renderer                      state.ManifestRenderer
		deploymentName                string
		daemonSetName                 string
	)

	BeforeEach(func() {
		deploymentName = "nic-configuration-operator"
		daemonSetName = "nic-configuration-daemon"

		scheme := runtime.NewScheme()
		Expect(clientgoscheme.AddToScheme(scheme)).NotTo(HaveOccurred())
		Expect(mellanoxv1alpha1.AddToScheme(scheme)).NotTo(HaveOccurred())
		Expect(apiextensionsv1.AddToScheme(scheme)).NotTo(HaveOccurred())
		client = fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			newNodeMaintenanceCRD(),
		).Build()
		manifestDir := "../../manifests/state-nic-configuration-operator"
		s, r, err := state.NewStateNicConfigurationOperator(client, manifestDir)
		Expect(err).NotTo(HaveOccurred())
		nicConfigurationOperatorState = s
		renderer = r
		catalog = getTestCatalog()
		catalog.Add(state.InfoTypeStaticConfig,
			staticconfig.NewProvider(staticconfig.StaticConfig{CniBinDirectory: "custom-cni-bin-directory"}))
		namespace = config.FromEnv().State.NetworkOperatorResourceNamespace
	})

	Context("Verify objects rendering", func() {
		It("lets the configuration daemon read plans without updating their status", func() {
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			objs, err := renderer.GetManifestObjects(context.Background(), cr, catalog, testLogger)
			Expect(err).NotTo(HaveOccurred())
			var role rbacv1.ClusterRole
			for _, obj := range objs {
				if obj.GetKind() == "ClusterRole" && obj.GetName() == "nic-configuration-operator" {
					Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &role)).To(Succeed())
				}
			}
			Expect(role.Rules).To(ContainElement(rbacv1.PolicyRule{
				APIGroups: []string{"dms.nvidia.com"}, Resources: []string{"dmsplanparams"}, Verbs: []string{"get"},
			}))
		})

		It("should create Daemonset - minimal spec", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			assertCNIBinDirForDS(ds)
		})

		It("should create Deployment - minimal spec", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
		})

		It("should create Daemonset - SHA256 image format", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.ConfigurationDaemon.Version = defaultTestVersionSha256
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
		})

		It("should create Deployment - SHA256 image format", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.Operator.Version = defaultTestVersionSha256
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
		})

		It("should create Deployment and DaemonSet with log level when specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.LogLevel = "debug"
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify Log Level in Deployment")
			Expect(d.Spec.Template.Spec.Containers[0].Env).Should(ContainElement(v1.EnvVar{Name: "LOG_LEVEL", Value: "debug"}))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Verify Log Level in DaemonSet")
			Expect(ds.Spec.Template.Spec.Containers[0].Env).Should(ContainElement(v1.EnvVar{Name: "LOG_LEVEL", Value: "debug"}))
		})

		It("should create PVC with storage class and size when specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.NicFirmwareStorage = &mellanoxv1alpha1.NicFirmwareStorageSpec{
				Create:               true,
				PVCName:              "pvc",
				StorageClassName:     "class",
				AvailableStorageSize: "2Gi",
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify PVC")
			pvc := &v1.PersistentVolumeClaim{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: "pvc"}, pvc)
			Expect(err).NotTo(HaveOccurred())
			Expect(*pvc.Spec.StorageClassName).To(Equal("class"))
			Expect(pvc.Spec.Resources.Requests.Storage().String()).To(Equal("2Gi"))
			Expect(pvc.Spec.AccessModes).To(Equal([]v1.PersistentVolumeAccessMode{v1.ReadWriteMany}))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify PVC in Deployment")
			Expect(d.Spec.Template.Spec.Volumes).Should(ContainElement(v1.Volume{
				Name: "firmware-cache",
				VolumeSource: v1.VolumeSource{
					PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
						ClaimName: "pvc",
					},
				},
			}))
			Expect(d.Spec.Template.Spec.Containers[0].VolumeMounts).Should(ContainElement(v1.VolumeMount{
				Name:      "firmware-cache",
				ReadOnly:  false,
				MountPath: "/nic-firmware",
			}))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Verify PVC in Deployment")
			Expect(ds.Spec.Template.Spec.Volumes).Should(ContainElement(v1.Volume{
				Name: "firmware-cache",
				VolumeSource: v1.VolumeSource{
					PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
						ClaimName: "pvc",
					},
				},
			}))
			Expect(ds.Spec.Template.Spec.Containers[0].VolumeMounts).Should(ContainElement(v1.VolumeMount{
				Name:      "firmware-cache",
				ReadOnly:  true,
				MountPath: "/nic-firmware",
			}))
		})

		It("should create PVC with ReadWriteOnce access mode when specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.NicFirmwareStorage = &mellanoxv1alpha1.NicFirmwareStorageSpec{
				Create:               true,
				PVCName:              "pvc",
				StorageClassName:     "class",
				AvailableStorageSize: "2Gi",
				AccessMode:           "ReadWriteOnce",
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify PVC")
			pvc := &v1.PersistentVolumeClaim{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: "pvc"}, pvc)
			Expect(err).NotTo(HaveOccurred())
			Expect(pvc.Spec.AccessModes).To(Equal([]v1.PersistentVolumeAccessMode{v1.ReadWriteOnce}))
		})

		It("should not create PVC when not specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.NicFirmwareStorage = nil
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify PVC")
			pvc := &v1.PersistentVolumeClaim{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: "pvc"}, pvc)
			Expect(errors.IsNotFound(err)).To(BeTrue())
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify PVC in Deployment")
			Expect(d.Spec.Template.Spec.Volumes).Should(BeEmpty())
			Expect(d.Spec.Template.Spec.Containers[0].VolumeMounts).Should(BeEmpty())
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Verify PVC in Deployment")
			Expect(ds.Spec.Template.Spec.Volumes).ShouldNot(ContainElement(v1.Volume{
				Name: "firmware-cache",
				VolumeSource: v1.VolumeSource{
					PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
						ClaimName: "pvc",
					},
				},
			}))
			Expect(ds.Spec.Template.Spec.Containers[0].VolumeMounts).ShouldNot(ContainElement(v1.VolumeMount{
				Name:      "firmware-cache",
				ReadOnly:  true,
				MountPath: "/nic-firmware",
			}))
		})

		It("should not create PVC but mount the existing one when specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.NicFirmwareStorage = &mellanoxv1alpha1.NicFirmwareStorageSpec{
				Create:  false,
				PVCName: "pvc",
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify PVC")
			pvc := &v1.PersistentVolumeClaim{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: "pvc"}, pvc)
			Expect(errors.IsNotFound(err)).To(BeTrue())
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify PVC in Deployment")
			Expect(d.Spec.Template.Spec.Volumes).Should(ContainElement(v1.Volume{
				Name: "firmware-cache",
				VolumeSource: v1.VolumeSource{
					PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
						ClaimName: "pvc",
					},
				},
			}))
			Expect(d.Spec.Template.Spec.Containers[0].VolumeMounts).Should(ContainElement(v1.VolumeMount{
				Name:      "firmware-cache",
				ReadOnly:  false,
				MountPath: "/nic-firmware",
			}))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Verify PVC in Deployment")
			Expect(ds.Spec.Template.Spec.Volumes).Should(ContainElement(v1.Volume{
				Name: "firmware-cache",
				VolumeSource: v1.VolumeSource{
					PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
						ClaimName: "pvc",
					},
				},
			}))
			Expect(ds.Spec.Template.Spec.Containers[0].VolumeMounts).Should(ContainElement(v1.VolumeMount{
				Name:      "firmware-cache",
				ReadOnly:  true,
				MountPath: "/nic-firmware",
			}))
		})

		It("should render DeploymentNodeAffinity", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.DeploymentNodeAffinity = &v1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &v1.NodeSelector{
					NodeSelectorTerms: []v1.NodeSelectorTerm{
						{
							MatchExpressions: []v1.NodeSelectorRequirement{
								{
									Key:      "custom-label",
									Operator: v1.NodeSelectorOpIn,
									Values:   []string{"value1", "value2"},
								},
							},
						},
					},
				},
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify NodeAffinity in Deployment")
			Expect(d.Spec.Template.Spec.Affinity).NotTo(BeNil())
			Expect(d.Spec.Template.Spec.Affinity.NodeAffinity).NotTo(BeNil())
			Expect(d.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution).NotTo(BeNil())
			required := d.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
			nodeSelectorTerms := required.NodeSelectorTerms
			Expect(len(nodeSelectorTerms)).To(Equal(1))
			Expect(len(nodeSelectorTerms[0].MatchExpressions)).To(Equal(1))
			expr := nodeSelectorTerms[0].MatchExpressions[0]
			Expect(expr.Key).To(Equal("custom-label"))
			Expect(expr.Operator).To(Equal(v1.NodeSelectorOpIn))
			Expect(expr.Values).To(ContainElements("value1", "value2"))
		})

		It("should render DeploymentTolerations", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.DeploymentTolerations = []v1.Toleration{
				{
					Key:      "custom-taint",
					Operator: v1.TolerationOpEqual,
					Value:    "custom-value",
					Effect:   v1.TaintEffectNoSchedule,
				},
				{
					Key:      "another-taint",
					Operator: v1.TolerationOpExists,
					Effect:   v1.TaintEffectPreferNoSchedule,
				},
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify Tolerations in Deployment")
			tolerations := d.Spec.Template.Spec.Tolerations
			Expect(len(tolerations)).To(Equal(5)) // 3 default + 2 custom
			// Check that custom tolerations are present
			foundCustomTaint := false
			foundAnotherTaint := false
			for _, tol := range tolerations {
				if tol.Key == "custom-taint" {
					foundCustomTaint = true
					Expect(tol.Operator).To(Equal(v1.TolerationOpEqual))
					Expect(tol.Value).To(Equal("custom-value"))
					Expect(tol.Effect).To(Equal(v1.TaintEffectNoSchedule))
				}
				if tol.Key == "another-taint" {
					foundAnotherTaint = true
					Expect(tol.Operator).To(Equal(v1.TolerationOpExists))
					Expect(tol.Effect).To(Equal(v1.TaintEffectPreferNoSchedule))
				}
			}
			Expect(foundCustomTaint).To(BeTrue())
			Expect(foundAnotherTaint).To(BeTrue())
		})

		It("should render both DeploymentNodeAffinity and DeploymentTolerations together", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.DeploymentNodeAffinity = &v1.NodeAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []v1.PreferredSchedulingTerm{
					{
						Weight: 10,
						Preference: v1.NodeSelectorTerm{
							MatchExpressions: []v1.NodeSelectorRequirement{
								{
									Key:      "preferred-label",
									Operator: v1.NodeSelectorOpIn,
									Values:   []string{"preferred-value"},
								},
							},
						},
					},
				},
			}
			cr.Spec.DeploymentTolerations = []v1.Toleration{
				{
					Key:      "combined-taint",
					Operator: v1.TolerationOpEqual,
					Value:    "combined-value",
					Effect:   v1.TaintEffectNoExecute,
				},
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify NodeAffinity in Deployment")
			Expect(d.Spec.Template.Spec.Affinity).NotTo(BeNil())
			Expect(d.Spec.Template.Spec.Affinity.NodeAffinity).NotTo(BeNil())
			preferred := d.Spec.Template.Spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution
			Expect(len(preferred)).To(Equal(3)) // 2 default + 1 custom
			// Verify custom preferred term is present
			foundPreferredLabel := false
			for _, term := range preferred {
				if len(term.Preference.MatchExpressions) > 0 && term.Preference.MatchExpressions[0].Key == "preferred-label" {
					foundPreferredLabel = true
					Expect(term.Weight).To(Equal(int32(10)))
					Expect(term.Preference.MatchExpressions[0].Operator).To(Equal(v1.NodeSelectorOpIn))
					Expect(term.Preference.MatchExpressions[0].Values).To(ContainElements("preferred-value"))
				}
			}
			Expect(foundPreferredLabel).To(BeTrue())
			By("Verify Tolerations in Deployment")
			tolerations := d.Spec.Template.Spec.Tolerations
			Expect(len(tolerations)).To(Equal(4)) // 3 default + 1 custom
			// Verify custom toleration is present
			foundCombinedTaint := false
			for _, tol := range tolerations {
				if tol.Key == "combined-taint" {
					foundCombinedTaint = true
					Expect(tol.Operator).To(Equal(v1.TolerationOpEqual))
					Expect(tol.Value).To(Equal("combined-value"))
					Expect(tol.Effect).To(Equal(v1.TaintEffectNoExecute))
				}
			}
			Expect(foundCombinedTaint).To(BeTrue())
		})

		It("should prioritize DeploymentNodeAffinity over NodeAffinity", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NodeAffinity = &v1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &v1.NodeSelector{
					NodeSelectorTerms: []v1.NodeSelectorTerm{
						{
							MatchExpressions: []v1.NodeSelectorRequirement{
								{
									Key:      "general-label",
									Operator: v1.NodeSelectorOpIn,
									Values:   []string{"general-value"},
								},
							},
						},
					},
				},
			}
			cr.Spec.DeploymentNodeAffinity = &v1.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &v1.NodeSelector{
					NodeSelectorTerms: []v1.NodeSelectorTerm{
						{
							MatchExpressions: []v1.NodeSelectorRequirement{
								{
									Key:      "deployment-specific-label",
									Operator: v1.NodeSelectorOpIn,
									Values:   []string{"deployment-value"},
								},
							},
						},
					},
				},
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify DeploymentNodeAffinity takes precedence")
			Expect(d.Spec.Template.Spec.Affinity).NotTo(BeNil())
			Expect(d.Spec.Template.Spec.Affinity.NodeAffinity).NotTo(BeNil())
			Expect(d.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution).NotTo(BeNil())
			required := d.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
			nodeSelectorTerms := required.NodeSelectorTerms
			Expect(len(nodeSelectorTerms)).To(Equal(1))
			Expect(len(nodeSelectorTerms[0].MatchExpressions)).To(Equal(1))
			expr := nodeSelectorTerms[0].MatchExpressions[0]
			Expect(expr.Key).To(Equal("deployment-specific-label"))
			Expect(expr.Values).To(ContainElements("deployment-value"))
		})

		DescribeTable("should default the daemon MFT config path and preserve explicit environment settings",
			func(env []v1.EnvVar, expected v1.EnvVar) {
				cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
				cr.Spec.NicConfigurationOperator.Env = env
				originalEnv := cr.Spec.NicConfigurationOperator.DeepCopy().Env
				for range 2 {
					_, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
					Expect(err).NotTo(HaveOccurred())
					Expect(cr.Spec.NicConfigurationOperator.Env).To(Equal(originalEnv))

					ds := &appsv1.DaemonSet{}
					err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
					Expect(err).NotTo(HaveOccurred())
					var mftEnv []v1.EnvVar
					for _, variable := range ds.Spec.Template.Spec.Containers[0].Env {
						if variable.Name == "MFT_CONFIG_PATH" {
							mftEnv = append(mftEnv, variable)
						}
					}
					Expect(mftEnv).To(ConsistOf(expected))

					d := &appsv1.Deployment{}
					err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
					Expect(err).NotTo(HaveOccurred())
					userMFTConfig := false
					for _, variable := range env {
						Expect(ds.Spec.Template.Spec.Containers[0].Env).To(ContainElement(variable))
						Expect(d.Spec.Template.Spec.Containers[0].Env).To(ContainElement(variable))
						if variable.Name == "MFT_CONFIG_PATH" {
							userMFTConfig = true
						}
					}
					if !userMFTConfig {
						Expect(d.Spec.Template.Spec.Containers[0].Env).NotTo(ContainElement(HaveField("Name", "MFT_CONFIG_PATH")))
					}
				}
			},
			Entry("without user env", []v1.EnvVar(nil),
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: "/etc/mft/mft.conf"}),
			Entry("with empty user env", []v1.EnvVar{},
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: "/etc/mft/mft.conf"}),
			Entry("with unrelated user env", []v1.EnvVar{{Name: "TEST_ENV", Value: "test-value"}},
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: "/etc/mft/mft.conf"}),
			Entry("with a custom path", []v1.EnvVar{{Name: "MFT_CONFIG_PATH", Value: "/custom/mft.conf"}},
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: "/custom/mft.conf"}),
			Entry("with the default path already supplied", []v1.EnvVar{{Name: "MFT_CONFIG_PATH", Value: "/etc/mft/mft.conf"}},
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: "/etc/mft/mft.conf"}),
			Entry("with an explicit empty value", []v1.EnvVar{{Name: "MFT_CONFIG_PATH", Value: ""}},
				v1.EnvVar{Name: "MFT_CONFIG_PATH", Value: ""}),
			Entry("with a value source", []v1.EnvVar{{Name: "MFT_CONFIG_PATH", ValueFrom: &v1.EnvVarSource{
				ConfigMapKeyRef: &v1.ConfigMapKeySelector{
					LocalObjectReference: v1.LocalObjectReference{Name: "mft-config"},
					Key:                  "path",
				},
			}}}, v1.EnvVar{Name: "MFT_CONFIG_PATH", ValueFrom: &v1.EnvVarSource{
				ConfigMapKeyRef: &v1.ConfigMapKeySelector{
					LocalObjectReference: v1.LocalObjectReference{Name: "mft-config"},
					Key:                  "path",
				},
			}}),
		)

		It("should pass env variables when specified in CR", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.Env = []v1.EnvVar{
				{Name: "TEST_ENV", Value: "test-value"},
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.Operator)
			By("Verify Env variables in Deployment")
			Expect(d.Spec.Template.Spec.Containers[0].Env).Should(
				ContainElement(v1.EnvVar{Name: "TEST_ENV", Value: "test-value"}))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Verify Env variables in DaemonSet")
			Expect(ds.Spec.Template.Spec.Containers[0].Env).Should(
				ContainElements(
					v1.EnvVar{Name: "TEST_ENV", Value: "test-value"},
					v1.EnvVar{Name: "NODE_NAME",
						ValueFrom: &v1.EnvVarSource{FieldRef: &v1.ObjectFieldSelector{FieldPath: "spec.nodeName"}},
					},
					v1.EnvVar{Name: "NAMESPACE",
						ValueFrom: &v1.EnvVarSource{FieldRef: &v1.ObjectFieldSelector{FieldPath: "metadata.namespace"}},
					},
				))
		})

		It("should mount trusted CA ConfigMap when certConfig is specified", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.CertConfig = &mellanoxv1alpha1.ConfigMapNameReference{
				Name: "ocp-network-operator-trusted-ca",
			}
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))

			caVolume := v1.Volume{
				Name: "trusted-ca",
				VolumeSource: v1.VolumeSource{
					ConfigMap: &v1.ConfigMapVolumeSource{
						LocalObjectReference: v1.LocalObjectReference{Name: "ocp-network-operator-trusted-ca"},
						Items: []v1.KeyToPath{{
							Key:  "ca-bundle.crt",
							Path: "tls-ca-bundle.pem",
						}},
					},
				},
			}
			caMount := v1.VolumeMount{
				Name:      "trusted-ca",
				ReadOnly:  true,
				MountPath: "/etc/pki/ca-trust/extracted/pem",
			}
			sslCertEnv := v1.EnvVar{
				Name:  "SSL_CERT_FILE",
				Value: "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
			}

			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			Expect(d.Spec.Template.Spec.Volumes).Should(ContainElement(caVolume))
			Expect(d.Spec.Template.Spec.Containers[0].VolumeMounts).Should(ContainElement(caMount))
			Expect(d.Spec.Template.Spec.Containers[0].Env).Should(ContainElement(sslCertEnv))
		})

		It("should reconcile NicDevice CRD with status.node selectableFields", func() {
			By("Seed pre-existing NicDevice CRD without selectableFields")
			staleNicDeviceCRD := &apiextensionsv1.CustomResourceDefinition{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nicdevices.configuration.net.nvidia.com",
				},
				Spec: apiextensionsv1.CustomResourceDefinitionSpec{
					Group: "configuration.net.nvidia.com",
					Names: apiextensionsv1.CustomResourceDefinitionNames{
						Plural:   "nicdevices",
						Singular: "nicdevice",
						Kind:     "NicDevice",
						ListKind: "NicDeviceList",
					},
					Scope: apiextensionsv1.NamespaceScoped,
					Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
						Name:    "v1alpha1",
						Served:  true,
						Storage: true,
					}},
				},
			}
			Expect(client.Create(context.Background(), staleNicDeviceCRD)).NotTo(HaveOccurred())

			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))

			By("Verify NicDevice CRD preserves status.node field selector")
			crd := &apiextensionsv1.CustomResourceDefinition{}
			err = client.Get(context.Background(),
				types.NamespacedName{Name: "nicdevices.configuration.net.nvidia.com"}, crd)
			Expect(err).NotTo(HaveOccurred())
			Expect(crd.Spec.Versions).To(HaveLen(1))
			version := crd.Spec.Versions[0]
			Expect(version.Served).To(BeTrue())
			Expect(version.SelectableFields).To(ContainElement(
				apiextensionsv1.SelectableField{JSONPath: ".status.node"}))
			node := version.Schema.OpenAPIV3Schema.Properties["status"].Properties["node"]
			Expect(node.Type).To(Equal("string"))
		})

		DescribeTable("should render the DaemonSet maxUnavailable",
			func(value *intstr.IntOrString, expected *intstr.IntOrString) {
				cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
				cr.Spec.NicConfigurationOperator.ConfigurationDaemonMaxUnavailable = value
				_, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
				Expect(err).NotTo(HaveOccurred())
				ds := &appsv1.DaemonSet{}
				err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
				Expect(err).NotTo(HaveOccurred())
				if expected == nil {
					Expect(ds.Spec.UpdateStrategy.RollingUpdate).To(BeNil())
					return
				}
				Expect(ds.Spec.UpdateStrategy.Type).To(Equal(appsv1.RollingUpdateDaemonSetStrategyType))
				Expect(ds.Spec.UpdateStrategy.RollingUpdate.MaxUnavailable).To(Equal(expected))
			},
			Entry("not set", nil, nil),
			Entry("percentage", ptr.To(intstr.FromString("10%")), ptr.To(intstr.FromString("10%"))),
			Entry("number", ptr.To(intstr.FromInt32(3)), ptr.To(intstr.FromInt32(3))),
		)
	})
	Context("Verify Sync flows", func() {
		It("should create DaemonSet, update state to Ready", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			ds.Status = appsv1.DaemonSetStatus{
				DesiredNumberScheduled: 1,
				NumberAvailable:        1,
				UpdatedNumberScheduled: 1,
			}
			By("Update status of the daemon set, re-run sync")
			err = client.Status().Update(context.Background(), ds)
			Expect(err).NotTo(HaveOccurred())
			By("Verify State is ready")
			ctx := context.Background()
			objs, err := renderer.GetManifestObjects(ctx, cr, catalog, log.FromContext(ctx))
			Expect(err).NotTo(HaveOccurred())
			status, err = getKindState(ctx, client, objs, "DaemonSet")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateReady))
		})

		It("should create DaemonSet and delete if Spec is nil", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify DaemonSet")
			ds := &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDaemonSetFields(ds, cr.Spec.NicConfigurationOperator.ConfigurationDaemon, cr)
			By("Set spec to nil and Sync")
			cr.Spec.NicConfigurationOperator = nil
			status, err = nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify DaemonSet is deleted")
			ds = &appsv1.DaemonSet{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: daemonSetName}, ds)
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("should create Deployment, update state to Ready", func() {
			By("Sync")
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
			By("Verify Deployment")
			d := &appsv1.Deployment{}
			err = client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: deploymentName}, d)
			Expect(err).NotTo(HaveOccurred())
			assertCommonDeploymentFields(d, cr.Spec.NicConfigurationOperator.ConfigurationDaemon)
			d.Status = appsv1.DeploymentStatus{
				ObservedGeneration: 1,
				Replicas:           1,
				UpdatedReplicas:    1,
				AvailableReplicas:  1,
				ReadyReplicas:      1,
			}
			By("Update Deployment Status, and re-run Sync")
			err = client.Status().Update(context.Background(), d)
			Expect(err).NotTo(HaveOccurred())
			By("Verify State is ready")
			ctx := context.Background()
			objs, err := renderer.GetManifestObjects(ctx, cr, catalog, log.FromContext(ctx))
			Expect(err).NotTo(HaveOccurred())
			status, err = getKindState(ctx, client, objs, "Deployment")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateReady))
		})

		It("should fail if NodeMaintenance CRD is not installed", func() {
			By("Sync without the NodeMaintenance CRD present")
			s := newNicConfigurationOperatorState(nil)
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := s.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("NodeMaintenance CRD is not installed"))
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
		})

		It("should fail if NodeMaintenance CRD is not established", func() {
			By("Sync with a NodeMaintenance CRD that is not Established")
			crd := newNodeMaintenanceCRD()
			crd.Status.Conditions = nil
			s := newNicConfigurationOperatorState(crd)
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := s.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("NodeMaintenance CRD is not established"))
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
		})

		It("should fail if NodeMaintenance CRD is terminating", func() {
			By("Sync with a terminating NodeMaintenance CRD")
			crd := newNodeMaintenanceCRD()
			now := metav1.Now()
			crd.DeletionTimestamp = &now
			crd.Finalizers = []string{"foregroundDeletion"}
			s := newNicConfigurationOperatorState(crd)
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := s.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("NodeMaintenance CRD is terminating"))
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
		})

		It("should fail if static config provider not set in catalog", func() {
			By("Sync")
			catalog := state.NewInfoCatalog()
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateError))
		})

		It("should fail if clustertype provider not set in catalog", func() {
			By("Sync")
			catalog := state.NewInfoCatalog()
			staticConfigProvider := staticconfig_mocks.Provider{}
			staticConfigProvider.On("GetStaticConfig").Return(staticconfig.StaticConfig{CniBinDirectory: ""})
			catalog.Add(state.InfoTypeStaticConfig, &staticConfigProvider)
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateError))
		})

		It("should fail NewStateNicConfigurationOperator when manifestDir does not exist", func() {
			_, _, err := state.NewStateNicConfigurationOperator(fake.NewClientBuilder().Build(), "/non-existent-manifest-dir")
			Expect(err).To(HaveOccurred())
		})

		It("should return DaemonSet, Deployment, and ConfigMap watch sources", func() {
			ws := nicConfigurationOperatorState.GetWatchSources()
			Expect(ws).To(HaveLen(3))
			Expect(ws).To(HaveKey("DaemonSet"))
			Expect(ws).To(HaveKey("Deployment"))
			Expect(ws).To(HaveKey("ConfigMap"))
			Expect(ws["DaemonSet"]).To(BeAssignableToTypeOf(&appsv1.DaemonSet{}))
			Expect(ws["Deployment"]).To(BeAssignableToTypeOf(&appsv1.Deployment{}))
			Expect(ws["ConfigMap"]).To(BeAssignableToTypeOf(&v1.ConfigMap{}))
		})

		It("should delete stale objects labeled with state-nic-configuration-operator", func() {
			staleCM := &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "stale-nic-config-cm",
					Namespace: namespace,
					Labels: map[string]string{
						consts.StateLabel: nicConfigurationOperatorState.Name(),
					},
				},
			}
			Expect(client.Create(context.Background(), staleCM)).NotTo(HaveOccurred())

			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))

			err = client.Get(context.Background(), types.NamespacedName{
				Namespace: namespace,
				Name:      "stale-nic-config-cm",
			}, &v1.ConfigMap{})
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("should return SyncStateNotReady and error when ImageSpec is invalid", func() {
			cr := getMinimalNicClusterPolicyWithNicConfigurationOperator(deploymentName, daemonSetName)
			cr.Spec.NicConfigurationOperator.Operator.Repository = ""

			status, err := nicConfigurationOperatorState.Sync(context.Background(), cr, catalog)
			Expect(err).To(HaveOccurred())
			Expect(status).To(BeEquivalentTo(state.SyncStateNotReady))
		})

		It("should return error from GetManifestObjects when spec is nil", func() {
			cr := &mellanoxv1alpha1.NicClusterPolicy{}
			_, err := renderer.GetManifestObjects(context.Background(), cr, catalog, testLogger)
			Expect(err).To(HaveOccurred())
		})
	})
})

func getMinimalNicClusterPolicyWithNicConfigurationOperator(
	operatorName, configDaemonName string) *mellanoxv1alpha1.NicClusterPolicy {
	cr := getTestClusterPolicyWithBaseFields()

	// add an arbitrary resource, this prevents adding default cpu and memory limits
	imageSpec := addContainerResources(getTestImageSpec(), operatorName, "5", "3")
	imageSpec = addContainerResources(imageSpec, configDaemonName, "5", "3")
	spec := &mellanoxv1alpha1.NicConfigurationOperatorSpec{
		Operator:            imageSpec,
		ConfigurationDaemon: imageSpec,
	}
	cr.Spec.NicConfigurationOperator = spec
	return cr
}

func newNicConfigurationOperatorState(crd *apiextensionsv1.CustomResourceDefinition) state.State {
	scheme := runtime.NewScheme()
	Expect(clientgoscheme.AddToScheme(scheme)).NotTo(HaveOccurred())
	Expect(mellanoxv1alpha1.AddToScheme(scheme)).NotTo(HaveOccurred())
	Expect(apiextensionsv1.AddToScheme(scheme)).NotTo(HaveOccurred())
	builder := fake.NewClientBuilder().WithScheme(scheme)
	if crd != nil {
		builder = builder.WithObjects(crd)
	}
	s, _, err := state.NewStateNicConfigurationOperator(builder.Build(),
		"../../manifests/state-nic-configuration-operator")
	Expect(err).NotTo(HaveOccurred())
	return s
}

func newNodeMaintenanceCRD() *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{
			Name: "nodemaintenances.maintenance.nvidia.com",
		},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{
			Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{
				{
					Type:   apiextensionsv1.Established,
					Status: apiextensionsv1.ConditionTrue,
				},
			},
		},
	}
}
