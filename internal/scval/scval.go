// Package scval converts Soroban XDR values into plain Go values that encode cleanly to JSON.
// 64- and 128-bit integers become decimal strings so no precision is lost.
package scval

import (
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Decode converts one ScVal. Maps keyed by symbol or string become map[string]any.
func Decode(v xdr.ScVal) (any, error) {
	switch v.Type {
	case xdr.ScValTypeScvVoid:
		return nil, nil
	case xdr.ScValTypeScvBool:
		return *v.B, nil
	case xdr.ScValTypeScvU32:
		return uint32(*v.U32), nil
	case xdr.ScValTypeScvI32:
		return int32(*v.I32), nil
	case xdr.ScValTypeScvU64:
		return fmt.Sprintf("%d", uint64(*v.U64)), nil
	case xdr.ScValTypeScvI64:
		return fmt.Sprintf("%d", int64(*v.I64)), nil
	case xdr.ScValTypeScvTimepoint:
		return fmt.Sprintf("%d", uint64(*v.Timepoint)), nil
	case xdr.ScValTypeScvI128:
		return I128(*v.I128).String(), nil
	case xdr.ScValTypeScvU128:
		p := *v.U128
		n := new(big.Int).Lsh(new(big.Int).SetUint64(uint64(p.Hi)), 64)
		return n.Or(n, new(big.Int).SetUint64(uint64(p.Lo))).String(), nil
	case xdr.ScValTypeScvSymbol:
		return string(*v.Sym), nil
	case xdr.ScValTypeScvString:
		return string(*v.Str), nil
	case xdr.ScValTypeScvBytes:
		return hex.EncodeToString(*v.Bytes), nil
	case xdr.ScValTypeScvAddress:
		s, err := v.Address.String()
		if err != nil {
			return nil, fmt.Errorf("address: %w", err)
		}
		return s, nil
	case xdr.ScValTypeScvVec:
		if v.Vec == nil || *v.Vec == nil {
			return []any{}, nil
		}
		out := make([]any, 0, len(**v.Vec))
		for i, item := range **v.Vec {
			d, err := Decode(item)
			if err != nil {
				return nil, fmt.Errorf("vec[%d]: %w", i, err)
			}
			out = append(out, d)
		}
		return out, nil
	case xdr.ScValTypeScvMap:
		out := map[string]any{}
		if v.Map == nil || *v.Map == nil {
			return out, nil
		}
		for _, e := range **v.Map {
			k, err := Decode(e.Key)
			if err != nil {
				return nil, fmt.Errorf("map key: %w", err)
			}
			ks, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("map key of type %s is not a string", e.Key.Type)
			}
			val, err := Decode(e.Val)
			if err != nil {
				return nil, fmt.Errorf("map[%s]: %w", ks, err)
			}
			out[ks] = val
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported ScVal type %s", v.Type)
	}
}

// DecodeBase64 decodes a base64 XDR ScVal, as returned by getEvents.
func DecodeBase64(b64 string) (any, error) {
	var v xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(b64, &v); err != nil {
		return nil, fmt.Errorf("unmarshal scval: %w", err)
	}
	return Decode(v)
}

// I128 converts a signed 128-bit value to a big.Int.
func I128(p xdr.Int128Parts) *big.Int {
	n := new(big.Int).Lsh(big.NewInt(int64(p.Hi)), 64)
	return n.Add(n, new(big.Int).SetUint64(uint64(p.Lo)))
}
