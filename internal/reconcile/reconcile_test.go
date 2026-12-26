package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

type fakeBooks struct{ debt string }

func (f *fakeBooks) Books(context.Context) (store.Books, error) {
	return store.Books{TotalShares: "100", Outstanding: "40"}, nil
}
func (f *fakeBooks) Debts(context.Context, int) ([]store.Debt, error) {
	return []store.Debt{{Farmer: "G1", Amount: f.debt}}, nil
}

// fakeChain answers reads and can change its answer over time.
type fakeChain struct {
	debts []string // one per read; the last repeats
	err   error
}

func (f *fakeChain) ReadInt(_ context.Context, _, fn, _ string) (string, error) {
	switch fn {
	case "total_shares":
		return "100", f.err
	case "outstanding":
		return "40", f.err
	}
	d := f.debts[0]
	if len(f.debts) > 1 {
		f.debts = f.debts[1:]
	}
	return d, f.err
}

func check(t *testing.T, chain *fakeChain, indexed string) *store.Reconciliation {
	t.Helper()
	r := New(chain, &fakeBooks{debt: indexed}, "P", "V")
	r.Settle = time.Millisecond
	if err := r.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r.Last()
}

func TestMatchingBooks(t *testing.T) {
	if l := check(t, &fakeChain{debts: []string{"44"}}, "44"); l.Checks != 3 || l.Mismatches != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestLastingDifferenceIsReported(t *testing.T) {
	if l := check(t, &fakeChain{debts: []string{"50"}}, "44"); l.Mismatches != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestIndexerLagIsNotAMismatch(t *testing.T) {
	if l := check(t, &fakeChain{debts: []string{"50", "44"}}, "44"); l.Mismatches != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestRPCFailureKeepsTheLastResult(t *testing.T) {
	chain := &fakeChain{debts: []string{"44"}}
	r := New(chain, &fakeBooks{debt: "44"}, "P", "V")
	if err := r.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := r.Last()
	chain.err = errors.New("down")
	if err := r.Check(context.Background()); err == nil || r.Last() != before {
		t.Fatal("a failed run must not replace the result")
	}
}
