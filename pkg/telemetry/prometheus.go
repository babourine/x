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
	defaultPrefix            = `go_app`
	defaultReadTimeout       = 15        // seconds
	defaultWriteTimeout      = 15        // seconds
	defaultIdleTimeout       = 30        // seconds
	defaultReadHeaderTimeout = 2         // seconds
	defaultMaxHeaderBytes    = 64 * 1024 // 64kb
	separator                = `_`
)

var (
	prometheusHTTPServer *http.Server
	metricsPrefix        = defaultPrefix
	defaultBuckets       = []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2000, 3000, 4000, 5000}
	lazyObserver         = getPrometheusObserver
	lazyCounter          = getPrometheusCounter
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

func getPrometheusObserver(packageName, methodName string, opts ...Option) func(float64) {

	initObserve := sync.OnceValue(func() func(float64) {

		buckets := defaultBuckets
		o := combineOptions(opts...)

		if len(o.buckets) > 0 {
			buckets = o.buckets
		}

		h := prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: strings.Join([]string{metricsPrefix, `method_duration_milliseconds`}, separator),
			Help: "Method execution latency and call count.",
			ConstLabels: prometheus.Labels{
				`package`: packageName,
				`method`:  methodName,
			},
			Buckets: slices.Clone(buckets),
		})

		if err := prometheus.Register(h); err != nil {
			if are, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
				return are.ExistingCollector.(prometheus.Observer).Observe
			}
			panic(err)
		}
		return h.Observe
	})

	return func(v float64) {
		initObserve()(v)
	}

}

func getPrometheusCounter(packageName, methodName, counterName, help string, opts ...Option) func(float64) {

	initAdd := sync.OnceValue(func() func(float64) {
		c := prometheus.NewCounter(prometheus.CounterOpts{
			Name: strings.Join([]string{metricsPrefix, `method_counter`, counterName}, separator),
			Help: help,
			ConstLabels: prometheus.Labels{
				"package": packageName,
				"method":  methodName,
			},
		})

		if err := prometheus.Register(c); err != nil {
			if are, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
				return are.ExistingCollector.(prometheus.Counter).Add
			}
			panic(err)
		}
		return c.Add
	})

	return func(v float64) {
		initAdd()(v)
	}

}
