-- TillCredit indexer schema. Amounts are token base units (7 decimals) as NUMERIC(39,0).

CREATE TABLE ingest_state (
    id          smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    cursor      text,
    last_ledger bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO ingest_state (id) VALUES (1);

-- Every contract event, as decoded. Re-applying an id is a no-op.
CREATE TABLE events (
    id          text PRIMARY KEY,
    ledger      bigint NOT NULL,
    closed_at   timestamptz NOT NULL,
    tx_hash     text NOT NULL,
    contract_id text NOT NULL,
    name        text NOT NULL,
    topics      jsonb NOT NULL,
    data        jsonb
);
CREATE INDEX events_ledger_idx ON events (ledger DESC, id DESC);
CREATE INDEX events_name_idx ON events (name);

CREATE TABLE funders (
    address   text PRIMARY KEY,
    shares    numeric(39,0) NOT NULL DEFAULT 0,
    deposited numeric(39,0) NOT NULL DEFAULT 0,
    withdrawn numeric(39,0) NOT NULL DEFAULT 0
);

CREATE TABLE dealers (
    address    text PRIMARY KEY,
    approved   boolean NOT NULL,
    updated_at timestamptz NOT NULL
);

-- One row per farmer: the current season line plus lifetime totals.
CREATE TABLE credit_lines (
    farmer           text PRIMARY KEY,
    credit_limit     numeric(39,0) NOT NULL,
    interest_bps     integer NOT NULL,
    expires_at       timestamptz NOT NULL,
    opened_at        timestamptz NOT NULL,
    drawn            numeric(39,0) NOT NULL DEFAULT 0,
    fees             numeric(39,0) NOT NULL DEFAULT 0,
    principal_repaid numeric(39,0) NOT NULL DEFAULT 0,
    interest_repaid  numeric(39,0) NOT NULL DEFAULT 0,
    written_off      numeric(39,0) NOT NULL DEFAULT 0
);

CREATE TABLE redemptions (
    event_id text PRIMARY KEY REFERENCES events (id),
    farmer   text NOT NULL,
    dealer   text NOT NULL,
    amount   numeric(39,0) NOT NULL,
    fee      numeric(39,0) NOT NULL,
    invoice  text NOT NULL,
    tx_hash  text NOT NULL,
    at       timestamptz NOT NULL
);
CREATE INDEX redemptions_farmer_idx ON redemptions (farmer, at DESC);
CREATE INDEX redemptions_dealer_idx ON redemptions (dealer, at DESC);

CREATE TABLE lots (
    id           bigint PRIMARY KEY,
    buyer        text NOT NULL,
    crop         text NOT NULL,
    price_per_kg numeric(39,0) NOT NULL,
    total_kg     numeric(39,0) NOT NULL DEFAULT 0,
    status       text NOT NULL CHECK (status IN ('open', 'paid', 'settled', 'cancelled')),
    paid_total   numeric(39,0) NOT NULL DEFAULT 0,
    levy_total   numeric(39,0) NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL
);
CREATE INDEX lots_buyer_idx ON lots (buyer);

CREATE TABLE deliveries (
    lot_id bigint NOT NULL REFERENCES lots (id),
    farmer text NOT NULL,
    kg     numeric(39,0) NOT NULL,
    PRIMARY KEY (lot_id, farmer)
);

CREATE TABLE payouts (
    event_id text PRIMARY KEY REFERENCES events (id),
    lot_id   bigint NOT NULL,
    farmer   text NOT NULL,
    gross    numeric(39,0) NOT NULL,
    levy     numeric(39,0) NOT NULL,
    repaid   numeric(39,0) NOT NULL,
    paid     numeric(39,0) NOT NULL,
    tx_hash  text NOT NULL,
    at       timestamptz NOT NULL
);
CREATE INDEX payouts_farmer_idx ON payouts (farmer, at DESC);
CREATE INDEX payouts_lot_idx ON payouts (lot_id);

-- Testnet onboarding: one per address.
CREATE TABLE demo_onboardings (
    address    text PRIMARY KEY,
    payment_tx text NOT NULL,
    credit_tx  text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
