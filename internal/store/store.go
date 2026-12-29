// Package store holds every SQL statement: applying events to projections and the read
// queries behind the API. Amounts cross the boundary as decimal strings.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Tillcredit/tillcredit-indexer/internal/events"
)

// ErrNotFound is returned by single-row reads that match nothing.
var ErrNotFound = errors.New("not found")

// Store persists indexed contract events in PostgreSQL and serves the read queries behind the API.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a Store that uses pool for all database access.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Cursor returns the saved getEvents cursor ("" before the first page) and last ledger.
func (s *Store) Cursor(ctx context.Context) (string, int64, error) {
	var cur *string
	var last int64
	err := s.pool.QueryRow(ctx, `SELECT cursor, last_ledger FROM ingest_state WHERE id = 1`).Scan(&cur, &last)
	if err != nil {
		return "", 0, fmt.Errorf("read cursor: %w", err)
	}
	if cur == nil {
		return "", last, nil
	}
	return *cur, last, nil
}

// ResetCursor forgets the saved position after it fell out of the RPC retention window and
// records how many ledgers could not be read, so /v1/health can report the gap.
func (s *Store) ResetCursor(ctx context.Context, skipped int64) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE ingest_state SET cursor = NULL, skipped_ledgers = skipped_ledgers + $1 WHERE id = 1`, skipped)
	if err != nil {
		return fmt.Errorf("reset cursor: %w", err)
	}
	return nil
}

// ApplyPage applies a page of events and advances the cursor in one transaction, so a crash
// can never record the cursor without the events or the reverse.
func (s *Store) ApplyPage(ctx context.Context, evs []events.Event, cursor string, lastLedger int64) (int, error) {
	applied := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, ev := range evs {
			ok, err := apply(ctx, tx, ev)
			if err != nil {
				return fmt.Errorf("apply event %s (%s): %w", ev.ID, ev.Name, err)
			}
			if ok {
				applied++
			}
		}
		_, err := tx.Exec(ctx,
			`UPDATE ingest_state SET cursor = $1, last_ledger = GREATEST(last_ledger, $2), updated_at = now() WHERE id = 1`,
			cursor, lastLedger)
		if err != nil {
			return fmt.Errorf("save cursor: %w", err)
		}
		return nil
	})
	return applied, err
}

// apply inserts the raw event and, only if it was new, updates the projections.
func apply(ctx context.Context, tx pgx.Tx, ev events.Event) (bool, error) {
	topics, err := json.Marshal(ev.Topics)
	if err != nil {
		return false, fmt.Errorf("marshal topics: %w", err)
	}
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return false, fmt.Errorf("marshal data: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO events (id, ledger, closed_at, tx_hash, contract_id, name, topics, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`,
		ev.ID, ev.Ledger, ev.ClosedAt, ev.TxHash, ev.ContractID, ev.Name, topics, data)
	if err != nil {
		return false, fmt.Errorf("insert event: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	return true, project(ctx, tx, ev)
}

func amt(ev events.Event, key string) (string, error) {
	n, err := ev.Amount(key)
	if err != nil {
		return "", err
	}
	return n.String(), nil
}

// amts reads several integer fields at once.
func amts(ev events.Event, keys ...string) ([]string, error) {
	out := make([]string, len(keys))
	for i, k := range keys {
		v, err := amt(ev, k)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func project(ctx context.Context, tx pgx.Tx, ev events.Event) error {
	at := ev.ClosedAt
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	switch ev.Name {
	case "deposited", "withdrawn":
		v, err := amts(ev, "amount", "shares")
		if err != nil {
			return err
		}
		if ev.Name == "deposited" {
			return exec(`INSERT INTO funders (address, shares, deposited) VALUES ($1, $3::numeric, $2::numeric)
				ON CONFLICT (address) DO UPDATE SET shares = funders.shares + $3::numeric, deposited = funders.deposited + $2::numeric`,
				ev.Topic(0), v[0], v[1])
		}
		return exec(`INSERT INTO funders (address, shares, withdrawn) VALUES ($1, -$3::numeric, $2::numeric)
			ON CONFLICT (address) DO UPDATE SET shares = funders.shares - $3::numeric, withdrawn = funders.withdrawn + $2::numeric`,
			ev.Topic(0), v[0], v[1])

	case "dealer_approved", "dealer_revoked":
		return exec(`INSERT INTO dealers (address, approved, updated_at) VALUES ($1, $2, $3)
			ON CONFLICT (address) DO UPDATE SET approved = $2, pending = false, updated_at = $3`,
			ev.Topic(0), ev.Name == "dealer_approved", at)

	case "dealer_proposed":
		return exec(`INSERT INTO dealers (address, approved, pending, updated_at) VALUES ($1, false, true, $2)
			ON CONFLICT (address) DO UPDATE SET pending = true, updated_at = $2`, ev.Topic(0), at)

	case "due_extended":
		v, err := amt(ev, "due_at")
		if err != nil {
			return err
		}
		due, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("due_at: %w", err)
		}
		return exec(`UPDATE credit_lines SET due_at = to_timestamp($2) WHERE farmer = $1`, ev.Topic(0), due)

	case "repaid_late":
		return exec(`UPDATE credit_lines SET late_repayments = late_repayments + 1 WHERE farmer = $1`, ev.Topic(0))

	case "credit_opened":
		v, err := amts(ev, "limit", "interest_bps", "expires_at")
		if err != nil {
			return err
		}
		exp, err := strconv.ParseInt(v[2], 10, 64)
		if err != nil {
			return fmt.Errorf("expires_at: %w", err)
		}
		return exec(`INSERT INTO credit_lines (farmer, credit_limit, interest_bps, expires_at, opened_at)
			VALUES ($1, $2::numeric, $3::int, to_timestamp($4), $5)
			ON CONFLICT (farmer) DO UPDATE SET credit_limit = $2::numeric, interest_bps = $3::int,
				expires_at = to_timestamp($4), opened_at = $5, drawn = 0, due_at = NULL`,
			ev.Topic(0), v[0], v[1], exp, at)

	case "redeemed":
		v, err := amts(ev, "amount", "fee")
		if err != nil {
			return err
		}
		if err := exec(`INSERT INTO redemptions (event_id, farmer, dealer, amount, fee, invoice, tx_hash, at)
			VALUES ($1, $2, $3, $4::numeric, $5::numeric, $6, $7, $8)`,
			ev.ID, ev.Topic(0), ev.Topic(1), v[0], v[1], ev.Str("invoice"), ev.TxHash, at); err != nil {
			return err
		}
		return exec(`UPDATE credit_lines SET drawn = drawn + $2::numeric, fees = fees + $3::numeric WHERE farmer = $1`,
			ev.Topic(0), v[0], v[1])

	case "repayment_applied":
		v, err := amts(ev, "principal", "interest")
		if err != nil {
			return err
		}
		return exec(`UPDATE credit_lines SET principal_repaid = principal_repaid + $2::numeric,
			interest_repaid = interest_repaid + $3::numeric WHERE farmer = $1`, ev.Topic(0), v[0], v[1])

	case "written_off":
		v, err := amts(ev, "principal", "interest")
		if err != nil {
			return err
		}
		return exec(`UPDATE credit_lines SET written_off = written_off + $2::numeric,
			interest_written_off = interest_written_off + $3::numeric WHERE farmer = $1`, ev.Topic(0), v[0], v[1])

	case "withdrawal_queued":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		v, err := amt(ev, "shares")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO withdrawals (id, funder, shares, shares_left, status, queued_at, updated_at, tx_hash)
			VALUES ($1, $2, $3::numeric, $3::numeric, 'waiting', $4, $4, $5)`, id, ev.Topic(1), v, at, ev.TxHash)

	case "withdrawal_filled":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		v, err := amts(ev, "amount", "shares", "shares_left")
		if err != nil {
			return err
		}
		if err := exec(`UPDATE withdrawals SET paid = paid + $2::numeric, shares_left = $3::numeric,
			status = CASE WHEN $3::numeric = 0 THEN 'paid' ELSE 'waiting' END, updated_at = $4, tx_hash = $5
			WHERE id = $1`, id, v[0], v[2], at, ev.TxHash); err != nil {
			return err
		}
		return exec(`UPDATE funders SET shares = shares - $3::numeric, withdrawn = withdrawn + $2::numeric WHERE address = $1`,
			ev.Topic(1), v[0], v[1])

	case "withdrawal_returned":
		// The shares never left the funder, so only the queue entry changes.
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		return exec(`UPDATE withdrawals SET status = 'returned', updated_at = $2, tx_hash = $3 WHERE id = $1`, id, at, ev.TxHash)

	case "lot_created":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		price, err := amt(ev, "price_per_kg")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO lots (id, buyer, crop, price_per_kg, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4::numeric, 'open', $5, $5)`, id, ev.Topic(1), ev.Str("crop"), price, at)

	case "delivery_recorded":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		kg, err := amt(ev, "kg")
		if err != nil {
			return err
		}
		if err := exec(`INSERT INTO deliveries (lot_id, farmer, kg) VALUES ($1, $2, $3::numeric)
			ON CONFLICT (lot_id, farmer) DO UPDATE SET kg = deliveries.kg + $3::numeric`, id, ev.Topic(1), kg); err != nil {
			return err
		}
		return exec(`UPDATE lots SET total_kg = total_kg + $2::numeric, updated_at = $3 WHERE id = $1`, id, kg, at)

	case "delivery_corrected":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		v, err := amts(ev, "old_kg", "new_kg")
		if err != nil {
			return err
		}
		if v[1] == "0" {
			err = exec(`DELETE FROM deliveries WHERE lot_id = $1 AND farmer = $2`, id, ev.Topic(1))
		} else {
			err = exec(`UPDATE deliveries SET kg = $3::numeric WHERE lot_id = $1 AND farmer = $2`, id, ev.Topic(1), v[1])
		}
		if err != nil {
			return err
		}
		return exec(`UPDATE lots SET total_kg = total_kg + $3::numeric - $2::numeric, updated_at = $4 WHERE id = $1`, id, v[0], v[1], at)

	case "delivery_signed":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		kg, err := amt(ev, "kg")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO signatures (lot_id, farmer, kg, signed_at) VALUES ($1, $2, $3::numeric, $4)
			ON CONFLICT (lot_id, farmer) DO UPDATE SET kg = $3::numeric, signed_at = $4`, id, ev.Topic(1), kg, at)

	case "lot_paid":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		total, err := amt(ev, "total")
		if err != nil {
			return err
		}
		return exec(`UPDATE lots SET status = 'paid', paid_total = $2::numeric, updated_at = $3 WHERE id = $1`, id, total, at)

	case "farmer_paid":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		v, err := amts(ev, "gross", "levy", "repaid", "paid")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO payouts (event_id, lot_id, farmer, gross, levy, repaid, paid, tx_hash, at)
			VALUES ($1, $2, $3, $4::numeric, $5::numeric, $6::numeric, $7::numeric, $8, $9)`,
			ev.ID, id, ev.Topic(1), v[0], v[1], v[2], v[3], ev.TxHash, at)

	case "lot_settled":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		levy, err := amt(ev, "levy_total")
		if err != nil {
			return err
		}
		return exec(`UPDATE lots SET status = 'settled', levy_total = $2::numeric, updated_at = $3 WHERE id = $1`, id, levy, at)

	case "lot_cancelled":
		id, err := ev.TopicInt(0)
		if err != nil {
			return err
		}
		return exec(`UPDATE lots SET status = 'cancelled', updated_at = $2 WHERE id = $1`, id, at)

	case "direct_repayment":
		// The debt itself moves with the repayment_applied event of the same transaction.
		v, err := amt(ev, "amount")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO direct_repayments (event_id, farmer, payer, amount, tx_hash, at)
			VALUES ($1, $2, $3, $4::numeric, $5, $6)`, ev.ID, ev.Topic(0), ev.Topic(1), v, ev.TxHash, at)

	case "payout_held":
		v, err := amt(ev, "amount")
		if err != nil {
			return err
		}
		return exec(`INSERT INTO held_payouts (account, amount) VALUES ($1, $2::numeric)
			ON CONFLICT (account) DO UPDATE SET amount = held_payouts.amount + $2::numeric`, ev.Topic(1), v)

	case "payout_claimed":
		v, err := amt(ev, "amount")
		if err != nil {
			return err
		}
		return exec(`UPDATE held_payouts SET amount = amount - $2::numeric WHERE account = $1`, ev.Topic(0), v)

	case "operator_changed", "admin_proposed", "admin_changed", "pause_changed", "upgrade_scheduled", "upgrade_cancelled", "upgraded":
		// Governance history is read from the event log through /v1/activity.
		return nil

	case "guardian_proposed", "guardian_changed", "limits_proposed", "limits_changed", "min_reserve_changed",
		"reserve_added", "reserve_removed", "reserve_used":
		// The current values are one contract read away; the history is in /v1/activity.
		return nil

	case "disbursed", "repaid", "loss_recorded":
		// Pool-side mirrors of voucher events; kept in the event log only.
		return nil
	}
	return nil
}
