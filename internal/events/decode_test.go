package events

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// testdata/testnet_events.json is a real getEvents response from the TillCredit testnet
// deployment (ledger 6128690 onward).
func loadFixture(t *testing.T) []protocol.EventInfo {
	t.Helper()
	raw, err := os.ReadFile("testdata/testnet_events.json")
	if err != nil {
		t.Fatal(err)
	}
	var resp protocol.GetEventsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Events
}

func TestDecodesRealTestnetEvents(t *testing.T) {
	evs := loadFixture(t)
	if len(evs) == 0 {
		t.Fatal("empty fixture")
	}
	seen := map[string]int{}
	for _, e := range evs {
		ev, ok, err := Decode(e)
		if err != nil {
			t.Fatalf("decode %s: %v", e.ID, err)
		}
		if !ok {
			t.Fatalf("event %s not recognised", e.ID)
		}
		seen[ev.Name]++
		switch ev.Name {
		case "deposited":
			if ev.Topic(0) == "" {
				t.Error("deposited without funder")
			}
			amt, err := ev.Amount("amount")
			if err != nil || amt.Sign() <= 0 {
				t.Errorf("deposited amount: %v %v", amt, err)
			}
		case "redeemed":
			if ev.Topic(0) == "" || ev.Topic(1) == "" || len(ev.Str("invoice")) != 64 {
				t.Errorf("redeemed shape wrong: %+v", ev)
			}
		case "credit_opened":
			bps, err := ev.Amount("interest_bps")
			if err != nil || bps.Int64() != 800 {
				t.Errorf("credit_opened bps: %v %v", bps, err)
			}
		case "lot_created", "delivery_recorded":
			if _, err := ev.TopicInt(0); err != nil {
				t.Error(err)
			}
		}
	}
	for _, want := range []string{"deposited", "dealer_approved", "credit_opened", "redeemed", "disbursed", "lot_created", "delivery_recorded"} {
		if seen[want] == 0 {
			t.Errorf("fixture has no %s event", want)
		}
	}
}

func b64(t *testing.T, v xdr.ScVal) string {
	t.Helper()
	s, err := xdr.MarshalBase64(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func symV(s string) xdr.ScVal {
	v := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &v}
}

func u64V(n uint64) xdr.ScVal {
	v := xdr.Uint64(n)
	return xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &v}
}

func i128V(n int64) xdr.ScVal {
	// Sign-extend: Hi is -1 for negative n and 0 otherwise.
	p := xdr.Int128Parts{Hi: xdr.Int64(n >> 63), Lo: xdr.Uint64(n)} //nolint:gosec // intentional two's complement reinterpretation of n
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &p}
}

func addrV(t *testing.T, g string) xdr.ScVal {
	t.Helper()
	acc := xdr.MustAddress(g)
	a := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &acc}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a}
}

func mapV(entries ...xdr.ScMapEntry) xdr.ScVal {
	m := xdr.ScMap(entries)
	pm := &m
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &pm}
}

const farmer = "GDG5MYHEHIRESWTR7L2QOL2ZH3KA2CB2PWAZGA3ZNN67SLN2JIRUKRSR"

// farmer_paid has not happened on testnet yet, so it is built by hand from the spec's
// worked example.
func TestDecodesFarmerPaid(t *testing.T) {
	e := protocol.EventInfo{
		ID: "0000000001-0000000001", Ledger: 1, LedgerClosedAt: "2026-12-07T12:00:00Z",
		TransactionHash: "ab", ContractID: "C",
		TopicXDR: []string{b64(t, symV("farmer_paid")), b64(t, u64V(3)), b64(t, addrV(t, farmer))},
		ValueXDR: b64(t, mapV(
			xdr.ScMapEntry{Key: symV("gross"), Val: i128V(4_050_000_000)},
			xdr.ScMapEntry{Key: symV("levy"), Val: i128V(81_000_000)},
			xdr.ScMapEntry{Key: symV("paid"), Val: i128V(1_269_000_000)},
			xdr.ScMapEntry{Key: symV("repaid"), Val: i128V(2_700_000_000)},
		)),
	}
	ev, ok, err := Decode(e)
	if err != nil || !ok {
		t.Fatalf("decode: ok=%v err=%v", ok, err)
	}
	lot, err := ev.TopicInt(0)
	if err != nil || lot != 3 || ev.Topic(1) != farmer {
		t.Fatalf("topics wrong: %v %v", ev.Topics, err)
	}
	paid, _ := ev.Amount("paid")
	if paid.Cmp(big.NewInt(1_269_000_000)) != 0 {
		t.Fatalf("paid = %s", paid)
	}
}

func TestRejectsWrongShape(t *testing.T) {
	e := protocol.EventInfo{
		ID: "x", LedgerClosedAt: "2026-12-07T12:00:00Z",
		TopicXDR: []string{b64(t, symV("farmer_paid")), b64(t, u64V(3))},
	}
	if _, _, err := Decode(e); err == nil {
		t.Fatal("want topic-count error")
	}
	e.TopicXDR = append(e.TopicXDR, b64(t, addrV(t, farmer)))
	e.ValueXDR = b64(t, mapV(xdr.ScMapEntry{Key: symV("gross"), Val: i128V(1)}))
	if _, _, err := Decode(e); err == nil {
		t.Fatal("want missing-field error")
	}
}

func TestSkipsUnknownEvents(t *testing.T) {
	e := protocol.EventInfo{ID: "y", LedgerClosedAt: "2026-12-07T12:00:00Z", TopicXDR: []string{b64(t, symV("transfer"))}}
	if _, ok, err := Decode(e); ok || err != nil {
		t.Fatalf("unknown event should be skipped: ok=%v err=%v", ok, err)
	}
}

func TestShapesCoverEveryContractEvent(t *testing.T) {
	if len(Shapes) != 43 {
		t.Fatalf("want 43 event shapes (12 pool + 14 voucher + 10 settlement + 7 governance), got %d", len(Shapes))
	}
}
