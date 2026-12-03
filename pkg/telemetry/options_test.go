package telemetry

import (
	"io"
	"log"
	"slices"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestCombineOptions_Defaults(t *testing.T) {
	o := combineOptions()
	if o.address != `127.0.0.1:9097` {
		t.Errorf("address=%q", o.address)
	}
	if !slices.Equal(o.buckets, defaultBuckets) {
		t.Errorf("buckets=%v", o.buckets)
	}
	if o.labels != nil || o.errorLogger != nil {
		t.Errorf("labels/logger should default to nil: %+v", o)
	}
}

func TestCombineOptions_EachOptionApplies(t *testing.T) {
	resetState(t) // WithPrefix mutates a global
	l := log.New(io.Discard, "", 0)

	o := combineOptions(
		WithAddress("127.0.0.1:1"),
		WithErrorLogger(l),
		WithBuckets([]float64{1, 2}),
		WithLabels([]string{"a", "b"}),
		WithPrefix("pfx"),
	)

	if o.address != "127.0.0.1:1" || o.errorLogger != l {
		t.Errorf("%+v", o)
	}
	if !slices.Equal(o.buckets, []float64{1, 2}) || !slices.Equal(o.labels, []string{"a", "b"}) {
		t.Errorf("%+v", o)
	}
	if metricsPrefix != "pfx" {
		t.Errorf("prefix=%q", metricsPrefix)
	}
}

func TestCombineOptions_LastWins(t *testing.T) {
	o := combineOptions(WithAddress(":1"), WithAddress(":2"))
	if o.address != ":2" {
		t.Fatal(o.address)
	}
}

func TestCombineOptions_NoOptionsLeavesInputsAlone(t *testing.T) {
	a, b := combineOptions(), combineOptions()
	if a == b {
		t.Fatal("combineOptions must return a fresh struct each call")
	}
}

func TestWithBuckets_ClonesInput(t *testing.T) {
	in := []float64{1, 2, 3}
	o := combineOptions(WithBuckets(in))
	in[0] = 99
	if o.buckets[0] != 1 {
		t.Fatal("WithBuckets must copy its argument")
	}
}

func TestWithLabels_ClonesInput(t *testing.T) {
	in := []string{"a", "b"}
	o := combineOptions(WithLabels(in))
	in[0] = "zzz"
	if o.labels[0] != "a" {
		t.Fatal("WithLabels must copy its argument")
	}
}

func TestWithBuckets_NilAndEmpty(t *testing.T) {
	// nil/empty slices flow through; prometheus then falls back to ITS default buckets.
	if o := combineOptions(WithBuckets(nil)); len(o.buckets) != 0 {
		t.Fatalf("%v", o.buckets)
	}
}

func TestDefaultBuckets_Sane(t *testing.T) {
	if len(defaultBuckets) != 24 {
		t.Fatalf("len=%d", len(defaultBuckets))
	}
	if defaultBuckets[0] != 25 || defaultBuckets[len(defaultBuckets)-1] != 5_000_000 {
		t.Fatalf("range %v..%v (µs): want 25µs..5s", defaultBuckets[0], defaultBuckets[len(defaultBuckets)-1])
	}
	for i := 1; i < len(defaultBuckets); i++ {
		if defaultBuckets[i] <= defaultBuckets[i-1] {
			t.Fatalf("not strictly increasing at %d: %v", i, defaultBuckets)
		}
	}
	// prometheus panics on bad buckets; prove ours are accepted.
	prometheus.NewHistogram(prometheus.HistogramOpts{Name: "x", Help: "x", Buckets: defaultBuckets})
}

// combineOptions must not hand out the package-level default slice: mutating one
// options value must never corrupt the defaults used by every later metric.
func TestCombineOptions_DoesNotAliasDefaultBuckets(t *testing.T) {
	orig := defaultBuckets[0]
	defer func() { defaultBuckets[0] = orig }() // never leave global state corrupted

	o := combineOptions()
	o.buckets[0] = -1

	if defaultBuckets[0] != orig {
		t.Fatal("mutating combineOptions().buckets changed the package-level defaultBuckets")
	}
	if combineOptions().buckets[0] != orig {
		t.Fatal("a later combineOptions() saw the mutation")
	}
}
