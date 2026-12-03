package telemetry

import (
	"log"
	"slices"
)

var (
	defaultAddress = `127.0.0.1:9097`
	defaultBuckets = []float64{
		// 25µs – 100µs (step: 25µs)
		25, 50, 75, 100,

		// 250µs – 1ms (step: 250µs)
		250, 500, 750, 1000,

		// 2.5ms – 10ms (step: 2.5ms)
		2500, 5000, 7500, 10000,

		// 25ms – 100ms (step: 25ms)
		25000, 50000, 75000, 100000,

		// 250ms – 1s (step: 250ms)
		250000, 500000, 750000, 1000000,

		// 2.5s – 5s (step: 1s)
		2000000, 3000000, 4000000, 5000000,
	}
)

type Options struct {
	address     string
	errorLogger *log.Logger
	buckets     []float64
	labels      []string
}

type Option func(o *Options)

func WithPrefix(prefix string) Option {
	return func(_ *Options) {
		metricsPrefix = prefix
	}
}

func WithAddress(address string) Option {
	return func(o *Options) {
		o.address = address
	}
}

func WithErrorLogger(l *log.Logger) Option {
	return func(o *Options) {
		o.errorLogger = l
	}
}

func WithBuckets(buckets []float64) Option {
	return func(o *Options) {
		o.buckets = slices.Clone(buckets)
	}
}

func WithLabels(labels []string) Option {
	return func(o *Options) {
		o.labels = slices.Clone(labels)
	}
}

func combineOptions(opts ...Option) *Options {

	o := &Options{
		address: defaultAddress,
		buckets: slices.Clone(defaultBuckets),
	}

	for _, fn := range opts {
		fn(o)
	}

	return o

}
