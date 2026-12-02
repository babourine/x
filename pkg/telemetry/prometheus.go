package telemetry

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type prometheusProvider struct {
	server  *http.Server
	pending []func()
	started bool
	sync.Mutex
}

func (p *prometheusProvider) Init(o *options) error {

	// prometheus options
	promOpts := promhttp.HandlerOpts{MaxRequestsInFlight: 4, Timeout: 10 * time.Second}
	if o.errorLogger != nil {
		promOpts.ErrorLog = o.errorLogger
	}

	// set up router
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.InstrumentMetricHandler(
		prometheus.DefaultRegisterer,
		promhttp.HandlerFor(prometheus.DefaultGatherer, promOpts)),
	)

	// bootstrap server
	p.server = newServer(o, mux)

	// set logger if we have logger option set
	if o.errorLogger != nil {
		p.server.ErrorLog = o.errorLogger
	}

	p.flush()

	// start server
	go p.server.ListenAndServe()

	return nil

}

func (p *prometheusProvider) GetObserver(name, help string, opts ...Option) func(float64, ...string) {
	vec := p.prometheusLazyVec(func(o *options) *prometheus.HistogramVec {
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: methodName(name), Help: help, Buckets: o.buckets}, o.labels)
	}, opts)
	return func(v float64, vals ...string) { vec().WithLabelValues(vals...).Observe(v) }
}

func (p *prometheusProvider) GetCounter(name, help string, opts ...Option) func(float64, ...string) {
	vec := p.prometheusLazyVec(func(o *options) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: methodName(name), Help: help}, o.labels)
	}, opts)
	return func(v float64, vals ...string) { vec().WithLabelValues(vals...).Add(v) }
}

func (p *prometheusProvider) GetGauge(name, help string, opts ...Option) *GaugeOps {
	vec := p.prometheusLazyVec(func(o *options) *prometheus.GaugeVec {
		return prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: methodName(name), Help: help}, o.labels)
	}, opts)
	return &GaugeOps{
		Inc: func(vals ...string) { vec().WithLabelValues(vals...).Inc() },
		Dec: func(vals ...string) { vec().WithLabelValues(vals...).Dec() },
		Add: func(v float64, vals ...string) { vec().WithLabelValues(vals...).Add(v) },
		Set: func(v float64, vals ...string) { vec().WithLabelValues(vals...).Set(v) },
	}
}

func (p *prometheusProvider) Shutdown(ctx context.Context) error {
	if p.server != nil {
		return p.server.Shutdown(ctx)
	}
	return nil
}

func (p *prometheusProvider) Close() error {
	if p.server != nil {
		return p.server.Close()
	}
	return nil
}

func (p *prometheusProvider) track(init func()) {

	p.Lock()
	defer p.Unlock()

	if p.started {
		init()
		return
	}

	p.pending = append(p.pending, init)

}

func (p *prometheusProvider) flush() {

	p.Lock()
	defer p.Unlock()

	p.started = true

	for len(p.pending) > 0 {
		f := p.pending[0]
		p.pending = p.pending[1:]
		f()
	}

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

func (p *prometheusProvider) prometheusLazyVec[V prometheus.Collector](build func(o *options) V, opts []Option) func() V {
	vec := sync.OnceValue(func() V { return registerPrometheusCollector(build(combineOptions(opts...))) })
	p.track(func() { vec() })
	return vec
}
