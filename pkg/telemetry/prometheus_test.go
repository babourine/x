package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func TestPrometheusInit_ServesTextExposition(t *testing.T) {
	addr := start(t)
	Counter("expo_total", "Exposition")(1)

	resp, err := httpClient.Get("http://" + addr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("content-type=%q", ct)
	}
	if !strings.Contains(string(body), "go_app_expo_total 1") {
		t.Fatalf("body:\n%s", body)
	}
}

func TestPrometheusInit_InstrumentsItsOwnHandler(t *testing.T) {
	addr := start(t)
	_ = scrape(t, addr) // the second scrape reports the first
	mustContain(t, scrape(t, addr), "promhttp_metric_handler_requests_total")
}

func TestPrometheusInit_ErrorLoggerIsWired(t *testing.T) {
	resetState(t)
	var buf bytes.Buffer
	l := log.New(&buf, "", 0)

	p := &prometheusProvider{}
	if err := p.Init(combineOptions(WithAddress(freeAddr(t)), WithErrorLogger(l))); err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if p.server.ErrorLog != l {
		t.Fatal("server.ErrorLog not set to the provided logger")
	}
}

func TestPrometheusInit_NoLoggerLeavesDefault(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}
	if err := p.Init(combineOptions(WithAddress(freeAddr(t)))); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.server.ErrorLog != nil {
		t.Fatal("ErrorLog should be nil without WithErrorLogger")
	}
}

func TestPrometheusInit_UsesServerHardening(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}
	addr := freeAddr(t)
	if err := p.Init(combineOptions(WithAddress(addr))); err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if p.server.Addr != addr {
		t.Fatalf("addr=%q", p.server.Addr)
	}
	if p.server.ReadHeaderTimeout == 0 || p.server.ReadTimeout == 0 || p.server.WriteTimeout == 0 || p.server.IdleTimeout == 0 {
		t.Fatalf("a timeout is unset: %+v", p.server)
	}
}

func TestPrometheusShutdownAndClose_NilServer(t *testing.T) {
	p := &prometheusProvider{}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPrometheusShutdown_FreesThePort(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}
	addr := freeAddr(t)
	if err := p.Init(combineOptions(WithAddress(addr))); err != nil {
		t.Fatal(err)
	}
	waitReady(t, addr)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	// the same address can be bound again immediately
	p2 := &prometheusProvider{}
	if err := p2.Init(combineOptions(WithAddress(addr))); err != nil {
		t.Fatal(err)
	}
	defer p2.Close()
	waitReady(t, addr)
}

func TestPrometheusShutdown_NeverHangsOnCancelledContext(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}
	addr := freeAddr(t)
	if err := p.Init(combineOptions(WithAddress(addr))); err != nil {
		t.Fatal(err)
	}
	waitReady(t, addr)

	// An already-expired context must make Shutdown return promptly with ctx error
	// only if connections are active; with none it simply succeeds. Either is fine,
	// but it must never hang.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- p.Shutdown(ctx) }()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown hung")
	}
	_ = p.Close()
}

// ---- lazy vec / track / flush ---------------------------------------------

func TestPrometheusProvider_RegistersOnFirstUse(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}
	p.started = true

	c := p.GetCounter("first_use_total", "x", WithLabels([]string{"a"}))
	// track() ran vec() immediately because the provider is started => registered now,
	// before any value was recorded.
	if !isRegistered(t, "go_app_first_use_total", []string{"a"}) {
		t.Fatal("collector should be registered after GetCounter on a started provider")
	}
	c(1, "x")
	mustFind(t, "go_app_first_use_total", "a", "x")
}

func TestPrometheusProvider_PendingUntilInit(t *testing.T) {
	resetState(t)
	p := &prometheusProvider{}

	_ = p.GetCounter("pending_total", "x", WithLabels([]string{"a"}))
	_ = p.GetObserver("pending_hist", "x", WithLabels([]string{"a"}))
	_ = p.GetGauge("pending_gauge", "x", WithLabels([]string{"a"}))

	if len(p.pending) != 3 || p.started {
		t.Fatalf("pending=%d started=%v", len(p.pending), p.started)
	}
	if isRegistered(t, "go_app_pending_total", []string{"a"}) {
		t.Fatal("must not register before Init")
	}

	if err := p.Init(combineOptions(WithAddress(freeAddr(t)))); err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if len(p.pending) != 0 || !p.started {
		t.Fatalf("flush did not drain: pending=%d started=%v", len(p.pending), p.started)
	}
	if !isRegistered(t, "go_app_pending_total", []string{"a"}) {
		t.Fatal("pending collector not registered by flush")
	}
}

func TestTrackFlush_OrderAndIdempotence(t *testing.T) {
	p := &prometheusProvider{}
	var order []int
	for i := 0; i < 3; i++ {
		p.track(func() { order = append(order, i) })
	}
	if len(order) != 0 {
		t.Fatal("must queue until flush")
	}
	p.flush()
	p.flush() // second flush is a no-op
	p.track(func() { order = append(order, 99) })

	want := []int{0, 1, 2, 99}
	if len(order) != len(want) {
		t.Fatalf("order=%v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order=%v want %v", order, want)
		}
	}
}

func TestTrackFlush_ConcurrentEveryInitRunsOnce(t *testing.T) {
	p := &prometheusProvider{}
	var ran atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.track(func() { ran.Add(1) })
		}()
		if i == 50 {
			wg.Add(1)
			go func() { defer wg.Done(); p.flush() }()
		}
	}
	wg.Wait()
	if ran.Load() != 100 {
		t.Fatalf("ran=%d, want 100", ran.Load())
	}
}

// ---- registerPrometheusCollector ------------------------------------------

func TestRegisterPrometheusCollector_FirstWins(t *testing.T) {
	resetState(t)
	opts := prometheus.CounterOpts{Name: "dup_total", Help: "x"}

	first, err := registerPrometheusCollector(prometheus.NewCounterVec(opts, []string{"a"}))
	if err != nil {
		t.Fatal(err)
	}
	second, err := registerPrometheusCollector(prometheus.NewCounterVec(opts, []string{"a"}))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("duplicate registration must return the already-registered collector")
	}
}

func TestRegisterPrometheusCollector_DistinctNamesAreDistinct(t *testing.T) {
	resetState(t)
	a, _ := registerPrometheusCollector(prometheus.NewGauge(prometheus.GaugeOpts{Name: "a", Help: "x"}))
	b, _ := registerPrometheusCollector(prometheus.NewGauge(prometheus.GaugeOpts{Name: "b", Help: "x"}))
	if a == b {
		t.Fatal("different collectors must not alias")
	}
}

func TestRegisterPrometheusCollector_ErrorsInsteadOfPanicking(t *testing.T) {
	resetState(t)

	// same descriptor, different collector type
	if _, err := registerPrometheusCollector(prometheus.NewCounterVec(prometheus.CounterOpts{Name: "clash", Help: "x"}, nil)); err != nil {
		t.Fatal(err)
	}
	got, err := registerPrometheusCollector(prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "clash", Help: "x"}, nil))
	if err == nil || got != nil || !strings.Contains(err.Error(), "already registered as") {
		t.Fatalf("type clash: got=%v err=%v", got, err)
	}

	// invalid descriptor
	got2, err := registerPrometheusCollector(prometheus.NewCounterVec(prometheus.CounterOpts{Name: "bad", Help: "x"}, []string{"__name__"}))
	if err == nil || got2 != nil {
		t.Fatalf("reserved label: got=%v err=%v", got2, err)
	}
}

func TestBuildAndRegister_RecoversConstructionPanic(t *testing.T) {
	resetState(t)
	c, err := buildAndRegister(func(o *Options) *prometheus.HistogramVec {
		panic("boom")
	}, combineOptions())
	if err == nil || c != nil || err.Error() != "boom" {
		t.Fatalf("c=%v err=%v", c, err)
	}
}

func TestPrometheusGetters_RealRegistryRoundTrip(t *testing.T) {
	// Provider used directly, as a third-party extension author would.
	resetState(t)
	p := &prometheusProvider{}
	if err := p.Init(combineOptions(WithAddress(freeAddr(t)))); err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	p.GetCounter("rt_c_total", "c")(2)
	p.GetObserver("rt_h", "h", WithBuckets([]float64{1}))(0.5)
	g := p.GetGauge("rt_g", "g")
	g.Set(7)

	if mustFind(t, "go_app_rt_c_total").value != 2 {
		t.Fatal("counter")
	}
	if s := mustFind(t, "go_app_rt_h"); s.count != 1 || s.buckets != 1 {
		t.Fatalf("hist %+v", s)
	}
	if mustFind(t, "go_app_rt_g").value != 7 {
		t.Fatal("gauge")
	}
}

// isRegistered reports whether a collector with this fq-name and variable labels
// is already present in the default registry (probing via a duplicate Register).
func isRegistered(t *testing.T, fqName string, labels []string) bool {
	t.Helper()
	err := prometheus.Register(prometheus.NewCounterVec(prometheus.CounterOpts{Name: fqName, Help: "x"}, labels))
	var are prometheus.AlreadyRegisteredError
	return errors.As(err, &are)
}

// ---- bad input never panics the host ---------------------------------------

func TestBadInputNeverPanics(t *testing.T) {
	cases := map[string]func(){
		"counter label count mismatch": func() { Counter("h2_a_total", "h", WithLabels([]string{"a"}))(1) },
		"observer label count mismatch": func() {
			Observer("h2_a_hist", "h", WithLabels([]string{"a"}))(1, "x", "y")
		},
		"gauge label count mismatch": func() {
			g := Gauge("h2_a_gauge", "h", WithLabels([]string{"a"}))
			g.Inc()
			g.Dec("x", "y")
			g.Add(1)
			g.Set(1)
		},
		"negative counter delta":    func() { Counter("h2_b_total", "h")(-1) },
		"unsorted buckets":          func() { Observer("h2_c", "h", WithBuckets([]float64{5, 1}))(1) },
		"reserved label name":       func() { Counter("h2_e_total", "h", WithLabels([]string{"__name__"}))(1, "x") },
		"invalid UTF-8 metric name": func() { Counter("bad\xffname_total", "h")(1) },
		"same name different type": func() {
			Counter("h2_d", "h")(1)
			Gauge("h2_d", "h").Inc()
			Observer("h2_d", "h")(1)
		},
		"Method WithLabels overrides built-in labels": func() {
			m := NewPackage("p").Method("m", WithLabels([]string{"only_one"}))
			m.Success()
			m.Error("e")
			m.Latency(time.Now())
		},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			start(t)
			if p := panicked(f); p != nil {
				t.Fatalf("panicked: %v", p)
			}
		})
	}
}

func TestBadInputIsDroppedAndGoodMetricsKeepWorking(t *testing.T) {
	start(t)

	neg := Counter("drop_neg_total", "h")
	neg(2)
	neg(-1) // dropped
	neg(3)
	if got := mustFind(t, "go_app_drop_neg_total").value; got != 5 {
		t.Fatalf("got %v want 5", got)
	}

	mis := Counter("drop_mis_total", "h", WithLabels([]string{"a"}))
	mis(1, "ok")
	mis(1)           // too few label values: dropped
	mis(1, "x", "y") // too many: dropped
	if n := len(samples(t, "go_app_drop_mis_total")); n != 1 {
		t.Fatalf("series=%d, want only the valid one", n)
	}
}

func TestBrokenMetricIsReportedOnceToErrorLogger(t *testing.T) {
	var buf bytes.Buffer
	start(t, WithErrorLogger(log.New(&buf, "", 0)))

	c := Counter("h3_total", "h", WithLabels([]string{"__name__"}))
	for i := 0; i < 5; i++ {
		c(1, "x") // every call is a silent no-op
	}
	Observer("h3_hist", "h", WithBuckets([]float64{3, 2}))(1)

	out := buf.String()
	if n := strings.Count(out, `metric "h3_total" disabled`); n != 1 {
		t.Fatalf("want exactly one report for h3_total, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, `metric "h3_hist" disabled`) || !strings.Contains(out, "increasing order") {
		t.Fatalf("construction panic not reported:\n%s", out)
	}
	if _, ok := find(t, "go_app_h3_total"); ok {
		t.Fatal("a broken metric must not appear")
	}
}

func TestBrokenMetricWithoutLoggerIsSilent(t *testing.T) {
	start(t)
	if p := panicked(func() { Counter("h4_total", "h", WithLabels([]string{"__name__"}))(1, "x") }); p != nil {
		t.Fatal(p)
	}
}
