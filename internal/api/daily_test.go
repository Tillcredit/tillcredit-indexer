package api

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

func eventAt(id, name, at string, topics []any, data map[string]any) events.Event {
	ev := event(id, name, topics, data)
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	ev.ClosedAt = t
	return ev
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]apiError
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body["error"].Code
}

func TestDailyStatsSplitDaysAtMidnightUTC(t *testing.T) {
	srv, st := setup(t)
	redeem := func(id, at, amount string) events.Event {
		return eventAt(id, "redeemed", at, []any{somebody, somebody}, map[string]any{"amount": amount, "fee": "1", "invoice": "aa"})
	}
	repay := func(id, at, principal, interest string) events.Event {
		return eventAt(id, "repayment_applied", at, []any{somebody}, map[string]any{"principal": principal, "interest": interest})
	}
	if _, err := st.ApplyPage(context.Background(), []events.Event{
		redeem("d0", "2030-01-01T23:59:59Z", "5"),
		redeem("d1", "2030-01-02T00:00:00Z", "100"),
		redeem("d2", "2030-01-02T23:59:59Z", "20"),
		repay("d3", "2030-01-02T12:00:00Z", "30", "4"),
		repay("d4", "2030-01-04T00:00:00Z", "7", "0"),
		eventAt("d5", "farmer_paid", "2030-01-04T10:00:00Z", []any{"1", somebody},
			map[string]any{"gross": "100000000000000000000", "levy": "2", "repaid": "7", "paid": "99999999999999999991"}),
		redeem("d6", "2030-01-05T00:00:00Z", "5"),
	}, "c", 9_999_999); err != nil {
		t.Fatal(err)
	}
	var got []store.DailyStats
	if code := get(t, srv, "/v1/stats/daily?from=2030-01-02&to=2030-01-04", &got); code != 200 {
		t.Fatalf("status %d", code)
	}
	want := []store.DailyStats{
		{Day: "2030-01-02", Redeemed: "120", Repaid: "34", PaidToFarmers: "0", Levy: "0"},
		{Day: "2030-01-03", Redeemed: "0", Repaid: "0", PaidToFarmers: "0", Levy: "0"},
		{Day: "2030-01-04", Redeemed: "0", Repaid: "7", PaidToFarmers: "99999999999999999991", Levy: "2"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("day %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestDailyStatsAddUpToTheTotals(t *testing.T) {
	srv, st := setup(t)
	acts, err := st.Activity(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	from := acts[0].ClosedAt
	for _, a := range acts {
		if a.ClosedAt.Before(from) {
			from = a.ClosedAt
		}
	}
	var days []store.DailyStats
	get(t, srv, "/v1/stats/daily?from="+from.UTC().Format(time.DateOnly), &days)
	var total store.Stats
	get(t, srv, "/v1/stats", &total)
	sum := func(pick func(store.DailyStats) string) string {
		n := new(big.Int)
		for _, d := range days {
			v, ok := new(big.Int).SetString(pick(d), 10)
			if !ok {
				t.Fatalf("not an integer: %+v", d)
			}
			n.Add(n, v)
		}
		return n.String()
	}
	if total.RedeemedTotal == "0" {
		t.Fatal("the fixture has no redemptions")
	}
	for name, p := range map[string][2]string{
		"redeemed": {sum(func(d store.DailyStats) string { return d.Redeemed }), total.RedeemedTotal},
		"repaid":   {sum(func(d store.DailyStats) string { return d.Repaid }), total.RepaidTotal},
		"paid":     {sum(func(d store.DailyStats) string { return d.PaidToFarmers }), total.PaidToFarmers},
		"levy":     {sum(func(d store.DailyStats) string { return d.Levy }), total.LevyTotal},
	} {
		if p[0] != p[1] {
			t.Errorf("%s: days add up to %s, total is %s", name, p[0], p[1])
		}
	}
}

func TestDayRange(t *testing.T) {
	now := time.Date(2026, 12, 29, 23, 30, 0, 0, time.FixedZone("behind", -5*3600)) // 30 December in UTC
	for query, want := range map[string]string{
		"":                               "2026-12-01 2026-12-30",
		"?to=2026-03-01":                 "2026-01-31 2026-03-01",
		"?from=2026-12-30":               "2026-12-30 2026-12-30",
		"?from=2024-01-01&to=2024-12-31": "2024-01-01 2024-12-31", // 366 days
		"?from=2025-01-01&to=2026-01-02": "bad_range",             // 367 days
		"?from=2026-12-31":               "bad_range",
		"?from=2026-02-30":               "bad_date",
		"?to=yesterday":                  "bad_date",
	} {
		w := httptest.NewRecorder()
		from, to, ok := dayRange(w, httptest.NewRequest("GET", "/v1/stats/daily"+query, nil), now)
		got := from.Format(time.DateOnly) + " " + to.Format(time.DateOnly)
		if !ok {
			got = errorCode(t, w)
			if w.Code != 400 {
				t.Errorf("%q: status %d", query, w.Code)
			}
		}
		if got != want {
			t.Errorf("%q: got %s, want %s", query, got, want)
		}
	}
}
