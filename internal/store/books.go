package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Books are the indexed totals that must equal the pool contract's own.
type Books struct {
	TotalShares string
	Outstanding string
}

// Debt is what the indexer believes a farmer owes.
type Debt struct {
	Farmer string
	Amount string
}

// Books adds up funder shares and lent principal from the indexed events.
func (s *Store) Books(ctx context.Context) (Books, error) {
	var b Books
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT coalesce(sum(shares), 0)::text FROM funders),
		((SELECT coalesce(sum(amount), 0) FROM redemptions)
			- (SELECT coalesce(sum(principal_repaid + written_off), 0) FROM credit_lines))::text`).
		Scan(&b.TotalShares, &b.Outstanding)
	if err != nil {
		return b, fmt.Errorf("books: %w", err)
	}
	return b, nil
}

// Debts returns the indexed debt of the farmers with the newest credit lines.
func (s *Store) Debts(ctx context.Context, limit int) ([]Debt, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.farmer, (coalesce(r.total, 0)
			- c.principal_repaid - c.interest_repaid - c.written_off - c.interest_written_off)::text
		FROM credit_lines c
		LEFT JOIN (SELECT farmer, sum(amount + fee) AS total FROM redemptions GROUP BY farmer) r USING (farmer)
		ORDER BY c.opened_at DESC, c.farmer LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("debts: %w", err)
	}
	return collect(rows, func(r pgx.Row, d *Debt) error { return r.Scan(&d.Farmer, &d.Amount) })
}
