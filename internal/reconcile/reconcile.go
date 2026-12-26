// Package reconcile compares the indexed books with the contracts themselves, so a decoding or
// projection bug shows up in /v1/health instead of in someone's balance.
package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Tillcredit/tillcredit-indexer/internal/scval"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

const (
	// maxFarmers bounds the RPC calls of one run.
	maxFarmers = 25
	// readSource is the all-zero account. Simulation needs a source but never touches it.
	readSource = "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF"
)

// Reader reads one integer from a contract view function. farmer is empty for no argument.
type Reader interface {
	ReadInt(ctx context.Context, contract, fn, farmer string) (string, error)
}

// Books is the part of the store the reconciler needs.
type Books interface {
	Books(ctx context.Context) (store.Books, error)
	Debts(ctx context.Context, limit int) ([]store.Debt, error)
}

// Reconciler runs the comparison on an interval and remembers the last result.
type Reconciler struct {
	reader        Reader
	books         Books
	pool, voucher string
	// Settle is how long to wait before looking again at a difference. An event the indexer has
	// not read yet looks like a mismatch for a few seconds.
	Settle time.Duration
	last   atomic.Pointer[store.Reconciliation]
}

// New returns a Reconciler for one pool and voucher contract.
func New(r Reader, b Books, pool, voucher string) *Reconciler {
	return &Reconciler{reader: r, books: b, pool: pool, voucher: voucher, Settle: 20 * time.Second}
}

// Last returns the most recent result, or nil before the first run ends.
func (r *Reconciler) Last() *store.Reconciliation { return r.last.Load() }

// Run checks every interval until ctx ends. A failed run keeps the previous result.
func (r *Reconciler) Run(ctx context.Context, every time.Duration) {
	for {
		if err := r.Check(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("reconcile failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Check compares everything once. Differences count only if the same ones remain after Settle.
func (r *Reconciler) Check(ctx context.Context) error {
	checks, first, err := r.compare(ctx)
	if err != nil {
		return err
	}
	bad := 0
	if len(first) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.Settle):
		}
		var second map[string]string
		if checks, second, err = r.compare(ctx); err != nil {
			return err
		}
		for what, detail := range second {
			if first[what] == detail {
				bad++
				slog.Error("index does not match the chain", "what", what, "detail", detail)
			}
		}
	}
	r.last.Store(&store.Reconciliation{CheckedAt: time.Now().UTC(), Checks: checks, Mismatches: bad})
	return nil
}

func (r *Reconciler) compare(ctx context.Context) (int, map[string]string, error) {
	b, err := r.books.Books(ctx)
	if err != nil {
		return 0, nil, err
	}
	debts, err := r.books.Debts(ctx, maxFarmers)
	if err != nil {
		return 0, nil, err
	}
	diff := map[string]string{}
	check := func(what, contract, fn, farmer, indexed string) error {
		chain, err := r.reader.ReadInt(ctx, contract, fn, farmer)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if chain != indexed {
			diff[what] = fmt.Sprintf("indexed %s, on chain %s", indexed, chain)
		}
		return nil
	}
	if err := check("total shares", r.pool, "total_shares", "", b.TotalShares); err != nil {
		return 0, nil, err
	}
	if err := check("outstanding principal", r.pool, "outstanding", "", b.Outstanding); err != nil {
		return 0, nil, err
	}
	for _, d := range debts {
		if err := check("debt of "+d.Farmer, r.voucher, "debt_of", d.Farmer, d.Amount); err != nil {
			return 0, nil, err
		}
	}
	return 2 + len(debts), diff, nil
}

// RPC is the Reader that simulates calls on a Soroban RPC server.
type RPC struct{ Client *rpcclient.Client }

// ReadInt implements Reader.
func (c RPC) ReadInt(ctx context.Context, contract, fn, farmer string) (string, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, contract)
	if err != nil {
		return "", fmt.Errorf("contract id: %w", err)
	}
	var id xdr.ContractId
	copy(id[:], raw)
	args := []xdr.ScVal{}
	if farmer != "" {
		a, err := address(farmer)
		if err != nil {
			return "", err
		}
		args = append(args, xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a})
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &txnbuild.SimpleAccount{AccountID: readSource},
		BaseFee:       txnbuild.MinBaseFee,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(60)},
		Operations: []txnbuild.Operation{&txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id},
				FunctionName:    xdr.ScSymbol(fn),
				Args:            args,
			},
		}}},
	})
	if err != nil {
		return "", fmt.Errorf("build %s: %w", fn, err)
	}
	b64, err := tx.Base64()
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", fn, err)
	}
	sim, err := c.Client.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: b64})
	if err != nil {
		return "", fmt.Errorf("simulate %s: %w", fn, err)
	}
	if sim.Error != "" {
		return "", fmt.Errorf("simulate %s: %s", fn, sim.Error)
	}
	if len(sim.Results) != 1 || sim.Results[0].ReturnValueXDR == nil {
		return "", fmt.Errorf("simulate %s: no result", fn)
	}
	v, err := scval.DecodeBase64(*sim.Results[0].ReturnValueXDR)
	if err != nil {
		return "", fmt.Errorf("decode %s: %w", fn, err)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s returned %T, want an integer", fn, v)
	}
	return s, nil
}

func address(a string) (xdr.ScAddress, error) {
	if raw, err := strkey.Decode(strkey.VersionByteContract, a); err == nil {
		var id xdr.ContractId
		copy(id[:], raw)
		return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}, nil
	}
	acc, err := xdr.AddressToAccountId(a)
	if err != nil {
		return xdr.ScAddress{}, fmt.Errorf("address %s: %w", a, err)
	}
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &acc}, nil
}
