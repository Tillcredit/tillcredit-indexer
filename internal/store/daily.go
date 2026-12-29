package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// DailyStats holds the money that moved on one UTC day. Summed over all days, each amount equals
// the total of the same name in Stats.
type DailyStats struct {
	Day           string `json:"day"`
	Redeemed      string `json:"redeemed"`
	Repaid        string `json:"repaid"`
	PaidToFarmers string `json:"paid_to_farmers"`
	Levy          string `json:"levy"`
}

// Daily returns one row per UTC day from from to to, both included. Quiet days are zeros.
func (s *Store) Daily(ctx context.Context, from, to time.Time) ([]DailyStats, error) {
	// Repayments have no table of their own, so they come from the events.
	rows, err := s.pool.Query(ctx, `WITH span AS (
			SELECT $1::date::timestamp AT TIME ZONE 'UTC' AS lo, ($2::date + 1)::timestamp AT TIME ZONE 'UTC' AS hi
		), moves AS (
			SELECT at, amount AS redeemed, 0::numeric AS repaid, 0::numeric AS paid, 0::numeric AS levy
				FROM redemptions, span WHERE at >= lo AND at < hi
			UNION ALL
			SELECT closed_at, 0, (data->>'principal')::numeric + (data->>'interest')::numeric, 0, 0
				FROM events, span WHERE name = 'repayment_applied' AND closed_at >= lo AND closed_at < hi
			UNION ALL
			SELECT at, 0, 0, paid, levy
				FROM payouts, span WHERE at >= lo AND at < hi
		), sums AS (
			SELECT (at AT TIME ZONE 'UTC')::date AS day, sum(redeemed) AS redeemed, sum(repaid) AS repaid,
				sum(paid) AS paid, sum(levy) AS levy
			FROM moves GROUP BY 1
		)
		SELECT to_char($1::date + n, 'YYYY-MM-DD'), coalesce(redeemed, 0)::text, coalesce(repaid, 0)::text,
			coalesce(paid, 0)::text, coalesce(levy, 0)::text
		FROM generate_series(0, $2::date - $1::date) AS n LEFT JOIN sums ON day = $1::date + n
		ORDER BY n`, from, to)
	if err != nil {
		return nil, fmt.Errorf("daily: %w", err)
	}
	return collect(rows, func(r pgx.Row, d *DailyStats) error {
		return r.Scan(&d.Day, &d.Redeemed, &d.Repaid, &d.PaidToFarmers, &d.Levy)
	})
}
