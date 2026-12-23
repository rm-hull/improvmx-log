package metrics_test

import (
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/rm-hull/improvmx-log/internal/metrics"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsExposeServiceAndRuntimeMeasurements(t *testing.T) {
	registry := prometheus.NewRegistry()
	serviceMetrics, err := metrics.New(registry)
	require.NoError(t, err)

	completedAt := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	serviceMetrics.InitializeDomain("example.com", &completedAt)
	serviceMetrics.InitializeDomain("new.example", nil)
	serviceMetrics.APIRequest("200")
	serviceMetrics.SyncRun(2*time.Second, nil)
	serviceMetrics.DomainSync("example.com", completedAt, 2, 3, nil)
	serviceMetrics.SyncRun(time.Second, errors.New("sync failed"))
	serviceMetrics.DomainSync("broken.example", completedAt, 1, 1, errors.New("sync failed"))

	families, err := registry.Gather()
	require.NoError(t, err)
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, family := range families {
		byName[family.GetName()] = family
	}

	for _, name := range []string{
		"improvmx_sync_runs_total",
		"improvmx_sync_duration_seconds",
		"improvmx_sync_last_success_timestamp_seconds",
		"improvmx_logs_inserted_total",
		"improvmx_events_inserted_total",
		"improvmx_domain_sync_errors_total",
		"improvmx_api_requests_total",
		"go_goroutines",
		"process_cpu_seconds_total",
	} {
		assert.Contains(t, byName, name)
	}
	assert.Equal(t, float64(1), counterValue(t, byName["improvmx_sync_runs_total"], "result", "success"))
	assert.Equal(t, float64(1), counterValue(t, byName["improvmx_sync_runs_total"], "result", "error"))
	assert.Equal(t, uint64(2), byName["improvmx_sync_duration_seconds"].Metric[0].GetHistogram().GetSampleCount())
	assert.Equal(t, float64(completedAt.Unix()), gaugeValue(t, byName["improvmx_sync_last_success_timestamp_seconds"], "domain", "example.com"))
	assert.Zero(t, gaugeValue(t, byName["improvmx_sync_last_success_timestamp_seconds"], "domain", "new.example"))
	assert.Equal(t, float64(2), counterValue(t, byName["improvmx_logs_inserted_total"], "domain", "example.com"))
	assert.Equal(t, float64(3), counterValue(t, byName["improvmx_events_inserted_total"], "domain", "example.com"))
	assert.Equal(t, float64(1), counterValue(t, byName["improvmx_domain_sync_errors_total"], "domain", "broken.example"))
	assert.Equal(t, float64(1), counterValue(t, byName["improvmx_api_requests_total"], "code", "200"))
}

func counterValue(t *testing.T, family *dto.MetricFamily, labelName, labelValue string) float64 {
	t.Helper()
	for _, metric := range family.GetMetric() {
		if hasLabel(metric, labelName, labelValue) {
			return metric.GetCounter().GetValue()
		}
	}
	require.Fail(t, "metric label not found", "%s=%s", labelName, labelValue)
	return 0
}

func gaugeValue(t *testing.T, family *dto.MetricFamily, labelName, labelValue string) float64 {
	t.Helper()
	for _, metric := range family.GetMetric() {
		if hasLabel(metric, labelName, labelValue) {
			return metric.GetGauge().GetValue()
		}
	}
	require.Fail(t, "metric label not found", "%s=%s", labelName, labelValue)
	return 0
}

func hasLabel(metric *dto.Metric, name, value string) bool {
	for _, label := range metric.GetLabel() {
		if label.GetName() == name && label.GetValue() == value {
			return true
		}
	}
	return false
}
