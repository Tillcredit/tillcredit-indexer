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

	var onboarder api.Onboarder
	if cfg.DemoEnabled {
		o, err := demo.New(rpc, st, cfg.NetworkPassphrase, cfg.DemoIssuerSecret, cfg.DemoAdminSecret, cfg.TokenAsset, cfg.InputVoucherID)
		if err != nil {
			return err
		}
		onboarder = o
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           api.New(st, cfg.CORSOrigins, onboarder).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      120 * time.Second,
	}
	errc := make(chan error, 2)
	go func() {
		errc <- ingest.New(rpc, st, cfg.ContractIDs(), cfg.StartLedger, cfg.PollInterval).Run(ctx)
	}()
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
