package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// JSON shapes below match packages/sdk/src/indexer.ts in tillcredit-app.

// Health reports how far the indexer has got: its last processed ledger and its lag in seconds.
type Health struct {
	OK         bool  `json:"ok"`
	LastLedger int64 `json:"last_ledger"`
	LagSeconds int64 `json:"lag_seconds"`
	// SkippedLedgers counts ledgers that left the RPC retention window before being read.
	// Above zero, history and totals may be incomplete.
	SkippedLedgers int64 `json:"skipped_ledgers"`
	// Reconciliation is the last comparison with the contracts; null until the first one ends.
	Reconciliation *Reconciliation `json:"reconciliation"`
}

// Reconciliation is the outcome of comparing the indexed books with on-chain state.
type Reconciliation struct {
	CheckedAt  time.Time `json:"checked_at"`
	Checks     int       `json:"checks"`
	Mismatches int       `json:"mismatches"`
}

// Withdrawal is one place in the pool's withdrawal queue.
type Withdrawal struct {
	ID         int64     `json:"id"`
	Funder     string    `json:"funder"`
	Shares     string    `json:"shares"`
	SharesLeft string    `json:"shares_left"`
	Paid       string    `json:"paid"`
	Status     string    `json:"status"`
	QueuedAt   time.Time `json:"queued_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	TxHash     string    `json:"tx_hash"`
}

// Stats holds protocol-wide totals: counts of farmers, dealers and funders, and aggregate redeemed, repaid, paid-out and levy amounts.
type Stats struct {
	Farmers       int64  `json:"farmers"`
	Dealers       int64  `json:"dealers"`
	Funders       int64  `json:"funders"`
	RedeemedTotal string `json:"redeemed_total"`
	RepaidTotal   string `json:"repaid_total"`
	LotsSettled   int64  `json:"lots_settled"`
	PaidToFarmers string `json:"paid_to_farmers"`
	LevyTotal     string `json:"levy_total"`
}

// Activity is one indexed contract event, with its ledger, transaction hash and raw topics and data.
type Activity struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	ContractID string          `json:"contract_id"`
	Ledger     int64           `json:"ledger"`
	ClosedAt   time.Time       `json:"closed_at"`
	TxHash     string          `json:"tx_hash"`
	Topics     json.RawMessage `json:"topics"`
	Data       json.RawMessage `json:"data"`
}

// Redemption is a redemption event between a farmer and a dealer, with its amount, fee and invoice.
type Redemption struct {
	EventID string    `json:"event_id"`
	Farmer  string    `json:"farmer"`
	Dealer  string    `json:"dealer"`
	Amount  string    `json:"amount"`
	Fee     string    `json:"fee"`
	Invoice string    `json:"invoice"`
	TxHash  string    `json:"tx_hash"`
	At      time.Time `json:"at"`
}

// Payout is the settlement of a lot for a farmer: the gross amount, levy, amount repaid and amount paid.
type Payout struct {
	EventID string    `json:"event_id"`
	LotID   int64     `json:"lot_id"`
	Farmer  string    `json:"farmer"`
	Gross   string    `json:"gross"`
	Levy    string    `json:"levy"`
	Repaid  string    `json:"repaid"`
	Paid    string    `json:"paid"`
	TxHash  string    `json:"tx_hash"`
	At      time.Time `json:"at"`
}

// CreditLine is a farmer's credit line: its limit, interest rate in basis points, expiry, and running totals drawn, repaid, charged in fees and written off.
type CreditLine struct {
	Farmer          string    `json:"farmer"`
	CreditLimit     string    `json:"credit_limit"`
	InterestBps     int       `json:"interest_bps"`
	ExpiresAt       time.Time `json:"expires_at"`
	OpenedAt        time.Time `json:"opened_at"`
	Drawn           string    `json:"drawn"`
	PrincipalRepaid string    `json:"principal_repaid"`
	InterestRepaid  string    `json:"interest_repaid"`
	Fees            string    `json:"fees"`
	WrittenOff      string    `json:"written_off"`
	// DueAt is when the debt can first be written off.
	DueAt time.Time `json:"due_at"`
	// LateRepayments counts debts this farmer cleared after their due date.
	LateRepayments int `json:"late_repayments"`
}

// DirectRepayment is a repayment made from a wallet instead of from a harvest lot.
type DirectRepayment struct {
	EventID string    `json:"event_id"`
	Farmer  string    `json:"farmer"`
	Payer   string    `json:"payer"`
	Amount  string    `json:"amount"`
	TxHash  string    `json:"tx_hash"`
	At      time.Time `json:"at"`
}

// FarmerHistory is everything the API returns for one farmer.
type FarmerHistory struct {
	CreditLine  *CreditLine       `json:"credit_line"`
	Redemptions []Redemption      `json:"redemptions"`
	Payouts     []Payout          `json:"payouts"`
	Repayments  []DirectRepayment `json:"repayments"`
	// Held is money waiting in the settlement contract for this farmer to claim.
	Held string `json:"held"`
}

// Dealer is a dealer's address, approval status and redemption totals.
type Dealer struct {
	Address  string `json:"address"`
	Approved bool   `json:"approved"`
	// Pending means the admin proposed this dealer and the guardian has not confirmed it.
	Pending       bool   `json:"pending"`
	RedeemedTotal string `json:"redeemed_total"`
	Redemptions   int64  `json:"redemptions"`
}

// Funder is a funder's address with their share balance and deposited and withdrawn amounts.
type Funder struct {
	Address string `json:"address"`
	// Shares includes the Queued ones, which wait in the withdrawal queue.
	Shares    string `json:"shares"`
	Queued    string `json:"queued"`
	Deposited string `json:"deposited"`
	Withdrawn string `json:"withdrawn"`
}

// Lot is a buyer's crop lot, with its price per kg, total kg, status and payout and levy totals.
type Lot struct {
	ID         int64     `json:"id"`
	Buyer      string    `json:"buyer"`
	Crop       string    `json:"crop"`
	PricePerKg string    `json:"price_per_kg"`
	TotalKg    string    `json:"total_kg"`
	Status     string    `json:"status"`
	PaidTotal  string    `json:"paid_total"`
	LevyTotal  string    `json:"levy_total"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Delivery is the quantity in kg that one farmer delivered to a lot.
type Delivery struct {
	Farmer string `json:"farmer"`
	Kg     string `json:"kg"`
	// SignedKg is the weight the farmer signed for, or null. If it is not Kg, they dispute the record.
	SignedKg *string `json:"signed_kg"`
}

// LotDetail is a Lot together with its deliveries and payouts.
type LotDetail struct {
	Lot        Lot        `json:"lot"`
	Deliveries []Delivery `json:"deliveries"`
	Payouts    []Payout   `json:"payouts"`
}

// Health returns the last processed ledger and the indexer's lag.
func (s *Store) Health(ctx context.Context) (Health, error) {
	var h Health
	// Lag is the time since the last successful ingest poll, not since the last event:
	// a quiet chain is healthy, a stalled poller is not.
	var polled time.Time
	err := s.pool.QueryRow(ctx, `SELECT last_ledger, updated_at, skipped_ledgers FROM ingest_state WHERE id = 1`).
		Scan(&h.LastLedger, &polled, &h.SkippedLedgers)
	if err != nil {
		return h, fmt.Errorf("health: %w", err)
	}
	h.LagSeconds = int64(time.Since(polled).Seconds())
	h.OK = h.LastLedger > 0 && h.LagSeconds < 300
	return h, nil
}

// Stats returns the protocol-wide totals.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM credit_lines),
		(SELECT count(*) FROM dealers WHERE approved),
		(SELECT count(*) FROM funders WHERE shares > 0),
		(SELECT coalesce(sum(amount), 0)::text FROM redemptions),
		(SELECT coalesce(sum(principal_repaid + interest_repaid), 0)::text FROM credit_lines),
		(SELECT count(*) FROM lots WHERE status = 'settled'),
		(SELECT coalesce(sum(paid), 0)::text FROM payouts),
		(SELECT coalesce(sum(levy), 0)::text FROM payouts)`).Scan(
		&st.Farmers, &st.Dealers, &st.Funders, &st.RedeemedTotal, &st.RepaidTotal,
		&st.LotsSettled, &st.PaidToFarmers, &st.LevyTotal)
	if err != nil {
		return st, fmt.Errorf("stats: %w", err)
	}
	return st, nil
}

// Activity returns up to limit indexed events.
func (s *Store) Activity(ctx context.Context, limit int) ([]Activity, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, contract_id, ledger, closed_at, tx_hash, topics, data
		FROM events ORDER BY ledger DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("activity: %w", err)
	}
	return collect(rows, func(r pgx.Row, a *Activity) error {
		return r.Scan(&a.ID, &a.Name, &a.ContractID, &a.Ledger, &a.ClosedAt, &a.TxHash, &a.Topics, &a.Data)
	})
}

const redemptionCols = `event_id, farmer, dealer, amount::text, fee::text, invoice, tx_hash, at`

func scanRedemption(r pgx.Row, x *Redemption) error {
	return r.Scan(&x.EventID, &x.Farmer, &x.Dealer, &x.Amount, &x.Fee, &x.Invoice, &x.TxHash, &x.At)
}

const payoutCols = `event_id, lot_id, farmer, gross::text, levy::text, repaid::text, paid::text, tx_hash, at`

func scanPayout(r pgx.Row, p *Payout) error {
	return r.Scan(&p.EventID, &p.LotID, &p.Farmer, &p.Gross, &p.Levy, &p.Repaid, &p.Paid, &p.TxHash, &p.At)
}

// Farmer returns the credit line, redemptions and payouts for the farmer at address.
func (s *Store) Farmer(ctx context.Context, address string) (FarmerHistory, error) {
	h := FarmerHistory{Redemptions: []Redemption{}, Payouts: []Payout{}, Repayments: []DirectRepayment{}, Held: "0"}
	var c CreditLine
	err := s.pool.QueryRow(ctx, `SELECT farmer, credit_limit::text, interest_bps, expires_at, opened_at, drawn::text,
		principal_repaid::text, interest_repaid::text, fees::text, written_off::text,
		coalesce(due_at, expires_at + interval '2160 hours'), late_repayments
		FROM credit_lines WHERE farmer = $1`, address).Scan(
		&c.Farmer, &c.CreditLimit, &c.InterestBps, &c.ExpiresAt, &c.OpenedAt, &c.Drawn,
		&c.PrincipalRepaid, &c.InterestRepaid, &c.Fees, &c.WrittenOff, &c.DueAt, &c.LateRepayments)
	switch {
	case err == nil:
		h.CreditLine = &c
	case !errors.Is(err, pgx.ErrNoRows):
		return h, fmt.Errorf("credit line: %w", err)
	}

	rows, err := s.pool.Query(ctx, `SELECT `+redemptionCols+` FROM redemptions WHERE farmer = $1 ORDER BY at DESC LIMIT 100`, address)
	if err != nil {
		return h, fmt.Errorf("redemptions: %w", err)
	}
	if h.Redemptions, err = collect(rows, scanRedemption); err != nil {
		return h, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+payoutCols+` FROM payouts WHERE farmer = $1 ORDER BY at DESC LIMIT 100`, address)
	if err != nil {
		return h, fmt.Errorf("payouts: %w", err)
	}
	if h.Payouts, err = collect(rows, scanPayout); err != nil {
		return h, err
	}
	rows, err = s.pool.Query(ctx, `SELECT event_id, farmer, payer, amount::text, tx_hash, at
		FROM direct_repayments WHERE farmer = $1 ORDER BY at DESC LIMIT 100`, address)
	if err != nil {
		return h, fmt.Errorf("direct repayments: %w", err)
	}
	if h.Repayments, err = collect(rows, func(r pgx.Row, d *DirectRepayment) error {
		return r.Scan(&d.EventID, &d.Farmer, &d.Payer, &d.Amount, &d.TxHash, &d.At)
	}); err != nil {
		return h, err
	}
	err = s.pool.QueryRow(ctx, `SELECT amount::text FROM held_payouts WHERE account = $1`, address).Scan(&h.Held)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return h, fmt.Errorf("held payout: %w", err)
	}
	return h, nil
}

// Dealers returns all known dealers.
func (s *Store) Dealers(ctx context.Context) ([]Dealer, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.address, d.approved, d.pending, coalesce(sum(r.amount), 0)::text, count(r.event_id)
		FROM dealers d LEFT JOIN redemptions r ON r.dealer = d.address
		GROUP BY d.address, d.approved, d.pending ORDER BY d.approved DESC, d.pending DESC, d.address`)
	if err != nil {
		return nil, fmt.Errorf("dealers: %w", err)
	}
	return collect(rows, func(r pgx.Row, d *Dealer) error {
		return r.Scan(&d.Address, &d.Approved, &d.Pending, &d.RedeemedTotal, &d.Redemptions)
	})
}

// DealerRedemptions returns the redemptions made at the given dealer.
func (s *Store) DealerRedemptions(ctx context.Context, dealer string) ([]Redemption, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+redemptionCols+` FROM redemptions WHERE dealer = $1 ORDER BY at DESC LIMIT 200`, dealer)
	if err != nil {
		return nil, fmt.Errorf("dealer redemptions: %w", err)
	}
	return collect(rows, scanRedemption)
}

// Funder returns the funder at address.
func (s *Store) Funder(ctx context.Context, address string) (Funder, error) {
	f := Funder{Address: address, Shares: "0", Queued: "0", Deposited: "0", Withdrawn: "0"}
	err := s.pool.QueryRow(ctx, `SELECT shares::text, deposited::text, withdrawn::text,
		(SELECT coalesce(sum(shares_left), 0)::text FROM withdrawals WHERE funder = $1 AND status = 'waiting')
		FROM funders WHERE address = $1`, address).
		Scan(&f.Shares, &f.Deposited, &f.Withdrawn, &f.Queued)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return f, fmt.Errorf("funder: %w", err)
	}
	return f, nil
}

// Withdrawals lists queue entries, optionally by funder and status (empty = no filter). Waiting
// entries come first, in the order they will be paid.
func (s *Store) Withdrawals(ctx context.Context, funder, status string) ([]Withdrawal, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, funder, shares::text, shares_left::text, paid::text, status, queued_at, updated_at, tx_hash
		FROM withdrawals WHERE ($1 = '' OR funder = $1) AND ($2 = '' OR status = $2)
		ORDER BY status = 'waiting' DESC, CASE WHEN status = 'waiting' THEN id END, id DESC LIMIT 200`, funder, status)
	if err != nil {
		return nil, fmt.Errorf("withdrawals: %w", err)
	}
	return collect(rows, func(r pgx.Row, w *Withdrawal) error {
		return r.Scan(&w.ID, &w.Funder, &w.Shares, &w.SharesLeft, &w.Paid, &w.Status, &w.QueuedAt, &w.UpdatedAt, &w.TxHash)
	})
}

const lotCols = `id, buyer, crop, price_per_kg::text, total_kg::text, status, paid_total::text, levy_total::text, created_at, updated_at`

func scanLot(r pgx.Row, l *Lot) error {
	return r.Scan(&l.ID, &l.Buyer, &l.Crop, &l.PricePerKg, &l.TotalKg, &l.Status, &l.PaidTotal, &l.LevyTotal, &l.CreatedAt, &l.UpdatedAt)
}

// Lots lists lots, optionally filtered by buyer and status (empty = no filter).
func (s *Store) Lots(ctx context.Context, buyer, status string) ([]Lot, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+lotCols+` FROM lots
		WHERE ($1 = '' OR buyer = $1) AND ($2 = '' OR status = $2) ORDER BY id DESC LIMIT 200`, buyer, status)
	if err != nil {
		return nil, fmt.Errorf("lots: %w", err)
	}
	return collect(rows, scanLot)
}

// Lot returns the lot with the given id, with its deliveries and payouts.
func (s *Store) Lot(ctx context.Context, id int64) (LotDetail, error) {
	d := LotDetail{Deliveries: []Delivery{}, Payouts: []Payout{}}
	if err := scanLot(s.pool.QueryRow(ctx, `SELECT `+lotCols+` FROM lots WHERE id = $1`, id), &d.Lot); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return d, ErrNotFound
		}
		return d, fmt.Errorf("lot: %w", err)
	}
	rows, err := s.pool.Query(ctx, `SELECT d.farmer, d.kg::text, s.kg::text
		FROM deliveries d LEFT JOIN signatures s USING (lot_id, farmer) WHERE d.lot_id = $1 ORDER BY d.farmer`, id)
	if err != nil {
		return d, fmt.Errorf("deliveries: %w", err)
	}
	if d.Deliveries, err = collect(rows, func(r pgx.Row, x *Delivery) error { return r.Scan(&x.Farmer, &x.Kg, &x.SignedKg) }); err != nil {
		return d, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+payoutCols+` FROM payouts WHERE lot_id = $1 ORDER BY at, event_id`, id)
	if err != nil {
		return d, fmt.Errorf("payouts: %w", err)
	}
	if d.Payouts, err = collect(rows, scanPayout); err != nil {
		return d, err
	}
	return d, nil
}

// Onboarded reports whether the demo endpoint already served this address.
func (s *Store) Onboarded(ctx context.Context, address string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM demo_onboardings WHERE address = $1)`, address).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("onboarded: %w", err)
	}
	return ok, nil
}

// RecordOnboarding stores a completed demo onboarding.
func (s *Store) RecordOnboarding(ctx context.Context, address, paymentTx, creditTx string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO demo_onboardings (address, payment_tx, credit_tx) VALUES ($1, $2, $3)
		ON CONFLICT (address) DO NOTHING`, address, paymentTx, creditTx)
	if err != nil {
		return fmt.Errorf("record onboarding: %w", err)
	}
	return nil
}

// collect scans every row into a slice; never returns nil so JSON encodes [] not null.
func collect[T any](rows pgx.Rows, scan func(pgx.Row, *T) error) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}
	return out, nil
}
