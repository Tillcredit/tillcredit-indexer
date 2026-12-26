// Package demo implements the testnet-only onboarding endpoint: it sends an address demo
// TUSDC and opens a demo credit line, so reviewers can try the farmer flow on their own.
package demo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Tillcredit/tillcredit-indexer/internal/api"
	"github.com/Tillcredit/tillcredit-indexer/internal/store"
)

const (
	// MintAmount is sent as a classic payment, in whole tokens (txnbuild amount string).
	MintAmount = "500"
	// CreditLimit is 300 TUSDC in base units.
	CreditLimit int64 = 300 * 10_000_000
	// InterestBps is the demo line's flat fee.
	InterestBps uint32 = 800
	// Season is how long the demo line stays open.
	Season = 120 * 24 * time.Hour
)

// Result is returned to the caller; shape matches OnboardResult in the app SDK.
type Result struct {
	Address     string `json:"address"`
	Minted      string `json:"minted"`
	CreditLimit string `json:"credit_limit"`
	PaymentTx   string `json:"payment_tx"`
	CreditTx    string `json:"credit_tx"`
}

// Onboarder onboards a demo farmer: it sends a payment and opens a credit line on-chain, then records both transactions.
type Onboarder struct {
	rpc        *rpcclient.Client
	store      *store.Store
	passphrase string
	issuer     *keypair.Full
	admin      *keypair.Full
	asset      txnbuild.CreditAsset
	voucherID  string
	// mu serialises onboardings: they share the issuer and admin sequence numbers.
	mu sync.Mutex
}

// New returns an Onboarder that submits transactions through rpc and records results in st.
func New(rpc *rpcclient.Client, st *store.Store, passphrase, issuerSecret, adminSecret, tokenAsset, voucherID string) (*Onboarder, error) {
	if passphrase == network.PublicNetworkPassphrase {
		return nil, errors.New("demo onboarding is never allowed on the public network")
	}
	issuer, err := keypair.ParseFull(issuerSecret)
	if err != nil {
		return nil, fmt.Errorf("issuer secret: %w", err)
	}
	admin, err := keypair.ParseFull(adminSecret)
	if err != nil {
		return nil, fmt.Errorf("admin secret: %w", err)
	}
	code, iss, ok := strings.Cut(tokenAsset, ":")
	if !ok || iss != issuer.Address() {
		return nil, fmt.Errorf("TOKEN_ASSET issuer must match DEMO_ISSUER_SECRET (%s)", issuer.Address())
	}
	return &Onboarder{
		rpc: rpc, store: st, passphrase: passphrase, issuer: issuer, admin: admin,
		asset: txnbuild.CreditAsset{Code: code, Issuer: iss}, voucherID: voucherID,
	}, nil
}

// Onboard implements api.Onboarder.
func (o *Onboarder) Onboard(r *http.Request, address string) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	o.mu.Lock()
	defer o.mu.Unlock()

	done, err := o.store.Onboarded(ctx, address)
	if err != nil {
		return nil, err
	}
	if done {
		return nil, api.UserError{Status: http.StatusConflict, Code: "already_onboarded", Message: "this address already received demo funds"}
	}

	payTx, err := o.pay(ctx, address)
	if err != nil {
		return nil, err
	}
	creditTx, err := o.openCredit(ctx, address)
	if err != nil {
		return nil, err
	}
	if err := o.store.RecordOnboarding(ctx, address, payTx, creditTx); err != nil {
		return nil, err
	}
	slog.Info("demo onboarding", "address", address, "payment_tx", payTx, "credit_tx", creditTx)
	return Result{
		Address: address, Minted: fmt.Sprintf("%d", int64(500)*10_000_000),
		CreditLimit: fmt.Sprintf("%d", CreditLimit), PaymentTx: payTx, CreditTx: creditTx,
	}, nil
}

func (o *Onboarder) pay(ctx context.Context, to string) (string, error) {
	src, err := o.rpc.LoadAccount(ctx, o.issuer.Address())
	if err != nil {
		return "", fmt.Errorf("load issuer: %w", err)
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        src,
		IncrementSequenceNum: true,
		BaseFee:              txnbuild.MinBaseFee * 10,
		Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(60)},
		Operations:           []txnbuild.Operation{&txnbuild.Payment{Destination: to, Amount: MintAmount, Asset: o.asset}},
	})
	if err != nil {
		return "", fmt.Errorf("build payment: %w", err)
	}
	hash, err := o.submit(ctx, tx, o.issuer)
	if err != nil {
		if strings.Contains(err.Error(), "op_no_trust") || strings.Contains(err.Error(), "op_no_destination") {
			return "", api.UserError{Status: http.StatusBadRequest, Code: "no_trustline",
				Message: "fund the account and add the TUSDC trustline first"}
		}
		return "", fmt.Errorf("payment: %w", err)
	}
	return hash, nil
}

func (o *Onboarder) openCredit(ctx context.Context, farmer string) (string, error) {
	args, err := openCreditArgs(farmer, time.Now().Add(Season))
	if err != nil {
		return "", err
	}
	contract, err := contractAddress(o.voucherID)
	if err != nil {
		return "", err
	}
	op := &txnbuild.InvokeHostFunction{
		HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: contract,
				FunctionName:    "open_credit",
				Args:            args,
			},
		},
		SourceAccount: o.admin.Address(),
	}

	// Simulate to learn the footprint, resource fee and auth entries.
	src, err := o.rpc.LoadAccount(ctx, o.admin.Address())
	if err != nil {
		return "", fmt.Errorf("load admin: %w", err)
	}
	draft, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: src, IncrementSequenceNum: true, BaseFee: txnbuild.MinBaseFee,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(60)},
		Operations:    []txnbuild.Operation{op},
	})
	if err != nil {
		return "", fmt.Errorf("build draft: %w", err)
	}
	draftB64, err := draft.Base64()
	if err != nil {
		return "", fmt.Errorf("encode draft: %w", err)
	}
	sim, err := o.rpc.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: draftB64})
	if err != nil {
		return "", fmt.Errorf("simulate open_credit: %w", err)
	}
	if sim.Error != "" {
		if strings.Contains(sim.Error, "Error(Contract, #8)") {
			return "", api.UserError{Status: http.StatusConflict, Code: "outstanding_debt",
				Message: "this address still owes on its current credit line"}
		}
		return "", fmt.Errorf("simulate open_credit: %s", sim.Error)
	}
	var sorobanData xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.TransactionDataXDR, &sorobanData); err != nil {
		return "", fmt.Errorf("decode soroban data: %w", err)
	}
	if len(sim.Results) == 1 && sim.Results[0].AuthXDR != nil {
		for _, a := range *sim.Results[0].AuthXDR {
			var entry xdr.SorobanAuthorizationEntry
			if err := xdr.SafeUnmarshalBase64(a, &entry); err != nil {
				return "", fmt.Errorf("decode auth: %w", err)
			}
			op.Auth = append(op.Auth, entry)
		}
	}
	op.Ext = xdr.TransactionExt{V: 1, SorobanData: &sorobanData}

	// Rebuild from a fresh account so the sequence number is not double-incremented.
	src, err = o.rpc.LoadAccount(ctx, o.admin.Address())
	if err != nil {
		return "", fmt.Errorf("reload admin: %w", err)
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: src, IncrementSequenceNum: true,
		// Base fee plus the resource fee with 20% headroom.
		BaseFee:       txnbuild.MinBaseFee + sim.MinResourceFee*12/10,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(60)},
		Operations:    []txnbuild.Operation{op},
	})
	if err != nil {
		return "", fmt.Errorf("build open_credit: %w", err)
	}
	hash, err := o.submit(ctx, tx, o.admin)
	if err != nil {
		return "", fmt.Errorf("open_credit: %w", err)
	}
	return hash, nil
}

// submit signs, sends and waits for a final status.
func (o *Onboarder) submit(ctx context.Context, tx *txnbuild.Transaction, kp *keypair.Full) (string, error) {
	signed, err := tx.Sign(o.passphrase, kp)
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}
	b64, err := signed.Base64()
	if err != nil {
		return "", fmt.Errorf("encode: %w", err)
	}
	sent, err := o.rpc.SendTransaction(ctx, protocol.SendTransactionRequest{Transaction: b64})
	if err != nil {
		return "", fmt.Errorf("send: %w", err)
	}
	if sent.Status == "ERROR" {
		return "", fmt.Errorf("rejected: %s", resultCodes(sent.ErrorResultXDR))
	}
	res, err := o.rpc.PollTransaction(ctx, sent.Hash)
	if err != nil {
		return "", fmt.Errorf("poll %s: %w", sent.Hash, err)
	}
	if res.Status != protocol.TransactionStatusSuccess {
		return "", fmt.Errorf("tx %s %s: %s", sent.Hash, res.Status, resultCodes(res.ResultXDR))
	}
	return sent.Hash, nil
}

// resultCodes turns a TransactionResult into "tx_failed: op_no_trust" style text.
func resultCodes(b64 string) string {
	if b64 == "" {
		return "no result"
	}
	var r xdr.TransactionResult
	if err := xdr.SafeUnmarshalBase64(b64, &r); err != nil {
		return "undecodable result"
	}
	codes := []string{r.Result.Code.String()}
	if ops, ok := r.Result.GetResults(); ok {
		for _, op := range ops {
			if tr, ok := op.GetTr(); ok {
				switch tr.Type {
				case xdr.OperationTypePayment:
					codes = append(codes, tr.PaymentResult.Code.String())
				case xdr.OperationTypeInvokeHostFunction:
					codes = append(codes, tr.InvokeHostFunctionResult.Code.String())
				}
			}
		}
	}
	return strings.Join(codes, ": ")
}

func contractAddress(id string) (xdr.ScAddress, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, id)
	if err != nil {
		return xdr.ScAddress{}, fmt.Errorf("contract id %s: %w", id, err)
	}
	var cid xdr.ContractId
	copy(cid[:], raw)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}, nil
}

func openCreditArgs(farmer string, expires time.Time) ([]xdr.ScVal, error) {
	acc, err := xdr.AddressToAccountId(farmer)
	if err != nil {
		return nil, fmt.Errorf("farmer address: %w", err)
	}
	addr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &acc}
	limit := xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(CreditLimit)}
	bps := xdr.Uint32(InterestBps)
	unix := expires.Unix()
	if unix < 0 {
		return nil, fmt.Errorf("expiry %s is before the Unix epoch", expires)
	}
	exp := xdr.Uint64(uint64(unix))
	return []xdr.ScVal{
		{Type: xdr.ScValTypeScvAddress, Address: &addr},
		{Type: xdr.ScValTypeScvI128, I128: &limit},
		{Type: xdr.ScValTypeScvU32, U32: &bps},
		{Type: xdr.ScValTypeScvU64, U64: &exp},
	}, nil
}
