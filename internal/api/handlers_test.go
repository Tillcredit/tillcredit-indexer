package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/Tillcredit/tillcredit-indexer/internal/db"
	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

// These tests need a disposable Postgres: TEST_DATABASE_URL=postgres://… go test ./...
// The schema is dropped and recreated on every run.
func setup(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)

	// Real testnet events, then a synthetic payment and payout for the same lot.
	raw, err := os.ReadFile("../events/testdata/testnet_events.json")
	if err != nil {
		t.Fatal(err)
	}
	var resp protocol.GetEventsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	var evs []events.Event
	for _, e := range resp.Events {
		ev, ok, err := events.Decode(e)
		if err != nil || !ok {
			t.Fatalf("fixture %s: ok=%v err=%v", e.ID, ok, err)
		}
		evs = append(evs, ev)
	}
	if _, err := st.ApplyPage(ctx, evs, resp.Cursor, int64(resp.LatestLedger)); err != nil {
		t.Fatal(err)
	}
	// Applying the same page twice must change nothing.
	n, err := st.ApplyPage(ctx, evs, resp.Cursor, int64(resp.LatestLedger))
	if err != nil || n != 0 {
		t.Fatalf("re-apply: n=%d err=%v", n, err)
	}

	srv := httptest.NewServer(New(st, []string{"https://tillcredit.github.io"}, nil).Handler())
	t.Cleanup(srv.Close)
	return srv, st
}

func get(t *testing.T, srv *httptest.Server, path string, out any) int {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("%s: decode: %v", path, err)
		}
	}
	return res.StatusCode
}

func TestReadEndpointsOnRealEvents(t *testing.T) {
	srv, _ := setup(t)

	var stats store.Stats
	if code := get(t, srv, "/v1/stats", &stats); code != 200 {
		t.Fatalf("stats %d", code)
	}
	if stats.Farmers != 4 || stats.Dealers != 1 || stats.Funders != 2 || stats.RedeemedTotal != "2000000000" {
		t.Fatalf("stats wrong: %+v", stats)
	}

	var dealers []store.Dealer
	get(t, srv, "/v1/dealers", &dealers)
	if len(dealers) != 1 || dealers[0].Redemptions != 4 || dealers[0].RedeemedTotal != "2000000000" {
		t.Fatalf("dealers wrong: %+v", dealers)
	}

	var lots []store.Lot
	get(t, srv, "/v1/lots?status=open", &lots)
	if len(lots) != 1 || lots[0].TotalKg != "2000" || lots[0].Crop != "maize" {
		t.Fatalf("lots wrong: %+v", lots)
	}

	var lot store.LotDetail
	if code := get(t, srv, "/v1/lots/1", &lot); code != 200 || len(lot.Deliveries) != 4 {
		t.Fatalf("lot detail wrong: %d %+v", code, lot)
	}
	farmer := lot.Deliveries[0].Farmer

	var hist store.FarmerHistory
	get(t, srv, "/v1/farmers/"+farmer, &hist)
	if hist.CreditLine == nil || hist.CreditLine.InterestBps != 800 || len(hist.Redemptions) != 1 || hist.CreditLine.Drawn != "500000000" {
		t.Fatalf("farmer wrong: %+v", hist)
	}

	var act []store.Activity
	get(t, srv, "/v1/activity?limit=5", &act)
	if len(act) != 5 {
		t.Fatalf("activity len %d", len(act))
	}

	var h store.Health
	if get(t, srv, "/v1/health", &h); !h.OK || h.LastLedger == 0 {
		t.Fatalf("health wrong: %+v", h)
	}
}

func TestValidationAndErrors(t *testing.T) {
	srv, _ := setup(t)
	cases := map[string]int{
		"/v1/farmers/not-an-address": 400,
		"/v1/lots/0":                 400,
		"/v1/lots/999":               404,
		"/v1/lots?status=weird":      400,
		"/v1/activity?limit=1000":    400,
		"/v1/nope":                   404,
	}
	for path, want := range cases {
		var body map[string]map[string]string
		if got := get(t, srv, path, &body); got != want {
			t.Errorf("%s: status %d want %d", path, got, want)
		}
		if body["error"]["code"] == "" {
			t.Errorf("%s: missing error envelope", path)
		}
	}
	// Demo route is absent when no onboarder is configured.
	res, err := http.Post(srv.URL+"/v1/demo/onboard", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 404 && res.StatusCode != 405 {
		t.Fatalf("demo route should be disabled, got %d", res.StatusCode)
	}
}

func TestCORS(t *testing.T) {
	srv, _ := setup(t)
	req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/v1/stats", nil)
	req.Header.Set("Origin", "https://tillcredit.github.io")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "https://tillcredit.github.io" {
		t.Fatal("allowed origin not echoed")
	}
	req.Header.Set("Origin", "https://evil.example")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unknown origin must not be allowed")
	}
}

func TestSettlementProjection(t *testing.T) {
	_, st := setup(t)
	ctx := context.Background()
	var lot store.LotDetail
	lot, err := st.Lot(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	f := lot.Deliveries[0].Farmer
	at := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	mk := func(id, name string, topics []any, data map[string]any) events.Event {
		return events.Event{ID: id, Ledger: 9_999_999, ClosedAt: at, TxHash: "t", ContractID: "C", Name: name, Topics: topics, Data: data}
	}
	evs := []events.Event{
		mk("z1", "lot_paid", []any{"lot_paid", "1"}, map[string]any{"buyer": lot.Lot.Buyer, "total": "9000000000"}),
		mk("z2", "farmer_paid", []any{"farmer_paid", "1", f}, map[string]any{"gross": "2250000000", "levy": "45000000", "repaid": "540000000", "paid": "1665000000"}),
		mk("z3", "repayment_applied", []any{"repayment_applied", f}, map[string]any{"principal": "500000000", "interest": "40000000"}),
		mk("z4", "lot_settled", []any{"lot_settled", "1"}, map[string]any{"levy_total": "45000000"}),
	}
	if _, err := st.ApplyPage(ctx, evs, "c", 9_999_999); err != nil {
		t.Fatal(err)
	}
	lot, _ = st.Lot(ctx, 1)
	if lot.Lot.Status != "settled" || lot.Lot.PaidTotal != "9000000000" || len(lot.Payouts) != 1 {
		t.Fatalf("lot after settle: %+v", lot)
	}
	stats, _ := st.Stats(ctx)
	if stats.PaidToFarmers != "1665000000" || stats.RepaidTotal != "540000000" || stats.LotsSettled != 1 {
		t.Fatalf("stats after settle: %+v", stats)
	}
}
