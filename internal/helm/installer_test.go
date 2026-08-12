package helm

import (
	"path/filepath"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

// TestSampleChartLoadsAndRenders exercises the deploy/charts/sample chart
// referenced by config/samples/serviceproject.yaml through the same
// loader/engine machinery the controller uses at runtime, without requiring
// a Kubernetes cluster. It catches YAML/template mistakes in the sample
// chart at `go test` time instead of first-deploy time.
func TestSampleChartLoadsAndRenders(t *testing.T) {
	chartPath := filepath.Join("..", "..", "deploy", "charts", "sample")

	ch, err := loader.Load(chartPath)
	if err != nil {
		t.Fatalf("loader.Load(%q) error = %v", chartPath, err)
	}

	if err := ch.Validate(); err != nil {
		t.Fatalf("chart.Validate() error = %v", err)
	}

	values, err := chartutil.CoalesceValues(ch, map[string]interface{}{})
	if err != nil {
		t.Fatalf("CoalesceValues() error = %v", err)
	}

	renderValues, err := chartutil.ToRenderValues(ch, values, chartutil.ReleaseOptions{
		Name:      "sample-release",
		Namespace: "team-a",
	}, nil)
	if err != nil {
		t.Fatalf("ToRenderValues() error = %v", err)
	}

	out, err := engine.Render(ch, renderValues)
	if err != nil {
		t.Fatalf("engine.Render() error = %v", err)
	}

	wantKeys := []string{
		"sample/templates/deployment.yaml",
		"sample/templates/service.yaml",
	}
	for _, k := range wantKeys {
		if rendered, ok := out[k]; !ok || rendered == "" {
			t.Errorf("expected non-empty rendered output for %q, got ok=%v", k, ok)
		}
	}
}
