-- Contracts v0.3.0: the funder withdrawal queue. Also keeps written-off interest, which the
-- reconciler needs to rebuild a farmer's exact debt.

CREATE TABLE withdrawals (
    id          bigint PRIMARY KEY,
    funder      text NOT NULL,
    shares      numeric(39,0) NOT NULL,
    shares_left numeric(39,0) NOT NULL,
    paid        numeric(39,0) NOT NULL DEFAULT 0,
    status      text NOT NULL CHECK (status IN ('waiting', 'paid', 'returned')),
    queued_at   timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    tx_hash     text NOT NULL
);
CREATE INDEX withdrawals_funder_idx ON withdrawals (funder, id DESC);

ALTER TABLE credit_lines ADD COLUMN interest_written_off numeric(39,0) NOT NULL DEFAULT 0;
UPDATE credit_lines c SET interest_written_off = w.interest
FROM (SELECT topics->>1 AS farmer, sum((data->>'interest')::numeric) AS interest
      FROM events WHERE name = 'written_off' GROUP BY 1) w
WHERE w.farmer = c.farmer;
