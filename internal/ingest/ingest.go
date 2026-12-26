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

// expiryMargin is how far past the oldest available ledger to resume after a gap.
const expiryMargin = 20

// Ingester polls contract events from Soroban RPC and stores them with their cursor.
type Ingester struct {
	rpc         *rpcclient.Client
	store       *store.Store
	contracts   []string
	startLedger uint32
	interval    time.Duration
	// OnRPCError, when set, is told the method of every failed RPC call.
	OnRPCError func(method string)
	// positionChecked is set once the position is known to be inside the retention window.
	positionChecked bool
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
	cursor, last, err := in.store.Cursor(ctx)
	if err != nil {
		return false, err
	}
	start, err := in.recoverPosition(ctx, &cursor, last)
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
		req.StartLedger = start
	} else {
		c, err := protocol.ParseCursor(cursor)
		if err != nil {
			return false, fmt.Errorf("parse saved cursor %q: %w", cursor, err)
		}
		req.Pagination.Cursor = &c
	}

	resp, err := in.rpc.GetEvents(ctx, req)
	if err != nil {
		in.rpcFailed(ctx, "getEvents")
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

// rpcFailed reports a failed call, unless it failed because the process is stopping.
func (in *Ingester) rpcFailed(ctx context.Context, method string) {
	if in.OnRPCError != nil && ctx.Err() == nil {
		in.OnRPCError(method)
	}
}

// recoverPosition checks the read position against the RPC server's oldest ledger, once per
// process start. Public RPC keeps about 7 days. After a longer outage, or on a new database,
// the position no longer exists and getEvents would fail forever. In that case ingestion
// resumes from the oldest ledger available and the gap is recorded. It returns the ledger to
// start from, which only matters while there is no cursor.
func (in *Ingester) recoverPosition(ctx context.Context, cursor *string, last int64) (uint32, error) {
	if in.positionChecked && *cursor != "" {
		return 0, nil
	}
	if *cursor == "" && in.startLedger == 0 {
		return 0, errors.New("START_LEDGER is required for the first run")
	}
	h, err := in.rpc.GetHealth(ctx)
	if err != nil {
		in.rpcFailed(ctx, "getHealth")
		return 0, fmt.Errorf("getHealth: %w", err)
	}
	// The next ledger to read: after the last one seen, or the configured start.
	next := max(int64(in.startLedger), last+1)
	oldest := int64(h.OldestLedger)
	if next >= oldest {
		in.positionChecked = true
		return uint32(next), nil //nolint:gosec // ledger sequences are uint32 on the network
	}
	// The oldest ledger can expire between this call and getEvents, so leave some room.
	resume := min(oldest+expiryMargin, int64(h.LatestLedger))
	skipped := resume - next
	slog.Warn("saved position is older than the RPC server keeps; events in the gap are missing",
		"from_ledger", next, "resume_ledger", resume, "skipped", skipped)
	if err := in.store.ResetCursor(ctx, skipped); err != nil {
		return 0, err
	}
	*cursor = ""
	in.startLedger = uint32(resume) //nolint:gosec // bounded by LatestLedger
	in.positionChecked = true
	return in.startLedger, nil
}
