package telemetry

import (
	"time"
)

type pkg struct {
	name string
}

type method struct {
	pkg     *pkg
	name    string
	latency func(float64)
	success func(float64)
}

func Package(name string) *pkg {
	return &pkg{
		name: name,
	}
}

func (p *pkg) Name() string {
	return p.name
}

func (p *pkg) Method(name string, opts ...Option) *method {
	return &method{
		pkg:     p,
		name:    name,
		latency: lazyObserver(p.name, name, opts...),
		success: lazyCounter(p.name, name, `success`, `Method execution successful calls count.`),
	}
}

func (m *method) Latency(start time.Time) {
	m.latency(float64(time.Since(start).Milliseconds()))
}

func (m *method) Success() {
	m.success(1)
}
