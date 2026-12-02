package helm

import (
	"io"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

func TestSensorScraperFirstInstallDefault(t *testing.T) {
	const scraperPath = "agent.sensor.receivers.metricsscraper.enabled"
	const releaseName = "groundcover"
	for _, tc := range []struct {
		name          string
		values        string
		legacyRelease bool
		wantEnabled   bool
		wantSaved     bool
	}{
		{name: "first install and subsequent upgrade", wantEnabled: true, wantSaved: true},
		{name: "upgrade of an existing release", legacyRelease: true},
		{name: "explicit opt out", values: "agent: {sensor: {receivers: {metricsscraper: {enabled: false}}}}", wantSaved: true},
		{name: "deprecated opt out", values: "agent: {sensor: {metricIngestor: {scraperEnabled: false}}}"},
		{name: "custom-metrics selected", values: "custom-metrics: {enabled: true, extraScrapeConfigs: [{job_name: extra}]}"},
		{name: "agent disabled", values: "global: {agent: {enabled: false}}"},
		{name: "collection disabled", values: "agent: {sensor: {collectionEnabled: false}}"},
		{name: "standalone", values: "isk8s: false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := cli.New()
			settings.SetNamespace("groundcover")
			client := &Client{
				settings: settings,
				cfg: &action.Configuration{
					KubeClient:   &fake.PrintingKubeClient{Out: io.Discard},
					Releases:     storage.Init(driver.NewMemory()),
					Capabilities: chartutil.DefaultCapabilities,
					Log:          t.Logf,
				},
			}
			defaults, err := chartutil.ReadValues([]byte(`
isk8s: true
global: {agent: {enabled: true}}
agent: {sensor: {collectionEnabled: true, receivers: {metricsscraper: {enabled: false}}}}
custom-metrics: {enabled: false}
`))
			require.NoError(t, err)
			chart := &Chart{Chart: &chart.Chart{
				Metadata: &chart.Metadata{APIVersion: "v2", Name: releaseName, Version: "1.0.0"},
				Values:   defaults,
				Templates: []*chart.File{{Name: "templates/sensor.yaml", Data: []byte(`
apiVersion: v1
kind: ConfigMap
metadata:
  name: sensor
data:
  metricsscraper: {{ .Values.agent.sensor.receivers.metricsscraper.enabled | quote }}
`)}},
			}}
			values, err := chartutil.ReadValues([]byte(tc.values))
			require.NoError(t, err)

			if tc.legacyRelease {
				install := action.NewInstall(client.cfg)
				install.ReleaseName = releaseName
				install.Namespace = settings.Namespace()
				_, err := install.RunWithContext(t.Context(), chart.Chart, values)
				require.NoError(t, err)
			}

			_, err = client.Upgrade(t.Context(), releaseName, chart, values)
			require.NoError(t, err)
			saved, exists, err := client.IsReleaseInstalled(releaseName)
			require.NoError(t, err)
			require.True(t, exists)

			assertScraper := func(release *Release) {
				t.Helper()
				value, err := chartutil.Values(release.Config).PathValue(scraperPath)
				if tc.wantSaved {
					require.NoError(t, err)
					require.Equal(t, tc.wantEnabled, value)
				} else {
					require.ErrorAs(t, err, new(chartutil.ErrNoValue))
				}
				require.Contains(t, release.Manifest, "metricsscraper: "+strconv.Quote(strconv.FormatBool(tc.wantEnabled)))
			}
			assertScraper(saved)
			if !tc.wantEnabled {
				require.Equal(t, values.AsMap(), saved.Config)
			}
			upgraded, err := client.Upgrade(t.Context(), releaseName, chart, saved.Config)
			require.NoError(t, err)
			require.Equal(t, saved.Release.Version+1, upgraded.Release.Version)
			assertScraper(upgraded)
		})
	}
}
