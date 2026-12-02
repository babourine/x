package telemetry

import (
	"slices"
	"strings"
	"time"
)

var (
	methodOpts    = []Option{WithLabels([]string{`package`, `method`})}
	methodErrOpts = []Option{WithLabels([]string{`package`, `method`, `error`})}
)

type Package struct {
	name string
}

func NewPackage(name string) *Package {
	return &Package{
		name: name,
	}
}

func (p *Package) Method(name string, opts ...Option) *Method {
	combinedOpts := slices.Concat(methodOpts, opts)
	combinedErrOpts := slices.Concat(methodErrOpts, opts)

	return &Method{
		pkg:     p,
		name:    name,
		labels:  []string{p.name, name},
		latency: Observer(`method_duration_microseconds`, `Method execution duration in microseconds`, combinedOpts...),
		success: Counter(`method_counter_success_total`, `Method execution successful calls count`, combinedOpts...),
		errors:  Counter(`method_counter_errors_total`, `Method execution error calls count`, combinedErrOpts...),
	}
}

type Method struct {
	pkg     *Package
	name    string
	labels  []string
	latency func(float64, ...string)
	success func(float64, ...string)
	errors  func(float64, ...string)
}

func (m *Method) Latency(start time.Time) {
	m.latency(float64(time.Since(start).Microseconds()), m.labels...)
}

func (m *Method) Success() {
	m.success(1, m.labels...)
}

func (m *Method) Error(err string) {
	m.errors(1, append(m.labels, err)...)
}

func methodName(parts ...string) string {
	result := make([]string, 0, len(parts)+1)
	if metricsPrefix != `` {
		result = append(result, metricsPrefix)
	}
	for _, p := range parts {
		if p != `` {
			result = append(result, p)
		}
	}
	return strings.Join(result, separator)
}
