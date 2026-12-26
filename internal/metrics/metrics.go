// Package metrics exposes the indexer's state in the Prometheus text format.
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

	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

// scrapeTimeout bounds the database reads of one scrape.
const scrapeTimeout = 5 * time.Second

// Source is what a scrape reads from the database.
type Source interface {
	Health(ctx context.Context) (store.Health, error)
	EventCounts(ctx context.Context) (map[string]int64, error)
}

// Metrics owns its registry, so nothing is registered globally or twice.
type Metrics struct {
	reg       *prometheus.Registry
	rpcErrors *prometheus.CounterVec
	latency   *prometheus.HistogramVec
}

// New returns metrics that read src on every scrape. last may be nil.
func New(src Source, last func() *store.Reconciliation) *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		rpcErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tillcredit_rpc_errors_total", Help: "Failed Soroban RPC calls made by ingestion, by method.",
		}, []string{"method"}),
		latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "tillcredit_http_request_duration_seconds", Help: "API latency by route pattern.",
			Buckets: []float64{.005, .025, .1, .25, 1, 5, 20},
		}, []string{"method", "route", "status"}),
	}
	m.reg.MustRegister(m.rpcErrors, m.latency, collectors.NewGoCollector(), &dbCollector{src: src, last: last})
	return m
}

// RPCError counts a failed RPC call.
func (m *Metrics) RPCError(method string) { m.rpcErrors.WithLabelValues(method).Inc() }

// ObserveHTTP records one request. route must be a pattern such as /v1/lots/{id}, never a path:
// anyone can invent paths, and each one would become a new series.
func (m *Metrics) ObserveHTTP(method, route string, status int, d time.Duration) {
	if route == "" {
		route = "unmatched"
	}
	if method != http.MethodGet && method != http.MethodPost {
		method = "other"
	}
	m.latency.WithLabelValues(method, route, strconv.Itoa(status)).Observe(d.Seconds())
}

// Handler serves the metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{MaxRequestsInFlight: 2})
}

var (
	upDesc         = prometheus.NewDesc("tillcredit_database_up", "1 if this scrape could read the database.", nil, nil)
	lagDesc        = prometheus.NewDesc("tillcredit_ingest_lag_seconds", "Seconds since ingestion last completed a poll.", nil, nil)
	ledgerDesc     = prometheus.NewDesc("tillcredit_last_ledger", "Last ledger seen by ingestion.", nil, nil)
	skippedDesc    = prometheus.NewDesc("tillcredit_skipped_ledgers", "Ledgers lost to RPC retention. Above 0 means history is incomplete.", nil, nil)
	eventsDesc     = prometheus.NewDesc("tillcredit_events_stored", "Contract events stored, by event name.", []string{"name"}, nil)
	mismatchesDesc = prometheus.NewDesc("tillcredit_reconciliation_mismatches", "Differences from the contracts in the last check.", nil, nil)
)

// dbCollector reads the database when scraped, so totals survive a restart.
type dbCollector struct {
	src  Source
	last func() *store.Reconciliation
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{upDesc, lagDesc, ledgerDesc, skippedDesc, eventsDesc, mismatchesDesc} {
		ch <- d
	}
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	if c.last != nil {
		if r := c.last(); r != nil {
			gauge(mismatchesDesc, float64(r.Mismatches))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	h, err := c.src.Health(ctx)
	var counts map[string]int64
	if err == nil {
		counts, err = c.src.EventCounts(ctx)
	}
	if err != nil {
		// The other metrics are still worth serving.
		slog.Error("metrics: read database", "err", err)
		gauge(upDesc, 0)
		return
	}
	gauge(upDesc, 1)
	gauge(lagDesc, float64(h.LagSeconds))
	gauge(ledgerDesc, float64(h.LastLedger))
	gauge(skippedDesc, float64(h.SkippedLedgers))
	for name, n := range counts {
		gauge(eventsDesc, float64(n), name)
	}
}
