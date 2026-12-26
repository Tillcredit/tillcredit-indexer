package metrics

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

type fakeSource struct{ err error }

func (f fakeSource) Health(context.Context) (store.Health, error) {
	return store.Health{LastLedger: 42, LagSeconds: 3}, f.err
}

func (f fakeSource) EventCounts(context.Context) (map[string]int64, error) {
	return map[string]int64{"redeemed": 7}, nil
}

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 {
		t.Fatalf("scrape: %d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func contains(t *testing.T, body string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(body, l+"\n") {
			t.Errorf("missing %q", l)
		}
	}
}

func TestScrape(t *testing.T) {
	m := New(fakeSource{}, func() *store.Reconciliation { return &store.Reconciliation{Mismatches: 2} })
	m.RPCError("getEvents")
	m.ObserveHTTP("GET", "/v1/lots/{id}", 200, time.Millisecond)
	m.ObserveHTTP("BREW", "", 404, time.Millisecond)
	contains(t, scrape(t, m),
		"tillcredit_database_up 1",
		"tillcredit_last_ledger 42",
		"tillcredit_ingest_lag_seconds 3",
		`tillcredit_events_stored{name="redeemed"} 7`,
		"tillcredit_reconciliation_mismatches 2",
		`tillcredit_rpc_errors_total{method="getEvents"} 1`,
		`tillcredit_http_request_duration_seconds_count{method="GET",route="/v1/lots/{id}",status="200"} 1`,
		`tillcredit_http_request_duration_seconds_count{method="other",route="unmatched",status="404"} 1`)
}

func TestScrapeSurvivesADeadDatabase(t *testing.T) {
	m := New(fakeSource{err: errors.New("down")}, nil)
	m.RPCError("getHealth")
	body := scrape(t, m)
	contains(t, body, "tillcredit_database_up 0", `tillcredit_rpc_errors_total{method="getHealth"} 1`)
	if strings.Contains(body, "tillcredit_last_ledger ") {
		t.Error("stale ledger served")
	}
}
