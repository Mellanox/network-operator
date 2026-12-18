/*
Copyright 2021.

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

// Package main performs setup and runs the controller manager.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/NVIDIA/k8s-operator-libs/pkg/upgrade"
	netattdefv1 "github.com/k8snetworkplumbingwg/network-attachment-definition-client/pkg/apis/k8s.cni.cncf.io/v1"
	"github.com/k8snetworkplumbingwg/sriov-network-operator/pkg/orchestrator"
	osconfigv1 "github.com/openshift/api/config/v1"
	imagev1 "github.com/openshift/api/image/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	maintenancev1alpha1 "github.com/Mellanox/maintenance-operator/api/v1alpha1"
	sriovnetworkv1 "github.com/k8snetworkplumbingwg/sriov-network-operator/api/v1"
	consts "github.com/k8snetworkplumbingwg/sriov-network-operator/pkg/consts"
	mcfgv1 "github.com/openshift/api/machineconfiguration/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	dmsv1alpha1 "github.com/Mellanox/network-operator/api/dms/v1alpha1"
	mellanoxcomv1alpha1 "github.com/Mellanox/network-operator/api/v1alpha1"
	"github.com/Mellanox/network-operator/api/v1alpha1/validator"
	"github.com/Mellanox/network-operator/controllers"
	"github.com/Mellanox/network-operator/pkg/clustertype"
	"github.com/Mellanox/network-operator/pkg/coverage"
	"github.com/Mellanox/network-operator/pkg/docadriverimages"
	"github.com/Mellanox/network-operator/pkg/drain"
	"github.com/Mellanox/network-operator/pkg/migrate"
	"github.com/Mellanox/network-operator/pkg/staticconfig"
	"github.com/Mellanox/network-operator/version"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(apiextensionsv1.AddToScheme(scheme))

	utilruntime.Must(mellanoxcomv1alpha1.AddToScheme(scheme))
	utilruntime.Must(dmsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(netattdefv1.AddToScheme(scheme))
	utilruntime.Must(osconfigv1.AddToScheme(scheme))
	utilruntime.Must(imagev1.AddToScheme(scheme))
	utilruntime.Must(maintenancev1alpha1.AddToScheme(scheme))
	utilruntime.Must(sriovnetworkv1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

func setupWebhookControllers(mgr ctrl.Manager) error {
	if os.Getenv("SKIP_VALIDATIONS") == "true" {
		setupLog.Info("disabling admission controller validations")
		validator.DisableValidations()
	}
	if err := validator.SetupHostDeviceNetworkWebhookWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create webhook", "webhook", "HostDeviceNetwork")
		return err
	}
	if err := validator.SetupNicClusterPolicyWebhookWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create webhook", "webhook", "NicClusterPolicy")
		return err
	}
	if err := validator.SetupNicNodePolicyWebhookWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create webhook", "webhook", "NicNodePolicy")
		return err
	}
	return nil
}

func setupCRDControllers(ctx context.Context, c client.Client, mgr ctrl.Manager, migrationChan chan struct{}) error {
	ctrLog := setupLog.WithName("controller")
	clusterTypeProvider, err := clustertype.NewProvider(ctx, c)
	if err != nil {
		setupLog.Error(err, "unable to create cluster type provider")
		return err
	}

	cniBinDir := os.Getenv("CNI_BIN_DIR")
	cniNetworkDir := os.Getenv("CNI_NETWORK_DIR")
	kubeletRootDir := os.Getenv("KUBELET_ROOT_DIR")
	staticInfoProvider := staticconfig.NewProvider(staticconfig.StaticConfig{
		CniBinDirectory:     cniBinDir,
		CniNetworkDirectory: cniNetworkDir,
		KubeletRootDir:      kubeletRootDir,
	})

	docaImagesProvider := docadriverimages.NewProvider(ctx, c)

	if err := (&controllers.NicClusterPolicyReconciler{
		Client:                   mgr.GetClient(),
		Scheme:                   mgr.GetScheme(),
		ClusterTypeProvider:      clusterTypeProvider, // we want to cache information about the cluster type
		StaticConfigProvider:     staticInfoProvider,
		MigrationCh:              migrationChan,
		DocaDriverImagesProvider: docaImagesProvider,
	}).SetupWithManager(mgr, ctrLog.WithName("NicClusterPolicy")); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NicClusterPolicy")
		return err
	}
	if err := (&controllers.NicNodePolicyReconciler{
		Client:                   mgr.GetClient(),
		Scheme:                   mgr.GetScheme(),
		ClusterTypeProvider:      clusterTypeProvider,
		StaticConfigProvider:     staticInfoProvider,
		DocaDriverImagesProvider: docaImagesProvider,
	}).SetupWithManager(mgr, ctrLog.WithName("NicNodePolicy")); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "NicNodePolicy")
		return err
	}
	if err := (&controllers.MacvlanNetworkReconciler{
		Client:      mgr.GetClient(),
		Scheme:      mgr.GetScheme(),
		MigrationCh: migrationChan,
	}).SetupWithManager(mgr, ctrLog.WithName("MacVlanNetwork")); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "MacvlanNetwork")
		return err
	}
	if err := (&controllers.HostDeviceNetworkReconciler{
		Client:      mgr.GetClient(),
		Scheme:      mgr.GetScheme(),
		MigrationCh: migrationChan,
	}).SetupWithManager(mgr, ctrLog.WithName("HostDeviceNetwork")); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "HostDeviceNetwork")
		return err
	}
	if err := (&controllers.IPoIBNetworkReconciler{
		Client:      mgr.GetClient(),
		Scheme:      mgr.GetScheme(),
		MigrationCh: migrationChan,
	}).SetupWithManager(mgr, ctrLog.WithName("IPoIBNetwork")); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "IPoIBNetwork")
		return err
	}
	if err := (&controllers.DMSPlanParamsReconciler{
		Client:   mgr.GetClient(),
		Recorder: mgr.GetEventRecorder("dmsplanparams-controller"),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DMSPlanParams")
		return err
	}
	return nil
}

const (
	// leaseDurationMargin is how far the lease duration is kept above the renew deadline. Leader
	// election refuses to start unless the former exceeds the latter, so deriving one from the other
	// leaves no way to configure a combination that fails at startup.
	leaseDurationMargin = 5 * time.Second
	// minRenewDeadline is the shortest renew deadline leader election accepts, rounded up from the
	// 2.4s it actually requires: the deadline has to exceed the retry period, 2s by default, scaled
	// by a jitter factor of 1.2. Neither of those is read from the library, since the retry period
	// default is unexported, so this is a fixed bound rather than a derived one.
	//
	// A smaller deadline is rejected when the elector is built, which happens after the manager has
	// started, so it is checked up front instead of turning into the CrashLoopBackOff that
	// configuring a renew deadline is meant to prevent.
	minRenewDeadline = 3 * time.Second
)

// managerConfig is the manager configuration given on the command line.
type managerConfig struct {
	metricsAddr          string
	probeAddr            string
	enableLeaderElection bool
	renewDeadline        time.Duration
}

// parseFlags registers the command line flags, the logging ones included, and parses them. The zap
// options are returned alongside the configuration because the logger they describe can only be
// installed once the flags they are bound to have been parsed.
func parseFlags() (managerConfig, zap.Options) {
	var cfg managerConfig

	flag.StringVar(&cfg.metricsAddr, "metrics-bind-address", ":8080", "The address the metric endpoint binds to.")
	flag.StringVar(&cfg.probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&cfg.enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.DurationVar(&cfg.renewDeadline, "leader-lease-renew-deadline", 0,
		"Set the leader lease renew deadline duration (e.g. \"60s\") of the controller manager. "+
			"Only enabled when the --leader-elect flag is set. "+
			"If undefined, the renew deadline defaults to the controller-runtime manager's default RenewDeadline. "+
			"By setting this option, the LeaseDuration is also set as RenewDeadline + 5s. "+
			"Must be at least 3s.")

	zapOpts := zap.Options{
		Development: true,
	}
	zapOpts.BindFlags(flag.CommandLine)
	flag.Parse()

	return cfg, zapOpts
}

// managerOptions builds the controller manager options. A zero renew deadline leaves the lease
// durations unset, which keeps the controller-runtime defaults of a 10s renew deadline and a 15s
// lease duration.
func managerOptions(cfg managerConfig) (ctrl.Options, error) {
	opts := ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: cfg.metricsAddr},
		HealthProbeBindAddress: cfg.probeAddr,
		LeaderElection:         cfg.enableLeaderElection,
		LeaderElectionID:       "12620820.mellanox.com",
		// No controller watches Pods; they are only listed by label to find which
		// nodes still run an OFED or nic-configuration daemon pod. A List through
		// the cached client would lazily start a cluster-wide Pod informer and
		// apply the label selector client-side, caching every Pod in the cluster
		// so the operator's memory scales with total Pod count rather than with
		// the handful of pods it cares about. Uncached, the selector is applied
		// server-side and only the matching pods are transferred.
		Client: client.Options{
			Cache: &client.CacheOptions{
				DisableFor: []client.Object{&corev1.Pod{}},
			},
		},
	}

	if cfg.enableLeaderElection && cfg.renewDeadline != 0 {
		if cfg.renewDeadline < minRenewDeadline {
			return ctrl.Options{}, fmt.Errorf(
				"leader lease renew deadline %s is below the minimum of %s: leader election requires it to "+
					"exceed the retry period scaled by its jitter factor", cfg.renewDeadline, minRenewDeadline)
		}

		leaseDuration := cfg.renewDeadline + leaseDurationMargin

		opts.RenewDeadline = &cfg.renewDeadline
		opts.LeaseDuration = &leaseDuration
	}

	return opts, nil
}

func main() {
	cfg, zapOpts := parseFlags()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&zapOpts)))

	coverage.SetupSignalHandler()

	stopCtx := ctrl.SetupSignalHandler()

	mgrOpts, err := managerOptions(cfg)
	if err != nil {
		setupLog.Error(err, "invalid manager options")
		os.Exit(1)
	}

	clientConf := ctrl.GetConfigOrDie()

	mgr, err := ctrl.NewManager(clientConf, mgrOpts)
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	directClient, err := client.New(clientConf,
		client.Options{Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper()})
	if err != nil {
		setupLog.Error(err, "failed to create direct client")
		os.Exit(1)
	}

	migrationCompletionChan := make(chan struct{})
	m := migrate.Migrator{
		K8sClient:      directClient,
		MigrationCh:    migrationCompletionChan,
		LeaderElection: cfg.enableLeaderElection,
		Logger:         ctrl.Log.WithName("Migrator"),
	}
	err = mgr.Add(&m)
	if err != nil {
		setupLog.Error(err, "failed to add Migrator to the Manager")
		os.Exit(1)
	}

	err = setupCRDControllers(stopCtx, directClient, mgr, migrationCompletionChan)
	if err != nil {
		os.Exit(1)
	}

	err = setupUpgradeController(mgr, migrationCompletionChan)
	if err != nil {
		os.Exit(1)
	}

	err = setupDrainController(stopCtx, mgr, migrationCompletionChan)
	if err != nil {
		os.Exit(1)
	}

	if os.Getenv("ENABLE_WEBHOOKS") == "true" {
		if err := setupWebhookControllers(mgr); err != nil {
			os.Exit(1)
		}
	}

	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("health", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("check", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager", "version", version.Version, "commit", version.Commit, "buildDate", version.Date)
	if err := mgr.Start(stopCtx); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

func setupUpgradeController(mgr ctrl.Manager, migrationChan chan struct{}) error {
	upgrade.SetDriverName("ofed")

	upgradeLogger := ctrl.Log.WithName("controllers").WithName("Upgrade")
	MaintenanceOPEvictionRDMA := upgrade.MaintenanceOPEvictionRDMA
	requestorOpts := upgrade.GetRequestorOptsFromEnvs()
	requestorOpts.MaintenanceOPPodEvictionFilter = []maintenancev1alpha1.PodEvictionFiterEntry{
		{ByResourceNameRegex: &MaintenanceOPEvictionRDMA}}
	clusterUpdateStateManager, err := upgrade.NewClusterUpgradeStateManager(
		upgradeLogger.WithName("clusterUpgradeManager"),
		config.GetConfigOrDie(),
		nil,
		upgrade.StateOptions{Requestor: requestorOpts})
	if err != nil {
		setupLog.Error(err, "unable to create new ClusterUpdateStateManager", "controller", "Upgrade")
		return err
	}
	if err = (&controllers.UpgradeReconciler{
		Client:       mgr.GetClient(),
		Scheme:       mgr.GetScheme(),
		StateManager: clusterUpdateStateManager,
		MigrationCh:  migrationChan,
	}).SetupWithManager(setupLog, mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Upgrade")
		return err
	}
	return nil
}

func setupDrainController(ctx context.Context, mgr ctrl.Manager, migrationChan chan struct{}) error {
	requestorOpts := drain.GetRequestorOptsFromEnvs()
	if !requestorOpts.UseMaintenanceOperator {
		return nil
	}
	restConfig := ctrl.GetConfigOrDie()
	// we need a client that doesn't use the local cache for the objects
	drainKClient, err := client.New(restConfig, client.Options{
		Scheme: scheme,
		Cache: &client.CacheOptions{
			DisableFor: []client.Object{
				&sriovnetworkv1.SriovNetworkNodeState{},
				&corev1.Node{},
				&mcfgv1.MachineConfigPool{},
			},
		},
	})
	if err != nil {
		setupLog.Error(err, "unable to create drain kubernetes client")
		return err
	}
	clusterTypeProvider, err := clustertype.NewProvider(ctx, drainKClient)
	if err != nil {
		setupLog.Error(err, "unable to create cluster type provider")
		return err
	}
	clusterType := consts.ClusterTypeKubernetes
	if clusterTypeProvider.IsOpenshift() {
		clusterType = consts.ClusterTypeOpenshift
	}
	orch, err := orchestrator.New(clusterType)
	if err != nil {
		setupLog.Error(err, "unable to create platforms helper")
		return err
	}
	drainController, err := controllers.NewDrainReconcileController(
		drainKClient,
		restConfig,
		mgr.GetScheme(),
		mgr.GetEventRecorderFor("SR-IOV operator"), //nolint:staticcheck // TODO: migrate to new events.EventRecorder API
		orch,
		migrationChan,
		mgr.GetLogger().WithValues("Function", "Drain"))
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DrainReconcile")
		return err
	}

	if err = drainController.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to setup controller with manager", "controller", "DrainReconcile")
		return err
	}

	return nil
}
