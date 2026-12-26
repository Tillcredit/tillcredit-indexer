package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// EventPos is a position in the event history: the last event a reader has seen.
type EventPos struct {
	Ledger int64
	ID     string
}

// ActivityBefore returns up to limit events older than before, newest first. A nil before starts
// at the newest. Events that arrive while someone is paging never repeat or hide older ones.
func (s *Store) ActivityBefore(ctx context.Context, before *EventPos, limit int) ([]Activity, error) {
	if before == nil {
		return s.Activity(ctx, limit)
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name, contract_id, ledger, closed_at, tx_hash, topics, data
		FROM events WHERE (ledger, id) < ($1, $2) ORDER BY ledger DESC, id DESC LIMIT $3`, before.Ledger, before.ID, limit)
	if err != nil {
		return nil, fmt.Errorf("activity page: %w", err)
	}
	return collect(rows, func(r pgx.Row, a *Activity) error {
		return r.Scan(&a.ID, &a.Name, &a.ContractID, &a.Ledger, &a.ClosedAt, &a.TxHash, &a.Topics, &a.Data)
	})
}

// LotsBefore returns up to limit lots with an id below before, newest first. Zero starts at the newest.
func (s *Store) LotsBefore(ctx context.Context, buyer, status string, before int64, limit int) ([]Lot, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+lotCols+` FROM lots
		WHERE ($1 = '' OR buyer = $1) AND ($2 = '' OR status = $2) AND ($3 = 0 OR id < $3)
		ORDER BY id DESC LIMIT $4`, buyer, status, before, limit)
	if err != nil {
		return nil, fmt.Errorf("lots page: %w", err)
	}
	return collect(rows, scanLot)
}

// EventCounts returns the number of stored events by name.
func (s *Store) EventCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, count(*) FROM events GROUP BY name`)
	if err != nil {
		return nil, fmt.Errorf("event counts: %w", err)
	}
	out := map[string]int64{}
	var name string
	var n int64
	if _, err := pgx.ForEachRow(rows, []any{&name, &n}, func() error { out[name] = n; return nil }); err != nil {
		return nil, fmt.Errorf("event counts: %w", err)
	}
	return out, nil
}
