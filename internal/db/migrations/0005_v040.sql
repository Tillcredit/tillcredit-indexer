-- Contracts v0.4.0: weights signed by farmers, due dates, and dealers waiting for the guardian.

-- Kept apart from deliveries because, on chain, a signature outlives a removed delivery.
CREATE TABLE signatures (
    lot_id    bigint NOT NULL,
    farmer    text NOT NULL,
    kg        numeric(39,0) NOT NULL,
    signed_at timestamptz NOT NULL,
    PRIMARY KEY (lot_id, farmer)
);

-- NULL means the contract's default: 90 days after the line expires.
ALTER TABLE credit_lines ADD COLUMN due_at timestamptz;
ALTER TABLE credit_lines ADD COLUMN late_repayments integer NOT NULL DEFAULT 0;

ALTER TABLE dealers ADD COLUMN pending boolean NOT NULL DEFAULT false;
