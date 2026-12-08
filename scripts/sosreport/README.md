# SOS-Report Collection Script

### Overview

The Network Operator SOS-Report script collects comprehensive diagnostic data from a Kubernetes cluster running the NVIDIA Network Operator. This tool is designed to help troubleshoot issues by gathering all relevant configuration, logs, and status information in a single archive.

**File**: `kubectl-netop_sosreport` (also available as `network-operator-sosreport.sh` for backward compatibility)

### Installation

The script can be used in two ways:

#### 1. As a kubectl Plugin (Recommended)

```bash
# Install system-wide (include report generator and template for HTML report support)
sudo cp kubectl-netop_sosreport generate-report.py report-template.html /usr/local/bin/

# Or user-only
mkdir -p ~/.local/bin
cp kubectl-netop_sosreport generate-report.py report-template.html ~/.local/bin/
export PATH="$HOME/.local/bin:$PATH"

# Use as kubectl command
kubectl netop-sosreport --help
```

> **Note:** `generate-report.py` and `report-template.html` must be in the same directory as `kubectl-netop_sosreport` for HTML report generation. If these files are not present locally, the script will attempt to download them from GitHub. If download fails, the collection still works but the HTML report is skipped.

#### 2. As a Standalone Script

```bash
# Run directly from scripts directory
./kubectl-netop_sosreport --help

# Or use the backward-compatible symlink
./network-operator-sosreport.sh --help
```

### Features

- **Automatic Detection**: Auto-detects the Network Operator namespace
- **Comprehensive Collection**: Gathers CRDs, workloads, logs, and diagnostic data from every pod in the Network Operator namespace
- **Helm Release Discovery**: Records release/chart/app versions, revision metadata, and parent/sub-chart workloads
- **Graceful Error Handling**: Continues collection even if some resources fail
- **Capability-Aware Diagnostics**: Records unavailable optional tools as skipped instead of collection failures
- **All Container Logs**: Collects current and previous logs from regular, init, and ephemeral containers
- **SR-IOV Operator Coverage**: Collects resources and container logs from bundled and standalone deployments
- **Configurable**: Multiple options to customize the collection behavior
- **Platform Aware**: Detects OpenShift vs vanilla Kubernetes

### HTML Report

The collection script automatically generates a self-contained HTML report (`report.html`) that provides an interactive, navigable view of all collected data. The report is included in the output archive alongside the raw files.

**Features:**
- Executive dashboard with overall NicClusterPolicy status, node count, pod health, and error summary
- NicClusterPolicy applied states table with color-coded status badges
- Component health grid showing discovered components with desired/ready replicas, pod counts, and restart counts
- Per-component detail panels with workload YAML, pod status, and log viewers with error/warning highlighting
- OFED diagnostics per node (RDMA, devlink, sysfs, kernel, network, and optional legacy tools)
- Node overview with summary table, resource allocation, and labels
- Events timeline with warning highlighting
- CRD inventory with definitions and instances
- RBAC overview, network/webhook configuration, and operator configuration
- Collection errors and warnings
- Sidebar navigation for quick access to any section
- Collapsible sections for large YAML/log content

**Standalone usage** (generate a report from an existing sosreport directory):
```bash
# From an uncompressed sosreport directory
python3 generate-report.py ./network-operator-sosreport-20260218-143000/ --template report-template.html

# Custom output path
python3 generate-report.py ./network-operator-sosreport-20260218-143000/ --template report-template.html --output /tmp/report.html
```

**Skip report generation** during collection:
```bash
./network-operator-sosreport.sh --skip-report
```

### What's Collected

#### Custom Resources
- NicClusterPolicy, NicNodePolicy, MacVlanNetwork, HostDeviceNetwork, IPoIBNetwork
- IPPools, CIDRPools (NV-IPAM)
- NICDevice, NICConfigurationTemplate, NICFirmwareResource, etc.
- NetworkAttachmentDefinitions (Multus)
- SR-IOV resources (if present)
- Node maintenance objects (if present)

#### Operator Resources
- Deployment, every Pod in the operator namespace, ConfigMaps, Secrets (metadata only)
- RBAC resources (ServiceAccounts, Roles, RoleBindings)
- Events in operator namespace
- Webhook configurations

#### Component Workloads
- OFED Driver
- NIC Feature Discovery
- SR-IOV Device Plugin
- RDMA Shared Device Plugin
- Multus CNI
- Container Networking Plugins
- IPoIB CNI
- IB Kubernetes
- NV-IPAM (Node and Controller)
- NIC Configuration Operator (Daemon and Controller)
- DOCA Telemetry Service
- Spectrum-X Operator
- Node Feature Discovery (Master, Worker, Garbage Collector, and optional Topology Updater)
- SR-IOV Network Operator controller, config daemon, webhook, resource injector,
  device plugin, metrics exporter, and DRA driver (when deployed by Network Operator)
- Maintenance Operator (when deployed by Network Operator)

The collector discovers every workload carrying the Network Operator Helm
release's `app.kubernetes.io/instance` label, then sweeps every remaining pod
in the operator namespace. The namespace sweep captures workloads with missing,
custom, or changed labels, including config daemons, while preserving the
component-oriented report layout. Dynamically discovered component directories
use `<workload-kind>-<workload-name>` so same-named resources of different kinds
remain separate. A complete release inventory is stored under
`operator/helm-release/`, including the release name, chart and app versions,
Helm revision metadata (without Secret payloads), optional Helm CLI metadata,
Deployments, DaemonSets, StatefulSets, ReplicaSets, Jobs, CronJobs,
PodDisruptionBudgets, and NetworkPolicies that are present during collection.

For each component:
- Workload specifications (including DaemonSets, Deployments, StatefulSets,
  ReplicaSets, Jobs, CronJobs, and standalone Pods)
- All pod details and status
- Current and previous logs from every regular, init, and ephemeral container
- Related ConfigMaps and Services

#### Node Information
- All node details with labels and annotations
- Node conditions and status
- Allocatable resources (RDMA, SR-IOV, GPU)
- Node-specific labels (feature.node.kubernetes.io/*)

#### Diagnostic Commands (from OFED pods)

Portable diagnostics used by current MOFED/DOCA driver containers:

- `lsmod | grep mlx` - Loaded Mellanox modules
- `rdma dev show` and `rdma link show` - RDMA devices and links
- `devlink dev show`, `devlink dev info`, and `devlink port show` - devlink inventory
- InfiniBand sysfs attributes - device, port, state, firmware, and GUID data
- Kernel version
- Recent dmesg output
- Network interface information

The collector also runs `ibstat`, `ibv_devinfo`, and `mst status` when those
optional legacy tools are installed. An unavailable command is recorded as
`SKIPPED` in the node's `diagnostic_status.txt`; it is not written as an error
to `collection-errors.log`. Command execution failures are still reported.

#### Cluster-Wide Resources
- Kubernetes version
- API resources list
- NetworkAttachmentDefinitions
- Related operators (SR-IOV, Maintenance)

### Usage

#### Basic Usage

```bash
# Run with auto-detection (recommended)
./network-operator-sosreport.sh

# Specify kubeconfig explicitly
./network-operator-sosreport.sh --kubeconfig /path/to/kubeconfig

# Specify operator namespace
./network-operator-sosreport.sh --namespace nvidia-network-operator
```

#### Advanced Options

```bash
# Collect more log lines per pod
./network-operator-sosreport.sh --log-lines 10000

# Skip diagnostic commands for faster collection
# This skips executing commands inside OFED pods:
#   - lsmod | grep mlx (loaded Mellanox kernel modules)
#   - rdma and devlink inventory
#   - InfiniBand sysfs attributes
#   - ibstat, ibv_devinfo, and mst status (when installed)
#   - dmesg (kernel messages)
#   - ip link/addr (network interface information)
./network-operator-sosreport.sh --skip-diagnostics

# Don't compress, leave as directory
./network-operator-sosreport.sh --no-compress

# Custom output directory
./network-operator-sosreport.sh --output-dir /tmp/my-sosreport

# Verbose output during collection
./network-operator-sosreport.sh --verbose
```

#### Full Command-Line Options

```
Options:
  --kubeconfig PATH           Path to kubeconfig file (default: $KUBECONFIG or ~/.kube/config)
  --namespace NAMESPACE       Network operator namespace (default: auto-detect)
  --output-dir PATH          Output directory (default: ./network-operator-sosreport-<timestamp>)
  --no-compress              Don't create tarball, leave as directory
  --log-lines N              Number of log lines to collect per pod (default: 5000)
  --skip-diagnostics         Skip running diagnostic commands in OFED pods
                             (lsmod, rdma, devlink, sysfs, optional legacy tools,
                             dmesg, and ip commands)
                             Use this for faster collection when driver-level diagnostics are not needed
  --skip-report              Skip HTML report generation
  --kubectl-path PATH        Path to kubectl binary (default: kubectl from PATH)
  --verbose                  Verbose output during collection
  --help                     Show help message
```

### Output Structure

The script creates a timestamped archive with the following structure:

```
network-operator-sosreport-<timestamp>/
├── metadata/
│   ├── collection-info.txt           # Collector/operator versions, collection time, cluster info
│   ├── cluster-version.yaml          # Kubernetes/OpenShift version
│   ├── namespaces.txt                # List of all namespaces
│   └── api-resources.txt             # Available API resources
├── crds/
│   ├── definitions/                  # CRD definitions (schemas)
│   │   ├── nicclusterpolicies.mellanox.com.yaml
│   │   ├── ippools.nv-ipam.nvidia.com.yaml
│   │   └── ...
│   └── instances/                    # CR instances (actual resources)
│       ├── nicclusterpolicies/
│       ├── ippools/
│       └── ...
├── operator/
│   ├── namespace.yaml                # Operator namespace details
│   ├── pods.yaml                     # Namespace-wide pod inventory
│   ├── configmaps.yaml               # ConfigMaps in operator namespace
│   ├── secrets-metadata.txt          # Secret names only (no data)
│   ├── rbac/                         # Roles, RoleBindings, etc.
│   ├── events.yaml                   # Namespace events
│   ├── validatingwebhookconfigurations.yaml
│   ├── mutatingwebhookconfigurations.yaml
│   ├── helm-release/                 # Helm release/chart metadata and resource inventory
│   │   ├── chart-info.txt            # Release, chart, and app versions
│   │   ├── revisions.txt             # Helm Secret metadata only (no payloads)
│   │   ├── helm-list.yaml            # Optional Helm CLI release listing
│   │   ├── helm-metadata.yaml        # Optional detailed chart metadata
│   │   ├── workloads/                # Deployments, DaemonSets, Jobs, etc.
│   │   ├── poddisruptionbudgets.yaml
│   │   └── networkpolicies.yaml
│   └── components/
│       ├── network-operator/         # Operator controller
│       │   ├── deployment.yaml
│       │   └── pods/
│       │       ├── <pod-name>.yaml
│       │       ├── <pod-name>-<container>.log
│       │       ├── <pod-name>-init-<container>.log
│       │       ├── <pod-name>-ephemeral-<container>.log
│       │       └── *-previous.log
│       ├── ofed-driver/
│       │   ├── daemonset.yaml
│       │   ├── pods/
│       │   └── diagnostics/          # Command output and per-node status
│       ├── rdma-shared-dp-ds/
│       ├── sriov-device-plugin/
│       ├── nv-ipam-node/
│       ├── nv-ipam-controller/
│       └── ...                       # Known, Helm-discovered, and namespace-discovered components
├── nodes/
│   ├── all-nodes.yaml                # All nodes with full details
│   ├── nodes-summary.txt             # Node summary table
│   ├── node-labels.txt               # Extracted labels
│   └── node-resources.txt            # Allocatable resources summary
├── network/
│   └── services.yaml
├── related-operators/
│   └── sriov-network-operator/       # Standalone deployment, if present
│       └── <namespace>/
│           ├── deployments.yaml
│           ├── daemonsets.yaml
│           ├── events.yaml
│           └── pods/                 # Pod YAML plus current/previous container logs
├── diagnostic-summary.txt            # Quick summary and issues
├── report.html                       # Interactive HTML report
└── collection-errors.log             # Any errors during collection
```

### Output Archive

By default, the script creates a compressed tarball:
- `network-operator-sosreport-<timestamp>.tar.gz` - Compressed archive
- `network-operator-sosreport-<timestamp>.tar.gz.sha256` - Checksum file

### Requirements

- `kubectl` binary installed and in PATH
- Valid kubeconfig with cluster access
- Permissions to read resources (cluster-admin recommended)
- Bash 4.0 or later in `PATH`. On macOS, install a newer Bash and put its directory before `/bin` in `PATH`; the system Bash is too old.
- Python 3.6+ (for HTML report generation)
- Standard Unix utilities (tar, gzip, sha256sum)

### Exit Codes

- `0` - Success, all data collected
- `1` - Critical error (unsupported Bash, no kubectl, no cluster access)
- `2` - Partial success (some resources failed to collect)

### Troubleshooting

#### Script can't find kubectl
```bash
./network-operator-sosreport.sh --kubectl-path /usr/local/bin/kubectl
```

#### Permission denied errors
The script requires read access to all resources. Run with a user that has cluster-admin privileges, or expect some resources to be skipped.

#### Collection takes too long
- Use `--skip-diagnostics` to skip diagnostic commands in OFED pods (lsmod, ibstat, ibv_devinfo, etc.)
- Use `--log-lines 1000` to collect fewer log lines

#### Can't detect operator namespace
```bash
./network-operator-sosreport.sh --namespace <your-namespace>
```

### Security Considerations

- **Secrets**: Only metadata (names, types) are collected, not secret data
- **Logs**: May contain IP addresses and hostnames
- **Review**: Always review the collected data before sharing externally

### Best Practices

1. **Run immediately when issues occur** - Logs and events are time-sensitive
2. **Include recent changes** - Note any configuration changes before running
3. **Compress for sharing** - Use default compression for easier sharing
4. **Check the summary** - Review `diagnostic-summary.txt` first
5. **Check errors** - Review `collection-errors.log` for missing data

### Example Workflows

#### Troubleshooting Pod Failures
```bash
# Collect full diagnostics
./network-operator-sosreport.sh --verbose

# Check the summary
tar -xzf network-operator-sosreport-*.tar.gz
cat network-operator-sosreport-*/diagnostic-summary.txt

# Look at specific component logs
cat network-operator-sosreport-*/operator/components/ofed-driver/pods/*.log
```

#### Quick Health Check
```bash
# Fast collection without diagnostics
./network-operator-sosreport.sh --skip-diagnostics --log-lines 1000

# Extract and check summary
tar -xzf network-operator-sosreport-*.tar.gz
less network-operator-sosreport-*/diagnostic-summary.txt
```

#### Preparing for Support Case
```bash
# Comprehensive collection with verbose output
./network-operator-sosreport.sh --verbose --log-lines 10000

# Verify the archive
sha256sum -c network-operator-sosreport-*.tar.gz.sha256

# Upload to support case
# (archive is ready to share)
```
