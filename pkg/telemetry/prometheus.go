package telemetry

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	defaultReadTimeout       = 15        // seconds
	defaultWriteTimeout      = 15        // seconds
	defaultIdleTimeout       = 30        // seconds
	defaultReadHeaderTimeout = 2         // seconds
	defaultMaxHeaderBytes    = 64 * 1024 // 64kb
)

var (
	prometheusHTTPServer *http.Server
	defaultBuckets       = []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2000, 3000, 4000, 5000}
)

func Prometheus(address string, opts ...Option) {

	// get options
	o := combineOptions(opts...)

	// set up router
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	// bootstrap server
	prometheusHTTPServer = &http.Server{
		Addr:              address,
		Handler:           mux,
		ReadHeaderTimeout: defaultReadHeaderTimeout * time.Second,
		ReadTimeout:       defaultReadTimeout * time.Second,
		WriteTimeout:      defaultWriteTimeout * time.Second,
		IdleTimeout:       defaultIdleTimeout * time.Second,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}

	// set logger if we have logger option set
	if o.errorLogger != nil {
		prometheusHTTPServer.ErrorLog = o.errorLogger
	}

	// start server
	go prometheusHTTPServer.ListenAndServe()

}

func Shutdown(ctx context.Context) error {
	if prometheusHTTPServer != nil {
		return prometheusHTTPServer.Shutdown(ctx)
	}
	return nil
}

func Close() error {
	if prometheusHTTPServer != nil {
		return prometheusHTTPServer.Close()
	}
	return nil
}

func registerPrometheusCollector[T prometheus.Collector](c T) T {

	if err := prometheus.Register(c); err != nil {
		if are, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
			return are.ExistingCollector.(T)
		}
		panic(err)
	}

	return c

}

func getPrometheusObserver(name, help string, opts ...Option) func(float64, ...string) {

	initVec := sync.OnceValue(func() *prometheus.HistogramVec {

		o := combineOptions(opts...)

		buckets := defaultBuckets
		if len(o.buckets) > 0 {
			buckets = o.buckets
		}

		var labels []string
		if len(o.labels) > 0 {
			labels = slices.Clone(o.labels)
		}

		return registerPrometheusCollector(prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    strings.Join([]string{metricsPrefix, name}, separator),
				Help:    help,
				Buckets: slices.Clone(buckets),
			},
			labels,
		))

	})

	return func(v float64, vals ...string) {
		initVec().WithLabelValues(vals...).Observe(v)
	}

}

func getPrometheusCounter(name, help string, opts ...Option) func(float64, ...string) {

	initVec := sync.OnceValue(func() *prometheus.CounterVec {

		var labels []string
		if o := combineOptions(opts...); len(o.labels) > 0 {
			labels = slices.Clone(o.labels)
		}

		return registerPrometheusCollector(prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: strings.Join([]string{metricsPrefix, name}, separator),
				Help: help,
			},
			labels,
		))

	})

	return func(v float64, vals ...string) {
		initVec().WithLabelValues(vals...).Add(v)
	}

}

func getPrometheusGauge(name, help string, opts ...Option) *gaugeOps {

	initVec := sync.OnceValue(func() *prometheus.GaugeVec {

		var labels []string
		if o := combineOptions(opts...); len(o.labels) > 0 {
			labels = slices.Clone(o.labels)
		}

		return registerPrometheusCollector(prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: strings.Join([]string{metricsPrefix, name}, separator),
				Help: help,
			},
			labels,
		))

	})

	return &gaugeOps{
		Inc: func(vals ...string) { initVec().WithLabelValues(vals...).Inc() },
		Dec: func(vals ...string) { initVec().WithLabelValues(vals...).Dec() },
		Add: func(v float64, vals ...string) { initVec().WithLabelValues(vals...).Add(v) },
		Set: func(v float64, vals ...string) { initVec().WithLabelValues(vals...).Set(v) },
	}

}
