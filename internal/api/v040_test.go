package api

import (
	"context"
	"testing"
	"time"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

const newcomer = "GD7ZCFI3RSQMW7UNFK7SZ25QGGJ2JXTOA3DPBSOSV5AHVHYAMZO5VGBV"

func applier(t *testing.T, st *store.Store) func(...events.Event) {
	return func(evs ...events.Event) {
		t.Helper()
		if _, err := st.ApplyPage(context.Background(), evs, "c", 9_999_999); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSignedAndCorrectedWeights(t *testing.T) {
	srv, st := setup(t)
	apply := applier(t, st)
	check := func(step, total string, want map[string][2]string) {
		t.Helper()
		var d store.LotDetail
		get(t, srv, "/v1/lots/900", &d)
		if d.Lot.TotalKg != total || len(d.Deliveries) != len(want) {
			t.Fatalf("%s: %+v", step, d)
		}
		for _, x := range d.Deliveries {
			signed := "-"
			if x.SignedKg != nil {
				signed = *x.SignedKg
			}
			if got := [2]string{x.Kg, signed}; got != want[x.Farmer] {
				t.Errorf("%s: %s has %v, want %v", step, x.Farmer, got, want[x.Farmer])
			}
		}
	}
	record := func(id, farmer, kg string) events.Event {
		return event(id, "delivery_recorded", []any{"900", farmer}, map[string]any{"kg": kg})
	}
	apply(
		event("w1", "lot_created", []any{"900", somebody}, map[string]any{"crop": "maize", "price_per_kg": "1"}),
		record("w2", somebody, "800"), record("w3", newcomer, "50"),
		event("w4", "delivery_signed", []any{"900", somebody}, map[string]any{"kg": "900", "recorded_kg": "800"}),
	)
	check("disputed", "850", map[string][2]string{somebody: {"800", "900"}, newcomer: {"50", "-"}})
	apply(event("w5", "delivery_corrected", []any{"900", somebody}, map[string]any{"old_kg": "800", "new_kg": "900"}))
	check("corrected", "950", map[string][2]string{somebody: {"900", "900"}, newcomer: {"50", "-"}})
	apply(event("w6", "delivery_corrected", []any{"900", somebody}, map[string]any{"old_kg": "900", "new_kg": "0"}))
	check("removed", "50", map[string][2]string{newcomer: {"50", "-"}})
	// The contract keeps the signature of a removed delivery.
	apply(record("w7", somebody, "10"))
	check("added again", "60", map[string][2]string{somebody: {"10", "900"}, newcomer: {"50", "-"}})
}

func TestDueDates(t *testing.T) {
	srv, st := setup(t)
	apply := applier(t, st)
	open := func(id string) events.Event {
		return event(id, "credit_opened", []any{newcomer}, map[string]any{"limit": "5", "interest_bps": "800", "expires_at": "1900000000"})
	}
	due := func(want int64, late int) {
		t.Helper()
		var h store.FarmerHistory
		get(t, srv, "/v1/farmers/"+newcomer, &h)
		if h.CreditLine == nil || !h.CreditLine.DueAt.Equal(time.Unix(want, 0)) || h.CreditLine.LateRepayments != late {
			t.Fatalf("want due %d and %d late, got %+v", want, late, h.CreditLine)
		}
	}
	const byDefault = 1900000000 + 90*86400
	apply(open("u1"))
	due(byDefault, 0)
	apply(event("u2", "due_extended", []any{newcomer}, map[string]any{"due_at": "1950000000"}))
	due(1950000000, 0)
	apply(event("u3", "repaid_late", []any{newcomer}, map[string]any{"due_at": "1950000000"}), open("u4"))
	due(byDefault, 1)
}

func TestDealerWaitsForTheGuardian(t *testing.T) {
	srv, st := setup(t)
	apply := applier(t, st)
	state := func(want string) {
		t.Helper()
		var ds []store.Dealer
		get(t, srv, "/v1/dealers", &ds)
		got := "missing"
		for _, d := range ds {
			if d.Address == newcomer {
				got = map[[2]bool]string{{true, false}: "approved", {false, true}: "pending", {false, false}: "revoked"}[[2]bool{d.Approved, d.Pending}]
			}
		}
		if got != want {
			t.Fatalf("dealer is %q, want %q", got, want)
		}
	}
	for i, step := range [][2]string{
		{"dealer_proposed", "pending"}, {"dealer_approved", "approved"},
		{"dealer_revoked", "revoked"}, {"dealer_proposed", "pending"}, {"dealer_revoked", "revoked"},
	} {
		apply(event("g"+string(rune('0'+i)), step[0], []any{newcomer}, nil))
		state(step[1])
	}
}
