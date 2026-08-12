// Package helm wraps the helm.sh/helm/v3 SDK so the controller can install
// and upgrade a chart into a namespace without shelling out to the helm
// binary.
package helm

import (
	"context"
	"errors"
	"fmt"
	"log"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// Interface is the subset of Helm operations the controller depends on. It
// exists so unit tests can substitute a fake implementation instead of
// talking to a real cluster.
type Interface interface {
	// EnsureRelease installs releaseName if it does not exist, or upgrades it
	// otherwise. It returns the resulting release revision number.
	EnsureRelease(ctx context.Context, releaseName, namespace, chartRef string, values map[string]interface{}) (int, error)

	// Uninstall removes releaseName from namespace. It is a no-op (returns
	// nil) if the release does not exist.
	Uninstall(ctx context.Context, releaseName, namespace string) error
}

// Installer is the production Interface implementation, backed by an
// in-cluster or supplied *rest.Config.
type Installer struct {
	cfg *rest.Config
}

// New returns an Installer that talks to the cluster described by cfg.
func New(cfg *rest.Config) *Installer {
	return &Installer{cfg: cfg}
}

var _ Interface = (*Installer)(nil)

// restClientGetter adapts a *rest.Config into the genericclioptions
// RESTClientGetter interface that the Helm action package requires, without
// depending on kubeconfig files (important for in-cluster operation).
type restClientGetter struct {
	cfg       *rest.Config
	namespace string
}

func (g *restClientGetter) ToRESTConfig() (*rest.Config, error) {
	return g.cfg, nil
}

func (g *restClientGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	dc, err := discovery.NewDiscoveryClientForConfig(g.cfg)
	if err != nil {
		return nil, err
	}
	return memory.NewMemCacheClient(dc), nil
}

func (g *restClientGetter) ToRESTMapper() (meta.RESTMapper, error) {
	dc, err := g.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}
	return restmapper.NewDeferredDiscoveryRESTMapper(dc), nil
}

func (g *restClientGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	overrides := &clientcmd.ConfigOverrides{Context: clientcmdapi.Context{Namespace: g.namespace}}
	return clientcmd.NewNonInteractiveClientConfig(*clientcmdapi.NewConfig(), "", overrides, nil)
}

func (i *Installer) configuration(namespace string) (*action.Configuration, error) {
	cfg := new(action.Configuration)
	getter := &restClientGetter{cfg: i.cfg, namespace: namespace}
	logf := func(format string, v ...interface{}) { log.Printf("[helm] "+format, v...) }
	if err := cfg.Init(getter, namespace, "secrets", logf); err != nil {
		return nil, fmt.Errorf("initializing helm action configuration: %w", err)
	}
	return cfg, nil
}

func loadChart(chartRef string) (*chart.Chart, error) {
	// chartRef is expected to be a local path for the sample chart use case.
	// Repository-resolved charts would be downloaded first via a
	// downloader.ChartDownloader keyed off HelmSpec.Repo/Version; that step
	// is intentionally kept out of the hot Reconcile path and can be added
	// alongside a pull cache without changing this function's contract.
	c, err := loader.Load(chartRef)
	if err != nil {
		return nil, fmt.Errorf("loading chart %q: %w", chartRef, err)
	}
	return c, nil
}

// EnsureRelease implements Interface.
func (i *Installer) EnsureRelease(ctx context.Context, releaseName, namespace, chartRef string, values map[string]interface{}) (int, error) {
	cfg, err := i.configuration(namespace)
	if err != nil {
		return 0, err
	}

	ch, err := loadChart(chartRef)
	if err != nil {
		return 0, err
	}

	if values == nil {
		values = map[string]interface{}{}
	}

	hist := action.NewHistory(cfg)
	hist.Max = 1
	_, err = hist.Run(releaseName)
	switch {
	case errors.Is(err, driver.ErrReleaseNotFound):
		install := action.NewInstall(cfg)
		install.ReleaseName = releaseName
		install.Namespace = namespace
		install.CreateNamespace = false
		rel, err := install.RunWithContext(ctx, ch, values)
		if err != nil {
			return 0, fmt.Errorf("installing release %q: %w", releaseName, err)
		}
		return releaseVersion(rel), nil
	case err != nil:
		return 0, fmt.Errorf("checking history for release %q: %w", releaseName, err)
	default:
		upgrade := action.NewUpgrade(cfg)
		upgrade.Namespace = namespace
		rel, err := upgrade.RunWithContext(ctx, releaseName, ch, values)
		if err != nil {
			return 0, fmt.Errorf("upgrading release %q: %w", releaseName, err)
		}
		return releaseVersion(rel), nil
	}
}

// Uninstall implements Interface.
func (i *Installer) Uninstall(ctx context.Context, releaseName, namespace string) error {
	cfg, err := i.configuration(namespace)
	if err != nil {
		return err
	}

	uninstall := action.NewUninstall(cfg)
	_, err = uninstall.Run(releaseName)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("uninstalling release %q: %w", releaseName, err)
	}
	return nil
}

func releaseVersion(rel *release.Release) int {
	if rel == nil {
		return 0
	}
	return rel.Version
}

// Settings returns Helm CLI environment settings, exposed for callers (e.g.
// main.go) that want to honor HELM_* environment variables when resolving
// chart repositories in the future.
func Settings() *cli.EnvSettings {
	return cli.New()
}

// ValuesFromRaw is a small helper retained for callers that only have access
// to a chartutil.Values-shaped map; it exists to keep the dependency import
// centralized in this package.
func ValuesFromRaw(raw map[string]interface{}) (chartutil.Values, error) {
	return chartutil.Values(raw), nil
}
