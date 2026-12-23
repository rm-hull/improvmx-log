package metrics

import (
	"time"

	"github.com/cockroachdb/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

type Metrics struct {
	syncRuns       *prometheus.CounterVec
	syncDuration   prometheus.Histogram
	lastSuccess    *prometheus.GaugeVec
	logsInserted   *prometheus.CounterVec
	eventsInserted *prometheus.CounterVec
	domainErrors   *prometheus.CounterVec
	apiRequests    *prometheus.CounterVec
}

func New(registry *prometheus.Registry) (*Metrics, error) {
	if registry == nil {
		return nil, errors.New("metrics registry is nil")
	}
	metrics := &Metrics{
		syncRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "improvmx",
			Name:      "sync_runs_total",
			Help:      "Total number of sync runs by result.",
		}, []string{"result"}),
		syncDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: "improvmx",
			Name:      "sync_duration_seconds",
			Help:      "Duration of sync runs in seconds.",
			Buckets:   prometheus.DefBuckets,
		}),
		lastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "improvmx",
			Name:      "sync_last_success_timestamp_seconds",
			Help:      "Unix timestamp of the last successful sync by domain.",
		}, []string{"domain"}),
		logsInserted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "improvmx",
			Name:      "logs_inserted_total",
			Help:      "Total number of logs inserted by domain.",
		}, []string{"domain"}),
		eventsInserted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "improvmx",
			Name:      "events_inserted_total",
			Help:      "Total number of events inserted by domain.",
		}, []string{"domain"}),
		domainErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "improvmx",
			Name:      "domain_sync_errors_total",
			Help:      "Total number of sync errors by domain.",
		}, []string{"domain"}),
		apiRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "improvmx",
			Name:      "api_requests_total",
			Help:      "Total number of ImprovMX API request attempts by response code.",
		}, []string{"code"}),
	}
	collectors := []prometheus.Collector{
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		metrics.syncRuns,
		metrics.syncDuration,
		metrics.lastSuccess,
		metrics.logsInserted,
		metrics.eventsInserted,
		metrics.domainErrors,
		metrics.apiRequests,
	}
	for _, collector := range collectors {
		if err := registry.Register(collector); err != nil {
			return nil, errors.Wrap(err, "register prometheus collector")
		}
	}
	metrics.syncRuns.WithLabelValues("success").Add(0)
	metrics.syncRuns.WithLabelValues("error").Add(0)
	metrics.apiRequests.WithLabelValues("unknown").Add(0)
	return metrics, nil
}

func (m *Metrics) InitializeDomain(domain string, lastFetched *time.Time) {
	value := float64(0)
	if lastFetched != nil {
		value = float64(lastFetched.Unix())
	}
	m.lastSuccess.WithLabelValues(domain).Set(value)
	m.logsInserted.WithLabelValues(domain).Add(0)
	m.eventsInserted.WithLabelValues(domain).Add(0)
	m.domainErrors.WithLabelValues(domain).Add(0)
}

func (m *Metrics) APIRequest(code string) {
	m.apiRequests.WithLabelValues(code).Inc()
}

func (m *Metrics) SyncRun(duration time.Duration, err error) {
	result := "success"
	if err != nil {
		result = "error"
	}
	m.syncRuns.WithLabelValues(result).Inc()
	m.syncDuration.Observe(duration.Seconds())
}

func (m *Metrics) DomainSync(domain string, started time.Time, logs, events int64, err error) {
	m.logsInserted.WithLabelValues(domain).Add(float64(logs))
	m.eventsInserted.WithLabelValues(domain).Add(float64(events))
	if err != nil {
		m.domainErrors.WithLabelValues(domain).Inc()
		return
	}
	m.lastSuccess.WithLabelValues(domain).Set(float64(started.Unix()))
}
