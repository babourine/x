package telemetry

// globals
const (
	defaultPrefix = `go_app`
	separator     = `_`
)

var (
	metricsPrefix = defaultPrefix
	methodOpts    = []Option{WithLabels([]string{`package`, `method`})}
)

// we default to prometheus
var (
	lazyObserver = getPrometheusObserver
	lazyCounter  = getPrometheusCounter
	lazyGauge    = getPrometheusGauge
)

type gaugeOps struct {
	Inc func(vals ...string)
	Dec func(vals ...string)
	Add func(v float64, vals ...string)
	Set func(v float64, vals ...string)
}

func Gauge(name, help string, opts ...Option) *gaugeOps {
	return lazyGauge(name, help, opts...)
}
