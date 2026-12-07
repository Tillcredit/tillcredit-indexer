package scval

import (
	"math/big"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

func i128(t *testing.T, s string) xdr.ScVal {
	t.Helper()
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatalf("bad int %s", s)
	}
	lo := new(big.Int).And(n, new(big.Int).SetUint64(^uint64(0)))
	hi := new(big.Int).Rsh(n, 64)
	p := xdr.Int128Parts{Hi: xdr.Int64(hi.Int64()), Lo: xdr.Uint64(lo.Uint64())}
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &p}
}

func sym(s string) xdr.ScVal {
	v := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &v}
}

func TestI128(t *testing.T) {
	for _, s := range []string{"0", "1269000000", "-5", "170141183460469231731687303715884105727", "-170141183460469231731687303715884105728"} {
		got, err := Decode(i128(t, s))
		if err != nil || got != s {
			t.Errorf("i128 %s: got %v %v", s, got, err)
		}
	}
}

func TestAddresses(t *testing.T) {
	const g = "GDG5MYHEHIRESWTR7L2QOL2ZH3KA2CB2PWAZGA3ZNN67SLN2JIRUKRSR"
	const c = "CDVDQHT64F23WSYKJI5S5OAB23OF2N4DPMY4XR6ILZXZDNRLPETGXOLC"
	acc := xdr.MustAddress(g)
	ga := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &acc}
	raw, err := strkey.Decode(strkey.VersionByteContract, c)
	if err != nil {
		t.Fatal(err)
	}
	var cid xdr.ContractId
	copy(cid[:], raw)
	ca := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}
	for want, a := range map[string]xdr.ScAddress{g: ga, c: ca} {
		got, err := Decode(xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a})
		if err != nil || got != want {
			t.Errorf("address: got %v %v want %s", got, err, want)
		}
	}
}

func TestMapVecBytesAndRoundTrip(t *testing.T) {
	u := xdr.Uint32(800)
	b := xdr.ScBytes{0xde, 0xad}
	vec := xdr.ScVec{sym("Open")}
	pv := &vec
	m := xdr.ScMap{
		{Key: sym("amount"), Val: i128(t, "2500000000")},
		{Key: sym("interest_bps"), Val: xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u}},
		{Key: sym("invoice"), Val: xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &b}},
		{Key: sym("status"), Val: xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &pv}},
	}
	pm := &m
	v := xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &pm}
	b64, err := xdr.MarshalBase64(v)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeBase64(b64)
	if err != nil {
		t.Fatal(err)
	}
	mm := got.(map[string]any)
	if mm["amount"] != "2500000000" || mm["interest_bps"] != uint32(800) || mm["invoice"] != "dead" {
		t.Fatalf("map decoded wrong: %#v", mm)
	}
	if st := mm["status"].([]any); st[0] != "Open" {
		t.Fatalf("vec decoded wrong: %#v", st)
	}
}

func TestRejectsNonStringMapKeys(t *testing.T) {
	u := xdr.Uint32(1)
	m := xdr.ScMap{{Key: xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u}, Val: sym("x")}}
	pm := &m
	if _, err := Decode(xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &pm}); err == nil {
		t.Fatal("want error for u32 key")
	}
}
