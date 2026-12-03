package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type prometheusProvider struct {
	server  *http.Server
	pending []func()
	started bool
	errLog  atomic.Pointer[log.Logger]
	sync.Mutex
}

func (p *prometheusProvider) Init(o *Options) error {

	p.errLog.Store(o.errorLogger)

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

	// bind synchronously: a taken port is reported by New(), and once New() returns the port is open
	ln, err := net.Listen("tcp", o.address)
	if err != nil {
		return fmt.Errorf("telemetry: listen on %q: %w", o.address, err)
	}

	p.flush()

	// start server
	srv := p.server
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			p.logf("telemetry: serve: %v", err)
		}
	}()

	return nil

}

// Recorders below never panic the host: a sample that client_golang would reject
// (wrong number of label values, negative counter delta) is dropped, and a metric
// that cannot be built or registered (bad name, reserved label, unsorted buckets,
// same name registered as another type) becomes a no-op and is reported once to
// the error logger, if one was given.

func (p *prometheusProvider) GetObserver(name, help string, opts ...Option) func(float64, ...string) {
	vec := p.prometheusLazyVec(name, func(o *Options) *prometheus.HistogramVec {
		// client_golang only checks buckets when the first child series is created (i.e. on the hot
		// path). Building a throw-away histogram checks them now; any panic is recovered by buildAndRegister.
		prometheus.NewHistogram(prometheus.HistogramOpts{Name: `probe`, Help: `probe`, Buckets: o.buckets})
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: methodName(name), Help: help, Buckets: o.buckets}, o.labels)
	}, opts)
	return func(v float64, vals ...string) {
		if h := vec(); h != nil {
			if o, err := h.GetMetricWithLabelValues(vals...); err == nil {
				o.Observe(v)
			}
		}
	}
}

func (p *prometheusProvider) GetCounter(name, help string, opts ...Option) func(float64, ...string) {
	vec := p.prometheusLazyVec(name, func(o *Options) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: methodName(name), Help: help}, o.labels)
	}, opts)
	return func(v float64, vals ...string) {
		if c := vec(); c != nil && v >= 0 {
			if m, err := c.GetMetricWithLabelValues(vals...); err == nil {
				m.Add(v)
			}
		}
	}
}

func (p *prometheusProvider) GetGauge(name, help string, opts ...Option) *GaugeOps {
	vec := p.prometheusLazyVec(name, func(o *Options) *prometheus.GaugeVec {
		return prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: methodName(name), Help: help}, o.labels)
	}, opts)
	with := func(vals []string, f func(prometheus.Gauge)) {
		if g := vec(); g != nil {
			if m, err := g.GetMetricWithLabelValues(vals...); err == nil {
				f(m)
			}
		}
	}
	return &GaugeOps{
		Inc: func(vals ...string) { with(vals, prometheus.Gauge.Inc) },
		Dec: func(vals ...string) { with(vals, prometheus.Gauge.Dec) },
		Add: func(v float64, vals ...string) { with(vals, func(g prometheus.Gauge) { g.Add(v) }) },
		Set: func(v float64, vals ...string) { with(vals, func(g prometheus.Gauge) { g.Set(v) }) },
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

func (p *prometheusProvider) logf(format string, args ...any) {
	if l := p.errLog.Load(); l != nil {
		l.Printf(format, args...)
	}
}

// registerPrometheusCollector registers c, or returns the collector already registered
// under the same descriptor. It reports an error instead of panicking.
func registerPrometheusCollector[T prometheus.Collector](c T) (T, error) {
	err := prometheus.Register(c)
	if err == nil {
		return c, nil
	}
	if are, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); ok {
		if existing, ok := are.ExistingCollector.(T); ok {
			return existing, nil
		}
		err = fmt.Errorf("already registered as %T: %w", are.ExistingCollector, err)
	}
	var zero T
	return zero, err
}

// buildAndRegister turns client_golang's construction panics (e.g. unsorted buckets) into errors.
func buildAndRegister[V prometheus.Collector](build func(o *Options) V, o *Options) (c V, err error) {
	defer func() {
		if r := recover(); r != nil {
			var zero V
			c, err = zero, fmt.Errorf("%v", r)
		}
	}()
	return registerPrometheusCollector(build(o))
}

// prometheusLazyVec builds and registers the vec on first use. On failure it yields the
// zero value (nil), which the recorders above treat as "drop the sample".
func (p *prometheusProvider) prometheusLazyVec[V prometheus.Collector](name string, build func(o *Options) V, opts []Option) func() V {
	vec := sync.OnceValue(func() V {
		c, err := buildAndRegister(build, combineOptions(opts...))
		if err != nil {
			p.logf("telemetry: metric %q disabled: %v", name, err)
		}
		return c
	})
	p.track(func() { vec() })
	return vec
}
