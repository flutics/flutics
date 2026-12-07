// Package metrics registers Prometheus collectors for Flutics.
package metrics

import (
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/flutics/flutics/internal/version"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_http_requests_total",
		Help: "HTTP requests by route template, method, and status class.",
	}, []string{"route", "method", "status"})

	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "flutics_http_request_duration_seconds",
		Help:    "HTTP request latency by route template and method.",
		Buckets: prometheus.DefBuckets,
	}, []string{"route", "method"})

	AppQueries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_app_queries_total",
		Help: "App query executions by app id, query id, and outcome.",
	}, []string{"app_id", "query_id", "outcome"})

	AppQueryDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "flutics_app_query_duration_seconds",
		Help:    "App query execution latency.",
		Buckets: prometheus.DefBuckets,
	}, []string{"app_id", "query_id"})

	AppActions = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_app_actions_total",
		Help: "App action executions by app id, action id, and outcome.",
	}, []string{"app_id", "action_id", "outcome"})

	AppActionDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "flutics_app_action_duration_seconds",
		Help:    "App action execution latency.",
		Buckets: prometheus.DefBuckets,
	}, []string{"app_id", "action_id"})

	EventDeliveries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_event_deliveries_total",
		Help: "App event delivery attempts by consumer app id, action id, and outcome (ok, deduplicated, retry, dead).",
	}, []string{"app_id", "action_id", "outcome"})

	EventDeliveryOldestPending = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_event_delivery_oldest_pending_seconds",
		Help: "Age of the oldest unfinished delivery of an enabled subscription.",
	})

	EventDeliveriesDead = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_event_deliveries_dead",
		Help: "Dead deliveries of enabled subscriptions.",
	})

	JobRuns = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_job_runs_total",
		Help: "Background cluster job runs by name and outcome.",
	}, []string{"job", "outcome"})

	Ready = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_ready",
		Help: "1 when /readyz would succeed, 0 otherwise.",
	})

	Degraded = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_degraded",
		Help: "1 when the last /readyz found an optional dependency (Redis) unreachable.",
	})

	CacheErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "flutics_cache_errors_total",
		Help: "App cache failures: get and set errors against Redis, and entries dropped at the per-app limit.",
	}, []string{"op"})

	BuildInfo = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "flutics_build_info",
		Help: "Flutics build version (always 1).",
	}, []string{"version"})

	DBAcquiredConns = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_db_pool_acquired_conns",
		Help: "Database connections currently acquired from the pool.",
	})
	DBIdleConns = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_db_pool_idle_conns",
		Help: "Idle database connections in the pool.",
	})
	DBMaxConns = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_db_pool_max_conns",
		Help: "Configured maximum database pool size.",
	})
	DBTotalConns = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "flutics_db_pool_total_conns",
		Help: "Total database connections in the pool.",
	})
)

func init() {
	BuildInfo.WithLabelValues(version.Version).Set(1)
}

// Handler exposes the Prometheus scrape endpoint.
func Handler() http.Handler { return promhttp.Handler() }

// ObserveHTTP records one HTTP request.
func ObserveHTTP(route, method string, status int, d time.Duration) {
	route = CountHTTP(route, method, status)
	HTTPDuration.WithLabelValues(route, method).Observe(d.Seconds())
}

// CountHTTP counts one HTTP request without its latency, and returns the route
// label it used.
func CountHTTP(route, method string, status int) string {
	if route == "" {
		route = "unknown"
	}
	HTTPRequests.WithLabelValues(route, method, statusClass(status)).Inc()
	return route
}

// ObserveQuery records a query execution.
func ObserveQuery(appID, queryID string, start time.Time, err error) {
	outcome := outcomeFor(err)
	AppQueries.WithLabelValues(appID, queryID, outcome).Inc()
	AppQueryDuration.WithLabelValues(appID, queryID).Observe(time.Since(start).Seconds())
}

// ObserveAction records an action execution.
func ObserveAction(appID, actionID string, start time.Time, err error) {
	outcome := outcomeFor(err)
	AppActions.WithLabelValues(appID, actionID, outcome).Inc()
	AppActionDuration.WithLabelValues(appID, actionID).Observe(time.Since(start).Seconds())
}

// ObserveJob records a background job run.
func ObserveJob(name string, err error) {
	JobRuns.WithLabelValues(name, outcomeFor(err)).Inc()
}

func outcomeFor(err error) string {
	if err == nil {
		return "ok"
	}
	return "error"
}

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	case status >= 200:
		return "2xx"
	default:
		return "other"
	}
}

// SetReady updates the readiness gauge.
func SetReady(ok bool) {
	if ok {
		Ready.Set(1)
	} else {
		Ready.Set(0)
	}
}

// UpdateDBPool copies pgx pool statistics into gauges.
func UpdateDBPool(acquired, idle, total, max int32) {
	DBAcquiredConns.Set(float64(acquired))
	DBIdleConns.Set(float64(idle))
	DBTotalConns.Set(float64(total))
	DBMaxConns.Set(float64(max))
}

// UnauthorizedMetrics reports whether a scrape request must be rejected.
func UnauthorizedMetrics(enabled bool, wantToken, authHeader string) bool {
	if !enabled {
		return true
	}
	if wantToken == "" {
		return false
	}
	const prefix = "Bearer "
	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(authHeader[len(prefix):]), []byte(wantToken)) != 1
}
