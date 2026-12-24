// Package metrics keeps the numbers that Prometheus reads from GET /metrics.
//
// Every label has a small, fixed set of values: never a path, a name, a title or an IP.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics are the metrics of one server.
type Metrics struct {
	registry      *prometheus.Registry
	requests      *prometheus.CounterVec
	durations     *prometheus.HistogramVec
	imports       *prometheus.CounterVec
	storageErrors *prometheus.CounterVec
	loginFailures *prometheus.CounterVec
	lastScan      *prometheus.GaugeVec // without labels: a vec has no value until it is set
}

// New returns the metrics of a server with this version and commit.
func New(version, commit string) *Metrics {
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
	}
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: counter("museion_http_requests_total", "Requests answered.", "route", "method", "code"),
		durations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "museion_http_request_duration_seconds", Help: "Time to answer a request, sending the body included.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 60, 600},
		}, []string{"route", "method"}),
		imports:       counter("museion_imports_total", "Files that were uploaded or found by a scan.", "source", "result"),
		storageErrors: counter("museion_storage_errors_total", "Failed operations of a storage backend.", "backend", "operation"),
		loginFailures: counter("museion_login_failures_total", "Failed logins.", "reason"),
		lastScan: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "museion_last_scan_timestamp_seconds", Help: "When the last complete folder scan ended.",
		}, nil),
	}
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "museion_build_info", Help: "Always 1; the labels say which build runs.",
	}, []string{"version", "commit"})
	build.WithLabelValues(version, commit).Set(1)
	m.registry.MustRegister(m.requests, m.durations, m.imports, m.storageErrors, m.loginFailures, m.lastScan, build,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Handler answers GET /metrics.
func (m *Metrics) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{}))
	return mux
}

// Request counts a request. It is an accesslog.Observer.
func (m *Metrics) Request(route, method string, status int, took time.Duration) {
	m.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	m.durations.WithLabelValues(route, method).Observe(took.Seconds())
}

// Import counts a file, by where it came from and what happened to it.
func (m *Metrics) Import(source, result string) { m.imports.WithLabelValues(source, result).Inc() }

// ScanDone records that a scan has just ended.
func (m *Metrics) ScanDone() { m.lastScan.WithLabelValues().SetToCurrentTime() }

// LoginFailure counts a failed login.
func (m *Metrics) LoginFailure(reason string) { m.loginFailures.WithLabelValues(reason).Inc() }

// StorageError counts a failed operation. It is a storage.ErrorObserver.
func (m *Metrics) StorageError(backend, operation string) {
	m.storageErrors.WithLabelValues(backend, operation).Inc()
}

// ExpectStorage starts the count of each operation at 0. Without it, a first error makes
// a new series, which Prometheus does not see as an increase.
func (m *Metrics) ExpectStorage(backends, operations []string) {
	for _, backend := range backends {
		for _, operation := range operations {
			m.storageErrors.WithLabelValues(backend, operation)
		}
	}
}

// readTimeout is for what is read when Prometheus asks, which happens side by side. It is
// less than the 10 seconds Prometheus waits for an answer.
const readTimeout = 5 * time.Second

// Sizes adds the space on the disk of dir, and the size of the library as told by
// libraryBytes. Both are read when Prometheus asks.
func (m *Metrics) Sizes(dir string, libraryBytes func(context.Context) (int64, error), log *slog.Logger) {
	gauge := func(name, help string) *prometheus.Desc { return prometheus.NewDesc(name, help, nil, nil) }
	m.registry.MustRegister(&sizes{
		dir: dir, libraryBytes: libraryBytes, log: log,
		free:    gauge("museion_disk_free_bytes", "Space left on the disk of DATA_DIR."),
		total:   gauge("museion_disk_size_bytes", "Size of the disk of DATA_DIR."),
		library: gauge("museion_library_bytes", "Size of all book files, on every backend."),
	})
}

type sizes struct {
	dir                  string
	libraryBytes         func(context.Context) (int64, error)
	log                  *slog.Logger
	free, total, library *prometheus.Desc
}

func (s *sizes) Describe(ch chan<- *prometheus.Desc) {
	ch <- s.free
	ch <- s.total
	ch <- s.library
}

// Collect leaves out what it cannot read, so the other metrics still get through.
func (s *sizes) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	if n, err := s.libraryBytes(ctx); err != nil {
		s.log.WarnContext(ctx, "could not read the size of the library", "err", err)
	} else {
		ch <- prometheus.MustNewConstMetric(s.library, prometheus.GaugeValue, float64(n))
	}
	if free, total, ok := diskSpace(s.dir); ok {
		ch <- prometheus.MustNewConstMetric(s.free, prometheus.GaugeValue, free)
		ch <- prometheus.MustNewConstMetric(s.total, prometheus.GaugeValue, total)
	}
}

// CoverJobs adds the number of cover jobs by state, and for how long the oldest one has been
// due, as told by read. It is read when Prometheus asks.
func (m *Metrics) CoverJobs(read func(ctx context.Context, now time.Time) (states map[string]int64, oldestDue time.Duration, err error), log *slog.Logger) {
	m.registry.MustRegister(&coverJobs{
		read: read, log: log,
		jobs:   prometheus.NewDesc("museion_cover_jobs", "Covers that are not made yet.", []string{"state"}, nil),
		oldest: prometheus.NewDesc("museion_cover_oldest_due_seconds", "How long the oldest due cover job has been due; 0 if none is.", nil, nil),
	})
}

type coverJobs struct {
	read         func(context.Context, time.Time) (map[string]int64, time.Duration, error)
	log          *slog.Logger
	jobs, oldest *prometheus.Desc
}

func (c *coverJobs) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.jobs
	ch <- c.oldest
}

// Collect leaves out what it cannot read, like the one of sizes.
func (c *coverJobs) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	states, oldestDue, err := c.read(ctx, time.Now())
	if err != nil {
		c.log.WarnContext(ctx, "could not read the cover jobs", "err", err)
		return
	}
	for state, n := range states {
		ch <- prometheus.MustNewConstMetric(c.jobs, prometheus.GaugeValue, float64(n), state)
	}
	ch <- prometheus.MustNewConstMetric(c.oldest, prometheus.GaugeValue, oldestDue.Seconds())
}
