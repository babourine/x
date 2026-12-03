package telemetry

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// ---------------------------------------------------------------------------
// Test plumbing.
//
// The package under test is built around process-wide singletons (the current
// provider, the provider map, the metrics prefix and prometheus' default
// registry). Tests therefore run SEQUENTIALLY (no t.Parallel) and every test
// starts by calling resetState, which swaps in pristine copies of that global
// state and restores the originals on cleanup.
// ---------------------------------------------------------------------------

// resetState gives the calling test a clean world:
//   - no current provider
//   - a fresh Prometheus provider instance
//   - the default metrics prefix
//   - an empty, private prometheus registry as the "default" one
func resetState(tb testing.TB) {
	tb.Helper()

	providerMutex.Lock()
	oldProvider, oldProviders, oldPrefix := currentProvider.Load(), providers, metricsPrefix
	oldReg, oldGatherer := prometheus.DefaultRegisterer, prometheus.DefaultGatherer

	reg := prometheus.NewRegistry()
	prometheus.DefaultRegisterer, prometheus.DefaultGatherer = reg, reg
	currentProvider.Store(nil)
	providers = map[Type]Provider{Prometheus: &prometheusProvider{}}
	metricsPrefix = `go_app`
	providerMutex.Unlock()

	tb.Cleanup(func() {
		_ = Close() // stop whatever the test started

		providerMutex.Lock()
		currentProvider.Store(oldProvider)
		providers, metricsPrefix = oldProviders, oldPrefix
		prometheus.DefaultRegisterer, prometheus.DefaultGatherer = oldReg, oldGatherer
		providerMutex.Unlock()
	})
}

// freeAddr returns a loopback address that was free a moment ago.
func freeAddr(tb testing.TB) string {
	tb.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen: %v", err)
	}
	defer l.Close()
	return l.Addr().String()
}

var httpClient = &http.Client{
	Timeout:   3 * time.Second,
	Transport: &http.Transport{DisableKeepAlives: true},
}

// get performs a GET and returns status + body.
func get(url string) (int, string, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

// waitReady polls /metrics until the server answers (the provider starts
// listening asynchronously, so New() returning does not imply "ready").
func waitReady(tb testing.TB, addr string) {
	tb.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if code, _, err := get("http://" + addr + "/metrics"); err == nil && code == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			tb.Fatalf("server at %s never became ready", addr)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// start resets global state, boots the Prometheus provider on a free loopback
// port and waits until it serves. It returns the listen address.
func start(tb testing.TB, opts ...Option) string {
	tb.Helper()
	resetState(tb)
	return startNoReset(tb, opts...)
}

func startNoReset(tb testing.TB, opts ...Option) string {
	tb.Helper()
	addr := freeAddr(tb)
	if err := New(Prometheus, append([]Option{WithAddress(addr)}, opts...)...); err != nil {
		tb.Fatalf("New: %v", err)
	}
	waitReady(tb, addr)
	return addr
}

// scrape returns the text exposition served at addr.
func scrape(tb testing.TB, addr string) string {
	tb.Helper()
	code, body, err := get("http://" + addr + "/metrics")
	if err != nil || code != http.StatusOK {
		tb.Fatalf("scrape %s: code=%d err=%v", addr, code, err)
	}
	return body
}

// sample is one gathered series, flattened for easy assertions.
type sample struct {
	labels  map[string]string
	value   float64 // counter / gauge value, or histogram sum
	count   uint64  // histogram sample count
	buckets int     // histogram explicit buckets (excluding +Inf)
}

// samples gathers the (private) default registry and returns every series of
// the named family. No dto import needed: everything goes through getters.
func samples(tb testing.TB, name string) []sample {
	tb.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		tb.Fatalf("gather: %v", err)
	}
	var out []sample
	for _, mf := range mfs {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			s := sample{labels: map[string]string{}}
			for _, l := range m.GetLabel() {
				s.labels[l.GetName()] = l.GetValue()
			}
			switch {
			case m.GetCounter() != nil:
				s.value = m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				s.value = m.GetGauge().GetValue()
			case m.GetHistogram() != nil:
				h := m.GetHistogram()
				s.value, s.count, s.buckets = h.GetSampleSum(), h.GetSampleCount(), len(h.GetBucket())
			}
			out = append(out, s)
		}
	}
	return out
}

// find returns the series of family `name` whose labels include all the given
// key/value pairs.
func find(tb testing.TB, name string, kv ...string) (sample, bool) {
	tb.Helper()
	if len(kv)%2 != 0 {
		tb.Fatalf("find: odd kv list")
	}
next:
	for _, s := range samples(tb, name) {
		for i := 0; i < len(kv); i += 2 {
			if s.labels[kv[i]] != kv[i+1] {
				continue next
			}
		}
		return s, true
	}
	return sample{}, false
}

// mustFind is find that fails the test when the series is missing.
func mustFind(tb testing.TB, name string, kv ...string) sample {
	tb.Helper()
	s, ok := find(tb, name, kv...)
	if !ok {
		tb.Fatalf("series %s%v not found; have %v", name, kv, samples(tb, name))
	}
	return s
}

// mustContain fails the test (printing the whole body) when want is missing.
func mustContain(tb testing.TB, body, want string) {
	tb.Helper()
	if !strings.Contains(body, want) {
		tb.Fatalf("output does not contain %q:\n%s", want, body)
	}
}

// ---------------------------------------------------------------------------
// fakeProvider: a recording Provider used to prove the extension seam works.
// ---------------------------------------------------------------------------

type fakeProvider struct {
	initErr error

	inits, shutdowns, closes int
	gotOpts                  *Options

	observers, counters, gauges []string // names requested, in order
	observed                    []fakeCall
	counted                     []fakeCall
	gaugeOps                    []string
}

type fakeCall struct {
	v    float64
	vals []string
}

func (f *fakeProvider) Init(o *Options) error {
	f.inits++
	f.gotOpts = o
	return f.initErr
}
func (f *fakeProvider) Shutdown(context.Context) error { f.shutdowns++; return nil }
func (f *fakeProvider) Close() error                   { f.closes++; return nil }

func (f *fakeProvider) GetObserver(name, help string, opts ...Option) func(float64, ...string) {
	f.observers = append(f.observers, name)
	return func(v float64, vals ...string) { f.observed = append(f.observed, fakeCall{v, vals}) }
}

func (f *fakeProvider) GetCounter(name, help string, opts ...Option) func(float64, ...string) {
	f.counters = append(f.counters, name)
	return func(v float64, vals ...string) { f.counted = append(f.counted, fakeCall{v, vals}) }
}

func (f *fakeProvider) GetGauge(name, help string, opts ...Option) *GaugeOps {
	f.gauges = append(f.gauges, name)
	rec := func(op string) { f.gaugeOps = append(f.gaugeOps, op) }
	return &GaugeOps{
		Inc: func(vals ...string) { rec("inc:" + strings.Join(vals, ",")) },
		Dec: func(vals ...string) { rec("dec:" + strings.Join(vals, ",")) },
		Add: func(v float64, vals ...string) { rec(fmt.Sprintf("add:%v:%s", v, strings.Join(vals, ","))) },
		Set: func(v float64, vals ...string) { rec(fmt.Sprintf("set:%v:%s", v, strings.Join(vals, ","))) },
	}
}

// registerFake installs a fakeProvider under its own Type for the test.
func registerFake(t *testing.T, typ Type, f *fakeProvider) {
	t.Helper()
	providerMutex.Lock()
	providers[typ] = f
	providerMutex.Unlock()
}

// panicked runs f and returns whatever it panicked with (nil if it didn't).
func panicked(f func()) (v any) {
	defer func() { v = recover() }()
	f()
	return nil
}
