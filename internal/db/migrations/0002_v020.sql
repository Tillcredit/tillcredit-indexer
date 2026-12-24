-- Contracts v0.2.0: direct repayments, held payouts, and an honest record of missed ledgers.

-- Ledgers that had left the RPC retention window before this indexer could read them.
ALTER TABLE ingest_state ADD COLUMN skipped_ledgers bigint NOT NULL DEFAULT 0;

CREATE TABLE direct_repayments (
    event_id text PRIMARY KEY REFERENCES events (id),
    farmer   text NOT NULL,
    payer    text NOT NULL,
    amount   numeric(39,0) NOT NULL,
    tx_hash  text NOT NULL,
    at       timestamptz NOT NULL
);
CREATE INDEX direct_repayments_farmer_idx ON direct_repayments (farmer, at DESC);

-- Money the settlement contract keeps for an account whose payout transfer failed.
CREATE TABLE held_payouts (
    account text PRIMARY KEY,
    amount  numeric(39,0) NOT NULL
);
