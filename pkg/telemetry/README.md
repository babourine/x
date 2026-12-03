# 🔭 telemetry

**telemetry** is a tiny, provider-pluggable metrics package for Go services. Declare a counter, a gauge or a histogram anywhere (even at package level, before `main` has had its coffee), call `telemetry.New(...)` once, and a hardened little `/metrics` endpoint starts telling Prometheus how your app is feeling.

- 🪶 **Featherweight.** Three recorders (`Counter`, `Observer`, `Gauge`) plus one convenience wrapper (`Method`).
- 💤 **Lazy by design.** Metrics bind to the provider the first time they are used, so `var hits = telemetry.Counter(...)` at package level works.
- 🧘 **Never takes your app down.** Recording before `New`, wrong label counts, a bad bucket list: the sample is dropped, not panicked.
- 🛡️ **Server with manners.** Read-header, read, write and idle timeouts, capped header size, at most 4 concurrent scrapes, and only `GET /metrics` is routed.
- 🔌 **Pluggable.** Prometheus today; the `Provider` interface is the seam for tomorrow (see [Adding a provider](#-adding-a-provider)).
- 🏎️ **Fast path stays out of your way.** About 70 ns and 0 allocations for `Method.Success()` on a small sandbox VM.

> **Requires Go 1.27+.** `go.mod` pins `go 1.27.4`, and the Prometheus provider uses generic methods (new in 1.27) and `errors.AsType` (1.26).

---

## 🚀 Quick start

```go
package main

import (
	"context"
	"log"
	"time"

	"github.com/babourine/x/telemetry" // adjust to wherever this package lives
)

func main() {
	err := telemetry.New(telemetry.Prometheus,
		telemetry.WithPrefix("billing"),          // metric names start with billing_
		telemetry.WithAddress("127.0.0.1:9097"),  // see "Security notes" before using :9097
	)
	if err != nil {
		log.Fatal(err)
	}

	// graceful goodbye: lets an in-flight scrape finish
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = telemetry.Shutdown(ctx)
	}()

	// ... run your service ...
}
```

```console
$ curl -s localhost:9097/metrics | grep billing_
billing_method_counter_success_total{method="Charge",package="billing"} 41
billing_method_counter_errors_total{error="card_declined",method="Charge",package="billing"} 2
billing_method_duration_microseconds_bucket{method="Charge",package="billing",le="1000"} 37
...
```

---

## 🧰 The toolbox

### Counters, gauges and histograms

```go
var (
	bytesIn = telemetry.Counter("bytes_in_total", "Bytes received",
		telemetry.WithLabels([]string{"source"}))

	queueDepth = telemetry.Gauge("queue_depth", "Jobs waiting",
		telemetry.WithLabels([]string{"queue"}))

	payloadSize = telemetry.Observer("payload_bytes", "Payload sizes",
		telemetry.WithLabels([]string{"route"}),
		telemetry.WithBuckets([]float64{128, 1024, 8192, 65536}))
)

func handle(route string, n int) {
	bytesIn(float64(n), "uploads")  // label VALUES, same order as WithLabels
	payloadSize(float64(n), route)
	queueDepth.Inc("default")       // Inc / Dec / Add / Set
}
```

| Recorder | Signature | Notes |
|---|---|---|
| `Counter` | `func(v float64, labelValues ...string)` | only goes up. Negative values are a bug (see [Gotchas](#-gotchas-the-fine-print)). |
| `Observer` | `func(v float64, labelValues ...string)` | histogram. Default buckets are in **microseconds**, 25 µs → 5 s, 24 of them. |
| `Gauge` | `*GaugeOps{Inc, Dec, Add, Set}` | goes up, down and sideways. |

### `Method`: the "just tell me how this function is doing" kit

One declaration gives you latency, success count and error count, all labelled by `package` and `method`:

```go
var charge = telemetry.NewPackage("billing").Method("Charge")

func Charge(ctx context.Context, c Card) error {
	defer charge.Latency(time.Now()) // yes, time.Now() is evaluated right away; that's the point

	if err := gateway.Do(ctx, c); err != nil {
		charge.Error("gateway_error") // short, fixed CODE (not err.Error()!)
		return err
	}
	charge.Success()
	return nil
}
```

| Metric | Type | Labels |
|---|---|---|
| `<prefix>_method_duration_microseconds` | histogram | `package`, `method` |
| `<prefix>_method_counter_success_total` | counter | `package`, `method` |
| `<prefix>_method_counter_errors_total` | counter | `package`, `method`, `error` |

The default prefix is `go_app`. You almost certainly want `WithPrefix("your_service")`.

---

## 🎛️ Options

One `Option` type, but not every option applies everywhere:

| Option | Where it belongs | What it does |
|---|---|---|
| `WithAddress(addr)` | `New` | listen address. Default `:9097`. |
| `WithErrorLogger(l)` | `New` | gets handler and server errors (otherwise they vanish). |
| `WithPrefix(p)` | `New` | metric-name prefix. Default `go_app`. **Process-wide**; see Gotchas. |
| `WithBuckets(b)` | per metric | histogram buckets (copied, so mutate your slice freely). |
| `WithLabels(l)` | per metric | label *names*. Don't pass this to `Method`. |

---

## 🛡️ Security notes

What's already handled:

- ⏱️ **Slowloris-resistant**: `ReadHeaderTimeout` 2 s, `ReadTimeout`/`WriteTimeout` 15 s, `IdleTimeout` 30 s, header cap 64 KiB (tests prove the 2 s cut-off).
- 🚦 **Scrape pile-ups capped**: `MaxRequestsInFlight: 4`, 10 s handler timeout.
- 🗺️ **Tiny attack surface**: only `GET /metrics` is routed. No pprof, no root page, POST gets 405.

What's on you:

- 🌐 **`:9097` means every network interface.** There's no auth and no TLS. Bind to loopback (`127.0.0.1:9097`) or put a NetworkPolicy / firewall / sidecar in front. In containers you will typically want `:9097` plus a policy that only lets your Prometheus in.
- 🕵️ **Metrics are public text.** Anything in a label value is readable by anyone who can reach the port. Never put user input, IDs, hostnames or raw `err.Error()` strings in labels.
- 💥 **Unbounded label values = unbounded memory.** Every new label value is a new time series, forever. Keep `Method.Error` tags to a small fixed set.

---

## 🔌 Adding a provider

The seam is this interface (`provider.go`):

```go
type Provider interface {
	Init(*options) error
	Shutdown(context.Context) error
	Close() error
	GetObserver(name, help string, opts ...Option) func(float64, ...string)
	GetCounter(name, help string, opts ...Option) func(float64, ...string)
	GetGauge(name, help string, opts ...Option) *GaugeOps
}
```

The recipe, for now **inside this package** (a provider must also never panic the host: drop bad samples, report setup problems once; see how `prometheus.go` does it):

1. Create `otel.go` (or `statsd.go`, or whatever strikes your fancy) with a type that implements `Provider`.
2. Add a constant in `telemetry.go`: `Prometheus Type = iota + 1` → add `OpenTelemetry` below it.
3. Add it to the `providers` map.
4. That's it: `telemetry.New(telemetry.OpenTelemetry, ...)` now works and no call site changes.

`fakeProvider` in `helpers_test.go` is a complete, recording example you can copy as a starting point.

> Providers can't live in *other* packages yet because `Init` takes the unexported `*options`. The proposed fix (export it, add `Register`) is written up in `TestWantProviderIsImplementableOutsidePackage`.

---

## 🧪 Testing

```console
go test -race ./...                       # full suite; runs in a few seconds
go test -run xxx -bench . -benchmem       # hot-path numbers
```

- **Behaviour tests** cover every file, including real HTTP scrapes, concurrency, the slowloris cut-off and a fake provider that proves the extension seam.
- **`hardening_test.go`** locks in the "never panic the host" guarantees, including a `New`-vs-first-use race test (that's what `-race` is for).
- **`TestWant*`** tests encode changes we'd *like* to make: each one has a comment saying WHAT (commented-out code) and WHY. By default an unmet wish is reported as a `SKIP` so CI stays green; set `TELEMETRY_WANT=1` to turn them into failures. A wish that's already satisfied just passes, so they graduate on their own once you implement the change.
- Tests run sequentially on purpose: the package owns a few process-wide singletons, and `resetState` swaps in a private Prometheus registry for each test.

---

## 🗺️ How it fits together

```
 your code ──► Counter / Observer / Gauge / Method        (lazy closures)
                          │  first use
                          ▼
                 currentProvider  (set by New)
                          │
                          ▼
              prometheusProvider ──► *Vec registered in the default registry
                          │
                          ▼
              http.Server  GET /metrics  ◄── Prometheus scrapes here
```

---

## 🙏 Credits

Inspired by [hladush/go-telemetry](https://github.com/hladush/go-telemetry) and built on the shoulders of [`prometheus/client_golang`](https://github.com/prometheus/client_golang), which does all the actual hard work while we take the bows. 🎩
