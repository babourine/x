package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNew_UnknownType(t *testing.T) {
	resetState(t)

	err := New(Type(42))
	if err == nil || !strings.Contains(err.Error(), "unknown metrics provider") {
		t.Fatalf("want unknown-provider error, got %v", err)
	}
	if currentProvider.Load() != nil {
		t.Fatalf("currentProvider must stay nil after a failed New")
	}
}

func TestNew_ZeroTypeIsInvalid(t *testing.T) {
	resetState(t)
	// Prometheus is iota+1 on purpose: the zero value must never select a provider.
	if Prometheus == 0 {
		t.Fatal("Prometheus must not be the zero Type")
	}
	if err := New(Type(0)); err == nil {
		t.Fatal("zero Type must be rejected")
	}
}

func TestNew_ServesRecordedMetrics(t *testing.T) {
	addr := start(t, WithPrefix("svc"))

	hits := Counter("hits_total", "Total hits", WithLabels([]string{"route"}))
	hits(1, "/a")
	hits(2, "/a")
	hits(5, "/b")

	body := scrape(t, addr)
	mustContain(t, body, "# HELP svc_hits_total Total hits")
	mustContain(t, body, "# TYPE svc_hits_total counter")
	mustContain(t, body, `svc_hits_total{route="/a"} 3`)
	mustContain(t, body, `svc_hits_total{route="/b"} 5`)
}

func TestNew_ReinitReplacesServer(t *testing.T) {
	first := start(t)
	second := freeAddr(t)

	if err := New(Prometheus, WithAddress(second)); err != nil {
		t.Fatalf("second New: %v", err)
	}
	waitReady(t, second)

	// New shuts the previous server down before starting the next one.
	if _, _, err := get("http://" + first + "/metrics"); err == nil {
		t.Fatal("first server should be gone after re-New")
	}
}

func TestNew_ProviderInitErrorIsReturned(t *testing.T) {
	resetState(t)
	boom := errors.New("boom")
	f := &fakeProvider{initErr: boom}
	registerFake(t, 100, f)

	if err := New(100); !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	if currentProvider.Load() != nil {
		t.Fatal("a provider whose Init failed must not become current")
	}
}

func TestShutdownAndClose_NoProviderIsNoop(t *testing.T) {
	resetState(t)
	if err := Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestShutdown_StopsServer(t *testing.T) {
	addr := start(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, _, err := get("http://" + addr + "/metrics"); err == nil {
		t.Fatal("server still reachable after Shutdown")
	}
}

func TestClose_StopsServer(t *testing.T) {
	addr := start(t)
	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, _, err := get("http://" + addr + "/metrics"); err == nil {
		t.Fatal("server still reachable after Close")
	}
}

func TestShutdown_DelegatesToProvider(t *testing.T) {
	resetState(t)
	f := &fakeProvider{}
	registerFake(t, 100, f)
	if err := New(100); err != nil {
		t.Fatal(err)
	}
	_ = Shutdown(context.Background())
	_ = Close()
	if f.shutdowns != 1 || f.closes != 1 {
		t.Fatalf("shutdowns=%d closes=%d", f.shutdowns, f.closes)
	}
}

func TestOptions_ReachProviderInit(t *testing.T) {
	resetState(t)
	f := &fakeProvider{}
	registerFake(t, 100, f)

	if err := New(100, WithAddress("1.2.3.4:5"), WithBuckets([]float64{1, 2, 3})); err != nil {
		t.Fatal(err)
	}
	if f.gotOpts == nil || f.gotOpts.address != "1.2.3.4:5" || len(f.gotOpts.buckets) != 3 {
		t.Fatalf("options not forwarded: %+v", f.gotOpts)
	}
}

// ---- Counter / Observer / Gauge -------------------------------------------

func TestCounter(t *testing.T) {
	start(t)
	c := Counter("jobs_total", "Jobs", WithLabels([]string{"kind"}))
	c(1, "a")
	c(2.5, "a")
	c(0, "a") // zero is allowed
	c(7, "b")

	if got := mustFind(t, "go_app_jobs_total", "kind", "a").value; got != 3.5 {
		t.Fatalf("a=%v", got)
	}
	if got := mustFind(t, "go_app_jobs_total", "kind", "b").value; got != 7 {
		t.Fatalf("b=%v", got)
	}
}

func TestCounter_WithoutLabels(t *testing.T) {
	start(t)
	c := Counter("plain_total", "No labels")
	c(1)
	c(1)
	if got := mustFind(t, "go_app_plain_total").value; got != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestObserver_DefaultBuckets(t *testing.T) {
	start(t)
	o := Observer("size_bytes", "Sizes", WithLabels([]string{"op"}))
	o(10, "read")
	o(5000, "read")

	s := mustFind(t, "go_app_size_bytes", "op", "read")
	if s.count != 2 || s.value != 5010 {
		t.Fatalf("count=%d sum=%v", s.count, s.value)
	}
	if s.buckets != len(defaultBuckets) {
		t.Fatalf("buckets=%d want %d", s.buckets, len(defaultBuckets))
	}
}

func TestObserver_CustomBuckets(t *testing.T) {
	start(t)
	o := Observer("custom_seconds", "Custom", WithBuckets([]float64{1, 2, 3}))
	o(1.5)
	if s := mustFind(t, "go_app_custom_seconds"); s.buckets != 3 || s.count != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestGauge(t *testing.T) {
	start(t)
	g := Gauge("inflight", "In flight", WithLabels([]string{"pool"}))

	g.Inc("p")
	g.Inc("p")
	g.Dec("p")
	if got := mustFind(t, "go_app_inflight", "pool", "p").value; got != 1 {
		t.Fatalf("after inc/inc/dec: %v", got)
	}
	g.Add(4.5, "p")
	if got := mustFind(t, "go_app_inflight", "pool", "p").value; got != 5.5 {
		t.Fatalf("after add: %v", got)
	}
	g.Add(-10, "p") // gauges may go negative
	if got := mustFind(t, "go_app_inflight", "pool", "p").value; got != -4.5 {
		t.Fatalf("after negative add: %v", got)
	}
	g.Set(42, "p")
	if got := mustFind(t, "go_app_inflight", "pool", "p").value; got != 42 {
		t.Fatalf("after set: %v", got)
	}
}

func TestDeclareBeforeNew(t *testing.T) {
	// The documented pattern: metrics are package-level vars, New() runs later in main().
	resetState(t)
	c := Counter("early_total", "Declared early")
	g := Gauge("early_gauge", "Declared early")
	o := Observer("early_hist", "Declared early")

	addr := startNoReset(t)
	c(3)
	g.Set(9)
	o(1)

	body := scrape(t, addr)
	mustContain(t, body, "go_app_early_total 3")
	mustContain(t, body, "go_app_early_gauge 9")
	mustContain(t, body, "go_app_early_hist_count 1")
}

func TestSameNameSharesOneCollector(t *testing.T) {
	start(t)
	a := Counter("shared_total", "Shared")
	b := Counter("shared_total", "Shared") // second declaration hits AlreadyRegisteredError path
	a(1)
	b(2)
	if got := mustFind(t, "go_app_shared_total").value; got != 3 {
		t.Fatalf("got %v want 3", got)
	}
}

func TestDefaultPrefix(t *testing.T) {
	start(t)
	Counter("p_total", "x")(1)
	if _, ok := find(t, "go_app_p_total"); !ok {
		t.Fatal("default prefix go_app_ not applied")
	}
}

func TestWithPrefixOnNew(t *testing.T) {
	start(t, WithPrefix("billing"))
	Counter("p_total", "x")(1)
	if _, ok := find(t, "billing_p_total"); !ok {
		t.Fatal("prefix from New() not applied")
	}
}

func TestEmptyPrefixDropsLeadingSeparator(t *testing.T) {
	start(t, WithPrefix(""))
	Counter("bare_total", "x")(1)
	if _, ok := find(t, "bare_total"); !ok {
		t.Fatal("empty prefix should yield bare name")
	}
}

// ---- extension seam -------------------------------------------------------

func TestCustomProvider_Dispatch(t *testing.T) {
	resetState(t)
	f := &fakeProvider{}
	registerFake(t, 100, f)
	if err := New(100); err != nil {
		t.Fatal(err)
	}

	c := Counter("c", "h")
	o := Observer("o", "h")
	g := Gauge("g", "h")

	// nothing is requested from the provider until first use ...
	if len(f.counters)+len(f.observers)+len(f.gauges) != 0 {
		t.Fatal("provider consulted eagerly")
	}

	for i := 0; i < 5; i++ {
		c(1, "x")
		o(2, "y")
	}
	g.Inc("a")
	g.Dec("b")
	g.Add(3, "c")
	g.Set(4, "d")

	// ... and then exactly once per metric, however often it is used.
	if len(f.counters) != 1 || len(f.observers) != 1 || len(f.gauges) != 1 {
		t.Fatalf("lazy binding broken: %v %v %v", f.counters, f.observers, f.gauges)
	}
	if len(f.counted) != 5 || f.counted[0].v != 1 || f.counted[0].vals[0] != "x" {
		t.Fatalf("counter calls: %+v", f.counted)
	}
	if len(f.observed) != 5 || f.observed[4].v != 2 {
		t.Fatalf("observer calls: %+v", f.observed)
	}
	want := []string{"inc:a", "dec:b", "add:3:c", "set:4:d"}
	if strings.Join(f.gaugeOps, "|") != strings.Join(want, "|") {
		t.Fatalf("gauge ops: %v", f.gaugeOps)
	}
}

func TestCustomProvider_FirstUseRaceBindsOnce(t *testing.T) {
	resetState(t)
	f := &fakeProvider{}
	registerFake(t, 100, f)
	if err := New(100); err != nil {
		t.Fatal(err)
	}

	// the fake isn't thread-safe on purpose: sync.OnceValue must serialise GetCounter,
	// and -race will complain if it doesn't. Record under a lock.
	var mu sync.Mutex
	c := Counter("c", "h")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mu.Lock()
			defer mu.Unlock()
			c(1)
		}()
	}
	wg.Wait()
	if len(f.counters) != 1 {
		t.Fatalf("GetCounter called %d times", len(f.counters))
	}
}

func TestMetricStaysBoundToProviderItFirstUsed(t *testing.T) {
	// Documents current semantics: a metric binds to whichever provider is
	// current at FIRST USE, and keeps it after a later New().
	resetState(t)
	a, b := &fakeProvider{}, &fakeProvider{}
	registerFake(t, 100, a)
	registerFake(t, 101, b)

	_ = New(100)
	c := Counter("c", "h")
	c(1)
	_ = New(101)
	c(1)

	if len(a.counted) != 2 || len(b.counted) != 0 {
		t.Fatalf("a=%d b=%d", len(a.counted), len(b.counted))
	}
}

// ---- concurrency ----------------------------------------------------------

func TestConcurrentRecording(t *testing.T) {
	addr := start(t)
	m := NewPackage("conc").Method("Do")
	g := Gauge("conc_gauge", "g")

	const workers, perWorker = 16, 500
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				m.Success()
				m.Latency(time.Now())
				m.Error("e1")
				g.Inc()
			}
		}()
	}
	// scrape while writers are hammering, to exercise gather-vs-write locking
	for i := 0; i < 5; i++ {
		_ = scrape(t, addr)
	}
	wg.Wait()

	const total = workers * perWorker
	if got := mustFind(t, "go_app_method_counter_success_total", "method", "Do").value; got != total {
		t.Fatalf("success=%v", got)
	}
	if got := mustFind(t, "go_app_method_counter_errors_total", "error", "e1").value; got != total {
		t.Fatalf("errors=%v", got)
	}
	if got := mustFind(t, "go_app_method_duration_microseconds", "method", "Do").count; got != total {
		t.Fatalf("latency count=%v", got)
	}
	if got := mustFind(t, "go_app_conc_gauge").value; got != total {
		t.Fatalf("gauge=%v", got)
	}
}

func TestGauge_ReturnsFullyWiredOps(t *testing.T) {
	// GaugeOps is a plain struct of funcs; make sure the provider hands back a fully wired one.
	start(t)
	g := Gauge("wired", "w")
	if g.Inc == nil || g.Dec == nil || g.Add == nil || g.Set == nil {
		t.Fatalf("incomplete GaugeOps: %+v", g)
	}
	g.Inc() // must not panic
}

func TestMetricsEndpoint_OnlyServesGETMetrics(t *testing.T) {
	addr := start(t)
	base := "http://" + addr

	if code, _, _ := get(base + "/"); code != http.StatusNotFound {
		t.Fatalf("/ -> %d", code)
	}
	if code, _, _ := get(base + "/debug/pprof/"); code != http.StatusNotFound {
		t.Fatalf("pprof must not be exposed -> %d", code)
	}
	resp, err := httpClient.Post(base+"/metrics", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /metrics -> %d", resp.StatusCode)
	}
}

// ---- hardening: the host app must never be taken down ---------------------

func TestUseBeforeNewDoesNotPanic(t *testing.T) {
	cases := map[string]func(){
		"Counter":  func() { Counter("h1_total", "h")(1) },
		"Observer": func() { Observer("h1_hist", "h")(1) },
		"Gauge":    func() { g := Gauge("h1_gauge", "h"); g.Inc(); g.Dec(); g.Add(1); g.Set(1) },
		"Method":   func() { m := NewPackage("p").Method("m"); m.Success(); m.Error("x"); m.Latency(time.Now()) },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			resetState(t) // no provider: New() has not run
			if p := panicked(f); p != nil {
				t.Fatalf("panicked: %v", p)
			}
		})
	}
}

func TestSamplesBeforeNewAreDroppedAndLaterOnesRecorded(t *testing.T) {
	resetState(t)
	c := Counter("late_total", "h")
	g := Gauge("late_gauge", "h")
	c(100) // dropped: no provider yet
	g.Set(100)

	startNoReset(t)
	c(1)
	g.Set(5)

	if got := mustFind(t, "go_app_late_total").value; got != 1 {
		t.Fatalf("counter=%v, want 1 (pre-New sample dropped, post-New kept)", got)
	}
	if got := mustFind(t, "go_app_late_gauge").value; got != 5 {
		t.Fatalf("gauge=%v", got)
	}
}

func TestRejectedNewKeepsRunningProvider(t *testing.T) {
	addr := start(t)
	c := Counter("keep_total", "h")
	c(1)

	if err := New(Type(99)); err == nil {
		t.Fatal("expected error for unknown provider type")
	}

	body := scrape(t, addr) // still serving
	mustContain(t, body, "go_app_keep_total 1")
	c(1) // and still recording
	mustContain(t, scrape(t, addr), "go_app_keep_total 2")
}

func TestNoDataRaceOnCurrentProvider(t *testing.T) {
	start(t)

	var wg sync.WaitGroup
	done := make(chan struct{})

	wg.Add(1)
	go func() { // keeps re-configuring
		defer wg.Done()
		defer close(done)
		for i := 0; i < 10; i++ {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return
			}
			addr := l.Addr().String()
			l.Close()
			_ = New(Prometheus, WithAddress(addr))
		}
	}()

	wg.Add(1)
	go func() { // keeps touching brand-new metrics (each first use reads the provider)
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			Counter(fmt.Sprintf("h5_%d_total", i), "h")(1)
		}
	}()

	wg.Wait()
}

// countingProvider is a thread-safe fake that only counts how often it is asked for a counter.
type countingProvider struct {
	fakeProvider
	gets atomic.Int32
}

func (c *countingProvider) GetCounter(string, string, ...Option) func(float64, ...string) {
	c.gets.Add(1)
	return func(float64, ...string) {}
}

func TestConcurrentFirstUseBindsExactlyOnce(t *testing.T) {
	resetState(t)
	cp := &countingProvider{}
	providerMutex.Lock()
	providers[100] = cp
	providerMutex.Unlock()
	if err := New(100); err != nil {
		t.Fatal(err)
	}

	c := Counter("once_total", "h")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); c(1) }()
	}
	wg.Wait()

	if n := cp.gets.Load(); n != 1 {
		t.Fatalf("GetCounter called %d times, want 1", n)
	}
}

func TestNewReturnsListenError(t *testing.T) {
	resetState(t)

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	err = New(Prometheus, WithAddress(busy.Addr().String()))
	if err == nil || !strings.Contains(err.Error(), "listen on") {
		t.Fatalf("want a listen error, got %v", err)
	}
	if currentProvider.Load() != nil {
		t.Fatal("a provider that failed to listen must not become current")
	}
}

func TestNewReturnsOnlyOnceListening(t *testing.T) {
	resetState(t)
	addr := freeAddr(t)
	if err := New(Prometheus, WithAddress(addr)); err != nil {
		t.Fatal(err)
	}
	// no waitReady: the port is already bound when New returns
	if code, _, err := get("http://" + addr + "/metrics"); err != nil || code != 200 {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

func TestNewRecoversAfterListenError(t *testing.T) {
	resetState(t)
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	if err := New(Prometheus, WithAddress(busy.Addr().String())); err == nil {
		t.Fatal("expected error")
	}
	busy.Close()

	// same address is free again: a retry works and metrics flow
	addr := busy.Addr().String()
	if err := New(Prometheus, WithAddress(addr)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	Counter("retry_total", "h")(1)
	mustContain(t, scrape(t, addr), "go_app_retry_total 1")
}
