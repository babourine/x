package telemetry

import (
	"net/http"
	"time"
)

const (
	defaultReadTimeout       = 15        // seconds
	defaultWriteTimeout      = 15        // seconds
	defaultIdleTimeout       = 30        // seconds
	defaultReadHeaderTimeout = 2         // seconds
	defaultMaxHeaderBytes    = 64 * 1024 // 64kb
)

func newServer(o *options, mux *http.ServeMux) *http.Server {
	return &http.Server{
		Addr:              o.address,
		Handler:           mux,
		ReadHeaderTimeout: defaultReadHeaderTimeout * time.Second,
		ReadTimeout:       defaultReadTimeout * time.Second,
		WriteTimeout:      defaultWriteTimeout * time.Second,
		IdleTimeout:       defaultIdleTimeout * time.Second,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}
}
