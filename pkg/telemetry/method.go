package telemetry

import (
	"slices"
	"time"
)

type pkg struct {
	name string
}

type method struct {
	pkg     *pkg
	name    string
	latency func(float64, ...string)
	success func(float64, ...string)
	errors  func(float64, ...string)
}

func Package(name string) *pkg {

	return &pkg{
		name: name,
	}

}

func (p *pkg) Method(name string, opts ...Option) *method {

	combinedOpts := slices.Concat(methodOpts, opts)
	combinedErrOpts := slices.Concat(methodErrOpts, opts)

	return &method{
		pkg:     p,
		name:    name,
		latency: lazyObserver(`method_duration_milliseconds`, `Method execution duration in milliseconds`, combinedOpts...),
		success: lazyCounter(`method_counter_success_total`, `Method execution successful calls count`, combinedOpts...),
		errors:  lazyCounter(`method_counter_errors_total`, `Method execution error calls count`, combinedErrOpts...),
	}

}

func (m *method) Latency(start time.Time) {
	m.latency(float64(time.Since(start).Milliseconds()), m.pkg.name, m.name)
}

func (m *method) Success() {
	m.success(1, m.pkg.name, m.name)
}

func (m *method) Error(err string) {
	m.success(1, m.pkg.name, m.name, err)
}
