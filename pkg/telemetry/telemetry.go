package telemetry

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
)

const (
	separator = `_`
)

type Type int

const (
	Prometheus Type = iota + 1
)

var (
	metricsPrefix = `go_app`
)

var (
	providerMutex sync.Mutex
	// currentProvider is read lock-free by every metric's first use, hence atomic.
	// Writers (New) still serialize on providerMutex.
	currentProvider atomic.Pointer[Provider]
	providers       = map[Type]Provider{
		Prometheus: &prometheusProvider{},
	}
)

func New(t Type, opts ...Option) error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	// validate first: a rejected request must not disturb a healthy provider
	p, found := providers[t]
	if !found {
		return fmt.Errorf("unknown metrics provider: %v", t)
	}

	if old := currentProvider.Load(); old != nil {
		(*old).Shutdown(context.Background())
	}

	if err := p.Init(combineOptions(opts...)); err != nil {
		return err
	}

	currentProvider.Store(&p)

	return nil

}

func Shutdown(ctx context.Context) error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	if p := currentProvider.Load(); p != nil {
		return (*p).Shutdown(ctx)
	}

	return nil

}

func Close() error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	if p := currentProvider.Load(); p != nil {
		return (*p).Close()
	}

	return nil

}

// lazy binds a recorder to the current provider on first use AFTER New().
// Until a provider exists it reports ok=false and callers drop the sample, so
// recording before New() (or in a library that runs first) can never crash the host.
// The provider is asked exactly once per metric, even under concurrent first use.
func lazy[F any](get func(Provider) F) func() (F, bool) {
	var (
		bound atomic.Pointer[F]
		mu    sync.Mutex
	)
	return func() (F, bool) {
		if f := bound.Load(); f != nil {
			return *f, true
		}
		mu.Lock()
		defer mu.Unlock()
		if f := bound.Load(); f != nil {
			return *f, true
		}
		p := currentProvider.Load()
		if p == nil {
			var zero F
			return zero, false
		}
		f := get(*p)
		bound.Store(&f)
		return f, true
	}
}

func Observer(name, help string, opts ...Option) func(float64, ...string) {
	resolve := lazy(func(p Provider) func(float64, ...string) { return p.GetObserver(name, help, opts...) })
	return func(v float64, vals ...string) {
		if f, ok := resolve(); ok {
			f(v, vals...)
		}
	}
}

func Counter(name, help string, opts ...Option) func(float64, ...string) {
	resolve := lazy(func(p Provider) func(float64, ...string) { return p.GetCounter(name, help, opts...) })
	return func(v float64, vals ...string) {
		if f, ok := resolve(); ok {
			f(v, vals...)
		}
	}
}

func Gauge(name, help string, opts ...Option) *GaugeOps {
	resolve := lazy(func(p Provider) *GaugeOps { return p.GetGauge(name, help, opts...) })
	return &GaugeOps{
		Inc: func(vals ...string) {
			if g, ok := resolve(); ok {
				g.Inc(vals...)
			}
		},
		Dec: func(vals ...string) {
			if g, ok := resolve(); ok {
				g.Dec(vals...)
			}
		},
		Add: func(v float64, vals ...string) {
			if g, ok := resolve(); ok {
				g.Add(v, vals...)
			}
		},
		Set: func(v float64, vals ...string) {
			if g, ok := resolve(); ok {
				g.Set(v, vals...)
			}
		},
	}
}
