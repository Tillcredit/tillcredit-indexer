package ingest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/Tillcredit/tillcredit-indexer/internal/db"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

const schema = "tc_test_ingest"

// fakeRPC answers getHealth and getEvents and records what it was asked for.
type fakeRPC struct {
	mu       sync.Mutex
	oldest   uint32
	latest   uint32
	page     protocol.GetEventsResponse
	fail     bool
	requests []protocol.GetEventsRequest
}

func (f *fakeRPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req struct {
		ID     any             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	switch {
	case f.fail:
		out["error"] = map[string]any{"code": -32000, "message": "node is behind"}
	case req.Method == "getHealth":
		out["result"] = protocol.GetHealthResponse{Status: "healthy", OldestLedger: f.oldest, LatestLedger: f.latest}
	default:
		var p protocol.GetEventsRequest
		if err := json.Unmarshal(req.Params, &p); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.requests = append(f.requests, p)
		out["result"] = f.page
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeRPC) last() protocol.GetEventsRequest { return f.requests[len(f.requests)-1] }

func setup(t *testing.T) (*fakeRPC, *store.Store, func(start uint32) *Ingester) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, schema); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)

	raw, err := os.ReadFile("../events/testdata/testnet_events.json")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeRPC{oldest: 6_000_000, latest: 6_200_000}
	if err := json.Unmarshal(raw, &fake.page); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := rpcclient.NewClient(srv.URL, srv.Client())
	t.Cleanup(func() { _ = client.Close() })
	return fake, st, func(start uint32) *Ingester {
		return New(client, st, []string{"C"}, start, time.Millisecond)
	}
}

func step(t *testing.T, in *Ingester) {
	t.Helper()
	if _, err := in.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestResumesFromSavedCursorAfterRestart(t *testing.T) {
	fake, st, newIngester := setup(t)
	step(t, newIngester(6_128_690))
	if got := fake.last().StartLedger; got != 6_128_690 {
		t.Fatalf("first request starts at %d", got)
	}

	// A new process must continue from the cursor, not from START_LEDGER.
	step(t, newIngester(6_128_690))
	req := fake.last()
	if req.StartLedger != 0 || req.Pagination.Cursor == nil || req.Pagination.Cursor.String() != fake.page.Cursor {
		t.Fatalf("did not resume from cursor: %+v", req)
	}
	// The same page came back; nothing may be counted twice.
	stats, err := st.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.RedeemedTotal != "2000000000" {
		t.Fatalf("redelivered page changed totals: %+v", stats)
	}
}

func TestRPCErrorKeepsPosition(t *testing.T) {
	fake, st, newIngester := setup(t)
	in := newIngester(6_128_690)
	step(t, in)
	before, _, _ := st.Cursor(context.Background())
	fake.fail = true
	var failed []string
	in.OnRPCError = func(method string) { failed = append(failed, method) }
	if _, err := in.Step(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if len(failed) != 1 || failed[0] != "getEvents" {
		t.Fatalf("reported failures: %v", failed)
	}
	after, _, _ := st.Cursor(context.Background())
	if before == "" || before != after {
		t.Fatalf("cursor moved from %q to %q", before, after)
	}
	fake.fail = false
	step(t, in)
}

func TestNewDatabaseStartsAtOldestLedgerWhenStartHasExpired(t *testing.T) {
	fake, st, newIngester := setup(t)
	fake.oldest = 6_150_000
	step(t, newIngester(6_128_690))
	want := uint32(6_150_000 + expiryMargin)
	if got := fake.last().StartLedger; got != want {
		t.Fatalf("start %d want %d", got, want)
	}
	h, err := st.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.SkippedLedgers != int64(want-6_128_690) {
		t.Fatalf("gap not reported: %+v", h)
	}
}

func TestLongOutageSkipsToOldestLedger(t *testing.T) {
	fake, st, newIngester := setup(t)
	step(t, newIngester(6_128_690))
	_, last, _ := st.Cursor(context.Background())

	// Down for longer than the retention window.
	fake.oldest, fake.latest = 7_000_000, 7_120_960
	step(t, newIngester(6_128_690))
	req := fake.last()
	if req.StartLedger != 7_000_000+expiryMargin {
		t.Fatalf("did not skip the gap: %+v", req)
	}
	h, _ := st.Health(context.Background())
	if h.SkippedLedgers != 7_000_000+expiryMargin-(last+1) {
		t.Fatalf("gap wrong: %+v (last %d)", h, last)
	}
}

func TestFirstRunNeedsStartLedger(t *testing.T) {
	_, _, newIngester := setup(t)
	if _, err := newIngester(0).Step(context.Background()); err == nil {
		t.Fatal("want an error")
	}
}
