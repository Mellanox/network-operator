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

// Package v1alpha1 defines DMSPlanParams and per-host resolved target maps.
// Blueprints remain structured YAML in a same-namespace ConfigMap's blueprint.yaml key.
//
// The types are copied from package github.com/Mellanox/dms-lib/api/v1alpha1 of module
// github.com/Mellanox/dms-lib/api at v0.0.0-20261214085617-b3e704e50735, which cannot
// be imported yet. Keep the wire format identical to that revision and replace this
// package with the module import once it is available. Network Operator only
// reports node selector overlap between DMSPlanParams; plan consumers resolve
// target maps and own the remaining status.
//
// +kubebuilder:object:generate=true
// +groupName=dms.nvidia.com
package v1alpha1
