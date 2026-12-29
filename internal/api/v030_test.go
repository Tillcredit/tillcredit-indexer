package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Tillcredit/tillcredit-indexer/internal/db"
	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

const somebody = "GDG5MYHEHIRESWTR7L2QOL2ZH3KA2CB2PWAZGA3ZNN67SLN2JIRUKRSR"

func event(id, name string, topics []any, data map[string]any) events.Event {
	return events.Event{ID: id, Ledger: 9_999_999, ClosedAt: time.Now().UTC(), TxHash: "t", ContractID: "C",
		Name: name, Topics: append([]any{name}, topics...), Data: data}
}

func TestWithdrawalQueue(t *testing.T) {
	srv, st := setup(t)
	ctx := context.Background()
	apply := func(evs ...events.Event) {
		t.Helper()
		if _, err := st.ApplyPage(ctx, evs, "c", 9_999_999); err != nil {
			t.Fatal(err)
		}
	}
	apply(
		event("z1", "deposited", []any{somebody}, map[string]any{"amount": "0", "shares": "0"}),
	)
	before := store.Funder{}
	get(t, srv, "/v1/funders/"+somebody, &before)
	apply(
		event("z2", "deposited", []any{somebody}, map[string]any{"amount": "1000", "shares": "1000"}),
		event("z3", "withdrawal_queued", []any{"0", somebody}, map[string]any{"shares": "600"}),
		event("z4", "withdrawal_queued", []any{"1", somebody}, map[string]any{"shares": "300"}),
		event("z5", "withdrawal_filled", []any{"0", somebody}, map[string]any{"amount": "220", "shares": "200", "shares_left": "400"}),
	)
	var f store.Funder
	get(t, srv, "/v1/funders/"+somebody, &f)
	if f.Queued != "700" {
		t.Fatalf("queued: %+v", f)
	}
	var q []store.Withdrawal
	get(t, srv, "/v1/withdrawals?status=waiting&funder="+somebody, &q)
	if len(q) != 2 || q[0].ID != 0 || q[0].Paid != "220" || q[0].SharesLeft != "400" {
		t.Fatalf("queue order or amounts wrong: %+v", q)
	}
	apply(
		event("z6", "withdrawal_filled", []any{"0", somebody}, map[string]any{"amount": "440", "shares": "400", "shares_left": "0"}),
		event("z7", "withdrawal_returned", []any{"1", somebody}, map[string]any{"shares": "300"}),
	)
	get(t, srv, "/v1/funders/"+somebody, &f)
	if f.Queued != "0" || !diff(f.Shares, before.Shares, 400) || !diff(f.Withdrawn, before.Withdrawn, 660) {
		t.Fatalf("after: %+v before: %+v", f, before)
	}
	get(t, srv, "/v1/withdrawals?funder="+somebody, &q)
	if q[0].Status != "returned" || q[1].Status != "paid" {
		t.Fatalf("statuses: %+v", q)
	}
}

func diff(a, b string, want int64) bool {
	x, y := json.Number(a), json.Number(b)
	i, err1 := x.Int64()
	j, err2 := y.Int64()
	return err1 == nil && err2 == nil && i-j == want
}

// A new database filled from /v1/export must serve the same answers as the old one.
func TestSnapshotRebuildsAnEmptyDatabase(t *testing.T) {
	srv, st := setup(t)
	ctx := context.Background()
	res, err := http.Get(srv.URL + "/v1/export")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var head struct {
		Contracts []string `json:"contracts"`
	}
	line, _, _ := bytes.Cut(snap, []byte("\n"))
	if err := json.Unmarshal(line, &head); err != nil {
		t.Fatal(err)
	}

	pool, err := db.Connect(ctx, os.Getenv("TEST_DATABASE_URL"), "tc_test_import")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA IF EXISTS tc_test_import CASCADE`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, "tc_test_import"); err != nil {
		t.Fatal(err)
	}
	fresh := store.New(pool)

	if _, err := fresh.Import(ctx, bytes.NewReader(snap), []string{"other"}); err == nil {
		t.Fatal("a snapshot of other contracts was accepted")
	}
	cut := snap[:bytes.LastIndexByte(snap[:len(snap)-1], '\n')+1]
	if _, err := fresh.Import(ctx, bytes.NewReader(cut), head.Contracts); err == nil {
		t.Fatal("a cut-short snapshot was accepted")
	}
	if _, last, _ := fresh.Cursor(ctx); last != 0 {
		t.Fatal("a failed import saved a position")
	}
	if _, err := fresh.Import(ctx, bytes.NewReader(snap), head.Contracts); err != nil {
		t.Fatal(err)
	}

	_, wantLast, _ := st.Cursor(ctx)
	if cur, last, _ := fresh.Cursor(ctx); cur != "" || last != wantLast {
		t.Fatalf("position %q %d, want %d", cur, last, wantLast)
	}
	same := func(name string, read func(*store.Store) (any, error)) {
		t.Helper()
		a, err1 := read(st)
		b, err2 := read(fresh)
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		if err1 != nil || err2 != nil || !bytes.Equal(x, y) {
			t.Errorf("%s differs (%v, %v):\n%s\n%s", name, err1, err2, x, y)
		}
	}
	same("stats", func(s *store.Store) (any, error) { return s.Stats(ctx) })
	same("activity", func(s *store.Store) (any, error) { return s.Activity(ctx, 200) })
	same("lots", func(s *store.Store) (any, error) { return s.Lots(ctx, "", "") })
	same("dealers", func(s *store.Store) (any, error) { return s.Dealers(ctx) })
	same("debts", func(s *store.Store) (any, error) { return s.Debts(ctx, 100) })
}

type fakeDemo struct{ calls int }

func (f *fakeDemo) Onboard(*http.Request, string) (any, error) {
	f.calls++
	return map[string]string{"ok": "yes"}, nil
}

func onboard(h http.Handler, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/demo/onboard", strings.NewReader(`{"address":"`+somebody+`"}`))
	r.Header.Set("X-Forwarded-For", ip+", 10.0.0.1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestOnboardingIsRateLimited(t *testing.T) {
	demo := &fakeDemo{}
	s := New(nil, Options{Demo: demo, DemoPerIP: 2, DemoTotal: 5})
	now := time.Now()
	s.limit.now = func() time.Time { return now }
	h := s.Handler()
	for i, want := range []int{200, 200, 429} {
		if w := onboard(h, "1.1.1.1"); w.Code != want {
			t.Fatalf("call %d: %d want %d", i, w.Code, want)
		} else if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("no Retry-After")
		}
	}
	// Changing the forged IP every time still runs into the total.
	codes := []int{}
	for _, ip := range []string{"2.2.2.1", "2.2.2.2", "2.2.2.3", "2.2.2.4"} {
		codes = append(codes, onboard(h, ip).Code)
	}
	if !slices.Equal(codes, []int{200, 200, 200, 429}) || demo.calls != 5 {
		t.Fatalf("total limit: %v after %d calls", codes, demo.calls)
	}
	now = now.Add(time.Hour)
	if w := onboard(h, "1.1.1.1"); w.Code != 200 {
		t.Fatalf("window did not restart: %d", w.Code)
	}
}

type spec struct {
	Paths      map[string]map[string]any
	Components struct {
		Schemas map[string]struct{ Properties map[string]any }
	}
}

func loadSpec(t *testing.T) spec {
	t.Helper()
	var s spec
	if err := json.Unmarshal(openAPI, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOpenAPIListsExactlyTheRoutes(t *testing.T) {
	doc := loadSpec(t)
	want := []string{}
	for p, methods := range doc.Paths {
		for m := range methods {
			want = append(want, strings.ToUpper(m)+" "+p)
		}
	}
	got := []string{}
	err := chi.Walk(New(nil, Options{Demo: &fakeDemo{}}).router(), func(m, p string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if p != "/" {
			got = append(got, m+" "+p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("spec and router differ:\nspec   %v\nrouter %v", want, got)
	}
}

func TestOpenAPISchemasMatchTheJSON(t *testing.T) {
	doc := loadSpec(t)
	for name, v := range map[string]any{
		"Health": store.Health{}, "Reconciliation": store.Reconciliation{}, "Stats": store.Stats{}, "DailyStats": store.DailyStats{},
		"Activity":   store.Activity{Topics: json.RawMessage("[]"), Data: json.RawMessage("{}")},
		"Redemption": store.Redemption{}, "Payout": store.Payout{}, "DirectRepayment": store.DirectRepayment{},
		"CreditLine": store.CreditLine{}, "FarmerHistory": store.FarmerHistory{}, "Dealer": store.Dealer{},
		"Funder": store.Funder{}, "Withdrawal": store.Withdrawal{}, "Lot": store.Lot{},
		"Delivery": store.Delivery{}, "LotDetail": store.LotDetail{},
		"ActivityPage": page[store.Activity]{}, "LotPage": page[store.Lot]{},
	} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		a, b := keys(fields), keys(doc.Components.Schemas[name].Properties)
		if !slices.Equal(a, b) {
			t.Errorf("%s: JSON %v, spec %v", name, a, b)
		}
	}
}

func keys(m map[string]any) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
