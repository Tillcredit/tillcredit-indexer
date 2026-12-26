// Command indexer ingests TillCredit contract events into Postgres and serves the JSON API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"

	"github.com/Tillcredit/tillcredit-indexer/internal/api"
	"github.com/Tillcredit/tillcredit-indexer/internal/config"
	"github.com/Tillcredit/tillcredit-indexer/internal/db"
	"github.com/Tillcredit/tillcredit-indexer/internal/demo"
	"github.com/Tillcredit/tillcredit-indexer/internal/ingest"
	"github.com/Tillcredit/tillcredit-indexer/internal/metrics"
	"github.com/Tillcredit/tillcredit-indexer/internal/reconcile"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("indexer stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	schema := db.SchemaFor(cfg.ContractIDs())
	pool, err := db.Connect(ctx, cfg.DatabaseURL, schema)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, schema); err != nil {
		return err
	}
	st := store.New(pool)
	rpc := rpcclient.NewClient(cfg.RPCURL, &http.Client{Timeout: 30 * time.Second})
	defer func() { _ = rpc.Close() }()

	if cfg.SnapshotURL != "" {
		restore(ctx, st, cfg.SnapshotURL, cfg.ContractIDs())
	}
	rec := reconcile.New(reconcile.RPC{Client: rpc}, st, cfg.CreditPoolID, cfg.InputVoucherID)

	mx := metrics.New(st, rec.Last)
	var onboarder api.Onboarder
	if cfg.DemoEnabled {
		o, err := demo.New(rpc, st, cfg.NetworkPassphrase, cfg.DemoIssuerSecret, cfg.DemoAdminSecret, cfg.TokenAsset, cfg.InputVoucherID)
		if err != nil {
			return err
		}
		onboarder = o
	}

	srv := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Port),
		Handler: api.New(st, api.Options{
			Origins: cfg.CORSOrigins, Contracts: cfg.ContractIDs(), Demo: onboarder,
			DemoPerIP: cfg.DemoPerIP, DemoTotal: cfg.DemoTotal, Reconciliation: rec.Last, Metrics: mx,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      120 * time.Second,
	}
	ing := ingest.New(rpc, st, cfg.ContractIDs(), cfg.StartLedger, cfg.PollInterval)
	ing.OnRPCError = mx.RPCError
	errc := make(chan error, 2)
	go func() {
		errc <- ing.Run(ctx)
	}()
	if cfg.ReconcileInterval > 0 {
		go rec.Run(ctx, cfg.ReconcileInterval)
	}
	go func() {
		slog.Info("listening", "port", cfg.Port, "demo", cfg.DemoEnabled)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
	case err := <-errc:
		if err != nil {
			return err
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// restore fills an empty database from a published snapshot, so a replaced database keeps the
// history that public RPC servers have dropped. A failure is logged, not fatal: ingestion still
// works from the oldest ledger available, and /v1/health reports the gap.
func restore(ctx context.Context, st *store.Store, url string, contracts []string) {
	if _, last, err := st.Cursor(ctx); err != nil || last > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	n, err := func() (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("snapshot: HTTP %d", res.StatusCode)
		}
		return st.Import(ctx, res.Body, contracts)
	}()
	if err != nil {
		slog.Error("snapshot not restored", "err", err, "events", n)
		return
	}
	slog.Info("snapshot restored", "events", n)
}
