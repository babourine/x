package telemetry

import (
	"context"
	"fmt"
	"sync"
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
	providerMutex   sync.Mutex
	currentProvider Provider
	providers       = map[Type]Provider{
		Prometheus: &prometheusProvider{},
	}
)

func New(t Type, opts ...Option) error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	if currentProvider != nil {
		currentProvider.Shutdown(context.Background())
	}

	p, found := providers[t]
	if !found {
		return fmt.Errorf("unknown metrics provider: %v", t)
	}

	if err := p.Init(combineOptions(opts...)); err != nil {
		return err
	}

	currentProvider = p

	return nil

}

func Shutdown(ctx context.Context) error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	if currentProvider != nil {
		return currentProvider.Shutdown(ctx)
	}

	return nil

}

func Close() error {

	providerMutex.Lock()
	defer providerMutex.Unlock()

	if currentProvider != nil {
		return currentProvider.Close()
	}

	return nil

}

func Observer(name, help string, opts ...Option) func(float64, ...string) {
	fn := sync.OnceValue(func() func(float64, ...string) {
		return currentProvider.GetObserver(name, help, opts...)
	})
	return func(v float64, vals ...string) { fn()(v, vals...) }
}

func Counter(name, help string, opts ...Option) func(float64, ...string) {
	fn := sync.OnceValue(func() func(float64, ...string) {
		return currentProvider.GetCounter(name, help, opts...)
	})
	return func(v float64, vals ...string) { fn()(v, vals...) }
}

func Gauge(name, help string, opts ...Option) *GaugeOps {
	ops := sync.OnceValue(func() *GaugeOps {
		return currentProvider.GetGauge(name, help, opts...)
	})
	return &GaugeOps{
		Inc: func(vals ...string) { ops().Inc(vals...) },
		Dec: func(vals ...string) { ops().Dec(vals...) },
		Add: func(v float64, vals ...string) { ops().Add(v, vals...) },
		Set: func(v float64, vals ...string) { ops().Set(v, vals...) },
	}
}
