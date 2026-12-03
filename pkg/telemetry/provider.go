package telemetry

import (
	"context"
)

type Provider interface {
	Init(*Options) error
	Shutdown(context.Context) error
	Close() error
	GetObserver(name, help string, opts ...Option) func(float64, ...string)
	GetCounter(name, help string, opts ...Option) func(float64, ...string)
	GetGauge(name, help string, opts ...Option) *GaugeOps
}
