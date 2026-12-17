/*
Copyright 2020 NVIDIA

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

package state

import (
	"context"

	"github.com/go-logr/logr"
	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	mellanoxv1alpha1 "github.com/Mellanox/network-operator/api/v1alpha1"
	"github.com/Mellanox/network-operator/pkg/config"
	"github.com/Mellanox/network-operator/pkg/consts"
	"github.com/Mellanox/network-operator/pkg/render"
	"github.com/Mellanox/network-operator/pkg/utils"
)

const stateCNIPluginsName = "state-container-networking-plugins"
const stateCNIPluginsDescription = "Container Networking CNI Plugins deployed in the cluster"

// NewStateCNIPlugins creates a new state for secondary container networking CNI plugins
func NewStateCNIPlugins(
	k8sAPIClient client.Client, manifestDir string) (State, ManifestRenderer, error) {
	files, err := utils.GetFilesWithSuffix(manifestDir, render.ManifestFileSuffix...)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to get files from manifest dir")
	}

	renderer := render.NewRenderer(files)
	state := &stateCNIPlugins{
		stateSkel: stateSkel{
			name:        stateCNIPluginsName,
			description: stateCNIPluginsDescription,
			client:      k8sAPIClient,
			renderer:    renderer,
		}}

	return state, state, nil
}

type stateCNIPlugins struct {
	stateSkel
}

// CNIPluginsManifestRenderData contains information used to render Kubernetes objects related to CNIPlugins.
type CNIPluginsManifestRenderData struct {
	CrSpec       *mellanoxv1alpha1.CNIPluginsSpec
	Tolerations  []v1.Toleration
	NodeAffinity *v1.NodeAffinity
	RuntimeSpec  *cniRuntimeSpec
}

// Sync attempt to get the system to match the desired state which State represent.
// a sync operation must be relatively short and must not block the execution thread.
//
//nolint:dupl
func (s *stateCNIPlugins) Sync(
	ctx context.Context, customResource interface{}, infoCatalog InfoCatalog) (SyncState, error) {
	reqLogger := log.FromContext(ctx)
	cr := customResource.(*mellanoxv1alpha1.NicClusterPolicy)
	reqLogger.V(consts.LogLevelInfo).Info(
		"Sync Custom resource", "State:", s.name, "Name:", cr.Name, "Namespace:", cr.Namespace)

	if cr.Spec.SecondaryNetwork == nil || cr.Spec.SecondaryNetwork.CniPlugins == nil {
		// Either this state was not required to run or an update occurred and we need to remove
		// the resources that where created.
		return s.handleStateObjectsDeletion(ctx)
	}
	// Fill ManifestRenderData and render objects
	staticInfo := infoCatalog.GetStaticConfigProvider()
	if staticInfo == nil {
		return SyncStateError, errors.New("unexpected state, catalog does not provide static info")
	}

	objs, err := s.GetManifestObjects(ctx, cr, infoCatalog, reqLogger)
	if err != nil {
		return SyncStateNotReady, errors.Wrap(err, "failed to create k8s objects from manifest")
	}
	if len(objs) == 0 {
		return SyncStateNotReady, nil
	}

	// Create objects if they dont exist, Update objects if they do exist
	err = s.createOrUpdateObjs(ctx, func(obj *unstructured.Unstructured) error {
		if err := controllerutil.SetControllerReference(cr, obj, s.client.Scheme()); err != nil {
			return errors.Wrap(err, "failed to set controller reference for object")
		}
		return nil
	}, objs)
	if err != nil {
		return SyncStateNotReady, errors.Wrap(err, "failed to create/update objects")
	}
	waitForStaleObjectsRemoval, err := s.handleStaleStateObjects(ctx, objs)
	if err != nil {
		return SyncStateNotReady, errors.Wrap(err, "failed to handle state stale objects")
	}
	if waitForStaleObjectsRemoval {
		return SyncStateNotReady, nil
	}
	// Check objects status
	syncState, err := s.getSyncState(ctx, objs)
	if err != nil {
		return SyncStateNotReady, errors.Wrap(err, "failed to get sync state")
	}
	return syncState, nil
}

// Get a map of source kinds that should be watched for the state keyed by the source kind name
func (s *stateCNIPlugins) GetWatchSources() map[string]client.Object {
	wr := make(map[string]client.Object)
	wr["DaemonSet"] = &appsv1.DaemonSet{}
	return wr
}

//nolint:dupl
func (s *stateCNIPlugins) GetManifestObjects(
	_ context.Context, nicPolicy mellanoxv1alpha1.NicPolicyCR,
	catalog InfoCatalog, reqLogger logr.Logger) ([]*unstructured.Unstructured, error) {
	cr := nicPolicy.(*mellanoxv1alpha1.NicClusterPolicy)
	if cr == nil || cr.Spec.SecondaryNetwork == nil || cr.Spec.SecondaryNetwork.CniPlugins == nil {
		return nil, errors.New("failed to render objects: state spec is nil")
	}

	cr.Spec.SecondaryNetwork.CniPlugins.ApplyGlobalConfig(cr.Spec.Global)
	if err := cr.Spec.SecondaryNetwork.CniPlugins.ValidateRequiredFields(); err != nil {
		return nil, errors.Wrap(err, "failed to validate cniPlugins image spec")
	}

	staticConfig := catalog.GetStaticConfigProvider()
	if staticConfig == nil {
		return nil, errors.New("staticConfig provider required")
	}
	clusterInfo := catalog.GetClusterTypeProvider()
	if clusterInfo == nil {
		return nil, errors.New("clusterInfo provider required")
	}
	renderData := &CNIPluginsManifestRenderData{
		CrSpec:       cr.Spec.SecondaryNetwork.CniPlugins,
		Tolerations:  cr.Spec.Tolerations,
		NodeAffinity: cr.Spec.NodeAffinity,
		RuntimeSpec: &cniRuntimeSpec{
			runtimeSpec:         runtimeSpec{config.FromEnv().State.NetworkOperatorResourceNamespace},
			CniBinDirectory:     utils.GetCniBinDirectory(staticConfig, clusterInfo),
			CniNetworkDirectory: utils.GetCniNetworkDirectory(staticConfig, clusterInfo),
			ContainerResources:  createContainerResourcesMap(cr.Spec.SecondaryNetwork.CniPlugins.ContainerResources),
		},
	}
	// render objects
	reqLogger.V(consts.LogLevelDebug).Info("Rendering objects", "data:", renderData)
	objs, err := s.renderer.RenderObjects(&render.TemplatingData{Data: renderData})
	if err != nil {
		return nil, errors.Wrap(err, "failed to render objects")
	}
	reqLogger.V(consts.LogLevelDebug).Info("Rendered", "objects:", objs)
	return objs, nil
}
