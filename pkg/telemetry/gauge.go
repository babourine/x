package telemetry

type GaugeOps struct {
	Inc func(vals ...string)
	Dec func(vals ...string)
	Add func(v float64, vals ...string)
	Set func(v float64, vals ...string)
}
