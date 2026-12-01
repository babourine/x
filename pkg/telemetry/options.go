package telemetry

import (
	"log"
)

type options struct {
	errorLogger *log.Logger
	buckets     []float64
}

type Option func(o *options)

func WithPrefix(prefix string) Option {
	return func(_ *options) {
		metricsPrefix = prefix
	}
}

func WithErrorLogger(l *log.Logger) Option {
	return func(o *options) {
		o.errorLogger = l
	}
}

func WithBuckets(buckets []float64) Option {
	return func(o *options) {
		o.buckets = buckets
	}
}

func combineOptions(opts ...Option) *options {

	o := &options{}

	for _, fn := range opts {
		fn(o)
	}

	return o

}
