// Package ingest polls Soroban RPC getEvents for the TillCredit contracts and stores every
// page together with the cursor that follows it.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

// PageSize is the getEvents limit per request.
const PageSize = 200

// Ingester polls the RPC server for events from the configured contracts and applies them to the Store.
type Ingester struct {
	rpc         *rpcclient.Client
	store       *store.Store
	contracts   []string
	startLedger uint32
	interval    time.Duration
}

// New returns an Ingester that polls rpc every interval for events from contracts, starting at startLedger.
func New(rpc *rpcclient.Client, st *store.Store, contracts []string, startLedger uint32, interval time.Duration) *Ingester {
	return &Ingester{rpc: rpc, store: st, contracts: contracts, startLedger: startLedger, interval: interval}
}

// Run polls until ctx is cancelled. Transient RPC or database errors are logged and retried
// with backoff; they never stop the process.
func (in *Ingester) Run(ctx context.Context) error {
	backoff := in.interval
	for {
		full, err := in.Step(ctx)
		wait := in.interval
		switch {
		case errors.Is(err, context.Canceled):
			return nil
		case err != nil:
			slog.Error("ingest step failed", "err", err, "retry_in", backoff)
			wait = backoff
			if backoff < time.Minute {
				backoff *= 2
			}
		default:
			backoff = in.interval
			if full {
				wait = 0 // more pages waiting: fetch the next one right away
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// Step fetches and stores one page. It reports whether the page was full.
func (in *Ingester) Step(ctx context.Context) (bool, error) {
	cursor, _, err := in.store.Cursor(ctx)
	if err != nil {
		return false, err
	}
	req := protocol.GetEventsRequest{
		Filters: []protocol.EventFilter{{
			EventType:   protocol.EventTypeSet{protocol.EventTypeContract: nil},
			ContractIDs: in.contracts,
		}},
		Pagination: &protocol.PaginationOptions{Limit: PageSize},
	}
	if cursor == "" {
		if in.startLedger == 0 {
			return false, errors.New("START_LEDGER is required for the first run")
		}
		req.StartLedger = in.startLedger
	} else {
		c, err := protocol.ParseCursor(cursor)
		if err != nil {
			return false, fmt.Errorf("parse saved cursor %q: %w", cursor, err)
		}
		req.Pagination.Cursor = &c
	}

	resp, err := in.rpc.GetEvents(ctx, req)
	if err != nil {
		return false, fmt.Errorf("getEvents: %w", err)
	}

	decoded := make([]events.Event, 0, len(resp.Events))
	for _, e := range resp.Events {
		ev, ok, err := events.Decode(e)
		if err != nil {
			return false, err
		}
		if ok {
			decoded = append(decoded, ev)
		}
	}
	applied, err := in.store.ApplyPage(ctx, decoded, resp.Cursor, int64(resp.LatestLedger))
	if err != nil {
		return false, err
	}
	if applied > 0 {
		slog.Info("events applied", "applied", applied, "page", len(resp.Events), "latest_ledger", resp.LatestLedger)
	}
	return len(resp.Events) == PageSize, nil
}
