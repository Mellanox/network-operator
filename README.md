[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](http://www.apache.org/licenses/LICENSE-2.0)
[![Go Report Card](https://goreportcard.com/badge/github.com/Mellanox/network-operator)](https://goreportcard.com/report/github.com/Mellanox/network-operator)
[![Coverage Status](https://coveralls.io/repos/github/Mellanox/network-operator/badge.svg)](https://coveralls.io/github/Mellanox/network-operator)

- [NVIDIA Network Operator](#nvidia-network-operator)
  * [Documentation](#documentation)
  * [Prerequisites](#prerequisites)
    + [Kubernetes Node Feature Discovery (NFD)](#kubernetes-node-feature-discovery--nfd-)
  * [Resource Definitions](#resource-definitions)
    + [NICClusterPolicy CRD](#nicclusterpolicy-crd)
      - [NICClusterPolicy spec](#nicclusterpolicy-spec-)
      - [NICClusterPolicy status](#nicclusterpolicy-status)
        * [Example Status field of a NICClusterPolicy instance](#example-status-field-of-a-nicclusterpolicy-instance)
    + [MacvlanNetwork CRD](#macvlannetwork-crd)
      - [MacvlanNetwork spec](#macvlannetwork-spec-)
    + [HostDeviceNetwork CRD](#hostdevicenetwork-crd)
      - [HostDeviceNetwork spec](#hostdevicenetwork-spec-)
    + [IPoIBNetwork CRD](#ipoibnetwork-crd)
      - [IPoIBNetwork spec](#ipoibnetwork-spec-)
    + [Examples](#examples)
  * [System Requirements](#system-requirements)
  * [Tested Network Adapters](#tested-network-adapters)
  * [Compatibility Notes](#compatibility-notes)
  * [Deployment Example](#deployment-example)
  * [Docker image](#docker-image)
  * [Driver Containers](#driver-containers)
  * [Upgrade](#upgrade)
  * [Drain Controller](#drain-controller)
  * [Externally Provided Configurations For Network Operator Sub-Components](#externally-provided-configurations-for-network-operator-sub-components)

<small><i><a href='http://ecotrust-canada.github.io/markdown-toc/'>Table of contents generated with markdown-toc</a></i></small>


# NVIDIA Network Operator
NVIDIA Network Operator leverages [Kubernetes CRDs](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/custom-resources/)
and [Operator SDK](https://github.com/operator-framework/operator-sdk) to manage Networking related Components in order to enable Fast networking,
RDMA and GPUDirect for workloads in a Kubernetes cluster.

The Goal of Network Operator is to manage _all_ networking related components to enable execution of
RDMA and GPUDirect RDMA workloads in a kubernetes cluster including:
* Mellanox Networking drivers to enable advanced features
* Kubernetes device plugins to provide hardware resources for fast network
* Kubernetes secondary network for Network intensive workloads

## Documentation
For more information please visit the official [documentation](https://docs.nvidia.com/networking/software/cloud-orchestration/index.html).

See [release image verification](docs/image-verification.md) for image signatures,
SBOMs, provenance, and production publication requirements.


## Prerequisites
### Kubernetes Node Feature Discovery (NFD)
NVIDIA Network operator relies on Node labeling to get the cluster to the desired state.
[Node Feature Discovery](https://github.com/kubernetes-sigs/node-feature-discovery) `v0.13.2` or newer is deployed by default via HELM chart installation.
NFD is used to label nodes with the following labels:

- PCI vendor and device information
- RDMA capability
- GPU features*

>__NOTE__: We use [nodeFeatureRules](https://kubernetes-sigs.github.io/node-feature-discovery/v0.13/usage/custom-resources.html#nodefeaturerule) to label PCI vendor and device.This is enabled via `nfd.deployNodeFeatureRules` chart parameter.

__Example NFD worker configurations:__

```yaml
    config:
      sources:
        pci:
          deviceClassWhitelist:
          - "0300"
          - "0302"
          deviceLabelFields:
          - vendor
```

>\* Required for GPUDirect driver container deployment

>__NOTE__: If NFD is already deployed in the cluster, make sure to pass `--set nfd.enabled=false` to the helm install command to avoid conflicts,
and if NFD is deployed from this repo the `enableNodeFeatureApi` flag is enabled by default to have the ability to create NodeFeatureRules.

## Resource Definitions
The Operator Acts on the following CRDs:

### NICClusterPolicy CRD
CRD that defines a Cluster state for Mellanox Network devices.

>__NOTE__: The operator will act on a NicClusterPolicy instance with a predefined name "nic-cluster-policy", instances with different names will be ignored.

#### NICClusterPolicy spec
NICClusterPolicy CRD Spec includes the following sub-states:
- `ofedDriver`: [OFED driver container](https://github.com/Mellanox/ofed-docker) to be deployed on Mellanox supporting nodes.
- `rdmaSharedDevicePlugin`: [RDMA shared device plugin](https://github.com/Mellanox/k8s-rdma-shared-dev-plugin)
and related configurations.
- `sriovDevicePlugin`: [SR-IOV Network Device Plugin](https://github.com/k8snetworkplumbingwg/sriov-network-device-plugin)
    and related configurations.
- `ibKubernetes`: [InfiniBand Kubernetes](https://github.com/Mellanox/ib-kubernetes/) and related configurations. 
- `secondaryNetwork`: Specifies components to deploy in order to facilitate a secondary network in Kubernetes. It consists of the following optionally deployed components:
    - [Multus-CNI](https://github.com/intel/multus-cni): Delegate CNI plugin to support secondary networks in Kubernetes
    - CNI plugins: Currently only [containernetworking-plugins](https://github.com/containernetworking/plugins) is supported
    - [IP Over Infiniband (IPoIB) CNI Plugin](https://github.com/Mellanox/ipoib-cni): Allow users to create an IPoIB child link and move it to the pod.
- `nvIpam`: [NVIDIA Kubernetes IPAM](https://github.com/Mellanox/nvidia-k8s-ipam) and related configurations.
- `nicConfigurationOperator`: [NVIDIA NIC Configuration Operator](https://github.com/Mellanox/nic-configuration-operator) and related configuration.

>__NOTE__: Any sub-state may be omitted if it is not required for the cluster.

The NIC configuration daemon defaults `MFT_CONFIG_PATH` to `/etc/mft/mft.conf`.
Override it through `spec.nicConfigurationOperator.env` when using a different MFT configuration path.

The daemon resolves digest-pinned `NicFirmwareTemplate.spec.template.firmwareImages` into a
configurable ephemeral cache (4 GiB by default) without a PVC or Pod replacement. Use compatible NIC Configuration
Operator and daemon images and the current firmware CRDs. Registry requests start only for
firmware images selected by the existing node/NIC template matching.

For private registries, explicitly list credential Secret names in
`spec.nicConfigurationOperator.firmwareImagePullSecrets`. These optional read-only mounts
accept `.dockerconfigjson` or `.dockercfg`; missing credentials are reported for the firmware
source without blocking daemon startup. Component `imagePullSecrets` remain kubelet-only.
`certConfig` supplies a `ca-bundle.crt` ConfigMap for operator and daemon TLS requests;
existing proxy environment variables also apply to registry requests. Credential and CA
files can rotate without replacing daemon Pods. `FIRMWARE_IMAGE_CACHE_DIR`,
`FIRMWARE_IMAGE_AUTH_DIR`, `FIRMWARE_IMAGE_CACHE_SIZE`, and `FIRMWARE_IMAGE_CA_FILE` are managed paths and cannot be
overridden through `env`.
Set `firmwareImageCacheSize` to a Kubernetes quantity of at least `2Gi` to size the shared
cache and download staging budget. Ensure node and Pod ephemeral-storage limits accommodate
the chosen size. Large inventories require space for desired payloads plus staging.
Use explicit internal registry references in air-gapped environments; node-only runtime
credentials, mirror configuration, signature policies, and preloaded image caches are not
inherited by the daemon resolver. Existing `NicFirmwareSource` PVC storage remains available.

#### NICClusterPolicy status
NICClusterPolicy `status` field reflects the current state of the system.
It contains a per sub-state and a global state `status`.

The sub-state `status` indicates if the cluster has transitioned to the desired
state for that sub-state, e.g OFED driver container deployed and loaded on relevant nodes,
RDMA device plugin deployed and running on relevant nodes.

The global state reflects the logical _AND_ of each individual sub-state.

##### Example Status field of a NICClusterPolicy instance
```
status:
  appliedStates:
  - name: state-pod-security-policy
    state: ignore
  - name: state-multus-cni
    state: ready
  - name: state-container-networking-plugins
    state: ignore
  - name: state-ipoib-cni
    state: ignore
  - name: state-OFED
    state: ready
  - name: state-SRIOV-device-plugin
    state: ignore
  - name: state-RDMA-device-plugin
    state: ready
  - name: state-ib-kubernetes
    state: ignore
  - name: state-nv-ipam-cni
    state: ready
  state: ready
```

>__NOTE__: An `ignore` State indicates that the sub-state was not defined in the custom resource
> thus it is ignored.

### MacvlanNetwork CRD
This CRD defines a MacVlan secondary network. It is translated by the Operator to a `NetworkAttachmentDefinition` instance as defined in [k8snetworkplumbingwg/multi-net-spec](https://github.com/k8snetworkplumbingwg/multi-net-spec).

#### MacvlanNetwork spec
MacvlanNetwork CRD Spec includes the following fields:
- `networkNamespace`: Namespace for NetworkAttachmentDefinition related to this MacvlanNetwork CRD.
- `master`: Name of the host interface to enslave. Defaults to default route interface.
- `mode`: Mode of interface one of "bridge", "private", "vepa", "passthru", default "bridge".
- `mtu`: MTU of interface to the specified value. 0 for master's MTU.
- `ipam`: IPAM configuration to be used for this network.
- `metaPlugins`: Additional CNI plugin configurations to chain after the macvlan plugin.


### HostDeviceNetwork CRD
This CRD defines a HostDevice secondary network. It is translated by the Operator to a `NetworkAttachmentDefinition` instance as defined in [k8snetworkplumbingwg/multi-net-spec](https://github.com/k8snetworkplumbingwg/multi-net-spec).

#### HostDeviceNetwork spec
HostDeviceNetwork CRD Spec includes the following fields:
- `networkNamespace`: Namespace for NetworkAttachmentDefinition related to this HostDeviceNetwork CRD.
- `resourceName`: Host device resource pool.
- `ipam`: IPAM configuration to be used for this network.
- `metaPlugins`: Additional CNI plugin configurations to chain after the host-device plugin.

When `metaPlugins` is set, the Operator renders a CNI configuration list with
the primary `macvlan` or `host-device` plugin first, followed by the supplied
plugins in order. This allows tools such as k8s-launch-kit to add the `sbr`
plugin for source-based routing and the `tuning` plugin for
`ignoreARP: true` without replacing the primary network configuration.

The value uses the same raw fragment format as the SR-IOV Network Operator:
one or more plugin JSON objects separated by commas, without enclosing array
brackets. For example, the combined k8s-launch-kit configuration is:

```yaml
metaPlugins: |
  {
    "type": "tuning",
    "sysctl": {
      "net.ipv4.conf.all.arp_ignore": "1",
      "net.ipv4.conf.all.arp_announce": "2",
      "net.ipv4.conf.all.rp_filter": "0",
      "net.ipv4.conf.IFNAME.arp_ignore": "1",
      "net.ipv4.conf.IFNAME.arp_announce": "2",
      "net.ipv4.conf.IFNAME.rp_filter": "0"
    }
  },
  {
    "type": "sbr"
  }
```

### IPoIBNetwork CRD
This CRD defines an IPoIBNetwork secondary network. It is translated by the Operator to a `NetworkAttachmentDefinition` instance as defined in [k8snetworkplumbingwg/multi-net-spec](https://github.com/k8snetworkplumbingwg/multi-net-spec).

#### IPoIBNetwork spec
HostDeviceNetwork CRD Spec includes the following fields:
- `networkNamespace`: Namespace for NetworkAttachmentDefinition related to this HostDeviceNetwork CRD.
- `master`: Name of the host interface to enslave.
- `ipam`: IPAM configuration to be used for this network.

### Examples
Sample CRDs can be found at: `example/` directory.

## System Requirements
* RDMA capable hardware: Mellanox ConnectX-5 NIC or newer.
* NVIDIA GPU and driver supporting GPUDirect e.g Quadro RTX 6000/8000 or Tesla T4 or Tesla V100 or Tesla V100.
(GPU-Direct only)
* Operating Systems: Ubuntu 20.04 LTS

>__NOTE__: As more driver containers are built the operator will be able to support additional platforms.
>__NOTE__: ConnectX-6 Lx is not supported.

## Tested Network Adapters
The following Network Adapters have been tested with NVIDIA Network Operator:
* ConnectX-5
* ConnectX-6 Dx

## Compatibility Notes
* NVIDIA Network Operator is compatible with NVIDIA GPU Operator v1.5.2 and above
* Starting from v465 NVIDIA GPU driver includes a built-in nvidia_peermem module
  which is a replacement for nv_peer_mem module. NVIDIA GPU operator manages nvidia_peermem module loading.

## Deployment Example
Deployment of NVIDIA Network Operator consists of:
* Deploying NVIDIA Network Operator CRDs found under `./config/crd/bases`:
    * mellanox.com_nicclusterpolicies_crd.yaml
    * mellanox.com_macvlan_crds.yaml
    * k8s.cni.cncf.io-networkattachmentdefinitions-crd.yaml
* Deploying network operator resources by running `make deploy`
* Defining and deploying a NICClusterPolicy custom resource.
Example can be found under `./example/crs/mellanox.com_v1alpha1_nicclusterpolicy_cr.yaml`
* Defining and deploying a MacvlanNetwork custom resource.
Example can be found under `./example/crs/mellanox.com_v1alpha1_macvlannetwork_cr.yaml`

A deployment example can be found under `example` folder [here](https://github.com/Mellanox/network-operator/blob/master/example/README.md).

## Docker image
To build a container image for Network Operator use:
```bash
make image
```

To build a multi-arch image and publish to a registry use:
```bash
export REGISTRY=example.com/registry 
export IMAGE_NAME=network-operator 
export VERSION=v1.1.1 
make image-build-multiarch image-push-multiarch
```

## Driver Containers
Driver containers are essentially containers that have or yield kernel modules compatible
with the underlying kernel.
An initialization script loads the modules when the container is run (in privileged mode)
making them available to the kernel.

While this approach may seem odd. It provides a way to deliver drivers to immutable systems.

[Mellanox OFED container](https://github.com/Mellanox/ofed-docker)

Mellanox OFED driver container supports customization of its behaviour via environment variables.
This is regarded as advanced functionallity and generally should not be needed.

check [MOFED Driver Container Environment Variables](docs/mofed-container-env-vars.md)

For nodes running an operator-managed MOFED pod, the operator sets
`network.nvidia.com/operator.mofed.wait=true` when the node is not Ready,
even if the driver container still reports ready. It clears the wait label
to `false` once both the node and `mofed-container` report ready. Both
NicClusterPolicy and NicNodePolicy react to node readiness changes and
continue checking at the configured reconciliation interval while waiting.

## Upgrade
Check [Upgrade section in Helm Chart documentation](deployment/network-operator/README.md#upgrade) for details.

## Drain Controller
In case users would like to use [NVIDIA maintenance operator](https://github.com/Mellanox/maintenance-operator) to manage node operations, e.g. SRIOV node draining, there is an option to disable [SRIOV operator's internal drain controller](https://github.com/Mellanox/sriov-network-operator/blob/master/README.md#key-configuration-fields) and enabling network operator drain controller, which utilizes maintenance operator.

> **Resource sizing / naming:** maintenance-operator memory scales with node count (Node informer cache). Override via `maintenance-operator-chart.operator.resources` (defaults: 256Mi limit / 192Mi request). Top-level `operator.resources` configures the *network-operator* controller and does **not** size maintenance-operator.
To do so, the following environment variables are required by network operator pod:
```text
# enable drain controller requestor
DRAIN_CONTROLLER_ENABLED="true"
# drain controller requestor ID to be used in nodeMaintenance objects
DRAIN_CONTROLLER_REQUESTOR_ID="nvidia.network-operator-drain-controller"
# k8s namespace to be used for generated nodeMaintenance objects
DRAIN_CONTROLLER_REQUESTOR_NAMESPACE=default
# k8s namespace used for generated SRIOV node state objects
DRAIN_CONTROLLER_SRIOV_NODE_STATE_NAMESPACE=nvidia-network-operator
```
Setting above environment variables can be used in values.yaml, in case network-operator is provisioned by Helm.
```yaml
    # k8s namespace to be used for created nodeMaintenance objects
    nodeMaintenanceNamespace: default  
    # enable drain controller requestor
    useDrainControllerRequestor: false
    # drain controller requestor ID to be used in nodeMaintenance objects
    drainControllerRequestorID: "nvidia.network-operator-drain-controller"
```
> __Note__: in order to use network-operator drain-controller, make sure that `sriovnetwork.openshift.io/use-external-drainer=true`
> exists under nodestate annotations. Is should be added by SRIOV operator

Using requestor mode supports a `shared-requestor` flow where multiple operators can coordinate node maintenance operations:
Assumptions:
1. Requestors are using same nodeMaintenance objects name 
2. During `DrainComplete` completion:
   - Non-owning operators remove themselves from nodeMaintenance `spec.AdditionalRequestors` list using patch with optimistic lock
2. The owning nodeMaintenance operator handles client side creation and deletion of the nodeMaintenance object

> __Note__: `owning operator`
> It is the operator that managed to create the `NodeMaintenance` object.
> which means for a given `NodeMaintenance` obj (name of obj is the same in the shared-requestor mode for all cooperating operators) it is the operator whose RequestorID is set under `spec.requestorID`.
> `non-owning` operator
> It is the operator that did not create the `NodeMaintenance` object, which means for a given `NodeMaintenance` obj it is the operator whose RequestorID is present under `spec.AdditionalRequestors`

## Externally Provided Configurations For Network Operator Sub-Components

In most cases, Network Operator will be deployed together with the related configurations
for the various sub-components it deploys e.g. Nvidia k8s IPAM plugin, RDMA shared device plugin
or SR-IOV Network device plugin.

Specifying configuration either via Helm values when installing NVIDIA
network operator, or by specifying them when directly creating NicClusterPolicy CR.
These configurations eventually trigger the creation of a ConfigMap object in K8s.

> __Note__: It is the responsibility of the user to delete any existing configurations (ConfigMaps) if
> they were already created by the Network Operator as well as deleting his own configuration when they
> are no longer required.
