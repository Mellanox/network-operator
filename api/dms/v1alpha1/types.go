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

package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=dmsplanparams,scope=Namespaced,singular=dmsplanparams
type DMSPlanParams struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              DMSPlanSpec   `json:"spec"`
	Status            DMSPlanStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type DMSPlanParamsList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DMSPlanParams `json:"items"`
}

// DMSPlanSpec selects nodes, a structured blueprint and planner parameters.
type DMSPlanSpec struct {
	// NodeSelector is required; an explicit empty map selects all nodes.
	// +kubebuilder:validation:Required
	NodeSelector map[string]string `json:"nodeSelector"`
	// BlueprintRef names a same-namespace ConfigMap containing data["blueprint.yaml"].
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Required
	BlueprintRef string `json:"blueprintRef"`
	Profile      string `json:"profile,omitempty"`
	PlatformType string `json:"platformType,omitempty"`
	// TargetMap optionally supplies the doSPCX target map to bind, in the form of
	// a blueprint targetMaps entry. When omitted, exactly one of the blueprint's
	// authored maps (narrowed by PlatformType) must match the discovered devices.
	TargetMap *TargetMap `json:"targetMap,omitempty"`
	// Parameters supplies blueprint-declared planner values as strings; the
	// blueprint's parameter declarations determine their types.
	Parameters map[string]string `json:"parameters,omitempty"`
}

// DMSPlanStatus records binding resolution; it does not certify service or NIC readiness.
type DMSPlanStatus struct {
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	BlueprintDigest    string `json:"blueprintDigest,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions      []metav1.Condition       `json:"conditions,omitempty"`
	TargetMapByHost map[string]HostTargetMap `json:"targetMapByHost,omitempty"`
}

// HostTargetMap binds output to a node incarnation, generation and exact blueprint digest.
type HostTargetMap struct {
	TargetMap          `json:",inline"`
	NodeUID            types.UID `json:"nodeUID,omitempty"`
	ObservedGeneration int64     `json:"observedGeneration,omitempty"`
	BlueprintDigest    string    `json:"blueprintDigest,omitempty"`
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// TargetMap retains the doSPCX wire representation, including opaque renderer fields.
type TargetMap struct {
	SchemaVersion int32  `json:"schema_version"`
	PlatformType  string `json:"platform_type,omitempty"`
	Description   string `json:"description,omitempty"`
	// Naming retains the upstream target naming mode (empty means by rail).
	Naming string `json:"naming,omitempty"`
	// Defaults preserves arbitrary renderer values, including explicit null entries.
	// +kubebuilder:validation:Schemaless
	// +kubebuilder:validation:Type=object
	// +kubebuilder:pruning:PreserveUnknownFields
	Defaults       map[string]apiextensionsv1.JSON `json:"defaults,omitempty"`
	PreBreakout    *TargetMapStage                 `json:"pre_breakout,omitempty"`
	PostBreakout   *TargetMapStage                 `json:"post_breakout,omitempty"`
	InventoryStage string                          `json:"inventory_stage,omitempty"`
	// Runtime preserves arbitrary renderer values, including explicit null entries.
	// +kubebuilder:validation:Schemaless
	// +kubebuilder:validation:Type=object
	// +kubebuilder:pruning:PreserveUnknownFields
	Runtime map[string]apiextensionsv1.JSON `json:"runtime,omitempty"`
}

// TargetMapStage preserves targets and complete renderer-specific device records.
type TargetMapStage struct {
	Targets []TargetEntry `json:"targets,omitempty"`
	// Devices contains complete JSON object records; nested values remain unpruned.
	// +kubebuilder:validation:items:Type=object
	Devices []apiextensionsv1.JSON `json:"devices,omitempty"`
}

// TargetEntry is a logical target; projected post-breakout BDFs are not observed hardware.
type TargetEntry struct {
	ID             string `json:"id,omitempty"`
	BDF            string `json:"bdf,omitempty"`
	DeviceID       string `json:"device_id,omitempty"`
	Role           string `json:"role,omitempty"`
	Network        string `json:"network,omitempty"`
	PhysicalLabel  string `json:"physical_label,omitempty"`
	Rail           *int32 `json:"rail,omitempty"`
	NicIndexInRail *int32 `json:"nic_index_in_rail,omitempty"`
	Plane          *int32 `json:"plane,omitempty"`
	// Port is the explicit one-based physical port, independent of PCI function.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=255
	Port    *int32 `json:"port,omitempty"`
	Netdev  string `json:"netdev,omitempty"`
	RDMADev string `json:"rdma_dev,omitempty"`
	PCIBus  string `json:"pci_bus,omitempty"`
	MLX5    string `json:"mlx5,omitempty"`
}
