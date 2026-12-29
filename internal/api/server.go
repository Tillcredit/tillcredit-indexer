// Package api serves the read-only JSON API (plus the testnet onboarding endpoint).
package api

import (
	_ "embed" // openapi.json
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Tillcredit/tillcredit-indexer/internal/metrics"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

// Onboarder is implemented by the demo package. Nil disables POST /v1/demo/onboard.
type Onboarder interface {
	Onboard(r *http.Request, address string) (any, error)
}

// Options configures a Server. Only Origins is needed for a read-only API.
type Options struct {
	// Origins lists the browser origins allowed to call the API.
	Origins []string
	// Contracts are the indexed contract ids, written into /v1/export.
	Contracts []string
	// Demo enables POST /v1/demo/onboard when set.
	Demo Onboarder
	// DemoPerIP and DemoTotal cap onboardings per hour. Zero means 3 and 60.
	DemoPerIP, DemoTotal int
	// Reconciliation returns the last comparison with the contracts, or nil.
	Reconciliation func() *store.Reconciliation
	// Metrics enables GET /metrics when set.
	Metrics *metrics.Metrics
}

// Server wires handlers to the store.
type Server struct {
	store *store.Store
	opt   Options
	limit *limiter
}

// New returns a Server that reads from st.
func New(st *store.Store, opt Options) *Server {
	if opt.DemoPerIP == 0 {
		opt.DemoPerIP = 3
	}
	if opt.DemoTotal == 0 {
		opt.DemoTotal = 60
	}
	return &Server{store: st, opt: opt, limit: newLimiter(opt.DemoPerIP, opt.DemoTotal, time.Hour)}
}

//go:embed openapi.json
var openAPI []byte

// Handler builds the router.
func (s *Server) Handler() http.Handler { return s.router() }

func (s *Server) router() chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer, s.cors, s.observe)
	r.Use(middleware.Timeout(20 * time.Second))

	r.Get("/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "tillcredit-indexer", "docs": "https://github.com/Tillcredit/tillcredit-indexer", "openapi": "/v1/openapi.json"})
	})
	r.Route("/v1", func(r chi.Router) {
		r.Get("/health", s.health)
		r.Get("/stats", s.stats)
		r.Get("/stats/daily", s.statsDaily)
		r.Get("/activity", s.activity)
		r.Get("/farmers/{address}", s.farmer)
		r.Get("/dealers", s.dealers)
		r.Get("/dealers/{address}/redemptions", s.dealerRedemptions)
		r.Get("/funders/{address}", s.funder)
		r.Get("/withdrawals", s.withdrawals)
		r.Get("/export", s.export)
		r.Get("/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(openAPI)
		})
		r.Get("/lots", s.lots)
		r.Get("/lots/{id}", s.lot)
		if s.opt.Demo != nil {
			r.Post("/demo/onboard", s.onboard)
		}
	})
	if s.opt.Metrics != nil {
		r.Method(http.MethodGet, "/metrics", s.opt.Metrics.Handler())
	}
	r.Route("/v2", func(r chi.Router) {
		r.Get("/activity", s.activityV2)
		r.Get("/lots", s.lotsV2)
	})
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route")
	})
	return r
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (slices.Contains(s.opt.Origins, origin) || slices.Contains(s.opt.Origins, "*")) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// observe logs and measures every request.
func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		if s.opt.Metrics != nil {
			s.opt.Metrics.ObserveHTTP(r.Method, chi.RouteContext(r.Context()).RoutePattern(), ww.Status(), time.Since(start))
		}
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(),
			"ms", time.Since(start).Milliseconds(), "req_id", middleware.GetReqID(r.Context()))
	})
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("encode response", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]apiError{"error": {Code: code, Message: msg}})
}

// fail maps store errors to responses without leaking internals.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	slog.Error("request failed", "path", r.URL.Path, "err", err, "req_id", middleware.GetReqID(r.Context()))
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}
